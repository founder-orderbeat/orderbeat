package httpapi

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/ai"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/config"
	"github.com/orderbeat/backend-api/backend/internal/db"
	"github.com/orderbeat/backend-api/backend/internal/licensing"
	"github.com/orderbeat/backend-api/backend/internal/media"
	"github.com/orderbeat/backend-api/backend/internal/platformcfg"
	"github.com/orderbeat/backend-api/backend/internal/search"
	"github.com/orderbeat/backend-api/backend/internal/secrets"
)

type Server struct {
	Cfg            config.Config
	Store          *db.Store
	Auth           *auth.Service
	AI             *ai.Service
	LicensePubKey  ed25519.PublicKey
	LicensePrivKey ed25519.PrivateKey
	Mux            *http.ServeMux
	Secrets        *secrets.Box
	Media          media.Store
}

func NewServer(cfg config.Config, store *db.Store) *Server {
	var pubKey ed25519.PublicKey
	var privKey ed25519.PrivateKey
	if cfg.LicensePublicKeyB64 != "" {
		if raw, err := base64.StdEncoding.DecodeString(cfg.LicensePublicKeyB64); err == nil && len(raw) == ed25519.PublicKeySize {
			pubKey = ed25519.PublicKey(raw)
		}
	}
	if cfg.LicensePrivateKeyB64 != "" {
		if raw, err := base64.StdEncoding.DecodeString(cfg.LicensePrivateKeyB64); err == nil && len(raw) == ed25519.PrivateKeySize {
			privKey = ed25519.PrivateKey(raw)
			if len(pubKey) == 0 {
				pubKey = privKey.Public().(ed25519.PublicKey)
			}
		}
	}
	if cfg.IsDev() && len(privKey) == 0 && len(pubKey) == 0 {
		if genPub, genPriv, err := ed25519.GenerateKey(rand.Reader); err == nil {
			pubKey = genPub
			privKey = genPriv
		}
	}
	trustProxyHeaders = cfg.TrustProxyHeaders
	provider := selectAIProvider(cfg)
	s := &Server{
		Cfg:            cfg,
		Store:          store,
		Auth:           auth.NewService(store, cfg),
		AI:             ai.NewService(store, provider),
		LicensePubKey:  pubKey,
		LicensePrivKey: privKey,
		Mux:            http.NewServeMux(),
	}
	box, err := cfg.SecretsBox()
	if err != nil {
		// Validate() already refuses to start production without a key; this only
		// happens in a misconfigured non-dev test setup.
		slog.Error("secrets encryption unavailable; stored provider keys will not load", "error", err)
	}
	s.Secrets = box
	s.Media = newMediaStore(cfg)
	s.Auth.Secrets = box
	s.applyStoredIntegrations()
	s.registerRoutes()
	return s
}

// applyStoredIntegrations encrypts any legacy plain-text provider keys and switches
// the live AI/SMS providers to what the super-admin saved, so saved keys survive restarts.
func (s *Server) applyStoredIntegrations() {
	if s.Secrets == nil || s.Store == nil || s.Store.Pool == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := platformcfg.SealLegacyPlaintext(ctx, s.Store, s.Secrets); err != nil {
		slog.Error("encrypt legacy integration secrets", "error", err)
	}
	var stored platformIntegrationsDTO
	if err := platformcfg.LoadIntegrations(ctx, s.Store, s.Secrets, &stored); err != nil {
		slog.Error("load stored integrations", "error", err)
		return
	}
	s.applyIntegrations(s.mergeIntegrations(stored))
}

func selectAIProvider(cfg config.Config) ai.Provider {
	switch strings.ToLower(strings.TrimSpace(cfg.AIProvider)) {
	case "gemini":
		if cfg.GeminiAPIKey != "" {
			return ai.NewGeminiProvider(cfg.GeminiAPIKey, cfg.GeminiModel)
		}
		return nil
	case "openai":
		if cfg.OpenAIAPIKey != "" {
			return ai.NewOpenAIProvider(cfg.OpenAIAPIKey, cfg.OpenAIBaseURL, cfg.OpenAIModel)
		}
		return nil
	case "anthropic":
		if cfg.AnthropicAPIKey != "" {
			return ai.NewAnthropicProvider(cfg.AnthropicAPIKey, cfg.AnthropicModel)
		}
		return nil
	case "fallback":
		return nil
	default: // "auto" or unset: pick first configured provider
		if cfg.GeminiAPIKey != "" {
			return ai.NewGeminiProvider(cfg.GeminiAPIKey, cfg.GeminiModel)
		}
		if cfg.OpenAIAPIKey != "" {
			return ai.NewOpenAIProvider(cfg.OpenAIAPIKey, cfg.OpenAIBaseURL, cfg.OpenAIModel)
		}
		if cfg.AnthropicAPIKey != "" {
			return ai.NewAnthropicProvider(cfg.AnthropicAPIKey, cfg.AnthropicModel)
		}
		return nil
	}
}

func (s *Server) Handler() http.Handler {
	return s.withProductionMiddleware(withGzip(s.Mux))
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Idempotency-Key, X-Payload-Hash")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) registerRoutes() {
	s.Mux.HandleFunc("GET /healthz", s.handleHealth)
	s.Mux.HandleFunc("GET /readyz", s.handleReady)
	s.Mux.HandleFunc("GET /v1/workspace/resolve", s.handleWorkspaceResolve)
	s.Mux.HandleFunc("POST /v1/public/demo-requests", s.handlePublicDemoRequest)
	s.Mux.HandleFunc("GET /v1/public/demo", s.handlePublicDemo)
	s.Mux.HandleFunc("POST /v1/public/demo/login", s.handlePublicDemoLogin)
	s.Mux.HandleFunc("POST /v1/super-admin/demo/reset", s.requireAuth(s.handleSuperAdminDemoReset))
	s.Mux.HandleFunc("GET /v1/super-admin/demo-requests", s.requireAuth(s.handleSuperAdminDemoRequests))
	s.Mux.HandleFunc("POST /v1/super-admin/demo-requests", s.requireAuth(s.handleSuperAdminCreateDemoRequest))
	s.Mux.HandleFunc("PATCH /v1/super-admin/demo-requests/{id}", s.requireAuth(s.handleSuperAdminUpdateDemoRequest))
	s.Mux.HandleFunc("GET /v1/super-admin/demo-requests/{id}/timeline", s.requireAuth(s.handleDemoLeadTimeline))
	s.Mux.HandleFunc("POST /v1/super-admin/demo-requests/{id}/timeline", s.requireAuth(s.handleDemoLeadTimeline))
	s.Mux.HandleFunc("GET /v1/platform/team", s.requireAuth(s.handlePlatformTeam))
	s.Mux.HandleFunc("POST /v1/platform/team", s.requireAuth(s.handlePlatformTeam))
	s.Mux.HandleFunc("PATCH /v1/platform/team/{id}", s.requireAuth(s.handlePlatformTeamUpdate))
	s.Mux.HandleFunc("GET /v1/platform/license-requests", s.requireAuth(s.handlePlatformLicenseRequests))
	s.Mux.HandleFunc("POST /v1/platform/license-requests", s.requireAuth(s.handlePlatformLicenseRequests))
	s.Mux.HandleFunc("POST /v1/platform/license-requests/{id}/decide", s.requireAuth(s.handlePlatformDecideLicenseRequest))
	s.Mux.HandleFunc("GET /v1/tenant/branding", s.requireAuth(s.handleTenantBranding))

	s.Mux.HandleFunc("POST /v1/auth/otp/request", s.handleOTPRequest)
	s.Mux.HandleFunc("POST /v1/auth/otp/verify", s.handleOTPVerify)
	s.Mux.HandleFunc("POST /v1/auth/refresh", s.handleAuthRefresh)
	s.Mux.HandleFunc("POST /v1/auth/logout", s.requireAuth(s.handleLogout))

	s.Mux.HandleFunc("POST /v1/shifts/start", s.requireAuth(s.handleShiftStart))
	s.Mux.HandleFunc("POST /v1/shifts/end", s.requireAuth(s.handleShiftEnd))
	s.Mux.HandleFunc("GET /v1/presence", s.requireAuth(requireRoles(rolesManagers, s.handlePresence)))
	s.Mux.HandleFunc("POST /v1/presence/ping", s.requireAuth(s.handlePresencePing))
	s.Mux.HandleFunc("GET /v1/presence/map", s.requireAuth(requireRoles(rolesManagers, s.handlePresenceMap)))
	s.Mux.HandleFunc("GET /v1/targets", s.requireAuth(s.handleTargets))
	s.Mux.HandleFunc("POST /v1/targets", s.requireAuth(s.handleTargets))
	s.Mux.HandleFunc("GET /v1/pjp/requests", s.requireAuth(s.handlePJPRequests))
	s.Mux.HandleFunc("POST /v1/pjp/requests", s.requireAuth(s.handlePJPRequests))
	s.Mux.HandleFunc("POST /v1/pjp/requests/{id}/decide", s.requireAuth(s.handleDecidePJPRequest))
	s.Mux.HandleFunc("GET /v1/pjp/adherence", s.requireAuth(s.handleBeatAdherence))
	s.Mux.HandleFunc("GET /v1/reports/csv", s.requireAuth(requireRoles(rolesBackOffice, s.handleReportCSV)))
	s.Mux.HandleFunc("GET /v1/expenses", s.requireAuth(s.handleExpenses))
	s.Mux.HandleFunc("POST /v1/expenses", s.requireAuth(s.handleExpenses))
	s.Mux.HandleFunc("POST /v1/expenses/{id}/decide", s.requireAuth(s.handleDecideExpense))
	s.Mux.HandleFunc("GET /v1/forms", s.requireAuth(s.handleCustomForms))
	s.Mux.HandleFunc("POST /v1/forms", s.requireAuth(s.handleCustomForms))
	s.Mux.HandleFunc("GET /v1/forms/{id}/responses", s.requireAuth(requireRoles(rolesManagers, s.handleCustomFormResponses)))
	s.Mux.HandleFunc("POST /v1/forms/{id}/responses", s.requireAuth(s.handleCustomFormResponses))
	s.Mux.HandleFunc("GET /v1/chat/messages", s.requireAuth(s.handleTeamChatMessages))
	s.Mux.HandleFunc("POST /v1/chat/messages", s.requireAuth(s.handleTeamChatMessages))

	s.Mux.HandleFunc("GET /v1/parties", s.requireAuth(s.handleListParties))
	s.Mux.HandleFunc("POST /v1/parties", s.requireAuth(requireRoles(rolesCustomers, s.handleCreateParty)))
	s.Mux.HandleFunc("GET /v1/items", s.requireAuth(s.handleListItems))
	s.Mux.HandleFunc("POST /v1/items", s.requireAuth(requireRoles(rolesMasters, s.handleCreateItem)))
	s.Mux.HandleFunc("GET /v1/price-lists", s.requireAuth(s.handlePriceLists))
	s.Mux.HandleFunc("GET /v1/price-lists/{name}/rates", s.requireAuth(s.handlePriceListRates))
	s.Mux.HandleFunc("PUT /v1/price-lists/{name}", s.requireAuth(requireRoles(rolesBackOffice, s.handlePutPriceList)))
	s.Mux.HandleFunc("DELETE /v1/price-lists/{name}", s.requireAuth(requireRoles(rolesBackOffice, s.handleDeletePriceList)))
	s.Mux.HandleFunc("POST /v1/returns", s.requireAuth(requireRoles(rolesAnyTenant, s.handleCreateReturn)))
	s.Mux.HandleFunc("GET /v1/parties/{id}/returns", s.requireAuth(s.handleListReturns))
	s.Mux.HandleFunc("POST /v1/vouchers/{id}/delivery", s.requireAuth(requireRoles(rolesDelivery, s.handleRecordDelivery)))
	s.Mux.HandleFunc("GET /v1/substitutions", s.requireAuth(s.handleListSubstitutions))
	s.Mux.HandleFunc("POST /v1/substitutions", s.requireAuth(requireRoles(rolesManagers, s.handleCreateSubstitution)))
	s.Mux.HandleFunc("DELETE /v1/substitutions/{id}", s.requireAuth(requireRoles(rolesManagers, s.handleDeleteSubstitution)))
	s.Mux.HandleFunc("POST /v1/sync/history-import", s.requireAuth(requireSyncManager(s.handleRequestHistoryImport)))
	s.Mux.HandleFunc("GET /v1/sync/history-import", s.requireAuth(requireSyncManager(s.handleHistoryImportStatus)))
	s.Mux.HandleFunc("POST /v1/sync/history", s.handleIngestHistory)
	s.Mux.HandleFunc("POST /v1/ai/parse-order", s.requireAuth(requireRoles(rolesCustomers, s.handleParseOrder)))
	s.Mux.HandleFunc("POST /v1/ai/shelf-photo", s.requireAuth(requireRoles(rolesCustomers, s.handleShelfPhoto)))
	s.Mux.HandleFunc("POST /v1/ai/corrections", s.requireAuth(s.handleAICorrection))
	s.Mux.HandleFunc("POST /v1/parties/{id}/reorder-link", s.requireAuth(requireRoles(rolesCustomers, s.handleCreateReorderLink)))
	s.Mux.HandleFunc("GET /v1/public/reorder/{token}", s.handlePublicReorder)
	s.Mux.HandleFunc("POST /v1/public/reorder/{token}", s.handlePublicReorderSubmit)
	s.Mux.HandleFunc("GET /v1/reports/outlet-health", s.requireAuth(requireRoles(rolesBackOffice, s.handleOutletHealth)))
	s.Mux.HandleFunc("GET /v1/reports/day", s.requireAuth(s.handleDaySummary))
	s.Mux.HandleFunc("POST /v1/vouchers/{id}/cancel", s.requireAuth(requireRoles(rolesCustomers, s.handleCancelOrder)))
	s.Mux.HandleFunc("GET /v1/order-fields", s.requireAuth(s.handleOrderFields))
	s.Mux.HandleFunc("PUT /v1/order-fields", s.requireAuth(requireRoles([]string{RoleAdmin}, s.handleOrderFields)))
	s.Mux.HandleFunc("GET /v1/invoicing", s.requireAuth(s.handleInvoicing))
	s.Mux.HandleFunc("PUT /v1/invoicing", s.requireAuth(requireRoles([]string{RoleAdmin}, s.handleInvoicing)))
	s.Mux.HandleFunc("GET /v1/invoicing/ledgers", s.requireAuth(requireRoles([]string{RoleAdmin}, s.handleLedgerMap)))
	s.Mux.HandleFunc("GET /v1/tally/lists", s.requireAuth(requireRoles([]string{RoleAdmin}, s.handleTallyListsGet)))
	s.Mux.HandleFunc("PUT /v1/invoicing/ledgers", s.requireAuth(requireRoles([]string{RoleAdmin}, s.handleLedgerMap)))
	s.Mux.HandleFunc("POST /v1/invoices", s.requireAuth(requireRoles(rolesCustomers, s.handleBillNow)))
	s.Mux.HandleFunc("POST /v1/invoices/{id}/credit-note", s.requireAuth(requireRoles(rolesFinance, s.handleCreditNote)))
	s.Mux.HandleFunc("POST /v1/invoices/{id}/cancel", s.requireAuth(requireRoles(rolesFinance, s.handleCancelInvoice)))
	s.Mux.HandleFunc("GET /v1/vouchers/{id}/batches", s.requireAuth(requireRoles(rolesCustomers, s.handleOrderBatches)))
	s.Mux.HandleFunc("POST /v1/vouchers/{id}/invoice", s.requireAuth(requireRoles(rolesCustomers, s.handleMakeInvoice)))
	s.Mux.HandleFunc("POST /v1/vouchers/{id}/close-billing", s.requireAuth(requireRoles([]string{RoleAdmin, RoleSalesMgr, RoleAccountant}, s.handleCloseBilling)))
	s.Mux.HandleFunc("POST /v1/vouchers/{id}/replace", s.requireAuth(requireRoles(rolesCustomers, s.handleReplaceOrder)))
	s.Mux.HandleFunc("GET /v1/launches/targets", s.requireAuth(requireRoles(rolesBackOffice, s.handleLaunchTargets)))
	s.Mux.HandleFunc("GET /v1/launches", s.requireAuth(requireRoles(rolesBackOffice, s.handleListLaunches)))
	s.Mux.HandleFunc("POST /v1/launches", s.requireAuth(requireRoles(rolesManagers, s.handleCreateLaunch)))
	s.Mux.HandleFunc("GET /v1/reports/coaching", s.requireAuth(requireRoles(rolesManagers, s.handleCoaching)))
	s.Mux.HandleFunc("GET /v1/reports/visit-checks", s.requireAuth(requireRoles(rolesManagers, s.handleVisitChecks)))
	s.Mux.HandleFunc("GET /v1/reports/no-order", s.requireAuth(requireRoles(rolesBackOffice, s.handleNoOrderReasons)))
	s.Mux.HandleFunc("GET /v1/reports/data-quality", s.requireAuth(requireRoles(rolesBackOffice, s.handleDataQuality)))
	s.Mux.HandleFunc("GET /v1/reports/stocking", s.requireAuth(requireRoles(rolesBackOffice, s.handleStockingAdvice)))
	s.Mux.HandleFunc("GET /v1/festivals", s.requireAuth(s.handleFestivals))
	s.Mux.HandleFunc("PUT /v1/festivals", s.requireAuth(requireRoles(rolesAdminOnly, s.handleFestivals)))
	s.Mux.HandleFunc("POST /v1/devices/heartbeat", s.requireAuth(s.handleDeviceHeartbeat))
	s.Mux.HandleFunc("GET /v1/admin/devices/at-risk", s.requireAuth(requireRoles(rolesManagers, s.handleDevicesAtRisk)))
	s.Mux.HandleFunc("GET /v1/plan", s.requireAuth(s.handleMyPlan))
	s.Mux.HandleFunc("GET /v1/parties/{id}/brief", s.requireAuth(s.handlePartyBrief))
	s.Mux.HandleFunc("POST /v1/suggestions/feedback", s.requireAuth(s.handleSuggestionFeedback))
	s.Mux.HandleFunc("GET /v1/reports/suggestions", s.requireAuth(requireRoles(rolesBackOffice, s.handleSuggestionReport)))
	s.Mux.HandleFunc("GET /v1/kpis", s.requireAuth(s.handleKPIs))
	s.Mux.HandleFunc("PUT /v1/admin/users/{id}/pilot", s.requireAuth(requireRoles(rolesAdminOnly, s.handleSetPilot)))
	s.Mux.HandleFunc("PUT /v1/admin/kpis", s.requireAuth(requireRoles(rolesAdminOnly, s.handlePutKPIs)))
	s.Mux.HandleFunc("PATCH /v1/parties/{id}", s.requireAuth(requireRoles(rolesCustomers, s.handleUpdateParty)))
	s.Mux.HandleFunc("PATCH /v1/items/{id}", s.requireAuth(requireRoles(rolesMasters, s.handleUpdateItem)))
	s.Mux.HandleFunc("POST /v1/parties/{id}/tally", s.requireAuth(requireRoles(rolesBackOffice, s.handleMasterTallyAction("parties"))))
	s.Mux.HandleFunc("POST /v1/items/{id}/tally", s.requireAuth(requireRoles(rolesMasterSync, s.handleMasterTallyAction("stock_items"))))
	s.Mux.HandleFunc("GET /v1/batches", s.requireAuth(s.handleListBatches))
	s.Mux.HandleFunc("GET /v1/master-aliases", s.requireAuth(s.handleListAliases))
	s.Mux.HandleFunc("POST /v1/master-aliases", s.requireAuth(requireSyncManager(s.handleCreateAlias)))

	s.Mux.HandleFunc("GET /v1/vouchers", s.requireAuth(s.handleListVouchers))
	s.Mux.HandleFunc("GET /v1/vouchers/{id}", s.requireAuth(s.handleGetVoucherDetail))
	s.Mux.HandleFunc("POST /v1/orders", s.requireAuth(requireRoles(rolesCustomers, s.handleCreateOrder)))
	s.Mux.HandleFunc("POST /v1/vouchers/{id}/approve", s.requireAuth(s.handleApproveVoucher))
	s.Mux.HandleFunc("POST /v1/vouchers/{id}/hold", s.requireAuth(s.handleHoldVoucher))
	s.Mux.HandleFunc("POST /v1/receipts", s.requireAuth(requireRoles(rolesCollectors, s.handleCreateReceipt)))
	s.Mux.HandleFunc("POST /v1/visits", s.requireAuth(s.handleLogVisit))
	s.Mux.HandleFunc("POST /v1/deliveries/pod", s.requireAuth(requireRoles(rolesDelivery, s.handleDeliveryPOD)))
	s.Mux.HandleFunc("POST /v1/deliveries/van-eod", s.requireAuth(requireRoles(rolesDelivery, s.handleVanEOD)))
	s.Mux.HandleFunc("POST /v1/expenses/{id}/review", s.requireAuth(s.handleReviewExpense))

	s.Mux.HandleFunc("POST /v1/routes/optimize", s.requireAuth(requireRoles(rolesManagers, s.handleOptimizeRoute)))
	s.Mux.HandleFunc("GET /v1/territories", s.requireAuth(s.handleTerritories))
	s.Mux.HandleFunc("POST /v1/territories", s.requireAuth(requireRoles(rolesManagers, s.handleTerritories)))
	s.Mux.HandleFunc("GET /v1/vans", s.requireAuth(s.handleVans))
	s.Mux.HandleFunc("POST /v1/vans", s.requireAuth(requireRoles(rolesManagers, s.handleVans)))
	s.Mux.HandleFunc("GET /v1/routes", s.requireAuth(s.handleRoutes))
	s.Mux.HandleFunc("POST /v1/routes", s.requireAuth(requireRoles(rolesManagers, s.handleRoutes)))
	s.Mux.HandleFunc("POST /v1/routes/reassign", s.requireAuth(requireRoles(rolesManagers, s.handleRouteReassign)))
	s.Mux.HandleFunc("PUT /v1/routes/{id}/stops", s.requireAuth(requireRoles(rolesManagers, s.handleSaveRouteStops)))
	s.Mux.HandleFunc("GET /v1/invoices/irn", s.requireAuth(requireRoles(rolesFinance, s.handleListIRNs)))
	s.Mux.HandleFunc("POST /v1/invoices/{id}/irn-cancel", s.requireAuth(requireRoles(rolesFinance, s.handleCancelIRN)))
	s.Mux.HandleFunc("POST /v1/invoices/{id}/irn", s.requireAuth(requireRoles(rolesFinance, s.handleGenerateIRN)))
	s.Mux.HandleFunc("POST /v1/invoices/{id}/eway-bill", s.requireAuth(requireRoles(rolesFinance, s.handleEwayBill)))
	s.Mux.HandleFunc("GET /v1/invoices/{id}/einvoice-file", s.requireAuth(requireRoles(rolesFinance, s.handleEinvoiceFile)))
	s.Mux.HandleFunc("GET /v1/einvoice/settings", s.requireAuth(requireRoles(rolesAdminOnly, s.handleEinvoiceSettings)))
	s.Mux.HandleFunc("PUT /v1/einvoice/settings", s.requireAuth(requireRoles(rolesAdminOnly, s.handleEinvoiceSettings)))
	s.Mux.HandleFunc("GET /v1/analytics/summary", s.requireAuth(s.handleAnalyticsSummary))
	s.Mux.HandleFunc("GET /v1/analytics/routes", s.requireAuth(s.handleAnalyticsRoutes))
	s.Mux.HandleFunc("GET /v1/analytics/timeseries", s.requireAuth(s.handleAnalyticsTimeseries))
	s.Mux.HandleFunc("GET /v1/analytics/pins", s.requireAuth(s.handleAnalyticsPins))
	s.Mux.HandleFunc("POST /v1/analytics/pins", s.requireAuth(s.handleAnalyticsPins))
	s.Mux.HandleFunc("DELETE /v1/analytics/pins/{id}", s.requireAuth(s.handleDeleteAnalyticsPin))
	s.Mux.HandleFunc("GET /v1/sync/bootstrap", s.requireAuth(s.handleSyncBootstrap))
	s.Mux.HandleFunc("POST /v1/media/upload", s.requireAuth(s.handleMediaUpload))
	s.Mux.HandleFunc("GET /v1/media/{key...}", s.requireAuth(s.handleMediaGet))
	s.Mux.HandleFunc("GET /v1/audit-events", s.requireAuth(requireRoles(rolesAuditReaders, s.handleAuditEvents)))
	s.Mux.HandleFunc("GET /v1/auth/logs", s.requireAuth(requireRoles(rolesAdminOnly, s.handleAuthLogs)))
	s.Mux.HandleFunc("GET /v1/auth/passkeys", s.requireAuth(s.handleListPasskeys))
	s.Mux.HandleFunc("POST /v1/auth/passkeys/register/begin", s.requireAuth(s.handlePasskeyRegisterBegin))
	s.Mux.HandleFunc("POST /v1/auth/passkeys/register/finish", s.requireAuth(s.handlePasskeyRegisterFinish))
	s.Mux.HandleFunc("DELETE /v1/auth/passkeys/{id}", s.requireAuth(s.handleDeletePasskey))
	s.Mux.HandleFunc("POST /v1/auth/passkeys/login/begin", s.handlePasskeyLoginBegin)
	s.Mux.HandleFunc("POST /v1/auth/passkeys/login/finish", s.handlePasskeyLoginFinish)
	s.Mux.HandleFunc("GET /v1/super-admin/tenants", s.requireAuth(s.handleSuperAdminTenants))
	s.Mux.HandleFunc("POST /v1/super-admin/tenants", s.requireAuth(s.handleSuperAdminTenants))
	s.Mux.HandleFunc("PATCH /v1/super-admin/tenants", s.requireAuth(s.handleSuperAdminTenants))
	s.Mux.HandleFunc("POST /v1/super-admin/tenants/{id}/license", s.requireAuth(s.handleSuperAdminTenantLicense))
	s.Mux.HandleFunc("POST /v1/super-admin/tenants/{id}/tally-sync-license", s.requireAuth(s.handleSuperAdminTallySyncLicense))

	s.Mux.HandleFunc("POST /v1/super-admin/tenants/{id}/trial", s.requireAuth(s.handleSuperAdminTrial))
	s.Mux.HandleFunc("POST /v1/super-admin/tenants/{id}/ota-channel", s.requireAuth(s.handleSuperAdminTenantOTAChannel))
	s.Mux.HandleFunc("GET /v1/super-admin/usage", s.requireAuth(s.handleSuperAdminUsage))
	s.Mux.HandleFunc("GET /v1/super-admin/pricing", s.requireAuth(s.handleSuperAdminPricing))
	s.Mux.HandleFunc("PUT /v1/super-admin/pricing", s.requireAuth(s.handleSuperAdminPricing))
	s.Mux.HandleFunc("GET /v1/super-admin/payments", s.requireAuth(s.handleSuperAdminPayments))
	s.Mux.HandleFunc("POST /v1/super-admin/payments/{id}/review", s.requireAuth(s.handleSuperAdminReviewPayment))
	s.Mux.HandleFunc("GET /v1/super-admin/feature-flags", s.requireAuth(s.handleSuperAdminFeatureFlags))
	s.Mux.HandleFunc("POST /v1/super-admin/feature-flags", s.requireAuth(s.handleSuperAdminFeatureFlags))
	s.Mux.HandleFunc("PUT /v1/super-admin/feature-flags", s.requireAuth(s.handleSuperAdminFeatureFlags))
	s.Mux.HandleFunc("GET /v1/super-admin/tcp-builds", s.requireAuth(s.handleSuperAdminTCPBuilds))
	s.Mux.HandleFunc("POST /v1/super-admin/tcp-builds", s.requireAuth(s.handleSuperAdminTCPBuilds))
	s.Mux.HandleFunc("POST /v1/super-admin/tcp-builds/{id}/rollout", s.requireAuth(s.handleSuperAdminTCPRollout))
	s.Mux.HandleFunc("GET /v1/super-admin/integrations", s.requireAuth(s.handleSuperAdminIntegrations))
	s.Mux.HandleFunc("PUT /v1/super-admin/integrations", s.requireAuth(s.handleSuperAdminIntegrations))
	s.Mux.HandleFunc("GET /v1/support/requests", s.requireAuth(s.handleSupportRequests))
	s.Mux.HandleFunc("POST /v1/support/requests", s.requireAuth(s.handleSupportRequests))
	s.Mux.HandleFunc("POST /v1/support/requests/{id}/enter", s.requireAuth(s.handleSupportEnterTenant))
	s.Mux.HandleFunc("GET /v1/admin/support-requests", s.requireAuth(s.handleAdminSupportRequests))
	s.Mux.HandleFunc("POST /v1/admin/support-requests/{id}/decide", s.requireAuth(s.handleAdminDecideSupportRequest))
	s.Mux.HandleFunc("GET /v1/admin/billing", s.requireAuth(s.handleAdminBilling))
	s.Mux.HandleFunc("GET /v1/admin/payments", s.requireAuth(s.handleAdminPayments))
	s.Mux.HandleFunc("POST /v1/admin/payments", s.requireAuth(s.handleAdminPayments))
	s.Mux.HandleFunc("GET /v1/admin/feature-flags", s.requireAuth(s.handleAdminFeatureFlags))
	s.Mux.HandleFunc("PUT /v1/admin/feature-flags", s.requireAuth(s.handleAdminFeatureFlags))
	s.Mux.HandleFunc("GET /v1/agent/tdl/latest", s.handleAgentTDLLatest)
	// Full sync through the TallyPrime add-on (see tdl_sync.go).
	s.Mux.HandleFunc("GET /v1/tdl/sync/start", s.handleTDLSyncStart)
	for _, l := range []string{"units", "groups", "masters", "vouchers"} {
		s.Mux.HandleFunc("GET /v1/tdl/sync/runs/{run}/"+l, s.handleTDLRunList(l))
	}
	s.Mux.HandleFunc("GET /v1/tdl/sync/runs/{run}/vouchers/{txn}/lines", s.handleTDLRunList("lines"))
	s.Mux.HandleFunc("GET /v1/tdl/sync/runs/{run}/vouchers/{txn}/ledgers", s.handleTDLRunList("ledgers"))
	s.Mux.HandleFunc("POST /v1/tdl/sync/runs/{run}/result", s.handleTDLResult)
	s.Mux.HandleFunc("POST /v1/tdl/sync/runs/{run}/inbound", s.handleTDLInbound)
	s.Mux.HandleFunc("POST /v1/tdl/sync/runs/{run}/finish", s.handleTDLFinish)
	s.Mux.HandleFunc("GET /v1/tdl/overview", s.requireAuth(requireSyncManager(s.handleTDLOverview)))
	s.Mux.HandleFunc("GET /v1/tdl/runs/{run}/events", s.requireAuth(requireSyncManager(s.handleTDLRunEvents)))
	s.Mux.HandleFunc("PUT /v1/tdl/settings", s.requireAuth(requireSyncManager(s.handleTDLSettingsPut)))
	s.Mux.HandleFunc("GET /v1/tally/fields", s.requireAuth(requireSyncManager(s.handleTallyFields)))
	s.Mux.HandleFunc("GET /v1/tally/fields/addon-file", s.requireAuth(requireSyncManager(s.handleAddonFieldsFile)))
	s.Mux.HandleFunc("POST /v1/tally/fields", s.requireAuth(requireSyncManager(s.handleTallyFieldAdd)))
	s.Mux.HandleFunc("POST /v1/tally/fields/discover", s.requireAuth(requireSyncManager(s.handleTallyFieldsDiscover)))
	s.Mux.HandleFunc("PUT /v1/tally/fields/{id}", s.requireAuth(requireSyncManager(s.handleTallyFieldPut)))
	s.Mux.HandleFunc("GET /v1/tally/fields/{id}/differences", s.requireAuth(requireSyncManager(s.handleTallyFieldDifferences)))
	s.Mux.HandleFunc("GET /v1/agent/tdl/builds/{id}/artifact", s.handleAgentTDLArtifact)
	s.Mux.HandleFunc("GET /v1/admin/tdl/latest", s.requireAuth(s.handleAdminTDLLatest))
	s.Mux.HandleFunc("GET /v1/admin/tdl/builds/{id}/artifact", s.requireAuth(s.handleAdminTDLArtifact))
	s.Mux.HandleFunc("GET /v1/admin/license", s.requireAuth(requireRoles(rolesAdminOnly, s.handleGetLicense)))
	s.Mux.HandleFunc("POST /v1/admin/license", s.requireAuth(s.handleUploadLicense))
	s.Mux.HandleFunc("GET /v1/admin/policies", s.requireAuth(s.handleAdminPolicies))
	s.Mux.HandleFunc("PUT /v1/admin/policies", s.requireAuth(s.handleAdminPolicies))
	s.Mux.HandleFunc("GET /v1/admin/users", s.requireAuth(requireRoles(rolesManagers, s.handleAdminUsers)))
	s.Mux.HandleFunc("GET /v1/team", s.requireAuth(requireRoles(rolesAnyTenant, s.handleTeam)))
	s.Mux.HandleFunc("POST /v1/admin/users", s.requireAuth(s.handleAdminUsers))
	s.Mux.HandleFunc("PATCH /v1/admin/users/{id}", s.requireAuth(s.handleAdminPatchUser))
	s.Mux.HandleFunc("POST /v1/admin/users/assign-manager", s.requireAuth(requireRoles(rolesAdminOnly, s.handleAdminAssignManager)))
	s.Mux.HandleFunc("GET /v1/admin/agent-keys", s.requireAuth(s.handleAgentKeys))
	s.Mux.HandleFunc("POST /v1/admin/agent-keys", s.requireAuth(s.handleAgentKeys))
	s.Mux.HandleFunc("POST /v1/admin/agent-keys/{id}/revoke", s.requireAuth(s.handleRevokeAgentKey))
	s.Mux.HandleFunc("GET /v1/admin/devices", s.requireAuth(requireRoles(rolesAdminOnly, s.handleAdminDevices)))
	s.Mux.HandleFunc("POST /v1/admin/devices/{id}/revoke", s.requireAuth(s.handleRevokeDevice))
	s.Mux.HandleFunc("POST /v1/admin/fy-split", s.requireAuth(s.handleAdminFYSplit))
	s.Mux.HandleFunc("GET /v1/admin/companies", s.requireAuth(s.handleAdminCompanies))
	s.Mux.HandleFunc("POST /v1/admin/companies", s.requireAuth(s.handleAdminCompanies))
	s.Mux.HandleFunc("POST /v1/admin/companies/{id}/enable-tally-sync", s.requireAuth(s.handleAdminEnableCompanyTallySync))
	s.Mux.HandleFunc("DELETE /v1/admin/companies/{id}", s.requireAuth(s.handleAdminDeleteCompany))

	s.Mux.HandleFunc("POST /v1/sync/heartbeat", s.handleSyncHeartbeat)
	s.Mux.HandleFunc("GET /v1/sync/agent/watermarks", s.handleAgentWatermarks)
	s.Mux.HandleFunc("GET /v1/sync/agent/config", s.handleAgentSyncConfig)
	s.Mux.HandleFunc("POST /v1/sync/agent/fields", s.handleAgentFields)
	s.Mux.HandleFunc("GET /v1/sync/outbox/pending", s.handleOutboxPending)
	s.Mux.HandleFunc("POST /v1/sync/outbox/{txnID}/ack", s.handleOutboxAck)
	s.Mux.HandleFunc("POST /v1/sync/masters/ack", s.handleMasterAck)
	s.Mux.HandleFunc("POST /v1/sync/account-ledgers", s.handleAccountLedgers)
	s.Mux.HandleFunc("POST /v1/sync/tally-lists", s.handleTallyLists)
	s.Mux.HandleFunc("POST /v1/tdl/sync/tally-list", s.handleTDLTallyList)
	s.Mux.HandleFunc("POST /v1/tdl/sync/figures", s.handleTDLFigures)
	s.Mux.HandleFunc("POST /v1/sync/pull", s.handleSyncPull)
	s.Mux.HandleFunc("POST /v1/sync/halt", s.handleSyncHalt)
	s.Mux.HandleFunc("POST /v1/sync/resume", s.requireAuth(s.handleSyncResume))
	s.Mux.HandleFunc("GET /v1/sync/watermarks", s.requireAuth(requireSyncManager(s.handleSyncWatermarks)))
	s.Mux.HandleFunc("GET /v1/sync/conflicts", s.requireAuth(requireSyncManager(s.handleListConflicts)))
	s.Mux.HandleFunc("POST /v1/sync/conflicts/resolve", s.requireAuth(s.handleResolveConflicts))
	s.Mux.HandleFunc("POST /v1/sync/conflicts/{id}/resolve", s.requireAuth(s.handleResolveConflict))
	s.Mux.HandleFunc("GET /v1/sync/dlq", s.requireAuth(requireSyncManager(s.handleListDLQ)))
	s.Mux.HandleFunc("GET /v1/sync/renumbered", s.requireAuth(requireSyncManager(s.handleListRenumbered)))
	s.Mux.HandleFunc("POST /v1/sync/dlq/{id}/retry", s.requireAuth(s.handleRetryDLQ))
	s.Mux.HandleFunc("POST /v1/sync/vouchers/idempotent", s.handleIdempotentVoucherSync)
	s.Mux.HandleFunc("POST /v1/ai/drafts/sales-order", s.requireAuth(requireRoles(rolesCustomers, s.handleAIDraftOrderGrounded)))
	s.Mux.HandleFunc("POST /v1/ai/drafts/receipt", s.requireAuth(requireRoles(rolesCustomers, s.handleAIDraftReceiptGrounded)))
	s.Mux.HandleFunc("GET /v1/ai/proposals", s.requireAuth(requireBackOfficeOrSync(s.handleAIProposals)))
	s.Mux.HandleFunc("POST /v1/ai/proposals/{id}/commit", s.requireAuth(requireBackOfficeOrSync(s.handleCommitAIProposal)))
	s.Mux.HandleFunc("GET /v1/ai/growth-suggestions", s.requireAuth(requireRoles(rolesCustomers, s.handleAIGrowthSuggestions)))
	s.Mux.HandleFunc("POST /v1/ai/sync-triage", s.requireAuth(requireSyncManager(s.handleAISyncTriage)))
	s.Mux.HandleFunc("POST /v1/ai/analytics/query", s.requireAuth(requireRoles(rolesCustomers, s.handleAIAnalyticsQuery)))
	s.Mux.HandleFunc("GET /v1/ai/usage", s.requireAuth(requireRoles(rolesManagers, s.handleAIUsage)))
}

type authedHandler func(w http.ResponseWriter, r *http.Request, claims *auth.Claims)

func (s *Server) requireAuth(fn authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, err := s.Auth.AuthenticateRequest(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if meta, ok := r.Context().Value(reqAuditMetaKey).(*requestAuditMeta); ok && meta != nil {
			meta.UserID = claims.UserID
			meta.CompanyID = claims.CompanyID
			meta.Role = claims.Role
			meta.SupportRequestID = claims.SupportRequestID
		}
		if isDemoCompany(claims.CompanyID) && demoBlockedWrite(r.Method, r.URL.Path) {
			writeError(w, http.StatusForbidden, "not available in the demo workspace")
			return
		}
		fn(w, r, claims)
	}
}

// handleHealth is a liveness check: it answers without touching the database and
// reveals nothing about tenants. Use /readyz to check the database connection.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "service": "orderbeat-backend-api"})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.Pool.Ping(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready"})
}

func (s *Server) handleWorkspaceResolve(w http.ResponseWriter, r *http.Request) {
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if code == "" {
		writeError(w, http.StatusBadRequest, "code query parameter is required")
		return
	}
	var id, legalName, fyLabel, licenseStatus string
	var isReadOnly, retailerEnabled bool
	err := s.Store.Pool.QueryRow(r.Context(), `
		SELECT id::text, legal_name, fy_label, is_read_only, retailer_portal_enabled, license_status
		FROM companies
		WHERE UPPER(workspace_code) = UPPER($1) OR UPPER(code) = UPPER($1)
	`, code).Scan(&id, &legalName, &fyLabel, &isReadOnly, &retailerEnabled, &licenseStatus)
	if err != nil {
		writeError(w, http.StatusNotFound, "workspace not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"company_id":              id,
		"workspace_code":          strings.ToUpper(code),
		"legal_name":              legalName,
		"fy_label":                fyLabel,
		"is_read_only":            isReadOnly,
		"retailer_portal_enabled": retailerEnabled,
		"license_status":          licenseStatus,
	})
}

func (s *Server) handleOTPRequest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PhoneE164 string `json:"phone_e164"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	res, err := s.Auth.RequestOTP(r.Context(), body.PhoneE164)
	if errors.Is(err, auth.ErrTooManyOTP) {
		s.clientError(w, r, http.StatusTooManyRequests, err)
		return
	}
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleOTPVerify(w http.ResponseWriter, r *http.Request) {
	var in auth.VerifyOTPInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	res, err := s.Auth.VerifyOTPAndBind(r.Context(), in)
	if err != nil {
		code := http.StatusUnauthorized
		if errors.Is(err, auth.ErrForbidden) {
			code = http.StatusForbidden
		}
		if errors.Is(err, auth.ErrTooManyOTP) {
			code = http.StatusTooManyRequests
		}
		s.clientError(w, r, code, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var body struct {
		PendingWALCount int  `json:"pending_wal_count"`
		Force           bool `json:"force"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if err := s.Auth.Logout(r.Context(), claims, body.PendingWALCount, body.Force); err != nil {
		if errors.Is(err, auth.ErrWALPendingWarn) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":             "WAL_PENDING_WARNING",
				"message":           err.Error(),
				"pending_wal_count": body.PendingWALCount,
			})
			return
		}
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "LOGGED_OUT"})
}

func (s *Server) handleShiftStart(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var body struct {
		CityName string `json:"city_name"`
		AreaName string `json:"area_name"`
		VanLabel string `json:"van_label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if body.CityName == "" {
		body.CityName = "Bengaluru"
	}
	if body.AreaName == "" {
		body.AreaName = "Indiranagar East"
	}
	shiftID := uuid.NewString()
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			UPDATE field_shifts SET status = 'SHIFT_ENDED', ended_at = NOW()
			WHERE company_id = $1 AND user_id = $2 AND status = 'SHIFT_ACTIVE'
		`, claims.CompanyID, claims.UserID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `
			INSERT INTO field_shifts (id, company_id, user_id, city_name, area_name, van_label, status)
			VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), 'SHIFT_ACTIVE')
		`, shiftID, claims.CompanyID, claims.UserID, body.CityName, body.AreaName, body.VanLabel)
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `
			INSERT INTO auth_login_logs (company_id, user_id, device_id, session_id, action, detail)
			VALUES ($1, $2, $3, $4, 'SHIFT_STARTED', $5)
		`, claims.CompanyID, claims.UserID, claims.DeviceID, claims.SessionID, body.CityName+" -> "+body.AreaName)
		return err
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shift_id": shiftID, "status": "SHIFT_ACTIVE"})
}

func (s *Server) handleShiftEnd(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			UPDATE field_shifts SET status = 'SHIFT_ENDED', ended_at = NOW()
			WHERE company_id = $1 AND user_id = $2 AND status = 'SHIFT_ACTIVE'
		`, claims.CompanyID, claims.UserID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `
			INSERT INTO auth_login_logs (company_id, user_id, device_id, session_id, action, detail)
			VALUES ($1, $2, $3, $4, 'SHIFT_ENDED', 'Shift ended by user')
		`, claims.CompanyID, claims.UserID, claims.DeviceID, claims.SessionID)
		return err
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "SHIFT_ENDED"})
}

func parsePagination(r *http.Request, defaultLimit, maxLimit int) (int, int) {
	q := r.URL.Query()
	limit := defaultLimit
	offset := 0
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			offset = n
		}
	}
	return limit, offset
}

func (s *Server) handleListParties(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	limit, offset := parsePagination(r, 50, 200)
	searchQ := strings.TrimSpace(r.URL.Query().Get("q"))
	type partyDTO struct {
		ID             string           `json:"id"`
		PartyCode      string           `json:"party_code"`
		Name           string           `json:"name"`
		CityName       string           `json:"city_name"`
		AreaName       string           `json:"area_name"`
		CreditLimit    float64          `json:"credit_limit"`
		OpenDue        float64          `json:"open_due"`
		DaysSinceOrder int              `json:"days_since_order"`
		GeoLat         *float64         `json:"geo_lat"`
		GeoLng         *float64         `json:"geo_lng"`
		GeoRadiusM     int              `json:"geo_radius_m"`
		TallyStatus    string           `json:"tally_status"`
		TallyError     string           `json:"tally_error,omitempty"`
		Phone          string           `json:"phone"`
		GSTIN          string           `json:"gstin"`
		StateCode      string           `json:"state_code"`
		PriceList      string           `json:"price_list"`
		ShopType       string           `json:"shop_type"`
		OwnerGroup     string           `json:"owner_group"`
		CreditHold     bool             `json:"credit_hold"`
		CreditHoldNote string           `json:"credit_hold_note"`
		AddressLine1   string           `json:"address_line1"`
		AddressLine2   string           `json:"address_line2"`
		Pincode        string           `json:"pincode"`
		ContactPerson  string           `json:"contact_person"`
		AltPhone       string           `json:"alt_phone"`
		Email          string           `json:"email"`
		PAN            string           `json:"pan"`
		RegType        string           `json:"gst_registration_type"`
		CreditDays     int              `json:"credit_days"`
		ExtraFields    []extraFieldView `json:"extra_fields,omitempty"`
	}
	items := make([]partyDTO, 0)
	var total int
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		viewExtra, err := extraFieldViewer(r.Context(), tx, "parties")
		if err != nil {
			return err
		}
		if err := tx.QueryRow(r.Context(), `
			SELECT count(*)
			FROM parties
			WHERE ($1 = '' OR LOWER(name) LIKE '%' || LOWER($1) || '%' OR LOWER(party_code) LIKE '%' || LOWER($1) || '%' OR LOWER(city_name) LIKE '%' || LOWER($1) || '%'
			       OR LOWER(COALESCE(area_name,'')) LIKE '%' || LOWER($1) || '%'
			       OR COALESCE(phone,'') LIKE '%' || $1 || '%' OR COALESCE(pincode,'') = $1 OR UPPER(COALESCE(gstin,'')) LIKE '%' || UPPER($1) || '%')
		`, searchQ).Scan(&total); err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `
			SELECT id::text, party_code, name, city_name, area_name, credit_limit, open_due, days_since_order, geo_lat, geo_lng, geo_radius_m,
			       tally_status, COALESCE(tally_error,''), COALESCE(phone,''), COALESCE(gstin,''), state_code,
			       COALESCE(price_list,''), COALESCE(shop_type,''), COALESCE(owner_group,''), credit_hold, COALESCE(credit_hold_note,''),
			       COALESCE(address_line1,''), COALESCE(address_line2,''), COALESCE(pincode,''), COALESCE(contact_person,''),
			       COALESCE(alt_phone,''), COALESCE(email,''), COALESCE(pan,''), COALESCE(gst_registration_type,''), credit_days, extra_fields
			FROM parties
			WHERE ($1 = '' OR LOWER(name) LIKE '%' || LOWER($1) || '%' OR LOWER(party_code) LIKE '%' || LOWER($1) || '%' OR LOWER(city_name) LIKE '%' || LOWER($1) || '%'
			       OR LOWER(COALESCE(area_name,'')) LIKE '%' || LOWER($1) || '%'
			       OR COALESCE(phone,'') LIKE '%' || $1 || '%' OR COALESCE(pincode,'') = $1 OR UPPER(COALESCE(gstin,'')) LIKE '%' || UPPER($1) || '%')
			ORDER BY name ASC
			LIMIT $2 OFFSET $3
		`, searchQ, limit, offset)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p partyDTO
			var extra []byte
			if err := rows.Scan(&p.ID, &p.PartyCode, &p.Name, &p.CityName, &p.AreaName, &p.CreditLimit, &p.OpenDue, &p.DaysSinceOrder, &p.GeoLat, &p.GeoLng, &p.GeoRadiusM, &p.TallyStatus, &p.TallyError, &p.Phone, &p.GSTIN, &p.StateCode, &p.PriceList, &p.ShopType, &p.OwnerGroup, &p.CreditHold, &p.CreditHoldNote,
				&p.AddressLine1, &p.AddressLine2, &p.Pincode, &p.ContactPerson, &p.AltPhone, &p.Email, &p.PAN, &p.RegType, &p.CreditDays, &extra); err != nil {
				return err
			}
			p.ExtraFields = viewExtra(extra)
			items = append(items, p)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "limit": limit, "offset": offset})
}

func (s *Server) handleListItems(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	limit, offset := parsePagination(r, 50, 200)
	searchQ := strings.TrimSpace(r.URL.Query().Get("q"))
	type itemDTO struct {
		ID            string           `json:"id"`
		SKU           string           `json:"sku"`
		Name          string           `json:"name"`
		StockGroup    string           `json:"stock_group"`
		GSTRate       float64          `json:"gst_rate"`
		BoxQty        int              `json:"box_qty"`
		WholesaleRate float64          `json:"wholesale_rate"`
		TallyStatus   string           `json:"tally_status"`
		TallyError    string           `json:"tally_error,omitempty"`
		HSNCode       string           `json:"hsn_code"`
		MRP           *float64         `json:"mrp"`
		CostRate      *float64         `json:"cost_rate,omitempty"` // office only
		Barcode       string           `json:"barcode"`
		Brand         string           `json:"brand"`
		ReorderLevel  *float64         `json:"reorder_level"`
		Available     *float64         `json:"available"` // base units; null when Tally has not said
		AvailableText string           `json:"available_text,omitempty"`
		ExtraFields   []extraFieldView `json:"extra_fields,omitempty"`
		itemUnitsView
	}
	seeCost := claims.Role == RoleAdmin || claims.Role == RoleAccountant || claims.Role == RoleSalesMgr
	items := make([]itemDTO, 0)
	var total int
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		viewExtra, err := extraFieldViewer(r.Context(), tx, "stock_items")
		if err != nil {
			return err
		}
		// The catalogue is small (hundreds of items): load it and rank in memory
		// so short names and typos match (roadmap item 15).
		rows, err := tx.Query(r.Context(), `
			SELECT si.id::text, si.sku, si.name, si.stock_group, si.gst_rate, si.box_qty, si.wholesale_rate,
			       si.tally_status, COALESCE(si.tally_error,''), COALESCE(si.hsn_code,''),
			       si.mrp::float8, si.cost_rate::float8, COALESCE(si.barcode,''), COALESCE(si.brand,''), si.reorder_level::float8, si.extra_fields, item_available(si.id)::float8, `+itemUnitColumnsSQL+`
			FROM stock_items si ORDER BY si.name ASC
		`)
		if err != nil {
			return err
		}
		var all []itemDTO
		for rows.Next() {
			var it itemDTO
			var extra []byte
			var su scannedItemUnits
			if err := rows.Scan(append([]any{&it.ID, &it.SKU, &it.Name, &it.StockGroup, &it.GSTRate, &it.BoxQty, &it.WholesaleRate, &it.TallyStatus, &it.TallyError, &it.HSNCode,
				&it.MRP, &it.CostRate, &it.Barcode, &it.Brand, &it.ReorderLevel, &extra, &it.Available}, su.dest()...)...); err != nil {
				rows.Close()
				return err
			}
			if !seeCost {
				it.CostRate = nil
			}
			it.itemUnitsView = su.view(it.BoxQty)
			if it.Available != nil {
				it.AvailableText = it.itemUnitsView.format(*it.Available)
			}
			it.ExtraFields = viewExtra(extra)
			all = append(all, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		// A scanned barcode finds its one item.
		if searchQ != "" && reBarcode.MatchString(searchQ) {
			for _, it := range all {
				if it.Barcode == searchQ {
					all = []itemDTO{it}
					searchQ = ""
					break
				}
			}
		}
		if searchQ != "" {
			aliases, err := itemAliasNames(r.Context(), tx)
			if err != nil {
				return err
			}
			docs := make([]search.Doc, len(all))
			byID := map[string]itemDTO{}
			for i, it := range all {
				docs[i] = search.Doc{ID: it.ID, Names: append([]string{it.Name, it.SKU, it.StockGroup, it.Brand}, aliases[it.SKU]...)}
				byID[it.ID] = it
			}
			ranked := search.Rank(searchQ, docs, 0)
			all = all[:0]
			for _, id := range ranked {
				all = append(all, byID[id])
			}
		}
		total = len(all)
		if offset < len(all) {
			end := offset + limit
			if end > len(all) {
				end = len(all)
			}
			items = append(items, all[offset:end]...)
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "limit": limit, "offset": offset})
}

func (s *Server) handleListVouchers(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	limit, offset := parsePagination(r, 50, 200)
	q := r.URL.Query()
	fromDate := strings.TrimSpace(q.Get("from"))
	toDate := strings.TrimSpace(q.Get("to"))
	vType := strings.TrimSpace(q.Get("type"))
	syncStatus := strings.TrimSpace(q.Get("sync_status"))
	wfState := strings.TrimSpace(q.Get("workflow_state"))
	searchQ := strings.TrimSpace(q.Get("q"))

	type voucherDTO struct {
		ID            string  `json:"id"`
		AppSyncTxnID  string  `json:"app_sync_txn_id"`
		VoucherType   string  `json:"voucher_type"`
		VoucherNumber string  `json:"voucher_number"`
		VoucherDate   string  `json:"voucher_date"`
		PartyName     string  `json:"party_name"`
		WorkflowState string  `json:"workflow_state"`
		SyncStatus    string  `json:"sync_status"`
		OriginMode    string  `json:"origin_mode"`
		NetAmount     float64 `json:"net_amount"`
		Billing       string  `json:"billing"`      // orders: '' | PART | BILLED | CLOSED
		OrderNumber   string  `json:"order_number"` // invoices: the order billed; credit notes: the invoice
		MadeHere      bool    `json:"made_here"`    // an invoice or credit note made in OrderBeat
	}
	items := make([]voucherDTO, 0)
	var total int
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		// Reps see their own vouchers and managers their team's. Delivery and warehouse
		// staff keep the full list because they dispatch every rep's invoices.
		var scopeArg any
		if claims.Role == RoleFieldRep || claims.Role == RoleSalesMgr {
			scope, err := resolveDataScope(r.Context(), tx, claims)
			if err != nil {
				return err
			}
			scopeArg = scope.Arg()
		}
		if err := tx.QueryRow(r.Context(), `
			SELECT count(*)
			FROM vouchers v
			LEFT JOIN parties p ON p.id = v.party_id
			WHERE ($1 = '' OR v.voucher_date >= $1::date)
			  AND ($2 = '' OR v.voucher_date <= $2::date)
			  AND ($3 = '' OR v.voucher_type = ANY(string_to_array($3, ',')))
			  AND ($4 = '' OR v.sync_status = $4)
			  AND ($5 = '' OR v.workflow_state = $5)
			  AND ($6 = '' OR LOWER(v.voucher_number) LIKE '%' || LOWER($6) || '%' OR LOWER(COALESCE(p.name,'')) LIKE '%' || LOWER($6) || '%')
			  AND ($7::text[] IS NULL OR v.created_by::text = ANY($7::text[]))
		`, fromDate, toDate, vType, syncStatus, wfState, searchQ, scopeArg).Scan(&total); err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `
			SELECT v.id::text, v.app_sync_txn_id, v.voucher_type, v.voucher_number, v.voucher_date::text,
			       COALESCE(p.name, ''), v.workflow_state, v.sync_status, v.origin_mode, v.net_amount,
			       `+orderBillingSQL+`, COALESCE(o.voucher_number, ''), `+madeHereSQL+`
			FROM vouchers v
			LEFT JOIN parties p ON p.id = v.party_id
			LEFT JOIN vouchers o ON o.id = v.order_id
			WHERE ($1 = '' OR v.voucher_date >= $1::date)
			  AND ($2 = '' OR v.voucher_date <= $2::date)
			  AND ($3 = '' OR v.voucher_type = ANY(string_to_array($3, ',')))
			  AND ($4 = '' OR v.sync_status = $4)
			  AND ($5 = '' OR v.workflow_state = $5)
			  AND ($6 = '' OR LOWER(v.voucher_number) LIKE '%' || LOWER($6) || '%' OR LOWER(COALESCE(p.name,'')) LIKE '%' || LOWER($6) || '%')
			  AND ($9::text[] IS NULL OR v.created_by::text = ANY($9::text[]))
			ORDER BY v.voucher_date DESC, v.created_at DESC LIMIT $7 OFFSET $8
		`, fromDate, toDate, vType, syncStatus, wfState, searchQ, limit, offset, scopeArg)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v voucherDTO
			if err := rows.Scan(&v.ID, &v.AppSyncTxnID, &v.VoucherType, &v.VoucherNumber, &v.VoucherDate, &v.PartyName, &v.WorkflowState, &v.SyncStatus, &v.OriginMode, &v.NetAmount, &v.Billing, &v.OrderNumber, &v.MadeHere); err != nil {
				return err
			}
			items = append(items, v)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "limit": limit, "offset": offset})
}

func (s *Server) handleGetLicense(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var licenseID, mode, planTier string
	var maxCompanies, maxUsers, activeUsers int
	var issuedAt, expiresAt, lastVerified time.Time
	var graceDays int
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_ = tx.QueryRow(r.Context(), `SELECT count(*) FROM users WHERE company_id = $1 AND status = 'ACTIVE'`, claims.CompanyID).Scan(&activeUsers)
		return tx.QueryRow(r.Context(), `
			SELECT license_id, deployment_mode, plan_tier, max_companies, max_active_users, issued_at, expires_at, grace_period_days, last_verified_at
			FROM tenant_licenses
			WHERE company_id = $1
			ORDER BY created_at DESC
			LIMIT 1
		`, claims.CompanyID).Scan(&licenseID, &mode, &planTier, &maxCompanies, &maxUsers, &issuedAt, &expiresAt, &graceDays, &lastVerified)
	})
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":             "UNCONFIGURED_DEV",
			"active_users_count": activeUsers,
		})
		return
	}
	status, evalErr := licensing.EvaluateStatus(licensing.Payload{
		ExpiresAt:       expiresAt,
		GracePeriodDays: graceDays,
	}, time.Now().UTC(), lastVerified)
	writeJSON(w, http.StatusOK, map[string]any{
		"license_id":         licenseID,
		"deployment_mode":    mode,
		"plan_tier":          planTier,
		"max_companies":      maxCompanies,
		"max_active_users":   maxUsers,
		"active_users_count": activeUsers,
		"expires_at":         expiresAt,
		"grace_period_days":  graceDays,
		"status":             status,
		"warning":            errString(evalErr),
	})
}

func (s *Server) handleUploadLicense(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "ADMIN" {
		writeError(w, http.StatusForbidden, "admin role required to manage license")
		return
	}
	if len(s.LicensePubKey) != ed25519.PublicKeySize {
		writeError(w, http.StatusInternalServerError, "LICENSE_PUBLIC_KEY_B64 is not configured on server")
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Token) == "" {
		writeError(w, http.StatusBadRequest, "signed license token is required")
		return
	}
	p, err := licensing.VerifyToken(s.LicensePubKey, body.Token)
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	if p.CompanyID != "" && p.CompanyID != claims.CompanyID {
		writeError(w, http.StatusForbidden, "license company_id mismatch")
		return
	}
	status, evalErr := licensing.EvaluateStatus(*p, time.Now().UTC(), time.Time{})
	if evalErr != nil {
		s.clientError(w, r, http.StatusForbidden, evalErr)
		return
	}
	entJSON, _ := json.Marshal(p.Entitlements)
	err = s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			INSERT INTO tenant_licenses (
				company_id, license_id, deployment_mode, plan_tier, tally_company_guid,
				hardware_fingerprint, max_companies, max_active_users, entitlements, ai_key_mode,
				raw_signed_token, issued_at, expires_at, grace_period_days, last_verified_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10,$11,$12,$13,$14,NOW())
			ON CONFLICT (license_id) DO UPDATE SET
				raw_signed_token = EXCLUDED.raw_signed_token,
				expires_at = EXCLUDED.expires_at,
				last_verified_at = NOW()
		`, claims.CompanyID, p.LicenseID, p.DeploymentMode, p.PlanTier, p.TallyCompanyGUID,
			p.HardwareFingerprint, p.MaxCompanies, p.MaxActiveUsers, string(entJSON), p.AIKeyMode,
			body.Token, p.IssuedAt, p.ExpiresAt, p.GracePeriodDays)
		if err != nil {
			return err
		}
		readOnly := status == licensing.StatusReadOnlyExpired
		_, err = tx.Exec(r.Context(), `
			UPDATE companies SET license_status = $2, is_read_only = $3 WHERE id = $1
		`, claims.CompanyID, status, readOnly)
		if err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "LICENSE_UPDATED", "TENANT_LICENSE", p.LicenseID, map[string]any{
			"deployment_mode": p.DeploymentMode,
			"status":          status,
			"expires_at":      p.ExpiresAt,
		})
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"license_id": p.LicenseID,
		"status":     status,
		"expires_at": p.ExpiresAt,
	})
}

func (s *Server) handleSyncHeartbeat(w http.ResponseWriter, r *http.Request) {
	var hb struct {
		CompanyID   string `json:"company_id"`
		CompanyGUID string `json:"company_guid"`
		LastAlterID int64  `json:"last_alter_id"`
		Timestamp   string `json:"timestamp"`
	}
	if err := json.NewDecoder(r.Body).Decode(&hb); err != nil {
		writeError(w, http.StatusBadRequest, "invalid heartbeat payload")
		return
	}
	// The key decides the company: a key from one company cannot move another's position.
	companyID, ok := s.resolveAgentCompany(r, hb.CompanyID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid agent token")
		return
	}
	hb.CompanyID = companyID
	var latest int64
	err := s.Store.WithTenantTx(r.Context(), hb.CompanyID, func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `
			INSERT INTO sync_stream_watermarks (company_id, stream_name, last_alter_id, updated_at)
			VALUES ($1, 'HEARTBEAT', $2, NOW())
			ON CONFLICT (company_id, stream_name)
			DO UPDATE SET last_alter_id = GREATEST(sync_stream_watermarks.last_alter_id, EXCLUDED.last_alter_id), updated_at = NOW()
			RETURNING last_alter_id
		`, hb.CompanyID, hb.LastAlterID).Scan(&latest)
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	log.Printf("[SYNC_HEARTBEAT] company=%s guid=%s alter_id=%d", hb.CompanyID, hb.CompanyGUID, latest)
	writeJSON(w, http.StatusOK, map[string]any{"status": "acknowledged", "latest_alter_id": latest})
}

func (s *Server) handleIdempotentVoucherSync(w http.ResponseWriter, r *http.Request) {
	// Accepts either a connector key (for the company it belongs to) or a person's sign-in.
	var companyID, actorUserID string
	var v struct {
		CompanyID     string         `json:"company_id"`
		AppSyncTxnID  string         `json:"app_sync_txn_id"`
		VoucherType   string         `json:"voucher_type"`
		VoucherNumber string         `json:"voucher_number"`
		VoucherDate   string         `json:"voucher_date"`
		NetAmount     float64        `json:"net_amount"`
		OriginMode    string         `json:"origin_mode"`
		Payload       map[string]any `json:"payload"`
	}
	if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid voucher json")
		return
	}
	if id, ok := s.resolveAgentCompany(r, v.CompanyID); ok {
		companyID = id
	} else {
		claims, err := s.Auth.AuthenticateRequest(r)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		allowed := false
		for _, role := range rolesCustomers {
			allowed = allowed || claims.Role == role
		}
		if !allowed {
			writeError(w, http.StatusForbidden, "your role does not have access to this action")
			return
		}
		companyID = claims.CompanyID
		actorUserID = claims.UserID
	}
	txnID := strings.TrimSpace(v.AppSyncTxnID)
	if txnID == "" {
		txnID = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	if txnID == "" {
		writeError(w, http.StatusBadRequest, "app_sync_txn_id required")
		return
	}
	if v.VoucherType == "" {
		v.VoucherType = "SALES_ORDER"
	}
	if v.VoucherNumber == "" {
		v.VoucherNumber = "SO/" + txnID
	}
	if v.VoucherDate == "" {
		v.VoucherDate = db.Today()
	}
	if v.OriginMode == "" {
		v.OriginMode = "MANUAL"
	}

	var resp struct {
		AppSyncTxnID string `json:"app_sync_txn_id"`
		Status       string `json:"status"`
		RemoteID     string `json:"remote_id"`
		AlterID      int64  `json:"alter_id"`
		Idempotent   bool   `json:"idempotent_replay"`
	}
	resp.AppSyncTxnID = txnID

	err := s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		// Check if already persisted (idempotent replay).
		var existingRemote string
		var existingAlter *int64
		var existingStatus string
		err := tx.QueryRow(r.Context(), `
			SELECT COALESCE(tally_remote_id, ''), tally_alter_id, sync_status
			FROM vouchers WHERE company_id = $1 AND app_sync_txn_id = $2
		`, companyID, txnID).Scan(&existingRemote, &existingAlter, &existingStatus)
		if err == nil {
			resp.Status = existingStatus
			resp.RemoteID = existingRemote
			if existingAlter != nil {
				resp.AlterID = *existingAlter
			}
			resp.Idempotent = true
			return nil
		}

		// Allocate next monotonic alter_id per company stream.
		var nextAlter int64
		if err := tx.QueryRow(r.Context(), `
			INSERT INTO sync_stream_watermarks (company_id, stream_name, last_alter_id, updated_at)
			VALUES ($1, 'VCH_OUTBOX', 48964, NOW())
			ON CONFLICT (company_id, stream_name)
			DO UPDATE SET last_alter_id = sync_stream_watermarks.last_alter_id + 1, updated_at = NOW()
			RETURNING last_alter_id
		`, companyID).Scan(&nextAlter); err != nil {
			return err
		}

		remoteID := fmt.Sprintf("TALLY-REM-%d", nextAlter)
		_, err = tx.Exec(r.Context(), `
			INSERT INTO vouchers (
				company_id, app_sync_txn_id, tally_remote_id, tally_alter_id,
				voucher_type, voucher_number, voucher_date,
				workflow_state, sync_status, origin_mode, net_amount, created_by
			) VALUES ($1, $2, $3, $4, $5, $6, $7::date, 'COMMITTED', 'SYNCED', $8, $9, NULLIF($10, '')::uuid)
		`, companyID, txnID, remoteID, nextAlter, v.VoucherType, v.VoucherNumber, v.VoucherDate, v.OriginMode, v.NetAmount, actorUserID)
		if err != nil {
			return err
		}

		resp.Status = "SYNCED"
		resp.RemoteID = remoteID
		resp.AlterID = nextAlter
		resp.Idempotent = false
		return db.LogAudit(r.Context(), tx, companyID, actorUserID, "VOUCHER_SYNCED", "VOUCHER", txnID, map[string]any{
			"remote_id": remoteID,
			"alter_id":  nextAlter,
		})
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// newMediaStore picks S3 when MEDIA_S3_BUCKET is set. Production without a bucket
// still starts (so a deploy does not hard-fail) but logs loudly, because local
// files are lost whenever the container is replaced.
func newMediaStore(cfg config.Config) media.Store {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := media.New(ctx, cfg.MediaS3Bucket, cfg.MediaS3Prefix, cfg.MediaDir)
	if err != nil {
		slog.Error("media S3 unavailable, falling back to local disk", "error", err)
		return &media.LocalStore{Dir: cfg.MediaDir}
	}
	if !cfg.IsDev() && cfg.MediaS3Bucket == "" {
		slog.Warn("MEDIA_S3_BUCKET is not set: uploaded photos are stored on local disk and will be lost on redeploy", "dir", cfg.MediaDir)
	}
	return st
}

package httpapi

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/config"
	"github.com/orderbeat/backend-api/backend/internal/db"
	"github.com/orderbeat/backend-api/backend/internal/licensing"
)

func setupTestServer(t *testing.T) (*Server, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	cfg := config.Load()
	cfg.AppEnv = "dev"
	cfg.LicensePublicKeyB64 = base64.StdEncoding.EncodeToString(pub)
	cfg.LicensePrivateKeyB64 = base64.StdEncoding.EncodeToString(priv)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	store, err := db.New(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Skipf("postgres not reachable for integration test: %v", err)
	}
	t.Cleanup(store.Close)

	return NewServer(cfg, store), priv
}

func doReq(t *testing.T, h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func loginUser(t *testing.T, h http.Handler, workspaceCode, phone string) string {
	t.Helper()
	rec := doReq(t, h, http.MethodPost, "/v1/auth/otp/request", "", map[string]string{"phone_e164": phone})
	if rec.Code != http.StatusOK {
		t.Fatalf("otp request failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, h, http.MethodPost, "/v1/auth/otp/verify", "", map[string]string{
		"workspace_code":     workspaceCode,
		"phone_e164":         phone,
		"otp_code":           "849201",
		"device_fingerprint": "test-device-" + workspaceCode,
		"device_label":       "Integration Test Pixel 7",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("otp verify failed: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.AccessToken == "" {
		t.Fatalf("missing access_token in %s", rec.Body.String())
	}
	return out.AccessToken
}

func TestWorkspaceRLSIsolationAndAuthLifecycle(t *testing.T) {
	srv, priv := setupTestServer(t)
	h := srv.Handler()

	// 1. Workspace code resolution
	rec := doReq(t, h, http.MethodGet, "/v1/workspace/resolve?code=ACME26", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("workspace resolve failed: %d %s", rec.Code, rec.Body.String())
	}

	// 2. Login Tenant 1 Rep and Tenant 2 Admin -> verify RLS isolation on /v1/parties
	t1RepToken := loginUser(t, h, "ACME26", "+91-98450-11204")
	t2AdminToken := loginUser(t, h, "SISTERS26", "+91-98451-99001")

	rec1 := doReq(t, h, http.MethodGet, "/v1/parties", t1RepToken, nil)
	if rec1.Code != http.StatusOK {
		t.Fatalf("tenant1 parties failed: %d %s", rec1.Code, rec1.Body.String())
	}
	var p1 struct {
		Items []struct {
			Name string `json:"name"`
		} `json:"items"`
	}
	_ = json.Unmarshal(rec1.Body.Bytes(), &p1)
	if len(p1.Items) != 2 {
		t.Fatalf("expected 2 parties for Tenant 1, got %d (%s)", len(p1.Items), rec1.Body.String())
	}

	rec2 := doReq(t, h, http.MethodGet, "/v1/parties", t2AdminToken, nil)
	var p2 struct {
		Items []struct {
			Name string `json:"name"`
		} `json:"items"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &p2)
	if len(p2.Items) != 1 || p2.Items[0].Name != "Chamundi Traders" {
		t.Fatalf("expected 1 party (Chamundi Traders) for Tenant 2, got %+v", p2.Items)
	}

	// 3. Shift lifecycle + Logout WAL guard
	shiftRec := doReq(t, h, http.MethodPost, "/v1/shifts/start", t1RepToken, map[string]string{
		"city_name": "Bengaluru",
		"area_name": "Indiranagar East",
	})
	if shiftRec.Code != http.StatusOK {
		t.Fatalf("shift start failed: %d %s", shiftRec.Code, shiftRec.Body.String())
	}

	// Logout with pending WAL=2 and force=false must warn (409) and keep session active.
	warnRec := doReq(t, h, http.MethodPost, "/v1/auth/logout", t1RepToken, map[string]any{
		"pending_wal_count": 2,
		"force":             false,
	})
	if warnRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 WAL_PENDING_WARNING, got %d %s", warnRec.Code, warnRec.Body.String())
	}

	// Force logout revokes session -> subsequent /v1/parties must return 401.
	logoutRec := doReq(t, h, http.MethodPost, "/v1/auth/logout", t1RepToken, map[string]any{
		"pending_wal_count": 2,
		"force":             true,
	})
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on forced logout, got %d %s", logoutRec.Code, logoutRec.Body.String())
	}
	afterLogout := doReq(t, h, http.MethodGet, "/v1/parties", t1RepToken, nil)
	if afterLogout.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout session revocation, got %d", afterLogout.Code)
	}

	// 4. License upload RBAC & Ed25519 verification
	t1RepToken2 := loginUser(t, h, "ACME26", "+91-98450-11204")
	t1AdminToken := loginUser(t, h, "ACME26", "+91-98450-44003")

	licTok, err := licensing.SignPayload(priv, licensing.Payload{
		LicenseID:       "LIC-TEST-" + uuid.NewString()[:8],
		CompanyID:       "00000000-0000-0000-0000-000000000001",
		CustomerName:    "Acme Distribution Pvt Ltd",
		DeploymentMode:  licensing.ModeOnPremConnected,
		PlanTier:        "GROWTH",
		MaxCompanies:    2,
		MaxActiveUsers:  25,
		Entitlements:    map[string]bool{"ai_enabled": true},
		AIKeyMode:       "MANAGED_GATEWAY",
		IssuedAt:        time.Now().UTC().Add(-time.Hour),
		ExpiresAt:       time.Now().UTC().Add(30 * 24 * time.Hour),
		GracePeriodDays: 14,
	})
	if err != nil {
		t.Fatalf("sign license: %v", err)
	}

	// Non-admin rejected
	nonAdmRec := doReq(t, h, http.MethodPost, "/v1/admin/license", t1RepToken2, map[string]string{"token": licTok})
	if nonAdmRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for FIELD_REP uploading license, got %d", nonAdmRec.Code)
	}

	// Admin accepted
	admRec := doReq(t, h, http.MethodPost, "/v1/admin/license", t1AdminToken, map[string]string{"token": licTok})
	if admRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for ADMIN uploading license, got %d %s", admRec.Code, admRec.Body.String())
	}

	// 5. Idempotent voucher sync & AI Draft Sales Order
	txnID := "txn-it-" + uuid.NewString()[:8]
	vBody := map[string]any{
		"app_sync_txn_id": txnID,
		"voucher_type":    "SALES_ORDER",
		"voucher_number":  "SO/26-27/" + txnID,
		"net_amount":      14160,
	}
	s1 := doReq(t, h, http.MethodPost, "/v1/sync/vouchers/idempotent", t1RepToken2, vBody)
	s2 := doReq(t, h, http.MethodPost, "/v1/sync/vouchers/idempotent", t1RepToken2, vBody)
	if s1.Code != http.StatusOK || s2.Code != http.StatusOK {
		t.Fatalf("sync failed: %d / %d", s1.Code, s2.Code)
	}
	var sr1, sr2 struct {
		RemoteID   string `json:"remote_id"`
		Idempotent bool   `json:"idempotent_replay"`
	}
	_ = json.Unmarshal(s1.Body.Bytes(), &sr1)
	_ = json.Unmarshal(s2.Body.Bytes(), &sr2)
	if sr1.Idempotent || !sr2.Idempotent || sr1.RemoteID != sr2.RemoteID {
		t.Fatalf("idempotency mismatch: first=%+v second=%+v", sr1, sr2)
	}

	// Unauthenticated AI drafting must be refused, even with a company_id in the body.
	anonAI := doReq(t, h, http.MethodPost, "/v1/ai/drafts/sales-order", "", map[string]string{
		"company_id":  "00000000-0000-0000-0000-000000000001",
		"prompt_text": "10 box premium tea",
	})
	if anonAI.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous AI draft must be 401, got %d %s", anonAI.Code, anonAI.Body.String())
	}
	aiRec := doReq(t, h, http.MethodPost, "/v1/ai/drafts/sales-order", t1RepToken2, map[string]string{
		"prompt_text": "10 box premium tea",
	})
	if aiRec.Code != http.StatusOK {
		t.Fatalf("ai draft failed: %d %s", aiRec.Code, aiRec.Body.String())
	}
	var aiOut struct {
		NeedsRep    bool `json:"needs_rep"`
		PricedLines []struct {
			SKU   string  `json:"sku"`
			Boxes float64 `json:"boxes"`
		} `json:"priced_lines"`
	}
	_ = json.Unmarshal(aiRec.Body.Bytes(), &aiOut)
	// The item and quantity are read; the shop was not named, so a person must pick it.
	if !aiOut.NeedsRep || len(aiOut.PricedLines) != 1 || aiOut.PricedLines[0].SKU != "SKU-TEA-500" || aiOut.PricedLines[0].Boxes != 10 {
		t.Fatalf("unexpected AI draft response: %s", aiRec.Body.String())
	}
}

func TestPhase2OrdersGeofenceConflictsDLQAndSeatCap(t *testing.T) {
	srv, _ := setupTestServer(t)
	h := srv.Handler()

	repToken := loginUser(t, h, "ACME26", "+91-98450-11204")
	mgrToken := loginUser(t, h, "ACME26", "+91-98450-22001")
	adminToken := loginUser(t, h, "ACME26", "+91-98450-44003")

	// 1. Geofence block (>150m from Sharma General Stores 12.978369, 77.640836)
	blocked := doReq(t, h, http.MethodPost, "/v1/orders", repToken, map[string]any{
		"app_sync_txn_id": "txn-geo-block-" + uuid.NewString()[:6],
		"party_id":        "30000000-0000-0000-0000-000000000001",
		"rep_lat":         12.982000,
		"rep_lng":         77.640836,
		"lines":           []map[string]any{{"sku": "SKU-TEA-500", "boxes": 2}},
	})
	if blocked.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 geofence block, got %d %s", blocked.Code, blocked.Body.String())
	}

	// 2. Shop Closed without photo proof -> 422
	closedNoPhoto := doReq(t, h, http.MethodPost, "/v1/visits", repToken, map[string]any{
		"party_id": "30000000-0000-0000-0000-000000000001",
		"geo_lat":  12.978369,
		"geo_lng":  77.640836,
		"outcome":  "SHOP_CLOSED",
	})
	if closedNoPhoto.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 SHOP_CLOSED_PHOTO_REQUIRED, got %d %s", closedNoPhoto.Code, closedNoPhoto.Body.String())
	}

	// 3. Inside perimeter order for Lakshmi Super Market (credit_limit=60000, open_due=68500 -> PENDING_APPROVAL)
	orderTxn := "txn-p2-" + uuid.NewString()[:8]
	ordRec := doReq(t, h, http.MethodPost, "/v1/orders", repToken, map[string]any{
		"app_sync_txn_id": orderTxn,
		"party_id":        "30000000-0000-0000-0000-000000000002",
		"rep_lat":         12.975200,
		"rep_lng":         77.644100,
		"lines":           []map[string]any{{"sku": "SKU-TEA-500", "boxes": 10}},
	})
	if ordRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 created order, got %d %s", ordRec.Code, ordRec.Body.String())
	}
	var ordOut struct {
		VoucherID     string  `json:"voucher_id"`
		WorkflowState string  `json:"workflow_state"`
		NetAmount     float64 `json:"net_amount"`
	}
	_ = json.Unmarshal(ordRec.Body.Bytes(), &ordOut)
	if ordOut.WorkflowState != "PENDING_APPROVAL" || ordOut.NetAmount != 14160 {
		t.Fatalf("expected PENDING_APPROVAL & 14160 net, got %+v", ordOut)
	}

	// Manager approves -> COMMITTED + QUEUED_OUTBOX
	apprRec := doReq(t, h, http.MethodPost, "/v1/vouchers/"+ordOut.VoucherID+"/approve", mgrToken, nil)
	if apprRec.Code != http.StatusOK {
		t.Fatalf("approve failed: %d %s", apprRec.Code, apprRec.Body.String())
	}

	// 4. AGENT_LAN pulls conflict delta -> quarantine -> Manager/Admin resolves KEPT_APP
	pullRec := doReq(t, h, http.MethodPost, "/v1/sync/pull", srv.Cfg.AgentLANToken, map[string]any{
		"company_id":       "00000000-0000-0000-0000-000000000001",
		"stream_name":      "VCH_SALES_ORDER",
		"app_sync_txn_id":  orderTxn,
		"tally_remote_id":  "TALLY-CONF-99",
		"tally_alter_id":   49050,
		"tally_net_amount": 15000,
		"tally_snapshot":   map[string]any{"net_amount": 15000},
	})
	if pullRec.Code != http.StatusOK {
		t.Fatalf("sync pull failed: %d %s", pullRec.Code, pullRec.Body.String())
	}
	var pullOut struct {
		Quarantined bool   `json:"quarantined"`
		ConflictID  string `json:"conflict_id"`
	}
	_ = json.Unmarshal(pullRec.Body.Bytes(), &pullOut)
	if !pullOut.Quarantined || pullOut.ConflictID == "" {
		t.Fatalf("expected conflict quarantine, got %s", pullRec.Body.String())
	}

	resRec := doReq(t, h, http.MethodPost, "/v1/sync/conflicts/"+pullOut.ConflictID+"/resolve", adminToken, map[string]string{
		"resolution": "KEPT_APP",
	})
	if resRec.Code != http.StatusOK {
		t.Fatalf("conflict resolve failed: %d %s", resRec.Code, resRec.Body.String())
	}
	resumedAfterConflict := doReq(t, h, http.MethodPost, "/v1/sync/resume", adminToken, nil)
	if resumedAfterConflict.Code != http.StatusOK {
		t.Fatalf("sync resume after conflict failed: %d %s", resumedAfterConflict.Code, resumedAfterConflict.Body.String())
	}

	// 5. Outbox ack FAILED_DLQ -> trips sync_halted -> DLQ retry -> Resume
	ackFail := doReq(t, h, http.MethodPost, "/v1/sync/outbox/"+orderTxn+"/ack", srv.Cfg.AgentLANToken, map[string]any{
		"company_id":      "00000000-0000-0000-0000-000000000001",
		"status":          "FAILED_DLQ",
		"error_code":      "LEDGER_NOT_FOUND",
		"error_detail":    "Ledger 'Lakshmi Super Market' does not exist!",
		"suggested_alias": "Lakshmi Super Market",
	})
	if ackFail.Code != http.StatusOK {
		t.Fatalf("ack FAILED_DLQ failed: %d %s", ackFail.Code, ackFail.Body.String())
	}
	dlqRec := doReq(t, h, http.MethodGet, "/v1/sync/dlq", mgrToken, nil)
	if dlqRec.Code != http.StatusOK {
		t.Fatalf("list dlq failed: %d %s", dlqRec.Code, dlqRec.Body.String())
	}
	var dlqList struct {
		Items []struct {
			ID           string `json:"id"`
			AppSyncTxnID string `json:"app_sync_txn_id"`
			Status       string `json:"status"`
		} `json:"items"`
	}
	_ = json.Unmarshal(dlqRec.Body.Bytes(), &dlqList)
	for _, d := range dlqList.Items {
		if d.Status == "FAILED_DLQ" {
			_ = doReq(t, h, http.MethodPost, "/v1/sync/dlq/"+d.ID+"/retry", adminToken, nil)
		}
	}
	resumedAfterDLQ := doReq(t, h, http.MethodPost, "/v1/sync/resume", adminToken, nil)
	if resumedAfterDLQ.Code != http.StatusOK {
		t.Fatalf("sync resume after dlq failed: %d %s", resumedAfterDLQ.Code, resumedAfterDLQ.Body.String())
	}

	// 6. Policies & Route Optimizer & Analytics Summary
	polRec := doReq(t, h, http.MethodGet, "/v1/admin/policies", adminToken, nil)
	optRec := doReq(t, h, http.MethodPost, "/v1/routes/optimize", mgrToken, map[string]string{"city_name": "Bengaluru", "objective": "RECENCY"})
	sumRec := doReq(t, h, http.MethodGet, "/v1/analytics/summary", mgrToken, nil)
	if polRec.Code != http.StatusOK || optRec.Code != http.StatusOK || sumRec.Code != http.StatusOK {
		t.Fatalf("ops/admin reads failed: pol=%d opt=%d sum=%d", polRec.Code, optRec.Code, sumRec.Code)
	}
}

func TestPhase3AICoPilotDraftsTriageAndDatedFilters(t *testing.T) {
	srv, _ := setupTestServer(t)
	h := srv.Handler()

	mgrToken := loginUser(t, h, "ACME26", "+91-98450-22001")

	// 1. AI Draft Receipt Agst Ref proposal
	rcpRec := doReq(t, h, http.MethodPost, "/v1/ai/drafts/receipt", mgrToken, map[string]string{
		"prompt_text": "Received 25000 UPI from Sharma Stores against oldest bill",
	})
	if rcpRec.Code != http.StatusOK {
		t.Fatalf("ai receipt draft failed: %d %s", rcpRec.Code, rcpRec.Body.String())
	}

	// 2. AI Growth & Reorder-Gap Radar
	grRec := doReq(t, h, http.MethodGet, "/v1/ai/growth-suggestions", mgrToken, nil)
	if grRec.Code != http.StatusOK {
		t.Fatalf("growth suggestions failed: %d %s", grRec.Code, grRec.Body.String())
	}

	// 3. AI Sync Doctor Triage
	trRec := doReq(t, h, http.MethodPost, "/v1/ai/sync-triage", mgrToken, nil)
	if trRec.Code != http.StatusOK {
		t.Fatalf("sync triage failed: %d %s", trRec.Code, trRec.Body.String())
	}

	// 4. AI Conversational Analytics Query + Pinning + Usage Ledger
	aqRec := doReq(t, h, http.MethodPost, "/v1/ai/analytics/query", mgrToken, map[string]string{
		"prompt_text": "Compare Indiranagar East vs Koramangala",
	})
	if aqRec.Code != http.StatusOK {
		t.Fatalf("analytics query failed: %d %s", aqRec.Code, aqRec.Body.String())
	}
	pinRec := doReq(t, h, http.MethodPost, "/v1/analytics/pins", mgrToken, map[string]any{
		"title":        "AI Territory Comparison",
		"chart_type":   "DONUT",
		"summary_text": "Indiranagar East lead",
	})
	if pinRec.Code != http.StatusCreated && pinRec.Code != http.StatusOK {
		t.Fatalf("pin chart failed: %d %s", pinRec.Code, pinRec.Body.String())
	}
	// Pinning the same card again must not create a duplicate.
	pinAgain := doReq(t, h, http.MethodPost, "/v1/analytics/pins", mgrToken, map[string]any{
		"title":        "AI Territory Comparison",
		"chart_type":   "DONUT",
		"summary_text": "Indiranagar East lead",
	})
	var pinOut struct {
		AlreadyPinned bool `json:"already_pinned"`
	}
	_ = json.Unmarshal(pinAgain.Body.Bytes(), &pinOut)
	if pinAgain.Code != http.StatusOK || !pinOut.AlreadyPinned {
		t.Fatalf("duplicate pin should return the existing card: %d %s", pinAgain.Code, pinAgain.Body.String())
	}
	useRec := doReq(t, h, http.MethodGet, "/v1/ai/usage", mgrToken, nil)
	if useRec.Code != http.StatusOK {
		t.Fatalf("ai usage failed: %d %s", useRec.Code, useRec.Body.String())
	}

	// 5. Dated Voucher Filtering
	today := time.Now().UTC().Format("2006-01-02")
	vRec := doReq(t, h, http.MethodGet, "/v1/vouchers?from="+today+"&to="+today+"&workflow_state=COMMITTED", mgrToken, nil)
	if vRec.Code != http.StatusOK {
		t.Fatalf("dated vouchers failed: %d %s", vRec.Code, vRec.Body.String())
	}
}

func TestPhase4CompletenessTerritoriesVansRoutesIRNPasskeysAndSuperAdmin(t *testing.T) {
	srv, _ := setupTestServer(t)
	h := srv.Handler()
	adminToken := loginUser(t, h, "ACME26", "+91-98450-44003")

	// 1. Territories, Vans & Routes + Reassign + Save Stops
	terRec := doReq(t, h, http.MethodPost, "/v1/territories", adminToken, map[string]string{
		"city_name": "Bengaluru", "area_name": "Indiranagar East", "default_van_label": "Van 01",
	})
	vanRec := doReq(t, h, http.MethodPost, "/v1/vans", adminToken, map[string]string{
		"van_label": "Van 01", "vehicle_number": "KA-01-MG-4412", "tally_godown_name": "Van 01 Godown",
	})
	if terRec.Code != http.StatusCreated || vanRec.Code != http.StatusCreated {
		t.Fatalf("ter/van failed: ter=%d van=%d", terRec.Code, vanRec.Code)
	}
	var vanOut struct{ ID string `json:"id"` }
	_ = json.Unmarshal(vanRec.Body.Bytes(), &vanOut)

	rtRec := doReq(t, h, http.MethodPost, "/v1/routes", adminToken, map[string]string{
		"route_name": "Indiranagar Morning Beat", "van_id": vanOut.ID,
	})
	if rtRec.Code != http.StatusCreated {
		t.Fatalf("route create failed: %d %s", rtRec.Code, rtRec.Body.String())
	}
	var rtOut struct{ ID string `json:"id"` }
	_ = json.Unmarshal(rtRec.Body.Bytes(), &rtOut)

	stopsRec := doReq(t, h, http.MethodPut, "/v1/routes/"+rtOut.ID+"/stops", adminToken, map[string]any{
		"stops": []map[string]any{{"party_id": "30000000-0000-0000-0000-000000000001", "stop_sequence": 1, "priority_score": 95.0}},
	})
	reasRec := doReq(t, h, http.MethodPost, "/v1/routes/reassign", adminToken, map[string]string{
		"route_id": rtOut.ID, "rep_user_id": "10000000-0000-0000-0000-000000000001",
	})
	if stopsRec.Code != http.StatusOK || reasRec.Code != http.StatusOK {
		t.Fatalf("stops/reassign failed: stops=%d reas=%d", stopsRec.Code, reasRec.Code)
	}

	// 2. Passkeys, Audit Events, Auth Logs, and Platform Super-Admin RBAC
	// Passkey registration issues a real WebAuthn challenge; a forged response is rejected
	// and nothing is stored (the old stub accepted any credential_id).
	pkBegin := doReq(t, h, http.MethodPost, "/v1/auth/passkeys/register/begin", adminToken, nil)
	var pkOpts struct {
		SessionID string `json:"session_id"`
		Options   struct {
			PublicKey struct {
				Challenge string `json:"challenge"`
			} `json:"publicKey"`
		} `json:"options"`
	}
	_ = json.Unmarshal(pkBegin.Body.Bytes(), &pkOpts)
	if pkBegin.Code != http.StatusOK || pkOpts.SessionID == "" || pkOpts.Options.PublicKey.Challenge == "" {
		t.Fatalf("passkey register/begin failed: %d %s", pkBegin.Code, pkBegin.Body.String())
	}
	forged := doReq(t, h, http.MethodPost, "/v1/auth/passkeys/register/finish?session_id="+pkOpts.SessionID, adminToken, map[string]string{
		"id": "cred-" + uuid.NewString()[:8], "type": "public-key",
	})
	if forged.Code != http.StatusBadRequest { // a bad request, not a sign-out
		t.Fatalf("forged passkey must be rejected with 400, got %d %s", forged.Code, forged.Body.String())
	}
	pkRec := doReq(t, h, http.MethodGet, "/v1/auth/passkeys", adminToken, nil)
	auRec := doReq(t, h, http.MethodGet, "/v1/audit-events", adminToken, nil)
	alRec := doReq(t, h, http.MethodGet, "/v1/auth/logs", adminToken, nil)
	deniedSARec := doReq(t, h, http.MethodGet, "/v1/super-admin/tenants", adminToken, nil)
	if pkRec.Code != http.StatusOK || auRec.Code != http.StatusOK || alRec.Code != http.StatusOK || deniedSARec.Code != http.StatusForbidden {
		t.Fatalf("passkey/audit/logs/superadmin RBAC failed: pk=%d au=%d al=%d sa_denied=%d", pkRec.Code, auRec.Code, alRec.Code, deniedSARec.Code)
	}

	// Authenticate as OrderBeat Platform Owner (SUPER_ADMIN)
	_ = doReq(t, h, http.MethodPost, "/v1/auth/otp/request", "", map[string]string{
		"workspace_code": "QS-PLATFORM", "phone_e164": "+91-90000-00001",
	})
	saLogin := doReq(t, h, http.MethodPost, "/v1/auth/otp/verify", "", map[string]string{
		"workspace_code":     "QS-PLATFORM",
		"phone_e164":         "+91-90000-00001",
		"otp_code":           "849201",
		"device_fingerprint": "platform-hq-" + uuid.NewString()[:6],
		"device_label":       "Platform Console",
	})
	if saLogin.Code != http.StatusOK {
		t.Fatalf("super-admin login failed: %d %s", saLogin.Code, saLogin.Body.String())
	}
	var saTok struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(saLogin.Body.Bytes(), &saTok)

	saRec := doReq(t, h, http.MethodGet, "/v1/super-admin/tenants", saTok.AccessToken, nil)
	if saRec.Code != http.StatusOK {
		t.Fatalf("super-admin list failed: %d %s", saRec.Code, saRec.Body.String())
	}

	newCode := "TEN" + uuid.NewString()[:4]
	createTenant := doReq(t, h, http.MethodPost, "/v1/super-admin/tenants", saTok.AccessToken, map[string]any{
		"workspace_code":    newCode,
		"legal_name":        "Test Distributor " + newCode,
		"admin_name":        "Owner " + newCode,
		"admin_phone":       "+91-98999-" + uuid.NewString()[:5],
		"ai_credit_balance": 1500,
	})
	if createTenant.Code != http.StatusCreated {
		t.Fatalf("create tenant failed: %d %s", createTenant.Code, createTenant.Body.String())
	}
	var ctOut struct {
		CompanyID string `json:"company_id"`
	}
	_ = json.Unmarshal(createTenant.Body.Bytes(), &ctOut)
	t.Cleanup(func() {
		_, _ = srv.Store.Pool.Exec(context.Background(), `DELETE FROM companies WHERE id = $1`, ctOut.CompanyID)
	})

	licRec := doReq(t, h, http.MethodPost, "/v1/super-admin/tenants/"+ctOut.CompanyID+"/license", saTok.AccessToken, map[string]any{
		"deployment_mode": "SAAS", "plan_tier": "ENTERPRISE", "max_active_users": 30, "validity_days": 365,
	})
	if licRec.Code != http.StatusCreated {
		t.Fatalf("super-admin mint license failed: %d %s", licRec.Code, licRec.Body.String())
	}
}

func TestStage1ProductionHardeningRefreshAnalyticsBootstrapMediaAndAgentKeys(t *testing.T) {
	srv, _ := setupTestServer(t)
	h := srv.Handler()

	// 1. Prod config validation rejects dev defaults
	badCfg := config.Load()
	badCfg.AppEnv = "prod"
	if err := badCfg.Validate(); err == nil {
		t.Fatalf("expected Config.Validate to reject default dev secrets in prod")
	}

	// 2. Login -> Refresh Token Rotation -> Device Revocation blocks JWT
	otpReq := doReq(t, h, http.MethodPost, "/v1/auth/otp/verify", "", map[string]string{
		"workspace_code":     "ACME26",
		"phone_e164":         "+91-98450-44003",
		"otp_code":           "849201",
		"device_fingerprint": "prod-dev-" + uuid.NewString()[:6],
		"device_label":       "Prod Admin Device",
	})
	if otpReq.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", otpReq.Code, otpReq.Body.String())
	}
	var loginOut struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		DeviceID     string `json:"device_id"`
	}
	_ = json.Unmarshal(otpReq.Body.Bytes(), &loginOut)
	if loginOut.RefreshToken == "" {
		t.Fatalf("expected refresh_token")
	}

	refRec := doReq(t, h, http.MethodPost, "/v1/auth/refresh", "", map[string]string{
		"refresh_token": loginOut.RefreshToken,
	})
	if refRec.Code != http.StatusOK {
		t.Fatalf("refresh failed: %d %s", refRec.Code, refRec.Body.String())
	}
	var refOut struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(refRec.Body.Bytes(), &refOut)

	// 3. Per-tenant AGENT_LAN key generation + usage
	akRec := doReq(t, h, http.MethodPost, "/v1/admin/agent-keys", refOut.AccessToken, map[string]string{
		"label": "Warehouse Tally Box",
	})
	if akRec.Code != http.StatusCreated {
		t.Fatalf("create agent key failed: %d %s", akRec.Code, akRec.Body.String())
	}
	var akOut struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(akRec.Body.Bytes(), &akOut)
	obReq := httptest.NewRequest(http.MethodGet, "/v1/sync/outbox/pending?company_id=00000000-0000-0000-0000-000000000001", nil)
	obReq.Header.Set("Authorization", "Bearer "+akOut.Token)
	obRec := httptest.NewRecorder()
	h.ServeHTTP(obRec, obReq)
	if obRec.Code != http.StatusOK {
		t.Fatalf("tenant agent key outbox failed: %d %s", obRec.Code, obRec.Body.String())
	}

	// 4. Create order -> GET /v1/vouchers/{id} detail + Analytics Routes + Timeseries + Bootstrap + Media Upload
	ordRec := doReq(t, h, http.MethodPost, "/v1/orders", refOut.AccessToken, map[string]any{
		"app_sync_txn_id": "txn-s1-" + uuid.NewString()[:6],
		"party_id":        "30000000-0000-0000-0000-000000000001",
		"lines":           []map[string]any{{"sku": "SKU-TEA-500", "boxes": 2}},
	})
	if ordRec.Code != http.StatusCreated {
		t.Fatalf("order create failed: %d %s", ordRec.Code, ordRec.Body.String())
	}
	var ordOut struct {
		VoucherID string `json:"voucher_id"`
	}
	_ = json.Unmarshal(ordRec.Body.Bytes(), &ordOut)

	detRec := doReq(t, h, http.MethodGet, "/v1/vouchers/"+ordOut.VoucherID, refOut.AccessToken, nil)
	rtAnaRec := doReq(t, h, http.MethodGet, "/v1/analytics/routes", refOut.AccessToken, nil)
	tsAnaRec := doReq(t, h, http.MethodGet, "/v1/analytics/timeseries", refOut.AccessToken, nil)
	bootRec := doReq(t, h, http.MethodGet, "/v1/sync/bootstrap", refOut.AccessToken, nil)
	if detRec.Code != http.StatusOK || rtAnaRec.Code != http.StatusOK || tsAnaRec.Code != http.StatusOK || bootRec.Code != http.StatusOK {
		t.Fatalf("detail/analytics/bootstrap failed: det=%d rt=%d ts=%d boot=%d", detRec.Code, rtAnaRec.Code, tsAnaRec.Code, bootRec.Code)
	}
	var rtOut, tsOut struct {
		Items []json.RawMessage `json:"items"`
	}
	_ = json.Unmarshal(rtAnaRec.Body.Bytes(), &rtOut)
	_ = json.Unmarshal(tsAnaRec.Body.Bytes(), &tsOut)
	if len(rtOut.Items) == 0 || len(tsOut.Items) == 0 {
		t.Fatalf("expected non-empty analytics items: rt=%s ts=%s", rtAnaRec.Body.String(), tsAnaRec.Body.String())
	}

	upload := func(body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/media/upload", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+refOut.AccessToken)
		req.Header.Set("Content-Type", "image/jpeg") // not trusted: the bytes decide
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	jpegBytes := append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}, bytes.Repeat([]byte{0x11}, 64)...)
	medRec := upload(jpegBytes)
	if medRec.Code != http.StatusCreated {
		t.Fatalf("media upload failed: %d %s", medRec.Code, medRec.Body.String())
	}
	if bad := upload([]byte("<html><script>alert(1)</script></html>")); bad.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("non-image upload must be 415, got %d", bad.Code)
	}
	var medOut struct {
		ObjectKey string `json:"object_key"`
	}
	_ = json.Unmarshal(medRec.Body.Bytes(), &medOut)
	getRec := doReq(t, h, http.MethodGet, "/v1/media/"+medOut.ObjectKey, refOut.AccessToken, nil)
	if getRec.Code != http.StatusOK || !bytes.Equal(getRec.Body.Bytes(), jpegBytes) {
		t.Fatalf("media download failed: %d (%d bytes)", getRec.Code, getRec.Body.Len())
	}

	// 5. Revoke device -> token must immediately fail with 401
	revRec := doReq(t, h, http.MethodPost, "/v1/admin/devices/"+loginOut.DeviceID+"/revoke", refOut.AccessToken, nil)
	if revRec.Code != http.StatusOK {
		t.Fatalf("device revoke failed: %d %s", revRec.Code, revRec.Body.String())
	}
	afterRev := doReq(t, h, http.MethodGet, "/v1/parties", refOut.AccessToken, nil)
	if afterRev.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after device revocation, got %d", afterRev.Code)
	}
}

func TestSyncItemizedOutboxWatermarksPullAndPagination(t *testing.T) {
	srv, _ := setupTestServer(t)
	h := srv.Handler()
	const coID = "00000000-0000-0000-0000-000000000001"
	t.Cleanup(func() {
		_, _ = srv.Store.Pool.Exec(context.Background(), `UPDATE companies SET sync_halted = FALSE, sync_halt_code = NULL, sync_halt_reason = NULL, sync_halt_source = NULL, sync_halted_at = NULL WHERE id = $1`, coID)
		_ = srv.Store.WithTenantTx(context.Background(), coID, func(tx pgx.Tx) error {
			_, _ = tx.Exec(context.Background(), `DELETE FROM sync_conflicts WHERE company_id = $1 AND app_sync_txn_id LIKE 'txn-ob-%'`, coID)
			_, _ = tx.Exec(context.Background(), `DELETE FROM sync_dlq WHERE company_id = $1 AND (app_sync_txn_id LIKE 'txn-ob-%' OR app_sync_txn_id LIKE 'AGENT-%')`, coID)
			_, _ = tx.Exec(context.Background(), `DELETE FROM vouchers WHERE company_id = $1 AND (app_sync_txn_id LIKE 'txn-ob-%' OR app_sync_txn_id LIKE 'txn-win-%')`, coID)
			_, _ = tx.Exec(context.Background(), `DELETE FROM parties WHERE company_id = $1 AND party_code LIKE 'TL-SYNC-%'`, coID)
			_, _ = tx.Exec(context.Background(), `DELETE FROM stock_items WHERE company_id = $1 AND sku LIKE 'SKU-SYNC-%'`, coID)
			return nil
		})
		srv.Store.Pool.Close()
	})

	// 1. Admin login + agent key
	_ = doReq(t, h, http.MethodPost, "/v1/auth/otp/request", "", map[string]string{
		"workspace_code": "ACME26",
		"phone_e164":     "+91-98450-44003",
	})
	loginRec := doReq(t, h, http.MethodPost, "/v1/auth/otp/verify", "", map[string]string{
		"workspace_code":     "ACME26",
		"phone_e164":         "+91-98450-44003",
		"otp_code":           "849201",
		"device_fingerprint": "sync-dev-" + uuid.NewString()[:6],
		"device_label":       "Sync Integration Device",
	})
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", loginRec.Code, loginRec.Body.String())
	}
	var loginOut struct {
		AccessToken string `json:"access_token"`
	}
	_ = json.Unmarshal(loginRec.Body.Bytes(), &loginOut)

	akRec := doReq(t, h, http.MethodPost, "/v1/admin/agent-keys", loginOut.AccessToken, map[string]string{
		"label": "Sync Watermark Box",
	})
	if akRec.Code != http.StatusCreated {
		t.Fatalf("create agent key failed: %d %s", akRec.Code, akRec.Body.String())
	}
	var akOut struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(akRec.Body.Bytes(), &akOut)

	// 2. Order -> Itemized outbox + ledger mappings
	ordTxn := "txn-ob-" + uuid.NewString()[:8]
	ordRec := doReq(t, h, http.MethodPost, "/v1/orders", loginOut.AccessToken, map[string]any{
		"app_sync_txn_id": ordTxn,
		"party_id":        "30000000-0000-0000-0000-000000000001",
		"lines":           []map[string]any{{"sku": "SKU-TEA-500", "boxes": 2}},
	})
	if ordRec.Code != http.StatusCreated {
		t.Fatalf("order failed: %d %s", ordRec.Code, ordRec.Body.String())
	}
	var ordOut struct {
		WorkflowState string  `json:"workflow_state"`
		VoucherID     string  `json:"voucher_id"`
		NetAmount     float64 `json:"net_amount"`
	}
	_ = json.Unmarshal(ordRec.Body.Bytes(), &ordOut)
	if ordOut.WorkflowState != "COMMITTED" {
		// Approve if held by credit limit
		_ = doReq(t, h, http.MethodPost, "/v1/vouchers/"+ordOut.VoucherID+"/approve", loginOut.AccessToken, map[string]string{
			"reason": "test approval for outbox",
		})
	}

	obRec := doReq(t, h, http.MethodGet, "/v1/sync/outbox/pending?company_id="+coID, akOut.Token, nil)
	if obRec.Code != http.StatusOK {
		t.Fatalf("outbox pending failed: %d %s", obRec.Code, obRec.Body.String())
	}
	var obOut struct {
		LedgerMappings map[string]string `json:"ledger_mappings"`
		Items          []struct {
			AppSyncTxnID string `json:"app_sync_txn_id"`
			Lines        []struct {
				SKU string `json:"sku"`
			} `json:"lines"`
		} `json:"items"`
	}
	_ = json.Unmarshal(obRec.Body.Bytes(), &obOut)
	if obOut.LedgerMappings["cgst_ledger"] == "" {
		t.Fatalf("expected cgst_ledger mapping, got body=%s", obRec.Body.String())
	}
	foundLines := false
	for _, it := range obOut.Items {
		if it.AppSyncTxnID == ordTxn && len(it.Lines) == 1 && it.Lines[0].SKU == "SKU-TEA-500" {
			foundLines = true
		}
	}
	if !foundLines {
		t.Fatalf("expected itemized line SKU-TEA-500 for %s in outbox %+v", ordTxn, obOut.Items)
	}

	// 3. Agent watermarks endpoint
	unauthWM := doReq(t, h, http.MethodGet, "/v1/sync/agent/watermarks?company_id="+coID, "bad-token", nil)
	if unauthWM.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad agent token on watermarks, got %d", unauthWM.Code)
	}
	wmRec := doReq(t, h, http.MethodGet, "/v1/sync/agent/watermarks?company_id="+coID, akOut.Token, nil)
	if wmRec.Code != http.StatusOK {
		t.Fatalf("agent watermarks failed: %d %s", wmRec.Code, wmRec.Body.String())
	}

	// 4. Inbound /v1/sync/pull master upserts + 6-rule conflict evaluation
	suffix := uuid.NewString()[:6]
	partyCode := "TL-SYNC-" + suffix
	itemSKU := "SKU-SYNC-" + suffix
	pullBatch := doReq(t, h, http.MethodPost, "/v1/sync/pull", akOut.Token, map[string]any{
		"company_id": coID,
		"items": []map[string]any{
			{
				"stream_name":     "LEDGER_PARTY",
				"tally_remote_id": "T-LED-" + suffix,
				"tally_alter_id":  49501,
				"tally_snapshot": map[string]any{
					"party_code":  partyCode,
					"name":        "Tally Sync Traders " + suffix,
					"city_name":   "Mysuru",
					"credit_limit": 75000,
				},
			},
			{
				"stream_name":     "STOCK_ITEM",
				"tally_remote_id": "T-ITM-" + suffix,
				"tally_alter_id":  49502,
				"tally_snapshot": map[string]any{
					"sku":            itemSKU,
					"name":           "Tally Sync Spice Pack " + suffix,
					"stock_group":    "Spices",
					"gst_rate":       5,
					"wholesale_rate": 420,
				},
			},
			{
				"stream_name":      "VCH_SALES_ORDER",
				"app_sync_txn_id":  ordTxn,
				"tally_remote_id":  "T-SO-" + suffix,
				"tally_alter_id":   49503,
				"tally_net_amount": ordOut.NetAmount + 999,
				"tally_snapshot":   map[string]any{"net_amount": ordOut.NetAmount + 999},
			},
		},
	})
	if pullBatch.Code != http.StatusOK {
		t.Fatalf("sync pull batch failed: %d %s", pullBatch.Code, pullBatch.Body.String())
	}
	var pullRes struct {
		Count   int `json:"count"`
		Results []struct {
			StreamName  string `json:"stream_name"`
			Action      string `json:"action"`
			Quarantined bool   `json:"quarantined"`
			ConflictID  string `json:"conflict_id"`
		} `json:"results"`
	}
	_ = json.Unmarshal(pullBatch.Body.Bytes(), &pullRes)
	if pullRes.Count != 3 ||
		pullRes.Results[0].Action != "UPSERTED_PARTY" ||
		pullRes.Results[1].Action != "UPSERTED_ITEM" ||
		!pullRes.Results[2].Quarantined || pullRes.Results[2].ConflictID == "" {
		t.Fatalf("unexpected sync pull batch result: %+v", pullRes)
	}

	// Verify sync is now HALTED: outbox returns empty + sync_halted=true, voucher pull returns 409, resume returns 409 until resolved
	haltedOutbox := doReq(t, h, http.MethodGet, "/v1/sync/outbox/pending?company_id="+coID, akOut.Token, nil)
	if !bytes.Contains(haltedOutbox.Body.Bytes(), []byte(`"sync_halted":true`)) {
		t.Fatalf("expected outbox sync_halted=true, got %s", haltedOutbox.Body.String())
	}
	blockedResume := doReq(t, h, http.MethodPost, "/v1/sync/resume", loginOut.AccessToken, nil)
	if blockedResume.Code != http.StatusConflict {
		t.Fatalf("expected 409 resume while conflict open, got %d %s", blockedResume.Code, blockedResume.Body.String())
	}

	// Verify VCH_SALES TALLY_WINS is blocked with 409 SYNC_HALTED until resolved & resumed
	winTxn := "txn-win-" + uuid.NewString()[:8]
	winOrd := doReq(t, h, http.MethodPost, "/v1/orders", loginOut.AccessToken, map[string]any{
		"app_sync_txn_id": winTxn,
		"party_id":        "30000000-0000-0000-0000-000000000001",
		"lines":           []map[string]any{{"sku": itemSKU, "boxes": 1}},
	})
	if winOrd.Code != http.StatusCreated {
		t.Fatalf("win order failed: %d %s", winOrd.Code, winOrd.Body.String())
	}
	blockedPull := doReq(t, h, http.MethodPost, "/v1/sync/pull", akOut.Token, map[string]any{
		"company_id":       coID,
		"stream_name":      "VCH_SALES",
		"app_sync_txn_id":  winTxn,
		"tally_remote_id":  "T-INV-" + suffix,
		"tally_alter_id":   49510,
		"tally_net_amount": 555.00,
	})
	if blockedPull.Code != http.StatusConflict {
		t.Fatalf("expected 409 SYNC_HALTED on halted voucher pull, got %d %s", blockedPull.Code, blockedPull.Body.String())
	}

	// Resolve conflict & explicitly resume sync -> voucher pull succeeds
	if res := doReq(t, h, http.MethodPost, "/v1/sync/conflicts/"+pullRes.Results[2].ConflictID+"/resolve", loginOut.AccessToken, map[string]string{
		"resolution": "KEPT_APP",
	}); res.Code != http.StatusOK {
		t.Fatalf("resolve failed: %d %s", res.Code, res.Body.String())
	}
	if res := doReq(t, h, http.MethodPost, "/v1/sync/resume", loginOut.AccessToken, nil); res.Code != http.StatusOK {
		t.Fatalf("resume failed: %d %s", res.Code, res.Body.String())
	}
	winPull := doReq(t, h, http.MethodPost, "/v1/sync/pull", akOut.Token, map[string]any{
		"company_id":       coID,
		"stream_name":      "VCH_SALES",
		"app_sync_txn_id":  winTxn,
		"tally_remote_id":  "T-INV-" + suffix,
		"tally_alter_id":   49510,
		"tally_net_amount": 555.00,
	})
	if winPull.Code != http.StatusOK {
		t.Fatalf("VCH_SALES pull after resume failed: %d %s", winPull.Code, winPull.Body.String())
	}
	var winOut struct {
		Action      string `json:"action"`
		Quarantined bool   `json:"quarantined"`
	}
	_ = json.Unmarshal(winPull.Body.Bytes(), &winOut)
	if winOut.Action != "UPDATED_TALLY_WINS" || winOut.Quarantined {
		t.Fatalf("expected UPDATED_TALLY_WINS, got %+v", winOut)
	}

	// 5. Pagination + search on parties, items, vouchers
	pRec := doReq(t, h, http.MethodGet, "/v1/parties?limit=1&offset=0&q="+partyCode, loginOut.AccessToken, nil)
	iRec := doReq(t, h, http.MethodGet, "/v1/items?limit=1&offset=0&q="+itemSKU, loginOut.AccessToken, nil)
	vRec := doReq(t, h, http.MethodGet, "/v1/vouchers?limit=2&offset=0", loginOut.AccessToken, nil)
	if pRec.Code != http.StatusOK || iRec.Code != http.StatusOK || vRec.Code != http.StatusOK {
		t.Fatalf("paginated endpoints failed: p=%d i=%d v=%d", pRec.Code, iRec.Code, vRec.Code)
	}
	var pPage, iPage, vPage struct {
		Items []json.RawMessage `json:"items"`
		Total int               `json:"total"`
		Limit int               `json:"limit"`
	}
	_ = json.Unmarshal(pRec.Body.Bytes(), &pPage)
	_ = json.Unmarshal(iRec.Body.Bytes(), &iPage)
	_ = json.Unmarshal(vRec.Body.Bytes(), &vPage)
	if pPage.Total != 1 || len(pPage.Items) != 1 || iPage.Total != 1 || len(iPage.Items) != 1 || vPage.Limit != 2 || len(vPage.Items) > 2 || vPage.Total < 1 {
		t.Fatalf("unexpected pagination results: p=%+v i=%+v v=%+v", pPage, iPage, vPage)
	}
}

func TestAdminTallySyncConfigAndUserManagement(t *testing.T) {
	srv, _ := setupTestServer(t)
	h := srv.Handler()
	const coID = "00000000-0000-0000-0000-000000000001"
	defer srv.Store.Pool.Close()

	_ = doReq(t, h, http.MethodPost, "/v1/auth/otp/request", "", map[string]string{
		"workspace_code": "ACME26", "phone_e164": "+91-98450-44003",
	})
	login := doReq(t, h, http.MethodPost, "/v1/auth/otp/verify", "", map[string]string{
		"workspace_code": "ACME26", "phone_e164": "+91-98450-44003", "otp_code": "849201",
		"device_fingerprint": "adm-cfg-" + uuid.NewString()[:6], "device_label": "Admin Config Device",
	})
	if login.Code != http.StatusOK {
		t.Fatalf("admin login failed: %d", login.Code)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		UserID      string `json:"user_id"`
	}
	_ = json.Unmarshal(login.Body.Bytes(), &tok)

	// 1. Admin Policies GET + PUT (Tally GUID, 6-ledger mappings, 6-rule conflict matrix, WAL retention)
	getPol := doReq(t, h, http.MethodGet, "/v1/admin/policies", tok.AccessToken, nil)
	if getPol.Code != http.StatusOK || !bytes.Contains(getPol.Body.Bytes(), []byte("tally_company_guid")) {
		t.Fatalf("expected tally_company_guid in admin policies: %d %s", getPol.Code, getPol.Body.String())
	}
	putPol := doReq(t, h, http.MethodPut, "/v1/admin/policies", tok.AccessToken, map[string]any{
		"geofence_radius_m":         150,
		"enforce_geofence_block":    true,
		"require_shop_closed_photo": true,
		"wal_retention_hours":       72,
		"conflict_preset":           "HYBRID",
		"tally_company_guid":        "ACME-GUID-2627",
		"ledger_mappings": map[string]string{
			"cash_ledger":  "Cash-in-Hand",
			"bank_ledger":  "HDFC Bank Current A/c",
			"sales_ledger": "Sales - GST",
			"cgst_ledger":  "Output CGST",
			"sgst_ledger":  "Output SGST",
			"igst_ledger":  "Output IGST",
		},
	})
	if putPol.Code != http.StatusOK {
		t.Fatalf("put policies failed: %d %s", putPol.Code, putPol.Body.String())
	}

	// 2. Provision WAREHOUSE user with email -> edit role/name/email -> force_logout -> self-lockout guard
	suffix := uuid.NewString()[:6]
	phone := "+91-98700-" + suffix[:5]
	createUsr := doReq(t, h, http.MethodPost, "/v1/admin/users", tok.AccessToken, map[string]any{
		"full_name":       "Warehouse Ops " + suffix,
		"phone_e164":      phone,
		"email":           "wh-" + suffix + "@acme.test",
		"role":            "WAREHOUSE",
		"can_manage_sync": false,
	})
	if createUsr.Code != http.StatusCreated {
		t.Fatalf("create WAREHOUSE user failed: %d %s", createUsr.Code, createUsr.Body.String())
	}
	var usrOut struct {
		UserID string `json:"user_id"`
	}
	_ = json.Unmarshal(createUsr.Body.Bytes(), &usrOut)
	t.Cleanup(func() {
		_ = srv.Store.WithTenantTx(context.Background(), coID, func(tx pgx.Tx) error {
			_, _ = tx.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, usrOut.UserID)
			return nil
		})
	})

	patchUsr := doReq(t, h, http.MethodPatch, "/v1/admin/users/"+usrOut.UserID, tok.AccessToken, map[string]any{
		"full_name":    "Godown Manager " + suffix,
		"role":         "SALES_MGR",
		"email":        "mgr-" + suffix + "@acme.test",
		"force_logout": true,
	})
	if patchUsr.Code != http.StatusOK {
		t.Fatalf("patch user role/name/email failed: %d %s", patchUsr.Code, patchUsr.Body.String())
	}

	// Self-lockout guard prevents admin disabling themselves
	selfLockout := doReq(t, h, http.MethodPatch, "/v1/admin/users/"+tok.UserID, tok.AccessToken, map[string]any{
		"status": "SUSPENDED",
	})
	if selfLockout.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on admin self-suspend, got %d %s", selfLockout.Code, selfLockout.Body.String())
	}
}

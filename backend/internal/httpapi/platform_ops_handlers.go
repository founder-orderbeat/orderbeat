package httpapi

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
	"github.com/orderbeat/backend-api/backend/internal/licensing"
)

const maxTCPArtifactBytes = 20 << 20

func requireSuperAdmin(w http.ResponseWriter, claims *auth.Claims) bool {
	if claims.Role != "SUPER_ADMIN" {
		writeError(w, http.StatusForbidden, "platform super-admin role required")
		return false
	}
	return true
}

func requireTenantAdmin(w http.ResponseWriter, claims *auth.Claims) bool {
	if claims.Role != "ADMIN" {
		writeError(w, http.StatusForbidden, "admin role required")
		return false
	}
	return true
}

type tenantRef struct {
	ID            string
	WorkspaceCode string
	LegalName     string
}

func (s *Server) listTenantRefs(r *http.Request) ([]tenantRef, error) {
	rows, err := s.Store.Pool.Query(r.Context(), `
		SELECT id::text, COALESCE(workspace_code, code), legal_name FROM companies
		WHERE COALESCE(workspace_code, code) <> 'QS-PLATFORM' ORDER BY legal_name
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]tenantRef, 0)
	for rows.Next() {
		var t tenantRef
		if err := rows.Scan(&t.ID, &t.WorkspaceCode, &t.LegalName); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ---------- Pricing ----------

type planPriceDTO struct {
	PlanTier          string  `json:"plan_tier"`
	SeatPriceINRMonth float64 `json:"seat_price_inr_month"`
}

type packDTO struct {
	PackCode   string  `json:"pack_code"`
	CreditType string  `json:"credit_type"`
	Credits    int     `json:"credits"`
	PriceINR   float64 `json:"price_inr"`
	Active     bool    `json:"active"`
}

type pricingDTO struct {
	UnitCosts  map[string]float64 `json:"unit_costs"`
	PlanPrices []planPriceDTO     `json:"plan_prices"`
	Packs      []packDTO          `json:"packs"`
}

func (s *Server) loadPricing(r *http.Request) (pricingDTO, error) {
	out := pricingDTO{UnitCosts: map[string]float64{}, PlanPrices: []planPriceDTO{}, Packs: []packDTO{}}
	rows, err := s.Store.Pool.Query(r.Context(), `SELECT cost_key, unit_cost_inr::float8 FROM platform_unit_costs`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var k string
		var v float64
		if err := rows.Scan(&k, &v); err != nil {
			rows.Close()
			return out, err
		}
		out.UnitCosts[k] = v
	}
	rows.Close()
	rows, err = s.Store.Pool.Query(r.Context(), `SELECT plan_tier, seat_price_inr_month::float8 FROM platform_plan_prices ORDER BY seat_price_inr_month`)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var p planPriceDTO
		if err := rows.Scan(&p.PlanTier, &p.SeatPriceINRMonth); err != nil {
			rows.Close()
			return out, err
		}
		out.PlanPrices = append(out.PlanPrices, p)
	}
	rows.Close()
	rows, err = s.Store.Pool.Query(r.Context(), `SELECT pack_code, credit_type, credits, price_inr::float8, active FROM credit_pack_catalog ORDER BY credit_type, credits`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var p packDTO
		if err := rows.Scan(&p.PackCode, &p.CreditType, &p.Credits, &p.PriceINR, &p.Active); err != nil {
			return out, err
		}
		out.Packs = append(out.Packs, p)
	}
	return out, rows.Err()
}

func (s *Server) handleSuperAdminPricing(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !requireSuperAdmin(w, claims) {
		return
	}
	if r.Method == http.MethodPut {
		var in pricingDTO
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json")
			return
		}
		tx, err := s.Store.Pool.Begin(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		defer func() { _ = tx.Rollback(r.Context()) }()
		for k, v := range in.UnitCosts {
			if v < 0 {
				writeError(w, http.StatusBadRequest, "unit costs must be >= 0")
				return
			}
			tag, err := tx.Exec(r.Context(), `UPDATE platform_unit_costs SET unit_cost_inr = $2, updated_at = NOW() WHERE cost_key = $1`, k, v)
			if err != nil || tag.RowsAffected() == 0 {
				writeError(w, http.StatusBadRequest, "unknown cost_key "+k)
				return
			}
		}
		for _, p := range in.PlanPrices {
			tier := strings.ToUpper(strings.TrimSpace(p.PlanTier))
			if tier == "" || p.SeatPriceINRMonth < 0 {
				writeError(w, http.StatusBadRequest, "invalid plan price")
				return
			}
			if _, err := tx.Exec(r.Context(), `
				INSERT INTO platform_plan_prices (plan_tier, seat_price_inr_month) VALUES ($1,$2)
				ON CONFLICT (plan_tier) DO UPDATE SET seat_price_inr_month = EXCLUDED.seat_price_inr_month, updated_at = NOW()
			`, tier, p.SeatPriceINRMonth); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		for _, p := range in.Packs {
			code := strings.ToUpper(strings.TrimSpace(p.PackCode))
			if code == "" || p.Credits <= 0 || p.PriceINR < 0 || (p.CreditType != "AI" && p.CreditType != "WHATSAPP") {
				writeError(w, http.StatusBadRequest, "invalid pack")
				return
			}
			if _, err := tx.Exec(r.Context(), `
				INSERT INTO credit_pack_catalog (pack_code, credit_type, credits, price_inr, active) VALUES ($1,$2,$3,$4,$5)
				ON CONFLICT (pack_code) DO UPDATE SET credit_type = EXCLUDED.credit_type, credits = EXCLUDED.credits,
					price_inr = EXCLUDED.price_inr, active = EXCLUDED.active
			`, code, p.CreditType, p.Credits, p.PriceINR, p.Active); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		if err := tx.Commit(r.Context()); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	out, err := s.loadPricing(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// ---------- Usage, cost & margins ----------

type tenantUsageDTO struct {
	CompanyID       string  `json:"company_id"`
	WorkspaceCode   string  `json:"workspace_code"`
	LegalName       string  `json:"legal_name"`
	PlanTier        string  `json:"plan_tier"`
	ActiveSeats     int     `json:"active_seats"`
	AICreditsUsed   int     `json:"ai_credits_used"`
	WAMessagesUsed  int     `json:"wa_messages_used"`
	StorageMB       float64 `json:"storage_mb"`
	SeatRevenueINR  float64 `json:"seat_revenue_inr"`
	PackRevenueINR  float64 `json:"pack_revenue_inr"`
	RevenueINR      float64 `json:"revenue_inr"`
	AICostINR       float64 `json:"ai_cost_inr"`
	WACostINR       float64 `json:"wa_cost_inr"`
	StorageCostINR  float64 `json:"storage_cost_inr"`
	VariableCostINR float64 `json:"variable_cost_inr"`
	GrossMarginINR  float64 `json:"gross_margin_inr"`
	GrossMarginPct  float64 `json:"gross_margin_pct"`
	AICreditBalance int     `json:"ai_credit_balance"`
	WACreditBalance int     `json:"wa_credit_balance"`
}

// computeMargin returns revenue, variable cost, gross margin and margin % for one tenant period.
func computeMargin(seatRevenue, packRevenue, aiCost, waCost, storageCost float64) (float64, float64, float64, float64) {
	revenue := seatRevenue + packRevenue
	cost := aiCost + waCost + storageCost
	margin := revenue - cost
	pct := 0.0
	if revenue > 0 {
		pct = margin / revenue * 100
	}
	return revenue, cost, margin, pct
}

func round2(v float64) float64 {
	return float64(int64(v*100+sign(v)*0.5)) / 100
}

func sign(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

func (s *Server) handleSuperAdminUsage(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !requireSuperAdmin(w, claims) {
		return
	}
	days := 30
	if d, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && d > 0 && d <= 366 {
		days = d
	}
	pricing, err := s.loadPricing(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	seatPrice := map[string]float64{}
	for _, p := range pricing.PlanPrices {
		seatPrice[p.PlanTier] = p.SeatPriceINRMonth
	}
	tenants, err := s.listTenantRefs(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	since := time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour)
	periodMonths := float64(days) / 30.0
	out := make([]tenantUsageDTO, 0, len(tenants))
	var tot tenantUsageDTO
	for _, t := range tenants {
		u := tenantUsageDTO{CompanyID: t.ID, WorkspaceCode: t.WorkspaceCode, LegalName: t.LegalName}
		var storageBytes int64
		err := s.Store.WithTenantTx(r.Context(), t.ID, func(tx pgx.Tx) error {
			_ = tx.QueryRow(r.Context(), `SELECT ai_credit_balance, wa_credit_balance FROM companies WHERE id = $1`, t.ID).Scan(&u.AICreditBalance, &u.WACreditBalance)
			_ = tx.QueryRow(r.Context(), `SELECT COALESCE(plan_tier,'') FROM tenant_licenses ORDER BY created_at DESC LIMIT 1`).Scan(&u.PlanTier)
			_ = tx.QueryRow(r.Context(), `SELECT count(*) FROM users WHERE status = 'ACTIVE'`).Scan(&u.ActiveSeats)
			_ = tx.QueryRow(r.Context(), `SELECT COALESCE(sum(credits_used),0) FROM ai_usage_ledger WHERE created_at >= $1`, since).Scan(&u.AICreditsUsed)
			_ = tx.QueryRow(r.Context(), `SELECT COALESCE(sum(credits_used),0) FROM wa_usage_ledger WHERE created_at >= $1`, since).Scan(&u.WAMessagesUsed)
			_ = tx.QueryRow(r.Context(), `SELECT COALESCE(sum(byte_size),0) FROM media_objects`).Scan(&storageBytes)
			_ = tx.QueryRow(r.Context(), `SELECT COALESCE(sum(amount_inr),0)::float8 FROM credit_pack_ledger WHERE created_at >= $1`, since).Scan(&u.PackRevenueINR)
			return nil
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		u.StorageMB = round2(float64(storageBytes) / (1 << 20))
		u.SeatRevenueINR = round2(float64(u.ActiveSeats) * seatPrice[u.PlanTier] * periodMonths)
		u.AICostINR = round2(float64(u.AICreditsUsed) * pricing.UnitCosts["AI_CREDIT"])
		u.WACostINR = round2(float64(u.WAMessagesUsed) * pricing.UnitCosts["WA_MESSAGE"])
		u.StorageCostINR = round2(float64(storageBytes) / (1 << 30) * pricing.UnitCosts["STORAGE_GB_MONTH"] * periodMonths)
		rev, cost, margin, pct := computeMargin(u.SeatRevenueINR, u.PackRevenueINR, u.AICostINR, u.WACostINR, u.StorageCostINR)
		u.RevenueINR, u.VariableCostINR, u.GrossMarginINR, u.GrossMarginPct = round2(rev), round2(cost), round2(margin), round2(pct)
		tot.ActiveSeats += u.ActiveSeats
		tot.AICreditsUsed += u.AICreditsUsed
		tot.WAMessagesUsed += u.WAMessagesUsed
		tot.RevenueINR += u.RevenueINR
		tot.VariableCostINR += u.VariableCostINR
		out = append(out, u)
	}
	_, _, tot.GrossMarginINR, tot.GrossMarginPct = computeMargin(tot.RevenueINR, 0, tot.VariableCostINR, 0, 0)
	writeJSON(w, http.StatusOK, map[string]any{
		"days":  days,
		"items": out,
		"totals": map[string]any{
			"active_seats":      tot.ActiveSeats,
			"ai_credits_used":   tot.AICreditsUsed,
			"wa_messages_used":  tot.WAMessagesUsed,
			"revenue_inr":       round2(tot.RevenueINR),
			"variable_cost_inr": round2(tot.VariableCostINR),
			"gross_margin_inr":  round2(tot.GrossMarginINR),
			"gross_margin_pct":  round2(tot.GrossMarginPct),
		},
		"unit_costs": pricing.UnitCosts,
	})
}

// ---------- Trials ----------

func (s *Server) handleSuperAdminTrial(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !requireSuperAdmin(w, claims) {
		return
	}
	var in struct {
		Days int `json:"days"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Days < 0 || in.Days > 90 {
		writeError(w, http.StatusBadRequest, "days must be between 0 and 90 (0 ends the trial)")
		return
	}
	var endsAt *time.Time
	if in.Days > 0 {
		t := time.Now().UTC().Add(time.Duration(in.Days) * 24 * time.Hour)
		endsAt = &t
	}
	tag, err := s.Store.Pool.Exec(r.Context(), `UPDATE companies SET trial_ends_at = $2 WHERE id = $1`, r.PathValue("id"), endsAt)
	if err != nil || tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "tenant not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"company_id": r.PathValue("id"), "trial_ends_at": endsAt})
}

// ---------- Payments (NEFT / UTR) ----------

type paymentDTO struct {
	ID           string  `json:"id"`
	CompanyID    string  `json:"company_id"`
	LegalName    string  `json:"legal_name,omitempty"`
	Purpose      string  `json:"purpose"`
	PackCode     string  `json:"pack_code,omitempty"`
	RenewalDays  int     `json:"renewal_days"`
	AmountINR    float64 `json:"amount_inr"`
	UTRReference string  `json:"utr_reference"`
	Status       string  `json:"status"`
	ReviewNote   string  `json:"review_note,omitempty"`
	SubmittedAt  string  `json:"submitted_at"`
	ReviewedAt   string  `json:"reviewed_at,omitempty"`
}

const paymentCols = `id::text, company_id::text, purpose, COALESCE(pack_code,''), renewal_days, amount_inr::float8,
	utr_reference, status, COALESCE(review_note,''), submitted_at::text, COALESCE(reviewed_at::text,'')`

func scanPayment(row pgx.Row, p *paymentDTO) error {
	return row.Scan(&p.ID, &p.CompanyID, &p.Purpose, &p.PackCode, &p.RenewalDays, &p.AmountINR,
		&p.UTRReference, &p.Status, &p.ReviewNote, &p.SubmittedAt, &p.ReviewedAt)
}

func listPaymentsTx(r *http.Request, tx pgx.Tx, status string) ([]paymentDTO, error) {
	rows, err := tx.Query(r.Context(), `SELECT `+paymentCols+` FROM tenant_payments
		WHERE ($1 = '' OR status = $1) ORDER BY submitted_at DESC LIMIT 200`, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]paymentDTO, 0)
	for rows.Next() {
		var p paymentDTO
		if err := scanPayment(rows, &p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Server) handleAdminPayments(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !requireTenantAdmin(w, claims) {
		return
	}
	if r.Method == http.MethodPost {
		var in struct {
			Purpose      string  `json:"purpose"`
			PackCode     string  `json:"pack_code"`
			RenewalDays  int     `json:"renewal_days"`
			AmountINR    float64 `json:"amount_inr"`
			UTRReference string  `json:"utr_reference"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json")
			return
		}
		in.Purpose = strings.ToUpper(strings.TrimSpace(in.Purpose))
		in.PackCode = strings.ToUpper(strings.TrimSpace(in.PackCode))
		in.UTRReference = strings.ToUpper(strings.TrimSpace(in.UTRReference))
		if len(in.UTRReference) < 8 || len(in.UTRReference) > 32 {
			writeError(w, http.StatusBadRequest, "utr_reference must be 8-32 characters")
			return
		}
		switch in.Purpose {
		case "RENEWAL":
			if in.RenewalDays <= 0 || in.RenewalDays > 1100 || in.AmountINR <= 0 {
				writeError(w, http.StatusBadRequest, "renewal_days (1-1100) and amount_inr are required for RENEWAL")
				return
			}
			in.PackCode = ""
		case "AI_PACK", "WA_PACK":
			wantType := map[string]string{"AI_PACK": "AI", "WA_PACK": "WHATSAPP"}[in.Purpose]
			var price float64
			if err := s.Store.Pool.QueryRow(r.Context(), `SELECT price_inr::float8 FROM credit_pack_catalog WHERE pack_code = $1 AND credit_type = $2 AND active`, in.PackCode, wantType).Scan(&price); err != nil {
				writeError(w, http.StatusBadRequest, "unknown or inactive pack_code for "+in.Purpose)
				return
			}
			in.AmountINR = price
			in.RenewalDays = 0
		default:
			writeError(w, http.StatusBadRequest, "purpose must be RENEWAL, AI_PACK or WA_PACK")
			return
		}
		var p paymentDTO
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			if err := scanPayment(tx.QueryRow(r.Context(), `
				INSERT INTO tenant_payments (company_id, purpose, pack_code, renewal_days, amount_inr, utr_reference, submitted_by)
				VALUES ($1,$2,NULLIF($3,''),$4,$5,$6,$7) RETURNING `+paymentCols,
				claims.CompanyID, in.Purpose, in.PackCode, in.RenewalDays, in.AmountINR, in.UTRReference, claims.UserID), &p); err != nil {
				if strings.Contains(err.Error(), "utr_reference") {
					return errors.New("this UTR reference was already submitted")
				}
				return err
			}
			return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "PAYMENT_SUBMITTED", "TENANT_PAYMENT", p.ID, in)
		})
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, p)
		return
	}
	var out []paymentDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var err error
		out, err = listPaymentsTx(r, tx, "")
		return err
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleSuperAdminPayments(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !requireSuperAdmin(w, claims) {
		return
	}
	status := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("status")))
	tenants, err := s.listTenantRefs(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]paymentDTO, 0)
	for _, t := range tenants {
		var items []paymentDTO
		if err := s.Store.WithTenantTx(r.Context(), t.ID, func(tx pgx.Tx) error {
			var err error
			items, err = listPaymentsTx(r, tx, status)
			return err
		}); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		for i := range items {
			items[i].LegalName = t.LegalName
		}
		out = append(out, items...)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleSuperAdminReviewPayment(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !requireSuperAdmin(w, claims) {
		return
	}
	var in struct {
		CompanyID string `json:"company_id"`
		Decision  string `json:"decision"`
		Note      string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.CompanyID == "" {
		writeError(w, http.StatusBadRequest, "company_id and decision required")
		return
	}
	in.Decision = strings.ToUpper(strings.TrimSpace(in.Decision))
	if in.Decision != "APPROVED" && in.Decision != "REJECTED" {
		writeError(w, http.StatusBadRequest, "decision must be APPROVED or REJECTED")
		return
	}
	paymentID := r.PathValue("id")
	var result map[string]any
	err := s.Store.WithTenantTx(r.Context(), in.CompanyID, func(tx pgx.Tx) error {
		var p paymentDTO
		if err := scanPayment(tx.QueryRow(r.Context(), `SELECT `+paymentCols+` FROM tenant_payments WHERE id = $1 FOR UPDATE`, paymentID), &p); err != nil {
			return errors.New("payment not found")
		}
		if p.Status != "PENDING" {
			return fmt.Errorf("payment already %s", p.Status)
		}
		result = map[string]any{"payment_id": p.ID, "status": in.Decision}
		if in.Decision == "APPROVED" {
			switch p.Purpose {
			case "AI_PACK", "WA_PACK":
				var credits int
				var creditType string
				if err := tx.QueryRow(r.Context(), `SELECT credits, credit_type FROM credit_pack_catalog WHERE pack_code = $1`, p.PackCode).Scan(&credits, &creditType); err != nil {
					return errors.New("pack no longer exists in catalog")
				}
				col := "ai_credit_balance"
				if creditType == "WHATSAPP" {
					col = "wa_credit_balance"
				}
				if _, err := tx.Exec(r.Context(), `UPDATE companies SET `+col+` = `+col+` + $2 WHERE id = $1`, in.CompanyID, credits); err != nil {
					return err
				}
				if _, err := tx.Exec(r.Context(), `
					INSERT INTO credit_pack_ledger (company_id, credit_type, credits, amount_inr, source, payment_id, created_by)
					VALUES ($1,$2,$3,$4,'NEFT',$5,$6)
				`, in.CompanyID, creditType, credits, p.AmountINR, p.ID, claims.UserID); err != nil {
					return err
				}
				result["credits_added"] = credits
				result["credit_type"] = creditType
			case "RENEWAL":
				exp, err := s.renewLicenseTx(r, tx, in.CompanyID, p.RenewalDays)
				if err != nil {
					return err
				}
				result["license_expires_at"] = exp
			}
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE tenant_payments SET status = $2, reviewed_by = $3, review_note = NULLIF($4,''), reviewed_at = NOW() WHERE id = $1
		`, p.ID, in.Decision, claims.UserID, strings.TrimSpace(in.Note)); err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, in.CompanyID, "", "PAYMENT_"+in.Decision, "TENANT_PAYMENT", p.ID, in)
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// renewLicenseTx re-signs the tenant's latest license with its expiry extended by days.
func (s *Server) renewLicenseTx(r *http.Request, tx pgx.Tx, companyID string, days int) (time.Time, error) {
	if len(s.LicensePrivKey) == 0 {
		return time.Time{}, errors.New("LICENSE_PRIVATE_KEY_B64 not configured to renew licenses")
	}
	var legalName string
	if err := tx.QueryRow(r.Context(), `SELECT legal_name FROM companies WHERE id = $1`, companyID).Scan(&legalName); err != nil {
		return time.Time{}, errors.New("tenant not found")
	}
	now := time.Now().UTC()
	p := licensing.Payload{
		CompanyID: companyID, CustomerName: legalName, DeploymentMode: licensing.ModeSaaS, PlanTier: "GROWTH",
		MaxCompanies: 1, MaxActiveUsers: 25, AIKeyMode: "MANAGED_GATEWAY", GracePeriodDays: 14,
		Entitlements: map[string]bool{"ai_enabled": true, "fy_split_enabled": true, "sync_delegation": true},
	}
	base := now
	var entJSON []byte
	var curExp time.Time
	err := tx.QueryRow(r.Context(), `
		SELECT deployment_mode, plan_tier, max_companies, max_active_users, entitlements, ai_key_mode, grace_period_days, expires_at
		FROM tenant_licenses ORDER BY created_at DESC LIMIT 1
	`).Scan(&p.DeploymentMode, &p.PlanTier, &p.MaxCompanies, &p.MaxActiveUsers, &entJSON, &p.AIKeyMode, &p.GracePeriodDays, &curExp)
	if err == nil {
		_ = json.Unmarshal(entJSON, &p.Entitlements)
		if curExp.After(base) {
			base = curExp
		}
	}
	p.LicenseID = "LIC-" + strings.ToUpper(uuid.NewString()[:8])
	p.IssuedAt = now
	p.ExpiresAt = base.Add(time.Duration(days) * 24 * time.Hour)
	tok, err := licensing.SignPayload(s.LicensePrivKey, p)
	if err != nil {
		return time.Time{}, err
	}
	ent, _ := json.Marshal(p.Entitlements)
	if _, err := tx.Exec(r.Context(), `
		INSERT INTO tenant_licenses (
			company_id, license_id, deployment_mode, plan_tier, max_companies, max_active_users,
			entitlements, ai_key_mode, raw_signed_token, issued_at, expires_at, grace_period_days, last_verified_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10,$11,$12,NOW())
	`, companyID, p.LicenseID, p.DeploymentMode, p.PlanTier, p.MaxCompanies, p.MaxActiveUsers,
		string(ent), p.AIKeyMode, tok, p.IssuedAt, p.ExpiresAt, p.GracePeriodDays); err != nil {
		return time.Time{}, err
	}
	if _, err := tx.Exec(r.Context(), `UPDATE companies SET license_status = 'ACTIVE', is_read_only = FALSE WHERE id = $1`, companyID); err != nil {
		return time.Time{}, err
	}
	return p.ExpiresAt, nil
}

// ---------- Billing summary (tenant) ----------

func (s *Server) handleAdminBilling(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !requireTenantAdmin(w, claims) {
		return
	}
	pricing, err := s.loadPricing(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := map[string]any{"packs": pricing.Packs}
	var aiBal, waBal, aiUsed30, waUsed30 int
	var trialEnds string
	type ledgerDTO struct {
		CreditType string  `json:"credit_type"`
		Credits    int     `json:"credits"`
		AmountINR  float64 `json:"amount_inr"`
		Source     string  `json:"source"`
		CreatedAt  string  `json:"created_at"`
	}
	history := make([]ledgerDTO, 0)
	err = s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `SELECT ai_credit_balance, wa_credit_balance, COALESCE(trial_ends_at::text,'') FROM companies WHERE id = $1`, claims.CompanyID).Scan(&aiBal, &waBal, &trialEnds); err != nil {
			return err
		}
		_ = tx.QueryRow(r.Context(), `SELECT COALESCE(sum(credits_used),0) FROM ai_usage_ledger WHERE created_at >= NOW() - INTERVAL '30 days'`).Scan(&aiUsed30)
		_ = tx.QueryRow(r.Context(), `SELECT COALESCE(sum(credits_used),0) FROM wa_usage_ledger WHERE created_at >= NOW() - INTERVAL '30 days'`).Scan(&waUsed30)
		rows, err := tx.Query(r.Context(), `SELECT credit_type, credits, amount_inr::float8, source, created_at::text FROM credit_pack_ledger ORDER BY created_at DESC LIMIT 50`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var l ledgerDTO
			if err := rows.Scan(&l.CreditType, &l.Credits, &l.AmountINR, &l.Source, &l.CreatedAt); err != nil {
				return err
			}
			history = append(history, l)
		}
		return rows.Err()
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out["ai_credit_balance"] = aiBal
	out["wa_credit_balance"] = waBal
	out["ai_credits_used_30d"] = aiUsed30
	out["wa_messages_used_30d"] = waUsed30
	out["trial_ends_at"] = trialEnds
	out["pack_history"] = history
	writeJSON(w, http.StatusOK, out)
}

// ---------- Feature flags ----------

type flagDefDTO struct {
	FlagKey        string `json:"flag_key"`
	Description    string `json:"description"`
	DefaultEnabled bool   `json:"default_enabled"`
}

func (s *Server) loadFlagDefs(r *http.Request) ([]flagDefDTO, error) {
	_, _ = s.Store.Pool.Exec(r.Context(), `
		INSERT INTO platform_feature_flags (flag_key, description, default_enabled)
		VALUES ('tally_sync', 'Allow tenant to configure and run TallyPrime sync', TRUE)
		ON CONFLICT (flag_key) DO NOTHING
	`)
	rows, err := s.Store.Pool.Query(r.Context(), `SELECT flag_key, description, default_enabled FROM platform_feature_flags ORDER BY flag_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]flagDefDTO, 0)
	for rows.Next() {
		var f flagDefDTO
		if err := rows.Scan(&f.FlagKey, &f.Description, &f.DefaultEnabled); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func effectiveFlagsTx(r *http.Request, tx pgx.Tx, defs []flagDefDTO) (map[string]bool, map[string]bool, error) {
	eff := map[string]bool{}
	for _, d := range defs {
		eff[d.FlagKey] = d.DefaultEnabled
	}
	overrides := map[string]bool{}
	rows, err := tx.Query(r.Context(), `SELECT flag_key, enabled FROM tenant_feature_flags`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var v bool
		if err := rows.Scan(&k, &v); err != nil {
			return nil, nil, err
		}
		eff[k] = v
		overrides[k] = v
	}
	return eff, overrides, rows.Err()
}

func (s *Server) handleAdminFeatureFlags(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	defs, err := s.loadFlagDefs(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var eff map[string]bool
	err = s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var err error
		eff, _, err = effectiveFlagsTx(r, tx, defs)
		return err
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"flags": eff, "definitions": defs})
}

func (s *Server) handleSuperAdminFeatureFlags(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !requireSuperAdmin(w, claims) {
		return
	}
	switch r.Method {
	case http.MethodPost:
		var in flagDefDTO
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json")
			return
		}
		in.FlagKey = strings.ToLower(strings.TrimSpace(in.FlagKey))
		if _, err := s.Store.Pool.Exec(r.Context(), `
			INSERT INTO platform_feature_flags (flag_key, description, default_enabled) VALUES ($1,$2,$3)
			ON CONFLICT (flag_key) DO UPDATE SET description = EXCLUDED.description, default_enabled = EXCLUDED.default_enabled
		`, in.FlagKey, strings.TrimSpace(in.Description), in.DefaultEnabled); err != nil {
			writeError(w, http.StatusBadRequest, "flag_key must be lowercase snake_case (3-49 chars)")
			return
		}
	case http.MethodPut:
		var in struct {
			CompanyID string `json:"company_id"`
			FlagKey   string `json:"flag_key"`
			Enabled   *bool  `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.CompanyID == "" || in.FlagKey == "" {
			writeError(w, http.StatusBadRequest, "company_id and flag_key required")
			return
		}
		err := s.Store.WithTenantTx(r.Context(), in.CompanyID, func(tx pgx.Tx) error {
			if in.Enabled == nil {
				_, err := tx.Exec(r.Context(), `DELETE FROM tenant_feature_flags WHERE company_id = $1 AND flag_key = $2`, in.CompanyID, in.FlagKey)
				return err
			}
			if _, err := tx.Exec(r.Context(), `
				INSERT INTO tenant_feature_flags (company_id, flag_key, enabled, updated_by) VALUES ($1,$2,$3,$4)
				ON CONFLICT (company_id, flag_key) DO UPDATE SET enabled = EXCLUDED.enabled, updated_by = EXCLUDED.updated_by, updated_at = NOW()
			`, in.CompanyID, in.FlagKey, *in.Enabled, claims.UserID); err != nil {
				return err
			}
			return db.LogAudit(r.Context(), tx, in.CompanyID, "", "FEATURE_FLAG_SET", "FEATURE_FLAG", in.FlagKey, in)
		})
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	defs, err := s.loadFlagDefs(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tenants, err := s.listTenantRefs(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	type tenantFlags struct {
		CompanyID       string              `json:"company_id"`
		LegalName       string              `json:"legal_name"`
		Flags           map[string]bool     `json:"flags"`
		Overrides       map[string]bool     `json:"overrides"`
		TallySyncConfig tallySyncLicenseDTO `json:"tally_sync_license"`
	}
	items := make([]tenantFlags, 0, len(tenants))
	for _, t := range tenants {
		tf := tenantFlags{CompanyID: t.ID, LegalName: t.LegalName}
		if err := s.Store.WithTenantTx(r.Context(), t.ID, func(tx pgx.Tx) error {
			var err error
			tf.Flags, tf.Overrides, err = effectiveFlagsTx(r, tx, defs)
			if err != nil {
				return err
			}
			tf.TallySyncConfig = loadTallySyncLicenseTx(r.Context(), tx, t.ID, tf.Flags["tally_sync"])
			return nil
		}); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		items = append(items, tf)
	}
	writeJSON(w, http.StatusOK, map[string]any{"definitions": defs, "items": items})
}

// ---------- .tcp build signing & OTA ----------

type tcpBuildDTO struct {
	ID             string `json:"id"`
	Version        string `json:"version"`
	SHA256Hex      string `json:"sha256_hex"`
	SizeBytes      int64  `json:"size_bytes"`
	SignatureB64   string `json:"signature_b64"`
	ReleaseNotes   string `json:"release_notes"`
	Channel        string `json:"channel"`
	RolloutPercent int    `json:"rollout_percent"`
	CreatedAt      string `json:"created_at"`
}

const tcpCols = `id::text, version, sha256_hex, size_bytes, signature_b64, release_notes, channel, rollout_percent, created_at::text`

func scanTCP(row pgx.Row, b *tcpBuildDTO) error {
	return row.Scan(&b.ID, &b.Version, &b.SHA256Hex, &b.SizeBytes, &b.SignatureB64, &b.ReleaseNotes, &b.Channel, &b.RolloutPercent, &b.CreatedAt)
}

// tcpSigningMessage is the exact byte string the Ed25519 signature covers.
func tcpSigningMessage(version, sha256Hex string) []byte {
	return []byte("orderbeat-tcp:v1:" + version + ":" + sha256Hex)
}

// inCanary deterministically places a tenant inside a rollout percentage for a build version.
func inCanary(companyID, version string, percent int) bool {
	if percent >= 100 {
		return true
	}
	if percent <= 0 {
		return false
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(companyID + ":" + version))
	return int(h.Sum32()%100) < percent
}

func (s *Server) handleSuperAdminTCPBuilds(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !requireSuperAdmin(w, claims) {
		return
	}
	if r.Method == http.MethodPost {
		if len(s.LicensePrivKey) != ed25519.PrivateKeySize {
			writeError(w, http.StatusInternalServerError, "LICENSE_PRIVATE_KEY_B64 not configured to sign builds")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxTCPArtifactBytes*2)
		var in struct {
			Version      string `json:"version"`
			ReleaseNotes string `json:"release_notes"`
			ArtifactB64  string `json:"artifact_b64"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json or artifact too large")
			return
		}
		in.Version = strings.TrimSpace(in.Version)
		artifact, err := base64.StdEncoding.DecodeString(in.ArtifactB64)
		if in.Version == "" || err != nil || len(artifact) == 0 || len(artifact) > maxTCPArtifactBytes {
			writeError(w, http.StatusBadRequest, "version and a base64 .tcp artifact (max 20 MiB) are required")
			return
		}
		sum := sha256.Sum256(artifact)
		shaHex := hex.EncodeToString(sum[:])
		sig := base64.StdEncoding.EncodeToString(ed25519.Sign(s.LicensePrivKey, tcpSigningMessage(in.Version, shaHex)))
		var b tcpBuildDTO
		if err := scanTCP(s.Store.Pool.QueryRow(r.Context(), `
			INSERT INTO tcp_builds (version, sha256_hex, size_bytes, signature_b64, release_notes, artifact, signed_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING `+tcpCols,
			in.Version, shaHex, len(artifact), sig, strings.TrimSpace(in.ReleaseNotes), artifact, claims.UserID), &b); err != nil {
			writeError(w, http.StatusBadRequest, "version already exists")
			return
		}
		writeJSON(w, http.StatusCreated, b)
		return
	}
	rows, err := s.Store.Pool.Query(r.Context(), `SELECT `+tcpCols+` FROM tcp_builds ORDER BY created_at DESC LIMIT 100`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	out := make([]tcpBuildDTO, 0)
	for rows.Next() {
		var b tcpBuildDTO
		if err := scanTCP(rows, &b); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		out = append(out, b)
	}
	channels := map[string]int{}
	tenants, _ := s.listTenantRefs(r)
	for _, t := range tenants {
		ch := "STABLE"
		_ = s.Store.WithTenantTx(r.Context(), t.ID, func(tx pgx.Tx) error {
			_ = tx.QueryRow(r.Context(), `SELECT ota_channel FROM tenant_licenses ORDER BY created_at DESC LIMIT 1`).Scan(&ch)
			return nil
		})
		channels[ch]++
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "tenant_channels": channels})
}

func (s *Server) handleSuperAdminTCPRollout(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !requireSuperAdmin(w, claims) {
		return
	}
	var in struct {
		Channel        string `json:"channel"`
		RolloutPercent *int   `json:"rollout_percent"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	in.Channel = strings.ToUpper(strings.TrimSpace(in.Channel))
	if in.Channel != "" && in.Channel != "BETA" && in.Channel != "STABLE" && in.Channel != "REVOKED" {
		writeError(w, http.StatusBadRequest, "channel must be BETA, STABLE or REVOKED")
		return
	}
	if in.RolloutPercent != nil && (*in.RolloutPercent < 0 || *in.RolloutPercent > 100) {
		writeError(w, http.StatusBadRequest, "rollout_percent must be 0-100")
		return
	}
	var b tcpBuildDTO
	if err := scanTCP(s.Store.Pool.QueryRow(r.Context(), `
		UPDATE tcp_builds SET channel = COALESCE(NULLIF($2,''), channel), rollout_percent = COALESCE($3, rollout_percent), updated_at = NOW()
		WHERE id = $1 RETURNING `+tcpCols, r.PathValue("id"), in.Channel, in.RolloutPercent), &b); err != nil {
		writeError(w, http.StatusNotFound, "build not found")
		return
	}
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) handleSuperAdminTenantOTAChannel(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !requireSuperAdmin(w, claims) {
		return
	}
	var in struct {
		Channel string `json:"channel"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	in.Channel = strings.ToUpper(strings.TrimSpace(in.Channel))
	if in.Channel != "STABLE" && in.Channel != "BETA" && in.Channel != "LOCKED" {
		writeError(w, http.StatusBadRequest, "channel must be STABLE, BETA or LOCKED")
		return
	}
	companyID := r.PathValue("id")
	err := s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `
			UPDATE tenant_licenses SET ota_channel = $1
			WHERE id = (SELECT id FROM tenant_licenses ORDER BY created_at DESC LIMIT 1)
		`, in.Channel)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errors.New("tenant has no license to attach an OTA channel to")
		}
		return nil
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"company_id": companyID, "ota_channel": in.Channel})
}

// selectTCPBuildForTenant returns the newest build a tenant on the given channel should run.
func selectTCPBuildForTenant(companyID, tenantChannel string, builds []tcpBuildDTO) *tcpBuildDTO {
	if tenantChannel == "LOCKED" {
		return nil
	}
	for i := range builds {
		b := builds[i]
		switch {
		case b.Channel == "REVOKED":
			continue
		case b.Channel == "BETA" && tenantChannel == "BETA":
			return &builds[i]
		case b.Channel == "STABLE" && (tenantChannel == "BETA" || inCanary(companyID, b.Version, b.RolloutPercent)):
			return &builds[i]
		}
	}
	return nil
}

func (s *Server) respondLatestTDL(w http.ResponseWriter, r *http.Request, companyID, downloadPrefix string) {
	channel := "STABLE"
	_ = s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		_ = tx.QueryRow(r.Context(), `SELECT ota_channel FROM tenant_licenses ORDER BY created_at DESC LIMIT 1`).Scan(&channel)
		return nil
	})
	rows, err := s.Store.Pool.Query(r.Context(), `SELECT `+tcpCols+` FROM tcp_builds WHERE channel <> 'REVOKED' ORDER BY created_at DESC LIMIT 50`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	builds := make([]tcpBuildDTO, 0)
	for rows.Next() {
		var b tcpBuildDTO
		if err := scanTCP(rows, &b); err != nil {
			rows.Close()
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		builds = append(builds, b)
	}
	rows.Close()
	b := selectTCPBuildForTenant(companyID, channel, builds)
	var pubKeyB64 string
	if len(s.LicensePubKey) > 0 {
		pubKeyB64 = base64.StdEncoding.EncodeToString(s.LicensePubKey)
	}
	if b == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ota_channel": channel, "build": nil, "public_key_b64": pubKeyB64})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ota_channel":    channel,
		"build":          b,
		"download_url":   downloadPrefix + "/" + b.ID + "/artifact",
		"signed_message": string(tcpSigningMessage(b.Version, b.SHA256Hex)),
		"public_key_b64": pubKeyB64,
	})
}

func (s *Server) serveTDLArtifact(w http.ResponseWriter, r *http.Request, buildID string) {
	var artifact []byte
	var version, shaHex, sig string
	if err := s.Store.Pool.QueryRow(r.Context(), `
		SELECT artifact, version, sha256_hex, signature_b64 FROM tcp_builds WHERE id = $1 AND channel <> 'REVOKED'
	`, buildID).Scan(&artifact, &version, &shaHex, &sig); err != nil {
		writeError(w, http.StatusNotFound, "build not found")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", "orderbeat-"+version+".tcp"))
	w.Header().Set("X-OrderBeat-SHA256", shaHex)
	w.Header().Set("X-OrderBeat-Signature", sig)
	_, _ = w.Write(artifact)
}

func (s *Server) handleAgentTDLLatest(w http.ResponseWriter, r *http.Request) {
	companyID, ok := s.resolveAgentCompany(r, r.URL.Query().Get("company_id"))
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid agent token")
		return
	}
	s.respondLatestTDL(w, r, companyID, "/v1/agent/tdl/builds")
}

func (s *Server) handleAgentTDLArtifact(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.resolveAgentCompany(r, r.URL.Query().Get("company_id")); !ok {
		writeError(w, http.StatusUnauthorized, "invalid agent token")
		return
	}
	s.serveTDLArtifact(w, r, r.PathValue("id"))
}

func (s *Server) handleAdminTDLLatest(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "ADMIN" && !claims.CanManageSync {
		writeError(w, http.StatusForbidden, "admin or tally sync permission required")
		return
	}
	s.respondLatestTDL(w, r, claims.CompanyID, "/v1/admin/tdl/builds")
}

func (s *Server) handleAdminTDLArtifact(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "ADMIN" && !claims.CanManageSync {
		writeError(w, http.StatusForbidden, "admin or tally sync permission required")
		return
	}
	s.serveTDLArtifact(w, r, r.PathValue("id"))
}

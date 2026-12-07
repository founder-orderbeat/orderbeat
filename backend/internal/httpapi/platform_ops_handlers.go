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
			_ = tx.QueryRow(r.Context(), `SELECT COALESCE(plan_tier,'') FROM tenant_licenses WHERE company_id = $1 ORDER BY created_at DESC LIMIT 1`, t.ID).Scan(&u.PlanTier)
			_ = tx.QueryRow(r.Context(), `SELECT count(*) FROM users WHERE company_id = $1 AND status = 'ACTIVE'`, t.ID).Scan(&u.ActiveSeats)
			_ = tx.QueryRow(r.Context(), `SELECT COALESCE(sum(credits_used),0) FROM ai_usage_ledger WHERE company_id = $1 AND created_at >= $2`, t.ID, since).Scan(&u.AICreditsUsed)
			_ = tx.QueryRow(r.Context(), `SELECT COALESCE(sum(credits_used),0) FROM wa_usage_ledger WHERE company_id = $1 AND created_at >= $2`, t.ID, since).Scan(&u.WAMessagesUsed)
			_ = tx.QueryRow(r.Context(), `SELECT COALESCE(sum(byte_size),0) FROM media_objects WHERE company_id = $1`, t.ID).Scan(&storageBytes)
			_ = tx.QueryRow(r.Context(), `SELECT COALESCE(sum(amount_inr),0)::float8 FROM credit_pack_ledger WHERE company_id = $1 AND created_at >= $2`, t.ID, since).Scan(&u.PackRevenueINR)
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

func effectiveFlagsTx(r *http.Request, tx pgx.Tx, companyID string, defs []flagDefDTO) (map[string]bool, map[string]bool, error) {
	eff := map[string]bool{}
	for _, d := range defs {
		eff[d.FlagKey] = d.DefaultEnabled
	}
	overrides := map[string]bool{}
	rows, err := tx.Query(r.Context(), `SELECT flag_key, enabled FROM tenant_feature_flags WHERE company_id = $1`, companyID)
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

func (s *Server) requireTenantFlag(w http.ResponseWriter, r *http.Request, companyID, flagKey string) bool {
	var enabled bool
	var found bool
	_ = s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `SELECT enabled FROM tenant_feature_flags WHERE company_id = $1 AND flag_key = $2`, companyID, flagKey).Scan(&enabled); err == nil {
			found = true
		}
		return nil
	})
	if !found {
		if err := s.Store.Pool.QueryRow(r.Context(), `SELECT default_enabled FROM platform_feature_flags WHERE flag_key = $1`, flagKey).Scan(&enabled); err == nil {
			found = true
		}
	}
	if !found {
		return true
	}
	if !enabled {
		writeError(w, http.StatusForbidden, "module "+flagKey+" is disabled for this tenant")
		return false
	}
	return true
}

func (s *Server) handleAdminFeatureFlags(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if r.Method == http.MethodPut {
		if claims.Role != "ADMIN" {
			writeError(w, http.StatusForbidden, "tenant admin role required")
			return
		}
		var in struct {
			FlagKey string `json:"flag_key"`
			Enabled bool   `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.FlagKey) == "" {
			writeError(w, http.StatusBadRequest, "flag_key and enabled required")
			return
		}
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			if _, err := tx.Exec(r.Context(), `
				INSERT INTO tenant_feature_flags (company_id, flag_key, enabled, updated_by) VALUES ($1,$2,$3,$4)
				ON CONFLICT (company_id, flag_key) DO UPDATE SET enabled = EXCLUDED.enabled, updated_by = EXCLUDED.updated_by, updated_at = NOW()
			`, claims.CompanyID, strings.TrimSpace(in.FlagKey), in.Enabled, claims.UserID); err != nil {
				return err
			}
			return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "TENANT_MODULE_TOGGLED", "FEATURE_FLAG", in.FlagKey, in)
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
	var eff map[string]bool
	err = s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var err error
		eff, _, err = effectiveFlagsTx(r, tx, claims.CompanyID, defs)
		return err
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"flags": eff, "definitions": defs})
}

func (s *Server) handleSuperAdminFeatureFlags(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if r.Method == http.MethodPost {
		if !requireSuperAdmin(w, claims) {
			return
		}
	} else if claims.Role != "SUPER_ADMIN" && claims.Role != "PLATFORM_ADMIN" {
		writeError(w, http.StatusForbidden, "super-admin or platform-admin role required")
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
			return nil
		})
		if err == nil {
			_ = s.Store.WithTenantTx(r.Context(), platformCompanyID, func(tx pgx.Tx) error {
				return db.LogAudit(r.Context(), tx, platformCompanyID, claims.UserID, "FEATURE_FLAG_SET", "FEATURE_FLAG", in.FlagKey, in)
			})
		}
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
			tf.Flags, tf.Overrides, err = effectiveFlagsTx(r, tx, t.ID, defs)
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

type platformIntegrationsDTO struct {
	AIProvider      string `json:"ai_provider"`
	GeminiAPIKey    string `json:"gemini_api_key"`
	GeminiModel     string `json:"gemini_model"`
	OpenAIAPIKey    string `json:"openai_api_key"`
	OpenAIBaseURL   string `json:"openai_base_url"`
	OpenAIModel     string `json:"openai_model"`
	AnthropicAPIKey string `json:"anthropic_api_key"`
	AnthropicModel  string `json:"anthropic_model"`
	SMSProvider     string `json:"sms_provider"`
	SMSWebhookURL   string `json:"sms_webhook_url"`
	SMSSenderID     string `json:"sms_sender_id"`
	SMSAPIKey       string `json:"sms_api_key"`
	WAProvider      string `json:"wa_provider"`
	WAPhoneNumberID string `json:"wa_phone_number_id"`
	WAEndpointURL   string `json:"wa_endpoint_url"`
	WAAccessToken   string `json:"wa_access_token"`
	EmailProvider   string `json:"email_provider"`
	EmailFrom       string `json:"email_from"`
	EmailSMTPHost   string `json:"email_smtp_host"`
	EmailSMTPPort   string `json:"email_smtp_port"`
	EmailAPIKey     string `json:"email_api_key"`
}

func maskSecret(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) <= 4 {
		return "••••"
	}
	return "••••" + s[len(s)-4:]
}

func resolveUpdatedSecret(incoming, existing string) string {
	trimmed := strings.TrimSpace(incoming)
	if strings.HasPrefix(trimmed, "••••") {
		return existing
	}
	return trimmed
}

func (s *Server) loadPlatformIntegrations(r *http.Request, companyID string) platformIntegrationsDTO {
	out := platformIntegrationsDTO{
		AIProvider:      s.Cfg.AIProvider,
		GeminiAPIKey:    s.Cfg.GeminiAPIKey,
		GeminiModel:     s.Cfg.GeminiModel,
		OpenAIAPIKey:    s.Cfg.OpenAIAPIKey,
		OpenAIBaseURL:   s.Cfg.OpenAIBaseURL,
		OpenAIModel:     s.Cfg.OpenAIModel,
		AnthropicAPIKey: s.Cfg.AnthropicAPIKey,
		AnthropicModel:  s.Cfg.AnthropicModel,
		SMSProvider:     "dev_console",
		SMSWebhookURL:   s.Cfg.SMSWebhookURL,
		WAProvider:      "disabled",
	}
	if s.Cfg.SMSWebhookURL != "" {
		out.SMSProvider = "webhook"
	}
	var ledgerRaw []byte
	_ = s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `SELECT COALESCE(ledger_mappings, '{}'::jsonb) FROM company_policies WHERE company_id = $1`, companyID).Scan(&ledgerRaw)
	})
	ledgerMap := map[string]any{}
	if len(ledgerRaw) > 0 && json.Unmarshal(ledgerRaw, &ledgerMap) == nil {
		if rawInt, ok := ledgerMap["_platform_integrations"]; ok {
			if b, err := json.Marshal(rawInt); err == nil {
				var stored platformIntegrationsDTO
				if json.Unmarshal(b, &stored) == nil {
					if stored.AIProvider != "" {
						out.AIProvider = stored.AIProvider
					}
					if stored.GeminiAPIKey != "" {
						out.GeminiAPIKey = stored.GeminiAPIKey
					}
					if stored.GeminiModel != "" {
						out.GeminiModel = stored.GeminiModel
					}
					if stored.OpenAIAPIKey != "" {
						out.OpenAIAPIKey = stored.OpenAIAPIKey
					}
					if stored.OpenAIBaseURL != "" {
						out.OpenAIBaseURL = stored.OpenAIBaseURL
					}
					if stored.OpenAIModel != "" {
						out.OpenAIModel = stored.OpenAIModel
					}
					if stored.AnthropicAPIKey != "" {
						out.AnthropicAPIKey = stored.AnthropicAPIKey
					}
					if stored.AnthropicModel != "" {
						out.AnthropicModel = stored.AnthropicModel
					}
					if stored.SMSProvider != "" {
						out.SMSProvider = stored.SMSProvider
					}
					if stored.SMSWebhookURL != "" {
						out.SMSWebhookURL = stored.SMSWebhookURL
					}
					out.SMSSenderID = stored.SMSSenderID
					out.SMSAPIKey = stored.SMSAPIKey
					if stored.WAProvider != "" {
						out.WAProvider = stored.WAProvider
					}
					out.WAPhoneNumberID = stored.WAPhoneNumberID
					out.WAEndpointURL = stored.WAEndpointURL
					out.WAAccessToken = stored.WAAccessToken
					if stored.EmailProvider != "" {
						out.EmailProvider = stored.EmailProvider
					} else {
						out.EmailProvider = "disabled"
					}
					out.EmailFrom = stored.EmailFrom
					out.EmailSMTPHost = stored.EmailSMTPHost
					out.EmailSMTPPort = stored.EmailSMTPPort
					out.EmailAPIKey = stored.EmailAPIKey
				}
			}
		}
	}
	return out
}

func (s *Server) handleSuperAdminIntegrations(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !requireSuperAdmin(w, claims) {
		return
	}
	cur := s.loadPlatformIntegrations(r, claims.CompanyID)
	if r.Method == http.MethodPut {
		var in platformIntegrationsDTO
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json")
			return
		}
		in.GeminiAPIKey = resolveUpdatedSecret(in.GeminiAPIKey, cur.GeminiAPIKey)
		in.OpenAIAPIKey = resolveUpdatedSecret(in.OpenAIAPIKey, cur.OpenAIAPIKey)
		in.AnthropicAPIKey = resolveUpdatedSecret(in.AnthropicAPIKey, cur.AnthropicAPIKey)
		in.SMSAPIKey = resolveUpdatedSecret(in.SMSAPIKey, cur.SMSAPIKey)
		in.WAAccessToken = resolveUpdatedSecret(in.WAAccessToken, cur.WAAccessToken)
		in.EmailAPIKey = resolveUpdatedSecret(in.EmailAPIKey, cur.EmailAPIKey)
		if in.AIProvider == "" {
			in.AIProvider = "auto"
		}
		if in.SMSProvider == "" {
			in.SMSProvider = "dev_console"
		}
		if in.WAProvider == "" {
			in.WAProvider = "disabled"
		}
		if in.EmailProvider == "" {
			in.EmailProvider = "disabled"
		}
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			var ledgerRaw []byte
			_ = tx.QueryRow(r.Context(), `SELECT COALESCE(ledger_mappings, '{}'::jsonb) FROM company_policies WHERE company_id = $1`, claims.CompanyID).Scan(&ledgerRaw)
			ledgerMap := map[string]any{}
			if len(ledgerRaw) > 0 {
				_ = json.Unmarshal(ledgerRaw, &ledgerMap)
			}
			ledgerMap["_platform_integrations"] = in
			raw, _ := json.Marshal(ledgerMap)
			if _, err := tx.Exec(r.Context(), `UPDATE company_policies SET ledger_mappings = $2::jsonb, updated_at = NOW() WHERE company_id = $1`, claims.CompanyID, string(raw)); err != nil {
				return err
			}
			return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "PLATFORM_INTEGRATIONS_UPDATED", "INTEGRATIONS", claims.CompanyID, map[string]string{
				"ai_provider":  in.AIProvider,
				"sms_provider": in.SMSProvider,
				"wa_provider":  in.WAProvider,
			})
		})
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}

		// Hot-swap live AI and SMS providers without restarting the server.
		s.Cfg.AIProvider = in.AIProvider
		s.Cfg.GeminiAPIKey = in.GeminiAPIKey
		s.Cfg.GeminiModel = in.GeminiModel
		s.Cfg.OpenAIAPIKey = in.OpenAIAPIKey
		s.Cfg.OpenAIBaseURL = in.OpenAIBaseURL
		s.Cfg.OpenAIModel = in.OpenAIModel
		s.Cfg.AnthropicAPIKey = in.AnthropicAPIKey
		s.Cfg.AnthropicModel = in.AnthropicModel
		s.AI.Provider = selectAIProvider(s.Cfg)

		s.Cfg.SMSWebhookURL = in.SMSWebhookURL
		if in.SMSProvider == "webhook" && strings.TrimSpace(in.SMSWebhookURL) != "" {
			s.Auth.SMS = &auth.WebhookSMSProvider{WebhookURL: strings.TrimSpace(in.SMSWebhookURL), Client: &http.Client{Timeout: 5 * time.Second}}
		} else {
			s.Auth.SMS = nil
		}
		cur = in
	}

	masked := cur
	masked.GeminiAPIKey = maskSecret(cur.GeminiAPIKey)
	masked.OpenAIAPIKey = maskSecret(cur.OpenAIAPIKey)
	masked.AnthropicAPIKey = maskSecret(cur.AnthropicAPIKey)
	masked.SMSAPIKey = maskSecret(cur.SMSAPIKey)
	masked.WAAccessToken = maskSecret(cur.WAAccessToken)
	masked.EmailAPIKey = maskSecret(cur.EmailAPIKey)
	writeJSON(w, http.StatusOK, masked)
}

// ---------- Platform Support & Consent-Gated Tenant Access ----------

type supportRequestDTO struct {
	ID              string  `json:"id"`
	CompanyID       string  `json:"company_id"`
	LegalName       string  `json:"legal_name"`
	WorkspaceCode   string  `json:"workspace_code"`
	SupportUserID   string  `json:"support_user_id"`
	SupportUserName string  `json:"support_user_name"`
	Reason          string  `json:"reason"`
	AccessScope     string  `json:"access_scope"`
	DurationHours   int     `json:"duration_hours"`
	Status          string  `json:"status"`
	ExpiresAt       *string `json:"expires_at,omitempty"`
	CreatedAt       string  `json:"created_at"`
}

func (s *Server) handleSupportRequests(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "PLATFORM_SUPPORT" && claims.Role != "SUPER_ADMIN" {
		writeError(w, http.StatusForbidden, "platform support or super-admin role required")
		return
	}
	if r.Method == http.MethodPost {
		var in struct {
			CompanyID     string `json:"company_id"`
			Reason        string `json:"reason"`
			AccessScope   string `json:"access_scope"`
			DurationHours int    `json:"duration_hours"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.CompanyID) == "" || strings.TrimSpace(in.Reason) == "" {
			writeError(w, http.StatusBadRequest, "company_id and reason required")
			return
		}
		if in.AccessScope != "FULL_ADMIN" {
			in.AccessScope = "VIEW_AND_SYNC"
		}
		if in.DurationHours <= 0 || in.DurationHours > 24 {
			in.DurationHours = 2
		}
		var supportName string
		_ = s.Store.Pool.QueryRow(r.Context(), `SELECT full_name FROM users WHERE id = $1`, claims.UserID).Scan(&supportName)
		if supportName == "" {
			supportName = "Platform Support"
		}
		reqID := uuid.NewString()
		err := s.Store.WithTenantTx(r.Context(), in.CompanyID, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `
				INSERT INTO support_access_requests (id, company_id, support_user_id, support_user_name, reason, access_scope, duration_hours, status)
				VALUES ($1,$2,$3,$4,$5,$6,$7,'PENDING')
			`, reqID, in.CompanyID, claims.UserID, supportName, strings.TrimSpace(in.Reason), in.AccessScope, in.DurationHours)
			if err != nil {
				return err
			}
			return db.LogAudit(r.Context(), tx, in.CompanyID, "", "SUPPORT_ACCESS_REQUESTED", "SUPPORT_REQUEST", reqID, in)
		})
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": reqID, "status": "PENDING"})
		return
	}

	rows, err := s.Store.Pool.Query(r.Context(), `
		SELECT sr.id::text, sr.company_id::text, c.legal_name, COALESCE(c.workspace_code, c.code, ''),
		       sr.support_user_id::text, sr.support_user_name, sr.reason, sr.access_scope,
		       sr.duration_hours, sr.status, sr.expires_at::text, sr.created_at::text
		FROM support_access_requests sr
		JOIN companies c ON c.id = sr.company_id
		ORDER BY sr.created_at DESC
		LIMIT 50
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	items := make([]supportRequestDTO, 0)
	for rows.Next() {
		var it supportRequestDTO
		if err := rows.Scan(&it.ID, &it.CompanyID, &it.LegalName, &it.WorkspaceCode, &it.SupportUserID, &it.SupportUserName, &it.Reason, &it.AccessScope, &it.DurationHours, &it.Status, &it.ExpiresAt, &it.CreatedAt); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		items = append(items, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleSupportEnterTenant(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "PLATFORM_SUPPORT" && claims.Role != "SUPER_ADMIN" {
		writeError(w, http.StatusForbidden, "platform support or super-admin role required")
		return
	}
	reqID := r.PathValue("id")
	var companyID, wsCode, legalName, scope, status, supportName string
	var expiresAt time.Time
	var hasExp bool
	var expPtr *time.Time
	err := s.Store.Pool.QueryRow(r.Context(), `
		SELECT sr.company_id::text, COALESCE(c.workspace_code, c.code, ''), c.legal_name,
		       sr.access_scope, sr.status, sr.support_user_name, sr.expires_at
		FROM support_access_requests sr
		JOIN companies c ON c.id = sr.company_id
		WHERE sr.id = $1
	`, reqID).Scan(&companyID, &wsCode, &legalName, &scope, &status, &supportName, &expPtr)
	if err != nil {
		writeError(w, http.StatusNotFound, "support request not found")
		return
	}
	if expPtr != nil {
		expiresAt = *expPtr
		hasExp = true
	}
	if status != "APPROVED" || !hasExp || time.Now().UTC().After(expiresAt) {
		writeError(w, http.StatusForbidden, "support access is not approved or has expired")
		return
	}
	scopedRole := "ACCOUNTANT"
	if scope == "FULL_ADMIN" {
		scopedRole = "ADMIN"
	}
	ttl := time.Until(expiresAt)
	tok, expSec, err := s.Auth.MintSupportSessionToken(companyID, claims.UserID, scopedRole, reqID, ttl)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		return db.LogAudit(r.Context(), tx, companyID, "", "SUPPORT_IMPERSONATION_STARTED", "SUPPORT_REQUEST", reqID, map[string]string{
			"support_user": supportName,
			"access_scope": scope,
		})
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":    tok,
		"refresh_token":   "",
		"session_id":      "support-" + reqID,
		"device_id":       "platform-support",
		"company_id":      companyID,
		"user_id":         claims.UserID,
		"full_name":       supportName + " [Support]",
		"role":            scopedRole,
		"can_manage_sync": true,
		"workspace_code":  wsCode,
		"legal_name":      legalName,
		"expires_in_sec":  expSec,
		"access_scope":    scope,
	})
}

func (s *Server) handleAdminSupportRequests(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "ADMIN" {
		writeError(w, http.StatusForbidden, "admin role required")
		return
	}
	rows, err := s.Store.Pool.Query(r.Context(), `
		SELECT sr.id::text, sr.company_id::text, c.legal_name, COALESCE(c.workspace_code, c.code, ''),
		       sr.support_user_id::text, sr.support_user_name, sr.reason, sr.access_scope,
		       sr.duration_hours, sr.status, sr.expires_at::text, sr.created_at::text
		FROM support_access_requests sr
		JOIN companies c ON c.id = sr.company_id
		WHERE sr.company_id = $1
		ORDER BY sr.created_at DESC
		LIMIT 25
	`, claims.CompanyID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	items := make([]supportRequestDTO, 0)
	for rows.Next() {
		var it supportRequestDTO
		if err := rows.Scan(&it.ID, &it.CompanyID, &it.LegalName, &it.WorkspaceCode, &it.SupportUserID, &it.SupportUserName, &it.Reason, &it.AccessScope, &it.DurationHours, &it.Status, &it.ExpiresAt, &it.CreatedAt); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		items = append(items, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleAdminDecideSupportRequest(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "ADMIN" {
		writeError(w, http.StatusForbidden, "admin role required")
		return
	}
	reqID := r.PathValue("id")
	var in struct {
		Action      string `json:"action"`       // APPROVE | DENY | REVOKE
		AccessScope string `json:"access_scope"` // optional override: VIEW_AND_SYNC | FULL_ADMIN
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	action := strings.ToUpper(strings.TrimSpace(in.Action))
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var curHours int
		var curScope string
		if err := tx.QueryRow(r.Context(), `
			SELECT duration_hours, access_scope FROM support_access_requests WHERE id = $1 AND company_id = $2
		`, reqID, claims.CompanyID).Scan(&curHours, &curScope); err != nil {
			return errors.New("support request not found")
		}
		if in.AccessScope == "VIEW_AND_SYNC" || in.AccessScope == "FULL_ADMIN" {
			curScope = in.AccessScope
		}
		switch action {
		case "APPROVE":
			_, err := tx.Exec(r.Context(), `
				UPDATE support_access_requests
				SET status = 'APPROVED', access_scope = $3, reviewed_by = $4,
				    expires_at = NOW() + ($5 * INTERVAL '1 hour'), updated_at = NOW()
				WHERE id = $1 AND company_id = $2
			`, reqID, claims.CompanyID, curScope, claims.UserID, curHours)
			if err != nil {
				return err
			}
			return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "SUPPORT_ACCESS_APPROVED", "SUPPORT_REQUEST", reqID, map[string]any{"access_scope": curScope})
		case "DENY":
			_, err := tx.Exec(r.Context(), `
				UPDATE support_access_requests SET status = 'DENIED', reviewed_by = $3, updated_at = NOW()
				WHERE id = $1 AND company_id = $2
			`, reqID, claims.CompanyID, claims.UserID)
			if err != nil {
				return err
			}
			return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "SUPPORT_ACCESS_DENIED", "SUPPORT_REQUEST", reqID, nil)
		case "REVOKE":
			_, err := tx.Exec(r.Context(), `
				UPDATE support_access_requests SET status = 'REVOKED', reviewed_by = $3, expires_at = NOW(), updated_at = NOW()
				WHERE id = $1 AND company_id = $2
			`, reqID, claims.CompanyID, claims.UserID)
			if err != nil {
				return err
			}
			return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "SUPPORT_ACCESS_REVOKED", "SUPPORT_REQUEST", reqID, nil)
		default:
			return errors.New("action must be APPROVE, DENY, or REVOKE")
		}
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": reqID, "action": action})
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

func (s *Server) handlePublicDemoRequest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name       string `json:"name"`
		Company    string `json:"company_name"`
		Phone      string `json:"phone"`
		TallySetup string `json:"tally_setup"`
		Notes      string `json:"notes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Company = strings.TrimSpace(in.Company)
	in.Phone = strings.TrimSpace(in.Phone)
	in.TallySetup = strings.TrimSpace(in.TallySetup)
	in.Notes = strings.TrimSpace(in.Notes)
	if in.Name == "" || in.Company == "" || in.Phone == "" {
		writeError(w, http.StatusBadRequest, "name, company_name, and phone are required")
		return
	}
	if in.TallySetup == "" {
		in.TallySetup = "Single Tally Company"
	}
	id := uuid.NewString()
	ip := clientIP(r)
	_, err := s.Store.Pool.Exec(r.Context(), `
		INSERT INTO demo_requests (id, name, company_name, phone, tally_setup, notes, source_ip, source, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'WEBSITE', 'NEW')
	`, id, in.Name, in.Company, in.Phone, in.TallySetup, in.Notes, ip)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_, _ = s.Store.Pool.Exec(r.Context(), `
		INSERT INTO demo_lead_activities (lead_id, actor_name, activity_type, stage_to, note)
		VALUES ($1, 'Website Form', 'CREATED', 'NEW', $2)
	`, id, "Submitted via OrderBeat website")
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":     id,
		"status": "NEW",
	})
}

func canAccessDemoLeads(role string) bool {
	return role == "SUPER_ADMIN" || role == "PLATFORM_ADMIN" || role == "PLATFORM_SUPPORT" || role == "PLATFORM_SALES"
}

func isValidLeadStage(s string) bool {
	switch s {
	case "NEW", "CONTACTED", "DEMO_SCHEDULED", "DEMO_DONE", "PILOT_TRIAL", "WON", "LOST", "SCHEDULED", "CLOSED":
		return true
	default:
		return false
	}
}

func (s *Server) handleSuperAdminDemoRequests(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !canAccessDemoLeads(claims.Role) {
		writeError(w, http.StatusForbidden, "super-admin, support, or sales role required")
		return
	}
	rows, err := s.Store.Pool.Query(r.Context(), `
		SELECT id::text, name, company_name, phone, tally_setup, notes, source_ip,
		       COALESCE(source, 'WEBSITE'), COALESCE(assigned_to, ''), COALESCE(next_follow_up, ''),
		       status, created_at::text
		FROM demo_requests
		ORDER BY created_at DESC
		LIMIT 100
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	type demoReqDTO struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		Company      string `json:"company_name"`
		Phone        string `json:"phone"`
		TallySetup   string `json:"tally_setup"`
		Notes        string `json:"notes"`
		SourceIP     string `json:"source_ip"`
		Source       string `json:"source"`
		AssignedTo   string `json:"assigned_to"`
		NextFollowUp string `json:"next_follow_up"`
		Status       string `json:"status"`
		CreatedAt    string `json:"created_at"`
	}
	items := make([]demoReqDTO, 0)
	for rows.Next() {
		var it demoReqDTO
		if err := rows.Scan(&it.ID, &it.Name, &it.Company, &it.Phone, &it.TallySetup, &it.Notes, &it.SourceIP, &it.Source, &it.AssignedTo, &it.NextFollowUp, &it.Status, &it.CreatedAt); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		items = append(items, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleSuperAdminCreateDemoRequest(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !canAccessDemoLeads(claims.Role) {
		writeError(w, http.StatusForbidden, "super-admin, support, or sales role required")
		return
	}
	var in struct {
		Name         string `json:"name"`
		Company      string `json:"company_name"`
		Phone        string `json:"phone"`
		TallySetup   string `json:"tally_setup"`
		Notes        string `json:"notes"`
		Source       string `json:"source"`
		AssignedTo   string `json:"assigned_to"`
		NextFollowUp string `json:"next_follow_up"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Company = strings.TrimSpace(in.Company)
	in.Phone = strings.TrimSpace(in.Phone)
	in.TallySetup = strings.TrimSpace(in.TallySetup)
	in.Notes = strings.TrimSpace(in.Notes)
	in.Source = strings.ToUpper(strings.TrimSpace(in.Source))
	in.AssignedTo = strings.TrimSpace(in.AssignedTo)
	in.NextFollowUp = strings.TrimSpace(in.NextFollowUp)
	if in.Name == "" || in.Company == "" || in.Phone == "" {
		writeError(w, http.StatusBadRequest, "name, company_name, and phone are required")
		return
	}
	if in.TallySetup == "" {
		in.TallySetup = "Single Tally Company"
	}
	if in.Source == "" {
		in.Source = "OUTBOUND"
	}
	var actorName string
	_ = s.Store.Pool.QueryRow(r.Context(), `SELECT COALESCE(full_name, '') FROM users WHERE id = $1`, claims.UserID).Scan(&actorName)
	if actorName == "" {
		actorName = claims.Role
	}
	if in.AssignedTo == "" {
		in.AssignedTo = actorName
	}
	id := uuid.NewString()
	_, err := s.Store.Pool.Exec(r.Context(), `
		INSERT INTO demo_requests (id, name, company_name, phone, tally_setup, notes, source_ip, source, assigned_to, next_follow_up, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'NEW')
	`, id, in.Name, in.Company, in.Phone, in.TallySetup, in.Notes, clientIP(r), in.Source, in.AssignedTo, in.NextFollowUp)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_, _ = s.Store.Pool.Exec(r.Context(), `
		INSERT INTO demo_lead_activities (lead_id, actor_user_id, actor_name, activity_type, stage_to, note)
		VALUES ($1, $2, $3, 'CREATED', 'NEW', $4)
	`, id, claims.UserID, actorName, "Lead added ("+in.Source+")")
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "status": "NEW"})
}

func (s *Server) handleSuperAdminUpdateDemoRequest(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !canAccessDemoLeads(claims.Role) {
		writeError(w, http.StatusForbidden, "super-admin, support, or sales role required")
		return
	}
	id := r.PathValue("id")
	var in struct {
		Status       string `json:"status"`
		AssignedTo   string `json:"assigned_to"`
		NextFollowUp string `json:"next_follow_up"`
		Note         string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	in.Status = strings.ToUpper(strings.TrimSpace(in.Status))
	if in.Status != "" && !isValidLeadStage(in.Status) {
		writeError(w, http.StatusBadRequest, "invalid lead stage")
		return
	}
	var prevStatus, prevAssigned, prevFollow string
	err := s.Store.Pool.QueryRow(r.Context(), `
		SELECT status, COALESCE(assigned_to,''), COALESCE(next_follow_up,'') FROM demo_requests WHERE id = $1
	`, id).Scan(&prevStatus, &prevAssigned, &prevFollow)
	if err != nil {
		writeError(w, http.StatusNotFound, "demo request not found")
		return
	}
	nextStatus := prevStatus
	if in.Status != "" {
		nextStatus = in.Status
	}
	nextAssigned := prevAssigned
	if strings.TrimSpace(in.AssignedTo) != "" {
		nextAssigned = strings.TrimSpace(in.AssignedTo)
	}
	nextFollow := prevFollow
	if strings.TrimSpace(in.NextFollowUp) != "" {
		nextFollow = strings.TrimSpace(in.NextFollowUp)
	}
	_, err = s.Store.Pool.Exec(r.Context(), `
		UPDATE demo_requests SET status = $2, assigned_to = $3, next_follow_up = $4 WHERE id = $1
	`, id, nextStatus, nextAssigned, nextFollow)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var actorName string
	_ = s.Store.Pool.QueryRow(r.Context(), `SELECT COALESCE(full_name, '') FROM users WHERE id = $1`, claims.UserID).Scan(&actorName)
	if actorName == "" {
		actorName = claims.Role
	}
	if nextStatus != prevStatus {
		_, _ = s.Store.Pool.Exec(r.Context(), `
			INSERT INTO demo_lead_activities (lead_id, actor_user_id, actor_name, activity_type, stage_from, stage_to, note)
			VALUES ($1, $2, $3, 'STAGE_CHANGE', $4, $5, $6)
		`, id, claims.UserID, actorName, prevStatus, nextStatus, strings.TrimSpace(in.Note))
	} else if strings.TrimSpace(in.Note) != "" || nextAssigned != prevAssigned || nextFollow != prevFollow {
		noteText := strings.TrimSpace(in.Note)
		if noteText == "" {
			noteText = fmt.Sprintf("Updated owner=%s follow-up=%s", nextAssigned, nextFollow)
		}
		_, _ = s.Store.Pool.Exec(r.Context(), `
			INSERT INTO demo_lead_activities (lead_id, actor_user_id, actor_name, activity_type, note)
			VALUES ($1, $2, $3, 'UPDATE', $4)
		`, id, claims.UserID, actorName, noteText)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":             id,
		"status":         nextStatus,
		"assigned_to":    nextAssigned,
		"next_follow_up": nextFollow,
	})
}

func (s *Server) handleDemoLeadTimeline(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !canAccessDemoLeads(claims.Role) {
		writeError(w, http.StatusForbidden, "super-admin, support, or sales role required")
		return
	}
	leadID := r.PathValue("id")
	if r.Method == http.MethodPost {
		var in struct {
			ActivityType string `json:"activity_type"`
			Note         string `json:"note"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		in.Note = strings.TrimSpace(in.Note)
		if in.Note == "" {
			writeError(w, http.StatusBadRequest, "note is required")
			return
		}
		actType := strings.ToUpper(strings.TrimSpace(in.ActivityType))
		if actType == "" {
			actType = "NOTE"
		}
		var actorName string
		_ = s.Store.Pool.QueryRow(r.Context(), `SELECT COALESCE(full_name, '') FROM users WHERE id = $1`, claims.UserID).Scan(&actorName)
		if actorName == "" {
			actorName = claims.Role
		}
		id := uuid.NewString()
		_, err := s.Store.Pool.Exec(r.Context(), `
			INSERT INTO demo_lead_activities (id, lead_id, actor_user_id, actor_name, activity_type, note)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, id, leadID, claims.UserID, actorName, actType, in.Note)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": id})
		return
	}

	rows, err := s.Store.Pool.Query(r.Context(), `
		SELECT id::text, lead_id::text, COALESCE(actor_name, ''), activity_type, COALESCE(stage_from, ''), COALESCE(stage_to, ''), COALESCE(note, ''), created_at::text
		FROM demo_lead_activities
		WHERE lead_id = $1
		ORDER BY created_at DESC
		LIMIT 100
	`, leadID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	type actDTO struct {
		ID           string `json:"id"`
		LeadID       string `json:"lead_id"`
		ActorName    string `json:"actor_name"`
		ActivityType string `json:"activity_type"`
		StageFrom    string `json:"stage_from"`
		StageTo      string `json:"stage_to"`
		Note         string `json:"note"`
		CreatedAt    string `json:"created_at"`
	}
	items := make([]actDTO, 0)
	for rows.Next() {
		var it actDTO
		if err := rows.Scan(&it.ID, &it.LeadID, &it.ActorName, &it.ActivityType, &it.StageFrom, &it.StageTo, &it.Note, &it.CreatedAt); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		items = append(items, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

const platformCompanyID = "00000000-0000-0000-0000-0000000000ff"

func canManagePlatformRole(actorRole, targetRole string) bool {
	if actorRole == "SUPER_ADMIN" {
		return targetRole == "SUPER_ADMIN" || targetRole == "PLATFORM_ADMIN" || targetRole == "PLATFORM_SALES" || targetRole == "PLATFORM_SUPPORT"
	}
	if actorRole == "PLATFORM_ADMIN" {
		return targetRole == "PLATFORM_SALES" || targetRole == "PLATFORM_SUPPORT"
	}
	return false
}

func (s *Server) handlePlatformTeam(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "SUPER_ADMIN" && claims.Role != "PLATFORM_ADMIN" {
		writeError(w, http.StatusForbidden, "super-admin or platform-admin role required")
		return
	}
	if r.Method == http.MethodPost {
		var in struct {
			FullName  string `json:"full_name"`
			PhoneE164 string `json:"phone_e164"`
			Email     string `json:"email"`
			Role      string `json:"role"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		in.FullName = strings.TrimSpace(in.FullName)
		in.PhoneE164 = strings.TrimSpace(in.PhoneE164)
		in.Email = strings.ToLower(strings.TrimSpace(in.Email))
		in.Role = strings.ToUpper(strings.TrimSpace(in.Role))
		if in.FullName == "" || in.PhoneE164 == "" {
			writeError(w, http.StatusBadRequest, "full_name and phone_e164 are required")
			return
		}
		if !canManagePlatformRole(claims.Role, in.Role) {
			writeError(w, http.StatusForbidden, "insufficient privilege to create "+in.Role)
			return
		}
		id := uuid.NewString()
		err := s.Store.WithTenantTx(r.Context(), platformCompanyID, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `
				INSERT INTO users (id, company_id, full_name, phone_e164, email, role, can_manage_sync, status)
				VALUES ($1, $2, $3, $4, NULLIF($5,''), $6, FALSE, 'ACTIVE')
			`, id, platformCompanyID, in.FullName, in.PhoneE164, in.Email, in.Role)
			if err != nil {
				return err
			}
			return db.LogAudit(r.Context(), tx, platformCompanyID, claims.UserID, "PLATFORM_TEAM_ADDED", "USER", id, in)
		})
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": id, "role": in.Role, "status": "ACTIVE"})
		return
	}

	var rows pgx.Rows
	err := s.Store.WithTenantTx(r.Context(), platformCompanyID, func(tx pgx.Tx) error {
		var qErr error
		rows, qErr = tx.Query(r.Context(), `
			SELECT id::text, full_name, phone_e164, COALESCE(email, ''), role, status, created_at::text
			FROM users
			WHERE company_id = $1
			ORDER BY CASE role WHEN 'SUPER_ADMIN' THEN 1 WHEN 'PLATFORM_ADMIN' THEN 2 WHEN 'PLATFORM_SUPPORT' THEN 3 WHEN 'PLATFORM_SALES' THEN 4 ELSE 5 END, created_at ASC
		`, platformCompanyID)
		return qErr
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	type teamRow struct {
		ID        string `json:"id"`
		FullName  string `json:"full_name"`
		PhoneE164 string `json:"phone_e164"`
		Email     string `json:"email"`
		Role      string `json:"role"`
		Status    string `json:"status"`
		CreatedAt string `json:"created_at"`
	}
	items := make([]teamRow, 0)
	if rows != nil {
		defer rows.Close()
		for rows.Next() {
			var it teamRow
			if err := rows.Scan(&it.ID, &it.FullName, &it.PhoneE164, &it.Email, &it.Role, &it.Status, &it.CreatedAt); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			items = append(items, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handlePlatformTeamUpdate(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "SUPER_ADMIN" && claims.Role != "PLATFORM_ADMIN" {
		writeError(w, http.StatusForbidden, "super-admin or platform-admin role required")
		return
	}
	targetID := r.PathValue("id")
	var in struct {
		Role   string `json:"role"`
		Status string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	in.Role = strings.ToUpper(strings.TrimSpace(in.Role))
	in.Status = strings.ToUpper(strings.TrimSpace(in.Status))

	err := s.Store.WithTenantTx(r.Context(), platformCompanyID, func(tx pgx.Tx) error {
		var curRole, curStatus string
		if err := tx.QueryRow(r.Context(), `SELECT role, status FROM users WHERE id = $1 AND company_id = $2`, targetID, platformCompanyID).Scan(&curRole, &curStatus); err != nil {
			return fmt.Errorf("platform team member not found")
		}
		if !canManagePlatformRole(claims.Role, curRole) {
			return fmt.Errorf("forbidden: cannot manage %s", curRole)
		}
		nextRole := curRole
		if in.Role != "" {
			if !canManagePlatformRole(claims.Role, in.Role) {
				return fmt.Errorf("forbidden: cannot assign %s", in.Role)
			}
			nextRole = in.Role
		}
		nextStatus := curStatus
		if in.Status != "" {
			if in.Status != "ACTIVE" && in.Status != "SUSPENDED" {
				return fmt.Errorf("status must be ACTIVE or SUSPENDED")
			}
			nextStatus = in.Status
		}
		if _, err := tx.Exec(r.Context(), `UPDATE users SET role = $2, status = $3 WHERE id = $1`, targetID, nextRole, nextStatus); err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, platformCompanyID, claims.UserID, "PLATFORM_TEAM_UPDATED", "USER", targetID, map[string]string{"role": nextRole, "status": nextStatus})
	})
	if err != nil {
		code := http.StatusBadRequest
		if strings.Contains(err.Error(), "forbidden") {
			code = http.StatusForbidden
		}
		writeError(w, code, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": targetID, "updated": true})
}

func (s *Server) handlePlatformLicenseRequests(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !canAccessDemoLeads(claims.Role) {
		writeError(w, http.StatusForbidden, "platform role required")
		return
	}
	if r.Method == http.MethodPost {
		var in struct {
			CompanyID   string `json:"company_id"`
			RequestType string `json:"request_type"` // RENEWAL | TRIAL_EXTENSION
			Days        int    `json:"days"`
			Reason      string `json:"reason"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		in.CompanyID = strings.TrimSpace(in.CompanyID)
		in.RequestType = strings.ToUpper(strings.TrimSpace(in.RequestType))
		if in.RequestType == "" {
			in.RequestType = "RENEWAL"
		}
		if in.RequestType != "RENEWAL" && in.RequestType != "TRIAL_EXTENSION" {
			writeError(w, http.StatusBadRequest, "request_type must be RENEWAL or TRIAL_EXTENSION")
			return
		}
		if in.CompanyID == "" || in.Days < 1 || in.Days > 1095 || strings.TrimSpace(in.Reason) == "" {
			writeError(w, http.StatusBadRequest, "company_id, days (1..1095), and reason are required")
			return
		}
		var actorName string
		_ = s.Store.Pool.QueryRow(r.Context(), `SELECT COALESCE(full_name, '') FROM users WHERE id = $1`, claims.UserID).Scan(&actorName)
		if actorName == "" {
			actorName = claims.Role
		}

		directApply := claims.Role == "SUPER_ADMIN" || claims.Role == "PLATFORM_ADMIN"
		reqID := uuid.NewString()
		status := "PENDING"
		var appliedExp *time.Time

		if directApply {
			status = "APPLIED"
			err := s.Store.WithTenantTx(r.Context(), in.CompanyID, func(tx pgx.Tx) error {
				exp, err := s.applyLicenseExtensionTx(r, tx, in.CompanyID, in.RequestType, in.Days)
				if err != nil {
					return err
				}
				appliedExp = &exp
				return db.LogAudit(r.Context(), tx, in.CompanyID, "", "LICENSE_EXTENDED_DIRECT", "TENANT_LICENSE", reqID, map[string]any{
					"actor":        actorName,
					"actor_role":   claims.Role,
					"request_type": in.RequestType,
					"days":         in.Days,
					"reason":       strings.TrimSpace(in.Reason),
				})
			})
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		}

		var decidedByID *string
		decidedByName := ""
		var decidedAt *time.Time
		if directApply {
			uid := claims.UserID
			decidedByID = &uid
			decidedByName = actorName
			now := time.Now().UTC()
			decidedAt = &now
		}

		_, err := s.Store.Pool.Exec(r.Context(), `
			INSERT INTO license_extension_requests (
				id, company_id, requested_by_user_id, requested_by_name, requested_by_role,
				request_type, days, reason, status, decided_by_user_id, decided_by_name, applied_expires_at, decided_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		`, reqID, in.CompanyID, claims.UserID, actorName, claims.Role, in.RequestType, in.Days, strings.TrimSpace(in.Reason), status, decidedByID, decidedByName, appliedExp, decidedAt)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": reqID, "status": status, "applied_expires_at": appliedExp})
		return
	}

	rows, err := s.Store.Pool.Query(r.Context(), `
		SELECT lr.id::text, lr.company_id::text, c.legal_name, COALESCE(c.workspace_code, c.code, ''),
		       lr.requested_by_name, lr.requested_by_role, lr.request_type, lr.days, lr.reason,
		       lr.status, COALESCE(lr.decided_by_name,''), COALESCE(lr.decision_note,''),
		       COALESCE(lr.applied_expires_at::text,''), lr.created_at::text
		FROM license_extension_requests lr
		JOIN companies c ON c.id = lr.company_id
		ORDER BY CASE lr.status WHEN 'PENDING' THEN 0 ELSE 1 END, lr.created_at DESC
		LIMIT 100
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	type lrDTO struct {
		ID               string `json:"id"`
		CompanyID        string `json:"company_id"`
		LegalName        string `json:"legal_name"`
		WorkspaceCode    string `json:"workspace_code"`
		RequestedByName  string `json:"requested_by_name"`
		RequestedByRole  string `json:"requested_by_role"`
		RequestType      string `json:"request_type"`
		Days             int    `json:"days"`
		Reason           string `json:"reason"`
		Status           string `json:"status"`
		DecidedByName    string `json:"decided_by_name"`
		DecisionNote     string `json:"decision_note"`
		AppliedExpiresAt string `json:"applied_expires_at"`
		CreatedAt        string `json:"created_at"`
	}
	items := make([]lrDTO, 0)
	for rows.Next() {
		var it lrDTO
		if err := rows.Scan(&it.ID, &it.CompanyID, &it.LegalName, &it.WorkspaceCode, &it.RequestedByName, &it.RequestedByRole, &it.RequestType, &it.Days, &it.Reason, &it.Status, &it.DecidedByName, &it.DecisionNote, &it.AppliedExpiresAt, &it.CreatedAt); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		items = append(items, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) applyLicenseExtensionTx(r *http.Request, tx pgx.Tx, companyID, reqType string, days int) (time.Time, error) {
	if reqType == "TRIAL_EXTENSION" {
		var curTrial *time.Time
		_ = tx.QueryRow(r.Context(), `SELECT trial_ends_at FROM companies WHERE id = $1`, companyID).Scan(&curTrial)
		base := time.Now().UTC()
		if curTrial != nil && curTrial.After(base) {
			base = *curTrial
		}
		nextTrial := base.Add(time.Duration(days) * 24 * time.Hour)
		if _, err := tx.Exec(r.Context(), `UPDATE companies SET trial_ends_at = $2 WHERE id = $1`, companyID, nextTrial); err != nil {
			return time.Time{}, err
		}
		return nextTrial, nil
	}
	return s.renewLicenseTx(r, tx, companyID, days)
}

func (s *Server) handlePlatformDecideLicenseRequest(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "SUPER_ADMIN" && claims.Role != "PLATFORM_ADMIN" {
		writeError(w, http.StatusForbidden, "super-admin or platform-admin role required")
		return
	}
	reqID := r.PathValue("id")
	var in struct {
		Action string `json:"action"` // APPROVE | REJECT
		Note   string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	action := strings.ToUpper(strings.TrimSpace(in.Action))
	if action != "APPROVE" && action != "REJECT" {
		writeError(w, http.StatusBadRequest, "action must be APPROVE or REJECT")
		return
	}
	var companyID, reqType, status string
	var days int
	err := s.Store.Pool.QueryRow(r.Context(), `
		SELECT company_id::text, request_type, days, status FROM license_extension_requests WHERE id = $1
	`, reqID).Scan(&companyID, &reqType, &days, &status)
	if err != nil {
		writeError(w, http.StatusNotFound, "license extension request not found")
		return
	}
	if status != "PENDING" {
		writeError(w, http.StatusConflict, "request already decided")
		return
	}
	var actorName string
	_ = s.Store.Pool.QueryRow(r.Context(), `SELECT COALESCE(full_name, '') FROM users WHERE id = $1`, claims.UserID).Scan(&actorName)
	if actorName == "" {
		actorName = claims.Role
	}

	nextStatus := "REJECTED"
	var appliedExp *time.Time
	if action == "APPROVE" {
		nextStatus = "APPROVED"
		err = s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
			exp, err := s.applyLicenseExtensionTx(r, tx, companyID, reqType, days)
			if err != nil {
				return err
			}
			appliedExp = &exp
			return db.LogAudit(r.Context(), tx, companyID, "", "LICENSE_EXTENSION_APPROVED", "TENANT_LICENSE", reqID, map[string]any{
				"approved_by":  actorName,
				"request_type": reqType,
				"days":         days,
			})
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	_, err = s.Store.Pool.Exec(r.Context(), `
		UPDATE license_extension_requests
		SET status = $2, decided_by_user_id = $3, decided_by_name = $4, decision_note = $5, applied_expires_at = $6, decided_at = NOW()
		WHERE id = $1
	`, reqID, nextStatus, claims.UserID, actorName, strings.TrimSpace(in.Note), appliedExp)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": reqID, "status": nextStatus, "applied_expires_at": appliedExp})
}

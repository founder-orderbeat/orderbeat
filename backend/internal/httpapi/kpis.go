package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
)

// KPIs chosen per company (roadmap item 17). The admin picks which ones reps
// see; briefs and summaries show them in that order.
var allKPIs = []string{"ORDER_VALUE", "SHOPS_COVERED", "COLLECTIONS", "NEW_OUTLETS", "LINES_PER_ORDER", "ORDERS"}

func validKPIs(in []string) []string {
	ok := map[string]bool{}
	for _, k := range allKPIs {
		ok[k] = true
	}
	var out []string
	seen := map[string]bool{}
	for _, k := range in {
		if ok[k] && !seen[k] {
			out = append(out, k)
			seen[k] = true
		}
	}
	return out
}

// computeKPIs returns every KPI (and monthly targets where set) per user, plus
// the company's chosen order.
func computeKPIs(ctx context.Context, tx pgx.Tx, companyID string, userIDs []string, from, to time.Time) (map[string]map[string]float64, []string, error) {
	var chosen []string
	_ = tx.QueryRow(ctx, `SELECT rep_kpis FROM company_policies WHERE company_id = $1`, companyID).Scan(&chosen)
	chosen = validKPIs(chosen)
	if len(chosen) == 0 {
		chosen = []string{"ORDER_VALUE", "SHOPS_COVERED", "COLLECTIONS"}
	}
	out := map[string]map[string]float64{}
	for _, u := range userIDs {
		out[u] = map[string]float64{}
	}
	rows, err := tx.Query(ctx, `
		WITH u AS (SELECT unnest($1::text[])::uuid AS id),
		ord AS (
			SELECT COALESCE(v.credited_user_id, v.created_by) AS uid, v.id, v.net_amount, v.party_id
			FROM vouchers v WHERE v.voucher_type = 'SALES_ORDER' AND v.workflow_state NOT IN ('CANCELLED','REJECTED')
			  AND v.voucher_date BETWEEN $2::date AND $3::date
		)
		SELECT u.id::text,
		       (COALESCE((SELECT SUM(net_amount) FROM ord WHERE ord.uid = u.id), 0)
		        - COALESCE((SELECT SUM(c.net_amount) FROM vouchers c WHERE c.voucher_type = 'CREDIT_NOTE' AND c.workflow_state = 'COMMITTED'
		                    AND COALESCE(c.credited_user_id, c.created_by) = u.id AND c.voucher_date BETWEEN $2::date AND $3::date), 0))::float8,
		       (SELECT count(*) FROM ord WHERE ord.uid = u.id)::float8,
		       COALESCE((SELECT count(*)::float8 FROM voucher_lines vl JOIN ord ON ord.id = vl.voucher_id WHERE ord.uid = u.id)
		                / NULLIF((SELECT count(*) FROM ord WHERE ord.uid = u.id), 0), 0)::float8,
		       (SELECT count(DISTINCT pid) FROM (
		            SELECT party_id AS pid FROM ord WHERE ord.uid = u.id
		            UNION SELECT party_id FROM visit_logs WHERE user_id = u.id AND visited_at::date BETWEEN $2::date AND $3::date
		        ) x)::float8,
		       COALESCE((SELECT SUM(net_amount) FROM vouchers WHERE voucher_type = 'RECEIPT' AND created_by = u.id
		                 AND voucher_date BETWEEN $2::date AND $3::date), 0)::float8,
		       (SELECT count(*) FROM parties WHERE created_by = u.id AND created_at::date BETWEEN $2::date AND $3::date)::float8,
		       COALESCE(t.revenue_target, 0)::float8, COALESCE(t.order_count_target, 0)::float8, COALESCE(t.outlet_visit_target, 0)::float8
		FROM u LEFT JOIN sales_targets t ON t.user_id = u.id AND t.period_month = to_char($3::date, 'YYYY-MM')
	`, userIDs, from.Format("2006-01-02"), to.Format("2006-01-02"))
	if err != nil {
		return nil, chosen, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var val, orders, lpo, shops, coll, newOut, tRev, tOrd, tVisit float64
		if err := rows.Scan(&id, &val, &orders, &lpo, &shops, &coll, &newOut, &tRev, &tOrd, &tVisit); err != nil {
			return nil, chosen, err
		}
		m := out[id]
		m["ORDER_VALUE"], m["ORDERS"], m["LINES_PER_ORDER"] = val, orders, lpo
		m["SHOPS_COVERED"], m["COLLECTIONS"], m["NEW_OUTLETS"] = shops, coll, newOut
		if tRev > 0 {
			m["ORDER_VALUE_TARGET"] = tRev
		}
		if tOrd > 0 {
			m["ORDERS_TARGET"] = tOrd
		}
		if tVisit > 0 {
			m["SHOPS_COVERED_TARGET"] = tVisit
		}
	}
	return out, chosen, rows.Err()
}

// handleKPIs: GET /v1/kpis?from&to — the caller's scope, one row per rep.
func (s *Server) handleKPIs(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	fromS, toS := dateRange(r, 0)
	from, _ := time.Parse("2006-01-02", fromS)
	to, _ := time.Parse("2006-01-02", toS)
	if r.URL.Query().Get("from") == "" {
		from = time.Date(to.Year(), to.Month(), 1, 0, 0, 0, 0, time.UTC) // month to date
	}
	type row struct {
		UserID  string             `json:"user_id"`
		Name    string             `json:"name"`
		InPilot bool               `json:"in_pilot"`
		Values  map[string]float64 `json:"values"`
	}
	out := []row{}
	var order []string
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		sc, err := resolveDataScope(r.Context(), tx, claims)
		if err != nil {
			return err
		}
		ur, err := tx.Query(r.Context(), `
			SELECT id::text, full_name, in_ai_pilot FROM users
			WHERE status = 'ACTIVE' AND role IN ('FIELD_REP','SALES_MGR') AND ($1::text[] IS NULL OR id::text = ANY($1::text[]))
			ORDER BY full_name
		`, sc.Arg())
		if err != nil {
			return err
		}
		var ids []string
		names := map[string]string{}
		pilot := map[string]bool{}
		for ur.Next() {
			var id, n string
			var p bool
			if ur.Scan(&id, &n, &p) == nil {
				ids = append(ids, id)
				names[id] = n
				pilot[id] = p
			}
		}
		ur.Close()
		vals, ord, err := computeKPIs(r.Context(), tx, claims.CompanyID, ids, from, to)
		if err != nil {
			return err
		}
		order = ord
		for _, id := range ids {
			out = append(out, row{UserID: id, Name: names[id], InPilot: pilot[id], Values: vals[id]})
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from.Format("2006-01-02"), "to": to.Format("2006-01-02"), "kpis": order, "available": allKPIs, "reps": out})
}

// handlePutKPIs: PUT /v1/admin/kpis {kpis:[...]} — admin picks the KPIs.
func (s *Server) handlePutKPIs(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		KPIs []string `json:"kpis"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	k := validKPIs(in.KPIs)
	if len(k) == 0 {
		writeError(w, http.StatusBadRequest, "choose at least one of the available KPIs")
		return
	}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `UPDATE company_policies SET rep_kpis = $2 WHERE company_id = $1`, claims.CompanyID, k)
		return err
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"kpis": k})
}

// handleSetPilot: PUT /v1/admin/users/{id}/pilot {in_pilot} — puts a rep in
// the AI suggestions pilot group used by the measurement report.
func (s *Server) handleSetPilot(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		InPilot bool `json:"in_pilot"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	id := r.PathValue("id")
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `UPDATE users SET in_ai_pilot = $2 WHERE id = $1`, id, in.InPilot)
		return err
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "in_pilot": in.InPilot})
}

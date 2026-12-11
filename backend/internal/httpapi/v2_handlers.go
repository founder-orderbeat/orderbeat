package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/plan"
)

// Roadmap Version 2: reorder between visits (19), outlet health (21) and
// end-of-day summaries (24).

// ------------------------------------------------------------- reorder links

var tokenRE = regexp.MustCompile(`^([0-9a-f-]{36})\.([0-9a-f]{32})$`)

// splitReorderToken returns the company in a link token "<company>.<random>".
// The company part lets a public request open the right tenant; the random
// part (128 bits) is the secret.
func splitReorderToken(tok string) (string, bool) {
	m := tokenRE.FindStringSubmatch(tok)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// handleCreateReorderLink: POST /v1/parties/{id}/reorder-link — a link the rep
// sends the retailer on WhatsApp to repeat the usual order between visits.
func (s *Server) handleCreateReorderLink(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	partyID := r.PathValue("id")
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		s.internalError(w, r, err)
		return
	}
	token := claims.CompanyID + "." + hex.EncodeToString(b)
	var name, phone, company string
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `SELECT name, COALESCE(phone,'') FROM parties WHERE id = $1`, partyID).Scan(&name, &phone); err != nil {
			return err
		}
		_ = tx.QueryRow(r.Context(), `SELECT legal_name FROM companies WHERE id = $1`, claims.CompanyID).Scan(&company)
		_, err := tx.Exec(r.Context(), `
			INSERT INTO reorder_links (token, company_id, party_id, created_by, expires_at)
			VALUES ($1,$2,$3,$4,NOW() + INTERVAL '30 days')
		`, token, claims.CompanyID, partyID, claims.UserID)
		return err
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	link := s.Cfg.PublicWebURL + "/r/" + token
	msg := fmt.Sprintf("Namaste %s! Repeat your usual %s order in one tap: %s", name, company, link)
	out := map[string]any{"token": token, "url": link, "message": msg, "expires_in_days": 30}
	if digits := phoneDigits(phone); digits != "" {
		out["whatsapp_url"] = "https://wa.me/" + digits + "?text=" + url.QueryEscape(msg)
	} else {
		out["whatsapp_url"] = "https://wa.me/?text=" + url.QueryEscape(msg)
	}
	writeJSON(w, http.StatusCreated, out)
}

// phoneDigits turns "+91-98450 77101" into "919845077101" (India default).
func phoneDigits(p string) string {
	var b strings.Builder
	for _, r := range p {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	d := b.String()
	if len(d) == 10 {
		d = "91" + d
	}
	if len(d) < 11 {
		return ""
	}
	return d
}

type reorderLine struct {
	ItemID   string  `json:"item_id"`
	SKU      string  `json:"sku"`
	ItemName string  `json:"item_name"`
	Unit     string  `json:"unit"`   // the unit the retailer adjusts in
	Factor   float64 `json:"factor"` // base units per Unit
	Qty      float64 `json:"qty"`    // suggested, in Unit
	Rate     float64 `json:"rate"`   // per Unit, before GST
	GSTRate  float64 `json:"gst_rate"`
	Reason   string  `json:"reason"`
}

// openReorderLink checks the token and returns company and party.
func (s *Server) openReorderLink(ctx context.Context, token string) (string, string, string, error) {
	companyID, ok := splitReorderToken(token)
	if !ok {
		return "", "", "", fmt.Errorf("invalid link")
	}
	var partyID, createdBy string
	err := s.Store.WithTenantTx(ctx, companyID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT party_id::text, COALESCE(created_by::text,'') FROM reorder_links WHERE token = $1 AND expires_at > NOW()
		`, token).Scan(&partyID, &createdBy)
	})
	if err != nil {
		return "", "", "", fmt.Errorf("this link has expired; ask your salesman for a new one")
	}
	return companyID, partyID, createdBy, nil
}

// handlePublicReorder: GET /v1/public/reorder/{token} — the retailer's page:
// their usual items with quantities to adjust.
func (s *Server) handlePublicReorder(w http.ResponseWriter, r *http.Request) {
	companyID, partyID, _, err := s.openReorderLink(r.Context(), r.PathValue("token"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	var shop, company string
	var brandRaw []byte
	lines := []reorderLine{}
	err = s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		_ = tx.QueryRow(r.Context(), `SELECT legal_name FROM companies WHERE id = $1`, companyID).Scan(&company)
		_ = tx.QueryRow(r.Context(), `SELECT COALESCE(ledger_mappings -> '_branding', '{}'::jsonb) FROM company_policies WHERE company_id = $1`, companyID).Scan(&brandRaw)
		pp, err := buildPartyPlan(r.Context(), tx, partyID, todayIST(), map[string]map[string]plan.Item{})
		if err != nil {
			return err
		}
		shop = pp.Name
		items, err := loadPlanItems(r.Context(), tx, pp.PriceList)
		if err != nil {
			return err
		}
		for _, l := range pp.Cart {
			it, ok := items[l.ItemID]
			if !ok || !l.InStock {
				continue
			}
			u, ok := it.Ladder.Find(it.RateUnit)
			if !ok || u.Factor <= 0 {
				continue
			}
			var sku string
			var gst float64
			_ = tx.QueryRow(r.Context(), `SELECT sku, gst_rate::float8 FROM stock_items WHERE id = $1`, l.ItemID).Scan(&sku, &gst)
			qty := l.QtyBase / u.Factor
			if qty < 1 {
				// small usual quantities: offer the item's sale unit instead
				if su, ok := it.Ladder.Find(it.SaleUnit); ok && su.Factor > 0 {
					u, qty = su, l.QtyBase/su.Factor
				}
			}
			lines = append(lines, reorderLine{ItemID: l.ItemID, SKU: sku, ItemName: l.ItemName, Unit: u.Name, Factor: u.Factor,
				Qty: float64(int(qty + 0.5)), Rate: it.Rate * u.Factor / mustFactor(it, it.RateUnit), GSTRate: gst, Reason: l.Reason})
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	// The distributor's own logo and colour, so the customer sees who they are ordering from.
	var brand struct {
		LogoURL    string `json:"logo_url"`
		BrandColor string `json:"brand_color"`
	}
	_ = json.Unmarshal(brandRaw, &brand)
	writeJSON(w, http.StatusOK, map[string]any{"shop": shop, "company": company, "lines": lines,
		"logo_url": brand.LogoURL, "brand_color": brand.BrandColor})
}

func mustFactor(it plan.Item, unit string) float64 {
	if u, ok := it.Ladder.Find(unit); ok && u.Factor > 0 {
		return u.Factor
	}
	return 1
}

// handlePublicReorderSubmit: POST /v1/public/reorder/{token} {lines:[{sku, qty, unit}]}
// places the order as the shop's rep would (same pricing, schemes, credit
// checks, Tally outbox), credited to that rep.
func (s *Server) handlePublicReorderSubmit(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	companyID, partyID, createdBy, err := s.openReorderLink(r.Context(), token)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	var in struct {
		Lines []struct {
			SKU  string  `json:"sku"`
			Qty  float64 `json:"qty"`
			Unit string  `json:"unit"`
		} `json:"lines"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil || len(in.Lines) == 0 || len(in.Lines) > 100 {
		writeError(w, http.StatusBadRequest, "choose at least one item")
		return
	}
	var rep string
	var recent int
	_ = s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		rep = partyOwnerRep(r.Context(), tx, partyID)
		return tx.QueryRow(r.Context(), `
			SELECT count(*) FROM vouchers WHERE party_id = $1 AND origin_mode = 'REORDER_LINK' AND created_at > NOW() - INTERVAL '10 minutes'
		`, partyID).Scan(&recent)
	})
	if recent > 0 {
		writeError(w, http.StatusTooManyRequests, "your order was just placed; please wait a few minutes before ordering again")
		return
	}
	if rep == "" {
		rep = createdBy
	}
	type line struct {
		SKU        string           `json:"sku"`
		Quantities []map[string]any `json:"quantities"`
	}
	var lines []line
	for _, l := range in.Lines {
		if l.Qty > 0 && l.Qty <= 10000 {
			lines = append(lines, line{SKU: l.SKU, Quantities: []map[string]any{{"unit": l.Unit, "qty": l.Qty}}})
		}
	}
	body, _ := json.Marshal(map[string]any{
		"app_sync_txn_id": "reorder-" + token[len(token)-12:] + "-" + time.Now().UTC().Format("200601021504"),
		"party_id":        partyID,
		"origin_mode":     "REORDER_LINK",
		"lines":           lines,
	})
	// Reuse the one order path so pricing, schemes, credit gate and outbox match.
	req := httptest.NewRequest(http.MethodPost, "/v1/orders", bytes.NewReader(body)).WithContext(trustOrderFields(r.Context()))
	rec := httptest.NewRecorder()
	s.handleCreateOrder(rec, req, &auth.Claims{CompanyID: companyID, UserID: rep, Role: RoleFieldRep})
	if rec.Code == http.StatusCreated {
		_ = s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `UPDATE reorder_links SET last_used_at = NOW(), orders_placed = orders_placed + 1 WHERE token = $1`, token)
			return err
		})
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(rec.Code)
	_, _ = w.Write(rec.Body.Bytes())
}

// ------------------------------------------------------------- outlet health

type outletTrend struct {
	PartyID  string  `json:"party_id"`
	Name     string  `json:"name"`
	Area     string  `json:"area"`
	Recent   float64 `json:"recent_value"`
	Before   float64 `json:"previous_value"`
	Change   float64 `json:"change"` // -1..+inf
	Status   string  `json:"status"` // GROWING | SLIPPING | QUIET | NEW | STEADY
	LastDays int     `json:"days_since_order"`
}

// handleOutletHealth: GET /v1/reports/outlet-health?weeks=4 (item 21): shops
// growing, slipping or gone quiet, last N weeks against the N before.
func (s *Server) handleOutletHealth(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	weeks := 4
	if n, err := fmt.Sscanf(r.URL.Query().Get("weeks"), "%d", &weeks); n != 1 || err != nil || weeks < 1 || weeks > 26 {
		weeks = 4
	}
	var out []outletTrend
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			WITH sales AS (
				SELECT party_id, voucher_date AS d, net_amount::float8 AS v FROM vouchers
				WHERE voucher_type = 'SALES_ORDER' AND workflow_state NOT IN ('CANCELLED','DRAFT') AND voucher_date >= CURRENT_DATE - ($1::int * 14)
				UNION ALL
				SELECT party_id, voucher_date, -net_amount::float8 FROM vouchers
				WHERE voucher_type = 'CREDIT_NOTE' AND workflow_state = 'COMMITTED' AND voucher_date >= CURRENT_DATE - ($1::int * 14)
				UNION ALL
				SELECT sh.party_id, sh.voucher_date, sh.amount::float8 FROM sales_history sh
				WHERE sh.party_id IS NOT NULL AND sh.voucher_date >= CURRENT_DATE - ($1::int * 14)
				  AND sh.voucher_date < COALESCE((SELECT min(voucher_date) FROM vouchers v WHERE v.party_id = sh.party_id AND v.voucher_type = 'SALES_ORDER'), DATE '9999-12-31')
			)
			SELECT p.id::text, p.name, p.area_name, p.days_since_order,
			       COALESCE(SUM(s.v) FILTER (WHERE s.d >= CURRENT_DATE - ($1::int * 7)), 0),
			       COALESCE(SUM(s.v) FILTER (WHERE s.d < CURRENT_DATE - ($1::int * 7)), 0)
			FROM parties p LEFT JOIN sales s ON s.party_id = p.id
			WHERE p.is_active GROUP BY p.id, p.name, p.area_name, p.days_since_order
		`, weeks)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var t outletTrend
			if err := rows.Scan(&t.PartyID, &t.Name, &t.Area, &t.LastDays, &t.Recent, &t.Before); err != nil {
				return err
			}
			t.Status = trendStatus(t.Recent, t.Before)
			if t.Before > 0 {
				t.Change = (t.Recent - t.Before) / t.Before
			}
			if t.Status != "" {
				out = append(out, t)
			}
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	order := map[string]int{"QUIET": 0, "SLIPPING": 1, "GROWING": 2, "NEW": 3, "STEADY": 4}
	sort.SliceStable(out, func(i, j int) bool {
		if order[out[i].Status] != order[out[j].Status] {
			return order[out[i].Status] < order[out[j].Status]
		}
		return out[i].Before-out[i].Recent > out[j].Before-out[j].Recent
	})
	counts := map[string]int{}
	for _, t := range out {
		counts[t.Status]++
	}
	writeJSON(w, http.StatusOK, map[string]any{"weeks": weeks, "counts": counts, "outlets": out})
}

// trendStatus classifies a shop; "" for shops with no sales in either period.
func trendStatus(recent, before float64) string {
	switch {
	case recent == 0 && before == 0:
		return ""
	case recent == 0:
		return "QUIET"
	case before == 0:
		return "NEW"
	case recent >= before*1.2:
		return "GROWING"
	case recent <= before*0.8:
		return "SLIPPING"
	default:
		return "STEADY"
	}
}

// ------------------------------------------------------- end-of-day summary

type daySummary struct {
	UserID       string         `json:"user_id"`
	Name         string         `json:"name"`
	Date         string         `json:"date"`
	Planned      int            `json:"shops_planned"`
	Visited      int            `json:"shops_visited"`
	Orders       int            `json:"orders"`
	OrderValue   float64        `json:"order_value"`
	Lines        int            `json:"lines"`
	Collections  float64        `json:"collections"`
	NewOutlets   int            `json:"new_outlets"`
	NoOrder      map[string]int `json:"no_order_reasons"`
	MissedPlan   []string       `json:"planned_not_visited"`
	SuggestTaken int            `json:"suggested_lines_taken"`
	SuggestTotal int            `json:"suggested_lines"`
	Text         string         `json:"text"` // ready to share on WhatsApp
}

func buildDaySummary(ctx context.Context, tx pgx.Tx, userID, name string, day time.Time) (daySummary, error) {
	d := day.Format("2006-01-02")
	ds := daySummary{UserID: userID, Name: name, Date: d, NoOrder: map[string]int{}}
	if err := tx.QueryRow(ctx, `
		SELECT count(*), COALESCE(SUM(net_amount),0)::float8,
		       COALESCE((SELECT count(*) FROM voucher_lines vl JOIN vouchers v2 ON v2.id = vl.voucher_id
		                 WHERE COALESCE(v2.credited_user_id, v2.created_by) = $1 AND v2.voucher_type = 'SALES_ORDER'
		                   AND v2.voucher_date = $2::date AND v2.workflow_state NOT IN ('CANCELLED','DRAFT')), 0)
		FROM vouchers WHERE COALESCE(credited_user_id, created_by) = $1 AND voucher_type = 'SALES_ORDER'
		  AND voucher_date = $2::date AND workflow_state NOT IN ('CANCELLED','DRAFT')
	`, userID, d).Scan(&ds.Orders, &ds.OrderValue, &ds.Lines); err != nil {
		return ds, err
	}
	_ = tx.QueryRow(ctx, `SELECT COALESCE(SUM(net_amount),0)::float8 FROM vouchers WHERE created_by = $1 AND voucher_type = 'RECEIPT' AND voucher_date = $2::date`, userID, d).Scan(&ds.Collections)
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM parties WHERE created_by = $1 AND created_at::date = $2::date`, userID, d).Scan(&ds.NewOutlets)
	visited := map[string]bool{}
	rows, err := tx.Query(ctx, `
		SELECT party_id::text, outcome FROM visit_logs WHERE user_id = $1 AND (visited_at AT TIME ZONE 'Asia/Kolkata')::date = $2::date
		UNION ALL
		SELECT party_id::text, 'ORDER_TAKEN' FROM vouchers WHERE created_by = $1 AND voucher_type = 'SALES_ORDER' AND voucher_date = $2::date
	`, userID, d)
	if err != nil {
		return ds, err
	}
	for rows.Next() {
		var pid, outcome string
		if rows.Scan(&pid, &outcome) == nil {
			visited[pid] = true
			if outcome != "ORDER_TAKEN" && outcome != "GEOFENCE_BLOCKED" {
				ds.NoOrder[outcome]++
			}
		}
	}
	rows.Close()
	ds.Visited = len(visited)
	var raw []byte
	if tx.QueryRow(ctx, `SELECT payload FROM rep_plans WHERE user_id = $1 AND plan_date = $2::date`, userID, d).Scan(&raw) == nil {
		var rp RepPlan
		if json.Unmarshal(raw, &rp) == nil {
			ds.Planned = len(rp.Shops)
			for _, sh := range rp.Shops {
				if !visited[sh.PartyID] {
					ds.MissedPlan = append(ds.MissedPlan, sh.Name)
				}
			}
		}
	}
	_ = tx.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE COALESCE(ordered_qty_base,0) > 0), count(*) FROM suggestion_events
		WHERE user_id = $1 AND plan_date = $2::date
	`, userID, d).Scan(&ds.SuggestTaken, &ds.SuggestTotal)
	ds.Text = daySummaryText(ds)
	return ds, nil
}

func daySummaryText(ds daySummary) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s · %s\n", ds.Name, ds.Date)
	if ds.Planned > 0 {
		fmt.Fprintf(&b, "Shops: %d of %d planned visited\n", ds.Visited, ds.Planned)
	} else {
		fmt.Fprintf(&b, "Shops visited: %d\n", ds.Visited)
	}
	fmt.Fprintf(&b, "Orders: %d · %s · %d lines\n", ds.Orders, inr(ds.OrderValue), ds.Lines)
	if ds.Collections > 0 {
		fmt.Fprintf(&b, "Collected: %s\n", inr(ds.Collections))
	}
	if ds.NewOutlets > 0 {
		fmt.Fprintf(&b, "New outlets: %d\n", ds.NewOutlets)
	}
	if len(ds.NoOrder) > 0 {
		var parts []string
		for k, v := range ds.NoOrder {
			parts = append(parts, fmt.Sprintf("%s %d", strings.ToLower(strings.ReplaceAll(k, "_", " ")), v))
		}
		sort.Strings(parts)
		fmt.Fprintf(&b, "No order: %s\n", strings.Join(parts, ", "))
	}
	if ds.SuggestTotal > 0 {
		fmt.Fprintf(&b, "Suggestions used: %d of %d lines\n", ds.SuggestTaken, ds.SuggestTotal)
	}
	if len(ds.MissedPlan) > 0 {
		m := ds.MissedPlan
		if len(m) > 5 {
			m = append(m[:5:5], fmt.Sprintf("+%d more", len(ds.MissedPlan)-5))
		}
		fmt.Fprintf(&b, "Not visited: %s\n", strings.Join(m, ", "))
	}
	return strings.TrimSpace(b.String())
}

// handleDaySummary: GET /v1/reports/day?date=YYYY-MM-DD — the caller's own
// day for reps; the whole team (digest) for managers.
func (s *Server) handleDaySummary(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	day := todayIST()
	if t, err := time.Parse("2006-01-02", r.URL.Query().Get("date")); err == nil {
		day = t
	}
	var out []daySummary
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		sc, err := resolveDataScope(r.Context(), tx, claims)
		if err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `
			SELECT id::text, full_name FROM users WHERE status = 'ACTIVE' AND role IN ('FIELD_REP','SALES_MGR')
			  AND ($1::text[] IS NULL OR id::text = ANY($1::text[])) ORDER BY full_name
		`, sc.Arg())
		if err != nil {
			return err
		}
		type u struct{ id, name string }
		var users []u
		for rows.Next() {
			var x u
			if rows.Scan(&x.id, &x.name) == nil {
				users = append(users, x)
			}
		}
		rows.Close()
		for _, x := range users {
			ds, err := buildDaySummary(r.Context(), tx, x.id, x.name, day)
			if err != nil {
				return err
			}
			out = append(out, ds)
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	var digest strings.Builder
	var total float64
	orders := 0
	for _, d := range out {
		total += d.OrderValue
		orders += d.Orders
	}
	fmt.Fprintf(&digest, "Team · %s\nOrders: %d · %s\n", day.Format("2006-01-02"), orders, inr(total))
	for _, d := range out {
		fmt.Fprintf(&digest, "%s: %d orders, %s, %d shops\n", d.Name, d.Orders, inr(d.OrderValue), d.Visited)
	}
	writeJSON(w, http.StatusOK, map[string]any{"date": day.Format("2006-01-02"), "reps": out, "team_digest": strings.TrimSpace(digest.String())})
}

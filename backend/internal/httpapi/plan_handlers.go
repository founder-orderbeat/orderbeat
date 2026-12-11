package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/plan"
	"github.com/orderbeat/backend-api/backend/internal/units"
)

// Roadmap items 11-14, 17 and 18: the rep's day, suggested cart, popular
// nearby, visit brief, KPIs and measurement.

var istZone = time.FixedZone("IST", 5*3600+1800)

// todayIST is the business date reps work in.
func todayIST() time.Time {
	n := time.Now().In(istZone)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

// loadPlanItems loads every item with its units, stock and (optionally) the
// rates of one price list. One query for the catalogue, one for price lists.
func loadPlanItems(ctx context.Context, tx pgx.Tx, priceList string) (map[string]plan.Item, error) {
	rows, err := tx.Query(ctx, `
		SELECT si.id::text, si.name, si.box_qty, si.wholesale_rate::float8,
		       COALESCE(item_available(si.id) > 0, (SELECT SUM(sb.available_boxes - sb.reserved_boxes) > 0 OR count(*) = 0
		                 FROM stock_batches sb WHERE sb.item_id = si.id), TRUE),
		       `+itemUnitColumnsSQL+`
		FROM stock_items si
	`)
	if err != nil {
		return nil, err
	}
	items := map[string]plan.Item{}
	for rows.Next() {
		var it plan.Item
		var boxQty int
		var su scannedItemUnits
		if err := rows.Scan(append([]any{&it.ID, &it.Name, &boxQty, &it.Rate, &it.InStock}, su.dest()...)...); err != nil {
			rows.Close()
			return nil, err
		}
		v := su.view(boxQty)
		others := []units.Unit{}
		for _, u := range v.Units {
			if u.Name != v.BaseUnit {
				others = append(others, u)
			}
		}
		it.Ladder = units.New(v.BaseUnit, others...)
		it.SaleUnit, it.RateUnit = v.SaleUnit, v.RateUnit
		items[it.ID] = it
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if priceList != "" {
		pr, err := tx.Query(ctx, `SELECT item_id::text, rate::float8 FROM price_list_rates WHERE price_list = $1`, priceList)
		if err != nil {
			return nil, err
		}
		for pr.Next() {
			var id string
			var rate float64
			if err := pr.Scan(&id, &rate); err == nil {
				if it, ok := items[id]; ok {
					it.Rate = rate
					items[id] = it
				}
			}
		}
		pr.Close()
	}
	return items, nil
}

// partyHistory: Tally invoices before the shop's first OrderBeat order, then
// OrderBeat orders, so the same purchase is not counted twice.
func partyHistory(ctx context.Context, tx pgx.Tx, partyID string) ([]plan.HistoryLine, error) {
	rows, err := tx.Query(ctx, `
		WITH first_ob AS (
			SELECT COALESCE(min(voucher_date), DATE '9999-12-31') AS d FROM vouchers
			WHERE party_id = $1 AND voucher_type = 'SALES_ORDER'
		)
		SELECT voucher_date, item_id::text, qty_base::float8 FROM sales_history, first_ob
		WHERE party_id = $1 AND item_id IS NOT NULL AND voucher_date < first_ob.d AND voucher_date >= CURRENT_DATE - 180
		UNION ALL
		SELECT v.voucher_date, vl.item_id::text, COALESCE(vl.qty_base, vl.boxes * GREATEST(si.box_qty,1) + vl.loose_pcs)::float8
		FROM voucher_lines vl JOIN vouchers v ON v.id = vl.voucher_id JOIN stock_items si ON si.id = vl.item_id
		WHERE v.party_id = $1 AND v.voucher_type = 'SALES_ORDER' AND v.workflow_state NOT IN ('CANCELLED','REJECTED')
		  AND v.voucher_date >= CURRENT_DATE - 180
	`, partyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []plan.HistoryLine
	for rows.Next() {
		var h plan.HistoryLine
		if err := rows.Scan(&h.Date, &h.ItemID, &h.QtyBase); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func unsoldReturns(ctx context.Context, tx pgx.Tx, partyID string) (map[string]float64, error) {
	rows, err := tx.Query(ctx, `
		SELECT item_id::text, SUM(qty_base)::float8 FROM stock_returns
		WHERE party_id = $1 AND reason IN ('UNSOLD','EXPIRED') AND returned_on >= CURRENT_DATE - 30
		GROUP BY item_id
	`, partyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var id string
		var q float64
		if rows.Scan(&id, &q) == nil {
			out[id] = q
		}
	}
	return out, rows.Err()
}

func nearbyItems(ctx context.Context, tx pgx.Tx, partyID, area, city, shopType string) ([]plan.NearbyItem, error) {
	rows, err := tx.Query(ctx, `
		WITH h AS (
			SELECT p.id AS party_id, p.shop_type, x.item_id, x.qty FROM (
				SELECT v.party_id, vl.item_id, COALESCE(vl.qty_base, 0)::float8 AS qty
				FROM voucher_lines vl JOIN vouchers v ON v.id = vl.voucher_id
				WHERE v.voucher_type = 'SALES_ORDER' AND v.voucher_date >= CURRENT_DATE - 90
				UNION ALL
				SELECT party_id, item_id, qty_base::float8 FROM sales_history
				WHERE voucher_date >= CURRENT_DATE - 90 AND party_id IS NOT NULL AND item_id IS NOT NULL
			) x JOIN parties p ON p.id = x.party_id
			WHERE p.area_name = $2 AND p.city_name = $3 AND p.id <> $1 AND x.qty > 0
		)
		SELECT item_id::text, count(DISTINCT party_id),
		       count(DISTINCT party_id) FILTER (WHERE NULLIF($4,'') IS NOT NULL AND shop_type = $4),
		       percentile_cont(0.5) WITHIN GROUP (ORDER BY qty)
		FROM h GROUP BY item_id ORDER BY 2 DESC LIMIT 30
	`, partyID, area, city, shopType)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []plan.NearbyItem
	for rows.Next() {
		var n plan.NearbyItem
		var sameType int
		if err := rows.Scan(&n.ItemID, &n.Shops, &sameType, &n.MedianQty); err != nil {
			return nil, err
		}
		n.AreaName = area
		if sameType >= 2 {
			n.SameType, n.Shops = true, sameType
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func loadSlabs(ctx context.Context, tx pgx.Tx, priceList string) ([]plan.Slab, error) {
	rows, err := tx.Query(ctx, `
		SELECT item_id::text, scheme_code, min_boxes, free_boxes FROM scheme_slabs
		WHERE is_active = TRUE AND (price_list IS NULL OR price_list = NULLIF($1,''))
	`, priceList)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []plan.Slab
	for rows.Next() {
		var s plan.Slab
		if rows.Scan(&s.ItemID, &s.Code, &s.MinBoxes, &s.FreeBoxes) == nil {
			out = append(out, s)
		}
	}
	return out, rows.Err()
}

// PartyPlan is a shop's visit brief plus its suggested cart.
type PartyPlan struct {
	PartyID     string            `json:"party_id"`
	Name        string            `json:"name"`
	Area        string            `json:"area"`
	Route       string            `json:"route,omitempty"`
	Sequence    int               `json:"sequence,omitempty"`
	OpenDue     float64           `json:"open_due"`
	CreditLimit float64           `json:"credit_limit"`
	PriceList   string            `json:"price_list,omitempty"`
	Stats       plan.ShopStats    `json:"stats"`
	Cart        []plan.Line       `json:"cart"`
	CartLabel   string            `json:"cart_label"` // "Usual order" or "Popular nearby"
	Hints       []plan.SchemeHint `json:"scheme_hints"`
	Returns     []returnDTO       `json:"recent_returns"`
	Pending     []string          `json:"pending_deliveries"`
	Missed      []string          `json:"missed_regular"`
	Brief       []string          `json:"brief"` // one line each, most important first
	Priority    float64           `json:"priority"`
	Flags       []string          `json:"flags,omitempty"`
	AskAmount   float64           `json:"ask_amount"`             // item 23
	CollectNote string            `json:"collection_note"`        // item 23
	OpenBills   []openBill        `json:"open_bills,omitempty"`   // item 23
	RiskNote    string            `json:"payment_risk,omitempty"` // item 20
	Notes       []string          `json:"notes,omitempty"`        // launches, expiry, festival, owner group, credit hold
}

// buildPartyPlan works out one shop's brief and cart. items may be shared
// across shops with the same price list.
func buildPartyPlan(ctx context.Context, tx pgx.Tx, partyID string, today time.Time, itemsByList map[string]map[string]plan.Item) (PartyPlan, error) {
	var p PartyPlan
	var city, shopType string
	if err := tx.QueryRow(ctx, `
		SELECT id::text, name, area_name, city_name, open_due::float8, credit_limit::float8,
		       COALESCE(price_list,''), COALESCE(shop_type,'')
		FROM parties WHERE id = $1
	`, partyID).Scan(&p.PartyID, &p.Name, &p.Area, &city, &p.OpenDue, &p.CreditLimit, &p.PriceList, &shopType); err != nil {
		return p, err
	}
	items, ok := itemsByList[p.PriceList]
	if !ok {
		var err error
		if items, err = loadPlanItems(ctx, tx, p.PriceList); err != nil {
			return p, err
		}
		itemsByList[p.PriceList] = items
	}
	hist, err := partyHistory(ctx, tx, partyID)
	if err != nil {
		return p, err
	}
	pending, err := pendingDeliveries(ctx, tx, partyID)
	if err != nil {
		return p, err
	}
	returned, err := unsoldReturns(ctx, tx, partyID)
	if err != nil {
		return p, err
	}
	p.Stats = plan.Stats(hist, today)
	p.Cart = plan.SuggestCart(hist, items, plan.Adjustments{PendingBase: pending, ReturnedBase: returned}, today)
	p.CartLabel = "Usual order"
	if p.Stats.Orders < 2 {
		near, err := nearbyItems(ctx, tx, partyID, p.Area, city, shopType)
		if err != nil {
			return p, err
		}
		p.Cart = plan.SuggestNearby(near, items, 8)
		p.CartLabel = "Popular nearby"
	}
	if err := addV3Lines(ctx, tx, &p, items, today); err != nil {
		return p, err
	}
	slabs, err := loadSlabs(ctx, tx, p.PriceList)
	if err != nil {
		return p, err
	}
	p.Hints = plan.SchemeHints(p.Cart, items, slabs)
	if p.Returns, err = recentReturns(ctx, tx, partyID, 30); err != nil {
		return p, err
	}
	for id, q := range pending {
		if it, ok := items[id]; ok {
			p.Pending = append(p.Pending, fmt.Sprintf("%s: %s", it.Name, it.Ladder.Format(q)))
		}
	}
	sort.Strings(p.Pending)
	if p.OpenBills, err = openBills(ctx, tx, partyID); err != nil {
		return p, err
	}
	p.AskAmount, p.CollectNote = collectionAdvice(p.OpenBills, p.OpenDue)
	if p.RiskNote, _ = paymentRisk(ctx, tx, partyID); p.RiskNote != "" {
		p.Flags = append(p.Flags, "SLOW_PAYER")
	}
	for _, id := range p.Stats.MissedRegular {
		if it, ok := items[id]; ok {
			p.Missed = append(p.Missed, it.Name)
		}
	}
	p.Brief = briefLines(p)
	p.Priority = visitPriority(p)
	return p, nil
}

func inr(v float64) string { return fmt.Sprintf("₹%s", groupIndian(int64(v+0.5))) }

// groupIndian formats 1234567 as 12,34,567.
func groupIndian(n int64) string {
	s := fmt.Sprintf("%d", n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	head, tail := s[:len(s)-3], s[len(s)-3:]
	var parts []string
	for len(head) > 2 {
		parts = append([]string{head[len(head)-2:]}, parts...)
		head = head[:len(head)-2]
	}
	if head != "" {
		parts = append([]string{head}, parts...)
	}
	out := strings.Join(parts, ",") + "," + tail
	if neg {
		return "-" + out
	}
	return out
}

func briefLines(p PartyPlan) []string {
	var b []string
	if p.RiskNote != "" {
		b = append(b, p.RiskNote)
	}
	if p.CollectNote != "" {
		b = append(b, p.CollectNote)
	} else if p.OpenDue > 0 {
		b = append(b, "Due "+inr(p.OpenDue))
	}
	if p.CreditLimit > 0 && p.OpenDue > p.CreditLimit {
		b = append(b, "Over credit limit "+inr(p.CreditLimit)+": orders will need approval")
	}
	b = append(b, p.Notes...)
	st := p.Stats
	switch {
	case st.Orders == 0:
		b = append(b, "No orders yet")
	case st.CycleDays > 0 && st.DueInDays < 0:
		b = append(b, fmt.Sprintf("Usually orders every %d days; last order %d days ago (%d days overdue)", st.CycleDays, st.DaysSince, -st.DueInDays))
	case st.CycleDays > 0:
		b = append(b, fmt.Sprintf("Usually orders every %d days; last order %d days ago", st.CycleDays, st.DaysSince))
	default:
		b = append(b, fmt.Sprintf("Last order %d days ago", st.DaysSince))
	}
	if len(p.Missed) > 0 {
		b = append(b, "Missed last time: "+strings.Join(p.Missed, ", "))
	}
	for _, h := range p.Hints {
		b = append(b, h.Text)
	}
	if len(p.Returns) > 0 {
		var r []string
		for _, x := range p.Returns {
			r = append(r, fmt.Sprintf("%s %s (%s)", x.QtyText, x.ItemName, strings.ToLower(x.Reason)))
		}
		b = append(b, "Returned recently: "+strings.Join(r, ", "))
	}
	if len(p.Pending) > 0 {
		b = append(b, "Still to be delivered: "+strings.Join(p.Pending, ", "))
	}
	return b
}

// visitPriority ranks shops for the day (item 25): reorder due, dues, and
// shops slipping away score higher.
func visitPriority(p PartyPlan) float64 {
	score := 0.0
	st := p.Stats
	if st.CycleDays > 0 {
		if st.DueInDays <= 0 {
			score += 3 + minF(float64(-st.DueInDays)/float64(st.CycleDays), 2)
		} else if st.DueInDays <= 2 {
			score += 1.5
		}
		if st.DaysSince > 2*st.CycleDays {
			score += 2 // gone quiet
		}
	}
	if p.OpenDue > 0 {
		score += 1
	}
	if len(p.Missed) > 0 {
		score += 0.5
	}
	return score
}

func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// RepPlan is a rep's day: shops in visit order, each with brief and cart.
type RepPlan struct {
	UserID      string             `json:"user_id"`
	PlanDate    string             `json:"plan_date"`
	GeneratedAt string             `json:"generated_at"`
	CoveringFor []string           `json:"covering_for,omitempty"`
	Shops       []PartyPlan        `json:"shops"`
	OffBeat     []PartyPlan        `json:"worth_a_visit_off_beat"`
	KPIs        map[string]float64 `json:"kpis_month_to_date"`
	KPIOrder    []string           `json:"kpi_order"`
}

// buildRepPlan lists today's shops (approved journey plan routes, else all
// the rep's active routes, plus beats of reps they stand in for).
func buildRepPlan(ctx context.Context, tx pgx.Tx, companyID, userID string, day time.Time) (RepPlan, error) {
	rp := RepPlan{UserID: userID, PlanDate: day.Format("2006-01-02"), GeneratedAt: time.Now().UTC().Format(time.RFC3339), Shops: []PartyPlan{}, OffBeat: []PartyPlan{}}
	reps, err := coveredReps(ctx, tx, userID, day)
	if err != nil {
		return rp, err
	}
	if len(reps) > 1 {
		rows, err := tx.Query(ctx, `SELECT full_name FROM users WHERE id::text = ANY($1) AND id <> $2`, reps, userID)
		if err == nil {
			for rows.Next() {
				var n string
				if rows.Scan(&n) == nil {
					rp.CoveringFor = append(rp.CoveringFor, n)
				}
			}
			rows.Close()
		}
	}
	rows, err := tx.Query(ctx, `
		WITH approved AS (
			SELECT route_id FROM pjp_requests
			WHERE user_id::text = ANY($1) AND journey_date = $2::date AND status = 'APPROVED' AND route_id IS NOT NULL
		)
		SELECT DISTINCT ON (rs.party_id) rs.party_id::text, r.route_name, rs.stop_sequence
		FROM route_stops rs JOIN routes r ON r.id = rs.route_id
		WHERE r.is_active AND r.rep_user_id::text = ANY($1)
		  AND (NOT EXISTS (SELECT 1 FROM approved) OR r.id IN (SELECT route_id FROM approved))
		ORDER BY rs.party_id, rs.stop_sequence
	`, reps, rp.PlanDate)
	if err != nil {
		return rp, err
	}
	type stop struct {
		party, route string
		seq          int
	}
	var stops []stop
	onBeat := map[string]bool{}
	for rows.Next() {
		var s stop
		if err := rows.Scan(&s.party, &s.route, &s.seq); err != nil {
			rows.Close()
			return rp, err
		}
		stops = append(stops, s)
		onBeat[s.party] = true
	}
	rows.Close()
	sort.SliceStable(stops, func(i, j int) bool {
		if stops[i].route != stops[j].route {
			return stops[i].route < stops[j].route
		}
		return stops[i].seq < stops[j].seq
	})
	cache := map[string]map[string]plan.Item{}
	for _, s := range stops {
		pp, err := buildPartyPlan(ctx, tx, s.party, day, cache)
		if err != nil {
			return rp, err
		}
		pp.Route, pp.Sequence = s.route, s.seq
		if pp.Priority >= 3 {
			pp.Flags = append(pp.Flags, "REORDER_DUE")
		}
		rp.Shops = append(rp.Shops, pp)
	}
	// Item 25: shops on the rep's other beats that are overdue are worth a detour.
	off, err := tx.Query(ctx, `
		SELECT DISTINCT rs.party_id::text FROM route_stops rs JOIN routes r ON r.id = rs.route_id
		JOIN parties p ON p.id = rs.party_id
		WHERE r.is_active AND r.rep_user_id::text = ANY($1) AND p.days_since_order >= 14
		LIMIT 40
	`, reps)
	if err == nil {
		var cand []string
		for off.Next() {
			var id string
			if off.Scan(&id) == nil && !onBeat[id] {
				cand = append(cand, id)
			}
		}
		off.Close()
		for _, id := range cand {
			pp, err := buildPartyPlan(ctx, tx, id, day, cache)
			if err == nil && pp.Priority >= 3 {
				pp.Flags = append(pp.Flags, "OFF_BEAT")
				rp.OffBeat = append(rp.OffBeat, pp)
			}
		}
		sort.SliceStable(rp.OffBeat, func(i, j int) bool { return rp.OffBeat[i].Priority > rp.OffBeat[j].Priority })
		if len(rp.OffBeat) > 5 {
			rp.OffBeat = rp.OffBeat[:5]
		}
	}
	monthStart := time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, time.UTC)
	kpis, order, err := computeKPIs(ctx, tx, companyID, []string{userID}, monthStart, day)
	if err == nil {
		rp.KPIs, rp.KPIOrder = kpis[userID], order
	}
	return rp, nil
}

// recordSuggestions stores what was suggested so it can be compared with what
// was ordered (item 18).
func recordSuggestions(ctx context.Context, tx pgx.Tx, companyID, userID string, rp RepPlan) error {
	for _, shops := range [][]PartyPlan{rp.Shops, rp.OffBeat} {
		for _, s := range shops {
			for _, l := range s.Cart {
				if _, err := tx.Exec(ctx, `
					INSERT INTO suggestion_events (company_id, user_id, party_id, item_id, plan_date, source, suggested_qty_base)
					VALUES ($1,$2,$3,$4,$5::date,$6,$7)
					ON CONFLICT (company_id, party_id, item_id, plan_date, source) DO UPDATE SET
						suggested_qty_base = EXCLUDED.suggested_qty_base, user_id = EXCLUDED.user_id
				`, companyID, userID, s.PartyID, l.ItemID, rp.PlanDate, l.Source, l.QtyBase); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// repPlanFor returns today's stored plan, building and storing it if missing
// or older than the given age.
func repPlanFor(ctx context.Context, tx pgx.Tx, companyID, userID string, day time.Time, maxAge time.Duration) (RepPlan, error) {
	var raw []byte
	var at time.Time
	if err := tx.QueryRow(ctx, `
		SELECT payload, generated_at FROM rep_plans WHERE user_id = $1 AND plan_date = $2::date
	`, userID, day.Format("2006-01-02")).Scan(&raw, &at); err == nil && time.Since(at) < maxAge {
		var rp RepPlan
		if json.Unmarshal(raw, &rp) == nil {
			return rp, nil
		}
	}
	rp, err := buildRepPlan(ctx, tx, companyID, userID, day)
	if err != nil {
		return rp, err
	}
	payload, _ := json.Marshal(rp)
	if _, err := tx.Exec(ctx, `
		INSERT INTO rep_plans (company_id, user_id, plan_date, payload, generated_at) VALUES ($1,$2,$3::date,$4::jsonb,NOW())
		ON CONFLICT (company_id, user_id, plan_date) DO UPDATE SET payload = EXCLUDED.payload, generated_at = NOW()
	`, companyID, userID, rp.PlanDate, string(payload)); err != nil {
		return rp, err
	}
	return rp, recordSuggestions(ctx, tx, companyID, userID, rp)
}

// handleMyPlan: GET /v1/plan?date=YYYY-MM-DD&refresh=1 — the rep's day.
func (s *Server) handleMyPlan(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	day := todayIST()
	if d := r.URL.Query().Get("date"); d != "" {
		if t, err := time.Parse("2006-01-02", d); err == nil {
			day = t
		}
	}
	userID := claims.UserID
	if u := r.URL.Query().Get("user_id"); u != "" && u != userID {
		// managers can look at their team's plans
		var allowed bool
		_ = s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			sc, err := resolveDataScope(r.Context(), tx, claims)
			allowed = err == nil && (sc.Whole() || sc.Contains(u))
			return nil
		})
		if !allowed {
			writeError(w, http.StatusForbidden, "not your team")
			return
		}
		userID = u
	}
	maxAge := 20 * time.Hour
	if r.URL.Query().Get("refresh") == "1" {
		maxAge = 0
	}
	var rp RepPlan
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var err error
		rp, err = repPlanFor(r.Context(), tx, claims.CompanyID, userID, day, maxAge)
		return err
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rp)
}

// handlePartyBrief: GET /v1/parties/{id}/brief — brief and cart for any shop,
// e.g. one the rep visits off-plan.
func (s *Server) handlePartyBrief(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var pp PartyPlan
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var err error
		pp, err = buildPartyPlan(r.Context(), tx, r.PathValue("id"), todayIST(), map[string]map[string]plan.Item{})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "party not found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, pp)
}

// handleSuggestionFeedback: POST /v1/suggestions/feedback {party_id, item_id, plan_date, source, not_relevant}
func (s *Server) handleSuggestionFeedback(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		PartyID     string `json:"party_id"`
		ItemID      string `json:"item_id"`
		PlanDate    string `json:"plan_date"`
		Source      string `json:"source"`
		NotRelevant bool   `json:"not_relevant"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.PartyID == "" || in.ItemID == "" {
		writeError(w, http.StatusBadRequest, "party_id and item_id required")
		return
	}
	if in.PlanDate == "" {
		in.PlanDate = todayIST().Format("2006-01-02")
	}
	if in.Source == "" {
		in.Source = "USUAL"
	}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			INSERT INTO suggestion_events (company_id, user_id, party_id, item_id, plan_date, source, not_relevant)
			VALUES ($1,$2,$3,$4,$5::date,$6,$7)
			ON CONFLICT (company_id, party_id, item_id, plan_date, source) DO UPDATE SET not_relevant = EXCLUDED.not_relevant
		`, claims.CompanyID, claims.UserID, in.PartyID, in.ItemID, in.PlanDate, in.Source, in.NotRelevant)
		return err
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "RECORDED"})
}

// recordOrderedAgainstSuggestions links an order to today's suggestions for
// the shop: ordered quantities, and zero for suggested lines left out.
func recordOrderedAgainstSuggestions(ctx context.Context, tx pgx.Tx, partyID, voucherID string, ordered map[string]float64) error {
	day := todayIST().Format("2006-01-02")
	for itemID, q := range ordered {
		if _, err := tx.Exec(ctx, `
			UPDATE suggestion_events SET ordered_qty_base = COALESCE(ordered_qty_base, 0) + $4, voucher_id = $3
			WHERE party_id = $1 AND item_id = $2 AND plan_date = $5::date
		`, partyID, itemID, voucherID, q, day); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `
		UPDATE suggestion_events SET ordered_qty_base = 0, voucher_id = $2
		WHERE party_id = $1 AND plan_date = $3::date AND ordered_qty_base IS NULL
	`, partyID, voucherID, day)
	return err
}

// handleSuggestionReport: GET /v1/reports/suggestions?from&to — pilot reps vs
// the rest: how often suggestions were taken, ignored or marked not relevant,
// and lines/value per order.
func (s *Server) handleSuggestionReport(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	from, to := dateRange(r, 30)
	type group struct {
		Group          string  `json:"group"`
		Reps           int     `json:"reps"`
		Suggested      int     `json:"suggested_lines"`
		Taken          int     `json:"taken_lines"`
		NotRelevant    int     `json:"not_relevant_lines"`
		TakeRate       float64 `json:"take_rate"`
		QtyRatio       float64 `json:"ordered_vs_suggested_qty"`
		Orders         int     `json:"orders"`
		LinesPerOrder  float64 `json:"lines_per_order"`
		AvgOrderValue  float64 `json:"avg_order_value"`
	}
	out := []group{}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		sc, err := resolveDataScope(r.Context(), tx, claims)
		if err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `
			WITH reps AS (
				SELECT id, CASE WHEN in_ai_pilot THEN 'PILOT' ELSE 'OTHERS' END AS grp FROM users
				WHERE ($3::text[] IS NULL OR id::text = ANY($3::text[]))
			),
			sug AS (
				SELECT reps.grp, count(*) AS suggested,
				       count(*) FILTER (WHERE COALESCE(e.ordered_qty_base,0) > 0) AS taken,
				       count(*) FILTER (WHERE e.not_relevant) AS not_relevant,
				       COALESCE(SUM(e.ordered_qty_base) FILTER (WHERE e.ordered_qty_base IS NOT NULL), 0) /
				         NULLIF(SUM(e.suggested_qty_base) FILTER (WHERE e.ordered_qty_base IS NOT NULL), 0) AS ratio
				FROM suggestion_events e JOIN reps ON reps.id = e.user_id
				WHERE e.plan_date BETWEEN $1::date AND $2::date GROUP BY reps.grp
			),
			ord AS (
				SELECT reps.grp, count(*) AS orders, AVG(o.lines) AS lpo, AVG(o.net_amount) AS aov
				FROM (
					SELECT COALESCE(v.credited_user_id, v.created_by) AS uid, v.net_amount,
					       (SELECT count(*) FROM voucher_lines vl WHERE vl.voucher_id = v.id) AS lines
					FROM vouchers v
					WHERE v.voucher_type = 'SALES_ORDER' AND v.voucher_date BETWEEN $1::date AND $2::date
				) o JOIN reps ON reps.id = o.uid
				GROUP BY reps.grp
			)
			SELECT g.grp, (SELECT count(*) FROM reps WHERE reps.grp = g.grp),
			       COALESCE(sug.suggested,0), COALESCE(sug.taken,0), COALESCE(sug.not_relevant,0), COALESCE(sug.ratio,0)::float8,
			       COALESCE(ord.orders,0), COALESCE(ord.lpo,0)::float8, COALESCE(ord.aov,0)::float8
			FROM (VALUES ('PILOT'), ('OTHERS')) g(grp)
			LEFT JOIN sug ON sug.grp = g.grp LEFT JOIN ord ON ord.grp = g.grp
		`, from, to, sc.Arg())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var g group
			if err := rows.Scan(&g.Group, &g.Reps, &g.Suggested, &g.Taken, &g.NotRelevant, &g.QtyRatio, &g.Orders, &g.LinesPerOrder, &g.AvgOrderValue); err != nil {
				return err
			}
			if g.Suggested > 0 {
				g.TakeRate = float64(g.Taken) / float64(g.Suggested)
			}
			out = append(out, g)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "groups": out})
}

// dateRange reads ?from=&to= (YYYY-MM-DD), defaulting to the last n days.
func dateRange(r *http.Request, n int) (string, string) {
	to := todayIST()
	from := to.AddDate(0, 0, -n)
	if t, err := time.Parse("2006-01-02", r.URL.Query().Get("from")); err == nil {
		from = t
	}
	if t, err := time.Parse("2006-01-02", r.URL.Query().Get("to")); err == nil {
		to = t
	}
	return from.Format("2006-01-02"), to.Format("2006-01-02")
}

// StartPlanScheduler builds every rep's plan overnight (after 02:30 IST) so
// it is ready for the morning sync. Safe to run on several servers: plans
// are upserted.
func (s *Server) StartPlanScheduler(ctx context.Context) {
	go func() {
		var lastRun string
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		for {
			s.applyDueRates(ctx)
			now := time.Now().In(istZone)
			day := todayIST().Format("2006-01-02")
			if lastRun != day && (now.Hour() > 2 || (now.Hour() == 2 && now.Minute() >= 30)) {
				lastRun = day
				s.generateAllPlans(ctx)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (s *Server) generateAllPlans(ctx context.Context) {
	rows, err := s.Store.Pool.Query(ctx, `SELECT id::text FROM companies WHERE COALESCE(license_status,'ACTIVE') <> 'SUSPENDED'`)
	if err != nil {
		log.Printf("[PLAN] list companies: %v", err)
		return
	}
	var companies []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			companies = append(companies, id)
		}
	}
	rows.Close()
	day := todayIST()
	built := 0
	for _, co := range companies {
		var users []string
		_ = s.Store.WithTenantTx(ctx, co, func(tx pgx.Tx) error {
			ur, err := tx.Query(ctx, `SELECT id::text FROM users WHERE users.company_id = $1 AND status = 'ACTIVE' AND role IN ('FIELD_REP','SALES_MGR')`, co)
			if err != nil {
				return err
			}
			defer ur.Close()
			for ur.Next() {
				var id string
				if ur.Scan(&id) == nil {
					users = append(users, id)
				}
			}
			return ur.Err()
		})
		for _, u := range users {
			if err := s.Store.WithTenantTx(ctx, co, func(tx pgx.Tx) error {
				_, err := repPlanFor(ctx, tx, co, u, day, 0)
				return err
			}); err != nil {
				log.Printf("[PLAN] company %s user %s: %v", co, u, err)
				continue
			}
			built++
		}
	}
	log.Printf("[PLAN] built %d rep plans for %s", built, day.Format("2006-01-02"))
}

// itemAliasNames maps SKU -> other names the item goes by (learned aliases),
// used by search.
func itemAliasNames(ctx context.Context, tx pgx.Tx) (map[string][]string, error) {
	rows, err := tx.Query(ctx, `SELECT canonical_code, alias_name FROM master_aliases WHERE master_aliases.company_id = NULLIF(current_setting('app.current_company_id', true), '')::uuid AND entity_type = 'STOCK_ITEM'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var code, alias string
		if rows.Scan(&code, &alias) == nil {
			out[code] = append(out[code], alias)
		}
	}
	return out, rows.Err()
}

// addV3Lines adds Version 3 suggestions to a shop's plan: new launches (28),
// near-expiry stock (29), festival uplift (33), owner group and credit hold (37).
func addV3Lines(ctx context.Context, tx pgx.Tx, p *PartyPlan, items map[string]plan.Item, today time.Time) error {
	inCart := map[string]int{}
	for i, l := range p.Cart {
		inCart[l.ItemID] = i
	}
	// 28: launches this shop is targeted for and has not bought yet.
	rows, err := tx.Query(ctx, `
		SELECT lc.item_id::text, lc.intro_qty_base::float8 FROM launch_campaigns lc
		WHERE $1::uuid = ANY(lc.target_party_ids) AND $2::date BETWEEN lc.starts_on AND lc.ends_on
		  AND NOT EXISTS (SELECT 1 FROM voucher_lines vl JOIN vouchers v ON v.id = vl.voucher_id
		                  WHERE v.party_id = $1 AND vl.item_id = lc.item_id AND v.voucher_date >= lc.starts_on AND v.workflow_state <> 'CANCELLED')
	`, p.PartyID, today.Format("2006-01-02"))
	if err != nil {
		return err
	}
	type launch struct {
		id  string
		qty float64
	}
	var launches []launch
	for rows.Next() {
		var l launch
		if rows.Scan(&l.id, &l.qty) == nil {
			launches = append(launches, l)
		}
	}
	rows.Close()
	for _, l := range launches {
		it, ok := items[l.id]
		if !ok {
			continue
		}
		if _, dup := inCart[l.id]; dup {
			continue
		}
		q := l.qty
		if q <= 0 {
			q = plan.OnePack(it)
		}
		p.Cart = append(p.Cart, plan.Line{ItemID: l.id, ItemName: it.Name, QtyBase: q, QtyText: it.Ladder.Format(q),
			Reason: "New launch: introduce it to this shop", Source: "LAUNCH", InStock: it.InStock})
		p.Notes = append(p.Notes, "New launch: "+it.Name)
	}
	// 29: batches close to expiry for items this shop buys.
	var days int
	_ = tx.QueryRow(ctx, `SELECT near_expiry_days FROM company_policies
			WHERE company_policies.company_id = NULLIF(current_setting('app.current_company_id', true), '')::uuid
			LIMIT 1`).Scan(&days)
	if days <= 0 {
		days = 45
	}
	er, err := tx.Query(ctx, `
		SELECT sb.item_id::text, MIN(sb.expiry_date)::text FROM stock_batches sb
		WHERE sb.expiry_date IS NOT NULL AND sb.expiry_date BETWEEN CURRENT_DATE AND CURRENT_DATE + $2::int
		  AND sb.available_boxes > sb.reserved_boxes
		  AND EXISTS (SELECT 1 FROM voucher_lines vl JOIN vouchers v ON v.id = vl.voucher_id
		              WHERE v.party_id = $1 AND vl.item_id = sb.item_id AND v.voucher_date >= CURRENT_DATE - 60)
		GROUP BY sb.item_id
	`, p.PartyID, days)
	if err != nil {
		return err
	}
	type exp struct{ id, date string }
	var exps []exp
	for er.Next() {
		var e exp
		if er.Scan(&e.id, &e.date) == nil {
			exps = append(exps, e)
		}
	}
	er.Close()
	for _, e := range exps {
		it, ok := items[e.id]
		if !ok {
			continue
		}
		note := "batch expiring " + e.date + ": offer this stock first"
		if i, ok := inCart[e.id]; ok {
			p.Cart[i].Reason += " · " + note
			continue
		}
		q := plan.OnePack(it)
		p.Cart = append(p.Cart, plan.Line{ItemID: e.id, ItemName: it.Name, QtyBase: q, QtyText: it.Ladder.Format(q),
			Reason: "Sells here; " + note, Source: "EXPIRY", InStock: true})
	}
	// 33: festival coming up.
	if fest, uplift := upcomingFestival(ctx, tx, today, 14); fest != "" {
		p.Cart = plan.ScaleForFestival(p.Cart, items, fest, uplift)
		if uplift > 1.05 {
			p.Notes = append(p.Notes, fmt.Sprintf("%s coming: last year sales were %+.0f%% around it", fest, (uplift-1)*100))
		}
	}
	// 37: linked outlets and credit hold.
	var group, holdNote string
	var hold bool
	_ = tx.QueryRow(ctx, `SELECT COALESCE(owner_group,''), credit_hold, COALESCE(credit_hold_note,'') FROM parties WHERE id = $1`, p.PartyID).Scan(&group, &hold, &holdNote)
	if hold {
		p.Notes = append(p.Notes, strings.TrimSpace("Credit hold: orders go to a manager for approval. "+holdNote))
		p.Flags = append(p.Flags, "CREDIT_HOLD")
	}
	if group != "" {
		var names []string
		var due float64
		gr, err := tx.Query(ctx, `SELECT name, open_due::float8 FROM parties WHERE owner_group = $1 AND id <> $2`, group, p.PartyID)
		if err == nil {
			for gr.Next() {
				var n string
				var d float64
				if gr.Scan(&n, &d) == nil {
					names = append(names, n)
					due += d
				}
			}
			gr.Close()
		}
		if len(names) > 0 {
			p.Notes = append(p.Notes, fmt.Sprintf("Same owner as %s (their dues %s)", strings.Join(names, ", "), inr(due)))
		}
	}
	return nil
}

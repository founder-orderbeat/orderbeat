package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
	"github.com/orderbeat/backend-api/backend/internal/search"
)

// Roadmap Version 3: coaching (27), launches (28), order changes (32),
// visit checks (31), stocking advice (33), no-order reasons (35), data
// quality (36), lost or shared phones (38).

// ------------------------------------------------------------ order changes

// handleCancelOrder: POST /v1/vouchers/{id}/cancel {reason}. Allowed until the
// order is in Tally; after that it must be cancelled in Tally.
func (s *Server) handleCancelOrder(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	id := r.PathValue("id")
	var in struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	status := http.StatusOK
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if err := cancelOrderTx(r.Context(), tx, claims, id, in.Reason); err != nil {
			status = http.StatusConflict
			return err
		}
		return nil
	})
	if err != nil {
		s.clientError(w, r, status, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"voucher_id": id, "workflow_state": "CANCELLED"})
}

func cancelOrderTx(ctx context.Context, tx pgx.Tx, claims *auth.Claims, id, reason string) error {
	var syncStatus, state, createdBy string
	if err := tx.QueryRow(ctx, `
		SELECT sync_status, workflow_state, COALESCE(created_by::text,'') FROM vouchers WHERE id = $1 AND voucher_type = 'SALES_ORDER'
	`, id).Scan(&syncStatus, &state, &createdBy); err != nil {
		return fmt.Errorf("order not found")
	}
	// Reps change their own orders, sales managers their team's; admins and accounts any.
	if createdBy != "" {
		scope, err := resolveDataScope(ctx, tx, claims)
		if err != nil {
			return err
		}
		if !scope.Contains(createdBy) {
			if claims.Role == RoleFieldRep {
				return fmt.Errorf("you can only change your own orders")
			}
			return fmt.Errorf("you can only change your team's orders")
		}
	}
	if state == "CANCELLED" {
		return fmt.Errorf("order is already cancelled")
	}
	if syncStatus == "SYNCED" {
		return fmt.Errorf("this order is already in Tally; cancel it in Tally")
	}
	var billed bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM vouchers WHERE order_id = $1 AND workflow_state <> 'CANCELLED')`, id).Scan(&billed); err != nil {
		return err
	}
	if billed {
		return fmt.Errorf("this order is billed; cancel its invoice first")
	}
	// Give back stock reserved for the order (first batch per line).
	if _, err := tx.Exec(ctx, `
		UPDATE stock_batches sb SET reserved_boxes = GREATEST(0, sb.reserved_boxes - x.boxes)
		FROM (SELECT batch_id, SUM(COALESCE(qty_base,0) / GREATEST(si.box_qty,1)) AS boxes
		      FROM voucher_lines vl JOIN stock_items si ON si.id = vl.item_id
		      WHERE vl.voucher_id = $1 AND vl.batch_id IS NOT NULL GROUP BY batch_id) x
		WHERE sb.id = x.batch_id
	`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE vouchers SET workflow_state = 'CANCELLED', sync_status = 'LOCAL_ONLY', delivery_status = 'CANCELLED',
		       cancelled_reason = NULLIF($2,''), updated_at = NOW()
		WHERE id = $1
	`, id, reason); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE suggestion_events SET ordered_qty_base = NULL, voucher_id = NULL WHERE voucher_id = $1`, id); err != nil {
		return err
	}
	return db.LogAudit(ctx, tx, claims.CompanyID, claims.UserID, "ORDER_CANCELLED", "VOUCHER", id, map[string]any{"reason": reason})
}

// handleReplaceOrder: POST /v1/vouchers/{id}/replace {lines, reason} edits an
// order before it reaches Tally: the old one is cancelled and a new one is
// placed through the normal order path (prices, schemes and checks re-run).
func (s *Server) handleReplaceOrder(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	id := r.PathValue("id")
	var in struct {
		Lines  json.RawMessage `json:"lines"`
		Reason string          `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || len(in.Lines) < 3 {
		writeError(w, http.StatusBadRequest, "lines required")
		return
	}
	var partyID, oldState, oldSync string
	var oldFields []byte
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `SELECT party_id::text, workflow_state, sync_status, extra_fields FROM vouchers WHERE id = $1`, id).Scan(&partyID, &oldState, &oldSync, &oldFields); err != nil {
			return fmt.Errorf("order not found")
		}
		return cancelOrderTx(r.Context(), tx, claims, id, "edited: "+in.Reason)
	})
	if err != nil {
		s.clientError(w, r, http.StatusConflict, err)
		return
	}
	body, _ := json.Marshal(map[string]any{"party_id": partyID, "lines": in.Lines, "fields": json.RawMessage(oldFields), "app_sync_txn_id": "edit-" + id[:8] + "-" + uuid.NewString()[:8]})
	req := httptest.NewRequest(http.MethodPost, "/v1/orders", bytes.NewReader(body)).WithContext(trustOrderFields(r.Context()))
	rec := httptest.NewRecorder()
	s.handleCreateOrder(rec, req, claims)
	if rec.Code != http.StatusCreated {
		// Put the old order back if the new one could not be placed.
		_ = s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `UPDATE vouchers SET workflow_state = $2, sync_status = $3, delivery_status = 'PENDING', cancelled_reason = NULL WHERE id = $1`, id, oldState, oldSync)
			return err
		})
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(rec.Code)
	_, _ = w.Write(rec.Body.Bytes())
}

// ------------------------------------------------------------------ launches

// handleLaunchTargets: GET /v1/launches/targets?item_id= — shops likely to buy
// a new product: strong buyers of the same stock group who do not stock it yet.
func (s *Server) handleLaunchTargets(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	itemID := strings.TrimSpace(r.URL.Query().Get("item_id"))
	if itemID == "" {
		writeError(w, http.StatusBadRequest, "item_id is required")
		return
	}
	type target struct {
		PartyID string  `json:"party_id"`
		Name    string  `json:"name"`
		Area    string  `json:"area"`
		Value   float64 `json:"group_value_90d"`
		Rep     string  `json:"rep"`
	}
	out := []target{}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			WITH g AS (SELECT stock_group FROM stock_items WHERE id = $1)
			SELECT p.id::text, p.name, p.area_name, SUM(vl.line_total)::float8,
			       COALESCE((SELECT u.full_name FROM route_stops rs JOIN routes rt ON rt.id = rs.route_id JOIN users u ON u.id = rt.rep_user_id
			                 WHERE rs.party_id = p.id LIMIT 1), '')
			FROM voucher_lines vl JOIN vouchers v ON v.id = vl.voucher_id JOIN stock_items si ON si.id = vl.item_id
			JOIN parties p ON p.id = v.party_id, g
			WHERE si.stock_group = g.stock_group AND v.voucher_type = 'SALES_ORDER' AND v.voucher_date >= CURRENT_DATE - 90
			  AND v.workflow_state <> 'CANCELLED'
			  AND NOT EXISTS (SELECT 1 FROM voucher_lines x JOIN vouchers xv ON xv.id = x.voucher_id WHERE xv.party_id = p.id AND x.item_id = $1)
			GROUP BY p.id, p.name, p.area_name ORDER BY 4 DESC LIMIT 100
		`, itemID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var t target
			if rows.Scan(&t.PartyID, &t.Name, &t.Area, &t.Value, &t.Rep) == nil {
				out = append(out, t)
			}
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"targets": out})
}

// handleCreateLaunch: POST /v1/launches {item_id, starts_on, ends_on, party_ids, intro_qty_base}.
// Targeted shops get the item as a "New launch" line in their plan.
func (s *Server) handleCreateLaunch(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		ItemID   string   `json:"item_id"`
		StartsOn string   `json:"starts_on"`
		EndsOn   string   `json:"ends_on"`
		PartyIDs []string `json:"party_ids"`
		IntroQty float64  `json:"intro_qty_base"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.ItemID == "" || len(in.PartyIDs) == 0 {
		writeError(w, http.StatusBadRequest, "item_id and party_ids required")
		return
	}
	if in.StartsOn == "" {
		in.StartsOn = todayIST().Format("2006-01-02")
	}
	if in.EndsOn == "" {
		t, _ := time.Parse("2006-01-02", in.StartsOn)
		in.EndsOn = t.AddDate(0, 0, 30).Format("2006-01-02")
	}
	id := uuid.NewString()
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			INSERT INTO launch_campaigns (id, company_id, item_id, starts_on, ends_on, target_party_ids, intro_qty_base, created_by)
			VALUES ($1,$2,$3,$4::date,$5::date,$6::uuid[],$7,$8)
		`, id, claims.CompanyID, in.ItemID, in.StartsOn, in.EndsOn, in.PartyIDs, in.IntroQty, claims.UserID)
		return err
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id})
}

// handleListLaunches: GET /v1/launches — each launch with per-rep tracking.
func (s *Server) handleListLaunches(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type repRow struct {
		Rep     string `json:"rep"`
		Targets int    `json:"targets"`
		Bought  int    `json:"bought"`
	}
	type launch struct {
		ID       string   `json:"id"`
		ItemName string   `json:"item_name"`
		StartsOn string   `json:"starts_on"`
		EndsOn   string   `json:"ends_on"`
		Targets  int      `json:"targets"`
		Bought   int      `json:"bought"`
		ByRep    []repRow `json:"by_rep"`
	}
	out := []launch{}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT lc.id::text, si.name, lc.starts_on::text, lc.ends_on::text
			FROM launch_campaigns lc JOIN stock_items si ON si.id = lc.item_id
			WHERE lc.company_id = $1
			ORDER BY lc.starts_on DESC LIMIT 20
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var l launch
			if rows.Scan(&l.ID, &l.ItemName, &l.StartsOn, &l.EndsOn) == nil {
				out = append(out, l)
			}
		}
		rows.Close()
		for i := range out {
			rr, err := tx.Query(r.Context(), `
				WITH lc AS (SELECT * FROM launch_campaigns WHERE id = $1),
				t AS (SELECT unnest(lc.target_party_ids) AS party_id FROM lc)
				SELECT COALESCE(u.full_name, 'Unassigned'), count(*),
				       count(*) FILTER (WHERE EXISTS (
				           SELECT 1 FROM voucher_lines vl JOIN vouchers v ON v.id = vl.voucher_id, lc
				           WHERE v.party_id = t.party_id AND vl.item_id = lc.item_id AND v.voucher_date >= lc.starts_on
				             AND v.workflow_state <> 'CANCELLED'))
				FROM t LEFT JOIN LATERAL (
				    SELECT rt.rep_user_id FROM route_stops rs JOIN routes rt ON rt.id = rs.route_id WHERE rs.party_id = t.party_id LIMIT 1
				) owner ON TRUE LEFT JOIN users u ON u.id = owner.rep_user_id
				GROUP BY 1 ORDER BY 1
			`, out[i].ID)
			if err != nil {
				return err
			}
			for rr.Next() {
				var x repRow
				if rr.Scan(&x.Rep, &x.Targets, &x.Bought) == nil {
					out[i].ByRep = append(out[i].ByRep, x)
					out[i].Targets += x.Targets
					out[i].Bought += x.Bought
				}
			}
			rr.Close()
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// ------------------------------------------------------------------ coaching

// handleCoaching: GET /v1/reports/coaching?from&to (item 27) — what separates
// reps: lines per order, scheme pushes, strike rate, time per visit,
// collections, suggestion use; each compared with the team median.
func (s *Server) handleCoaching(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	from, to := dateRange(r, 30)
	type rep struct {
		UserID  string             `json:"user_id"`
		Name    string             `json:"name"`
		Metrics map[string]float64 `json:"metrics"`
		Notes   []string           `json:"notes"`
	}
	var reps []rep
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		sc, err := resolveDataScope(r.Context(), tx, claims)
		if err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `
			WITH u AS (SELECT id, full_name FROM users WHERE status = 'ACTIVE' AND role IN ('FIELD_REP','SALES_MGR')
			           AND ($3::text[] IS NULL OR id::text = ANY($3::text[]))),
			o AS (SELECT COALESCE(v.credited_user_id, v.created_by) AS uid, v.id, v.net_amount,
			             (SELECT count(*) FROM voucher_lines vl WHERE vl.voucher_id = v.id) AS lines,
			             (SELECT count(*) FROM voucher_lines vl WHERE vl.voucher_id = v.id AND (vl.free_boxes > 0 OR vl.free_qty_base > 0)) AS scheme_lines
			      FROM vouchers v WHERE v.voucher_type = 'SALES_ORDER' AND v.workflow_state NOT IN ('CANCELLED','DRAFT')
			        AND v.voucher_date BETWEEN $1::date AND $2::date),
			vis AS (SELECT user_id, visited_at, lag(visited_at) OVER (PARTITION BY user_id, visited_at::date ORDER BY visited_at) AS prev
			        FROM visit_logs WHERE visited_at::date BETWEEN $1::date AND $2::date)
			SELECT u.id::text, u.full_name,
			       COALESCE((SELECT AVG(lines) FROM o WHERE o.uid = u.id), 0)::float8,
			       COALESCE((SELECT SUM(scheme_lines)::float8 / NULLIF(SUM(lines),0) FROM o WHERE o.uid = u.id), 0)::float8,
			       (SELECT count(*) FROM o WHERE o.uid = u.id)::float8,
			       (SELECT count(*) FROM visit_logs WHERE user_id = u.id AND visited_at::date BETWEEN $1::date AND $2::date)::float8,
			       COALESCE((SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY EXTRACT(EPOCH FROM visited_at - prev)/60)
			                 FROM vis WHERE vis.user_id = u.id AND prev IS NOT NULL), 0)::float8,
			       COALESCE((SELECT SUM(net_amount) FROM vouchers WHERE voucher_type = 'RECEIPT' AND created_by = u.id
			                 AND voucher_date BETWEEN $1::date AND $2::date), 0)::float8,
			       COALESCE((SELECT SUM(net_amount) FROM o WHERE o.uid = u.id), 0)::float8,
			       COALESCE((SELECT count(*) FILTER (WHERE COALESCE(ordered_qty_base,0) > 0)::float8 / NULLIF(count(*),0)
			                 FROM suggestion_events WHERE user_id = u.id AND plan_date BETWEEN $1::date AND $2::date), 0)::float8
			FROM u ORDER BY u.full_name
		`, from, to, sc.Arg())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var x rep
			var lpo, scheme, orders, visits, gap, coll, value, take float64
			if err := rows.Scan(&x.UserID, &x.Name, &lpo, &scheme, &orders, &visits, &gap, &coll, &value, &take); err != nil {
				return err
			}
			strike := 0.0
			if visits+orders > 0 {
				strike = orders / math.Max(visits, orders)
			}
			collRatio := 0.0
			if value > 0 {
				collRatio = coll / value
			}
			x.Metrics = map[string]float64{"lines_per_order": lpo, "scheme_line_share": scheme, "orders": orders, "visits": visits,
				"strike_rate": strike, "minutes_between_visits": gap, "collections": coll, "collection_ratio": collRatio,
				"order_value": value, "suggestion_take_rate": take}
			reps = append(reps, x)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	labels := map[string]string{"lines_per_order": "Lines per order", "scheme_line_share": "Lines with a scheme",
		"strike_rate": "Orders per visit", "collection_ratio": "Collections vs sales", "suggestion_take_rate": "Suggestions used"}
	medians := map[string]float64{}
	for k := range labels {
		var xs []float64
		for _, r := range reps {
			xs = append(xs, r.Metrics[k])
		}
		medians[k] = medianF(xs)
	}
	for i := range reps {
		for _, k := range []string{"lines_per_order", "strike_rate", "scheme_line_share", "collection_ratio", "suggestion_take_rate"} {
			v, m := reps[i].Metrics[k], medians[k]
			if m > 0 && v < 0.8*m {
				reps[i].Notes = append(reps[i].Notes, fmt.Sprintf("%s %s vs team %s", labels[k], fmtMetric(k, v), fmtMetric(k, m)))
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "team_median": medians, "reps": reps})
}

func fmtMetric(k string, v float64) string {
	if k == "lines_per_order" {
		return fmt.Sprintf("%.1f", v)
	}
	return fmt.Sprintf("%.0f%%", v*100)
}

func medianF(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

// -------------------------------------------------------------- visit checks

type visitPoint struct {
	UserID, Name, PartyID, Party string
	Lat, Lng                     float64
	At                           time.Time
	Passed                       bool
}

type visitFlag struct {
	Rep    string `json:"rep"`
	Kind   string `json:"kind"` // SAME_SPOT | IMPOSSIBLE_SPEED | END_OF_DAY_BATCH | OUTSIDE_SHOP
	When   string `json:"when"`
	Detail string `json:"detail"`
}

// checkVisits finds visits that look made up (item 31). Points must be sorted
// by rep, then time.
func checkVisits(points []visitPoint) []visitFlag {
	var flags []visitFlag
	byRep := map[string][]visitPoint{}
	var order []string
	for _, p := range points {
		if _, ok := byRep[p.UserID]; !ok {
			order = append(order, p.UserID)
		}
		byRep[p.UserID] = append(byRep[p.UserID], p)
	}
	for _, uid := range order {
		ps := byRep[uid]
		for i := range ps {
			p := ps[i]
			if !p.Passed {
				flags = append(flags, visitFlag{p.Name, "OUTSIDE_SHOP", p.At.Format(time.RFC3339), "Logged away from " + p.Party})
			}
			if i == 0 {
				continue
			}
			q := ps[i-1]
			km := haversineKm(q.Lat, q.Lng, p.Lat, p.Lng)
			hours := p.At.Sub(q.At).Hours()
			if km > 2 && hours > 0 && km/hours > 60 {
				flags = append(flags, visitFlag{p.Name, "IMPOSSIBLE_SPEED", p.At.Format(time.RFC3339),
					fmt.Sprintf("%s to %s: %.1f km in %.0f min", q.Party, p.Party, km, hours*60)})
			}
			// three or more different shops logged from one spot within 30 minutes
			n, shops := 1, map[string]bool{p.PartyID: true}
			for j := i - 1; j >= 0 && p.At.Sub(ps[j].At) <= 30*time.Minute; j-- {
				if haversineKm(ps[j].Lat, ps[j].Lng, p.Lat, p.Lng) < 0.05 && !shops[ps[j].PartyID] {
					shops[ps[j].PartyID] = true
					n++
				}
			}
			if n == 3 {
				flags = append(flags, visitFlag{p.Name, "SAME_SPOT", p.At.Format(time.RFC3339), "3 shops logged from the same spot within 30 minutes"})
			}
		}
		// five or more visits within 20 minutes after 18:30
		for i := range ps {
			t := ps[i].At.In(istZone)
			if t.Hour()*60+t.Minute() < 18*60+30 {
				continue
			}
			n := 0
			for j := i; j < len(ps) && ps[j].At.Sub(ps[i].At) <= 20*time.Minute; j++ {
				n++
			}
			if n >= 5 {
				flags = append(flags, visitFlag{ps[i].Name, "END_OF_DAY_BATCH", ps[i].At.Format(time.RFC3339), fmt.Sprintf("%d visits logged within 20 minutes in the evening", n)})
				break
			}
		}
	}
	return flags
}

func haversineKm(lat1, lng1, lat2, lng2 float64) float64 {
	const r = 6371.0
	dLat := (lat2 - lat1) * math.Pi / 180
	dLng := (lng2 - lng1) * math.Pi / 180
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1*math.Pi/180)*math.Cos(lat2*math.Pi/180)*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * r * math.Asin(math.Sqrt(a))
}

// handleVisitChecks: GET /v1/reports/visit-checks?from&to
func (s *Server) handleVisitChecks(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	from, to := dateRange(r, 7)
	var points []visitPoint
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		sc, err := resolveDataScope(r.Context(), tx, claims)
		if err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `
			SELECT vl.user_id::text, u.full_name, vl.party_id::text, p.name, vl.geo_lat::float8, vl.geo_lng::float8, vl.visited_at, vl.geofence_passed
			FROM visit_logs vl JOIN users u ON u.id = vl.user_id JOIN parties p ON p.id = vl.party_id
			WHERE vl.visited_at::date BETWEEN $1::date AND $2::date AND vl.geo_lat IS NOT NULL AND vl.geo_lng IS NOT NULL
			  AND ($3::text[] IS NULL OR vl.user_id::text = ANY($3::text[]))
			ORDER BY vl.user_id, vl.visited_at
		`, from, to, sc.Arg())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p visitPoint
			if rows.Scan(&p.UserID, &p.Name, &p.PartyID, &p.Party, &p.Lat, &p.Lng, &p.At, &p.Passed) == nil {
				points = append(points, p)
			}
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	flags := checkVisits(points)
	if flags == nil {
		flags = []visitFlag{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "visits": len(points), "flags": flags})
}

// ------------------------------------------------------------ no-order report

// handleNoOrderReasons: GET /v1/reports/no-order?from&to (item 35).
func (s *Server) handleNoOrderReasons(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	from, to := dateRange(r, 30)
	type row struct {
		Rep    string `json:"rep"`
		Area   string `json:"area"`
		Reason string `json:"reason"`
		Count  int    `json:"count"`
	}
	out := []row{}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		sc, err := resolveDataScope(r.Context(), tx, claims)
		if err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `
			SELECT u.full_name, p.area_name, vl.outcome, count(*)
			FROM visit_logs vl JOIN users u ON u.id = vl.user_id JOIN parties p ON p.id = vl.party_id
			WHERE vl.outcome NOT IN ('ORDER_TAKEN','GEOFENCE_BLOCKED') AND vl.visited_at::date BETWEEN $1::date AND $2::date
			  AND ($3::text[] IS NULL OR vl.user_id::text = ANY($3::text[]))
			GROUP BY 1, 2, 3 ORDER BY 4 DESC
		`, from, to, sc.Arg())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var x row
			if rows.Scan(&x.Rep, &x.Area, &x.Reason, &x.Count) == nil {
				out = append(out, x)
			}
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": to, "rows": out})
}

// ------------------------------------------------------------- data quality

type dqIssue struct {
	Kind   string   `json:"kind"` // DUPLICATE_SHOP | SHARED_GPS | FAR_GPS | SIMILAR_PRODUCTS
	IDs    []string `json:"ids"`
	Names  []string `json:"names"`
	Detail string   `json:"detail"`
}

type dqShop struct {
	ID, Name, Area, Phone, GSTIN string
	Lat, Lng                     *float64
}

// findShopIssues compares shops within an area (item 36).
func findShopIssues(shops []dqShop) []dqIssue {
	var out []dqIssue
	byArea := map[string][]dqShop{}
	for _, s := range shops {
		byArea[s.Area] = append(byArea[s.Area], s)
	}
	pin := map[string][]dqShop{}
	for area, list := range byArea {
		var lats, lngs []float64
		for _, s := range list {
			if s.Lat != nil && s.Lng != nil {
				lats, lngs = append(lats, *s.Lat), append(lngs, *s.Lng)
				pin[fmt.Sprintf("%.5f,%.5f", *s.Lat, *s.Lng)] = append(pin[fmt.Sprintf("%.5f,%.5f", *s.Lat, *s.Lng)], s)
			}
		}
		mLat, mLng := medianF(lats), medianF(lngs)
		for i := range list {
			a := list[i]
			if a.Lat != nil && len(lats) >= 3 {
				if km := haversineKm(*a.Lat, *a.Lng, mLat, mLng); km > 25 {
					out = append(out, dqIssue{"FAR_GPS", []string{a.ID}, []string{a.Name}, fmt.Sprintf("Pin is %.0f km from the rest of %s", km, area)})
				}
			}
			for j := i + 1; j < len(list); j++ {
				b := list[j]
				same := (a.GSTIN != "" && a.GSTIN == b.GSTIN) || (a.Phone != "" && phoneDigits(a.Phone) == phoneDigits(b.Phone))
				similar := search.Score(a.Name, b.Name) >= 2.5 && search.Score(b.Name, a.Name) >= 2.5
				near := a.Lat != nil && b.Lat != nil && haversineKm(*a.Lat, *a.Lng, *b.Lat, *b.Lng) < 0.3
				if same || (similar && (near || a.Lat == nil || b.Lat == nil)) {
					why := "similar names in the same area"
					if same {
						why = "same phone or GSTIN"
					}
					out = append(out, dqIssue{"DUPLICATE_SHOP", []string{a.ID, b.ID}, []string{a.Name, b.Name}, why})
				}
			}
		}
	}
	for _, list := range pin {
		if len(list) >= 2 {
			var ids, names []string
			for _, s := range list {
				ids, names = append(ids, s.ID), append(names, s.Name)
			}
			out = append(out, dqIssue{"SHARED_GPS", ids, names, fmt.Sprintf("%d shops share one GPS pin", len(list))})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	return out
}

// handleDataQuality: GET /v1/reports/data-quality
func (s *Server) handleDataQuality(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var issues []dqIssue
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT id::text, name, area_name, COALESCE(phone,''), COALESCE(gstin,''), geo_lat::float8, geo_lng::float8
			FROM parties WHERE parties.company_id = $1 AND is_active
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		var shops []dqShop
		for rows.Next() {
			var s dqShop
			if rows.Scan(&s.ID, &s.Name, &s.Area, &s.Phone, &s.GSTIN, &s.Lat, &s.Lng) == nil {
				shops = append(shops, s)
			}
		}
		rows.Close()
		issues = findShopIssues(shops)
		ir, err := tx.Query(r.Context(), `SELECT id::text, name FROM stock_items
			WHERE stock_items.company_id = $1
			ORDER BY name`, claims.CompanyID)
		if err != nil {
			return err
		}
		type it struct{ id, name string }
		var items []it
		for ir.Next() {
			var x it
			if ir.Scan(&x.id, &x.name) == nil {
				items = append(items, x)
			}
		}
		ir.Close()
		for i := range items {
			for j := i + 1; j < len(items) && j < i+40; j++ { // sorted by name: neighbours are the likely twins
				a, b := items[i], items[j]
				if strings.EqualFold(strings.Join(search.Normalize(a.name), ""), strings.Join(search.Normalize(b.name), "")) ||
					(search.Score(a.name, b.name) >= 2.8 && search.Score(b.name, a.name) >= 2.8) {
					issues = append(issues, dqIssue{"SIMILAR_PRODUCTS", []string{a.id, b.id}, []string{a.name, b.name}, "Possibly one product under two names"})
				}
			}
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if issues == nil {
		issues = []dqIssue{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"issues": issues})
}

// --------------------------------------------------------- stocking advice

// handleStockingAdvice: GET /v1/reports/stocking?days=30 (item 33) — expected
// demand per item for the coming days from shops' rhythms, with festival
// uplift, against stock on hand.
func (s *Server) handleStockingAdvice(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	days := 30
	if _, err := fmt.Sscanf(r.URL.Query().Get("days"), "%d", &days); err != nil || days < 7 || days > 90 {
		days = 30
	}
	type row struct {
		ItemID   string  `json:"item_id"`
		Name     string  `json:"name"`
		Demand   float64 `json:"expected_demand"` // in rate units
		Stock    float64 `json:"stock"`
		Short    float64 `json:"shortfall"`
		Uplift   float64 `json:"festival_uplift"`
		Festival string  `json:"festival,omitempty"`
	}
	var out []row
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		fest, uplift := upcomingFestival(r.Context(), tx, todayIST(), days)
		rows, err := tx.Query(r.Context(), `
			WITH daily AS (
				SELECT vl.item_id, SUM(COALESCE(vl.qty_base,0) / GREATEST(si.box_qty,1))::float8 / 90 AS per_day
				FROM voucher_lines vl JOIN vouchers v ON v.id = vl.voucher_id JOIN stock_items si ON si.id = vl.item_id
				WHERE v.voucher_type = 'SALES_ORDER' AND v.workflow_state <> 'CANCELLED' AND v.voucher_date >= CURRENT_DATE - 90
				GROUP BY vl.item_id
			)
			SELECT si.id::text, si.name, COALESCE(d.per_day,0),
			       COALESCE(item_available(si.id) / GREATEST(si.box_qty,1), (SELECT SUM(available_boxes - reserved_boxes) FROM stock_batches sb WHERE sb.item_id = si.id), 0)::float8
			FROM stock_items si LEFT JOIN daily d ON d.item_id = si.id
			WHERE si.company_id = $1 AND d.per_day > 0
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var x row
			var perDay float64
			if rows.Scan(&x.ItemID, &x.Name, &perDay, &x.Stock) == nil {
				x.Uplift, x.Festival = uplift, fest
				x.Demand = math.Round(perDay*float64(days)*uplift*10) / 10
				x.Short = math.Max(0, math.Round((x.Demand-x.Stock)*10)/10)
				out = append(out, x)
			}
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Short > out[j].Short })
	writeJSON(w, http.StatusOK, map[string]any{"days": days, "items": out})
}

// upcomingFestival returns the next festival within the window and how much
// busier last year's same window was than normal (1 = no change, capped 2x).
func upcomingFestival(ctx context.Context, tx pgx.Tx, today time.Time, days int) (string, float64) {
	var name string
	var start, end time.Time
	if err := tx.QueryRow(ctx, `
		SELECT name, starts_on, ends_on FROM festival_calendar
		WHERE ends_on >= $1::date AND starts_on <= $1::date + $2::int ORDER BY starts_on LIMIT 1
	`, today.Format("2006-01-02"), days).Scan(&name, &start, &end); err != nil {
		return "", 1
	}
	var festDaily, normalDaily float64
	_ = tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(net_amount) FILTER (WHERE voucher_date BETWEEN $1::date - 14 AND $2::date), 0)::float8 / GREATEST(($2::date - ($1::date - 14)) + 1, 1),
		       COALESCE(SUM(net_amount) FILTER (WHERE voucher_date BETWEEN $1::date - 90 AND $1::date - 30), 0)::float8 / 61
		FROM vouchers v WHERE `+salesValueSQL+` AND workflow_state <> 'CANCELLED'
	`, start.AddDate(-1, 0, 0).Format("2006-01-02"), end.AddDate(-1, 0, 0).Format("2006-01-02")).Scan(&festDaily, &normalDaily)
	if normalDaily <= 0 || festDaily <= 0 {
		return name, 1
	}
	return name, math.Min(math.Max(festDaily/normalDaily, 1), 2)
}

// handleFestivals: GET/PUT /v1/festivals — the calendar used for seasonal uplift.
func (s *Server) handleFestivals(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if r.Method == http.MethodPut {
		var in []struct {
			Name     string `json:"name"`
			StartsOn string `json:"starts_on"`
			EndsOn   string `json:"ends_on"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json")
			return
		}
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			if _, err := tx.Exec(r.Context(), `DELETE FROM festival_calendar WHERE festival_calendar.company_id = $1`, claims.CompanyID); err != nil {
				return err
			}
			for _, f := range in {
				if _, err := tx.Exec(r.Context(), `
					INSERT INTO festival_calendar (company_id, name, starts_on, ends_on) VALUES ($1,$2,$3::date,$4::date)
				`, claims.CompanyID, f.Name, f.StartsOn, f.EndsOn); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			s.clientError(w, r, http.StatusBadRequest, err)
			return
		}
	}
	type fest struct {
		Name     string `json:"name"`
		StartsOn string `json:"starts_on"`
		EndsOn   string `json:"ends_on"`
	}
	out := []fest{}
	_ = s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT name, starts_on::text, ends_on::text FROM festival_calendar
			WHERE festival_calendar.company_id = $1
			ORDER BY starts_on`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var f fest
			if rows.Scan(&f.Name, &f.StartsOn, &f.EndsOn) == nil {
				out = append(out, f)
			}
		}
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// ------------------------------------------------------- lost/shared phones

// handleDeviceHeartbeat: POST /v1/devices/heartbeat {pending_items, oldest_pending_at, app_version}
// — the phone reports what it still has to send (item 38).
func (s *Server) handleDeviceHeartbeat(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		Pending    int    `json:"pending_items"`
		Oldest     string `json:"oldest_pending_at"`
		AppVersion string `json:"app_version"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	var others []map[string]any
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if claims.DeviceID != "" {
			if _, err := tx.Exec(r.Context(), `
				UPDATE user_devices SET pending_items = $2, oldest_pending_at = NULLIF($3,'')::timestamptz,
				       app_version = NULLIF($4,''), last_seen_at = NOW()
				WHERE id = $1
			`, claims.DeviceID, in.Pending, in.Oldest, in.AppVersion); err != nil {
				return err
			}
		}
		rows, err := tx.Query(r.Context(), `
			SELECT device_label, pending_items, COALESCE(last_seen_at::text,'') FROM user_devices
			WHERE user_id = $1 AND id::text <> $2 AND pending_items > 0
		`, claims.UserID, claims.DeviceID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var label, seen string
			var n int
			if rows.Scan(&label, &n, &seen) == nil {
				others = append(others, map[string]any{"device_label": label, "pending_items": n, "last_seen_at": seen})
			}
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	resp := map[string]any{"status": "OK"}
	if len(others) > 0 {
		resp["warning"] = "Another phone signed in as you still has unsent orders or visits. Open the app on that phone with internet so they are not lost."
		resp["other_devices"] = others
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleDevicesAtRisk: GET /v1/admin/devices/at-risk — phones holding unsent
// work for more than a day.
func (s *Server) handleDevicesAtRisk(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	out := []map[string]any{}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT u.full_name, ud.device_label, ud.pending_items, COALESCE(ud.oldest_pending_at::text,''), COALESCE(ud.last_seen_at::text,'')
			FROM user_devices ud JOIN users u ON u.id = ud.user_id
			WHERE ud.company_id = $1 AND ud.pending_items > 0 AND (ud.oldest_pending_at < NOW() - INTERVAL '24 hours' OR ud.last_seen_at < NOW() - INTERVAL '24 hours')
			ORDER BY ud.oldest_pending_at NULLS LAST
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var name, label, oldest, seen string
			var n int
			if rows.Scan(&name, &label, &n, &oldest, &seen) == nil {
				out = append(out, map[string]any{"user": name, "device_label": label, "pending_items": n, "oldest_pending_at": oldest, "last_seen_at": seen})
			}
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

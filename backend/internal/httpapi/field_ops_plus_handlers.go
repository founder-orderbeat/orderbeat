package httpapi

import (
	"errors"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
)

// ---------- Sales Targets & Rep Leaderboard ----------

func (s *Server) handleTargets(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !s.requireTenantFlag(w, r, claims.CompanyID, "sales_targets") {
		return
	}
	periodMonth := strings.TrimSpace(r.URL.Query().Get("period_month"))
	if periodMonth == "" {
		periodMonth = time.Now().UTC().Format("2006-01")
	}

	if r.Method == http.MethodPost {
		if claims.Role != "ADMIN" && claims.Role != "SALES_MGR" {
			writeError(w, http.StatusForbidden, "admin or sales manager role required")
			return
		}
		var in struct {
			UserID            string  `json:"user_id"`
			PeriodMonth       string  `json:"period_month"`
			RevenueTarget     float64 `json:"revenue_target"`
			OrderCountTarget  int     `json:"order_count_target"`
			OutletVisitTarget int     `json:"outlet_visit_target"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		in.UserID = strings.TrimSpace(in.UserID)
		in.PeriodMonth = strings.TrimSpace(in.PeriodMonth)
		if in.PeriodMonth == "" {
			in.PeriodMonth = periodMonth
		}
		if in.UserID == "" || in.RevenueTarget < 0 || in.OrderCountTarget < 0 || in.OutletVisitTarget < 0 {
			writeError(w, http.StatusBadRequest, "valid user_id and non-negative targets required")
			return
		}
		id := uuid.NewString()
		errOutOfScope := errors.New("you can only set targets for your own team")
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			scope, err := resolveDataScope(r.Context(), tx, claims)
			if err != nil {
				return err
			}
			if !scope.Whole() && !scope.Contains(in.UserID) {
				return errOutOfScope
			}
			_, err = tx.Exec(r.Context(), `
				INSERT INTO sales_targets (id, company_id, user_id, period_month, revenue_target, order_count_target, outlet_visit_target, created_by, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW())
				ON CONFLICT (company_id, user_id, period_month) DO UPDATE SET
					revenue_target = EXCLUDED.revenue_target,
					order_count_target = EXCLUDED.order_count_target,
					outlet_visit_target = EXCLUDED.outlet_visit_target,
					updated_at = NOW()
			`, id, claims.CompanyID, in.UserID, in.PeriodMonth, in.RevenueTarget, in.OrderCountTarget, in.OutletVisitTarget, claims.UserID)
			if err != nil {
				return err
			}
			return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "SALES_TARGET_SET", "SALES_TARGET", in.UserID, in)
		})
		if errors.Is(err, errOutOfScope) {
			s.clientError(w, r, http.StatusForbidden, err)
			return
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "saved", "period_month": in.PeriodMonth})
		return
	}

	type targetRow struct {
		UserID            string  `json:"user_id"`
		FullName          string  `json:"full_name"`
		Role              string  `json:"role"`
		PeriodMonth       string  `json:"period_month"`
		RevenueTarget     float64 `json:"revenue_target"`
		AchievedRevenue   float64 `json:"achieved_revenue"`
		OrderCountTarget  int     `json:"order_count_target"`
		AchievedOrders    int     `json:"achieved_orders"`
		OutletVisitTarget int     `json:"outlet_visit_target"`
		AchievedVisits    int     `json:"achieved_visits"`
		AttainmentPct     float64 `json:"attainment_pct"`
		HasTarget         bool    `json:"has_target"`
	}
	items := make([]targetRow, 0)
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		scope, err := resolveDataScope(r.Context(), tx, claims)
		if err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `
			SELECT u.id::text, u.full_name, u.role,
			       COALESCE(st.revenue_target, 0)::float8,
			       COALESCE((
			           SELECT SUM(v.net_amount)::float8
			           FROM vouchers v
			           WHERE v.company_id = u.company_id
			             AND v.created_by = u.id
			             AND v.voucher_type IN ('SALES_ORDER', 'SALES_INVOICE')
			             AND v.workflow_state = 'COMMITTED'
			             AND TO_CHAR(v.voucher_date, 'YYYY-MM') = $2
			       ), 0)::float8 AS achieved_rev,
			       COALESCE(st.order_count_target, 0),
			       COALESCE((
			           SELECT COUNT(*)::int
			           FROM vouchers v
			           WHERE v.company_id = u.company_id
			             AND v.created_by = u.id
			             AND v.voucher_type IN ('SALES_ORDER', 'SALES_INVOICE')
			             AND v.workflow_state = 'COMMITTED'
			             AND TO_CHAR(v.voucher_date, 'YYYY-MM') = $2
			       ), 0) AS achieved_orders,
			       COALESCE(st.outlet_visit_target, 0),
			       COALESCE((
			           SELECT COUNT(*)::int
			           FROM visit_logs vl
			           WHERE vl.company_id = u.company_id
			             AND vl.user_id = u.id
			             AND TO_CHAR(vl.visited_at, 'YYYY-MM') = $2
			       ), 0) AS achieved_visits
			FROM users u
			LEFT JOIN sales_targets st
			  ON st.company_id = u.company_id AND st.user_id = u.id AND st.period_month = $2
			WHERE u.company_id = $1
			  AND u.status = 'ACTIVE'
			  AND u.role IN ('FIELD_REP', 'SALES_MGR')
			  AND ($3::text[] IS NULL OR u.id::text = ANY($3::text[]))
			ORDER BY achieved_rev DESC, achieved_visits DESC, u.full_name ASC
		`, claims.CompanyID, periodMonth, scope.Arg())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var it targetRow
			it.PeriodMonth = periodMonth
			if err := rows.Scan(&it.UserID, &it.FullName, &it.Role, &it.RevenueTarget, &it.AchievedRevenue, &it.OrderCountTarget, &it.AchievedOrders, &it.OutletVisitTarget, &it.AchievedVisits); err != nil {
				return err
			}
			it.HasTarget = it.RevenueTarget > 0 || it.OrderCountTarget > 0 || it.OutletVisitTarget > 0
			if it.RevenueTarget > 0 {
				it.AttainmentPct = float64(int((it.AchievedRevenue/it.RevenueTarget)*1000)) / 10.0
			}
			items = append(items, it)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"period_month": periodMonth, "items": items})
}

// ---------- PJP Approval & Beat Adherence ----------

func (s *Server) handlePJPRequests(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !s.requireTenantFlag(w, r, claims.CompanyID, "pjp_adherence") {
		return
	}
	if r.Method == http.MethodPost {
		var in struct {
			RouteID     string `json:"route_id"`
			JourneyDate string `json:"journey_date"`
			PlannedArea string `json:"planned_area"`
			Reason      string `json:"reason"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		in.JourneyDate = strings.TrimSpace(in.JourneyDate)
		if in.JourneyDate == "" {
			in.JourneyDate = time.Now().UTC().Format("2006-01-02")
		}
		in.PlannedArea = strings.TrimSpace(in.PlannedArea)
		in.Reason = strings.TrimSpace(in.Reason)
		if in.PlannedArea == "" {
			writeError(w, http.StatusBadRequest, "planned_area is required")
			return
		}
		var routePtr *string
		if strings.TrimSpace(in.RouteID) != "" {
			rid := strings.TrimSpace(in.RouteID)
			routePtr = &rid
		}
		id := uuid.NewString()
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `
				INSERT INTO pjp_requests (id, company_id, user_id, route_id, journey_date, planned_area, reason, status)
				VALUES ($1, $2, $3, $4, $5::date, $6, $7, 'PENDING')
			`, id, claims.CompanyID, claims.UserID, routePtr, in.JourneyDate, in.PlannedArea, in.Reason)
			if err != nil {
				return err
			}
			return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "PJP_REQUESTED", "PJP_REQUEST", id, in)
		})
		if err != nil {
			s.clientError(w, r, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": id, "status": "PENDING"})
		return
	}

	type pjpRow struct {
		ID           string `json:"id"`
		UserID       string `json:"user_id"`
		EmployeeName string `json:"employee_name"`
		RouteID      string `json:"route_id"`
		RouteName    string `json:"route_name"`
		JourneyDate  string `json:"journey_date"`
		PlannedArea  string `json:"planned_area"`
		Reason       string `json:"reason"`
		Status       string `json:"status"`
		DecisionNote string `json:"decision_note"`
		CreatedAt    string `json:"created_at"`
	}
	items := make([]pjpRow, 0)
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		scope, err := resolveDataScope(r.Context(), tx, claims)
		if err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `
			SELECT p.id::text, p.user_id::text, u.full_name, COALESCE(p.route_id::text,''), COALESCE(r.route_name,''),
			       p.journey_date::text, p.planned_area, p.reason, p.status, p.decision_note, p.created_at::text
			FROM pjp_requests p
			JOIN users u ON u.id = p.user_id
			LEFT JOIN routes r ON r.id = p.route_id
			WHERE p.company_id = $1 AND ($2::text[] IS NULL OR p.user_id::text = ANY($2::text[]))
			ORDER BY CASE p.status WHEN 'PENDING' THEN 0 ELSE 1 END, p.journey_date DESC, p.created_at DESC
			LIMIT 100
		`, claims.CompanyID, scope.Arg())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var it pjpRow
			if err := rows.Scan(&it.ID, &it.UserID, &it.EmployeeName, &it.RouteID, &it.RouteName, &it.JourneyDate, &it.PlannedArea, &it.Reason, &it.Status, &it.DecisionNote, &it.CreatedAt); err != nil {
				return err
			}
			items = append(items, it)
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleDecidePJPRequest(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !s.requireTenantFlag(w, r, claims.CompanyID, "pjp_adherence") {
		return
	}
	if claims.Role != "ADMIN" && claims.Role != "SALES_MGR" {
		writeError(w, http.StatusForbidden, "admin or sales manager role required")
		return
	}
	id := r.PathValue("id")
	var in struct {
		Action string `json:"action"` // APPROVE | REJECT
		Note   string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	action := strings.ToUpper(strings.TrimSpace(in.Action))
	nextStatus := ""
	switch action {
	case "APPROVE":
		nextStatus = "APPROVED"
	case "REJECT":
		nextStatus = "REJECTED"
	default:
		writeError(w, http.StatusBadRequest, "action must be APPROVE or REJECT")
		return
	}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var owner string
		if err := tx.QueryRow(r.Context(), `SELECT user_id::text FROM pjp_requests WHERE id::text = $1`, id).Scan(&owner); err != nil {
			return fmt.Errorf("pending pjp request not found")
		}
		if err := checkDecider(r.Context(), tx, claims, owner); err != nil {
			return err
		}
		tag, err := tx.Exec(r.Context(), `
			UPDATE pjp_requests SET status = $2, decided_by = $3, decision_note = $4, decided_at = NOW()
			WHERE id = $1 AND company_id = $5 AND status = 'PENDING'
		`, id, nextStatus, claims.UserID, strings.TrimSpace(in.Note), claims.CompanyID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return fmt.Errorf("pending pjp request not found")
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "PJP_"+nextStatus, "PJP_REQUEST", id, in)
	})
	if err != nil {
		s.clientError(w, r, decideStatus(err, http.StatusBadRequest), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": nextStatus})
}

func (s *Server) handleBeatAdherence(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !s.requireTenantFlag(w, r, claims.CompanyID, "pjp_adherence") {
		return
	}
	day := strings.TrimSpace(r.URL.Query().Get("date"))
	if day == "" {
		day = time.Now().UTC().Format("2006-01-02")
	}
	type adherenceRow struct {
		RouteID        string  `json:"route_id"`
		RouteName      string  `json:"route_name"`
		RepName        string  `json:"rep_name"`
		PlannedOutlets int     `json:"planned_outlets"`
		VisitedOutlets int     `json:"visited_outlets"`
		MissedOutlets  int     `json:"missed_outlets"`
		AdherencePct   float64 `json:"adherence_pct"`
	}
	items := make([]adherenceRow, 0)
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		scope, err := resolveDataScope(r.Context(), tx, claims)
		if err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `
			SELECT r.id::text, r.route_name, COALESCE(u.full_name, 'Unassigned'),
			       COUNT(DISTINCT rs.party_id)::int AS planned,
			       COUNT(DISTINCT vl.party_id)::int AS visited
			FROM routes r
			LEFT JOIN users u ON u.id = r.rep_user_id
			LEFT JOIN route_stops rs ON rs.route_id = r.id AND rs.company_id = r.company_id
			LEFT JOIN visit_logs vl
			  ON vl.company_id = r.company_id
			 AND vl.party_id = rs.party_id
			 AND vl.visited_at::date = $2::date
			WHERE r.company_id = $1 AND r.is_active = TRUE
			  AND ($3::text[] IS NULL OR r.rep_user_id::text = ANY($3::text[]))
			GROUP BY r.id, r.route_name, u.full_name
			ORDER BY r.route_name ASC
		`, claims.CompanyID, day, scope.Arg())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var it adherenceRow
			if err := rows.Scan(&it.RouteID, &it.RouteName, &it.RepName, &it.PlannedOutlets, &it.VisitedOutlets); err != nil {
				return err
			}
			it.MissedOutlets = it.PlannedOutlets - it.VisitedOutlets
			if it.MissedOutlets < 0 {
				it.MissedOutlets = 0
			}
			if it.PlannedOutlets > 0 {
				it.AdherencePct = float64(int((float64(it.VisitedOutlets)/float64(it.PlannedOutlets))*1000)) / 10.0
			}
			items = append(items, it)
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"date": day, "items": items})
}

// ---------- 1-Click CSV Reports ----------

func (s *Server) handleReportCSV(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !s.requireTenantFlag(w, r, claims.CompanyID, "csv_reports") {
		return
	}
	repType := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("type")))
	if repType == "" {
		repType = "orders"
	}
	days := 30
	if raw := strings.TrimSpace(r.URL.Query().Get("days")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 365 {
			days = n
		}
	}

	var headers []string
	var rowsOut [][]string

	errBadType := errors.New("type must be orders, dues, collections, or rep_activity")
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		// Managers export only their team; admins and accountants the whole company.
		scope, err := resolveDataScope(r.Context(), tx, claims)
		if err != nil {
			return err
		}
		switch repType {
		case "orders", "collections":
			vType := "SALES_ORDER"
			if repType == "collections" {
				vType = "RECEIPT"
			}
			headers = []string{"Voucher Number", "Date", "Party", "State", "Sync Status", "Gross INR", "Tax INR", "Net INR", "Rep"}
			rows, err := tx.Query(r.Context(), `
				SELECT v.voucher_number, v.voucher_date::text, COALESCE(p.name,''), v.workflow_state, v.sync_status,
				       v.gross_amount::text, v.tax_amount::text, v.net_amount::text, COALESCE(u.full_name,'')
				FROM vouchers v
				LEFT JOIN parties p ON p.id = v.party_id
				LEFT JOIN users u ON u.id = v.created_by
				WHERE v.company_id = $1
				  AND v.voucher_type = $2
				  AND v.voucher_date >= (CURRENT_DATE - $3::int)
				  AND ($4::text[] IS NULL OR v.created_by::text = ANY($4::text[]))
				ORDER BY v.voucher_date DESC, v.created_at DESC
			`, claims.CompanyID, vType, days, scope.Arg())
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var c1, c2, c3, c4, c5, c6, c7, c8, c9 string
				if err := rows.Scan(&c1, &c2, &c3, &c4, &c5, &c6, &c7, &c8, &c9); err != nil {
					return err
				}
				rowsOut = append(rowsOut, []string{c1, c2, c3, c4, c5, c6, c7, c8, c9})
			}
		case "dues":
			headers = []string{"Party Code", "Party Name", "City", "Area", "Phone", "GSTIN", "Credit Limit INR", "Open Due INR", "Days Since Order"}
			rows, err := tx.Query(r.Context(), `
				SELECT party_code, name, city_name, area_name, COALESCE(phone,''), COALESCE(gstin,''),
				       credit_limit::text, open_due::text, days_since_order::text
				FROM parties p
				WHERE p.company_id = $1 AND p.open_due > 0
				  AND ($2::text[] IS NULL OR EXISTS (
				      SELECT 1 FROM vouchers v WHERE v.party_id = p.id AND v.created_by::text = ANY($2::text[])))
				ORDER BY p.open_due DESC
			`, claims.CompanyID, scope.Arg())
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var c1, c2, c3, c4, c5, c6, c7, c8, c9 string
				if err := rows.Scan(&c1, &c2, &c3, &c4, &c5, &c6, &c7, &c8, &c9); err != nil {
					return err
				}
				rowsOut = append(rowsOut, []string{c1, c2, c3, c4, c5, c6, c7, c8, c9})
			}
		case "rep_activity":
			headers = []string{"Employee", "Role", "City", "Area", "Status", "Started At", "Ended At", "GPS Enabled", "Mock Location", "Battery %", "Compliance Issue"}
			rows, err := tx.Query(r.Context(), `
				SELECT u.full_name, u.role, fs.city_name, fs.area_name, fs.status, fs.started_at::text,
				       COALESCE(fs.ended_at::text,''), fs.gps_enabled::text, fs.mock_location_detected::text,
				       COALESCE(fs.battery_pct::text,''), COALESCE(fs.compliance_issue,'')
				FROM field_shifts fs
				JOIN users u ON u.id = fs.user_id
				WHERE fs.company_id = $1 AND fs.started_at >= (NOW() - make_interval(days => $2::int))
				  AND ($3::text[] IS NULL OR fs.user_id::text = ANY($3::text[]))
				ORDER BY fs.started_at DESC
			`, claims.CompanyID, days, scope.Arg())
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var c1, c2, c3, c4, c5, c6, c7, c8, c9, c10, c11 string
				if err := rows.Scan(&c1, &c2, &c3, &c4, &c5, &c6, &c7, &c8, &c9, &c10, &c11); err != nil {
					return err
				}
				rowsOut = append(rowsOut, []string{c1, c2, c3, c4, c5, c6, c7, c8, c9, c10, c11})
			}
		default:
			return errBadType
		}
		return nil
	})
	if errors.Is(err, errBadType) {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="orderbeat_%s_%s.csv"`, repType, time.Now().UTC().Format("20060102")))
	cw := csv.NewWriter(w)
	_ = cw.Write(headers)
	for _, row := range rowsOut {
		_ = cw.Write(row)
	}
	cw.Flush()
}

// ---------- GPS Compliance Ping & Live Map ----------

func (s *Server) handlePresencePing(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !s.requireTenantFlag(w, r, claims.CompanyID, "live_map_compliance") {
		return
	}
	var in struct {
		Lat          *float64 `json:"lat"`
		Lng          *float64 `json:"lng"`
		GPSEnabled   bool     `json:"gps_enabled"`
		MockLocation bool     `json:"mock_location_detected"`
		BatteryPct   *int     `json:"battery_pct"`
		AppVersion   string   `json:"app_version"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	issue := ""
	if in.MockLocation {
		issue = "MOCK_LOCATION_DETECTED"
	} else if !in.GPSEnabled {
		issue = "GPS_DISABLED"
	} else if in.BatteryPct != nil && *in.BatteryPct <= 10 {
		issue = "CRITICAL_LOW_BATTERY"
	}

	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			UPDATE field_shifts
			SET last_lat = COALESCE($2, last_lat),
			    last_lng = COALESCE($3, last_lng),
			    last_ping_at = NOW(),
			    gps_enabled = $4,
			    mock_location_detected = $5,
			    battery_pct = COALESCE($6, battery_pct),
			    app_version = CASE WHEN $7 <> '' THEN $7 ELSE app_version END,
			    compliance_issue = $8
			WHERE id = (
				SELECT id FROM field_shifts
				WHERE company_id = $1 AND user_id = $9 AND status = 'SHIFT_ACTIVE'
				ORDER BY started_at DESC LIMIT 1
			)
		`, claims.CompanyID, in.Lat, in.Lng, in.GPSEnabled, in.MockLocation, in.BatteryPct, strings.TrimSpace(in.AppVersion), issue, claims.UserID)
		if err != nil {
			return err
		}
		if issue != "" {
			_ = db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "GPS_COMPLIANCE_ALERT", "FIELD_SHIFT", claims.UserID, map[string]any{
				"issue":         issue,
				"gps_enabled":   in.GPSEnabled,
				"mock_location": in.MockLocation,
				"battery_pct":   in.BatteryPct,
			})
		}
		return nil
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "compliance_issue": issue})
}

func (s *Server) handlePresenceMap(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !s.requireTenantFlag(w, r, claims.CompanyID, "live_map_compliance") {
		return
	}
	type repPin struct {
		UserID       string   `json:"user_id"`
		FullName     string   `json:"full_name"`
		Role         string   `json:"role"`
		CityName     string   `json:"city_name"`
		AreaName     string   `json:"area_name"`
		Status       string   `json:"status"`
		Lat          *float64 `json:"lat"`
		Lng          *float64 `json:"lng"`
		LastPingAt   string   `json:"last_ping_at"`
		GPSEnabled   bool     `json:"gps_enabled"`
		MockLocation bool     `json:"mock_location_detected"`
		BatteryPct   *int     `json:"battery_pct"`
		AppVersion   string   `json:"app_version"`
		Issue        string   `json:"compliance_issue"`
	}
	type outletPin struct {
		ID           string   `json:"id"`
		Name         string   `json:"name"`
		CityName     string   `json:"city_name"`
		AreaName     string   `json:"area_name"`
		OpenDue      float64  `json:"open_due"`
		Lat          *float64 `json:"lat"`
		Lng          *float64 `json:"lng"`
		VisitedToday bool     `json:"visited_today"`
	}
	type trailPt struct {
		UserID    string  `json:"user_id"`
		RepName   string  `json:"rep_name"`
		PartyName string  `json:"party_name"`
		Outcome   string  `json:"outcome"`
		Lat       float64 `json:"lat"`
		Lng       float64 `json:"lng"`
		VisitedAt string  `json:"visited_at"`
	}

	reps := make([]repPin, 0)
	outlets := make([]outletPin, 0)
	trail := make([]trailPt, 0)

	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rRows, err := tx.Query(r.Context(), `
			SELECT DISTINCT ON (fs.user_id)
			       fs.user_id::text, u.full_name, u.role, fs.city_name, fs.area_name, fs.status,
			       COALESCE(fs.last_lat, vl.geo_lat)::float8,
			       COALESCE(fs.last_lng, vl.geo_lng)::float8,
			       COALESCE(fs.last_ping_at::text, vl.visited_at::text, fs.started_at::text),
			       fs.gps_enabled, fs.mock_location_detected, fs.battery_pct, fs.app_version, fs.compliance_issue
			FROM field_shifts fs
			JOIN users u ON u.id = fs.user_id
			LEFT JOIN LATERAL (
				SELECT geo_lat, geo_lng, visited_at
				FROM visit_logs
				WHERE company_id = fs.company_id AND user_id = fs.user_id
				ORDER BY visited_at DESC LIMIT 1
			) vl ON TRUE
			WHERE fs.company_id = $1
			ORDER BY fs.user_id, fs.started_at DESC
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rRows.Close()
		for rRows.Next() {
			var it repPin
			if err := rRows.Scan(&it.UserID, &it.FullName, &it.Role, &it.CityName, &it.AreaName, &it.Status, &it.Lat, &it.Lng, &it.LastPingAt, &it.GPSEnabled, &it.MockLocation, &it.BatteryPct, &it.AppVersion, &it.Issue); err != nil {
				return err
			}
			reps = append(reps, it)
		}

		oRows, err := tx.Query(r.Context(), `
			SELECT p.id::text, p.name, p.city_name, p.area_name, p.open_due::float8,
			       COALESCE(p.geo_lat, vl.geo_lat)::float8,
			       COALESCE(p.geo_lng, vl.geo_lng)::float8,
			       EXISTS (
			           SELECT 1 FROM visit_logs v2
			           WHERE v2.company_id = p.company_id AND v2.party_id = p.id AND v2.visited_at::date = CURRENT_DATE
			       )
			FROM parties p
			LEFT JOIN LATERAL (
				SELECT geo_lat, geo_lng
				FROM visit_logs
				WHERE company_id = p.company_id AND party_id = p.id
				ORDER BY visited_at DESC LIMIT 1
			) vl ON TRUE
			WHERE p.company_id = $1
			LIMIT 150
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer oRows.Close()
		for oRows.Next() {
			var it outletPin
			if err := oRows.Scan(&it.ID, &it.Name, &it.CityName, &it.AreaName, &it.OpenDue, &it.Lat, &it.Lng, &it.VisitedToday); err != nil {
				return err
			}
			outlets = append(outlets, it)
		}

		tRows, err := tx.Query(r.Context(), `
			SELECT vl.user_id::text, u.full_name, p.name, vl.outcome, vl.geo_lat::float8, vl.geo_lng::float8, vl.visited_at::text
			FROM visit_logs vl
			JOIN users u ON u.id = vl.user_id
			JOIN parties p ON p.id = vl.party_id
			WHERE vl.company_id = $1 AND vl.visited_at::date = CURRENT_DATE
			ORDER BY vl.visited_at ASC
			LIMIT 250
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer tRows.Close()
		for tRows.Next() {
			var it trailPt
			if err := tRows.Scan(&it.UserID, &it.RepName, &it.PartyName, &it.Outcome, &it.Lat, &it.Lng, &it.VisitedAt); err != nil {
				return err
			}
			trail = append(trail, it)
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reps": reps, "outlets": outlets, "trail": trail})
}

// ---------- Conveyance & Field Expense Claims ----------

func (s *Server) handleExpenses(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !s.requireTenantFlag(w, r, claims.CompanyID, "expenses_conveyance") {
		return
	}
	if r.Method == http.MethodPost {
		var in struct {
			ExpenseDate string   `json:"expense_date"`
			Category    string   `json:"category"`
			Amount      float64  `json:"amount"`
			DistanceKM  *float64 `json:"distance_km"`
			TravelMode  string   `json:"travel_mode"`
			OdoStartKM  *float64 `json:"odometer_start_km"`
			OdoEndKM    *float64 `json:"odometer_end_km"`
			Notes       string   `json:"notes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		in.ExpenseDate = strings.TrimSpace(in.ExpenseDate)
		if in.ExpenseDate == "" {
			in.ExpenseDate = time.Now().UTC().Format("2006-01-02")
		}
		in.Category = strings.ToUpper(strings.TrimSpace(in.Category))
		if in.Category == "" {
			in.Category = "PETROL"
		}
		in.TravelMode = strings.ToUpper(strings.TrimSpace(in.TravelMode))
		if in.TravelMode == "" {
			in.TravelMode = "BIKE"
		}
		if in.Amount <= 0 {
			writeError(w, http.StatusBadRequest, "amount must be > 0")
			return
		}
		id := uuid.NewString()
		txnID := "exp-" + id
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `
				INSERT INTO field_expenses (
					id, company_id, user_id, expense_date, category, amount, distance_km,
					travel_mode, odometer_start_km, odometer_end_km, notes, approval_state, app_sync_txn_id
				) VALUES ($1,$2,$3,$4::date,$5,$6,$7,$8,$9,$10,$11,'PENDING_APPROVAL',$12)
			`, id, claims.CompanyID, claims.UserID, in.ExpenseDate, in.Category, in.Amount, in.DistanceKM, in.TravelMode, in.OdoStartKM, in.OdoEndKM, strings.TrimSpace(in.Notes), txnID)
			if err != nil {
				return err
			}
			return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "EXPENSE_SUBMITTED", "FIELD_EXPENSE", id, in)
		})
		if err != nil {
			s.clientError(w, r, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": id, "approval_state": "PENDING_APPROVAL"})
		return
	}

	type expRow struct {
		ID            string   `json:"id"`
		UserID        string   `json:"user_id"`
		EmployeeName  string   `json:"employee_name"`
		ExpenseDate   string   `json:"expense_date"`
		Category      string   `json:"category"`
		Amount        float64  `json:"amount"`
		DistanceKM    *float64 `json:"distance_km"`
		TravelMode    string   `json:"travel_mode"`
		OdoStartKM    *float64 `json:"odometer_start_km"`
		OdoEndKM      *float64 `json:"odometer_end_km"`
		Notes         string   `json:"notes"`
		ApprovalState string   `json:"approval_state"`
		CreatedAt     string   `json:"created_at"`
	}
	items := make([]expRow, 0)
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		// Own claims for field staff, the team's for a sales manager, all for admin and accounts.
		scope, err := resolveDataScope(r.Context(), tx, claims)
		if err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `
			SELECT e.id::text, e.user_id::text, u.full_name, e.expense_date::text, e.category,
			       e.amount::float8, e.distance_km::float8, COALESCE(e.travel_mode,'BIKE'),
			       e.odometer_start_km::float8, e.odometer_end_km::float8,
			       COALESCE(e.notes,''), e.approval_state, e.created_at::text
			FROM field_expenses e
			JOIN users u ON u.id = e.user_id
			WHERE e.company_id = $1 AND ($2::text[] IS NULL OR e.user_id::text = ANY($2::text[]))
			ORDER BY CASE e.approval_state WHEN 'PENDING_APPROVAL' THEN 0 ELSE 1 END, e.expense_date DESC, e.created_at DESC
			LIMIT 100
		`, claims.CompanyID, scope.Arg())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var it expRow
			if err := rows.Scan(&it.ID, &it.UserID, &it.EmployeeName, &it.ExpenseDate, &it.Category, &it.Amount, &it.DistanceKM, &it.TravelMode, &it.OdoStartKM, &it.OdoEndKM, &it.Notes, &it.ApprovalState, &it.CreatedAt); err != nil {
				return err
			}
			items = append(items, it)
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleDecideExpense(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !s.requireTenantFlag(w, r, claims.CompanyID, "expenses_conveyance") {
		return
	}
	if claims.Role != "ADMIN" && claims.Role != "SALES_MGR" && claims.Role != "ACCOUNTANT" {
		writeError(w, http.StatusForbidden, "admin, sales manager, or accountant role required")
		return
	}
	id := r.PathValue("id")
	var in struct {
		Action string `json:"action"` // APPROVE | HOLD | REJECT
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	nextState := ""
	switch strings.ToUpper(strings.TrimSpace(in.Action)) {
	case "APPROVE":
		nextState = "APPROVED"
	case "HOLD":
		nextState = "HOLD"
	case "REJECT":
		nextState = "REJECTED"
	default:
		writeError(w, http.StatusBadRequest, "action must be APPROVE, HOLD, or REJECT")
		return
	}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var owner string
		if err := tx.QueryRow(r.Context(), `SELECT user_id::text FROM field_expenses WHERE id::text = $1`, id).Scan(&owner); err != nil {
			return fmt.Errorf("expense claim not found")
		}
		if err := checkDecider(r.Context(), tx, claims, owner); err != nil {
			return err
		}
		tag, err := tx.Exec(r.Context(), `
			UPDATE field_expenses SET approval_state = $2, reviewed_by = $3, reviewed_at = NOW()
			WHERE id = $1 AND company_id = $4
		`, id, nextState, claims.UserID, claims.CompanyID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return fmt.Errorf("expense claim not found")
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "EXPENSE_"+nextState, "FIELD_EXPENSE", id, in)
	})
	if err != nil {
		s.clientError(w, r, decideStatus(err, http.StatusBadRequest), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "approval_state": nextState})
}

// ---------- Custom Forms & Merchandising Surveys ----------

func (s *Server) handleCustomForms(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !s.requireTenantFlag(w, r, claims.CompanyID, "custom_forms") {
		return
	}
	if r.Method == http.MethodPost {
		if claims.Role != "ADMIN" && claims.Role != "SALES_MGR" {
			writeError(w, http.StatusForbidden, "admin or sales manager role required")
			return
		}
		var in struct {
			Title       string          `json:"title"`
			Description string          `json:"description"`
			Fields      json.RawMessage `json:"fields"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		in.Title = strings.TrimSpace(in.Title)
		if in.Title == "" {
			writeError(w, http.StatusBadRequest, "title is required")
			return
		}
		if len(in.Fields) == 0 {
			in.Fields = json.RawMessage(`[]`)
		}
		id := uuid.NewString()
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `
				INSERT INTO custom_forms (id, company_id, title, description, fields_json, created_by)
				VALUES ($1, $2, $3, $4, $5::jsonb, $6)
			`, id, claims.CompanyID, in.Title, strings.TrimSpace(in.Description), string(in.Fields), claims.UserID)
			if err != nil {
				return err
			}
			return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "CUSTOM_FORM_CREATED", "CUSTOM_FORM", id, map[string]any{"title": in.Title})
		})
		if err != nil {
			s.clientError(w, r, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": id, "title": in.Title})
		return
	}

	type formRow struct {
		ID            string          `json:"id"`
		Title         string          `json:"title"`
		Description   string          `json:"description"`
		Fields        json.RawMessage `json:"fields"`
		ResponseCount int             `json:"response_count"`
		CreatedAt     string          `json:"created_at"`
	}
	items := make([]formRow, 0)
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT f.id::text, f.title, f.description, f.fields_json,
			       (SELECT COUNT(*)::int FROM custom_form_responses r WHERE r.form_id = f.id AND r.company_id = f.company_id),
			       f.created_at::text
			FROM custom_forms f
			WHERE f.company_id = $1 AND f.is_active = TRUE
			ORDER BY f.created_at DESC
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var it formRow
			if err := rows.Scan(&it.ID, &it.Title, &it.Description, &it.Fields, &it.ResponseCount, &it.CreatedAt); err != nil {
				return err
			}
			items = append(items, it)
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleCustomFormResponses(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !s.requireTenantFlag(w, r, claims.CompanyID, "custom_forms") {
		return
	}
	formID := r.PathValue("id")
	if r.Method == http.MethodPost {
		var in struct {
			PartyID string          `json:"party_id"`
			Answers json.RawMessage `json:"answers"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if len(in.Answers) == 0 {
			in.Answers = json.RawMessage(`{}`)
		}
		var partyPtr *string
		if strings.TrimSpace(in.PartyID) != "" {
			pid := strings.TrimSpace(in.PartyID)
			partyPtr = &pid
		}
		id := uuid.NewString()
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `
				INSERT INTO custom_form_responses (id, company_id, form_id, user_id, party_id, answers_json)
				VALUES ($1, $2, $3, $4, $5, $6::jsonb)
			`, id, claims.CompanyID, formID, claims.UserID, partyPtr, string(in.Answers))
			return err
		})
		if err != nil {
			s.clientError(w, r, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": id})
		return
	}

	type respRow struct {
		ID          string          `json:"id"`
		UserName    string          `json:"user_name"`
		PartyName   string          `json:"party_name"`
		Answers     json.RawMessage `json:"answers"`
		SubmittedAt string          `json:"submitted_at"`
	}
	items := make([]respRow, 0)
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT r.id::text, u.full_name, COALESCE(p.name,''), r.answers_json, r.submitted_at::text
			FROM custom_form_responses r
			JOIN users u ON u.id = r.user_id
			LEFT JOIN parties p ON p.id = r.party_id
			WHERE r.company_id = $1 AND r.form_id = $2
			ORDER BY r.submitted_at DESC
			LIMIT 100
		`, claims.CompanyID, formID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var it respRow
			if err := rows.Scan(&it.ID, &it.UserName, &it.PartyName, &it.Answers, &it.SubmittedAt); err != nil {
				return err
			}
			items = append(items, it)
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// ---------- Internal Team Chat ----------

func (s *Server) handleTeamChatMessages(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !s.requireTenantFlag(w, r, claims.CompanyID, "team_chat") {
		return
	}
	channel := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("channel")))
	if channel == "" {
		channel = "GENERAL"
	}

	if r.Method == http.MethodPost {
		var in struct {
			Channel string `json:"channel"`
			Body    string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		ch := strings.ToUpper(strings.TrimSpace(in.Channel))
		if ch == "" {
			ch = channel
		}
		body := strings.TrimSpace(in.Body)
		if body == "" {
			writeError(w, http.StatusBadRequest, "message body is required")
			return
		}
		var senderName string
		_ = s.Store.Pool.QueryRow(r.Context(), `SELECT COALESCE(full_name,'') FROM users WHERE id = $1`, claims.UserID).Scan(&senderName)
		if senderName == "" {
			senderName = claims.Role
		}
		id := uuid.NewString()
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `
				INSERT INTO team_chat_messages (id, company_id, channel, sender_id, sender_name, sender_role, body)
				VALUES ($1, $2, $3, $4, $5, $6, $7)
			`, id, claims.CompanyID, ch, claims.UserID, senderName, claims.Role, body)
			return err
		})
		if err != nil {
			s.clientError(w, r, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": id, "channel": ch})
		return
	}

	type msgRow struct {
		ID         string `json:"id"`
		Channel    string `json:"channel"`
		SenderID   string `json:"sender_id"`
		SenderName string `json:"sender_name"`
		SenderRole string `json:"sender_role"`
		Body       string `json:"body"`
		CreatedAt  string `json:"created_at"`
	}
	items := make([]msgRow, 0)
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT id::text, channel, sender_id::text, sender_name, sender_role, body, created_at::text
			FROM team_chat_messages
			WHERE company_id = $1 AND channel = $2
			ORDER BY created_at ASC
			LIMIT 100
		`, claims.CompanyID, channel)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var it msgRow
			if err := rows.Scan(&it.ID, &it.Channel, &it.SenderID, &it.SenderName, &it.SenderRole, &it.Body, &it.CreatedAt); err != nil {
				return err
			}
			items = append(items, it)
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"channel": channel, "items": items})
}

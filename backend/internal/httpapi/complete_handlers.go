package httpapi

import (
	"errors"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
	"github.com/orderbeat/backend-api/backend/internal/licensing"
)

func (s *Server) handleTerritories(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if r.Method == http.MethodPost {
		var in struct {
			CityName        string `json:"city_name"`
			AreaName        string `json:"area_name"`
			AssignedRepID   string `json:"assigned_rep_id"`
			DefaultVanLabel string `json:"default_van_label"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.CityName == "" || in.AreaName == "" {
			writeError(w, http.StatusBadRequest, "city_name and area_name required")
			return
		}
		id := uuid.NewString()
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			return tx.QueryRow(r.Context(), `
				INSERT INTO territories (id, company_id, city_name, area_name, assigned_rep_id, default_van_label)
				VALUES ($1,$2,$3,$4,NULLIF($5,'')::uuid,NULLIF($6,''))
				ON CONFLICT (company_id, city_name, area_name)
				DO UPDATE SET assigned_rep_id = COALESCE(EXCLUDED.assigned_rep_id, territories.assigned_rep_id),
				              default_van_label = COALESCE(EXCLUDED.default_van_label, territories.default_van_label)
				RETURNING id::text
			`, id, claims.CompanyID, in.CityName, in.AreaName, in.AssignedRepID, in.DefaultVanLabel).Scan(&id)
		})
		if err != nil {
			s.clientError(w, r, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": id, "city_name": in.CityName, "area_name": in.AreaName})
		return
	}

	type terDTO struct {
		ID              string `json:"id"`
		CityName        string `json:"city_name"`
		AreaName        string `json:"area_name"`
		AssignedRepID   string `json:"assigned_rep_id"`
		DefaultVanLabel string `json:"default_van_label"`
	}
	var out []terDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT id::text, city_name, area_name, COALESCE(assigned_rep_id::text,''), COALESCE(default_van_label,'')
			FROM territories
			WHERE territories.company_id = $1
			ORDER BY city_name, area_name
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var t terDTO
			if err := rows.Scan(&t.ID, &t.CityName, &t.AreaName, &t.AssignedRepID, &t.DefaultVanLabel); err != nil {
				return err
			}
			out = append(out, t)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleVans(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if r.Method == http.MethodPost {
		var in struct {
			VanLabel        string `json:"van_label"`
			VehicleNumber   string `json:"vehicle_number"`
			TallyGodownName string `json:"tally_godown_name"`
			DriverUserID    string `json:"driver_user_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.VanLabel == "" || in.VehicleNumber == "" {
			writeError(w, http.StatusBadRequest, "van_label and vehicle_number required")
			return
		}
		if in.TallyGodownName == "" {
			in.TallyGodownName = in.VanLabel + " Godown"
		}
		id := uuid.NewString()
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			return tx.QueryRow(r.Context(), `
				INSERT INTO vans_godowns (id, company_id, van_label, vehicle_number, tally_godown_name, driver_user_id)
				VALUES ($1,$2,$3,$4,$5,NULLIF($6,'')::uuid)
				ON CONFLICT (company_id, van_label)
				DO UPDATE SET vehicle_number = EXCLUDED.vehicle_number, tally_godown_name = EXCLUDED.tally_godown_name
				RETURNING id::text
			`, id, claims.CompanyID, in.VanLabel, in.VehicleNumber, in.TallyGodownName, in.DriverUserID).Scan(&id)
		})
		if err != nil {
			s.clientError(w, r, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": id, "van_label": in.VanLabel})
		return
	}

	type vanDTO struct {
		ID              string `json:"id"`
		VanLabel        string `json:"van_label"`
		VehicleNumber   string `json:"vehicle_number"`
		TallyGodownName string `json:"tally_godown_name"`
		DriverUserID    string `json:"driver_user_id"`
		Status          string `json:"status"`
	}
	var out []vanDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT id::text, van_label, vehicle_number, tally_godown_name, COALESCE(driver_user_id::text,''), status
			FROM vans_godowns
			WHERE vans_godowns.company_id = $1
			ORDER BY van_label
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var v vanDTO
			if err := rows.Scan(&v.ID, &v.VanLabel, &v.VehicleNumber, &v.TallyGodownName, &v.DriverUserID, &v.Status); err != nil {
				return err
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleRoutes(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if r.Method == http.MethodPost {
		var in struct {
			RouteName        string `json:"route_name"`
			TerritoryID      string `json:"territory_id"`
			RepUserID        string `json:"rep_user_id"`
			VanID            string `json:"van_id"`
			OptimizationMode string `json:"optimization_mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.RouteName == "" {
			writeError(w, http.StatusBadRequest, "route_name required")
			return
		}
		if in.OptimizationMode == "" {
			in.OptimizationMode = "RECENCY_GPS"
		}
		id := uuid.NewString()
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			return tx.QueryRow(r.Context(), `
				INSERT INTO routes (id, company_id, territory_id, route_name, rep_user_id, van_id, optimization_mode)
				VALUES ($1,$2,NULLIF($3,'')::uuid,$4,NULLIF($5,'')::uuid,NULLIF($6,'')::uuid,$7)
				ON CONFLICT (company_id, route_name)
				DO UPDATE SET rep_user_id = COALESCE(EXCLUDED.rep_user_id, routes.rep_user_id),
				              van_id = COALESCE(EXCLUDED.van_id, routes.van_id),
				              updated_at = NOW()
				RETURNING id::text
			`, id, claims.CompanyID, in.TerritoryID, in.RouteName, in.RepUserID, in.VanID, in.OptimizationMode).Scan(&id)
		})
		if err != nil {
			s.clientError(w, r, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": id, "route_name": in.RouteName})
		return
	}

	type routeDTO struct {
		ID               string `json:"id"`
		RouteName        string `json:"route_name"`
		RepUserID        string `json:"rep_user_id"`
		RepName          string `json:"rep_name"`
		VanID            string `json:"van_id"`
		VanLabel         string `json:"van_label"`
		OptimizationMode string `json:"optimization_mode"`
		StopCount        int    `json:"stop_count"`
	}
	var out []routeDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT rt.id::text, rt.route_name, COALESCE(rt.rep_user_id::text,''), COALESCE(u.full_name,'Unassigned'),
			       COALESCE(rt.van_id::text,''), COALESCE(vg.van_label,'Unassigned'), rt.optimization_mode,
			       (SELECT count(*) FROM route_stops rs WHERE rs.route_id = rt.id)
			FROM routes rt
			LEFT JOIN users u ON u.id = rt.rep_user_id
			LEFT JOIN vans_godowns vg ON vg.id = rt.van_id
			WHERE rt.company_id = $1
			ORDER BY rt.route_name
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var rt routeDTO
			if err := rows.Scan(&rt.ID, &rt.RouteName, &rt.RepUserID, &rt.RepName, &rt.VanID, &rt.VanLabel, &rt.OptimizationMode, &rt.StopCount); err != nil {
				return err
			}
			out = append(out, rt)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleRouteReassign(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		RouteID   string `json:"route_id"`
		RepUserID string `json:"rep_user_id"`
		VanID     string `json:"van_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.RouteID == "" {
		writeError(w, http.StatusBadRequest, "route_id required")
		return
	}
	errNotFound := errors.New("route, rep or van not found in this company")
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		// Foreign keys don't check tenancy, so confirm the rep and van belong to this company.
		if in.RepUserID != "" {
			var ok bool
			if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM users WHERE id::text = $1 AND company_id = $2)`, in.RepUserID, claims.CompanyID).Scan(&ok); err != nil || !ok {
				return errNotFound
			}
		}
		if in.VanID != "" {
			var ok bool
			if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM vans_godowns WHERE id::text = $1 AND company_id = $2)`, in.VanID, claims.CompanyID).Scan(&ok); err != nil || !ok {
				return errNotFound
			}
		}
		tag, err := tx.Exec(r.Context(), `
			UPDATE routes
			SET rep_user_id = COALESCE(NULLIF($2,'')::uuid, rep_user_id),
			    van_id = COALESCE(NULLIF($3,'')::uuid, van_id),
			    updated_at = NOW()
			WHERE id::text = $1 AND company_id = $4
		`, in.RouteID, in.RepUserID, in.VanID, claims.CompanyID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNotFound
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "ROUTE_REASSIGNED", "ROUTE", in.RouteID, in)
	})
	if errors.Is(err, errNotFound) {
		s.clientError(w, r, http.StatusNotFound, err)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"route_id": in.RouteID, "reassigned": true})
}

func (s *Server) handleSaveRouteStops(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	routeID := r.PathValue("id")
	var in struct {
		Stops []struct {
			PartyID       string  `json:"party_id"`
			StopSequence  int     `json:"stop_sequence"`
			PriorityScore float64 `json:"priority_score"`
		} `json:"stops"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `DELETE FROM route_stops WHERE route_id = $1`, routeID)
		if err != nil {
			return err
		}
		for idx, st := range in.Stops {
			seq := st.StopSequence
			if seq <= 0 {
				seq = idx + 1
			}
			_, err := tx.Exec(r.Context(), `
				INSERT INTO route_stops (company_id, route_id, party_id, stop_sequence, priority_score)
				VALUES ($1,$2,$3,$4,$5)
			`, claims.CompanyID, routeID, st.PartyID, seq, st.PriorityScore)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"route_id": routeID, "saved_stops": len(in.Stops)})
}

func (s *Server) handleListIRNs(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type irnDTO struct {
		ID          string `json:"id"`
		VoucherID   string `json:"voucher_id"`
		IRNHash     string `json:"irn_hash"`
		Status      string `json:"status"`
		GeneratedAt string `json:"generated_at"`
	}
	var out []irnDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT id::text, voucher_id::text, irn_hash, status, generated_at::text
			FROM invoice_irn_records
			WHERE invoice_irn_records.company_id = $1
			ORDER BY generated_at DESC LIMIT 50
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var x irnDTO
			if err := rows.Scan(&x.ID, &x.VoucherID, &x.IRNHash, &x.Status, &x.GeneratedAt); err != nil {
				return err
			}
			out = append(out, x)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// handleIRNCancelOrCreditNote cancels an invoice's active IRN within 24 hours of
// generation, or marks it for a credit note after that. It never creates IRN records:
// an invoice without an active IRN returns 404.
func (s *Server) handleIRNCancelOrCreditNote(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	voucherID := r.PathValue("id")
	var actionTaken string
	errNoIRN := errors.New("this invoice has no active IRN")
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var irnID string
		var genAt time.Time
		if err := tx.QueryRow(r.Context(), `
			SELECT id::text, generated_at FROM invoice_irn_records
			WHERE voucher_id::text = $1 AND company_id = $2 AND status = 'ACTIVE'
		`, voucherID, claims.CompanyID).Scan(&irnID, &genAt); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errNoIRN
			}
			return err
		}
		var err error
		if time.Since(genAt) <= 24*time.Hour {
			actionTaken = "CANCELLED"
			_, err = tx.Exec(r.Context(), `
				UPDATE invoice_irn_records SET status = 'CANCELLED', cancelled_at = NOW() WHERE id = $1 AND company_id = $2
			`, irnID, claims.CompanyID)
		} else {
			actionTaken = "CREDIT_NOTE_ISSUED"
			_, err = tx.Exec(r.Context(), `
				UPDATE invoice_irn_records SET status = 'CREDIT_NOTE_ISSUED' WHERE id = $1 AND company_id = $2
			`, irnID, claims.CompanyID)
		}
		if err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "IRN_"+actionTaken, "VOUCHER", voucherID, map[string]any{"irn_id": irnID})
	})
	if errors.Is(err, errNoIRN) {
		s.clientError(w, r, http.StatusNotFound, err)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"voucher_id": voucherID, "irn_status": actionTaken})
}

func (s *Server) handleCommitAIProposal(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	propID := r.PathValue("id")
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var pType string
		var payloadRaw []byte
		if err := tx.QueryRow(r.Context(), `
			SELECT proposal_type, proposed_payload FROM ai_draft_proposals
			WHERE id = $1 AND workflow_state IN ('DRAFT', 'PENDING_APPROVAL')
		`, propID).Scan(&pType, &payloadRaw); err != nil {
			return fmt.Errorf("proposal not found or already committed")
		}
		var payload map[string]any
		_ = json.Unmarshal(payloadRaw, &payload)

		if pType == "ALIAS_FIX" {
			alias, _ := payload["suggested_alias"].(string)
			if alias != "" {
				_, _ = tx.Exec(r.Context(), `
					INSERT INTO master_aliases (company_id, entity_type, canonical_code, alias_name, source_system, confidence_score)
					VALUES ($1, 'LEDGER_PARTY', $2, $2, 'SYNC_DOCTOR', 1.000)
					ON CONFLICT (company_id, entity_type, alias_name) DO NOTHING
				`, claims.CompanyID, alias)
			}
		}

		_, err := tx.Exec(r.Context(), `
			UPDATE ai_draft_proposals SET workflow_state = 'COMMITTED', approved_by = $2, approved_at = NOW() WHERE id = $1
		`, propID, claims.UserID)
		if err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "AI_PROPOSAL_COMMITTED", "AI_PROPOSAL", propID, map[string]any{"type": pType})
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"proposal_id": propID, "workflow_state": "COMMITTED"})
}

func (s *Server) handleDeleteAnalyticsPin(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	pinID := r.PathValue("id")
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `DELETE FROM pinned_analytics_cards WHERE id::text = $1 AND user_id = $2`, pinID, claims.UserID)
		return err
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": pinID})
}

func (s *Server) handleAuditEvents(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type auditDTO struct {
		ID         int64  `json:"id"`
		EventType  string `json:"event_type"`
		EntityType string `json:"entity_type"`
		EntityID   string `json:"entity_id"`
		CreatedAt  string `json:"created_at"`
	}
	var out []auditDTO
	isPlatform := claims.CompanyID == "00000000-0000-0000-0000-0000000000ff"
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT id, event_type, entity_type, entity_id, created_at::text
			FROM audit_events
			WHERE company_id = $1
			  AND ($2 OR (event_type NOT LIKE 'PLATFORM_%' AND event_type NOT IN ('FEATURE_FLAG_SET', 'SUPER_ADMIN_TENANT_UPDATED', 'LICENSE_MINTED')))
			ORDER BY id DESC LIMIT 50
		`, claims.CompanyID, isPlatform)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a auditDTO
			if err := rows.Scan(&a.ID, &a.EventType, &a.EntityType, &a.EntityID, &a.CreatedAt); err != nil {
				return err
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleAuthLogs(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type logDTO struct {
		ID              int64  `json:"id"`
		Action          string `json:"action"`
		PendingWALCount int    `json:"pending_wal_count"`
		Detail          string `json:"detail"`
		CreatedAt       string `json:"created_at"`
	}
	var out []logDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT id, action, pending_wal_count, COALESCE(detail,''), created_at::text
			FROM auth_login_logs WHERE company_id = $1 ORDER BY id DESC LIMIT 50
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var l logDTO
			if err := rows.Scan(&l.ID, &l.Action, &l.PendingWALCount, &l.Detail, &l.CreatedAt); err != nil {
				return err
			}
			out = append(out, l)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleListPasskeys(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	items, err := s.Auth.ListPasskeys(r.Context(), claims)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	opts, sessionID, err := s.Auth.BeginPasskeyRegistration(r.Context(), claims)
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session_id": sessionID, "options": opts})
}

func (s *Server) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	q := r.URL.Query()
	id, err := s.Auth.FinishPasskeyRegistration(r.Context(), claims, q.Get("session_id"), q.Get("label"), r.Body)
	if err != nil {
		s.clientError(w, r, passkeyStatus(err), err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"passkey_id": id})
}

func (s *Server) handleDeletePasskey(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if err := s.Auth.DeletePasskey(r.Context(), claims, r.PathValue("id")); err != nil {
		s.clientError(w, r, passkeyStatus(err), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		WorkspaceCode string `json:"workspace_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.WorkspaceCode) == "" {
		writeError(w, http.StatusBadRequest, "workspace_code is required")
		return
	}
	opts, sessionID, err := s.Auth.BeginPasskeyLogin(r.Context(), in.WorkspaceCode)
	if err != nil {
		s.clientError(w, r, passkeyStatus(err), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session_id": sessionID, "options": opts})
}

func (s *Server) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	res, err := s.Auth.FinishPasskeyLogin(r.Context(), q.Get("workspace_code"), q.Get("session_id"),
		q.Get("device_fingerprint"), q.Get("device_label"), r.Body)
	if err != nil {
		s.clientError(w, r, passkeyStatus(err), err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func passkeyStatus(err error) int {
	switch {
	case errors.Is(err, auth.ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, auth.ErrPasskeyNotFound):
		return http.StatusNotFound
	case errors.Is(err, auth.ErrUnauthorized), errors.Is(err, auth.ErrPasskeySession):
		return http.StatusUnauthorized
	default:
		return http.StatusBadRequest
	}
}

func (s *Server) handleSuperAdminTenants(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if r.Method == http.MethodGet {
		if claims.Role != "SUPER_ADMIN" && claims.Role != "PLATFORM_ADMIN" && claims.Role != "PLATFORM_SUPPORT" && claims.Role != "PLATFORM_SALES" {
			writeError(w, http.StatusForbidden, "platform role required")
			return
		}
	} else if claims.Role != "SUPER_ADMIN" {
		writeError(w, http.StatusForbidden, "platform super-admin role required")
		return
	}
	if r.Method == http.MethodPost {
		var in struct {
			WorkspaceCode   string `json:"workspace_code"`
			LegalName       string `json:"legal_name"`
			FYLabel         string `json:"fy_label"`
			StateCode       string `json:"state_code"`
			AdminName       string `json:"admin_name"`
			AdminPhone      string `json:"admin_phone"`
			AdminEmail      string `json:"admin_email"`
			AICreditBalance int    `json:"ai_credit_balance"`
			RetailerPortal  bool   `json:"retailer_portal_enabled"`
			DeploymentMode  string `json:"deployment_mode"`
			PlanTier        string `json:"plan_tier"`
			MaxActiveUsers  int    `json:"max_active_users"`
			ValidityDays    int    `json:"validity_days"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json")
			return
		}
		ws := strings.ToUpper(strings.TrimSpace(in.WorkspaceCode))
		legal := strings.TrimSpace(in.LegalName)
		if ws == "" || legal == "" || strings.TrimSpace(in.AdminPhone) == "" {
			writeError(w, http.StatusBadRequest, "workspace_code, legal_name, and admin_phone are required")
			return
		}
		if in.FYLabel == "" {
			in.FYLabel = "FY 2026-27"
		}
		if in.StateCode == "" {
			in.StateCode = "29"
		}
		if in.AdminName == "" {
			in.AdminName = legal + " Admin"
		}
		if in.AICreditBalance <= 0 {
			in.AICreditBalance = 1000
		}
		if in.DeploymentMode == "" {
			in.DeploymentMode = licensing.ModeSaaS
		}
		if in.PlanTier == "" {
			in.PlanTier = "GROWTH"
		}
		if in.MaxActiveUsers <= 0 {
			in.MaxActiveUsers = 25
		}
		if in.ValidityDays <= 0 {
			in.ValidityDays = 365
		}
		companyID := uuid.NewString()
		adminUserID := uuid.NewString()
		_, err := s.Store.Pool.Exec(r.Context(), `
			INSERT INTO companies (id, code, workspace_code, legal_name, fy_label, state_code, retailer_portal_enabled, ai_credit_balance, license_status)
			VALUES ($1,$2,$2,$3,$4,$5,$6,$7,'ACTIVE')
		`, companyID, ws, legal, in.FYLabel, in.StateCode, in.RetailerPortal, in.AICreditBalance)
		if err != nil {
			s.clientError(w, r, http.StatusBadRequest, err)
			return
		}

		var signedTok string
		if err := s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
			if _, err := tx.Exec(r.Context(), `INSERT INTO company_policies (company_id) VALUES ($1) ON CONFLICT DO NOTHING`, companyID); err != nil {
				return err
			}
			if _, err := tx.Exec(r.Context(), `
				INSERT INTO users (id, company_id, full_name, phone_e164, email, role, can_manage_sync, status)
				VALUES ($1,$2,$3,$4,NULLIF($5,''),'ADMIN',TRUE,'ACTIVE')
			`, adminUserID, companyID, in.AdminName, strings.TrimSpace(in.AdminPhone), strings.ToLower(strings.TrimSpace(in.AdminEmail))); err != nil {
				return err
			}
			if len(s.LicensePrivKey) > 0 {
				now := time.Now().UTC()
				licID := "LIC-" + strings.ToUpper(uuid.NewString()[:8])
				p := licensing.Payload{
					LicenseID:       licID,
					CompanyID:       companyID,
					CustomerName:    legal,
					DeploymentMode:  in.DeploymentMode,
					PlanTier:        in.PlanTier,
					MaxCompanies:    1,
					MaxActiveUsers:  in.MaxActiveUsers,
					Entitlements:    map[string]bool{"ai_enabled": true, "fy_split_enabled": true, "sync_delegation": true},
					AIKeyMode:       "MANAGED_GATEWAY",
					IssuedAt:        now,
					ExpiresAt:       now.Add(time.Duration(in.ValidityDays) * 24 * time.Hour),
					GracePeriodDays: 14,
				}
				if tok, sErr := licensing.SignPayload(s.LicensePrivKey, p); sErr == nil {
					signedTok = tok
					entJSON, _ := json.Marshal(p.Entitlements)
					_, _ = tx.Exec(r.Context(), `
						INSERT INTO tenant_licenses (
							company_id, license_id, deployment_mode, plan_tier, max_companies, max_active_users,
							entitlements, ai_key_mode, raw_signed_token, issued_at, expires_at, grace_period_days, last_verified_at
						) VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10,$11,$12,NOW())
					`, companyID, p.LicenseID, p.DeploymentMode, p.PlanTier, p.MaxCompanies, p.MaxActiveUsers,
						string(entJSON), p.AIKeyMode, tok, p.IssuedAt, p.ExpiresAt, p.GracePeriodDays)
				}
			}
			return nil
		}); err != nil {
			s.internalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"company_id":     companyID,
			"workspace_code": ws,
			"admin_user_id":  adminUserID,
			"license_token":  signedTok,
		})
		return
	}

	if r.Method == http.MethodPatch {
		var in struct {
			CompanyID             string  `json:"company_id"`
			RetailerPortalEnabled *bool   `json:"retailer_portal_enabled"`
			IsReadOnly            *bool   `json:"is_read_only"`
			LicenseStatus         *string `json:"license_status"`
			AddAICredits          int     `json:"add_ai_credits"`
			AddWACredits          int     `json:"add_wa_credits"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.CompanyID == "" {
			writeError(w, http.StatusBadRequest, "company_id required")
			return
		}
		_, err := s.Store.Pool.Exec(r.Context(), `
			UPDATE companies
			SET retailer_portal_enabled = COALESCE($2, retailer_portal_enabled),
			    is_read_only = COALESCE($3, is_read_only),
			    license_status = COALESCE(NULLIF($4,''), license_status),
			    ai_credit_balance = ai_credit_balance + $5,
			    wa_credit_balance = wa_credit_balance + $6
			WHERE id = $1
		`, in.CompanyID, in.RetailerPortalEnabled, in.IsReadOnly, strings.TrimSpace(derefStr(in.LicenseStatus)), in.AddAICredits, in.AddWACredits)
		if err != nil {
			s.clientError(w, r, http.StatusBadRequest, err)
			return
		}
		if in.AddAICredits > 0 || in.AddWACredits > 0 {
			_ = s.Store.WithTenantTx(r.Context(), in.CompanyID, func(tx pgx.Tx) error {
				for typ, n := range map[string]int{"AI": in.AddAICredits, "WHATSAPP": in.AddWACredits} {
					if n > 0 {
						if _, err := tx.Exec(r.Context(), `
							INSERT INTO credit_pack_ledger (company_id, credit_type, credits, source, created_by)
							VALUES ($1,$2,$3,'PLATFORM_GRANT',$4)
						`, in.CompanyID, typ, n, claims.UserID); err != nil {
							return err
						}
					}
				}
				return nil
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"company_id": in.CompanyID, "updated": true})
		return
	}

	type tenantDTO struct {
		ID                     string `json:"id"`
		WorkspaceCode          string `json:"workspace_code"`
		LegalName              string `json:"legal_name"`
		FYLabel                string `json:"fy_label"`
		IsReadOnly             bool   `json:"is_read_only"`
		RetailerPortalEnabled  bool   `json:"retailer_portal_enabled"`
		AICreditBalance        int    `json:"ai_credit_balance"`
		LicenseStatus          string `json:"license_status"`
		ActiveUsersCount       int    `json:"active_users_count"`
		CommittedVouchersCount int    `json:"committed_vouchers_count"`
		PlanTier               string `json:"plan_tier"`
		DeploymentMode         string `json:"deployment_mode"`
		MaxActiveUsers         int    `json:"max_active_users"`
		LicenseExpiresAt       string `json:"license_expires_at,omitempty"`
		IsPlatformHQ           bool   `json:"is_platform_hq"`
		WACreditBalance        int    `json:"wa_credit_balance"`
		TrialEndsAt            string `json:"trial_ends_at,omitempty"`
		OTAChannel             string `json:"ota_channel"`
		AgentLastSeenAt        string `json:"agent_last_seen_at,omitempty"`
		TDLVersion             string `json:"tdl_version,omitempty"`      // Tally add-on, when it has called in
		TDLLastSeenAt          string `json:"tdl_last_seen_at,omitempty"`
		SyncHalted             bool   `json:"sync_halted"`
	}
	rows, err := s.Store.Pool.Query(r.Context(), `
		SELECT id::text, COALESCE(workspace_code, code), legal_name, fy_label, is_read_only, retailer_portal_enabled, ai_credit_balance, license_status,
		       wa_credit_balance, COALESCE(trial_ends_at::text, ''), sync_halted
		FROM companies ORDER BY (COALESCE(workspace_code, code) = 'QS-PLATFORM') ASC, legal_name ASC
	`)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	defer rows.Close()
	out := make([]tenantDTO, 0)
	for rows.Next() {
		var t tenantDTO
		if err := rows.Scan(&t.ID, &t.WorkspaceCode, &t.LegalName, &t.FYLabel, &t.IsReadOnly, &t.RetailerPortalEnabled, &t.AICreditBalance, &t.LicenseStatus, &t.WACreditBalance, &t.TrialEndsAt, &t.SyncHalted); err != nil {
			s.internalError(w, r, err)
			return
		}
		t.IsPlatformHQ = t.WorkspaceCode == "QS-PLATFORM"
		out = append(out, t)
	}
	for i := range out {
		_ = s.Store.WithTenantTx(r.Context(), out[i].ID, func(tx pgx.Tx) error {
			_ = tx.QueryRow(r.Context(), `SELECT count(*) FROM users WHERE company_id = $1 AND status = 'ACTIVE'`, out[i].ID).Scan(&out[i].ActiveUsersCount)
			_ = tx.QueryRow(r.Context(), `SELECT count(*) FROM vouchers WHERE company_id = $1 AND workflow_state = 'COMMITTED'`, out[i].ID).Scan(&out[i].CommittedVouchersCount)
			_ = tx.QueryRow(r.Context(), `
				SELECT COALESCE(plan_tier, ''), COALESCE(deployment_mode, ''), COALESCE(max_active_users, 0), COALESCE(expires_at::text, ''), ota_channel
				FROM tenant_licenses WHERE company_id = $1 ORDER BY created_at DESC LIMIT 1
			`, out[i].ID).Scan(&out[i].PlanTier, &out[i].DeploymentMode, &out[i].MaxActiveUsers, &out[i].LicenseExpiresAt, &out[i].OTAChannel)
			_ = tx.QueryRow(r.Context(), `SELECT COALESCE(max(last_seen_at)::text, '') FROM agent_credentials WHERE company_id = $1 AND status = 'ACTIVE'`, out[i].ID).Scan(&out[i].AgentLastSeenAt)
			_ = tx.QueryRow(r.Context(), `SELECT tdl_version, last_seen_at::text FROM tdl_clients WHERE company_id = $1`, out[i].ID).Scan(&out[i].TDLVersion, &out[i].TDLLastSeenAt)
			return nil
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (s *Server) handleSuperAdminTenantLicense(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "SUPER_ADMIN" {
		writeError(w, http.StatusForbidden, "platform super-admin role required")
		return
	}
	targetCompanyID := strings.TrimSpace(r.PathValue("id"))
	if targetCompanyID == "" {
		writeError(w, http.StatusBadRequest, "tenant id required")
		return
	}
	var in struct {
		Token           string `json:"token"`
		DeploymentMode  string `json:"deployment_mode"`
		PlanTier        string `json:"plan_tier"`
		MaxActiveUsers  int    `json:"max_active_users"`
		ValidityDays    int    `json:"validity_days"`
		GracePeriodDays int    `json:"grace_period_days"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}

	var legalName string
	if err := s.Store.Pool.QueryRow(r.Context(), `SELECT legal_name FROM companies WHERE id = $1`, targetCompanyID).Scan(&legalName); err != nil {
		writeError(w, http.StatusNotFound, "tenant not found")
		return
	}

	var p licensing.Payload
	rawToken := strings.TrimSpace(in.Token)
	if rawToken != "" {
		if len(s.LicensePubKey) != 32 {
			writeError(w, http.StatusInternalServerError, "LICENSE_PUBLIC_KEY_B64 is not configured")
			return
		}
		verified, err := licensing.VerifyToken(s.LicensePubKey, rawToken)
		if err != nil {
			s.clientError(w, r, http.StatusBadRequest, err)
			return
		}
		p = *verified
		if p.CompanyID == "" {
			p.CompanyID = targetCompanyID
		}
	} else {
		if len(s.LicensePrivKey) == 0 {
			writeError(w, http.StatusInternalServerError, "LICENSE_PRIVATE_KEY_B64 not configured to mint tokens")
			return
		}
		if in.DeploymentMode == "" {
			in.DeploymentMode = licensing.ModeSaaS
		}
		if in.PlanTier == "" {
			in.PlanTier = "ENTERPRISE"
		}
		if in.MaxActiveUsers <= 0 {
			in.MaxActiveUsers = 25
		}
		if in.ValidityDays <= 0 {
			in.ValidityDays = 365
		}
		if in.GracePeriodDays <= 0 {
			in.GracePeriodDays = 14
		}
		now := time.Now().UTC()
		p = licensing.Payload{
			LicenseID:       "LIC-" + strings.ToUpper(uuid.NewString()[:8]),
			CompanyID:       targetCompanyID,
			CustomerName:    legalName,
			DeploymentMode:  in.DeploymentMode,
			PlanTier:        in.PlanTier,
			MaxCompanies:    1,
			MaxActiveUsers:  in.MaxActiveUsers,
			Entitlements:    map[string]bool{"ai_enabled": true, "fy_split_enabled": true, "sync_delegation": true},
			AIKeyMode:       "MANAGED_GATEWAY",
			IssuedAt:        now,
			ExpiresAt:       now.Add(time.Duration(in.ValidityDays) * 24 * time.Hour),
			GracePeriodDays: in.GracePeriodDays,
		}
		tok, err := licensing.SignPayload(s.LicensePrivKey, p)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		rawToken = tok
	}

	status, evalErr := licensing.EvaluateStatus(p, time.Now().UTC(), time.Time{})
	if evalErr != nil {
		s.clientError(w, r, http.StatusBadRequest, evalErr)
		return
	}
	entJSON, _ := json.Marshal(p.Entitlements)
	err := s.Store.WithTenantTx(r.Context(), targetCompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			INSERT INTO tenant_licenses (
				company_id, license_id, deployment_mode, plan_tier, tally_company_guid,
				hardware_fingerprint, max_companies, max_active_users, entitlements, ai_key_mode,
				raw_signed_token, issued_at, expires_at, grace_period_days, last_verified_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,$10,$11,$12,$13,$14,NOW())
			ON CONFLICT (license_id) DO UPDATE SET
				raw_signed_token = EXCLUDED.raw_signed_token,
				expires_at = EXCLUDED.expires_at,
				max_active_users = EXCLUDED.max_active_users,
				last_verified_at = NOW()
		`, targetCompanyID, p.LicenseID, p.DeploymentMode, p.PlanTier, p.TallyCompanyGUID,
			p.HardwareFingerprint, p.MaxCompanies, p.MaxActiveUsers, string(entJSON), p.AIKeyMode,
			rawToken, p.IssuedAt, p.ExpiresAt, p.GracePeriodDays)
		if err != nil {
			return err
		}
		readOnly := status == licensing.StatusReadOnlyExpired
		_, err = tx.Exec(r.Context(), `UPDATE companies SET license_status = $2, is_read_only = $3 WHERE id = $1`, targetCompanyID, status, readOnly)
		return err
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"license_id": p.LicenseID,
		"token":      rawToken,
		"status":     status,
		"expires_at": p.ExpiresAt,
	})
}

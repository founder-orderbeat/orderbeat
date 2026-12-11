package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
)

// Conflicting edits: the same thing changed in OrderBeat and in Tally before
// either heard from the other. One about money or tax waits for a person. For
// the rest OrderBeat's value is kept at once, so nothing is held up, and the
// edit is listed so a person can still choose Tally's.

var conflictFieldLabels = map[string]string{
	"name": "Name", "ledger_group": "Group", "phone": "Phone", "gstin": "GSTIN", "credit_limit": "Credit limit",
	"address_line1": "Address", "address_line2": "Address, second line", "pincode": "PIN code", "email": "Email",
	"contact_person": "Contact person", "pan": "PAN", "gst_registration_type": "GST registration", "price_list": "Price list",
	"credit_days": "Credit days", "stock_group": "Stock group", "hsn_code": "HSN code", "gst_rate": "GST rate",
	"wholesale_rate": "Selling rate", "mrp": "MRP", "brand": "Brand", "barcode": "Barcode",
}

func (s *Server) handleListConflicts(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type conflictDTO struct {
		ID               string          `json:"id"`
		AppSyncTxnID     string          `json:"app_sync_txn_id"`
		TallyRemoteID    string          `json:"tally_remote_id"`
		ReasonSummary    string          `json:"reason_summary"`
		AppSnapshot      json.RawMessage `json:"app_snapshot"`
		TallySnapshot    json.RawMessage `json:"tally_snapshot"`
		ResolutionStatus string          `json:"resolution_status"`
		Kind             string          `json:"kind"`      // CUSTOMER | ITEM | VOUCHER
		RecordID         string          `json:"record_id"` // what it is about
		Record           string          `json:"record"`
		Field            string          `json:"field"`
		AppValue         string          `json:"app_value"`
		TallyValue       string          `json:"tally_value"`
		At               string          `json:"at"`
		// Auto: OrderBeat settled it by itself; Tally's value can still be chosen.
		Auto bool `json:"auto"`
	}
	out := []conflictDTO{}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		all, err := loadTallyFields(r.Context(), tx)
		if err != nil {
			return err
		}
		custom := map[string]string{}
		for _, f := range all {
			for _, k := range f.keys() {
				custom[k] = f.Label
			}
		}
		rows, err := tx.Query(r.Context(), `
			SELECT c.id::text, c.app_sync_txn_id, COALESCE(c.tally_remote_id,''), c.reason_summary, c.app_snapshot, c.tally_snapshot, c.resolution_status,
			       COALESCE(c.entity_type,''), COALESCE(c.entity_id::text, c.voucher_id::text, ''), COALESCE(c.field_name,''),
			       COALESCE(p.name, si.name, v.voucher_number, ''), c.created_at::text, c.resolution_status = 'KEPT_APP' AND c.resolved_by IS NULL
			FROM sync_conflicts c
			LEFT JOIN parties p ON c.entity_type = 'PARTY' AND p.id = c.entity_id
			LEFT JOIN stock_items si ON c.entity_type = 'ITEM' AND si.id = c.entity_id
			LEFT JOIN vouchers v ON v.id = c.voucher_id
			WHERE c.company_id = $1
			ORDER BY (c.resolution_status = 'OPEN') DESC, (c.resolution_status = 'KEPT_APP' AND c.resolved_by IS NULL) DESC, c.created_at DESC LIMIT 300
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c conflictDTO
			var entity, field string
			if err := rows.Scan(&c.ID, &c.AppSyncTxnID, &c.TallyRemoteID, &c.ReasonSummary, &c.AppSnapshot, &c.TallySnapshot, &c.ResolutionStatus,
				&entity, &c.RecordID, &field, &c.Record, &c.At, &c.Auto); err != nil {
				return err
			}
			switch entity {
			case "PARTY":
				c.Kind = "CUSTOMER"
			case "ITEM":
				c.Kind = "ITEM"
			default:
				c.Kind, field = "VOUCHER", "net_amount"
			}
			if c.Field = conflictFieldLabels[field]; c.Field == "" {
				c.Field = custom[field]
			}
			if c.Field == "" {
				c.Field = strings.ReplaceAll(strings.TrimPrefix(field, "extra."), "_", " ")
			}
			if field == "net_amount" {
				c.Field = "Amount"
			}
			value := func(raw json.RawMessage) string {
				m := map[string]any{}
				_ = json.Unmarshal(raw, &m)
				switch x := m[field].(type) {
				case nil:
					return ""
				case float64:
					return fmt.Sprintf("%.2f", x)
				default:
					return fmt.Sprint(x)
				}
			}
			c.AppValue, c.TallyValue = value(c.AppSnapshot), value(c.TallySnapshot)
			out = append(out, c)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// resolveConflict settles one conflict: keep OrderBeat's value or Tally's.
func resolveConflict(ctx context.Context, tx pgx.Tx, claims *auth.Claims, id, resolution string) error {
	var voucherID, entityType, entityID, field, remoteID string
	var tallySnap []byte
	var alterID int64
	var auto bool
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(voucher_id::text, ''), COALESCE(entity_type,''), COALESCE(entity_id::text,''), COALESCE(field_name,''), tally_snapshot,
		       COALESCE(tally_remote_id,''), COALESCE(tally_alter_id,0), resolution_status = 'KEPT_APP'
		FROM sync_conflicts
		WHERE id::text = $1 AND (resolution_status = 'OPEN' OR (resolution_status = 'KEPT_APP' AND resolved_by IS NULL)) FOR UPDATE
	`, id).Scan(&voucherID, &entityType, &entityID, &field, &tallySnap, &remoteID, &alterID, &auto)
	if errors.Is(err, pgx.ErrNoRows) {
		return statusError{http.StatusBadRequest, "open conflict not found"}
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE sync_conflicts SET resolution_status = $2, resolved_by = $3, resolved_at = NOW() WHERE id::text = $1`,
		id, resolution, claims.UserID); err != nil {
		return err
	}
	switch {
	case entityID != "" && field != "" && !(auto && resolution == "KEPT_APP"):
		if err := resolveMasterConflict(ctx, tx, entityType, entityID, field, resolution, tallySnap); err != nil {
			return err
		}
	case voucherID != "" && resolution == "KEPT_APP":
		if _, err := tx.Exec(ctx, `UPDATE vouchers SET workflow_state = 'COMMITTED', sync_status = 'QUEUED_OUTBOX', updated_at = NOW() WHERE id = $1`, voucherID); err != nil {
			return err
		}
	case voucherID != "":
		if err := takeTallyVoucher(ctx, tx, claims.CompanyID, voucherID, remoteID, alterID, tallySnap); err != nil {
			return err
		}
	}
	return db.LogAudit(ctx, tx, claims.CompanyID, claims.UserID, "CONFLICT_RESOLVED", "SYNC_CONFLICT", id, map[string]any{"resolution": resolution})
}

// takeTallyVoucher makes a voucher what Tally says it is.
func takeTallyVoucher(ctx context.Context, tx pgx.Tx, companyID, id, remoteID string, alterID int64, raw []byte) error {
	snap := map[string]any{}
	_ = json.Unmarshal(raw, &snap)
	var vType string
	if err := tx.QueryRow(ctx, `UPDATE vouchers SET workflow_state = 'COMMITTED', sync_status = 'SYNCED', updated_at = NOW() WHERE id = $1 RETURNING voucher_type`, id).Scan(&vType); err != nil {
		return err
	}
	if net := snapFloat(snap, "net_amount"); net > 0 {
		lines, err := readTallyLines(ctx, tx, companyID, snap)
		if err != nil {
			return err
		}
		sent, _ := snap["lines"].([]any)
		if vType != "RECEIPT" && len(sent) > 0 && len(lines) == len(sent) {
			_, err := saveTallyVoucher(ctx, tx, companyID, vType, id, syncPullDelta{TallyRemoteID: remoteID, TallyAlterID: alterID}, snap)
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE vouchers SET net_amount = $2 WHERE id = $1`, id, net)
		return err
	}
	return nil
}

// handleResolveConflict: POST /v1/sync/conflicts/{id}/resolve {resolution}
func (s *Server) handleResolveConflict(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	s.resolveConflicts(w, r, claims, r.PathValue("id"))
}

// handleResolveConflicts: POST /v1/sync/conflicts/resolve {ids, resolution}: all or none.
func (s *Server) handleResolveConflicts(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	s.resolveConflicts(w, r, claims, "")
}

func (s *Server) resolveConflicts(w http.ResponseWriter, r *http.Request, claims *auth.Claims, one string) {
	if !canManageSync(claims) {
		writeError(w, http.StatusForbidden, "sync permission required")
		return
	}
	var in struct {
		IDs        []string `json:"ids"`
		Resolution string   `json:"resolution"` // KEPT_APP | KEPT_TALLY
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || (in.Resolution != "KEPT_APP" && in.Resolution != "KEPT_TALLY") {
		writeError(w, http.StatusBadRequest, "resolution must be KEPT_APP or KEPT_TALLY")
		return
	}
	if one != "" {
		in.IDs = []string{one}
	}
	if len(in.IDs) == 0 || len(in.IDs) > 300 {
		writeError(w, http.StatusBadRequest, "choose between 1 and 300 to settle")
		return
	}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		for _, id := range in.IDs {
			if err := resolveConflict(r.Context(), tx, claims, id, in.Resolution); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.statusErr(w, r, err)
		return
	}
	out := map[string]any{"settled": len(in.IDs), "resolution_status": in.Resolution}
	if one != "" {
		out["conflict_id"] = one
	}
	writeJSON(w, http.StatusOK, out)
}

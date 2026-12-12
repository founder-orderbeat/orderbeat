package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
)

var errDuplicateName = errors.New("another record already has this name")

// editMaster applies OrderBeat edits to synced fields and marks them for Tally.
// Setting a field back to what Tally has clears its pending mark.
func editMaster(ctx context.Context, tx pgx.Tx, table, id string, changes map[string]string) (bool, error) {
	row, err := loadMasterRow(ctx, tx, table, id)
	if err != nil {
		return false, err
	}
	if n, ok := changes["name"]; ok && !strings.EqualFold(n, row.Values["name"]) {
		dup, err := findByName(ctx, tx, table, n)
		if err != nil {
			return false, err
		}
		if dup != "" && dup != id {
			return false, errDuplicateName
		}
	}
	fields, err := mergeFieldsFor(ctx, tx, table)
	if err != nil {
		return false, err
	}
	any := false
	for _, f := range fields {
		v, ok := changes[f.Name]
		if !ok {
			continue
		}
		v = normField(f, v)
		if v == row.Values[f.Name] {
			continue
		}
		any = true
		row.Values[f.Name] = v
		if base, known := row.Baseline[f.Name]; f.NoPush || (known && base == v) {
			delete(row.AppChanged, f.Name)
		} else {
			row.AppChanged[f.Name] = true
		}
	}
	if !any {
		return false, nil
	}
	if err := saveMasterValues(ctx, tx, table, id, row.Values); err != nil {
		return false, err
	}
	// An edit to a record Tally refused is usually the fix: try again.
	if _, err := tx.Exec(ctx, `
		UPDATE `+table+` SET app_changed_fields = $2, app_changed_at = NOW(),
		       tally_status = CASE WHEN tally_status = 'FAILED' THEN 'PENDING_TALLY' ELSE tally_status END,
		       tally_error = CASE WHEN tally_status = 'FAILED' THEN NULL ELSE tally_error END
		WHERE id = $1
	`, id, sortedKeys(row.AppChanged)); err != nil {
		return false, err
	}
	return true, settleMasterStatus(ctx, tx, table, id)
}

func optStr(m map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := m[key]
	if !ok {
		return "", false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s), true
	}
	var f float64
	if json.Unmarshal(raw, &f) == nil {
		return normField(masterField{Numeric: true}, f), true
	}
	return "", false
}

// handleUpdateParty: PATCH /v1/parties/{id}. Reps may fix name, phone, GPS and
// area; money and tax fields (GSTIN, credit limit) need the back office.
func (s *Server) handleUpdateParty(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	id := r.PathValue("id")
	var in map[string]json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	backOffice := claims.Role == RoleAdmin || claims.Role == RoleSalesMgr || claims.Role == RoleAccountant
	changes := map[string]string{}
	for _, f := range partySyncFields {
		if v, ok := optStr(in, f.Name); ok {
			if f.Money && !backOffice {
				writeError(w, http.StatusForbidden, "only the office can change "+f.Name)
				return
			}
			changes[f.Name] = v
		}
	}
	if n, ok := changes["name"]; ok && n == "" {
		writeError(w, http.StatusBadRequest, "name cannot be empty")
		return
	}
	if _, ok := in["extra_fields"]; ok && !backOffice {
		writeError(w, http.StatusForbidden, "only the office can change extra fields")
		return
	}
	if err := extraFieldChanges(in, changes); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := cleanPartyChanges(changes); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var local struct {
		AltPhone   *string  `json:"alt_phone"`
		CreditDays *int     `json:"credit_days"`
		CityName   *string  `json:"city_name"`
		AreaName   *string  `json:"area_name"`
		StateCode  *string  `json:"state_code"`
		GeoLat     *float64 `json:"geo_lat"`
		GeoLng     *float64 `json:"geo_lng"`
		GeoRadiusM *int     `json:"geo_radius_m"`
		PriceList  *string  `json:"price_list"`
		ShopType   *string  `json:"shop_type"`
		OwnerGroup *string  `json:"owner_group"`
		CreditHold *bool    `json:"credit_hold"`
		HoldNote   *string  `json:"credit_hold_note"`
	}
	raw, _ := json.Marshal(in)
	_ = json.Unmarshal(raw, &local)
	if (local.StateCode != nil || local.PriceList != nil || local.CreditHold != nil || local.OwnerGroup != nil || local.CreditDays != nil) && !backOffice {
		writeError(w, http.StatusForbidden, "only the office can change the GST state, price list or credit terms")
		return
	}
	if local.CreditDays != nil && (*local.CreditDays < 0 || *local.CreditDays > 365) {
		writeError(w, http.StatusBadRequest, "credit days must be between 0 and 365")
		return
	}
	if local.CreditDays != nil {
		changes["credit_days"] = strconv.Itoa(*local.CreditDays)
	}
	if local.AltPhone != nil {
		v := clip(*local.AltPhone, 20)
		local.AltPhone = &v
	}
	var status string
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if _, err := s.ensureWritableCompany(r, tx, claims.CompanyID); err != nil {
			return err
		}
		if err := checkExtraChanges(r.Context(), tx, "parties", changes); err != nil {
			return err
		}
		if _, err := editMaster(r.Context(), tx, "parties", id, changes); err != nil {
			return err
		}
		// Fields that go to Tally only if switched on (Tally Fields), or never.
		if _, err := tx.Exec(r.Context(), `
			UPDATE parties SET
				city_name = COALESCE($2, city_name), area_name = COALESCE($3, area_name),
				state_code = COALESCE($4, state_code), geo_lat = COALESCE($5, geo_lat),
				geo_lng = COALESCE($6, geo_lng), geo_radius_m = COALESCE($7, geo_radius_m),
				price_list = CASE WHEN $8::text IS NULL THEN price_list ELSE NULLIF($8::text,'') END,
				shop_type = CASE WHEN $9::text IS NULL THEN shop_type ELSE NULLIF($9::text,'') END,
				owner_group = CASE WHEN $10::text IS NULL THEN owner_group ELSE NULLIF($10::text,'') END,
				credit_hold = COALESCE($11, credit_hold),
				credit_hold_note = CASE WHEN $12::text IS NULL THEN credit_hold_note ELSE NULLIF($12::text,'') END,
				alt_phone = CASE WHEN $13::text IS NULL THEN alt_phone ELSE NULLIF($13::text,'') END,
				credit_days = COALESCE($14, credit_days)
			WHERE id = $1
		`, id, local.CityName, local.AreaName, local.StateCode, local.GeoLat, local.GeoLng, local.GeoRadiusM, local.PriceList, local.ShopType,
			local.OwnerGroup, local.CreditHold, local.HoldNote, local.AltPhone, local.CreditDays); err != nil {
			return err
		}
		if err := settlePartyGST(r.Context(), tx, id, changes); err != nil {
			return err
		}
		if err := tx.QueryRow(r.Context(), `SELECT tally_status FROM parties WHERE id = $1`, id).Scan(&status); err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "PARTY_UPDATED", "PARTY", id, in)
	})
	writeMasterEditResult(w, r, s, id, status, err)
}

// handleUpdateItem: PATCH /v1/items/{id} (name, group, HSN, GST rate, rate).
func (s *Server) handleUpdateItem(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	id := r.PathValue("id")
	var in map[string]json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	changes := map[string]string{}
	for _, f := range itemSyncFields {
		if v, ok := optStr(in, f.Name); ok {
			changes[f.Name] = v
		}
	}
	if n, ok := changes["name"]; ok && n == "" {
		writeError(w, http.StatusBadRequest, "name cannot be empty")
		return
	}
	var extra itemExtras
	raw, _ := json.Marshal(in)
	_ = json.Unmarshal(raw, &extra)
	if err := cleanItemChanges(changes); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := extra.clean(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Kept in step with Tally when the company has switched them on.
	if extra.MRP != nil {
		changes["mrp"] = normField(masterField{Numeric: true}, *extra.MRP)
	}
	if extra.Brand != nil {
		changes["brand"] = *extra.Brand
	}
	if extra.Barcode != nil {
		changes["barcode"] = *extra.Barcode
	}
	if err := extraFieldChanges(in, changes); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var status string
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if _, err := s.ensureWritableCompany(r, tx, claims.CompanyID); err != nil {
			return err
		}
		if err := checkExtraChanges(r.Context(), tx, "stock_items", changes); err != nil {
			return err
		}
		if _, err := editMaster(r.Context(), tx, "stock_items", id, changes); err != nil {
			return err
		}
		// Fields that go to Tally only if switched on; an empty barcode or brand clears it.
		if _, err := tx.Exec(r.Context(), `
			UPDATE stock_items SET
				mrp = COALESCE($2, mrp), cost_rate = COALESCE($3, cost_rate),
				barcode = CASE WHEN $4::text IS NULL THEN barcode ELSE NULLIF($4::text,'') END,
				brand = CASE WHEN $5::text IS NULL THEN brand ELSE NULLIF($5::text,'') END,
				reorder_level = COALESCE($6, reorder_level)
			WHERE id = $1
		`, id, extra.MRP, extra.CostRate, extra.Barcode, extra.Brand, extra.ReorderLevel); err != nil {
			return err
		}
		if err := tx.QueryRow(r.Context(), `SELECT tally_status FROM stock_items WHERE id = $1`, id).Scan(&status); err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "ITEM_UPDATED", "STOCK_ITEM", id, in)
	})
	writeMasterEditResult(w, r, s, id, status, err)
}

// settlePartyGST checks the customer's GSTIN against the state they end up in,
// and keeps the registration type in step with the GSTIN: adding a GSTIN makes
// an unregistered customer regular unless the edit says composition.
func settlePartyGST(ctx context.Context, tx pgx.Tx, id string, changes map[string]string) error {
	var gstin, state, regType string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(gstin,''), COALESCE(state_code,''), COALESCE(gst_registration_type,'')
		FROM parties WHERE id = $1`, id).Scan(&gstin, &state, &regType); err != nil {
		return err
	}
	if _, err := cleanGSTIN(gstin, state); err != nil {
		return inputError{err.Error()}
	}
	want, err := cleanRegType(regType, gstin)
	if err != nil {
		if _, asked := changes["gst_registration_type"]; asked {
			return inputError{err.Error()}
		}
		want, _ = cleanRegType("", gstin)
	}
	if want == regType {
		return nil
	}
	_, err = editMaster(ctx, tx, "parties", id, map[string]string{"gst_registration_type": want})
	return err
}

func writeMasterEditResult(w http.ResponseWriter, r *http.Request, s *Server, id, status string, err error) {
	var bad inputError
	switch {
	case errors.As(err, &bad):
		writeError(w, http.StatusBadRequest, bad.msg)
	case errors.Is(err, errDuplicateName):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, pgx.ErrNoRows):
		writeError(w, http.StatusNotFound, "not found")
	case err != nil:
		s.clientError(w, r, http.StatusBadRequest, err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "tally_status": status})
	}
}

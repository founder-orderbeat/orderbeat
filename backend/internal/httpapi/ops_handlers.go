package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
	"github.com/orderbeat/backend-api/backend/internal/money"
	"github.com/orderbeat/backend-api/backend/internal/rules"
	"github.com/orderbeat/backend-api/backend/internal/units"
)

func (s *Server) ensureWritableCompany(r *http.Request, tx pgx.Tx, companyID string) (string, error) {
	var stateCode string
	var isReadOnly bool
	if err := tx.QueryRow(r.Context(), `
		SELECT state_code, is_read_only FROM companies WHERE id = $1
	`, companyID).Scan(&stateCode, &isReadOnly); err != nil {
		return "", err
	}
	if isReadOnly {
		return "", fmt.Errorf("company is in read-only mode (license expired or locked)")
	}
	return stateCode, nil
}

func (s *Server) handleCreateParty(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		PartyCode   string   `json:"party_code"`
		Name        string   `json:"name"`
		LedgerGroup string   `json:"ledger_group"`
		CityName    string   `json:"city_name"`
		AreaName    string   `json:"area_name"`
		Phone       string   `json:"phone"`
		GSTIN       string   `json:"gstin"`
		StateCode   string   `json:"state_code"`
		CreditLimit float64  `json:"credit_limit"`
		GeoLat      *float64 `json:"geo_lat"`
		GeoLng      *float64 `json:"geo_lng"`
		PriceList   string   `json:"price_list"`
		ShopType    string   `json:"shop_type"`
		// Postal details and contact (027).
		AddressLine1  string `json:"address_line1"`
		AddressLine2  string `json:"address_line2"`
		Pincode       string `json:"pincode"`
		ContactPerson string `json:"contact_person"`
		AltPhone      string `json:"alt_phone"`
		Email         string `json:"email"`
		PAN           string `json:"pan"`
		CreditDays    *int   `json:"credit_days"`
		RegType       string `json:"gst_registration_type"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.Name) == "" {
		writeError(w, http.StatusBadRequest, "name and valid json required")
		return
	}
	if in.PartyCode == "" {
		in.PartyCode = "PTY-" + strings.ToUpper(uuid.NewString()[:6])
	}
	if in.LedgerGroup == "" {
		in.LedgerGroup = "Sundry Debtors"
	}
	// The state decides CGST+SGST or IGST: take it from the GSTIN when there is
	// one, otherwise the business's own state (looked up below).
	if g := strings.ToUpper(strings.TrimSpace(in.GSTIN)); in.StateCode == "" && len(g) >= 2 {
		if _, known := gstStateNames[g[:2]]; known {
			in.StateCode = g[:2]
		}
	}
	in.CityName, in.AreaName = clip(in.CityName, 80), clip(in.AreaName, 80)
	in.AddressLine1, in.AddressLine2 = clip(in.AddressLine1, 120), clip(in.AddressLine2, 120)
	in.ContactPerson, in.AltPhone = clip(in.ContactPerson, 80), clip(in.AltPhone, 20)
	var verr error
	if in.Pincode, verr = cleanPincode(in.Pincode); verr == nil {
		if in.Email, verr = cleanEmail(in.Email); verr == nil {
			if in.PAN, verr = cleanPAN(in.PAN); verr == nil {
				if in.GSTIN, verr = cleanGSTIN(in.GSTIN, in.StateCode); verr == nil {
					in.RegType, verr = cleanRegType(in.RegType, in.GSTIN)
				}
			}
		}
	}
	if verr != nil {
		writeError(w, http.StatusBadRequest, verr.Error())
		return
	}
	creditDays := 15 // the column's default
	if in.CreditDays != nil {
		if *in.CreditDays < 0 || *in.CreditDays > 365 {
			writeError(w, http.StatusBadRequest, "credit days must be between 0 and 365")
			return
		}
		creditDays = *in.CreditDays
	}
	id := uuid.NewString()
	in.Name = strings.TrimSpace(in.Name)
	var existingID, tallyStatus string
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if _, err := s.ensureWritableCompany(r, tx, claims.CompanyID); err != nil {
			return err
		}
		// Same name as an existing customer: hand that one back instead of a duplicate
		// (Tally would refuse a second ledger with this name anyway).
		dup, err := findByName(r.Context(), tx, "parties", in.Name)
		if err != nil {
			return err
		}
		if dup != "" {
			existingID = dup
			return nil
		}
		tallyStatus = newCustomerStatus(r.Context(), tx, claims.CompanyID, claims.Role)
		if in.StateCode == "" {
			_ = tx.QueryRow(r.Context(), `SELECT COALESCE(NULLIF(state_code,''),'29') FROM companies WHERE id = $1`, claims.CompanyID).Scan(&in.StateCode)
			if in.StateCode == "" {
				in.StateCode = "29"
			}
		}
		_, err = tx.Exec(r.Context(), `
			INSERT INTO parties (id, company_id, party_code, name, ledger_group, city_name, area_name, phone, gstin, state_code, credit_limit, geo_lat, geo_lng, tally_status, created_by, price_list, shop_type,
			                     address_line1, address_line2, pincode, contact_person, alt_phone, email, pan, credit_days, gst_registration_type)
			VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,''),NULLIF($9,''),$10,$11,$12,$13,$14,$15,NULLIF($16,''),NULLIF($17,''),
			        NULLIF($18,''),NULLIF($19,''),NULLIF($20,''),NULLIF($21,''),NULLIF($22,''),NULLIF($23,''),NULLIF($24,''),$25,$26)
		`, id, claims.CompanyID, in.PartyCode, in.Name, in.LedgerGroup, in.CityName, in.AreaName, in.Phone, in.GSTIN, in.StateCode, in.CreditLimit, in.GeoLat, in.GeoLng, tallyStatus, claims.UserID, in.PriceList, in.ShopType,
			in.AddressLine1, in.AddressLine2, in.Pincode, in.ContactPerson, in.AltPhone, in.Email, in.PAN, creditDays, in.RegType)
		if err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "PARTY_CREATED", "PARTY", id, map[string]any{
			"party_code": in.PartyCode,
			"name":       in.Name,
		})
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	if existingID != "" {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":       "a customer with this name already exists",
			"existing_id": existingID,
		})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "party_code": in.PartyCode, "name": in.Name, "tally_status": tallyStatus})
}

func (s *Server) handleCreateItem(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		SKU           string   `json:"sku"`
		Name          string   `json:"name"`
		StockGroup    string   `json:"stock_group"`
		HSNCode       string   `json:"hsn_code"`
		GSTRate       *float64 `json:"gst_rate"`
		BoxQty        int      `json:"box_qty"`
		WholesaleRate float64  `json:"wholesale_rate"`
		OpeningBoxes  float64  `json:"opening_boxes"`
		GodownName    string   `json:"godown_name"`
		// Optional units. Without them the item gets Pcs plus a Box of box_qty,
		// priced per Box, as before.
		BaseUnit string       `json:"base_unit"`
		RateUnit string       `json:"rate_unit"`
		Units    []units.Unit `json:"units"`
		itemExtras
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.Name) == "" {
		writeError(w, http.StatusBadRequest, "name and valid json required")
		return
	}
	if in.SKU == "" {
		in.SKU = "SKU-" + strings.ToUpper(uuid.NewString()[:6])
	}
	if in.StockGroup == "" {
		in.StockGroup = "General"
	}
	// 0% is a real rate (exempt and nil-rated goods); only a missing rate defaults to 18%.
	gstRate := 18.0
	if in.GSTRate != nil {
		gstRate = *in.GSTRate
	}
	if err := checkGSTRate(gstRate); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	{
		hsn, err := cleanHSN(in.HSNCode)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		in.HSNCode = hsn
	}
	if err := in.itemExtras.clean(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.BoxQty <= 0 {
		in.BoxQty = 12
	}
	if in.GodownName == "" {
		in.GodownName = "Main Location"
	}
	id := uuid.NewString()
	in.Name = strings.TrimSpace(in.Name)
	var existingID string
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if _, err := s.ensureWritableCompany(r, tx, claims.CompanyID); err != nil {
			return err
		}
		dup, err := findByName(r.Context(), tx, "stock_items", in.Name)
		if err != nil {
			return err
		}
		if dup != "" {
			existingID = dup
			return nil
		}
		// New items go to Tally through the agent before any order uses them.
		_, err = tx.Exec(r.Context(), `
			INSERT INTO stock_items (id, company_id, sku, name, stock_group, hsn_code, gst_rate, box_qty, wholesale_rate, tally_status)
			VALUES ($1,$2,$3,$4,$5,NULLIF($6,''),$7,$8,$9,'PENDING_TALLY')
		`, id, claims.CompanyID, in.SKU, in.Name, in.StockGroup, in.HSNCode, gstRate, in.BoxQty, in.WholesaleRate)
		if err != nil {
			return err
		}
		ladder := units.Legacy(in.BoxQty)
		rateUnit := ladder.Units[0].Name
		if strings.TrimSpace(in.BaseUnit) != "" {
			ladder = units.New(in.BaseUnit, in.Units...)
			rateUnit = ladder.Units[0].Name
		}
		if u, ok := ladder.Find(in.RateUnit); ok {
			rateUnit = u.Name
		}
		if err := saveItemLadder(r.Context(), tx, claims.CompanyID, id, ladder, rateUnit, ""); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE stock_items SET mrp = $2, cost_rate = $3, barcode = NULLIF($4,''), brand = NULLIF($5,''), reorder_level = $6
			WHERE id = $1
		`, id, in.MRP, in.CostRate, derefStr(in.Barcode), derefStr(in.Brand), in.ReorderLevel); err != nil {
			return err
		}
		if in.OpeningBoxes > 0 {
			_, err = tx.Exec(r.Context(), `
				INSERT INTO stock_batches (company_id, item_id, godown_name, batch_code, available_boxes)
				VALUES ($1,$2,$3,$4,$5)
			`, claims.CompanyID, id, in.GodownName, "BCH-OPEN-"+strings.ToUpper(uuid.NewString()[:4]), in.OpeningBoxes)
			if err != nil {
				return err
			}
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "ITEM_CREATED", "STOCK_ITEM", id, map[string]any{"sku": in.SKU})
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	if existingID != "" {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":       "an item with this name already exists",
			"existing_id": existingID,
		})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "sku": in.SKU, "name": in.Name, "tally_status": tallyPending})
}

func (s *Server) handleListBatches(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type batchDTO struct {
		ID             string  `json:"id"`
		ItemID         string  `json:"item_id"`
		SKU            string  `json:"sku"`
		ItemName       string  `json:"item_name"`
		GodownName     string  `json:"godown_name"`
		BatchCode      string  `json:"batch_code"`
		ExpiryDate     string  `json:"expiry_date"`
		AvailableBoxes float64 `json:"available_boxes"`
		ReservedBoxes  float64 `json:"reserved_boxes"`
	}
	var out []batchDTO
	var fromTally []map[string]any
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var err error
		if fromTally, err = tallyStockList(r.Context(), tx); err != nil || len(fromTally) > 0 {
			return err
		}
		rows, err := tx.Query(r.Context(), `
			SELECT sb.id::text, sb.item_id::text, si.sku, si.name, sb.godown_name, sb.batch_code,
			       COALESCE(sb.expiry_date::text, ''), sb.available_boxes, sb.reserved_boxes
			FROM stock_batches sb
			JOIN stock_items si ON si.id = sb.item_id
			WHERE sb.company_id = $1
			ORDER BY sb.expiry_date ASC NULLS LAST
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var b batchDTO
			if err := rows.Scan(&b.ID, &b.ItemID, &b.SKU, &b.ItemName, &b.GodownName, &b.BatchCode, &b.ExpiryDate, &b.AvailableBoxes, &b.ReservedBoxes); err != nil {
				return err
			}
			out = append(out, b)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if len(fromTally) > 0 {
		writeJSON(w, http.StatusOK, map[string]any{"items": fromTally})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleListAliases(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type aliasDTO struct {
		ID              string  `json:"id"`
		EntityType      string  `json:"entity_type"`
		CanonicalCode   string  `json:"canonical_code"`
		AliasName       string  `json:"alias_name"`
		SourceSystem    string  `json:"source_system"`
		ConfidenceScore float64 `json:"confidence_score"`
	}
	var out []aliasDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT id::text, entity_type, canonical_code, alias_name, source_system, confidence_score
			FROM master_aliases
			WHERE master_aliases.company_id = $1
			ORDER BY entity_type, alias_name
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a aliasDTO
			if err := rows.Scan(&a.ID, &a.EntityType, &a.CanonicalCode, &a.AliasName, &a.SourceSystem, &a.ConfidenceScore); err != nil {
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

func (s *Server) handleCreateAlias(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		EntityType      string  `json:"entity_type"`
		CanonicalCode   string  `json:"canonical_code"`
		AliasName       string  `json:"alias_name"`
		SourceSystem    string  `json:"source_system"`
		ConfidenceScore float64 `json:"confidence_score"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.CanonicalCode == "" || in.AliasName == "" {
		writeError(w, http.StatusBadRequest, "entity_type, canonical_code, and alias_name required")
		return
	}
	if in.SourceSystem == "" {
		in.SourceSystem = "SYNC_DOCTOR"
	}
	if in.ConfidenceScore <= 0 {
		in.ConfidenceScore = 1.0
	}
	id := uuid.NewString()
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			INSERT INTO master_aliases (id, company_id, entity_type, canonical_code, alias_name, source_system, confidence_score)
			VALUES ($1,$2,$3,$4,$5,$6,$7)
			ON CONFLICT (company_id, entity_type, alias_name)
			DO UPDATE SET canonical_code = EXCLUDED.canonical_code, confidence_score = EXCLUDED.confidence_score
		`, id, claims.CompanyID, in.EntityType, in.CanonicalCode, in.AliasName, in.SourceSystem, in.ConfidenceScore)
		return err
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "canonical_code": in.CanonicalCode, "alias_name": in.AliasName})
}

func (s *Server) handleCreateOrder(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		AppSyncTxnID string   `json:"app_sync_txn_id"`
		PartyID      string   `json:"party_id"`
		VoucherDate  string   `json:"voucher_date"`
		OriginMode   string   `json:"origin_mode"`
		SourcePrompt string   `json:"source_prompt"`
		RepLat       *float64 `json:"rep_lat"`
		RepLng       *float64 `json:"rep_lng"`
		Lines        []struct {
			SKU      string `json:"sku"`
			Boxes    int    `json:"boxes"`
			LoosePcs int    `json:"loose_pcs"`
			// Quantities in any of the item's units, e.g. [{"unit":"Case","qty":2},{"unit":"Box","qty":3}].
			// When present they replace boxes/loose_pcs.
			Quantities []units.Qty `json:"quantities,omitempty"`
			// Extra discount the rep gives on this line, after the price list (item 30).
			DiscountPct float64 `json:"discount_pct,omitempty"`
			// Line fields (036): field id -> value. Sent (even empty) by apps that show them.
			Fields map[string]string `json:"fields,omitempty"`
		} `json:"lines"`
		// Optional (027). omitempty keeps the replay fingerprint of older clients unchanged.
		DeliveryDate string `json:"delivery_date,omitempty"`
		DeliveryNote string `json:"delivery_note,omitempty"`
		CustomerPO   string `json:"customer_po,omitempty"`
		// Order fields (031): field id -> value.
		Fields map[string]string `json:"fields,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	in.DeliveryNote, in.CustomerPO = clip(in.DeliveryNote, 300), clip(in.CustomerPO, 40)
	{
		d, err := cleanDate("delivery date", in.DeliveryDate)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		in.DeliveryDate = d
	}
	if in.AppSyncTxnID == "" {
		in.AppSyncTxnID = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	if in.AppSyncTxnID == "" {
		in.AppSyncTxnID = "txn-" + uuid.NewString()
	}
	if in.PartyID == "" || len(in.Lines) == 0 {
		writeError(w, http.StatusBadRequest, "party_id and at least one line are required")
		return
	}
	if in.VoucherDate == "" {
		in.VoucherDate = time.Now().UTC().Format("2006-01-02")
	}
	if in.OriginMode == "" {
		in.OriginMode = "MANUAL"
	}
	if in.DeliveryDate != "" && in.DeliveryDate < in.VoucherDate {
		writeError(w, http.StatusBadRequest, "delivery date cannot be before the order date")
		return
	}

	reqHash := requestFingerprint(in)
	var resp map[string]any
	var httpStatus int
	var err error
	// Two copies of the same request can race past the replay check; the loser hits
	// the unique (company_id, app_sync_txn_id) constraint and is retried once, which
	// then takes the replay path.
	for attempt := 0; attempt < 2; attempt++ {
		httpStatus = http.StatusCreated
		err = s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			// Idempotent replay check
			var existingID, existingNum, existingState, existingSync string
			var existingNet float64
			var existingHash *string
			if err := tx.QueryRow(r.Context(), `
			SELECT id::text, voucher_number, workflow_state, sync_status, net_amount, request_hash
			FROM vouchers WHERE company_id = $1 AND app_sync_txn_id = $2
		`, claims.CompanyID, in.AppSyncTxnID).Scan(&existingID, &existingNum, &existingState, &existingSync, &existingNet, &existingHash); err == nil {
				if existingHash != nil && *existingHash != reqHash {
					httpStatus = http.StatusConflict
					return errIdempotencyMismatch
				}
				httpStatus = http.StatusOK
				resp = map[string]any{
					"voucher_id":        existingID,
					"app_sync_txn_id":   in.AppSyncTxnID,
					"voucher_number":    existingNum,
					"workflow_state":    existingState,
					"sync_status":       existingSync,
					"net_amount":        existingNet,
					"idempotent_replay": true,
				}
				return nil
			}

			companyStateCode, err := s.ensureWritableCompany(r, tx, claims.CompanyID)
			if err != nil {
				httpStatus = http.StatusForbidden
				return err
			}

			var policyRadius int = 150
			var enforceGeo bool = true
			var maxRepDiscount, minOrderValue float64
			_ = tx.QueryRow(r.Context(), `
			SELECT geofence_radius_m, enforce_geofence_block, max_rep_discount_pct::float8, min_order_value::float8
			FROM company_policies WHERE company_id = $1
		`, claims.CompanyID).Scan(&policyRadius, &enforceGeo, &maxRepDiscount, &minOrderValue)

			var partyStateCode, priceList, ownerGroup string
			var creditLimit, openDue float64
			var shopLat, shopLng *float64
			var partyRadius int
			var creditHold bool
			if err := tx.QueryRow(r.Context(), `
			SELECT state_code, credit_limit, open_due, geo_lat, geo_lng, geo_radius_m, COALESCE(price_list,''),
			       credit_hold, COALESCE(owner_group,'')
			FROM parties WHERE id = $1
		`, in.PartyID).Scan(&partyStateCode, &creditLimit, &openDue, &shopLat, &shopLng, &partyRadius, &priceList, &creditHold, &ownerGroup); err != nil {
				httpStatus = http.StatusBadRequest
				return fmt.Errorf("party not found")
			}
			if partyRadius > 0 {
				policyRadius = partyRadius
			}

			reasonCodes := []string{rules.ReasonDeterministicGST}
			if in.RepLat != nil && in.RepLng != nil && shopLat != nil && shopLng != nil {
				geo := rules.CheckGeofence(*in.RepLat, *in.RepLng, *shopLat, *shopLng, policyRadius)
				reasonCodes = append(reasonCodes, geo.Reason)
				if !geo.Allowed && enforceGeo {
					_, _ = tx.Exec(r.Context(), `
					INSERT INTO visit_logs (company_id, user_id, party_id, geo_lat, geo_lng, distance_m, geofence_passed, outcome, notes)
					VALUES ($1,$2,$3,$4,$5,$6,FALSE,'GEOFENCE_BLOCKED','Order blocked outside perimeter')
				`, claims.CompanyID, claims.UserID, in.PartyID, *in.RepLat, *in.RepLng, geo.DistanceM)
					httpStatus = http.StatusUnprocessableEntity
					return fmt.Errorf("outside shop perimeter (%dm > %dm): %s", geo.DistanceM, policyRadius, geo.Reason)
				}
			}

			fieldValues, heldBy, err := orderFieldValues(r.Context(), tx, claims.Role, in.Fields)
			if err != nil {
				if st := orderFieldError(err); st != 0 {
					httpStatus = st
				}
				return err
			}
			voucherID := uuid.NewString()
			voucherNum, err := db.NextVoucherNumber(r.Context(), tx, claims.CompanyID, "SO", time.Now())
			if err != nil {
				return err
			}

			// Totals are summed in integer paise so they match Tally to the paisa.
			var grossPaise, taxPaise, netPaise money.Paise
			type preparedLine struct {
				ItemID      string
				BatchID     *string
				Boxes       int
				LoosePcs    int
				FreeBoxes   int
				UnitRate    float64
				GSTRate     float64
				GST         rules.GSTBreakdown
				Hint        string
				QtyBase     float64
				FreeQtyBase float64
				QtyEntered  []byte
				RateUnit    string
				PriceList   string
				DiscountPct float64
				RepDiscount float64
				Fields      []byte
			}
			var prepLines []preparedLine
			discountFlag, allCosted := false, true
			var costPaise, costedPaise money.Paise
			unitAliases, err := loadUnitAliases(r.Context(), tx, claims.CompanyID)
			if err != nil {
				return err
			}

			for _, ln := range in.Lines {
				lineValues, lineHeld, err := checkFieldValues(r.Context(), tx, claims.Role, "LINE", ln.Fields, ln.Fields != nil)
				if err != nil {
					if st := orderFieldError(err); st != 0 {
						httpStatus = st
					}
					return err
				}
				for _, h := range lineHeld {
					if !slices.Contains(heldBy, h) {
						heldBy = append(heldBy, h)
					}
				}
				var itemID string
				var rate, gstRate float64
				var boxQty int
				if err := tx.QueryRow(r.Context(), `
				SELECT id::text, wholesale_rate, gst_rate, box_qty FROM stock_items WHERE sku = $1
			`, ln.SKU).Scan(&itemID, &rate, &gstRate, &boxQty); err != nil {
					httpStatus = http.StatusBadRequest
					return fmt.Errorf("unknown sku %s", ln.SKU)
				}
				if boxQty <= 0 {
					boxQty = 12
				}
				uinfo, err := loadItemUnits(r.Context(), tx, itemID)
				if err != nil {
					return err
				}
				// The customer's price list, when the item is on it, sets the rate and discount.
				price := priceFor(r.Context(), tx, priceList, itemID, rate)
				rate = price.Rate
				// "Box" below means the item's rate unit (box_qty base units), which is
				// what schemes and batch stock are counted in.
				boxFactor := float64(boxQty)
				if ru, ok := uinfo.Ladder.Find(uinfo.RateUnit); ok {
					boxFactor = ru.Factor
				}
				var qtyBase float64
				var taxable money.Paise
				var entered []units.Qty
				for _, q := range ln.Quantities {
					// Accept trade words ("peti", "dabba") as well as the unit's own name.
					if name := uinfo.Ladder.Resolve(q.Unit, unitAliases); name != "" {
						q.Unit = name
					}
					entered = append(entered, q)
				}
				if len(entered) > 0 {
					qtyBase, err = uinfo.Ladder.ToBase(entered)
					if err == nil {
						taxable, err = uinfo.Ladder.LinePrice(money.FromRupees(rate), uinfo.RateUnit, qtyBase)
					}
					if err != nil {
						httpStatus = http.StatusBadRequest
						return fmt.Errorf("%s: %v", ln.SKU, err)
					}
				} else {
					if ln.Boxes < 0 || ln.LoosePcs < 0 {
						httpStatus = http.StatusBadRequest
						return fmt.Errorf("%s: negative quantity", ln.SKU)
					}
					qtyBase = float64(ln.Boxes*boxQty + ln.LoosePcs)
					taxable = money.LineAmount(money.FromRupees(rate), ln.Boxes, ln.LoosePcs, boxQty)
					entered = []units.Qty{{Unit: uinfo.RateUnit, Qty: float64(ln.Boxes)}}
					if ln.LoosePcs > 0 {
						entered = append(entered, units.Qty{Unit: uinfo.Ladder.Base, Qty: float64(ln.LoosePcs)})
					}
				}
				if qtyBase <= 0 {
					httpStatus = http.StatusBadRequest
					return fmt.Errorf("%s: quantity must be more than zero", ln.SKU)
				}
				taxable = applyDiscount(taxable, price.DiscountPct)
				if ln.DiscountPct < 0 || ln.DiscountPct >= 100 {
					httpStatus = http.StatusBadRequest
					return fmt.Errorf("%s: discount must be between 0 and 100%%", ln.SKU)
				}
				if ln.DiscountPct > 0 {
					taxable = applyDiscount(taxable, ln.DiscountPct)
					if ln.DiscountPct > maxRepDiscount {
						discountFlag = true // item 30: above the rep's limit, a manager approves
					}
				}
				var costRate *float64
				_ = tx.QueryRow(r.Context(), `SELECT cost_rate::float8 FROM stock_items WHERE id = $1`, itemID).Scan(&costRate)
				if costRate != nil && *costRate > 0 {
					costPaise += money.FromRupees(*costRate * qtyBase / boxFactor)
					costedPaise += taxable
				} else {
					allCosted = false
				}
				// Legacy columns, kept filled for older screens and reports.
				lineBoxes := int(math.Floor(qtyBase/boxFactor + 1e-9))
				lineLoose := int(math.Round(qtyBase - float64(lineBoxes)*boxFactor))
				equivBoxes := qtyBase / boxFactor
				gst := rules.ComputeGSTPaise(companyStateCode, partyStateCode, taxable, gstRate)

				// Schemes
				var slabs []rules.SchemeSlab
				sRows, err := tx.Query(r.Context(), `
				SELECT scheme_code, min_boxes, free_boxes, discount_pct
				FROM scheme_slabs WHERE item_id = $1 AND is_active = TRUE
				  AND (price_list IS NULL OR price_list = NULLIF($2,''))
			`, itemID, priceList)
				if err == nil {
					for sRows.Next() {
						var sc rules.SchemeSlab
						if scanErr := sRows.Scan(&sc.Code, &sc.MinBoxes, &sc.FreeBoxes, &sc.DiscountPct); scanErr == nil {
							slabs = append(slabs, sc)
						}
					}
					sRows.Close()
				}
				sch := rules.EvaluateScheme(lineBoxes, slabs)
				reasonCodes = append(reasonCodes, sch.ReasonCodes...)

				// FEFO batch reservation
				var batches []rules.BatchStock
				bRows, err := tx.Query(r.Context(), `
				SELECT id::text, batch_code, available_boxes, reserved_boxes
				FROM stock_batches WHERE item_id = $1
				ORDER BY expiry_date ASC NULLS LAST
			`, itemID)
				if err == nil {
					for bRows.Next() {
						var bs rules.BatchStock
						if scanErr := bRows.Scan(&bs.BatchID, &bs.BatchCode, &bs.AvailableBoxes, &bs.ReservedBoxes); scanErr == nil {
							batches = append(batches, bs)
						}
					}
					bRows.Close()
				}
				var firstBatchID *string
				var avail *float64
				_ = tx.QueryRow(r.Context(), `SELECT item_available($1)::float8`, itemID).Scan(&avail)
				if avail != nil { // Tally's stock decides
					if *avail < qtyBase {
						reasonCodes = append(reasonCodes, rules.ReasonInsufficientStock)
					}
				} else if len(batches) > 0 {
					allocs, ok := rules.AllocateFEFO(equivBoxes, batches)
					if ok && len(allocs) > 0 {
						firstBatchID = &allocs[0].BatchID
						for _, al := range allocs {
							_, _ = tx.Exec(r.Context(), `
							UPDATE stock_batches SET reserved_boxes = reserved_boxes + $2 WHERE id = $1
						`, al.BatchID, al.Boxes)
						}
						reasonCodes = append(reasonCodes, rules.ReasonFEFOAllocated)
					} else {
						reasonCodes = append(reasonCodes, rules.ReasonInsufficientStock)
					}
				}

				grossPaise += gst.TaxablePaise
				taxPaise += gst.TaxPaise
				netPaise += gst.GrossPaise
				prepLines = append(prepLines, preparedLine{
					ItemID:      itemID,
					BatchID:     firstBatchID,
					Boxes:       lineBoxes,
					LoosePcs:    lineLoose,
					FreeBoxes:   sch.FreeBoxes,
					UnitRate:    rate,
					GSTRate:     gstRate,
					GST:         gst,
					Hint:        sch.Hint,
					QtyBase:     qtyBase,
					FreeQtyBase: float64(sch.FreeBoxes) * boxFactor,
					QtyEntered:  mustJSON(entered),
					RateUnit:    uinfo.RateUnit,
					PriceList:   price.PriceList,
					Fields:      lineValues,
					DiscountPct: price.DiscountPct,
					RepDiscount: ln.DiscountPct,
				})
			}

			totalGross, totalTax, totalNet := grossPaise.Rupees(), taxPaise.Rupees(), netPaise.Rupees()
			// Item 32: minimum order value.
			if minOrderValue > 0 && totalNet < minOrderValue {
				httpStatus = http.StatusUnprocessableEntity
				return fmt.Errorf("minimum order is %s; this order is %s", inr(minOrderValue), inr(totalNet))
			}
			// Item 37: shops with the same owner share one credit limit.
			if ownerGroup != "" {
				_ = tx.QueryRow(r.Context(), `
				SELECT COALESCE(SUM(credit_limit),0)::float8, COALESCE(SUM(open_due),0)::float8 FROM parties WHERE owner_group = $1
			`, ownerGroup).Scan(&creditLimit, &openDue)
			}
			needApproval, creditReason := rules.EvaluateCreditGate(creditLimit, openDue, totalNet)
			reasonCodes = append(reasonCodes, creditReason)
			if creditHold {
				needApproval = true
				reasonCodes = append(reasonCodes, "CREDIT_HOLD")
			}
			if discountFlag {
				needApproval = true
				reasonCodes = append(reasonCodes, "DISCOUNT_ABOVE_LIMIT")
			}
			if len(heldBy) > 0 {
				needApproval = true
				reasonCodes = append(reasonCodes, "ORDER_FIELD_RULE")
			}
			marginPct := -1.0
			if allCosted && costedPaise > 0 {
				marginPct = float64(costedPaise-costPaise) / float64(costedPaise) * 100
			}
			workflowState := "COMMITTED"
			syncStatus := "QUEUED_OUTBOX"
			if needApproval {
				workflowState = "PENDING_APPROVAL"
				syncStatus = "LOCAL_ONLY"
			}

			rcJSON, _ := json.Marshal(reasonCodes)
			_, err = tx.Exec(r.Context(), `
			INSERT INTO vouchers (
				id, company_id, app_sync_txn_id, voucher_type, voucher_number, voucher_date, party_id,
				workflow_state, sync_status, origin_mode, rule_reason_codes,
				gross_amount, tax_amount, net_amount, created_by, source_prompt, request_hash, credited_user_id,
				delivery_date, delivery_note, customer_po, extra_fields
			) VALUES ($1,$2,$3,'SALES_ORDER',$4,$5::date,$6,$7,$8,$9,$10::jsonb,$11,$12,$13,$14,NULLIF($15,''),$16,$17,
				NULLIF($18,'')::date, NULLIF($19,''), NULLIF($20,''), $21::jsonb)
		`, voucherID, claims.CompanyID, in.AppSyncTxnID, voucherNum, in.VoucherDate, in.PartyID,
				workflowState, syncStatus, in.OriginMode, string(rcJSON),
				totalGross, totalTax, totalNet, claims.UserID, in.SourcePrompt, reqHash,
				creditedRep(r.Context(), tx, claims.UserID, in.PartyID, time.Now()),
				in.DeliveryDate, in.DeliveryNote, in.CustomerPO, string(fieldValues))
			if err != nil {
				return err
			}

			for i, pl := range prepLines {
				_, err = tx.Exec(r.Context(), `
				INSERT INTO voucher_lines (
					company_id, voucher_id, line_no, item_id, batch_id, boxes, loose_pcs, free_boxes,
					unit_rate, gst_rate, cgst_amount, sgst_amount, igst_amount, scheme_hint, line_total,
					qty_base, free_qty_base, qty_entered, rate_unit, price_list, discount_pct, rep_discount_pct, extra_fields
				) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18::jsonb,$19,NULLIF($20,''),$21,$22,$23::jsonb)
			`, claims.CompanyID, voucherID, i+1, pl.ItemID, pl.BatchID, pl.Boxes, pl.LoosePcs, pl.FreeBoxes,
					pl.UnitRate, pl.GSTRate, pl.GST.CGST, pl.GST.SGST, pl.GST.IGST, pl.Hint, pl.GST.GrossTotal,
					pl.QtyBase, pl.FreeQtyBase, string(pl.QtyEntered), pl.RateUnit, pl.PriceList, pl.DiscountPct, pl.RepDiscount, string(pl.Fields))
				if err != nil {
					return err
				}
			}

			// Measurement (item 18): what was ordered against today's suggestions.
			ordered := map[string]float64{}
			for _, pl := range prepLines {
				ordered[pl.ItemID] += pl.QtyBase
			}
			if err := recordOrderedAgainstSuggestions(r.Context(), tx, in.PartyID, voucherID, ordered); err != nil {
				return err
			}

			_, _ = tx.Exec(r.Context(), `
			UPDATE parties SET last_order_at = NOW(), days_since_order = 0 WHERE id = $1
		`, in.PartyID)

			if err := db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "ORDER_CREATED", "VOUCHER", voucherID, map[string]any{
				"voucher_number": voucherNum,
				"workflow_state": workflowState,
				"net_amount":     totalNet,
				"reason_codes":   reasonCodes,
			}); err != nil {
				return err
			}

			resp = map[string]any{
				"voucher_id":        voucherID,
				"app_sync_txn_id":   in.AppSyncTxnID,
				"voucher_number":    voucherNum,
				"workflow_state":    workflowState,
				"sync_status":       syncStatus,
				"gross_amount":      totalGross,
				"tax_amount":        totalTax,
				"net_amount":        totalNet,
				"reason_codes":      reasonCodes,
				"margin_pct":        marginPct, // -1 when an item has no cost price
				"idempotent_replay": false,
			}
			return nil
		})
		if isUniqueViolation(err) && attempt == 0 {
			continue
		}
		break
	}
	if err != nil {
		if httpStatus < 400 {
			httpStatus = http.StatusInternalServerError
		}
		s.clientError(w, r, httpStatus, err)
		return
	}
	writeJSON(w, httpStatus, resp)
}

// voucherPrefixes maps voucher types to their numbering prefix.
var voucherPrefixes = map[string]string{"SALES_ORDER": "SO", "SALES_INVOICE": "SI", "RECEIPT": "RCT"}

func (s *Server) handleApproveVoucher(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "SALES_MGR" && claims.Role != "ADMIN" && claims.Role != "ACCOUNTANT" {
		writeError(w, http.StatusForbidden, "manager, accountant, or admin role required")
		return
	}
	voucherID := r.PathValue("id")
	var finalNumber string
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var number, vType, createdBy string
		var partyID *string
		if err := tx.QueryRow(r.Context(), `
			SELECT voucher_number, voucher_type, party_id::text, COALESCE(created_by::text, '') FROM vouchers
			WHERE id::text = $1 AND workflow_state IN ('DRAFT', 'PENDING_APPROVAL')
			FOR UPDATE
		`, voucherID).Scan(&number, &vType, &partyID, &createdBy); err != nil {
			return fmt.Errorf("voucher not found or not awaiting approval")
		}
		if err := checkDecider(r.Context(), tx, claims, createdBy); err != nil {
			return err
		}
		// A committed order goes to Tally, which needs a customer ledger.
		if partyID == nil || *partyID == "" {
			return fmt.Errorf("choose a customer for this order before approving it")
		}
		finalNumber = number
		// Drafts carry a temporary DRAFT/... number; give them a real sequential one now.
		if strings.HasPrefix(number, "DRAFT/") {
			prefix := voucherPrefixes[vType]
			if prefix == "" {
				prefix = "VCH"
			}
			n, err := db.NextVoucherNumber(r.Context(), tx, claims.CompanyID, prefix, time.Now())
			if err != nil {
				return err
			}
			finalNumber = n
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE vouchers
			SET workflow_state = 'COMMITTED', sync_status = 'QUEUED_OUTBOX', voucher_number = $3,
			    approved_by = $2, approved_at = NOW(), updated_at = NOW()
			WHERE id::text = $1
		`, voucherID, claims.UserID, finalNumber); err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "VOUCHER_APPROVED", "VOUCHER", voucherID,
			map[string]any{"status": "COMMITTED", "draft_number": number, "voucher_number": finalNumber})
	})
	if err != nil {
		s.clientError(w, r, decideStatus(err, http.StatusBadRequest), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"voucher_id": voucherID, "voucher_number": finalNumber, "workflow_state": "COMMITTED", "sync_status": "QUEUED_OUTBOX"})
}

func (s *Server) handleHoldVoucher(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "SALES_MGR" && claims.Role != "ADMIN" && claims.Role != "ACCOUNTANT" {
		writeError(w, http.StatusForbidden, "manager, accountant, or admin role required")
		return
	}
	voucherID := r.PathValue("id")
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		// Only orders still waiting for a decision can be held; committed ones are on their way to Tally.
		var createdBy string
		if err := tx.QueryRow(r.Context(), `
			SELECT COALESCE(created_by::text, '') FROM vouchers
			WHERE id::text = $1 AND workflow_state IN ('DRAFT', 'PENDING_APPROVAL') FOR UPDATE
		`, voucherID).Scan(&createdBy); err != nil {
			return fmt.Errorf("voucher not found or not awaiting approval")
		}
		if err := checkDecider(r.Context(), tx, claims, createdBy); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE vouchers SET workflow_state = 'QUARANTINED', updated_at = NOW() WHERE id::text = $1
		`, voucherID); err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "VOUCHER_HELD", "VOUCHER", voucherID, map[string]any{"status": "QUARANTINED"})
	})
	if err != nil {
		s.clientError(w, r, decideStatus(err, http.StatusBadRequest), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"voucher_id": voucherID, "workflow_state": "QUARANTINED"})
}

func (s *Server) handleCreateReceipt(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		AppSyncTxnID string  `json:"app_sync_txn_id"`
		PartyID      string  `json:"party_id"`
		Amount       float64 `json:"amount"`
		PaymentMode  string  `json:"payment_mode"`
		AgstRef      string  `json:"agst_ref_number"`
		InvoiceID    string  `json:"invoice_voucher_id"`
		// Optional (027): cheque details, or the UPI/NEFT reference.
		InstrumentNo   string `json:"instrument_no"`
		InstrumentDate string `json:"instrument_date"`
		BankName       string `json:"bank_name"`
		PaymentRef     string `json:"payment_ref"`
		// Payment fields (036): field id -> value. Sent (even empty) by apps that show them.
		Fields map[string]string `json:"fields,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.PartyID == "" || in.Amount <= 0 {
		writeError(w, http.StatusBadRequest, "party_id and positive amount required")
		return
	}
	in.PaymentMode = strings.ToUpper(strings.TrimSpace(in.PaymentMode))
	in.InstrumentNo, in.BankName, in.PaymentRef = clip(in.InstrumentNo, 20), clip(in.BankName, 60), clip(in.PaymentRef, 40)
	{
		d, err := cleanDate("cheque date", in.InstrumentDate)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		in.InstrumentDate = d
	}
	if in.PaymentMode == "CHEQUE" && in.InstrumentNo == "" {
		writeError(w, http.StatusBadRequest, "cheque number is required for a cheque payment")
		return
	}
	if in.AppSyncTxnID == "" {
		in.AppSyncTxnID = "rcpt-" + uuid.NewString()
	}
	if in.PaymentMode == "" {
		in.PaymentMode = "UPI"
	}
	if in.AgstRef == "" {
		in.AgstRef = "ON_ACCOUNT"
	}
	voucherID := uuid.NewString()
	var voucherNum string
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if _, err := s.ensureWritableCompany(r, tx, claims.CompanyID); err != nil {
			return err
		}
		var err error
		values, _, err := checkFieldValues(r.Context(), tx, claims.Role, "PAYMENT", in.Fields, in.Fields != nil)
		if err != nil {
			return err
		}
		if voucherNum, err = db.NextVoucherNumber(r.Context(), tx, claims.CompanyID, "RCT", time.Now()); err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `
			INSERT INTO vouchers (id, company_id, app_sync_txn_id, voucher_type, voucher_number, voucher_date, party_id, workflow_state, sync_status, origin_mode, net_amount, created_by,
			                      instrument_no, instrument_date, bank_name, payment_ref, extra_fields)
			VALUES ($1,$2,$3,'RECEIPT',$4,CURRENT_DATE,$5,'COMMITTED','QUEUED_OUTBOX','MANUAL',$6,$7,
			        NULLIF($8,''), NULLIF($9,'')::date, NULLIF($10,''), NULLIF($11,''), $12::jsonb)
		`, voucherID, claims.CompanyID, in.AppSyncTxnID, voucherNum, in.PartyID, in.Amount, claims.UserID,
			in.InstrumentNo, in.InstrumentDate, in.BankName, in.PaymentRef, string(values))
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `
			INSERT INTO receipt_allocations (company_id, receipt_voucher_id, invoice_voucher_id, agst_ref_number, allocated_amount, payment_mode)
			VALUES ($1,$2,NULLIF($3,'')::uuid,$4,$5,$6)
		`, claims.CompanyID, voucherID, in.InvoiceID, in.AgstRef, in.Amount, in.PaymentMode)
		if err != nil {
			return err
		}
		_, _ = tx.Exec(r.Context(), `
			UPDATE parties SET open_due = GREATEST(0, open_due - $2) WHERE id = $1
		`, in.PartyID, in.Amount)
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "RECEIPT_POSTED", "VOUCHER", voucherID, map[string]any{
			"agst_ref": in.AgstRef,
			"amount":   in.Amount,
		})
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"voucher_id": voucherID, "voucher_number": voucherNum, "sync_status": "QUEUED_OUTBOX"})
}

func (s *Server) handleLogVisit(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		PartyID        string  `json:"party_id"`
		GeoLat         float64 `json:"geo_lat"`
		GeoLng         float64 `json:"geo_lng"`
		Outcome        string  `json:"outcome"`
		PhotoObjectKey string  `json:"photo_object_key"`
		Notes          string  `json:"notes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.PartyID == "" || in.Outcome == "" {
		writeError(w, http.StatusBadRequest, "party_id and outcome required")
		return
	}
	var visitID string
	var distM int
	var passed bool
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var reqPhoto bool = true
		var radius int = 150
		_ = tx.QueryRow(r.Context(), `
			SELECT geofence_radius_m, require_shop_closed_photo FROM company_policies WHERE company_id = $1
		`, claims.CompanyID).Scan(&radius, &reqPhoto)

		if in.Outcome == "SHOP_CLOSED" && reqPhoto && strings.TrimSpace(in.PhotoObjectKey) == "" {
			return fmt.Errorf("%s: Shop Closed requires location photo proof", rules.ReasonShopClosedPhotoReq)
		}

		var sLat, sLng *float64
		var pRadius int
		if err := tx.QueryRow(r.Context(), `SELECT geo_lat, geo_lng, geo_radius_m FROM parties WHERE id = $1`, in.PartyID).Scan(&sLat, &sLng, &pRadius); err != nil {
			return fmt.Errorf("party not found")
		}
		if pRadius > 0 {
			radius = pRadius
		}
		passed = true
		if sLat != nil && sLng != nil {
			geo := rules.CheckGeofence(in.GeoLat, in.GeoLng, *sLat, *sLng, radius)
			distM = geo.DistanceM
			passed = geo.Allowed
		}
		visitID = uuid.NewString()
		_, err := tx.Exec(r.Context(), `
			INSERT INTO visit_logs (id, company_id, user_id, party_id, geo_lat, geo_lng, distance_m, geofence_passed, outcome, photo_object_key, notes)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,''),NULLIF($11,''))
		`, visitID, claims.CompanyID, claims.UserID, in.PartyID, in.GeoLat, in.GeoLng, distM, passed, in.Outcome, in.PhotoObjectKey, in.Notes)
		return err
	})
	if err != nil {
		s.clientError(w, r, http.StatusUnprocessableEntity, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"visit_id": visitID, "distance_m": distM, "geofence_passed": passed})
}

func (s *Server) handleDeliveryPOD(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		AppSyncTxnID    string  `json:"app_sync_txn_id"`
		VoucherID       string  `json:"voucher_id"`
		CratesDelivered int     `json:"crates_delivered"`
		CratesReturned  int     `json:"crates_returned"`
		CollectionMode  string  `json:"collection_mode"`
		CollectedAmount float64 `json:"collected_amount"`
		PodPhotoKey     string  `json:"pod_photo_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.VoucherID == "" {
		writeError(w, http.StatusBadRequest, "voucher_id required")
		return
	}
	if in.AppSyncTxnID == "" {
		in.AppSyncTxnID = "pod-" + uuid.NewString()
	}
	if in.CollectionMode == "" {
		in.CollectionMode = "CASH"
	}
	id := uuid.NewString()
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			INSERT INTO delivery_pods (id, company_id, voucher_id, delivery_user_id, crates_delivered, crates_returned, collection_mode, collected_amount, pod_photo_key, app_sync_txn_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,''),$10)
			ON CONFLICT (company_id, app_sync_txn_id) DO NOTHING
		`, id, claims.CompanyID, in.VoucherID, claims.UserID, in.CratesDelivered, in.CratesReturned, in.CollectionMode, in.CollectedAmount, in.PodPhotoKey, in.AppSyncTxnID)
		return err
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"pod_id": id, "app_sync_txn_id": in.AppSyncTxnID})
}

func (s *Server) handleVanEOD(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		AppSyncTxnID      string  `json:"app_sync_txn_id"`
		VanID             string  `json:"van_id"`
		UnsoldReturnBoxes float64 `json:"unsold_return_boxes"`
		CashCollected     float64 `json:"cash_collected"`
		UPISettled        float64 `json:"upi_settled"`
		VarianceRemarks   string  `json:"variance_remarks"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.VanID == "" {
		writeError(w, http.StatusBadRequest, "van_id required")
		return
	}
	if in.AppSyncTxnID == "" {
		in.AppSyncTxnID = "eod-" + uuid.NewString()
	}
	id := uuid.NewString()
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			INSERT INTO van_eod_settlements (id, company_id, van_id, delivery_user_id, settlement_date, unsold_return_boxes, cash_collected, upi_settled, variance_remarks, app_sync_txn_id)
			VALUES ($1,$2,$3,$4,CURRENT_DATE,$5,$6,$7,NULLIF($8,''),$9)
			ON CONFLICT (company_id, app_sync_txn_id) DO NOTHING
		`, id, claims.CompanyID, in.VanID, claims.UserID, in.UnsoldReturnBoxes, in.CashCollected, in.UPISettled, in.VarianceRemarks, in.AppSyncTxnID)
		return err
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"settlement_id": id, "status": "SETTLED"})
}

func (s *Server) handleListExpenses(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type expDTO struct {
		ID            string  `json:"id"`
		UserID        string  `json:"user_id"`
		Category      string  `json:"category"`
		Amount        float64 `json:"amount"`
		Notes         string  `json:"notes"`
		ApprovalState string  `json:"approval_state"`
	}
	var out []expDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT id::text, user_id::text, category, amount, COALESCE(notes,''), approval_state
			FROM field_expenses
			WHERE field_expenses.company_id = $1
			ORDER BY created_at DESC LIMIT 50
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e expDTO
			if err := rows.Scan(&e.ID, &e.UserID, &e.Category, &e.Amount, &e.Notes, &e.ApprovalState); err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateExpense(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		AppSyncTxnID string  `json:"app_sync_txn_id"`
		Category     string  `json:"category"`
		Amount       float64 `json:"amount"`
		DistanceKM   float64 `json:"distance_km"`
		Notes        string  `json:"notes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Amount <= 0 {
		writeError(w, http.StatusBadRequest, "positive amount required")
		return
	}
	if in.AppSyncTxnID == "" {
		in.AppSyncTxnID = "exp-" + uuid.NewString()
	}
	if in.Category == "" {
		in.Category = "PETROL"
	}
	id := uuid.NewString()
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			INSERT INTO field_expenses (id, company_id, user_id, category, amount, distance_km, notes, app_sync_txn_id)
			VALUES ($1,$2,$3,$4,$5,$6,NULLIF($7,''),$8)
			ON CONFLICT (company_id, app_sync_txn_id) DO NOTHING
		`, id, claims.CompanyID, claims.UserID, in.Category, in.Amount, in.DistanceKM, in.Notes, in.AppSyncTxnID)
		return err
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"expense_id": id, "approval_state": "PENDING_APPROVAL"})
}

func (s *Server) handleReviewExpense(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "SALES_MGR" && claims.Role != "ADMIN" && claims.Role != "ACCOUNTANT" {
		writeError(w, http.StatusForbidden, "manager or admin role required")
		return
	}
	expID := r.PathValue("id")
	var in struct {
		Action string `json:"action"` // APPROVED | HOLD | REJECTED
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Action != "APPROVED" && in.Action != "HOLD" && in.Action != "REJECTED" {
		writeError(w, http.StatusBadRequest, "action must be APPROVED, HOLD, or REJECTED")
		return
	}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var owner string
		if err := tx.QueryRow(r.Context(), `SELECT user_id::text FROM field_expenses WHERE id::text = $1`, expID).Scan(&owner); err != nil {
			return fmt.Errorf("expense claim not found")
		}
		if err := checkDecider(r.Context(), tx, claims, owner); err != nil {
			return err
		}
		_, err := tx.Exec(r.Context(), `
			UPDATE field_expenses SET approval_state = $2, reviewed_by = $3, reviewed_at = NOW() WHERE id = $1
		`, expID, in.Action, claims.UserID)
		return err
	})
	if err != nil {
		s.clientError(w, r, decideStatus(err, http.StatusBadRequest), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"expense_id": expID, "approval_state": in.Action})
}

func (s *Server) handlePresence(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type presenceRow struct {
		UserID       string `json:"user_id"`
		FullName     string `json:"full_name"`
		Role         string `json:"role"`
		SessionState string `json:"session_state"`
		ShiftStatus  string `json:"shift_status"`
		CityArea     string `json:"city_area"`
	}
	var out []presenceRow
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT u.id::text, u.full_name, u.role,
			       COALESCE((SELECT state FROM user_sessions us WHERE us.user_id = u.id ORDER BY logged_in_at DESC LIMIT 1), 'LOGGED_OUT'),
			       COALESCE((SELECT status FROM field_shifts fs WHERE fs.user_id = u.id ORDER BY started_at DESC LIMIT 1), 'SHIFT_ENDED'),
			       COALESCE((SELECT city_name || ' · ' || area_name FROM field_shifts fs WHERE fs.user_id = u.id ORDER BY started_at DESC LIMIT 1), '')
			FROM users u WHERE u.company_id = $1 AND u.status = 'ACTIVE' ORDER BY u.full_name
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p presenceRow
			if err := rows.Scan(&p.UserID, &p.FullName, &p.Role, &p.SessionState, &p.ShiftStatus, &p.CityArea); err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleOptimizeRoute(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		CityName  string `json:"city_name"`
		Objective string `json:"objective"` // RECENCY | HIGH_DUE
	}
	_ = json.NewDecoder(r.Body).Decode(&in)

	type stop struct {
		PartyID        string  `json:"party_id"`
		Name           string  `json:"name"`
		AreaName       string  `json:"area_name"`
		DaysSinceOrder int     `json:"days_since_order"`
		OpenDue        float64 `json:"open_due"`
		PriorityScore  float64 `json:"priority_score"`
	}
	var stops []stop
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT id::text, name, area_name, days_since_order, open_due
			FROM parties WHERE ($1 = '' OR city_name = $1) AND is_active = TRUE
		`, in.CityName)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var st stop
			if err := rows.Scan(&st.PartyID, &st.Name, &st.AreaName, &st.DaysSinceOrder, &st.OpenDue); err != nil {
				return err
			}
			if in.Objective == "HIGH_DUE" {
				st.PriorityScore = st.OpenDue / 1000.0
			} else {
				st.PriorityScore = float64(st.DaysSinceOrder)*10.0 + st.OpenDue/5000.0
			}
			stops = append(stops, st)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	sort.Slice(stops, func(i, j int) bool { return stops[i].PriorityScore > stops[j].PriorityScore })
	writeJSON(w, http.StatusOK, map[string]any{"stops": stops, "objective": in.Objective})
}

func (s *Server) handleAnalyticsSummary(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var orderTotal, receiptTotal, openDueTotal float64
	var openConflicts, unresolvedDLQ, committedCount, draftCount int
	var tallyLastSeen string // when the LAN agent or Tally add-on last called in; "" = never
	var scope dataScope
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var err error
		if scope, err = resolveDataScope(r.Context(), tx, claims); err != nil {
			return err
		}
		// Vouchers are attributed to the user who created them; non-admins only see their scope.
		if err := tx.QueryRow(r.Context(), `
			SELECT
			  COALESCE(SUM(`+netSalesSQL+`) FILTER (WHERE workflow_state = 'COMMITTED'), 0)::float8,
			  COALESCE(SUM(net_amount) FILTER (WHERE voucher_type = 'RECEIPT' AND workflow_state = 'COMMITTED'), 0)::float8,
			  COUNT(*) FILTER (WHERE workflow_state = 'COMMITTED'),
			  COUNT(*) FILTER (WHERE workflow_state IN ('DRAFT','PENDING_APPROVAL'))
			FROM vouchers v
			WHERE ($1::text[] IS NULL OR created_by::text = ANY($1::text[]))
		`, scope.Arg()).Scan(&orderTotal, &receiptTotal, &committedCount, &draftCount); err != nil {
			return err
		}
		// Receivables: whole company for admins; otherwise only customers the caller's scope has billed.
		if err := tx.QueryRow(r.Context(), `
			SELECT COALESCE(SUM(p.open_due), 0)::float8 FROM parties p
			WHERE $1::text[] IS NULL OR EXISTS (
				SELECT 1 FROM vouchers v WHERE v.party_id = p.id AND v.created_by::text = ANY($1::text[]))
		`, scope.Arg()).Scan(&openDueTotal); err != nil {
			return err
		}
		if canManageSync(claims) {
			if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM sync_conflicts WHERE sync_conflicts.company_id = $1 AND resolution_status = 'OPEN'`, claims.CompanyID).Scan(&openConflicts); err != nil {
				return err
			}
			// Anything not yet RESOLVED still needs attention: FAILED_DLQ and RETRY_QUEUED.
			if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM sync_dlq WHERE sync_dlq.company_id = $1 AND status <> 'RESOLVED'`, claims.CompanyID).Scan(&unresolvedDLQ); err != nil {
				return err
			}
			if err := tx.QueryRow(r.Context(), `
				SELECT COALESCE(GREATEST(
					(SELECT max(last_seen_at) FROM agent_credentials WHERE company_id = $1),
					(SELECT max(last_seen_at) FROM tdl_clients WHERE company_id = $1),
					(SELECT max(updated_at) FROM sync_stream_watermarks WHERE company_id = $1)
				)::text, '')
			`, claims.CompanyID).Scan(&tallyLastSeen); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := map[string]any{
		"committed_order_total": orderTotal,
		"receipt_total":         receiptTotal,
		"open_due_total":        openDueTotal,
		"committed_vouchers":    committedCount,
		"draft_or_pending":      draftCount,
		"scope":                 scope.Label(claims),
	}
	// Sync health is only reported to users who can act on it.
	if canManageSync(claims) {
		out["open_conflicts"] = openConflicts
		out["dlq_count"] = unresolvedDLQ
		out["tally_last_seen"] = tallyLastSeen
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAnalyticsPins(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if r.Method == http.MethodPost {
		var in struct {
			Title       string         `json:"title"`
			ChartType   string         `json:"chart_type"`
			QuerySpec   map[string]any `json:"query_spec"`
			SummaryText string         `json:"summary_text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Title == "" {
			writeError(w, http.StatusBadRequest, "title required")
			return
		}
		if in.ChartType == "" {
			in.ChartType = "BAR"
		}
		qs, _ := json.Marshal(in.QuerySpec)
		id := uuid.NewString()
		duplicate := false
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			// Pinning the same card twice keeps one copy instead of stacking duplicates.
			var existing string
			if err := tx.QueryRow(r.Context(), `
				SELECT id::text FROM pinned_analytics_cards
				WHERE user_id = $1 AND title = $2 AND chart_type = $3 AND COALESCE(summary_text,'') = $4
				LIMIT 1
			`, claims.UserID, in.Title, in.ChartType, in.SummaryText).Scan(&existing); err == nil {
				id, duplicate = existing, true
				return nil
			}
			_, err := tx.Exec(r.Context(), `
				INSERT INTO pinned_analytics_cards (id, company_id, user_id, title, chart_type, query_spec, summary_text)
				VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7)
			`, id, claims.CompanyID, claims.UserID, in.Title, in.ChartType, string(qs), in.SummaryText)
			return err
		})
		if err != nil {
			s.clientError(w, r, http.StatusBadRequest, err)
			return
		}
		status := http.StatusCreated
		if duplicate {
			status = http.StatusOK
		}
		writeJSON(w, status, map[string]any{"id": id, "title": in.Title, "already_pinned": duplicate})
		return
	}

	type pinDTO struct {
		ID          string `json:"id"`
		Title       string `json:"title"`
		ChartType   string `json:"chart_type"`
		SummaryText string `json:"summary_text"`
	}
	var out []pinDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT id::text, title, chart_type, COALESCE(summary_text,'') FROM pinned_analytics_cards
			WHERE user_id = $1 ORDER BY sort_order, created_at DESC
		`, claims.UserID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p pinDTO
			if err := rows.Scan(&p.ID, &p.Title, &p.ChartType, &p.SummaryText); err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

var errIdempotencyMismatch = errors.New("this Idempotency-Key was already used for a different request")

// requestFingerprint hashes the decoded request, so key order and whitespace
// differences between retries of the same request do not matter.
func requestFingerprint(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

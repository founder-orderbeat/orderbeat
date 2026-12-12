package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
	"github.com/orderbeat/backend-api/backend/internal/media"
	"github.com/orderbeat/backend-api/backend/internal/units"
)

func (s *Server) handleAuthRefresh(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.RefreshToken == "" {
		writeError(w, http.StatusBadRequest, "refresh_token required")
		return
	}
	res, err := s.Auth.RefreshSession(r.Context(), in.RefreshToken)
	if err != nil {
		s.clientError(w, r, http.StatusUnauthorized, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetVoucherDetail(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	voucherID := r.PathValue("id")
	var detail map[string]any
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var appTxnID, vType, vNum, vDate, wfState, syncSt, originMode, tallyNo string
		var partyID, partyName, sourcePrompt, irnStatus, irnHash string
		var partyCode, partyGSTIN, partyCity, partyArea, partyPhone string
		var partyAddr1, partyAddr2, partyPin, partyState, partyPAN string
		var delivDate, delivNote, custPO, instNo, instDate, bankName, payRef string
		var compLegal, compGSTIN, compAddress, compState string
		var compLogo, compColor, compTagline string
		var ledgerRaw []byte
		var gross, tax, net float64
		var aiProv, reasonCodes, refIDs json.RawMessage
		_ = tx.QueryRow(r.Context(), `
			SELECT legal_name, COALESCE(company_gstin, ''), COALESCE(company_address, ''), COALESCE(state_code, '29')
			FROM companies WHERE id = $1
		`, claims.CompanyID).Scan(&compLegal, &compGSTIN, &compAddress, &compState)
		if tx.QueryRow(r.Context(), `SELECT COALESCE(ledger_mappings, '{}'::jsonb) FROM company_policies WHERE company_id = $1`, claims.CompanyID).Scan(&ledgerRaw) == nil && len(ledgerRaw) > 0 {
			var lm map[string]any
			if json.Unmarshal(ledgerRaw, &lm) == nil {
				if br, ok := lm["_branding"].(map[string]any); ok {
					compLogo, _ = br["logo_url"].(string)
					compColor, _ = br["brand_color"].(string)
					compTagline, _ = br["brand_tagline"].(string)
				}
			}
		}

		// Same visibility rule as the voucher list: reps own, managers their team.
		var detailScope any
		if claims.Role == RoleFieldRep || claims.Role == RoleSalesMgr {
			sc, err := resolveDataScope(r.Context(), tx, claims)
			if err != nil {
				return err
			}
			detailScope = sc.Arg()
		}
		if err := tx.QueryRow(r.Context(), `
			SELECT v.app_sync_txn_id, v.voucher_type, v.voucher_number, v.voucher_date::text,
			       v.workflow_state, v.sync_status, v.origin_mode,
			       COALESCE(v.party_id::text,''), COALESCE(p.name,''),
			       COALESCE(p.party_code,''), COALESCE(p.gstin,''), COALESCE(p.city_name,''), COALESCE(p.area_name,''), COALESCE(p.phone,''),
			       v.gross_amount, v.tax_amount, v.net_amount,
			       COALESCE(v.source_prompt,''),
			       COALESCE(v.ai_provenance, '{}'::jsonb),
			       COALESCE(v.rule_reason_codes, '[]'::jsonb),
			       COALESCE(v.referenced_ids, '[]'::jsonb),
			       COALESCE((SELECT status FROM invoice_irn_records ir WHERE ir.voucher_id = v.id), ''),
			       COALESCE((SELECT irn_hash FROM invoice_irn_records ir WHERE ir.voucher_id = v.id), ''),
			       COALESCE(p.address_line1,''), COALESCE(p.address_line2,''), COALESCE(p.pincode,''), COALESCE(p.state_code,''), COALESCE(p.pan,''),
			       COALESCE(v.delivery_date::text,''), COALESCE(v.delivery_note,''), COALESCE(v.customer_po,''),
			       COALESCE(v.instrument_no,''), COALESCE(v.instrument_date::text,''), COALESCE(v.bank_name,''), COALESCE(v.payment_ref,''),
			       COALESCE(v.tally_number,'')
			FROM vouchers v
			LEFT JOIN parties p ON p.id = v.party_id
			WHERE v.id = $1
			  AND ($2::text[] IS NULL OR v.created_by::text = ANY($2::text[]))
		`, voucherID, detailScope).Scan(
			&appTxnID, &vType, &vNum, &vDate,
			&wfState, &syncSt, &originMode,
			&partyID, &partyName,
			&partyCode, &partyGSTIN, &partyCity, &partyArea, &partyPhone,
			&gross, &tax, &net,
			&sourcePrompt, &aiProv, &reasonCodes, &refIDs,
			&irnStatus, &irnHash,
			&partyAddr1, &partyAddr2, &partyPin, &partyState, &partyPAN,
			&delivDate, &delivNote, &custPO, &instNo, &instDate, &bankName, &payRef,
			&tallyNo,
		); err != nil {
			return fmt.Errorf("voucher not found")
		}

		type lineDTO struct {
			LineNo    int     `json:"line_no"`
			SKU       string  `json:"sku"`
			ItemName  string  `json:"item_name"`
			HSNCode   string  `json:"hsn_code"`
			Boxes     int     `json:"boxes"`
			LoosePcs  int     `json:"loose_pcs"`
			FreeBoxes int     `json:"free_boxes"`
			UnitRate  float64 `json:"unit_rate"`
			GSTRate   float64 `json:"gst_rate"`
			CGST      float64 `json:"cgst_amount"`
			SGST      float64 `json:"sgst_amount"`
			IGST      float64 `json:"igst_amount"`
			Scheme    string  `json:"scheme_hint"`
			LineTotal float64 `json:"line_total"`
			Qty       float64 `json:"qty"` // in base units, like billed_qty
			BilledQty float64 `json:"billed_qty"`
			BaseUnit  string  `json:"base_unit"`
			RateUnit  string  `json:"rate_unit"`
			QtyText   string  `json:"qty_text"` // "2 Box 3 Pcs"
			FreeText  string  `json:"free_text"`
			// Invoices: the godowns and batches the goods are from.
			Batches   []lineBatch `json:"batches"`
			BatchText string      `json:"batch_text"`
			// The line's own fields (036).
			Fields    []map[string]any `json:"fields"`
			rawFields []byte
			itemID    string
			lineID    string
			free      float64
		}
		var lines []lineDTO
		lRows, err := tx.Query(r.Context(), `
			SELECT vl.line_no, si.sku, si.name, COALESCE(si.hsn_code,''), vl.boxes, vl.loose_pcs, vl.free_boxes,
			       vl.unit_rate, vl.gst_rate, vl.cgst_amount, vl.sgst_amount, vl.igst_amount,
			       COALESCE(vl.scheme_hint,''), vl.line_total, `+lineQtySQL+`::float8, `+billedQtySQL+`::float8,
			       COALESCE(vl.rate_unit,''), si.id::text, vl.id::text,
			       (CASE WHEN vl.free_qty_base > 0 THEN vl.free_qty_base ELSE vl.free_boxes * GREATEST(si.box_qty,1) END)::float8,
			       vl.extra_fields
			FROM voucher_lines vl
			JOIN stock_items si ON si.id = vl.item_id
			WHERE vl.voucher_id = $1
			ORDER BY vl.line_no ASC
		`, voucherID)
		if err == nil {
			for lRows.Next() {
				var l lineDTO
				if lRows.Scan(&l.LineNo, &l.SKU, &l.ItemName, &l.HSNCode, &l.Boxes, &l.LoosePcs, &l.FreeBoxes,
					&l.UnitRate, &l.GSTRate, &l.CGST, &l.SGST, &l.IGST, &l.Scheme, &l.LineTotal,
					&l.Qty, &l.BilledQty, &l.RateUnit, &l.itemID, &l.lineID, &l.free, &l.rawFields) == nil {
					lines = append(lines, l)
				}
			}
			lRows.Close()
		}

		for i := range lines {
			l := &lines[i]
			info, err := loadItemUnits(r.Context(), tx, l.itemID)
			if err != nil {
				return err
			}
			if l.Batches, err = loadLineBatches(r.Context(), tx, l.lineID); err != nil {
				return err
			}
			l.BatchText = batchText(l.Batches)
			if l.Fields, err = viewOrderFields(r.Context(), tx, claims.Role, l.rawFields); err != nil {
				return err
			}
			l.BaseUnit, l.QtyText = info.Ladder.Base, info.Ladder.Format(l.Qty)
			if l.RateUnit == "" {
				l.RateUnit = info.RateUnit
			}
			if l.free > 0 {
				l.FreeText = info.Ladder.Format(l.free)
			}
		}
		billing, err := voucherBilling(r.Context(), tx, claims, voucherID)
		if err != nil {
			return err
		}

		type allocDTO struct {
			AgstRef     string  `json:"agst_ref_number"`
			Amount      float64 `json:"allocated_amount"`
			PaymentMode string  `json:"payment_mode"`
		}
		var allocs []allocDTO
		aRows, err := tx.Query(r.Context(), `
			SELECT agst_ref_number, allocated_amount, payment_mode
			FROM receipt_allocations WHERE receipt_voucher_id = $1
		`, voucherID)
		if err == nil {
			defer aRows.Close()
			for aRows.Next() {
				var a allocDTO
				if aRows.Scan(&a.AgstRef, &a.Amount, &a.PaymentMode) == nil {
					allocs = append(allocs, a)
				}
			}
		}

		detail = map[string]any{
			"id":                    voucherID,
			"app_sync_txn_id":       appTxnID,
			"voucher_type":          vType,
			"voucher_number":        vNum,
			"voucher_date":          vDate,
			"workflow_state":        wfState,
			"sync_status":           syncSt,
			"tally_number":          tallyNo,
			"origin_mode":           originMode,
			"company_legal_name":    compLegal,
			"company_gstin":         compGSTIN,
			"company_address":       compAddress,
			"company_state_code":    compState,
			"company_logo_url":      compLogo,
			"company_brand_color":   compColor,
			"company_brand_tagline": compTagline,
			"party_id":              partyID,
			"party_name":            partyName,
			"party_code":            partyCode,
			"party_gstin":           partyGSTIN,
			"party_city":            partyCity,
			"party_area":            partyArea,
			"party_phone":           partyPhone,
			"party_address_line1":   partyAddr1,
			"party_address_line2":   partyAddr2,
			"party_pincode":         partyPin,
			"party_state_code":      partyState,
			"party_pan":             partyPAN,
			"delivery_date":         delivDate,
			"delivery_note":         delivNote,
			"customer_po":           custPO,
			"instrument_no":         instNo,
			"instrument_date":       instDate,
			"bank_name":             bankName,
			"payment_ref":           payRef,
			"gross_amount":          gross,
			"tax_amount":            tax,
			"net_amount":            net,
			"source_prompt":         sourcePrompt,
			"ai_provenance":         aiProv,
			"rule_reason_codes":     reasonCodes,
			"referenced_ids":        refIDs,
			"irn_status":            irnStatus,
			"irn_hash":              irnHash,
			"lines":                 lines,
			"allocations":           allocs,
		}
		for k, v := range billing {
			detail[k] = v
		}
		return nil
	})
	if err != nil {
		s.clientError(w, r, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleAnalyticsRoutes(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	q := r.URL.Query()
	fromDate := strings.TrimSpace(q.Get("from"))
	toDate := strings.TrimSpace(q.Get("to"))

	type routeMetric struct {
		AreaName       string  `json:"area_name"`
		CityName       string  `json:"city_name"`
		CommittedSales float64 `json:"committed_sales"`
		Collections    float64 `json:"collections"`
		OpenDue        float64 `json:"open_due"`
		OrderCount     int     `json:"order_count"`
	}
	var out []routeMetric
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		scope, err := resolveDataScope(r.Context(), tx, claims)
		if err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `
			SELECT p.area_name, p.city_name,
			       COALESCE(SUM(`+netSalesSQL+`) FILTER (WHERE v.workflow_state = 'COMMITTED'), 0) AS committed_sales,
			       COALESCE(SUM(CASE WHEN v.voucher_type = 'RECEIPT' AND v.workflow_state = 'COMMITTED' THEN v.net_amount ELSE 0 END), 0) AS collections,
			       COALESCE(MAX(area_dues.total_due), 0) AS open_due,
			       COUNT(CASE WHEN v.voucher_type = 'SALES_ORDER' AND v.workflow_state = 'COMMITTED' THEN 1 END)::int AS order_count
			FROM parties p
			LEFT JOIN vouchers v ON v.party_id = p.id
			  AND ($1 = '' OR v.voucher_date >= $1::date)
			  AND ($2 = '' OR v.voucher_date <= $2::date)
			  AND ($3::text[] IS NULL OR v.created_by::text = ANY($3::text[]))
			LEFT JOIN (
				SELECT pp.area_name, SUM(pp.open_due) AS total_due FROM parties pp
				WHERE $3::text[] IS NULL OR EXISTS (
					SELECT 1 FROM vouchers sv WHERE sv.party_id = pp.id AND sv.created_by::text = ANY($3::text[]))
				GROUP BY pp.area_name
			) area_dues ON area_dues.area_name = p.area_name
			WHERE $3::text[] IS NULL OR EXISTS (
				SELECT 1 FROM vouchers sv WHERE sv.party_id = p.id AND sv.created_by::text = ANY($3::text[]))
			GROUP BY p.area_name, p.city_name
			ORDER BY committed_sales DESC, open_due DESC
		`, fromDate, toDate, scope.Arg())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var rm routeMetric
			if err := rows.Scan(&rm.AreaName, &rm.CityName, &rm.CommittedSales, &rm.Collections, &rm.OpenDue, &rm.OrderCount); err != nil {
				return err
			}
			out = append(out, rm)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// handleAnalyticsTimeseries returns one point per calendar day for the last `days`
// days (default 30, max 365), ending today. Days without activity are zero, so
// charts keep a true time axis instead of squashing gaps together.
func (s *Server) handleAnalyticsTimeseries(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type tsPoint struct {
		Date        string  `json:"date"`
		Sales       float64 `json:"sales"`
		Collections float64 `json:"collections"`
	}
	days := 30
	if raw := strings.TrimSpace(r.URL.Query().Get("days")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 365 {
			days = n
		}
	}
	out := make([]tsPoint, 0, days)
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		scope, err := resolveDataScope(r.Context(), tx, claims)
		if err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `
			WITH day AS (
				SELECT generate_series(CURRENT_DATE - ($1::int - 1), CURRENT_DATE, INTERVAL '1 day')::date AS d
			)
			SELECT day.d::text,
			       COALESCE(SUM(`+netSalesSQL+`), 0)::float8,
			       COALESCE(SUM(v.net_amount) FILTER (WHERE v.voucher_type = 'RECEIPT'), 0)::float8
			FROM day
			LEFT JOIN vouchers v
			  ON v.voucher_date = day.d
			 AND v.workflow_state = 'COMMITTED'
			 AND ($2::text[] IS NULL OR v.created_by::text = ANY($2::text[]))
			GROUP BY day.d
			ORDER BY day.d ASC
		`, days, scope.Arg())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var pt tsPoint
			if err := rows.Scan(&pt.Date, &pt.Sales, &pt.Collections); err != nil {
				return err
			}
			out = append(out, pt)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "days": days})
}

// handleSyncBootstrap returns all offline master data needed for Mobile cold-start SQLite caching.
func (s *Server) handleSyncBootstrap(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var payload map[string]any
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var compState string
		var geofenceM int = 150
		var reqPhoto bool = true
		_ = tx.QueryRow(r.Context(), `SELECT state_code FROM companies WHERE id = $1`, claims.CompanyID).Scan(&compState)
		_ = tx.QueryRow(r.Context(), `SELECT geofence_radius_m, require_shop_closed_photo FROM company_policies WHERE company_id = $1`, claims.CompanyID).Scan(&geofenceM, &reqPhoto)

		type partyRow struct {
			ID          string   `json:"id"`
			PartyCode   string   `json:"party_code"`
			Name        string   `json:"name"`
			CityName    string   `json:"city_name"`
			AreaName    string   `json:"area_name"`
			StateCode   string   `json:"state_code"`
			CreditLimit float64  `json:"credit_limit"`
			OpenDue     float64  `json:"open_due"`
			GeoLat      *float64 `json:"geo_lat"`
			GeoLng      *float64 `json:"geo_lng"`
			GeoRadiusM  int      `json:"geo_radius_m"`
			TallyStatus string   `json:"tally_status"`
			PriceList   string   `json:"price_list"`
			ShopType    string   `json:"shop_type"`
		}
		var parties []partyRow
		pRows, err := tx.Query(r.Context(), `
			SELECT id::text, party_code, name, city_name, area_name, state_code, credit_limit, open_due, geo_lat, geo_lng, geo_radius_m, tally_status,
			       COALESCE(price_list,''), COALESCE(shop_type,'')
			FROM parties WHERE parties.company_id = $1 AND is_active = TRUE ORDER BY name
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		for pRows.Next() {
			var p partyRow
			if pRows.Scan(&p.ID, &p.PartyCode, &p.Name, &p.CityName, &p.AreaName, &p.StateCode, &p.CreditLimit, &p.OpenDue, &p.GeoLat, &p.GeoLng, &p.GeoRadiusM, &p.TallyStatus, &p.PriceList, &p.ShopType) == nil {
				parties = append(parties, p)
			}
		}
		pRows.Close()

		type itemRow struct {
			ID            string   `json:"id"`
			SKU           string   `json:"sku"`
			Name          string   `json:"name"`
			StockGroup    string   `json:"stock_group"`
			GSTRate       float64  `json:"gst_rate"`
			BoxQty        int      `json:"box_qty"`
			WholesaleRate float64  `json:"wholesale_rate"`
			CostRate      *float64 `json:"cost_rate,omitempty"`
			itemUnitsView
		}
		var items []itemRow
		iRows, err := tx.Query(r.Context(), `
			SELECT si.id::text, si.sku, si.name, si.stock_group, si.gst_rate, si.box_qty, si.wholesale_rate, si.cost_rate::float8, `+itemUnitColumnsSQL+`
			FROM stock_items si ORDER BY si.name
		`)
		if err != nil {
			return err
		}
		for iRows.Next() {
			var it itemRow
			var su scannedItemUnits
			if iRows.Scan(append([]any{&it.ID, &it.SKU, &it.Name, &it.StockGroup, &it.GSTRate, &it.BoxQty, &it.WholesaleRate, &it.CostRate}, su.dest()...)...) == nil {
				it.itemUnitsView = su.view(it.BoxQty)
				items = append(items, it)
			}
		}
		iRows.Close()
		unitAliases, err := loadUnitAliases(r.Context(), tx, claims.CompanyID)
		if err != nil {
			return err
		}
		// Price-list rates for the lists customers are on, so the phone prices
		// offline exactly as the server will.
		priceLists := map[string]map[string]any{}
		prRows, err := tx.Query(r.Context(), `
			SELECT r.price_list, si.sku, r.rate::float8, r.discount_pct::float8
			FROM price_list_rates r JOIN stock_items si ON si.id = r.item_id WHERE r.company_id = $1`, claims.CompanyID)
		if err != nil {
			return err
		}
		for prRows.Next() {
			var list, sku string
			var rate, disc float64
			if prRows.Scan(&list, &sku, &rate, &disc) == nil {
				if priceLists[list] == nil {
					priceLists[list] = map[string]any{}
				}
				priceLists[list][sku] = map[string]float64{"rate": rate, "discount_pct": disc}
			}
		}
		prRows.Close()
		// Today's plan (shops, briefs, suggested carts) so the rep works offline.
		var todayPlan any
		if claims.Role == RoleFieldRep || claims.Role == RoleSalesMgr {
			if rp, err := repPlanFor(r.Context(), tx, claims.CompanyID, claims.UserID, todayIST(), 20*time.Hour); err == nil {
				todayPlan = rp
			}
		}

		type slabRow struct {
			SKU       string `json:"sku"`
			Code      string `json:"scheme_code"`
			MinBoxes  int    `json:"min_boxes"`
			FreeBoxes int    `json:"free_boxes"`
		}
		var slabs []slabRow
		sRows, err := tx.Query(r.Context(), `
			SELECT si.sku, ss.scheme_code, ss.min_boxes, ss.free_boxes
			FROM scheme_slabs ss JOIN stock_items si ON si.id = ss.item_id
			WHERE ss.company_id = $1 AND ss.is_active = TRUE
		`, claims.CompanyID)
		if err == nil {
			for sRows.Next() {
				var sc slabRow
				if sRows.Scan(&sc.SKU, &sc.Code, &sc.MinBoxes, &sc.FreeBoxes) == nil {
					slabs = append(slabs, sc)
				}
			}
			sRows.Close()
		}

		allFields, err := loadOrderFields(r.Context(), tx)
		if err != nil {
			return err
		}
		inv, err := loadInvoicing(r.Context(), tx, claims.CompanyID)
		if err != nil {
			return err
		}

		payload = map[string]any{
			"order_fields":              orderFieldsOf(allFields, claims.Role, "ORDER"),
			"can_bill":                  inv.mayBill(claims.Role),
			"company_state_code":        compState,
			"geofence_radius_m":         geofenceM,
			"require_shop_closed_photo": reqPhoto,
			"parties":                   parties,
			"items":                     items,
			"scheme_slabs":              slabs,
			// Trade words for units: built-in defaults overlaid with the company's own.
			"unit_aliases": mergeAliases(units.DefaultAliases, unitAliases),
			"price_lists":  priceLists,
			"plan":         todayPlan,
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleAgentKeys(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "ADMIN" && !claims.CanManageSync {
		writeError(w, http.StatusForbidden, "admin or sync delegation required")
		return
	}
	if r.Method == http.MethodPost {
		var in struct {
			Label string `json:"label"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Label == "" {
			in.Label = "Primary Tally LAN Bridge"
		}
		rawBytes := make([]byte, 24)
		_, _ = rand.Read(rawBytes)
		plainToken := "qsa_" + hex.EncodeToString(rawBytes)
		prefix := plainToken[:12]
		id := uuid.NewString()
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			_, err := tx.Exec(r.Context(), `
				INSERT INTO agent_credentials (id, company_id, label, token_prefix, token_hash, created_by)
				VALUES ($1,$2,$3,$4,$5,$6)
			`, id, claims.CompanyID, in.Label, prefix, hashAgentToken(plainToken), claims.UserID)
			if err != nil {
				return err
			}
			return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "AGENT_KEY_CREATED", "AGENT_CREDENTIAL", id, map[string]any{"label": in.Label})
		})
		if err != nil {
			s.clientError(w, r, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"id": id, "label": in.Label, "token": plainToken, "prefix": prefix})
		return
	}

	type keyDTO struct {
		ID         string `json:"id"`
		Label      string `json:"label"`
		Prefix     string `json:"token_prefix"`
		Status     string `json:"status"`
		LastSeenAt string `json:"last_seen_at"`
	}
	var out []keyDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT id::text, label, token_prefix, status, COALESCE(last_seen_at::text,'')
			FROM agent_credentials
			WHERE agent_credentials.company_id = $1
			ORDER BY created_at DESC
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var k keyDTO
			if rows.Scan(&k.ID, &k.Label, &k.Prefix, &k.Status, &k.LastSeenAt) == nil {
				out = append(out, k)
			}
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleRevokeAgentKey(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "ADMIN" && !claims.CanManageSync {
		writeError(w, http.StatusForbidden, "admin or sync delegation required")
		return
	}
	keyID := r.PathValue("id")
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `UPDATE agent_credentials SET status = 'REVOKED' WHERE id = $1`, keyID)
		return err
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": keyID, "status": "REVOKED"})
}

func (s *Server) handleAdminDevices(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type devDTO struct {
		ID          string `json:"id"`
		UserID      string `json:"user_id"`
		UserName    string `json:"user_name"`
		DeviceLabel string `json:"device_label"`
		Status      string `json:"status"`
		LastSeenAt  string `json:"last_seen_at"`
	}
	var out []devDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT ud.id::text, ud.user_id::text, u.full_name, ud.device_label, ud.status, COALESCE(ud.last_seen_at::text,'')
			FROM user_devices ud JOIN users u ON u.id = ud.user_id
			WHERE ud.company_id = $1 AND u.company_id = $1
			ORDER BY ud.last_seen_at DESC NULLS LAST
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d devDTO
			if rows.Scan(&d.ID, &d.UserID, &d.UserName, &d.DeviceLabel, &d.Status, &d.LastSeenAt) == nil {
				out = append(out, d)
			}
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

var errDeviceNotFound = errors.New("device not found")

func (s *Server) handleRevokeDevice(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "ADMIN" {
		writeError(w, http.StatusForbidden, "admin role required")
		return
	}
	devID := r.PathValue("id")
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `UPDATE user_devices SET status = 'REVOKED' WHERE id = $1 AND company_id = $2`, devID, claims.CompanyID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errDeviceNotFound
		}
		_, _ = tx.Exec(r.Context(), `UPDATE user_sessions SET state = 'REVOKED', logged_out_at = NOW() WHERE device_id = $1 AND company_id = $2 AND state = 'LOGGED_IN'`, devID, claims.CompanyID)
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "DEVICE_REVOKED", "USER_DEVICE", devID, map[string]any{})
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"device_id": devID, "status": "REVOKED"})
}

const maxMediaBytes = 5 << 20

// handleMediaUpload stores a photo (JPEG, PNG or WebP, up to 5 MiB). The type is
// detected from the bytes, not trusted from the Content-Type header.
func (s *Server) handleMediaUpload(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxMediaBytes+1))
	if err != nil || len(body) == 0 {
		writeError(w, http.StatusBadRequest, "non-empty media body required")
		return
	}
	if len(body) > maxMediaBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "photos must be 5 MB or smaller")
		return
	}
	contentType, ext, ok := media.DetectType(body)
	if !ok {
		writeError(w, http.StatusUnsupportedMediaType, "only JPEG, PNG or WebP photos are accepted")
		return
	}
	now := time.Now().UTC()
	objKey := fmt.Sprintf("%s/%04d/%02d/%s.%s", claims.CompanyID, now.Year(), int(now.Month()), uuid.NewString(), ext)
	if err := s.Media.Put(r.Context(), objKey, contentType, body); err != nil {
		s.internalError(w, r, fmt.Errorf("store media: %w", err))
		return
	}
	err = s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			INSERT INTO media_objects (company_id, object_key, content_type, byte_size, uploaded_by)
			VALUES ($1,$2,$3,$4,$5)
		`, claims.CompanyID, objKey, contentType, len(body), claims.UserID)
		return err
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"object_key": objKey, "byte_size": len(body), "content_type": contentType})
}

// handleMediaGet serves a photo to users of the company that owns it. S3 objects
// redirect to a 10-minute signed URL; local files are streamed.
func (s *Server) handleMediaGet(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	key := r.PathValue("key")
	var contentType string
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `SELECT content_type FROM media_objects WHERE object_key = $1 AND company_id = $2`,
			key, claims.CompanyID).Scan(&contentType)
	})
	if err != nil {
		writeError(w, http.StatusNotFound, "photo not found")
		return
	}
	if url, err := s.Media.SignedURL(r.Context(), key); err != nil {
		s.internalError(w, r, err)
		return
	} else if url != "" {
		http.Redirect(w, r, url, http.StatusFound)
		return
	}
	rc, err := s.Media.Open(r.Context(), key)
	if errors.Is(err, media.ErrNotFound) {
		writeError(w, http.StatusNotFound, "photo not found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=600")
	_, _ = io.Copy(w, rc)
}

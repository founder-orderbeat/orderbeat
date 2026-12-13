package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
	"github.com/orderbeat/backend-api/backend/internal/licensing"
	"github.com/orderbeat/backend-api/backend/internal/money"
	"github.com/orderbeat/backend-api/backend/internal/units"
)

func canManageSync(c *auth.Claims) bool {
	return c.Role == "ADMIN" || c.Role == "ACCOUNTANT" || c.CanManageSync
}

type syncHaltInfo struct {
	Halted       bool   `json:"sync_halted"`
	Code         string `json:"halt_code,omitempty"`
	Reason       string `json:"halt_reason,omitempty"`
	Source       string `json:"halt_source,omitempty"`
	HaltedAt     string `json:"sync_halted_at,omitempty"`
	OpenConflict int    `json:"open_conflicts_count"`
	FailedDLQ    int    `json:"failed_dlq_count"`
}

func loadSyncHaltState(ctx context.Context, pool *pgxpool.Pool, store *db.Store, companyID string) syncHaltInfo {
	var info syncHaltInfo
	_ = pool.QueryRow(ctx, `
		SELECT COALESCE(sync_halted, FALSE),
		       COALESCE(sync_halt_code, ''),
		       COALESCE(sync_halt_reason, ''),
		       COALESCE(sync_halt_source, ''),
		       COALESCE(sync_halted_at::text, '')
		FROM companies WHERE id = $1
	`, companyID).Scan(&info.Halted, &info.Code, &info.Reason, &info.Source, &info.HaltedAt)
	_ = store.WithTenantTx(ctx, companyID, func(tx pgx.Tx) error {
		_ = tx.QueryRow(ctx, `SELECT count(*) FROM sync_conflicts WHERE sync_conflicts.company_id = $1 AND resolution_status = 'OPEN'`, companyID).Scan(&info.OpenConflict)
		_ = tx.QueryRow(ctx, `SELECT count(*) FROM sync_dlq WHERE sync_dlq.company_id = $1 AND status = 'FAILED_DLQ'`, companyID).Scan(&info.FailedDLQ)
		return nil
	})
	return info
}

func haltTenantSync(ctx context.Context, pool *pgxpool.Pool, companyID, code, reason, source string) {
	_, _ = pool.Exec(ctx, `
		UPDATE companies
		SET sync_halted = TRUE,
		    sync_halt_code = COALESCE(NULLIF($2, ''), 'SYNC_ERROR'),
		    sync_halt_reason = COALESCE(NULLIF($3, ''), 'Sync halted due to conflict or Tally error'),
		    sync_halt_source = COALESCE(NULLIF($4, ''), 'CLOUD_TO_TALLY'),
		    sync_halted_at = NOW()
		WHERE id = $1
	`, companyID, code, reason, source)
}

func classifyTallyErrorCode(fallbackCode, detail string) string {
	low := strings.ToLower(detail)
	switch {
	case strings.Contains(low, "does not exist") || strings.Contains(low, "not found"):
		return "MISSING_MASTER"
	case strings.Contains(low, "period") || strings.Contains(low, "books beginning") || strings.Contains(low, "locked"):
		return "PERIOD_LOCKED"
	case strings.Contains(low, "negative") && strings.Contains(low, "stock"):
		return "NEGATIVE_STOCK"
	case strings.Contains(low, "duplicate") || strings.Contains(low, "already exists"):
		return "DUPLICATE_VOUCHER"
	case strings.TrimSpace(fallbackCode) != "":
		return fallbackCode
	default:
		return "TALLY_LINEERROR"
	}
}

func (s *Server) handleSyncWatermarks(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type wmDTO struct {
		StreamName  string `json:"stream_name"`
		LastAlterID int64  `json:"last_alter_id"`
		FilterHash  string `json:"filter_hash"`
		UpdatedAt   string `json:"updated_at"`
	}
	out := make([]wmDTO, 0)
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT stream_name, last_alter_id, COALESCE(filter_hash, ''), updated_at::text
			FROM sync_stream_watermarks
			WHERE sync_stream_watermarks.company_id = $1
			ORDER BY stream_name
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var wm wmDTO
			if err := rows.Scan(&wm.StreamName, &wm.LastAlterID, &wm.FilterHash, &wm.UpdatedAt); err != nil {
				return err
			}
			out = append(out, wm)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	halt := loadSyncHaltState(r.Context(), s.Store.Pool, s.Store, claims.CompanyID)
	writeJSON(w, http.StatusOK, map[string]any{
		"items":                out,
		"sync_halted":          halt.Halted,
		"halt_code":            halt.Code,
		"halt_reason":          halt.Reason,
		"halt_source":          halt.Source,
		"sync_halted_at":       halt.HaltedAt,
		"open_conflicts_count": halt.OpenConflict,
		"failed_dlq_count":     halt.FailedDLQ,
	})
}

func (s *Server) handleAgentWatermarks(w http.ResponseWriter, r *http.Request) {
	companyID, ok := s.resolveAgentCompany(r, r.URL.Query().Get("company_id"))
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid agent token")
		return
	}
	type wmDTO struct {
		StreamName  string `json:"stream_name"`
		LastAlterID int64  `json:"last_alter_id"`
		FilterHash  string `json:"filter_hash"`
		UpdatedAt   string `json:"updated_at"`
	}
	out := make([]wmDTO, 0)
	wmMap := make(map[string]int64)
	err := s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT stream_name, last_alter_id, COALESCE(filter_hash, ''), updated_at::text
			FROM sync_stream_watermarks
			WHERE sync_stream_watermarks.company_id = $1
			ORDER BY stream_name
		`, companyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var wm wmDTO
			if err := rows.Scan(&wm.StreamName, &wm.LastAlterID, &wm.FilterHash, &wm.UpdatedAt); err != nil {
				return err
			}
			out = append(out, wm)
			wmMap[wm.StreamName] = wm.LastAlterID
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	halt := loadSyncHaltState(r.Context(), s.Store.Pool, s.Store, companyID)
	writeJSON(w, http.StatusOK, map[string]any{
		"company_id":  companyID,
		"items":       out,
		"watermarks":  wmMap,
		"sync_halted": halt.Halted,
		"halt_code":   halt.Code,
		"halt_reason": halt.Reason,
		"halt_source": halt.Source,
	})
}

func (s *Server) handleAgentSyncConfig(w http.ResponseWriter, r *http.Request) {
	companyID, ok := s.resolveAgentCompany(r, r.URL.Query().Get("company_id"))
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid agent token")
		return
	}
	var legalName, wsCode, tallyGUID, compGSTIN, stateCode, preset string
	var rulesRaw, ledgerRaw json.RawMessage
	var historyImport map[string]string
	var trackBatches bool
	var fieldCfg map[string]any
	var tallyLists map[string][]tallyListItem
	reads, _ := strconv.Atoi(r.URL.Query().Get("reads"))
	err := s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		var fErr error
		if fieldCfg, fErr = agentFieldConfig(r.Context(), tx, companyID, reads); fErr != nil {
			return fErr
		}
		if tallyLists, fErr = loadTallyLists(r.Context(), tx, companyID); fErr != nil {
			return fErr
		}
		historyImport = historyImportRequest(r.Context(), tx, companyID)
		_ = tx.QueryRow(r.Context(), `
			SELECT legal_name, COALESCE(workspace_code, code), COALESCE(tally_company_guid, ''),
			       COALESCE(company_gstin, ''), COALESCE(state_code, '29')
			FROM companies WHERE id = $1
		`, companyID).Scan(&legalName, &wsCode, &tallyGUID, &compGSTIN, &stateCode)
		return tx.QueryRow(r.Context(), `
			SELECT conflict_preset, conflict_priority_rules, ledger_mappings, track_batches
			FROM company_policies WHERE company_id = $1
		`, companyID).Scan(&preset, &rulesRaw, &ledgerRaw, &trackBatches)
	})
	if err != nil {
		writeError(w, http.StatusNotFound, "sync config not found")
		return
	}

	var voucherMappings any
	includedGroups := map[string][]string{
		"salesVch":   {"GST Sales - B2B", "Van Sales", "Sales Order", "Credit Note"},
		"receiptVch": {"Receipt", "Bank Receipt", "UPI / NEFT Receipt", "Stock Journal"},
		"ledger":     {"Sundry Debtors"},
		"stock":      {}, // all
		"godown":     {}, // all
	}
	ledgerMap := map[string]any{}
	if len(ledgerRaw) > 0 && json.Unmarshal(ledgerRaw, &ledgerMap) == nil {
		if vm, ok := ledgerMap["_voucher_mappings"]; ok {
			voucherMappings = vm
			delete(ledgerMap, "_voucher_mappings")
		}
		if ig, ok := ledgerMap["_included_groups"]; ok {
			if igBytes, err := json.Marshal(ig); err == nil {
				var parsedIG map[string][]string
				if json.Unmarshal(igBytes, &parsedIG) == nil {
					for k, v := range parsedIG {
						includedGroups[k] = v
					}
				}
			}
			delete(ledgerMap, "_included_groups")
		}
	}

	// A selected group stands for every group under it (tally_lists.go).
	includedGroups["ledger"] = expandSelection(includedGroups["ledger"], tallyLists["ledger_groups"])
	includedGroups["stock"] = expandSelection(includedGroups["stock"], tallyLists["stock_groups"])
	includedGroups["godown"] = expandSelection(includedGroups["godown"], tallyLists["godowns"])

	readFrom, readTo := tallyReadPeriod(time.Now())
	allVch := append([]string{}, includedGroups["salesVch"]...)
	allVch = append(allVch, includedGroups["receiptVch"]...)

	writeJSON(w, http.StatusOK, map[string]any{
		"company_id":                 companyID,
		"legal_name":                 legalName,
		"workspace_code":             wsCode,
		"tally_company_guid":         tallyGUID,
		"company_gstin":              compGSTIN,
		"state_code":                 stateCode,
		"conflict_preset":            preset,
		"conflict_priority_rules":    rulesRaw,
		"ledger_mappings":            ledgerMap,
		"voucher_mappings":           voucherMappings,
		"included_groups":            includedGroups,
		"included_voucher_types_csv": strings.Join(allVch, ","),
		"included_ledger_groups_csv": strings.Join(includedGroups["ledger"], ","),
		"included_stock_groups_csv":  strings.Join(includedGroups["stock"], ","),
		"included_godowns_csv":       strings.Join(includedGroups["godown"], ","),
		// The period to ask Tally for (tally_lists.go).
		"read_from": readFrom,
		"read_to":   readTo,
		// Set when an admin asked for past sales invoices to be read from Tally.
		"history_import": historyImport,
		// Switchable fields to read, and work asked for on the Tally Fields page.
		"tally_fields": fieldCfg,
		// Read stock by godown and batch too.
		"track_batches": trackBatches,
	})
}

func (s *Server) handleOutboxPending(w http.ResponseWriter, r *http.Request) {
	companyID, ok := s.resolveAgentCompany(r, r.URL.Query().Get("company_id"))
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid agent token")
		return
	}
	halt := loadSyncHaltState(r.Context(), s.Store.Pool, s.Store, companyID)
	if halt.Halted {
		// Masters still go out while halted: creating a missing customer or item
		// is usually what clears a MISSING_MASTER halt.
		var masters []outboxMaster
		_ = s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
			var err error
			masters, err = loadPendingMasters(r.Context(), tx, companyID)
			return err
		})
		if masters == nil {
			masters = []outboxMaster{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"items":       []any{},
			"masters":     masters,
			"sync_halted": true,
			"halt_code":   halt.Code,
			"halt_reason": halt.Reason,
			"halt_source": halt.Source,
		})
		return
	}
	type outboxLine struct {
		LineNo     int     `json:"line_no"`
		SKU        string  `json:"sku"`
		ItemName   string  `json:"item_name"`
		Boxes      int     `json:"boxes"`
		LoosePcs   int     `json:"loose_pcs"`
		FreeBoxes  int     `json:"free_boxes"`
		UnitRate   float64 `json:"unit_rate"`
		GSTRate    float64 `json:"gst_rate"`
		CGSTAmount float64 `json:"cgst_amount"`
		SGSTAmount float64 `json:"sgst_amount"`
		IGSTAmount float64 `json:"igst_amount"`
		LineTotal  float64 `json:"line_total"`
		// Which godowns and batches the goods are from; see batches.go.
		Batches []outboxBatch `json:"batches,omitempty"`
		itemID  string
		lineID  string
		lineUnits
	}
	type outboxItem struct {
		voucherID     string
		AppSyncTxnID  string  `json:"app_sync_txn_id"`
		VoucherType   string  `json:"voucher_type"`
		VoucherNumber string  `json:"voucher_number"`
		VoucherDate   string  `json:"voucher_date"`
		PartyName     string  `json:"party_name"`
		GrossAmount   float64 `json:"gross_amount"`
		TaxAmount     float64 `json:"tax_amount"`
		NetAmount     float64 `json:"net_amount"`
		CGSTTotal     float64 `json:"cgst_total"`
		SGSTTotal     float64 `json:"sgst_total"`
		IGSTTotal     float64 `json:"igst_total"`
		PaymentMode   string  `json:"payment_mode,omitempty"`
		AgstRefNumber string  `json:"agst_ref_number,omitempty"`
		// Invoices (029): the Tally voucher type, the order billed, the buyer's GST details.
		TallyType     string             `json:"tally_voucher_type,omitempty"`
		OrderNumber   string             `json:"order_number,omitempty"`
		InvoiceNumber string             `json:"invoice_number,omitempty"` // credit notes: the invoice taken back
		OrderDate     string             `json:"order_date,omitempty"`
		DueDate       string             `json:"due_date,omitempty"` // orders: deliver by
		PartyGSTIN    string             `json:"party_gstin,omitempty"`
		PartyState    string             `json:"party_state,omitempty"`
		PartyRegType  string             `json:"party_reg_type,omitempty"`
		Narration     string             `json:"narration,omitempty"` // PO, delivery and payment details (027)
		Godown        string             `json:"godown,omitempty"`    // the usual one
		Fields        []outboxTallyField `json:"fields,omitempty"`    // order fields kept in Tally
		Lines         []outboxLine       `json:"lines"`
	}
	out := make([]outboxItem, 0)
	masters := []outboxMaster{}
	ledgerMappings := map[string]string{
		"cash_ledger":  "Cash",
		"bank_ledger":  "HDFC Bank",
		"sales_ledger": "Sales - GST",
		"cgst_ledger":  "Output CGST",
		"sgst_ledger":  "Output SGST",
		"igst_ledger":  "Output IGST",
	}
	err := s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		var lmRaw []byte
		if err := tx.QueryRow(r.Context(), `
			SELECT COALESCE(ledger_mappings, '{}'::jsonb) FROM company_policies WHERE company_id = $1 LIMIT 1
		`, companyID).Scan(&lmRaw); err == nil && len(lmRaw) > 0 {
			var parsed map[string]any
			if json.Unmarshal(lmRaw, &parsed) == nil {
				for k, v := range parsed {
					if str, ok := v.(string); ok && strings.TrimSpace(str) != "" {
						ledgerMappings[k] = strings.TrimSpace(str)
					}
				}
			}
		}

		var mErr error
		if masters, mErr = loadPendingMasters(r.Context(), tx, companyID); mErr != nil {
			return mErr
		}

		inv, err := loadInvoicing(r.Context(), tx, companyID)
		if err != nil {
			return err
		}
		fieldsOf, err := outgoingOrderFields(r.Context(), tx)
		if err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `
			SELECT v.id::text, v.app_sync_txn_id, v.voucher_type, v.voucher_number, v.voucher_date::text,
			       COALESCE(p.name, 'Cash Customer'), COALESCE(v.gross_amount, v.net_amount), COALESCE(v.tax_amount, 0), v.net_amount,
			       COALESCE(v.customer_po,''), COALESCE(v.delivery_date::text,''), COALESCE(v.delivery_note,''),
			       COALESCE(v.instrument_no,''), COALESCE(v.instrument_date::text,''), COALESCE(v.bank_name,''), COALESCE(v.payment_ref,''),
			       COALESCE(o.voucher_number,''), COALESCE(o.voucher_date::text,''), COALESCE(p.gstin,''), COALESCE(p.state_code,''), COALESCE(p.gst_registration_type,''),
			       CASE WHEN v.voucher_type = 'SALES_INVOICE' THEN COALESCE(bo.extra_fields, '{}'::jsonb) || v.extra_fields ELSE v.extra_fields END
			FROM vouchers v
			LEFT JOIN parties p ON p.id = v.party_id
			LEFT JOIN vouchers o ON o.id = v.order_id AND o.sync_status <> 'LOCAL_ONLY'
			LEFT JOIN vouchers bo ON bo.id = v.order_id
			WHERE v.workflow_state = 'COMMITTED' AND v.sync_status = 'QUEUED_OUTBOX'
			`+voucherReadyForTallySQL+`
			ORDER BY v.created_at ASC LIMIT 25
		`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var it outboxItem
			var po, dd, dn, ino, idt, bank, ref, gstin, state, reg string
			var extra []byte
			if err := rows.Scan(&it.voucherID, &it.AppSyncTxnID, &it.VoucherType, &it.VoucherNumber, &it.VoucherDate, &it.PartyName, &it.GrossAmount, &it.TaxAmount, &it.NetAmount,
				&po, &dd, &dn, &ino, &idt, &bank, &ref,
				&it.OrderNumber, &it.OrderDate, &gstin, &state, &reg, &extra); err != nil {
				rows.Close()
				return err
			}
			switch it.VoucherType {
			case "SALES_ORDER":
				if !inv.Place.Here { // Tally bills it: the order goes as it always has
					break
				}
				it.OrderNumber, it.OrderDate, it.DueDate = it.VoucherNumber, it.VoucherDate, dd
			case "SALES_INVOICE", "CREDIT_NOTE":
				it.TallyType, it.PartyGSTIN, it.PartyState, it.PartyRegType = inv.TallyType, gstin, gstStateNames[state], reg
				if it.VoucherType == "CREDIT_NOTE" {
					it.TallyType, it.InvoiceNumber, it.OrderNumber, it.OrderDate = inv.CreditType, it.OrderNumber, "", ""
				}
			}
			it.Godown = inv.Godown
			if it.VoucherType == "SALES_ORDER" || it.VoucherType == "SALES_INVOICE" {
				it.Fields = fieldsOf(extra)
			}
			it.Narration = voucherNarration(po, dd, dn, ino, idt, bank, ref)
			it.Lines = make([]outboxLine, 0)
			out = append(out, it)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		var tallyMasters map[string]units.TallyUnit // loaded on first use
		for i := range out {
			lRows, err := tx.Query(r.Context(), `
				SELECT vl.line_no, si.sku, si.name, vl.boxes, vl.loose_pcs, vl.free_boxes,
				       vl.unit_rate, vl.gst_rate, vl.cgst_amount, vl.sgst_amount, vl.igst_amount, vl.line_total,
				       si.id::text,
				       COALESCE(vl.qty_base, vl.boxes * GREATEST(si.box_qty,1) + vl.loose_pcs)::float8,
				       CASE WHEN vl.free_qty_base > 0 THEN vl.free_qty_base ELSE vl.free_boxes * GREATEST(si.box_qty,1) END::float8,
				       COALESCE(vl.rate_unit, ''), vl.id::text
				FROM voucher_lines vl
				JOIN stock_items si ON si.id = vl.item_id
				WHERE vl.voucher_id = $1
				ORDER BY vl.line_no ASC
			`, out[i].voucherID)
			if err != nil {
				return err
			}
			// Sum tax in paise so the totals sent to Tally match the lines exactly.
			var cgst, sgst, igst money.Paise
			for lRows.Next() {
				var l outboxLine
				if err := lRows.Scan(&l.LineNo, &l.SKU, &l.ItemName, &l.Boxes, &l.LoosePcs, &l.FreeBoxes,
					&l.UnitRate, &l.GSTRate, &l.CGSTAmount, &l.SGSTAmount, &l.IGSTAmount, &l.LineTotal,
					&l.itemID, &l.QtyBase, &l.FreeQtyBase, &l.RateUnit, &l.lineID); err != nil {
					lRows.Close()
					return err
				}
				cgst += money.FromRupees(l.CGSTAmount)
				sgst += money.FromRupees(l.SGSTAmount)
				igst += money.FromRupees(l.IGSTAmount)
				out[i].Lines = append(out[i].Lines, l)
			}
			out[i].CGSTTotal, out[i].SGSTTotal, out[i].IGSTTotal = cgst.Rupees(), sgst.Rupees(), igst.Rupees()
			if err := lRows.Err(); err != nil {
				lRows.Close()
				return err
			}
			lRows.Close()

			for j := range out[i].Lines {
				l := &out[i].Lines[j]
				if err := fillLineUnits(r.Context(), tx, companyID, &tallyMasters, l.itemID, l.UnitRate, &l.lineUnits); err != nil {
					return err
				}
				if v := out[i].VoucherType; v == "SALES_INVOICE" || v == "CREDIT_NOTE" {
					info, err := loadItemUnits(r.Context(), tx, l.itemID)
					if err != nil {
						return err
					}
					taxable := l.LineTotal - l.CGSTAmount - l.SGSTAmount - l.IGSTAmount
					if l.Batches, err = outboxBatches(r.Context(), tx, info, tallyMasters, l.lineID, l.QtyBase, l.FreeQtyBase, taxable); err != nil {
						return err
					}
				}
			}

			if out[i].VoucherType == "RECEIPT" {
				_ = tx.QueryRow(r.Context(), `
					SELECT COALESCE(payment_mode, 'CASH'), COALESCE(agst_ref_number, '')
					FROM receipt_allocations WHERE receipt_voucher_id = $1 LIMIT 1
				`, out[i].voucherID).Scan(&out[i].PaymentMode, &out[i].AgstRefNumber)
			}
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "masters": masters, "ledger_mappings": ledgerMappings})
}

func (s *Server) handleOutboxAck(w http.ResponseWriter, r *http.Request) {
	txnID := r.PathValue("txnID")
	var in struct {
		CompanyID      string `json:"company_id"`
		Status         string `json:"status"` // SYNCED | FAILED_DLQ
		RemoteID       string `json:"remote_id"`
		AlterID        int64  `json:"alter_id"`
		ErrorCode      string `json:"error_code"`
		ErrorDetail    string `json:"error_detail"`
		SuggestedAlias string `json:"suggested_alias"`
		// The number Tally saved it under, when the connector could ask.
		TallyNumber string `json:"tally_number"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	companyID, ok := s.resolveAgentCompany(r, in.CompanyID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid agent token")
		return
	}
	err := s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		var voucherID, vType, vNum string
		if err := tx.QueryRow(r.Context(), `
			SELECT id::text, voucher_type, voucher_number FROM vouchers WHERE company_id = $1 AND app_sync_txn_id = $2
		`, companyID, txnID).Scan(&voucherID, &vType, &vNum); err != nil {
			return fmt.Errorf("voucher %s not found", txnID)
		}
		if in.Status == "SYNCED" {
			tallyNo := strings.TrimSpace(in.TallyNumber)
			_, err := tx.Exec(r.Context(), `
				UPDATE vouchers SET sync_status = 'SYNCED', tally_remote_id = $2, tally_alter_id = $3,
				       tally_number = COALESCE(NULLIF($4, ''), tally_number), updated_at = NOW()
				WHERE id = $1
			`, voucherID, in.RemoteID, in.AlterID, tallyNo)
			if err != nil {
				return err
			}
			// Earlier failures of this voucher are settled once Tally has it.
			if _, err := tx.Exec(r.Context(), `
				UPDATE sync_dlq SET status = 'RESOLVED', updated_at = NOW()
				WHERE company_id = $1 AND app_sync_txn_id = $2 AND status <> 'RESOLVED'
			`, companyID, txnID); err != nil {
				return err
			}
			if tallyNo != "" && tallyNo != vNum && numberMatters(vType) {
				_ = db.LogAudit(r.Context(), tx, companyID, "", "TALLY_RENUMBERED", "VOUCHER", voucherID, map[string]any{"voucher_number": vNum, "tally_number": tallyNo})
			}
			_, err = tx.Exec(r.Context(), `
				INSERT INTO sync_stream_watermarks (company_id, stream_name, last_alter_id, updated_at)
				VALUES ($1, 'VCH_OUTBOX', $2, NOW())
				ON CONFLICT (company_id, stream_name)
				DO UPDATE SET last_alter_id = GREATEST(sync_stream_watermarks.last_alter_id, EXCLUDED.last_alter_id), updated_at = NOW()
			`, companyID, in.AlterID)
			return err
		}
		errCode := classifyTallyErrorCode(in.ErrorCode, in.ErrorDetail)
		_, err := tx.Exec(r.Context(), `UPDATE vouchers SET sync_status = 'FAILED_DLQ', updated_at = NOW() WHERE id = $1`, voucherID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `
			INSERT INTO sync_dlq (company_id, voucher_id, app_sync_txn_id, error_code, error_detail, suggested_alias)
			VALUES ($1,$2,$3,$4,$5,NULLIF($6,''))
		`, companyID, voucherID, txnID, errCode, in.ErrorDetail, in.SuggestedAlias)
		return err
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	if in.Status != "SYNCED" {
		errCode := classifyTallyErrorCode(in.ErrorCode, in.ErrorDetail)
		haltTenantSync(r.Context(), s.Store.Pool, companyID, errCode, in.ErrorDetail, "CLOUD_TO_TALLY")
	}
	writeJSON(w, http.StatusOK, map[string]any{"app_sync_txn_id": txnID, "status": in.Status, "sync_halted": in.Status != "SYNCED"})
}

type syncPullDelta struct {
	CompanyID     string         `json:"company_id"`
	StreamName    string         `json:"stream_name"`
	AppSyncTxnID  string         `json:"app_sync_txn_id"`
	TallyRemoteID string         `json:"tally_remote_id"`
	TallyAlterID  int64          `json:"tally_alter_id"`
	FilterHash    string         `json:"filter_hash"`
	TallyNetAmt   float64        `json:"tally_net_amount"`
	TallySnapshot map[string]any `json:"tally_snapshot"`
}

func loadConflictPolicy(ctx context.Context, tx pgx.Tx, companyID string) map[string]string {
	policy := map[string]string{
		"ledger_master": "TALLY_WINS",
		"stock_rate":    "TALLY_WINS",
		"credit_limit":  "TALLY_WINS",
		"sales_order":   "QUARANTINE_COLLISION",
		"sales_invoice": "TALLY_WINS",
		"receipt":       "APP_WINS",
	}
	var raw []byte
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(conflict_priority_rules, '{}'::jsonb) FROM company_policies WHERE company_id = $1 LIMIT 1
	`, companyID).Scan(&raw); err == nil && len(raw) > 0 {
		var parsed map[string]string
		if json.Unmarshal(raw, &parsed) == nil {
			for k, v := range parsed {
				if strings.TrimSpace(v) != "" {
					policy[k] = strings.ToUpper(strings.TrimSpace(v))
				}
			}
		}
	}
	return policy
}

func snapStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if s := strings.TrimSpace(fmt.Sprint(v)); s != "" && s != "<nil>" {
				return s
			}
		}
	}
	return ""
}

func snapFloat(m map[string]any, keys ...string) float64 {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case float64:
			return t
		case int:
			return float64(t)
		case int64:
			return float64(t)
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
				return f
			}
		}
	}
	return 0
}

func snapInt(m map[string]any, keys ...string) int {
	return int(math.Round(snapFloat(m, keys...)))
}

type syncDeltaOutcome struct {
	StreamName  string `json:"stream_name"`
	AlterID     int64  `json:"alter_id"`
	Action      string `json:"action"`
	EntityID    string `json:"entity_id,omitempty"`
	Quarantined bool   `json:"quarantined"`
	ConflictID  string `json:"conflict_id,omitempty"`
}

func streamPolicyRule(policy map[string]string, stream string) string {
	switch strings.ToUpper(stream) {
	case "LEDGER_PARTY":
		return policy["ledger_master"]
	case "STOCK_ITEM":
		return policy["stock_rate"]
	case "VCH_SALES", "VCH_CREDIT_NOTE":
		return policy["sales_invoice"]
	case "VCH_RECEIPT":
		return policy["receipt"]
	case "VCH_SALES_ORDER":
		return policy["sales_order"]
	default:
		return policy["sales_order"]
	}
}

func applySyncDelta(ctx context.Context, tx pgx.Tx, companyID string, policy map[string]string, in syncPullDelta) (syncDeltaOutcome, error) {
	res := syncDeltaOutcome{
		StreamName: in.StreamName,
		AlterID:    in.TallyAlterID,
		Action:     "WATERMARK_ONLY",
	}
	resOut, err := applySyncDeltaInner(ctx, tx, companyID, policy, in, res)
	if err != nil || resOut.Quarantined {
		// Freeze stream watermark at previous AlterID when an item quarantines or errors
		return resOut, err
	}
	if sent, ok := in.TallySnapshot["fields"].(map[string]any); ok && resOut.EntityID != "" {
		table := map[string]string{"LEDGER_PARTY": "parties", "STOCK_ITEM": "stock_items"}[strings.ToUpper(in.StreamName)]
		if table != "" {
			strict := streamPolicyRule(policy, in.StreamName) == "QUARANTINE_COLLISION"
			if err := applyTallyFieldValues(ctx, tx, companyID, table, resOut.EntityID, sent, strict, in.TallyAlterID); err != nil {
				return resOut, err
			}
		}
	}
	switch strings.ToUpper(in.StreamName) {
	case "VCH_SALES_ORDER", "VCH_SALES":
		if sent, ok := in.TallySnapshot["fields"].(map[string]any); ok && resOut.EntityID != "" {
			if err := applyTallyOrderFields(ctx, tx, resOut.EntityID, sent); err != nil {
				return resOut, err
			}
		}
	}
	if figureStreams[strings.ToUpper(in.StreamName)] {
		return resOut, nil
	}
	if _, wmErr := tx.Exec(ctx, `
		INSERT INTO sync_stream_watermarks (company_id, stream_name, last_alter_id, filter_hash, updated_at)
		VALUES ($1, $2, $3, NULLIF($4,''), NOW())
		ON CONFLICT (company_id, stream_name)
		DO UPDATE SET last_alter_id = GREATEST(sync_stream_watermarks.last_alter_id, EXCLUDED.last_alter_id),
		              filter_hash = COALESCE(EXCLUDED.filter_hash, sync_stream_watermarks.filter_hash),
		              updated_at = NOW()
	`, companyID, in.StreamName, in.TallyAlterID, in.FilterHash); wmErr != nil {
		return resOut, wmErr
	}
	return resOut, nil
}

func applySyncDeltaInner(ctx context.Context, tx pgx.Tx, companyID string, policy map[string]string, in syncPullDelta, res syncDeltaOutcome) (syncDeltaOutcome, error) {

	snap := in.TallySnapshot
	if snap == nil {
		snap = map[string]any{}
	}
	rule := streamPolicyRule(policy, in.StreamName)

	switch strings.ToUpper(in.StreamName) {
	case "BALANCE", "STOCK":
		id, err := applyTallyFigure(ctx, tx, companyID, in, snap)
		if id != "" {
			res.EntityID, res.Action = id, "UPDATED_FIGURE"
		}
		return res, err

	case "BATCHES":
		id, err := saveTallyStock(ctx, tx, companyID, snap)
		if id != "" {
			res.EntityID, res.Action = id, "UPDATED_FIGURE"
		}
		return res, err

	case "LEDGER_PARTY":
		name := snapStr(snap, "name", "party_name", "LEDGERNAME")
		code := snapStr(snap, "party_code", "code", "PARENT", "guid")
		if code == "" && name != "" {
			code = "TL-" + strings.ToUpper(strings.ReplaceAll(name, " ", "-"))
			if len(code) > 28 {
				code = code[:28]
			}
			var err error
			if code, err = freeTallyCode(ctx, tx, "parties", "party_code", companyID, code, 28, in.TallyRemoteID, name); err != nil {
				return res, err
			}
		}
		if name == "" || code == "" {
			return res, nil
		}
		group := snapStr(snap, "ledger_group", "parent")
		if group == "" {
			group = "Sundry Debtors"
		}
		city := snapStr(snap, "city_name", "city")
		// No guesses here: these print on invoices. Blank until someone fills them in.
		area := snapStr(snap, "area_name", "area")
		phone := snapStr(snap, "phone", "mobile")
		gstin := snapStr(snap, "gstin")
		stateCode := snapStr(snap, "state_code")
		tallyState := stateCodeFor(snapStr(snap, "state_name"), gstin)
		if stateCode == "" {
			stateCode = tallyState
		}
		if stateCode == "" { // Tally does not say: assume the seller's own state
			_ = tx.QueryRow(ctx, `SELECT state_code FROM companies WHERE id = $1`, companyID).Scan(&stateCode)
		}
		creditLimit := snapFloat(snap, "credit_limit")
		// Tally shows what a customer owes as a debit, which is negative.
		openDue := -snapFloat(snap, "closing_balance")
		if _, ok := snap["open_due"]; ok {
			openDue = snapFloat(snap, "open_due")
		}

		// Link to a customer we already have instead of creating a duplicate: first
		// by Tally GUID, then a customer created in OrderBeat with the same name.
		var linkedCode string
		if lerr := tx.QueryRow(ctx, `
			SELECT party_code FROM parties
			WHERE company_id = $1 AND (
				(NULLIF($2,'') IS NOT NULL AND tally_guid = $2) OR
				(tally_guid IS NULL AND lower(name) = lower($3)))
			ORDER BY (tally_guid IS NOT NULL) DESC LIMIT 1
		`, companyID, in.TallyRemoteID, name).Scan(&linkedCode); lerr == nil {
			code = linkedCode
		}

		var existingID string
		if err := tx.QueryRow(ctx, `
			SELECT id::text FROM parties WHERE company_id = $1 AND party_code = $2
		`, companyID, code).Scan(&existingID); err == nil {
			if rule == "APP_WINS" {
				res.EntityID = existingID
				res.Action = "SKIPPED_APP_WINS"
				return res, nil
			}
			// Two-way editing: compare field by field with what both sides last agreed.
			tally := map[string]string{"name": name, "ledger_group": group}
			if snapStr(snap, "phone", "mobile") != "" {
				tally["phone"] = phone
			}
			if _, ok := snap["gstin"]; ok {
				tally["gstin"] = gstin
			}
			if _, ok := snap["credit_limit"]; ok && !strings.EqualFold(policy["credit_limit"], "APP_WINS") {
				tally["credit_limit"] = normField(partySyncFields[4], creditLimit)
			}
			mres, err := applyTallyToMaster(ctx, tx, companyID, "parties", existingID, tally, rule == "QUARANTINE_COLLISION", in.TallyRemoteID, in.TallyAlterID)
			if err != nil {
				return res, err
			}
			// The state decides the GST charged: follow Tally unless it was edited here.
			if tallyState != "" {
				if _, err := tx.Exec(ctx, `UPDATE parties SET state_code = $2 WHERE id = $1 AND state_code <> $2 AND tally_status = 'IN_TALLY'`, existingID, tallyState); err != nil {
					return res, err
				}
			}
			// Balance due is Tally's alone.
			if _, ok := snap["closing_balance"]; ok {
				if err := setBalance(ctx, tx, existingID, openDue); err != nil {
					return res, err
				}
			}
			res.EntityID = existingID
			res.Action = "UPSERTED_PARTY"
			if len(mres.Conflicts) > 0 {
				res.Action = "NEEDS_REVIEW"
			}
			return res, nil
		}

		baseline, _ := json.Marshal(map[string]string{
			"name": name, "ledger_group": group, "phone": phone, "gstin": gstin,
			"credit_limit": normField(partySyncFields[4], creditLimit),
		})
		var outID string
		if err := tx.QueryRow(ctx, `
			INSERT INTO parties (id, company_id, party_code, name, ledger_group, city_name, area_name, phone, gstin, state_code,
			                     credit_limit, open_due, tally_guid, tally_name, tally_baseline)
			VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,''),NULLIF($9,''),$10,$11,$12,NULLIF($13,''),$4,$14::jsonb)
			RETURNING id::text
		`, uuid.NewString(), companyID, code, name, group, city, area, phone, gstin, stateCode, creditLimit, openDue,
			in.TallyRemoteID, string(baseline)).Scan(&outID); err != nil {
			return res, err
		}
		res.EntityID = outID
		res.Action = "UPSERTED_PARTY"
		return res, nil

	case "UNIT":
		name := snapStr(snap, "name")
		if name == "" {
			return res, nil
		}
		isSimple := true
		if v, ok := snap["is_simple"].(bool); ok {
			isSimple = v
		}
		first := snapStr(snap, "first_unit")
		second := snapStr(snap, "second_unit")
		conv := snapFloat(snap, "conversion")
		if !isSimple && (second == "" || conv <= 0) {
			isSimple = true
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO tally_units (company_id, name, is_simple, first_unit, second_unit, conversion)
			VALUES ($1,$2,$3,NULLIF($4,''),NULLIF($5,''),NULLIF($6,0))
			ON CONFLICT (company_id, name) DO UPDATE SET
				is_simple = EXCLUDED.is_simple, first_unit = EXCLUDED.first_unit,
				second_unit = EXCLUDED.second_unit, conversion = EXCLUDED.conversion
		`, companyID, name, isSimple, first, second, conv); err != nil {
			return res, err
		}
		res.Action = "UPSERTED_UNIT"
		return res, nil

	case "STOCK_ITEM":
		sku := snapStr(snap, "sku", "code")
		name := snapStr(snap, "name", "item_name")
		if sku == "" && name != "" {
			sku = strings.ToUpper(strings.ReplaceAll(name, " ", "-"))
			if len(sku) > 32 {
				sku = sku[:32]
			}
			var err error
			if sku, err = freeTallyCode(ctx, tx, "stock_items", "sku", companyID, sku, 32, in.TallyRemoteID, name); err != nil {
				return res, err
			}
		}
		if sku == "" || name == "" {
			return res, nil
		}
		group := snapStr(snap, "stock_group", "parent")
		if group == "" {
			group = "General"
		}
		hsn := snapStr(snap, "hsn_code", "hsn")
		gstRate := snapFloat(snap, "gst_rate")
		boxQty := snapInt(snap, "box_qty")
		if boxQty <= 0 {
			boxQty = 1
		}
		rate := snapFloat(snap, "wholesale_rate", "rate")

		// Same linking as customers: Tally GUID first, then an OrderBeat item with the same name.
		var linkedSKU string
		if lerr := tx.QueryRow(ctx, `
			SELECT sku FROM stock_items
			WHERE company_id = $1 AND (
				(NULLIF($2,'') IS NOT NULL AND tally_guid = $2) OR
				(tally_guid IS NULL AND lower(name) = lower($3)))
			ORDER BY (tally_guid IS NOT NULL) DESC LIMIT 1
		`, companyID, in.TallyRemoteID, name).Scan(&linkedSKU); lerr == nil {
			sku = linkedSKU
		}

		var outID string
		if err := tx.QueryRow(ctx, `
			SELECT id::text FROM stock_items WHERE company_id = $1 AND sku = $2
		`, companyID, sku).Scan(&outID); err == nil {
			if rule == "APP_WINS" {
				res.EntityID = outID
				res.Action = "SKIPPED_APP_WINS"
				return res, nil
			}
			tally := map[string]string{"name": name, "stock_group": group}
			if _, ok := snap["hsn_code"]; ok {
				tally["hsn_code"] = hsn
			}
			if _, ok := snap["gst_rate"]; ok {
				tally["gst_rate"] = normField(itemSyncFields[3], gstRate)
			}
			if _, ok := snap["wholesale_rate"]; ok {
				tally["wholesale_rate"] = normField(itemSyncFields[4], rate)
			}
			mres, err := applyTallyToMaster(ctx, tx, companyID, "stock_items", outID, tally, rule == "QUARANTINE_COLLISION", in.TallyRemoteID, in.TallyAlterID)
			if err != nil {
				return res, err
			}
			if len(mres.Conflicts) > 0 {
				res.Action = "NEEDS_REVIEW"
			}
		} else {
			baseline, _ := json.Marshal(map[string]string{
				"name": name, "stock_group": group, "hsn_code": hsn,
				"gst_rate": normField(itemSyncFields[3], gstRate), "wholesale_rate": normField(itemSyncFields[4], rate),
			})
			if err := tx.QueryRow(ctx, `
				INSERT INTO stock_items (id, company_id, sku, name, stock_group, hsn_code, gst_rate, box_qty, wholesale_rate,
				                         tally_guid, tally_name, tally_baseline)
				VALUES ($1,$2,$3,$4,$5,NULLIF($6,''),$7,$8,$9,NULLIF($10,''),$4,$11::jsonb)
				RETURNING id::text
			`, uuid.NewString(), companyID, sku, name, group, hsn, gstRate, boxQty, rate, in.TallyRemoteID, string(baseline)).Scan(&outID); err != nil {
				return res, err
			}
		}
		// Units: only when the agent sent them (older agents do not), so existing
		// ladders are never reset to a guess.
		if tallyBase := snapStr(snap, "base_units"); tallyBase != "" {
			masters, err := loadTallyUnits(ctx, tx, companyID)
			if err != nil {
				return res, err
			}
			ladder := units.FromTally(units.TallyItemUnits{
				BaseUnits:   tallyBase,
				AltUnits:    snapStr(snap, "alt_units"),
				Denominator: snapFloat(snap, "denominator"),
				Conversion:  snapFloat(snap, "conversion"),
			}, masters)
			rateUnit := units.TallyRateUnit(tallyBase, masters, ladder.Units[0].Name)
			if err := saveItemLadder(ctx, tx, companyID, outID, ladder, rateUnit, tallyBase); err != nil {
				return res, err
			}
		}
		if rates, ok := snap["rates"].([]any); ok {
			if err := saveTallyRates(ctx, tx, companyID, outID, rates); err != nil {
				return res, err
			}
		}
		// Cost price is Tally's (item 30: margin shown to reps).
		if c := snapFloat(snap, "cost_rate"); c > 0 {
			if _, err := tx.Exec(ctx, `UPDATE stock_items SET cost_rate = $2 WHERE id = $1`, outID, c); err != nil {
				return res, err
			}
		}
		res.EntityID = outID
		if res.Action != "NEEDS_REVIEW" {
			res.Action = "UPSERTED_ITEM"
		}
		return res, nil

	case "STOCK_BATCH":
		sku := snapStr(snap, "sku")
		batchCode := snapStr(snap, "batch_code")
		godown := snapStr(snap, "godown_name", "godown")
		if godown == "" {
			godown = "Main Godown"
		}
		avail := snapInt(snap, "available_boxes", "boxes")
		if sku == "" || batchCode == "" {
			return res, nil
		}
		var itemID string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM stock_items WHERE company_id = $1 AND sku = $2`, companyID, sku).Scan(&itemID); err != nil {
			res.Action = "SKIPPED_UNKNOWN_SKU"
			return res, nil
		}
		var outID string
		if err := tx.QueryRow(ctx, `
			INSERT INTO stock_batches (id, company_id, item_id, godown_name, batch_code, available_boxes, reserved_boxes)
			VALUES ($1,$2,$3,$4,$5,$6,0)
			ON CONFLICT (company_id, item_id, godown_name, batch_code) DO UPDATE SET
				available_boxes = EXCLUDED.available_boxes
			RETURNING id::text
		`, uuid.NewString(), companyID, itemID, godown, batchCode, avail).Scan(&outID); err != nil {
			return res, err
		}
		res.EntityID = outID
		res.Action = "UPSERTED_BATCH"
		return res, nil
	}

	// Voucher streams: VCH_SALES_ORDER, VCH_SALES, VCH_RECEIPT (and legacy AppSyncTxnID reconciliation)
	if in.AppSyncTxnID != "" || in.TallyRemoteID != "" {
		var vID, vNum, txnID string
		var appNet float64
		vType := tallyVoucherTypes[strings.ToUpper(in.StreamName)]
		if vType == "" {
			vType = "SALES_ORDER"
		}
		err := tx.QueryRow(ctx, `
			SELECT id::text, voucher_number, net_amount, app_sync_txn_id
			FROM vouchers
			WHERE company_id = $1 AND (($2 <> '' AND app_sync_txn_id = $2) OR ($3 <> '' AND (tally_remote_id = $3 OR app_sync_txn_id IN ($3, 'TALLY-' || $3)))
				-- One made here whose reference Tally did not keep: our numbers are our own.
				OR ($4 <> '' AND voucher_type = $5 AND (voucher_number = $4 OR tally_number = $4) AND sync_status = 'SYNCED' AND app_sync_txn_id NOT LIKE 'TALLY-%'))
			ORDER BY (app_sync_txn_id = $2 OR tally_remote_id = $3) DESC NULLS LAST LIMIT 1
		`, companyID, in.AppSyncTxnID, in.TallyRemoteID, snapStr(snap, "voucher_number"), vType).Scan(&vID, &vNum, &appNet, &txnID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return res, err
		}
		if err == nil && strings.HasPrefix(txnID, "TALLY-") && snapStr(snap, "voucher_number") != "" {
			// Entered in Tally: OrderBeat only follows.
			res.EntityID, res.Action = vID, "UPDATED_TALLY_VOUCHER"
			_, err := saveTallyVoucher(ctx, tx, companyID, vType, vID, in, snap)
			return res, err
		}
		if err == nil && in.TallyNetAmt > 0 && math.Abs(appNet-in.TallyNetAmt) > 0.01 {
			switch rule {
			case "TALLY_WINS":
				if _, upErr := tx.Exec(ctx, `
					UPDATE vouchers
					SET net_amount = $2, tally_remote_id = COALESCE(NULLIF($3,''), tally_remote_id),
					    tally_alter_id = GREATEST(COALESCE(tally_alter_id, 0), $4),
					    sync_status = 'SYNCED', updated_at = NOW()
					WHERE id = $1
				`, vID, in.TallyNetAmt, in.TallyRemoteID, in.TallyAlterID); upErr != nil {
					return res, upErr
				}
				_ = db.LogAudit(ctx, tx, companyID, "", "TALLY_OVERWRITE_APP", "VOUCHER", vID, map[string]any{
					"old_net_amount": appNet,
					"new_net_amount": in.TallyNetAmt,
					"stream":         in.StreamName,
				})
				res.EntityID = vID
				res.Action = "UPDATED_TALLY_WINS"
				return res, nil
			case "APP_WINS":
				if _, upErr := tx.Exec(ctx, `
					UPDATE vouchers SET sync_status = 'QUEUED_OUTBOX', updated_at = NOW() WHERE id = $1
				`, vID); upErr != nil {
					return res, upErr
				}
				res.EntityID = vID
				res.Action = "KEPT_APP_WINS"
				return res, nil
			default: // QUARANTINE_COLLISION
				res.Quarantined = true
				res.ConflictID = uuid.NewString()
				res.EntityID = vID
				res.Action = "QUARANTINED"
				appSnap, _ := json.Marshal(map[string]any{"voucher_number": vNum, "net_amount": appNet})
				tallySnap, _ := json.Marshal(snap)
				txn := in.AppSyncTxnID
				if txn == "" {
					txn = vNum
				}
				if _, upErr := tx.Exec(ctx, `
					UPDATE vouchers SET workflow_state = 'QUARANTINED', sync_status = 'CONFLICT', updated_at = NOW() WHERE id = $1
				`, vID); upErr != nil {
					return res, upErr
				}
				_, insErr := tx.Exec(ctx, `
					INSERT INTO sync_conflicts (id, company_id, voucher_id, app_sync_txn_id, tally_remote_id, tally_alter_id, reason_summary, app_snapshot, tally_snapshot)
					VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9::jsonb)
				`, res.ConflictID, companyID, vID, txn, in.TallyRemoteID, in.TallyAlterID,
					fmt.Sprintf("Concurrent financial mismatch: App ₹%.2f vs Tally ₹%.2f", appNet, in.TallyNetAmt),
					string(appSnap), string(tallySnap))
				return res, insErr
			}
		}

		if err == nil {
			res.EntityID = vID
			// Keep up with the number Tally has it under, which may change there.
			if n := snapStr(snap, "voucher_number"); n != "" {
				if _, err := tx.Exec(ctx, `UPDATE vouchers SET tally_number = $2 WHERE id::text = $1 AND tally_number IS DISTINCT FROM $2`, vID, n); err != nil {
					return res, err
				}
			}
			return res, markCancelledInTally(ctx, tx, vID, snap)
		}
		if snapStr(snap, "voucher_number") != "" {
			id, err := saveTallyVoucher(ctx, tx, companyID, vType, "", in, snap)
			if err != nil {
				return res, err
			}
			res.EntityID = id
			res.Action = "UPSERTED_TALLY_VOUCHER"
		}
	}
	return res, nil
}

// handleSyncPull ingests Tally delta records (masters + vouchers) from AGENT_LAN and applies conflict_priority_rules.
func (s *Server) handleSyncPull(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CompanyID     string          `json:"company_id"`
		StreamName    string          `json:"stream_name"`
		AppSyncTxnID  string          `json:"app_sync_txn_id"`
		TallyRemoteID string          `json:"tally_remote_id"`
		TallyAlterID  int64           `json:"tally_alter_id"`
		FilterHash    string          `json:"filter_hash"`
		TallyNetAmt   float64         `json:"tally_net_amount"`
		TallySnapshot map[string]any  `json:"tally_snapshot"`
		Items         []syncPullDelta `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	companyID, ok := s.resolveAgentCompany(r, in.CompanyID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid agent token")
		return
	}
	deltas := in.Items
	if len(deltas) == 0 && in.StreamName != "" {
		deltas = []syncPullDelta{{
			CompanyID:     companyID,
			StreamName:    in.StreamName,
			AppSyncTxnID:  in.AppSyncTxnID,
			TallyRemoteID: in.TallyRemoteID,
			TallyAlterID:  in.TallyAlterID,
			FilterHash:    in.FilterHash,
			TallyNetAmt:   in.TallyNetAmt,
			TallySnapshot: in.TallySnapshot,
		}}
	}
	if len(deltas) == 0 {
		writeError(w, http.StatusBadRequest, "stream_name or items required")
		return
	}

	halt := loadSyncHaltState(r.Context(), s.Store.Pool, s.Store, companyID)
	hasVoucherDelta := false
	for _, d := range deltas {
		if !strings.EqualFold(d.StreamName, "LEDGER_PARTY") &&
			!strings.EqualFold(d.StreamName, "STOCK_ITEM") &&
			!strings.EqualFold(d.StreamName, "UNIT") &&
			!figureStreams[strings.ToUpper(d.StreamName)] &&
			!strings.EqualFold(d.StreamName, "STOCK_BATCH") {
			hasVoucherDelta = true
			break
		}
	}
	if halt.Halted && hasVoucherDelta {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":       "SYNC_HALTED",
			"sync_halted": true,
			"halt_code":   halt.Code,
			"halt_reason": halt.Reason,
			"halt_source": halt.Source,
		})
		return
	}

	var outcomes []syncDeltaOutcome
	var haltCode, haltReason string
	err := s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		policy := loadConflictPolicy(r.Context(), tx, companyID)
		for _, d := range deltas {
			if d.StreamName == "" {
				continue
			}
			out, err := applySyncDelta(r.Context(), tx, companyID, policy, d)
			if err != nil {
				haltCode = "PULL_EXCEPTION"
				haltReason = err.Error()
				return err
			}
			outcomes = append(outcomes, out)
			if out.Quarantined {
				haltCode = "FINANCIAL_COLLISION"
				haltReason = fmt.Sprintf("Conflict quarantined on %s (AlterID %d) — sync halted until resolved in UI", d.StreamName, d.TallyAlterID)
				break // Stop processing further voucher deltas on conflict
			}
		}
		return nil
	})
	if err != nil {
		if haltCode == "" {
			haltCode = "PULL_EXCEPTION"
			haltReason = err.Error()
		}
		haltTenantSync(r.Context(), s.Store.Pool, companyID, haltCode, haltReason, "TALLY_TO_CLOUD")
		s.internalError(w, r, err)
		return
	}
	if haltCode != "" {
		haltTenantSync(r.Context(), s.Store.Pool, companyID, haltCode, haltReason, "TALLY_TO_CLOUD")
	}
	if len(in.Items) == 0 && len(outcomes) == 1 {
		writeJSON(w, http.StatusOK, map[string]any{
			"stream_name": outcomes[0].StreamName,
			"alter_id":    outcomes[0].AlterID,
			"action":      outcomes[0].Action,
			"entity_id":   outcomes[0].EntityID,
			"quarantined": outcomes[0].Quarantined,
			"conflict_id": outcomes[0].ConflictID,
			"sync_halted": haltCode != "",
			"halt_reason": haltReason,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"results":     outcomes,
		"count":       len(outcomes),
		"sync_halted": haltCode != "",
		"halt_reason": haltReason,
	})
}

func (s *Server) handleSyncHalt(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CompanyID      string `json:"company_id"`
		AppSyncTxnID   string `json:"app_sync_txn_id"`
		ErrorCode      string `json:"error_code"`
		ErrorDetail    string `json:"error_detail"`
		SuggestedAlias string `json:"suggested_alias"`
		Source         string `json:"source"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	companyID, ok := s.resolveAgentCompany(r, in.CompanyID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid agent token")
		return
	}
	code := classifyTallyErrorCode(in.ErrorCode, in.ErrorDetail)
	source := strings.TrimSpace(in.Source)
	if source == "" {
		source = "TALLY_TO_CLOUD"
	}
	txnID := strings.TrimSpace(in.AppSyncTxnID)
	if txnID == "" {
		txnID = "AGENT-" + uuid.NewString()[:8]
	}
	_ = s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			INSERT INTO sync_dlq (company_id, app_sync_txn_id, error_code, error_detail, suggested_alias, status)
			VALUES ($1,$2,$3,$4,NULLIF($5,''),'FAILED_DLQ')
		`, companyID, txnID, code, in.ErrorDetail, in.SuggestedAlias)
		return err
	})
	haltTenantSync(r.Context(), s.Store.Pool, companyID, code, in.ErrorDetail, source)
	writeJSON(w, http.StatusOK, map[string]any{"sync_halted": true, "halt_code": code, "halt_source": source})
}

func (s *Server) handleSyncResume(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !canManageSync(claims) {
		writeError(w, http.StatusForbidden, "sync permission required")
		return
	}
	var openConflicts, failedDLQ int
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM sync_conflicts WHERE sync_conflicts.company_id = $1 AND resolution_status = 'OPEN'`, claims.CompanyID).Scan(&openConflicts); err != nil {
			return err
		}
		if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM sync_dlq WHERE sync_dlq.company_id = $1 AND status = 'FAILED_DLQ'`, claims.CompanyID).Scan(&failedDLQ); err != nil {
			return err
		}
		if openConflicts > 0 || failedDLQ > 0 {
			return nil
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "SYNC_RESUMED", "COMPANY", claims.CompanyID, map[string]any{
			"resumed_by": claims.UserID,
		})
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if openConflicts > 0 || failedDLQ > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":                "UNRESOLVED_SYNC_ITEMS",
			"message":              fmt.Sprintf("Resolve %d open conflict(s) and %d failed DLQ exception(s) before resuming sync.", openConflicts, failedDLQ),
			"open_conflicts_count": openConflicts,
			"failed_dlq_count":     failedDLQ,
		})
		return
	}
	_, err = s.Store.Pool.Exec(r.Context(), `
		UPDATE companies
		SET sync_halted = FALSE, sync_halt_code = NULL, sync_halt_reason = NULL, sync_halt_source = NULL, sync_halted_at = NULL
		WHERE id = $1
	`, claims.CompanyID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sync_halted": false, "status": "RESUMED"})
}

// numberMatters: invoices and credit notes, whose number is the legal one.
// Tally numbering orders and receipts itself is expected.
func numberMatters(voucherType string) bool {
	return voucherType == "SALES_INVOICE" || voucherType == "CREDIT_NOTE"
}

// handleListRenumbered lists invoices and credit notes Tally saved under a
// different number.
func (s *Server) handleListRenumbered(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type item struct {
		ID            string `json:"id"`
		VoucherType   string `json:"voucher_type"`
		VoucherNumber string `json:"voucher_number"`
		TallyNumber   string `json:"tally_number"`
		VoucherDate   string `json:"voucher_date"`
		PartyName     string `json:"party_name"`
	}
	out := []item{}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT v.id::text, v.voucher_type, v.voucher_number, v.tally_number, v.voucher_date::text, COALESCE(p.name, '')
			FROM vouchers v LEFT JOIN parties p ON p.id = v.party_id
			WHERE v.voucher_type IN ('SALES_INVOICE', 'CREDIT_NOTE') AND v.tally_number IS NOT NULL
			  AND v.tally_number <> v.voucher_number AND v.app_sync_txn_id NOT LIKE 'TALLY-%'
			  AND v.workflow_state <> 'CANCELLED'
			ORDER BY v.voucher_date DESC, v.voucher_number DESC LIMIT 100
		`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var it item
			if err := rows.Scan(&it.ID, &it.VoucherType, &it.VoucherNumber, &it.TallyNumber, &it.VoucherDate, &it.PartyName); err != nil {
				return err
			}
			out = append(out, it)
		}
		return rows.Err()
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleListDLQ(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type dlqDTO struct {
		ID             string `json:"id"`
		AppSyncTxnID   string `json:"app_sync_txn_id"`
		ErrorCode      string `json:"error_code"`
		ErrorDetail    string `json:"error_detail"`
		SuggestedAlias string `json:"suggested_alias"`
		RetryCount     int    `json:"retry_count"`
		Status         string `json:"status"`
	}
	var out []dlqDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT id::text, app_sync_txn_id, error_code, error_detail, COALESCE(suggested_alias,''), retry_count, status
			FROM sync_dlq
			WHERE sync_dlq.company_id = $1
			ORDER BY (status = 'FAILED_DLQ') DESC, created_at DESC LIMIT 100
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d dlqDTO
			if err := rows.Scan(&d.ID, &d.AppSyncTxnID, &d.ErrorCode, &d.ErrorDetail, &d.SuggestedAlias, &d.RetryCount, &d.Status); err != nil {
				return err
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleRetryDLQ(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !canManageSync(claims) {
		writeError(w, http.StatusForbidden, "sync permission required")
		return
	}
	dlqID := r.PathValue("id")
	var nextStatus string
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var voucherID string
		if err := tx.QueryRow(r.Context(), `
			SELECT COALESCE(voucher_id::text, '') FROM sync_dlq WHERE id = $1
		`, dlqID).Scan(&voucherID); err != nil {
			return fmt.Errorf("dlq entry not found")
		}
		nextStatus = "RESOLVED"
		if voucherID != "" {
			nextStatus = "RETRY_QUEUED"
			_, _ = tx.Exec(r.Context(), `
				UPDATE vouchers SET sync_status = 'QUEUED_OUTBOX', updated_at = NOW() WHERE id = $1
			`, voucherID)
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE sync_dlq SET status = $2, retry_count = retry_count + 1, updated_at = NOW() WHERE id = $1
		`, dlqID, nextStatus); err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "DLQ_RETRY_QUEUED", "SYNC_DLQ", dlqID, map[string]any{"status": nextStatus})
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dlq_id": dlqID, "status": nextStatus})
}

var errCompanyNotFound = errors.New("company not found in your workspace")

func isValidTenantRole(role string) bool {
	switch role {
	case "FIELD_REP", "DELIVERY_EXEC", "SALES_MGR", "ACCOUNTANT", "WAREHOUSE", "ADMIN":
		return true
	default:
		return false
	}
}

func (s *Server) handleAdminPolicies(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if r.Method == http.MethodPut {
		if claims.Role != "ADMIN" && !claims.CanManageSync {
			writeError(w, http.StatusForbidden, "admin or tally sync permission required")
			return
		}
		var in struct {
			GeofenceRadiusM        int  `json:"geofence_radius_m"`
			EnforceGeofenceBlock   bool `json:"enforce_geofence_block"`
			RequireShopClosedPhoto bool `json:"require_shop_closed_photo"`
			// Rep-created customers wait for approval before going to Tally. Optional:
			// left unchanged when not sent.
			RequireCustomerApproval *bool          `json:"require_customer_approval"`
			WALRetentionHours       int            `json:"wal_retention_hours"`
			ConflictPreset          string         `json:"conflict_preset"`
			ConflictPriorityRules   map[string]any `json:"conflict_priority_rules"`
			LedgerMappings          map[string]any `json:"ledger_mappings"`
			VoucherMappings         any            `json:"voucher_mappings"`
			IncludedGroups          any            `json:"included_groups"`
			TallyCompanyGUID        *string        `json:"tally_company_guid"`
			LegalName               *string        `json:"legal_name"`
			CompanyGSTIN            *string        `json:"company_gstin"`
			CompanyAddress          *string        `json:"company_address"`
			StateCode               *string        `json:"state_code"`
			LogoURL                 *string        `json:"logo_url"`
			BrandColor              *string        `json:"brand_color"`
			BrandTagline            *string        `json:"brand_tagline"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json")
			return
		}
		if in.GeofenceRadiusM <= 0 {
			in.GeofenceRadiusM = 150
		}
		if in.WALRetentionHours <= 0 {
			in.WALRetentionHours = 72
		}
		if in.LedgerMappings == nil && (in.VoucherMappings != nil || in.IncludedGroups != nil || in.LogoURL != nil || in.BrandColor != nil || in.BrandTagline != nil) {
			in.LedgerMappings = map[string]any{}
		}
		if in.LedgerMappings != nil {
			if in.VoucherMappings != nil {
				in.LedgerMappings["_voucher_mappings"] = in.VoucherMappings
			}
			if in.IncludedGroups != nil {
				in.LedgerMappings["_included_groups"] = in.IncludedGroups
			}
			if claims.Role == "ADMIN" && (in.LogoURL != nil || in.BrandColor != nil || in.BrandTagline != nil) {
				in.LedgerMappings["_branding"] = map[string]string{
					"logo_url":      derefTrim(in.LogoURL),
					"brand_color":   derefTrim(in.BrandColor),
					"brand_tagline": derefTrim(in.BrandTagline),
				}
			}
		}
		rulesJSON, _ := json.Marshal(in.ConflictPriorityRules)
		ledgerJSON, _ := json.Marshal(in.LedgerMappings)
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			if claims.Role != "ADMIN" {
				// Delegated tally sync users can only save when tally_sync flag is enabled and license not expired.
				flagOn := isTallySyncFlagEnabledTx(r.Context(), tx, claims.CompanyID)
				lic := loadTallySyncLicenseTx(r.Context(), tx, claims.CompanyID, flagOn)
				if !lic.Enabled || lic.Expired {
					return fmt.Errorf("tally sync is disabled or license expired for this tenant")
				}
			}
			if claims.Role == "ADMIN" {
				_, err := tx.Exec(r.Context(), `
					UPDATE company_policies
					SET geofence_radius_m = $2,
					    enforce_geofence_block = $3,
					    require_shop_closed_photo = $4,
					    wal_retention_hours = $5,
					    conflict_preset = COALESCE(NULLIF($6,''), conflict_preset),
					    conflict_priority_rules = COALESCE(NULLIF($7,'null')::jsonb, conflict_priority_rules),
					    ledger_mappings = COALESCE(NULLIF($8,'null')::jsonb, ledger_mappings),
					    updated_at = NOW()
					WHERE company_id = $1
				`, claims.CompanyID, in.GeofenceRadiusM, in.EnforceGeofenceBlock, in.RequireShopClosedPhoto, in.WALRetentionHours, in.ConflictPreset, string(rulesJSON), string(ledgerJSON))
				if err != nil {
					return err
				}
				if in.RequireCustomerApproval != nil {
					if _, err := tx.Exec(r.Context(), `
						UPDATE company_policies SET require_customer_approval = $2 WHERE company_id = $1
					`, claims.CompanyID, *in.RequireCustomerApproval); err != nil {
						return err
					}
				}
				if in.TallyCompanyGUID != nil || in.LegalName != nil || in.CompanyGSTIN != nil || in.CompanyAddress != nil || in.StateCode != nil {
					if _, err := tx.Exec(r.Context(), `
						UPDATE companies
						SET tally_company_guid = COALESCE(NULLIF($2,''), tally_company_guid),
						    legal_name = COALESCE(NULLIF($3,''), legal_name),
						    company_gstin = COALESCE(NULLIF($4,''), company_gstin),
						    company_address = COALESCE(NULLIF($5,''), company_address),
						    state_code = COALESCE(NULLIF($6,''), state_code)
						WHERE id = $1
					`, claims.CompanyID, derefTrim(in.TallyCompanyGUID), derefTrim(in.LegalName), derefTrim(in.CompanyGSTIN), derefTrim(in.CompanyAddress), derefTrim(in.StateCode)); err != nil {
						return err
					}
				}
			} else {
				_, err := tx.Exec(r.Context(), `
					UPDATE company_policies
					SET wal_retention_hours = $2,
					    conflict_preset = COALESCE(NULLIF($3,''), conflict_preset),
					    conflict_priority_rules = COALESCE(NULLIF($4,'null')::jsonb, conflict_priority_rules),
					    ledger_mappings = COALESCE(NULLIF($5,'null')::jsonb, ledger_mappings),
					    updated_at = NOW()
					WHERE company_id = $1
				`, claims.CompanyID, in.WALRetentionHours, in.ConflictPreset, string(rulesJSON), string(ledgerJSON))
				if err != nil {
					return err
				}
			}
			return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "POLICIES_UPDATED", "COMPANY_POLICY", claims.CompanyID, in)
		})
		if err != nil {
			s.clientError(w, r, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "UPDATED"})
		return
	}

	var radius, walHours int
	var enforceGeo, reqPhoto, reqApproval bool
	var preset, legalName, wsCode, tallyGUID, compGSTIN, compAddr, stateCode string
	var rulesRaw, ledgerRaw json.RawMessage
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_ = tx.QueryRow(r.Context(), `
			SELECT legal_name, COALESCE(workspace_code, code), COALESCE(tally_company_guid, ''),
			       COALESCE(company_gstin, ''), COALESCE(company_address, ''), COALESCE(state_code, '29')
			FROM companies WHERE id = $1
		`, claims.CompanyID).Scan(&legalName, &wsCode, &tallyGUID, &compGSTIN, &compAddr, &stateCode)
		return tx.QueryRow(r.Context(), `
			SELECT geofence_radius_m, enforce_geofence_block, require_shop_closed_photo,
			       COALESCE(wal_retention_hours, 72), conflict_preset, conflict_priority_rules, ledger_mappings,
			       require_customer_approval
			FROM company_policies WHERE company_id = $1
		`, claims.CompanyID).Scan(&radius, &enforceGeo, &reqPhoto, &walHours, &preset, &rulesRaw, &ledgerRaw, &reqApproval)
	})
	if err != nil {
		writeError(w, http.StatusNotFound, "policies not found")
		return
	}
	var voucherMappings any
	var includedGroups any
	var logoURL, brandColor, brandTagline string
	ledgerMap := map[string]any{}
	if len(ledgerRaw) > 0 && json.Unmarshal(ledgerRaw, &ledgerMap) == nil {
		if vm, ok := ledgerMap["_voucher_mappings"]; ok {
			voucherMappings = vm
			delete(ledgerMap, "_voucher_mappings")
		}
		if ig, ok := ledgerMap["_included_groups"]; ok {
			includedGroups = ig
			delete(ledgerMap, "_included_groups")
		}
		if br, ok := ledgerMap["_branding"].(map[string]any); ok {
			logoURL, _ = br["logo_url"].(string)
			brandColor, _ = br["brand_color"].(string)
			brandTagline, _ = br["brand_tagline"].(string)
			delete(ledgerMap, "_branding")
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"company_id":                claims.CompanyID,
		"legal_name":                legalName,
		"workspace_code":            wsCode,
		"tally_company_guid":        tallyGUID,
		"company_gstin":             compGSTIN,
		"company_address":           compAddr,
		"state_code":                stateCode,
		"logo_url":                  logoURL,
		"brand_color":               brandColor,
		"brand_tagline":             brandTagline,
		"geofence_radius_m":         radius,
		"enforce_geofence_block":    enforceGeo,
		"require_shop_closed_photo": reqPhoto,
		"require_customer_approval": reqApproval,
		"wal_retention_hours":       walHours,
		"conflict_preset":           preset,
		"conflict_priority_rules":   rulesRaw,
		"ledger_mappings":           ledgerMap,
		"voucher_mappings":          voucherMappings,
		"included_groups":           includedGroups,
	})
}

func (s *Server) handleTenantBranding(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var legalName, wsCode string
	var ledgerRaw []byte
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_ = tx.QueryRow(r.Context(), `
			SELECT legal_name, COALESCE(workspace_code, code, '')
			FROM companies WHERE id = $1
		`, claims.CompanyID).Scan(&legalName, &wsCode)
		return tx.QueryRow(r.Context(), `SELECT COALESCE(ledger_mappings, '{}'::jsonb) FROM company_policies WHERE company_id = $1`, claims.CompanyID).Scan(&ledgerRaw)
	})
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"company_id":     claims.CompanyID,
			"legal_name":     legalName,
			"workspace_code": wsCode,
		})
		return
	}
	var logoURL, brandColor, brandTagline string
	ledgerMap := map[string]any{}
	if len(ledgerRaw) > 0 && json.Unmarshal(ledgerRaw, &ledgerMap) == nil {
		if br, ok := ledgerMap["_branding"].(map[string]any); ok {
			logoURL, _ = br["logo_url"].(string)
			brandColor, _ = br["brand_color"].(string)
			brandTagline, _ = br["brand_tagline"].(string)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"company_id":     claims.CompanyID,
		"legal_name":     legalName,
		"workspace_code": wsCode,
		"logo_url":       logoURL,
		"brand_color":    brandColor,
		"brand_tagline":  brandTagline,
	})
}

func derefTrim(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if r.Method == http.MethodPost {
		if claims.Role != "ADMIN" {
			writeError(w, http.StatusForbidden, "admin role required")
			return
		}
		var in struct {
			FullName      string `json:"full_name"`
			PhoneE164     string `json:"phone_e164"`
			Email         string `json:"email"`
			Role          string `json:"role"`
			CanManageSync bool   `json:"can_manage_sync"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.FullName) == "" || strings.TrimSpace(in.PhoneE164) == "" {
			writeError(w, http.StatusBadRequest, "full_name and phone_e164 required")
			return
		}
		in.Role = strings.ToUpper(strings.TrimSpace(in.Role))
		if in.Role == "" {
			in.Role = "FIELD_REP"
		}
		if !isValidTenantRole(in.Role) {
			writeError(w, http.StatusBadRequest, "invalid role")
			return
		}
		userID := uuid.NewString()
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			var maxSeats, activeCount int
			_ = tx.QueryRow(r.Context(), `SELECT count(*) FROM users WHERE company_id = $1 AND status = 'ACTIVE'`, claims.CompanyID).Scan(&activeCount)
			if err := tx.QueryRow(r.Context(), `SELECT max_active_users FROM tenant_licenses WHERE company_id = $1 ORDER BY created_at DESC LIMIT 1`, claims.CompanyID).Scan(&maxSeats); err == nil {
				if capErr := licensing.CheckSeatCapacity(licensing.Payload{MaxActiveUsers: maxSeats}, activeCount); capErr != nil {
					return capErr
				}
			}
			_, err := tx.Exec(r.Context(), `
				INSERT INTO users (id, company_id, full_name, phone_e164, email, role, can_manage_sync, status)
				VALUES ($1,$2,$3,$4,NULLIF($5,''),$6,$7,'ACTIVE')
			`, userID, claims.CompanyID, strings.TrimSpace(in.FullName), strings.TrimSpace(in.PhoneE164), strings.TrimSpace(in.Email), in.Role, in.CanManageSync)
			return err
		})
		if err != nil {
			s.clientError(w, r, http.StatusForbidden, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"user_id": userID, "status": "ACTIVE"})
		return
	}

	type userDTO struct {
		ID            string `json:"id"`
		FullName      string `json:"full_name"`
		PhoneE164     string `json:"phone_e164"`
		Email         string `json:"email"`
		Role          string `json:"role"`
		CanManageSync bool   `json:"can_manage_sync"`
		Status        string `json:"status"`
		AIDailyCap    *int   `json:"ai_daily_credit_cap"`
		AIUsedToday   int    `json:"ai_credits_used_today"`
		ManagerUserID string `json:"manager_user_id"`
		ManagerName   string `json:"manager_name"`
	}
	out := make([]userDTO, 0)
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT u.id::text, u.full_name, u.phone_e164, COALESCE(u.email, ''), u.role, u.can_manage_sync, u.status,
			       u.ai_daily_credit_cap,
			       COALESCE((SELECT sum(l.credits_used) FROM ai_usage_ledger l WHERE l.company_id = $1 AND l.user_id = u.id
			                 AND l.created_at >= date_trunc('day', NOW() AT TIME ZONE 'Asia/Kolkata') AT TIME ZONE 'Asia/Kolkata'), 0),
			       COALESCE(u.manager_user_id::text, ''), COALESCE(m.full_name, '')
			FROM users u LEFT JOIN users m ON m.id = u.manager_user_id
			WHERE u.company_id = $1 ORDER BY u.full_name
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var u userDTO
			if err := rows.Scan(&u.ID, &u.FullName, &u.PhoneE164, &u.Email, &u.Role, &u.CanManageSync, &u.Status, &u.AIDailyCap, &u.AIUsedToday, &u.ManagerUserID, &u.ManagerName); err != nil {
				return err
			}
			out = append(out, u)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleAdminPatchUser(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "ADMIN" {
		writeError(w, http.StatusForbidden, "admin role required")
		return
	}
	targetID := r.PathValue("id")
	var in struct {
		FullName      *string `json:"full_name"`
		PhoneE164     *string `json:"phone_e164"`
		Email         *string `json:"email"`
		Role          *string `json:"role"`
		Status        *string `json:"status"` // ACTIVE | SUSPENDED | INACTIVE
		CanManageSync *bool   `json:"can_manage_sync"`
		ForceLogout   bool    `json:"force_logout"`
		AIDailyCap    *int    `json:"ai_daily_credit_cap"`
		ClearAICap    bool    `json:"clear_ai_daily_credit_cap"`
		// ManagerUserID sets who this user reports to; "" removes the manager.
		ManagerUserID *string `json:"manager_user_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Role != nil {
		rUpper := strings.ToUpper(strings.TrimSpace(*in.Role))
		if !isValidTenantRole(rUpper) {
			writeError(w, http.StatusBadRequest, "invalid role")
			return
		}
		in.Role = &rUpper
		if targetID == claims.UserID && rUpper != "ADMIN" {
			writeError(w, http.StatusBadRequest, "cannot remove ADMIN role from your own active account")
			return
		}
	}
	if in.Status != nil {
		stUpper := strings.ToUpper(strings.TrimSpace(*in.Status))
		if stUpper != "ACTIVE" && stUpper != "SUSPENDED" && stUpper != "INACTIVE" {
			writeError(w, http.StatusBadRequest, "status must be ACTIVE, SUSPENDED, or INACTIVE")
			return
		}
		in.Status = &stUpper
		if targetID == claims.UserID && stUpper != "ACTIVE" {
			writeError(w, http.StatusBadRequest, "cannot disable your own active admin account")
			return
		}
	}
	if in.AIDailyCap != nil && (*in.AIDailyCap < 0 || *in.AIDailyCap > 100000) {
		writeError(w, http.StatusBadRequest, "ai_daily_credit_cap must be between 0 and 100000")
		return
	}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var prevStatus string
		if err := tx.QueryRow(r.Context(), `SELECT status FROM users WHERE id = $1 AND company_id = $2`, targetID, claims.CompanyID).Scan(&prevStatus); err != nil {
			return fmt.Errorf("user not found")
		}
		if in.Status != nil && *in.Status == "ACTIVE" && prevStatus != "ACTIVE" {
			var maxSeats, activeCount int
			_ = tx.QueryRow(r.Context(), `SELECT count(*) FROM users WHERE company_id = $1 AND status = 'ACTIVE'`, claims.CompanyID).Scan(&activeCount)
			if err := tx.QueryRow(r.Context(), `SELECT max_active_users FROM tenant_licenses WHERE company_id = $1 ORDER BY created_at DESC LIMIT 1`, claims.CompanyID).Scan(&maxSeats); err == nil {
				if capErr := licensing.CheckSeatCapacity(licensing.Payload{MaxActiveUsers: maxSeats}, activeCount); capErr != nil {
					return capErr
				}
			}
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE users
			SET full_name = COALESCE(NULLIF($2,''), full_name),
			    phone_e164 = COALESCE(NULLIF($3,''), phone_e164),
			    email = CASE WHEN $4::text IS NULL THEN email ELSE NULLIF($4,'') END,
			    role = COALESCE(NULLIF($5,''), role),
			    status = COALESCE(NULLIF($6,''), status),
			    can_manage_sync = COALESCE($7, can_manage_sync)
			WHERE id = $1
		`, targetID, derefTrim(in.FullName), derefTrim(in.PhoneE164), in.Email, derefTrim(in.Role), derefTrim(in.Status), in.CanManageSync); err != nil {
			return err
		}
		if in.ManagerUserID != nil {
			mgr := strings.TrimSpace(*in.ManagerUserID)
			if mgr == targetID {
				return errors.New("a user cannot be their own manager")
			}
			if mgr != "" {
				if err := validateManager(r.Context(), tx, claims.CompanyID, mgr); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(r.Context(), `UPDATE users SET manager_user_id = NULLIF($2,'')::uuid WHERE id = $1`, targetID, mgr); err != nil {
				return err
			}
		}
		if in.AIDailyCap != nil || in.ClearAICap {
			if _, err := tx.Exec(r.Context(), `UPDATE users SET ai_daily_credit_cap = $2 WHERE id = $1`, targetID, in.AIDailyCap); err != nil {
				return err
			}
		}
		if (in.Status != nil && *in.Status != "ACTIVE") || in.ForceLogout {
			_, _ = tx.Exec(r.Context(), `UPDATE user_sessions SET state = 'REVOKED', logged_out_at = NOW() WHERE user_id = $1 AND state = 'LOGGED_IN'`, targetID)
			_, _ = tx.Exec(r.Context(), `UPDATE user_devices SET status = 'REVOKED' WHERE user_id = $1`, targetID)
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "USER_UPDATED", "USER", targetID, in)
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user_id": targetID, "updated": true})
}

func (s *Server) handleAdminFYSplit(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "ADMIN" {
		writeError(w, http.StatusForbidden, "admin role required")
		return
	}
	var in struct {
		FromFYLabel string `json:"from_fy_label"`
		ToFYLabel   string `json:"to_fy_label"`
		SplitDate   string `json:"split_effective_date"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.ToFYLabel == "" {
		writeError(w, http.StatusBadRequest, "to_fy_label required")
		return
	}
	if in.FromFYLabel == "" {
		in.FromFYLabel = "FY 2026-27"
	}
	if in.SplitDate == "" {
		in.SplitDate = "2027-04-01"
	}
	splitID := uuid.NewString()
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			INSERT INTO company_fy_splits (id, company_id, from_fy_label, to_fy_label, split_effective_date, created_by)
			VALUES ($1,$2,$3,$4,$5::date,$6)
		`, splitID, claims.CompanyID, in.FromFYLabel, in.ToFYLabel, in.SplitDate, claims.UserID)
		if err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "FY_SPLIT_RECORDED", "COMPANY_FY_SPLIT", splitID, in)
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"split_id": splitID, "status": "COMPLETED"})
}

type boundCompanyDTO struct {
	ID               string `json:"id"`
	LegalName        string `json:"legal_name"`
	WorkspaceCode    string `json:"workspace_code"`
	TallyCompanyGUID string `json:"tally_company_guid"`
	GSTIN            string `json:"company_gstin"`
	FYLabel          string `json:"fy_label"`
	TransportMode    string `json:"transport_mode"`
	Status           string `json:"status"`
	IsPrimary        bool   `json:"is_primary,omitempty"`
	TallySyncEnabled bool   `json:"tally_sync_enabled"`
	TallySyncLocked  bool   `json:"tally_sync_locked"`
}

type tallySyncLicenseDTO struct {
	Enabled          bool     `json:"enabled"`
	MaxCompanies     int      `json:"max_companies"`
	UsedCompanies    int      `json:"used_companies"`
	ExpiresAt        string   `json:"expires_at"`
	Expired          bool     `json:"expired"`
	LockedCompanyIDs []string `json:"locked_company_ids"`
}

func isTallySyncFlagEnabledTx(ctx context.Context, tx pgx.Tx, companyID string) bool {
	defVal := true
	_ = tx.QueryRow(ctx, `SELECT default_enabled FROM platform_feature_flags WHERE flag_key = 'tally_sync'`).Scan(&defVal)
	var override bool
	if err := tx.QueryRow(ctx, `SELECT enabled FROM tenant_feature_flags WHERE company_id = $1 AND flag_key = 'tally_sync'`, companyID).Scan(&override); err == nil {
		return override
	}
	return defVal
}

func loadTallySyncLicenseTx(ctx context.Context, tx pgx.Tx, companyID string, flagEnabled bool) tallySyncLicenseDTO {
	lic := tallySyncLicenseDTO{
		Enabled:          flagEnabled,
		MaxCompanies:     1,
		ExpiresAt:        time.Now().UTC().AddDate(1, 0, 0).Format("2006-01-02"),
		LockedCompanyIDs: []string{},
	}
	var ledgerRaw []byte
	_ = tx.QueryRow(ctx, `SELECT COALESCE(ledger_mappings, '{}'::jsonb) FROM company_policies WHERE company_id = $1`, companyID).Scan(&ledgerRaw)
	ledgerMap := map[string]any{}
	if len(ledgerRaw) > 0 {
		_ = json.Unmarshal(ledgerRaw, &ledgerMap)
	}
	if rawLic, ok := ledgerMap["_tally_sync_license"]; ok {
		if b, err := json.Marshal(rawLic); err == nil {
			var stored struct {
				MaxCompanies     int      `json:"max_companies"`
				ExpiresAt        string   `json:"expires_at"`
				LockedCompanyIDs []string `json:"locked_company_ids"`
			}
			if json.Unmarshal(b, &stored) == nil {
				if stored.MaxCompanies > 0 {
					lic.MaxCompanies = stored.MaxCompanies
				}
				if strings.TrimSpace(stored.ExpiresAt) != "" {
					lic.ExpiresAt = strings.TrimSpace(stored.ExpiresAt)
				}
				if stored.LockedCompanyIDs != nil {
					lic.LockedCompanyIDs = stored.LockedCompanyIDs
				}
			}
		}
	}
	lic.UsedCompanies = len(lic.LockedCompanyIDs)
	if expT, err := time.Parse("2006-01-02", lic.ExpiresAt); err == nil {
		if time.Now().UTC().After(expT.Add(24 * time.Hour)) {
			lic.Expired = true
		}
	}
	return lic
}

func loadTenantBoundCompanies(ctx context.Context, tx pgx.Tx, companyID string) ([]boundCompanyDTO, map[string]any, error) {
	var primary boundCompanyDTO
	var ledgerRaw []byte
	if err := tx.QueryRow(ctx, `
		SELECT id::text, COALESCE(legal_name,''), COALESCE(workspace_code, code, ''),
		       COALESCE(tally_company_guid,''), COALESCE(company_gstin,''), COALESCE(fy_label,'FY 2026-27'),
		       CASE WHEN is_read_only THEN 'READ_ONLY_ARCHIVE' ELSE 'LIVE' END
		FROM companies WHERE id = $1
	`, companyID).Scan(&primary.ID, &primary.LegalName, &primary.WorkspaceCode, &primary.TallyCompanyGUID, &primary.GSTIN, &primary.FYLabel, &primary.Status); err != nil {
		return nil, nil, err
	}
	primary.TransportMode = "AGENT_LAN"
	primary.IsPrimary = true

	ledgerMap := map[string]any{}
	_ = tx.QueryRow(ctx, `SELECT COALESCE(ledger_mappings, '{}'::jsonb) FROM company_policies WHERE company_id = $1`, companyID).Scan(&ledgerRaw)
	if len(ledgerRaw) > 0 {
		_ = json.Unmarshal(ledgerRaw, &ledgerMap)
	}

	lic := loadTallySyncLicenseTx(ctx, tx, companyID, isTallySyncFlagEnabledTx(ctx, tx, companyID))
	lockedSet := map[string]bool{}
	for _, id := range lic.LockedCompanyIDs {
		lockedSet[id] = true
	}
	primary.TallySyncLocked = lockedSet[primary.ID]
	primary.TallySyncEnabled = primary.TallySyncLocked && lic.Enabled && !lic.Expired

	out := []boundCompanyDTO{primary}
	if rawBC, ok := ledgerMap["_bound_companies"]; ok {
		if b, err := json.Marshal(rawBC); err == nil {
			var sisters []boundCompanyDTO
			if json.Unmarshal(b, &sisters) == nil {
				for _, sc := range sisters {
					if sc.ID != "" && sc.ID != primary.ID {
						sc.WorkspaceCode = primary.WorkspaceCode
						sc.TallySyncLocked = lockedSet[sc.ID]
						sc.TallySyncEnabled = sc.TallySyncLocked && lic.Enabled && !lic.Expired
						out = append(out, sc)
					}
				}
			}
		}
	}
	return out, ledgerMap, nil
}

func (s *Server) handleAdminCompanies(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "ADMIN" && claims.Role != "SUPER_ADMIN" {
		writeError(w, http.StatusForbidden, "admin role required")
		return
	}
	if r.Method == http.MethodPost {
		var in struct {
			LegalName        string `json:"legal_name"`
			TallyCompanyGUID string `json:"tally_company_guid"`
			GSTIN            string `json:"company_gstin"`
			FYLabel          string `json:"fy_label"`
			TransportMode    string `json:"transport_mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.LegalName) == "" || strings.TrimSpace(in.TallyCompanyGUID) == "" {
			writeError(w, http.StatusBadRequest, "legal_name and tally_company_guid required")
			return
		}
		if strings.TrimSpace(in.FYLabel) == "" {
			in.FYLabel = "FY 2026-27"
		}
		if strings.TrimSpace(in.TransportMode) == "" {
			in.TransportMode = "AGENT_LAN"
		}
		newItem := boundCompanyDTO{
			ID:               uuid.NewString(),
			LegalName:        strings.TrimSpace(in.LegalName),
			TallyCompanyGUID: strings.TrimSpace(in.TallyCompanyGUID),
			GSTIN:            strings.ToUpper(strings.TrimSpace(in.GSTIN)),
			FYLabel:          strings.TrimSpace(in.FYLabel),
			TransportMode:    strings.TrimSpace(in.TransportMode),
			Status:           "LIVE",
		}
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			existing, ledgerMap, err := loadTenantBoundCompanies(r.Context(), tx, claims.CompanyID)
			if err != nil {
				return err
			}
			var sisters []boundCompanyDTO
			for _, c := range existing {
				if !c.IsPrimary {
					sisters = append(sisters, c)
				}
			}
			newItem.WorkspaceCode = existing[0].WorkspaceCode
			sisters = append(sisters, newItem)
			ledgerMap["_bound_companies"] = sisters
			raw, _ := json.Marshal(ledgerMap)
			_, err = tx.Exec(r.Context(), `UPDATE company_policies SET ledger_mappings = $2::jsonb, updated_at = NOW() WHERE company_id = $1`, claims.CompanyID, string(raw))
			if err != nil {
				return err
			}
			return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "SISTER_COMPANY_LINKED", "COMPANY", newItem.ID, newItem)
		})
		if err != nil {
			s.clientError(w, r, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusCreated, newItem)
		return
	}

	var out []boundCompanyDTO
	var lic tallySyncLicenseDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		items, _, err := loadTenantBoundCompanies(r.Context(), tx, claims.CompanyID)
		if err != nil {
			return err
		}
		out = items
		lic = loadTallySyncLicenseTx(r.Context(), tx, claims.CompanyID, isTallySyncFlagEnabledTx(r.Context(), tx, claims.CompanyID))
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "tally_sync_license": lic})
}

func (s *Server) handleAdminEnableCompanyTallySync(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "ADMIN" && claims.Role != "SUPER_ADMIN" {
		writeError(w, http.StatusForbidden, "admin role required")
		return
	}
	targetID := r.PathValue("id")
	if targetID == "" {
		writeError(w, http.StatusBadRequest, "company id required")
		return
	}
	var updatedLic tallySyncLicenseDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		items, ledgerMap, err := loadTenantBoundCompanies(r.Context(), tx, claims.CompanyID)
		if err != nil {
			return err
		}
		found := false
		for _, c := range items {
			if c.ID == targetID {
				found = true
				break
			}
		}
		if !found {
			return errCompanyNotFound
		}
		lic := loadTallySyncLicenseTx(r.Context(), tx, claims.CompanyID, isTallySyncFlagEnabledTx(r.Context(), tx, claims.CompanyID))
		if !lic.Enabled {
			return fmt.Errorf("tally_sync feature is disabled by platform operator")
		}
		if lic.Expired {
			return fmt.Errorf("tally sync license expired on %s; renew license to enable", lic.ExpiresAt)
		}
		for _, id := range lic.LockedCompanyIDs {
			if id == targetID {
				updatedLic = lic
				return nil
			}
		}
		if len(lic.LockedCompanyIDs) >= lic.MaxCompanies {
			return fmt.Errorf("all %d tally sync company license(s) are locked; purchase an additional license to enable another company", lic.MaxCompanies)
		}
		lic.LockedCompanyIDs = append(lic.LockedCompanyIDs, targetID)
		lic.UsedCompanies = len(lic.LockedCompanyIDs)
		ledgerMap["_tally_sync_license"] = map[string]any{
			"max_companies":      lic.MaxCompanies,
			"expires_at":         lic.ExpiresAt,
			"locked_company_ids": lic.LockedCompanyIDs,
		}
		raw, _ := json.Marshal(ledgerMap)
		if _, err := tx.Exec(r.Context(), `UPDATE company_policies SET ledger_mappings = $2::jsonb, updated_at = NOW() WHERE company_id = $1`, claims.CompanyID, string(raw)); err != nil {
			return err
		}
		updatedLic = lic
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "TALLY_SYNC_COMPANY_LOCKED", "COMPANY", targetID, lic)
	})
	if err != nil {
		status := http.StatusForbidden
		if errors.Is(err, errCompanyNotFound) {
			status = http.StatusNotFound
		}
		s.clientError(w, r, status, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "LOCKED", "company_id": targetID, "tally_sync_license": updatedLic})
}

func (s *Server) handleSuperAdminTallySyncLicense(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !requireSuperAdmin(w, claims) {
		return
	}
	tenantID := r.PathValue("id")
	var in struct {
		Enabled      *bool  `json:"enabled"`
		MaxCompanies int    `json:"max_companies"`
		ExpiresAt    string `json:"expires_at"`
		ExtendDays   int    `json:"extend_days"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	var updatedLic tallySyncLicenseDTO
	err := s.Store.WithTenantTx(r.Context(), tenantID, func(tx pgx.Tx) error {
		if in.Enabled != nil {
			if _, err := tx.Exec(r.Context(), `
				INSERT INTO tenant_feature_flags (company_id, flag_key, enabled, updated_by)
				VALUES ($1, 'tally_sync', $2, $3)
				ON CONFLICT (company_id, flag_key) DO UPDATE SET enabled = EXCLUDED.enabled, updated_by = EXCLUDED.updated_by, updated_at = NOW()
			`, tenantID, *in.Enabled, claims.UserID); err != nil {
				return err
			}
		}
		_, ledgerMap, err := loadTenantBoundCompanies(r.Context(), tx, tenantID)
		if err != nil {
			return err
		}
		lic := loadTallySyncLicenseTx(r.Context(), tx, tenantID, isTallySyncFlagEnabledTx(r.Context(), tx, tenantID))
		if in.MaxCompanies > 0 {
			lic.MaxCompanies = in.MaxCompanies
		}
		if strings.TrimSpace(in.ExpiresAt) != "" {
			lic.ExpiresAt = strings.TrimSpace(in.ExpiresAt)
		} else if in.ExtendDays > 0 {
			base := time.Now().UTC()
			if curT, err := time.Parse("2006-01-02", lic.ExpiresAt); err == nil && curT.After(base) {
				base = curT
			}
			lic.ExpiresAt = base.AddDate(0, 0, in.ExtendDays).Format("2006-01-02")
		}
		ledgerMap["_tally_sync_license"] = map[string]any{
			"max_companies":      lic.MaxCompanies,
			"expires_at":         lic.ExpiresAt,
			"locked_company_ids": lic.LockedCompanyIDs,
		}
		raw, _ := json.Marshal(ledgerMap)
		if _, err := tx.Exec(r.Context(), `UPDATE company_policies SET ledger_mappings = $2::jsonb, updated_at = NOW() WHERE company_id = $1`, tenantID, string(raw)); err != nil {
			return err
		}
		updatedLic = loadTallySyncLicenseTx(r.Context(), tx, tenantID, isTallySyncFlagEnabledTx(r.Context(), tx, tenantID))
		return db.LogAudit(r.Context(), tx, tenantID, "", "TALLY_SYNC_LICENSE_UPDATED", "TALLY_SYNC_LICENSE", tenantID, updatedLic)
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"company_id": tenantID, "tally_sync_license": updatedLic})
}

func (s *Server) handleAdminDeleteCompany(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if claims.Role != "ADMIN" && claims.Role != "SUPER_ADMIN" {
		writeError(w, http.StatusForbidden, "admin role required")
		return
	}
	targetID := r.PathValue("id")
	if targetID == "" || targetID == claims.CompanyID {
		writeError(w, http.StatusBadRequest, "cannot unlink primary company")
		return
	}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		existing, ledgerMap, err := loadTenantBoundCompanies(r.Context(), tx, claims.CompanyID)
		if err != nil {
			return err
		}
		sisters := make([]boundCompanyDTO, 0)
		for _, c := range existing {
			if !c.IsPrimary && c.ID != targetID {
				sisters = append(sisters, c)
			}
		}
		ledgerMap["_bound_companies"] = sisters
		raw, _ := json.Marshal(ledgerMap)
		_, err = tx.Exec(r.Context(), `UPDATE company_policies SET ledger_mappings = $2::jsonb, updated_at = NOW() WHERE company_id = $1`, claims.CompanyID, string(raw))
		return err
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "UNLINKED"})
}

// validateManager checks that managerID is an active SALES_MGR or ADMIN in the same company.
func validateManager(ctx context.Context, tx pgx.Tx, companyID, managerID string) error {
	var role, status string
	if err := tx.QueryRow(ctx, `SELECT role, status FROM users WHERE id::text = $1 AND company_id = $2`, managerID, companyID).Scan(&role, &status); err != nil {
		return errors.New("manager not found in this company")
	}
	if role != RoleSalesMgr && role != RoleAdmin {
		return errors.New("manager must be a sales manager or admin")
	}
	if status != "ACTIVE" {
		return errors.New("manager account is not active")
	}
	return nil
}

// handleAdminAssignManager assigns one manager to many users at once.
// With "all": true it assigns every active FIELD_REP and DELIVERY_EXEC in the company.
func (s *Server) handleAdminAssignManager(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		ManagerUserID string   `json:"manager_user_id"`
		UserIDs       []string `json:"user_ids"`
		All           bool     `json:"all"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.ManagerUserID) == "" || (!in.All && len(in.UserIDs) == 0) {
		writeError(w, http.StatusBadRequest, "manager_user_id and either user_ids or all=true are required")
		return
	}
	var updated int64
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if err := validateManager(r.Context(), tx, claims.CompanyID, in.ManagerUserID); err != nil {
			return err
		}
		var tag pgconn.CommandTag
		var err error
		if in.All {
			tag, err = tx.Exec(r.Context(), `
				UPDATE users SET manager_user_id = $2::uuid
				WHERE company_id = $1 AND status = 'ACTIVE' AND role IN ('FIELD_REP','DELIVERY_EXEC') AND id <> $2::uuid
			`, claims.CompanyID, in.ManagerUserID)
		} else {
			tag, err = tx.Exec(r.Context(), `
				UPDATE users SET manager_user_id = $2::uuid
				WHERE company_id = $1 AND id::text = ANY($3::text[]) AND id <> $2::uuid
			`, claims.CompanyID, in.ManagerUserID, in.UserIDs)
		}
		if err != nil {
			return err
		}
		updated = tag.RowsAffected()
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "MANAGER_ASSIGNED", "USER", in.ManagerUserID, map[string]any{"all": in.All, "user_ids": in.UserIDs, "updated": updated})
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": updated})
}

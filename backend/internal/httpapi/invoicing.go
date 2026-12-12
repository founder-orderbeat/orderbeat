package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
	"github.com/orderbeat/backend-api/backend/internal/money"
	"github.com/orderbeat/backend-api/backend/internal/rules"
	"github.com/orderbeat/backend-api/backend/internal/tdlplan"
	"github.com/orderbeat/backend-api/backend/internal/units"
)

// Sales invoices. Each company makes them in one place, Tally or OrderBeat.
// An OrderBeat invoice always bills an order, all or part of it; "billing on
// the spot" places the order and bills it in one go, so every report that
// counts orders stays right.

// invoicePlace is one way a company can make its invoices. To add another
// (say BOTH, which must ask Tally first), add it here and act on its flags.
type invoicePlace struct {
	Key   string
	Label string
	Here  bool // invoices can be made in OrderBeat
}

var invoicePlaces = []invoicePlace{
	{Key: "TALLY", Label: "In Tally"},
	{Key: "ORDERBEAT", Label: "In OrderBeat", Here: true},
}

func findInvoicePlace(key string) (invoicePlace, bool) {
	for _, p := range invoicePlaces {
		if p.Key == key {
			return p, true
		}
	}
	return invoicePlace{}, false
}

type invoicing struct {
	Place      invoicePlace
	Since      *time.Time
	Prefix     string
	TallyType  string
	Direct     bool
	CreditType string // Tally voucher type of credit notes
	// Godowns and batches (batches.go).
	TrackBatches bool
	Godown       string // the usual one
}

func loadInvoicing(ctx context.Context, tx pgx.Tx, companyID string) (invoicing, error) {
	out := invoicing{Place: invoicePlaces[0], Prefix: "OB", TallyType: "OrderBeat Sales", CreditType: "Credit Note"}
	var place string
	err := tx.QueryRow(ctx, `
		SELECT invoice_place, invoice_place_since, invoice_prefix, invoice_tally_type, direct_invoice, credit_note_tally_type, track_batches, default_godown
		FROM company_policies WHERE company_id = $1 LIMIT 1
	`, companyID).Scan(&place, &out.Since, &out.Prefix, &out.TallyType, &out.Direct, &out.CreditType, &out.TrackBatches, &out.Godown)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if p, ok := findInvoicePlace(place); ok {
		out.Place = p
	}
	return out, err
}

// mayBill: the office bills any order; reps only their own, when allowed.
func (i invoicing) mayBill(role string) bool {
	if !i.Place.Here {
		return false
	}
	switch role {
	case RoleAdmin, RoleAccountant, RoleSalesMgr:
		return true
	case RoleFieldRep:
		return i.Direct
	}
	return false
}

// salesValueSQL picks the vouchers (alias v) that count as sales. An invoice
// that bills an order is the same sale as the order.
const salesValueSQL = `(v.voucher_type = 'SALES_ORDER' OR (v.voucher_type = 'SALES_INVOICE' AND v.order_id IS NULL))`

// netSalesSQL is what a voucher (alias v) adds to sales: credit notes take
// their amount off, anything that is not a sale adds nothing.
const netSalesSQL = `(CASE WHEN ` + salesValueSQL + ` THEN v.net_amount WHEN v.voucher_type = 'CREDIT_NOTE' THEN -v.net_amount ELSE 0 END)`

// lineQtySQL is a line's quantity in base units (aliases vl, si).
const lineQtySQL = `COALESCE(vl.qty_base, vl.boxes * GREATEST(si.box_qty,1) + vl.loose_pcs)`

// billedQtySQL is how much of order line vl is on invoices that stand.
const billedQtySQL = `COALESCE((SELECT SUM(il.qty_base) FROM voucher_lines il JOIN vouchers iv ON iv.id = il.voucher_id
	WHERE il.order_line_id = vl.id AND iv.workflow_state <> 'CANCELLED'), 0)`

// orderBillingSQL says how far order v is billed: ” not yet, PART, BILLED, or
// CLOSED (nothing billed here and nothing will be). ” for other vouchers.
const orderBillingSQL = `CASE
	WHEN v.voucher_type <> 'SALES_ORDER' THEN ''
	WHEN NOT EXISTS (SELECT 1 FROM vouchers bi WHERE bi.order_id = v.id AND bi.workflow_state <> 'CANCELLED')
		THEN CASE WHEN v.billing_closed THEN 'CLOSED' ELSE '' END
	WHEN v.billing_closed OR NOT EXISTS (
		SELECT 1 FROM voucher_lines vl JOIN stock_items si ON si.id = vl.item_id
		WHERE vl.voucher_id = v.id AND ` + lineQtySQL + ` - ` + billedQtySQL + ` > 0.0001) THEN 'BILLED'
	ELSE 'PART' END`

// madeHereSQL: voucher v is an invoice or credit note made in OrderBeat.
const madeHereSQL = `v.app_sync_txn_id LIKE ANY (ARRAY['inv-%', 'crn-%'])`

// statusError is an error with the HTTP status to answer with.
type statusError struct {
	status int
	msg    string
}

func (e statusError) Error() string { return e.msg }

func (s *Server) statusErr(w http.ResponseWriter, r *http.Request, err error) {
	var se statusError
	if errors.As(err, &se) {
		writeError(w, se.status, se.msg)
		return
	}
	var ie inputError
	if errors.As(err, &ie) {
		writeError(w, http.StatusBadRequest, ie.Error())
		return
	}
	s.internalError(w, r, err)
}

// ----------------------------------------------------------------- settings

// handleInvoicing: GET /v1/invoicing (anyone) and PUT (admin) the company's choice.
func (s *Server) handleInvoicing(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		Place      *string `json:"place"`
		Prefix     *string `json:"prefix"`
		TallyType  *string `json:"tally_type"`
		Direct     *bool   `json:"direct"`
		CreditType *string `json:"credit_note_type"`
		Batches    *bool   `json:"track_batches"`
		Godown     *string `json:"default_godown"`
	}
	write := r.Method == http.MethodPut
	if write {
		if claims.Role != RoleAdmin {
			writeError(w, http.StatusForbidden, "admin role required")
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json")
			return
		}
	}
	var cur invoicing
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var err error
		if cur, err = loadInvoicing(r.Context(), tx, claims.CompanyID); err != nil || !write {
			return err
		}
		if _, err := s.ensureWritableCompany(r, tx, claims.CompanyID); err != nil {
			return err
		}
		before := cur
		if in.Place != nil {
			p, ok := findInvoicePlace(*in.Place)
			if !ok {
				return inputError{"choose where invoices are made"}
			}
			cur.Place = p
		}
		if in.Prefix != nil {
			cur.Prefix = strings.ToUpper(strings.TrimSpace(*in.Prefix))
			if err := checkInvoicePrefix(cur.Prefix); err != nil {
				return err
			}
		}
		if in.TallyType != nil {
			if cur.TallyType = clip(*in.TallyType, 60); cur.TallyType == "" {
				return inputError{"enter the voucher type's name in Tally"}
			}
		}
		if in.CreditType != nil {
			if cur.CreditType = clip(*in.CreditType, 60); cur.CreditType == "" {
				return inputError{"enter the credit note voucher type's name in Tally"}
			}
		}
		cur.TrackBatches = jsonBool(in.Batches, cur.TrackBatches)
		if in.Godown != nil {
			cur.Godown = clip(*in.Godown, 100)
		}
		if in.Direct != nil {
			cur.Direct = *in.Direct
		}
		if cur.Place.Here && !before.Place.Here {
			old, err := oldAddon(r.Context(), tx, tdlplan.InvoiceVersion)
			if err != nil {
				return err
			}
			if old {
				return inputError{"your Tally add-on is too old to take OrderBeat's invoices. Install version " + tdlplan.InvoiceVersion + " or later in Tally, then try again"}
			}
			now := time.Now()
			cur.Since = &now
		}
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO company_policies (company_id, invoice_place, invoice_place_since, invoice_prefix, invoice_tally_type, direct_invoice, credit_note_tally_type, track_batches, default_godown)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
			ON CONFLICT (company_id) DO UPDATE SET invoice_place = EXCLUDED.invoice_place, invoice_place_since = EXCLUDED.invoice_place_since,
			    invoice_prefix = EXCLUDED.invoice_prefix, invoice_tally_type = EXCLUDED.invoice_tally_type, direct_invoice = EXCLUDED.direct_invoice, credit_note_tally_type = EXCLUDED.credit_note_tally_type,
			    track_batches = EXCLUDED.track_batches, default_godown = EXCLUDED.default_godown
		`, claims.CompanyID, cur.Place.Key, cur.Since, cur.Prefix, cur.TallyType, cur.Direct, cur.CreditType, cur.TrackBatches, cur.Godown); err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "INVOICING_CHANGED", "COMPANY", claims.CompanyID, map[string]any{
			"place": cur.Place.Key, "prefix": cur.Prefix, "tally_type": cur.TallyType, "direct": cur.Direct})
	})
	if err != nil {
		s.statusErr(w, r, err)
		return
	}
	places := []map[string]string{}
	for _, p := range invoicePlaces {
		places = append(places, map[string]string{"key": p.Key, "label": p.Label})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"place": cur.Place.Key, "places": places, "prefix": cur.Prefix, "tally_type": cur.TallyType, "direct": cur.Direct, "credit_note_type": cur.CreditType,
		"track_batches": cur.TrackBatches, "default_godown": cur.Godown,
		"next_number": cur.Prefix + "/" + db.FinancialYear(time.Now()) + "/00001",
		"can_bill":    cur.mayBill(claims.Role),
	})
}

var reInvoicePrefix = regexp.MustCompile(`^[A-Z0-9]{1,4}$`)

// checkInvoicePrefix keeps numbers within GST's 16 characters and away from the
// series OrderBeat already uses.
func checkInvoicePrefix(p string) error {
	if !reInvoicePrefix.MatchString(p) {
		return inputError{"the number prefix must be 1 to 4 letters or digits"}
	}
	for _, used := range []string{"SO", "RCT", "VCH", "CN"} {
		if p == used {
			return inputError{"OrderBeat already uses " + p + " for other documents; choose another prefix"}
		}
	}
	return nil
}

// ----------------------------------------------------------- making invoices

type invoiceRequest struct {
	// RequestID makes a repeated request return the first invoice.
	RequestID string `json:"request_id"`
	// Lines to bill, in base units; none means everything still unbilled.
	Lines []struct {
		LineNo int     `json:"line_no"`
		Qty    float64 `json:"qty"`
		// Batches to take it from; none means the server chooses.
		Batches []lineBatch `json:"batches"`
	} `json:"lines"`
	// CloseRest: what is left on the order will not be billed.
	CloseRest bool `json:"close_rest"`
	// NotBilledInTally confirms an order from before OrderBeat made invoices.
	NotBilledInTally bool `json:"not_billed_in_tally"`
	// Fields filled in on the invoice itself. Sent (even empty) by screens
	// that show them; required ones are only asked for then.
	Fields map[string]string `json:"fields,omitempty"`
	direct bool
}

// lockOrder reads an order for billing and checks the caller may act on it.
func lockOrder(ctx context.Context, tx pgx.Tx, claims *auth.Claims, id string) (o struct {
	State, Sync, PartyID, CreatedBy string
	CreatedAt                       time.Time
	Closed                          bool
}, err error) {
	err = tx.QueryRow(ctx, `
		SELECT workflow_state, sync_status, COALESCE(party_id::text,''), COALESCE(created_by::text,''), created_at, billing_closed
		FROM vouchers WHERE id::text = $1 AND voucher_type = 'SALES_ORDER' FOR UPDATE
	`, id).Scan(&o.State, &o.Sync, &o.PartyID, &o.CreatedBy, &o.CreatedAt, &o.Closed)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, statusError{http.StatusNotFound, "order not found"}
	}
	if err != nil {
		return o, err
	}
	scope, err := resolveDataScope(ctx, tx, claims)
	if err != nil {
		return o, err
	}
	if claims.Role != RoleAdmin && claims.Role != RoleAccountant && !scope.Contains(o.CreatedBy) {
		return o, statusError{http.StatusForbidden, "you can only bill your own team's orders"}
	}
	return o, nil
}

func (s *Server) makeInvoice(r *http.Request, tx pgx.Tx, claims *auth.Claims, orderID string, in invoiceRequest) (map[string]any, error) {
	ctx := r.Context()
	if _, err := s.ensureWritableCompany(r, tx, claims.CompanyID); err != nil {
		return nil, statusError{http.StatusForbidden, err.Error()}
	}
	inv, err := loadInvoicing(ctx, tx, claims.CompanyID)
	if err != nil {
		return nil, err
	}
	if !inv.Place.Here {
		return nil, statusError{http.StatusConflict, "this company makes its invoices in Tally"}
	}
	if !inv.mayBill(claims.Role) {
		return nil, statusError{http.StatusForbidden, "your company has not allowed you to make invoices"}
	}
	// The lock makes two people billing the same order take turns.
	o, err := lockOrder(ctx, tx, claims, orderID)
	if err != nil {
		return nil, err
	}
	txn := "inv-" + uuid.NewString()
	if id := clip(in.RequestID, 80); id != "" {
		txn = "inv-" + id
		var old, number string
		var net float64
		if err := tx.QueryRow(ctx, `SELECT id::text, voucher_number, net_amount::float8 FROM vouchers WHERE app_sync_txn_id = $1 AND order_id::text = $2`,
			txn, orderID).Scan(&old, &number, &net); err == nil {
			return map[string]any{"invoice_id": old, "invoice_number": number, "net_amount": net}, nil
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	switch {
	case o.State != "COMMITTED":
		return nil, statusError{http.StatusConflict, "only an approved order can be billed"}
	case o.Closed:
		return nil, statusError{http.StatusConflict, "billing is closed on this order"}
	case o.PartyID == "":
		return nil, statusError{http.StatusConflict, "choose a customer for this order first"}
	case mayBeBilledInTally(inv, o.Sync, o.CreatedAt) && !in.NotBilledInTally:
		return nil, statusError{http.StatusConflict, "this order reached Tally before OrderBeat made invoices: check it is not already billed there"}
	}
	values, _, err := checkFieldValues(ctx, tx, claims.Role, "INVOICE", in.Fields, in.Fields != nil)
	if err != nil {
		return nil, err
	}
	invoiceID, number, net, left, err := s.partVoucher(ctx, tx, claims, orderID, "SALES_INVOICE", inv.Prefix, txn, in)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE vouchers SET extra_fields = $2::jsonb WHERE id::text = $1`, invoiceID, string(values)); err != nil {
		return nil, err
	}
	// Billed on the spot: Tally needs the invoice only, not the order as well.
	if _, err := tx.Exec(ctx, `
		UPDATE vouchers SET billing_closed = billing_closed OR $2, updated_at = NOW(),
			sync_status = CASE WHEN $3 AND sync_status = 'QUEUED_OUTBOX' THEN 'LOCAL_ONLY' ELSE sync_status END
		WHERE id::text = $1
	`, orderID, in.CloseRest && left, in.direct); err != nil {
		return nil, err
	}
	if err := db.LogAudit(ctx, tx, claims.CompanyID, claims.UserID, "INVOICE_MADE", "VOUCHER", invoiceID, map[string]any{
		"invoice_number": number, "order_id": orderID, "net_amount": net.Rupees(), "direct": in.direct, "part": left}); err != nil {
		return nil, err
	}
	return map[string]any{"invoice_id": invoiceID, "invoice_number": number, "net_amount": net.Rupees()}, nil
}

// partVoucher makes a voucher from another: an invoice from an order, or a credit
// note from an invoice. It takes lines in full or in part; left says whether
// some of the source remains.
func (s *Server) partVoucher(ctx context.Context, tx pgx.Tx, claims *auth.Claims, sourceID, vType, prefix, txn string, in invoiceRequest) (invoiceID, number string, net money.Paise, left bool, err error) {
	var companyState, partyState string
	if err = tx.QueryRow(ctx, `
		SELECT c.state_code, COALESCE(p.state_code,'') FROM vouchers v JOIN companies c ON c.id = v.company_id LEFT JOIN parties p ON p.id = v.party_id
		WHERE v.id::text = $1`, sourceID).Scan(&companyState, &partyState); err != nil {
		return
	}

	type orderLine struct {
		id, itemID, rateUnit, hint, priceList          string
		no                                             int
		batchID                                        *string
		qty, free, billedQty, billedFree               float64
		rate, gstRate, discPct, repDisc, taxable, done float64
	}
	var lines []orderLine
	rows, err := tx.Query(ctx, `
		SELECT vl.id::text, vl.line_no, vl.item_id::text, vl.batch_id::text, `+lineQtySQL+`::float8,
		       (CASE WHEN vl.free_qty_base > 0 THEN vl.free_qty_base ELSE vl.free_boxes * GREATEST(si.box_qty,1) END)::float8,
		       vl.unit_rate::float8, vl.gst_rate::float8, COALESCE(vl.rate_unit,''), COALESCE(vl.scheme_hint,''), COALESCE(vl.price_list,''),
		       vl.discount_pct::float8, vl.rep_discount_pct::float8,
		       (vl.line_total - vl.cgst_amount - vl.sgst_amount - vl.igst_amount)::float8,
		       COALESCE(b.qty,0)::float8, COALESCE(b.free,0)::float8, COALESCE(b.taxable,0)::float8
		FROM voucher_lines vl JOIN stock_items si ON si.id = vl.item_id
		LEFT JOIN LATERAL (
			SELECT SUM(il.qty_base) AS qty, SUM(il.free_qty_base) AS free, SUM(il.line_total - il.cgst_amount - il.sgst_amount - il.igst_amount) AS taxable
			FROM voucher_lines il JOIN vouchers iv ON iv.id = il.voucher_id
			WHERE il.order_line_id = vl.id AND iv.workflow_state <> 'CANCELLED') b ON TRUE
		WHERE vl.voucher_id = $1 ORDER BY vl.line_no
	`, sourceID)
	if err != nil {
		return invoiceID, number, net, left, err
	}
	for rows.Next() {
		var l orderLine
		if err := rows.Scan(&l.id, &l.no, &l.itemID, &l.batchID, &l.qty, &l.free, &l.rate, &l.gstRate, &l.rateUnit, &l.hint, &l.priceList,
			&l.discPct, &l.repDisc, &l.taxable, &l.billedQty, &l.billedFree, &l.done); err != nil {
			rows.Close()
			return invoiceID, number, net, left, err
		}
		lines = append(lines, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return invoiceID, number, net, left, err
	}

	want := map[int]float64{}
	for _, l := range lines {
		if len(in.Lines) == 0 {
			want[l.no] = l.qty - l.billedQty
		}
	}
	picked := map[int][]lineBatch{}
	known := map[int]bool{}
	for _, l := range lines {
		known[l.no] = true
	}
	for _, l := range in.Lines {
		if !known[l.LineNo] || l.Qty < 0 || math.IsNaN(l.Qty) || math.IsInf(l.Qty, 0) {
			return invoiceID, number, net, left, inputError{"a quantity to bill is not valid"}
		}
		want[l.LineNo] += l.Qty
		picked[l.LineNo] = append(picked[l.LineNo], l.Batches...)
	}

	invoiceID = uuid.NewString()
	number, err = db.NextVoucherNumber(ctx, tx, claims.CompanyID, prefix, time.Now())
	if err != nil {
		return invoiceID, number, net, left, err
	}
	// The rep who sold it sees it too; approved_by and the audit log say who billed.
	if _, err := tx.Exec(ctx, `
		INSERT INTO vouchers (id, company_id, app_sync_txn_id, voucher_type, voucher_number, voucher_date, party_id, workflow_state, sync_status,
			origin_mode, gross_amount, tax_amount, net_amount, created_by, credited_user_id, approved_by, approved_at, customer_po, order_id)
		SELECT $1, company_id, $2, $7, $3, $4::date, party_id, 'COMMITTED', 'QUEUED_OUTBOX',
			'MANUAL', 0, 0, 0, created_by, credited_user_id, $5, NOW(), customer_po, id
		FROM vouchers WHERE id::text = $6
	`, invoiceID, txn, number, db.Today(), claims.UserID, sourceID, vType); err != nil {
		return invoiceID, number, net, left, err
	}

	var gross, tax money.Paise
	n := 0
	for _, l := range lines {
		q := math.Round(want[l.no]*10000) / 10000
		rest := l.qty - l.billedQty
		if q > rest+1e-4 {
			return invoiceID, number, net, left, statusError{http.StatusConflict, "more than is left on line " + strconv.Itoa(l.no)}
		}
		if q <= 0 {
			left = left || rest > 1e-4
			continue
		}
		// A part is billed at the order's price; the last part takes the rest to
		// the paisa, and any free goods not yet given.
		taxable := money.FromRupees(l.taxable * q / l.qty)
		free := math.Floor(l.free*q/l.qty + 1e-9)
		if rest-q <= 1e-4 {
			q = rest
			taxable = money.FromRupees(l.taxable) - money.FromRupees(l.done)
			free = l.free - l.billedFree
		} else {
			left = true
			free = math.Min(free, l.free-l.billedFree)
		}
		gst := rules.ComputeGSTPaise(companyState, partyState, taxable, l.gstRate)
		info, err := loadItemUnits(ctx, tx, l.itemID)
		if err != nil {
			return invoiceID, number, net, left, err
		}
		rateUnit := l.rateUnit
		if rateUnit == "" {
			rateUnit = info.RateUnit
		}
		per := 1.0
		if u, ok := info.Ladder.Find(rateUnit); ok && u.Factor > 0 {
			per = u.Factor
		}
		boxes := math.Floor(q/per + 1e-9)
		var lineID string
		if err := tx.QueryRow(ctx, `
			INSERT INTO voucher_lines (company_id, voucher_id, line_no, item_id, batch_id, boxes, loose_pcs, free_boxes, unit_rate, gst_rate,
				cgst_amount, sgst_amount, igst_amount, scheme_hint, line_total, qty_base, free_qty_base, qty_entered, rate_unit, price_list,
				discount_pct, rep_discount_pct, order_line_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18::jsonb,$19,NULLIF($20,''),$21,$22,$23) RETURNING id::text
		`, claims.CompanyID, invoiceID, n+1, l.itemID, l.batchID, int(boxes), int(math.Round(q-boxes*per)), int(free/per), l.rate, l.gstRate,
			gst.CGST, gst.SGST, gst.IGST, l.hint, gst.GrossTotal, q, free, string(mustJSON([]units.Qty{{Unit: info.Ladder.Base, Qty: q}})), rateUnit, l.priceList,
			l.discPct, l.repDisc, l.id).Scan(&lineID); err != nil {
			return invoiceID, number, net, left, err
		}
		if err := setLineBatches(ctx, tx, claims.CompanyID, vType, lineID, l.id, l.itemID, q+free, picked[l.no]); err != nil {
			return invoiceID, number, net, left, err
		}
		n++
		gross, tax, net = gross+gst.TaxablePaise, tax+gst.TaxPaise, net+gst.GrossPaise
	}
	if n == 0 {
		return invoiceID, number, net, left, statusError{http.StatusConflict, "there is nothing left on it"}
	}
	if _, err := tx.Exec(ctx, `UPDATE vouchers SET gross_amount = $2, tax_amount = $3, net_amount = $4 WHERE id = $1`,
		invoiceID, gross.Rupees(), tax.Rupees(), net.Rupees()); err != nil {
		return invoiceID, number, net, left, err
	}
	return invoiceID, number, net, left, nil
}

// mayBeBilledInTally: the order reached Tally while invoices were made there.
func mayBeBilledInTally(inv invoicing, syncStatus string, created time.Time) bool {
	return syncStatus == "SYNCED" && inv.Since != nil && created.Before(*inv.Since)
}

// handleMakeInvoice: POST /v1/vouchers/{id}/invoice bills an order.
func (s *Server) handleMakeInvoice(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in invoiceRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	var out map[string]any
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var err error
		out, err = s.makeInvoice(r, tx, claims, r.PathValue("id"), in)
		return err
	})
	if err != nil {
		s.statusErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

// handleBillNow: POST /v1/invoices takes the same body as POST /v1/orders, and
// bills the order at once. An order that must be approved first stays an order.
func (s *Server) handleBillNow(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var allowed bool
	if err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		inv, err := loadInvoicing(r.Context(), tx, claims.CompanyID)
		allowed = inv.mayBill(claims.Role)
		return err
	}); err != nil {
		s.internalError(w, r, err)
		return
	}
	if !allowed {
		writeError(w, http.StatusConflict, "your company does not let you make invoices here")
		return
	}
	// The order's body may also carry the invoice's own fields.
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	var extra struct {
		Fields map[string]string `json:"invoice_fields"`
	}
	_ = json.Unmarshal(raw, &extra)
	r.Body = io.NopCloser(bytes.NewReader(raw))
	rec := httptest.NewRecorder()
	s.handleCreateOrder(rec, r, claims)
	var order map[string]any
	if rec.Code >= 400 || json.Unmarshal(rec.Body.Bytes(), &order) != nil || order["workflow_state"] != "COMMITTED" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(rec.Code)
		_, _ = io.Copy(w, bytes.NewReader(rec.Body.Bytes()))
		return
	}
	id, _ := order["voucher_id"].(string)
	var bill map[string]any
	err = s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var err error
		bill, err = s.makeInvoice(r, tx, claims, id, invoiceRequest{RequestID: "now-" + id, direct: true, Fields: extra.Fields})
		return err
	})
	if err != nil {
		// The order stands; say why it was not billed.
		order["invoice_error"] = "The order was placed but could not be billed. Use Make invoice on the Orders page."
		var se statusError
		if errors.As(err, &se) {
			order["invoice_error"] = "The order was placed but not billed: " + se.msg
		}
	}
	for k, v := range bill {
		order[k] = v
	}
	writeJSON(w, rec.Code, order)
}

// handleCreditNote: POST /v1/invoices/{id}/credit-note {reason, lines} takes back
// all or part of an invoice made in OrderBeat.
func (s *Server) handleCreditNote(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		invoiceRequest
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	in.Reason = clip(in.Reason, 200)
	if in.Reason == "" {
		writeError(w, http.StatusBadRequest, "a reason is required")
		return
	}
	id := r.PathValue("id")
	var out map[string]any
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		ctx := r.Context()
		if _, err := s.ensureWritableCompany(r, tx, claims.CompanyID); err != nil {
			return statusError{http.StatusForbidden, err.Error()}
		}
		var state, number string
		err := tx.QueryRow(ctx, `SELECT workflow_state, voucher_number FROM vouchers v
			WHERE id::text = $1 AND voucher_type = 'SALES_INVOICE' AND `+madeHereSQL+` FOR UPDATE`, id).Scan(&state, &number)
		if errors.Is(err, pgx.ErrNoRows) {
			return statusError{http.StatusNotFound, "make credit notes in Tally for invoices made there"}
		}
		if err != nil {
			return err
		}
		if state != "COMMITTED" {
			return statusError{http.StatusConflict, "this invoice is cancelled"}
		}
		txn := "crn-" + uuid.NewString()
		if x := clip(in.RequestID, 80); x != "" {
			txn = "crn-" + x
			var old, no string
			var net float64
			err := tx.QueryRow(ctx, `SELECT id::text, voucher_number, net_amount::float8 FROM vouchers WHERE app_sync_txn_id = $1 AND order_id::text = $2`, txn, id).Scan(&old, &no, &net)
			if err == nil {
				out = map[string]any{"credit_note_id": old, "credit_note_number": no, "net_amount": net}
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		noteID, no, net, _, err := s.partVoucher(ctx, tx, claims, id, "CREDIT_NOTE", "CN", txn, in.invoiceRequest)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE vouchers SET delivery_note = $2 WHERE id = $1`, noteID, in.Reason); err != nil {
			return err
		}
		out = map[string]any{"credit_note_id": noteID, "credit_note_number": no, "net_amount": net.Rupees()}
		return db.LogAudit(ctx, tx, claims.CompanyID, claims.UserID, "CREDIT_NOTE_MADE", "VOUCHER", noteID,
			map[string]any{"credit_note_number": no, "invoice_number": number, "reason": in.Reason, "net_amount": net.Rupees()})
	})
	if err != nil {
		s.statusErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

// handleCancelInvoice: POST /v1/invoices/{id}/cancel. The number stays used.
// One that reached Tally must be cancelled there first.
func (s *Server) handleCancelInvoice(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		Reason           string `json:"reason"`
		CancelledInTally bool   `json:"cancelled_in_tally"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	in.Reason = clip(in.Reason, 200)
	if in.Reason == "" {
		writeError(w, http.StatusBadRequest, "a reason is required")
		return
	}
	id := r.PathValue("id")
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var state, sync, number, orderID string
		err := tx.QueryRow(r.Context(), `
			SELECT workflow_state, sync_status, voucher_number, order_id::text FROM vouchers
			WHERE id::text = $1 AND app_sync_txn_id LIKE ANY (ARRAY['inv-%', 'crn-%']) FOR UPDATE
		`, id).Scan(&state, &sync, &number, &orderID)
		if errors.Is(err, pgx.ErrNoRows) {
			return statusError{http.StatusNotFound, "only invoices and credit notes made in OrderBeat can be cancelled here"}
		}
		if err != nil {
			return err
		}
		if state == "CANCELLED" {
			return statusError{http.StatusConflict, "it is already cancelled"}
		}
		if sync == "SYNCED" && !in.CancelledInTally {
			return statusError{http.StatusConflict, "it is in Tally: cancel it there first"}
		}
		if rec, found, err := loadIRN(r.Context(), tx, id); err != nil {
			return err
		} else if found && rec.Status == "ACTIVE" && !rec.Test {
			return statusError{http.StatusConflict, "it has an IRN: cancel that first, or make a credit note"}
		}
		var credited bool
		if err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM vouchers WHERE order_id::text = $1 AND workflow_state <> 'CANCELLED')`, id).Scan(&credited); err != nil {
			return err
		}
		if credited {
			return statusError{http.StatusConflict, "it has a credit note: cancel that first"}
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE vouchers SET workflow_state = 'CANCELLED', cancelled_reason = $2, updated_at = NOW(),
			    sync_status = CASE WHEN sync_status = 'SYNCED' THEN sync_status ELSE 'LOCAL_ONLY' END WHERE id::text = $1
		`, id, in.Reason); err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "INVOICE_CANCELLED", "VOUCHER", id,
			map[string]any{"invoice_number": number, "order_id": orderID, "reason": in.Reason})
	})
	if err != nil {
		s.statusErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invoice_id": id, "workflow_state": "CANCELLED"})
}

// handleCloseBilling: POST /v1/vouchers/{id}/close-billing {closed}: nothing
// more of this order will be billed here (or, closed=false, it will after all).
func (s *Server) handleCloseBilling(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		Closed *bool `json:"closed"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	closed := in.Closed == nil || *in.Closed
	id := r.PathValue("id")
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if _, err := lockOrder(r.Context(), tx, claims, id); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `UPDATE vouchers SET billing_closed = $2, updated_at = NOW() WHERE id::text = $1`, id, closed); err != nil {
			return err
		}
		return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "ORDER_BILLING_CLOSED", "VOUCHER", id, map[string]any{"closed": closed})
	})
	if err != nil {
		s.statusErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"voucher_id": id, "billing_closed": closed})
}

// voucherBilling is the billing part of a voucher's details.
func voucherBilling(ctx context.Context, tx pgx.Tx, claims *auth.Claims, id string) (map[string]any, error) {
	inv, err := loadInvoicing(ctx, tx, claims.CompanyID)
	if err != nil {
		return nil, err
	}
	var billing, orderNo, reason, sync string
	var closed, madeHere bool
	var created time.Time
	var extra []byte
	if err := tx.QueryRow(ctx, `
		SELECT `+orderBillingSQL+`, COALESCE(o.voucher_number,''), COALESCE(v.cancelled_reason,''), `+madeHereSQL+`, v.sync_status, v.billing_closed, v.created_at,
			CASE WHEN v.voucher_type = 'SALES_INVOICE' THEN COALESCE(o.extra_fields, '{}'::jsonb) || v.extra_fields ELSE v.extra_fields END
		FROM vouchers v LEFT JOIN vouchers o ON o.id = v.order_id WHERE v.id::text = $1
	`, id).Scan(&billing, &orderNo, &reason, &madeHere, &sync, &closed, &created, &extra); err != nil {
		return nil, err
	}
	fields, err := viewOrderFields(ctx, tx, claims.Role, extra)
	if err != nil {
		return nil, err
	}
	einvoice, err := einvoiceView(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	return map[string]any{"einvoice": einvoice, "fields": fields, "billing": billing, "billing_closed": closed, "order_number": orderNo, "made_here": madeHere, "cancelled_reason": reason,
		"check_tally_billing": mayBeBilledInTally(inv, sync, created)}, nil
}

// stateCodeFor works out a customer's GST state code from what Tally sends: the
// state's name, else the first two digits of the GSTIN; "" when neither says.
func stateCodeFor(stateName, gstin string) string {
	norm := func(s string) string {
		return strings.Join(strings.Fields(strings.ReplaceAll(strings.ToLower(s), "&", " and ")), " ")
	}
	if n := norm(stateName); n != "" {
		for code, name := range gstStateNames {
			if norm(name) == n {
				return code
			}
		}
	}
	if len(gstin) >= 2 {
		if _, ok := gstStateNames[gstin[:2]]; ok {
			return gstin[:2]
		}
	}
	return ""
}

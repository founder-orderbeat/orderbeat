package httpapi

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/units"
)

// Godowns and batches. The connector reads the stock of each item by godown
// and batch (tally_stock). An invoice line says which it takes from
// (voucher_line_batches): what the person billing chose, else the batch that
// expires first. Off unless the company switches it on (Invoices page).

// plainBatch is what Tally calls the batch of an item not kept by batch.
const plainBatch = "Primary Batch"

// saveTallyStock stores the stock of one item by godown and batch; with
// all_items, it drops what is kept for every item Tally no longer lists.
func saveTallyStock(ctx context.Context, tx pgx.Tx, companyID string, snap map[string]any) (string, error) {
	if all, ok := snap["all_items"].([]any); ok {
		names := []string{}
		for _, x := range all {
			names = append(names, strings.ToLower(strings.TrimSpace(fmt.Sprint(x))))
		}
		_, err := tx.Exec(ctx, `
			DELETE FROM tally_stock t USING stock_items si
			WHERE t.company_id = $1 AND si.id = t.item_id AND NOT lower(COALESCE(si.tally_name, si.name)) = ANY($2)
		`, companyID, names)
		return "", err
	}
	var id string
	err := tx.QueryRow(ctx, `
		SELECT id::text FROM stock_items WHERE company_id = $1 AND (lower(tally_name) = lower($2) OR lower(name) = lower($2))
		ORDER BY (lower(tally_name) = lower($2)) DESC NULLS LAST LIMIT 1
	`, companyID, snapStr(snap, "name")).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	info, err := loadItemUnits(ctx, tx, id)
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM tally_stock WHERE item_id = $1`, id); err != nil {
		return "", err
	}
	list, _ := snap["batches"].([]any)
	for _, x := range list {
		m, ok := x.(map[string]any)
		if !ok {
			continue
		}
		text := strings.TrimSpace(snapStr(m, "closing"))
		qty := info.Ladder.ParseQtyText(strings.TrimLeft(text, "-( "))
		if qty <= 0 || strings.HasPrefix(text, "-") || strings.HasPrefix(text, "(-)") {
			continue // nothing there to take
		}
		godown, batch, expiry := clip(snapStr(m, "godown"), 100), clip(snapStr(m, "batch"), 100), snapStr(m, "expiry")
		if strings.EqualFold(batch, plainBatch) {
			batch = ""
		}
		if godown == "" {
			godown = "Main Location"
		}
		if _, err := time.Parse("2006-01-02", expiry); err != nil {
			expiry = ""
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO tally_stock (company_id, item_id, godown_name, batch_code, expiry_date, qty_base) VALUES ($1,$2,$3,$4,NULLIF($5,'')::date,$6)
			ON CONFLICT (company_id, item_id, godown_name, batch_code) DO UPDATE SET qty_base = tally_stock.qty_base + EXCLUDED.qty_base
		`, companyID, id, godown, batch, expiry, qty); err != nil {
			return "", err
		}
	}
	return id, nil
}

// lineBatch is a quantity (in base units) from one batch in one godown.
type lineBatch struct {
	Godown  string  `json:"godown"`
	Batch   string  `json:"batch"`
	Expiry  string  `json:"expiry_date"`
	Qty     float64 `json:"qty"`
	Expired bool    `json:"expired,omitempty"`
}

func (b lineBatch) name() string {
	if b.Batch == "" {
		return b.Godown
	}
	return "batch " + b.Batch + " in " + b.Godown
}

// freeBatches lists what can still be taken of an item, best first: the
// company's usual godown, then whatever expires soonest. What invoices made
// here took but Tally has not heard of yet is already off.
func freeBatches(ctx context.Context, tx pgx.Tx, itemID, usualGodown string, lock bool) ([]lineBatch, error) {
	forUpdate := ""
	if lock { // two people billing the same item take turns
		forUpdate = "FOR UPDATE OF t"
	}
	rows, err := tx.Query(ctx, `
		SELECT t.godown_name, t.batch_code, COALESCE(t.expiry_date::text,''), COALESCE(t.expiry_date < $3::date, FALSE),
		       (t.qty_base - COALESCE((
		           SELECT SUM(b.qty_base) FROM voucher_line_batches b JOIN voucher_lines vl ON vl.id = b.voucher_line_id JOIN vouchers v ON v.id = vl.voucher_id
		           WHERE vl.item_id = t.item_id AND b.godown_name = t.godown_name AND b.batch_code = t.batch_code
		             AND v.voucher_type = 'SALES_INVOICE' AND v.workflow_state <> 'CANCELLED' AND v.sync_status <> 'SYNCED'), 0))::float8
		FROM tally_stock t WHERE t.item_id = $1
		ORDER BY ($2 <> '' AND lower(t.godown_name) = lower($2)) DESC, t.expiry_date NULLS LAST, t.qty_base DESC, t.godown_name, t.batch_code `+forUpdate,
		itemID, usualGodown, todayIST().Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []lineBatch{}
	for rows.Next() {
		var b lineBatch
		if err := rows.Scan(&b.Godown, &b.Batch, &b.Expiry, &b.Expired, &b.Qty); err != nil {
			return nil, err
		}
		if b.Qty > 1e-4 {
			out = append(out, b)
		}
	}
	return out, rows.Err()
}

// takeBatches works out which batches a quantity comes from. With nothing
// chosen it goes down the list; what the list cannot cover has no batch.
func takeBatches(free, chosen []lineBatch, qty float64) ([]lineBatch, error) {
	if len(chosen) == 0 {
		out := []lineBatch{}
		for _, b := range free {
			if b.Expired || qty <= 1e-4 {
				continue
			}
			b.Qty = math.Min(b.Qty, qty)
			qty -= b.Qty
			out = append(out, b)
		}
		return out, nil
	}
	left := append([]lineBatch{}, free...)
	out := []lineBatch{}
	sum := 0.0
	for _, c := range chosen {
		if c.Qty == 0 {
			continue
		}
		if c.Qty < 0 || math.IsNaN(c.Qty) || math.IsInf(c.Qty, 0) {
			return nil, inputError{"a batch quantity is not valid"}
		}
		found := false
		for i := range left {
			b := &left[i]
			if b.Godown != c.Godown || b.Batch != c.Batch {
				continue
			}
			found = true
			if b.Expired {
				return nil, statusError{http.StatusConflict, b.name() + " has expired"}
			}
			if c.Qty > b.Qty+1e-4 {
				return nil, statusError{http.StatusConflict, fmt.Sprintf("only %g is left of %s", b.Qty, b.name())}
			}
			b.Qty -= c.Qty
			t := *b
			t.Qty = c.Qty
			out = append(out, t)
			sum += c.Qty
		}
		if !found {
			return nil, statusError{http.StatusConflict, "there is no stock of " + c.name()}
		}
	}
	if math.Abs(sum-qty) > 1e-3 {
		return nil, inputError{fmt.Sprintf("the batches add up to %g, not %g", sum, qty)}
	}
	return out, nil
}

// setLineBatches records where an invoice or credit note line's goods come
// from or go back to. Goods come back to the batches they were sold from.
func setLineBatches(ctx context.Context, tx pgx.Tx, companyID, vType, lineID, sourceLineID, itemID string, qty float64, chosen []lineBatch) error {
	var on bool
	var godown string
	if err := tx.QueryRow(ctx, `SELECT track_batches, default_godown FROM company_policies WHERE company_id = $1`, companyID).Scan(&on, &godown); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if !on {
		return nil
	}
	var from []lineBatch
	var err error
	if vType == "CREDIT_NOTE" {
		from, err = loadLineBatches(ctx, tx, sourceLineID)
	} else {
		from, err = freeBatches(ctx, tx, itemID, godown, true)
	}
	if err != nil {
		return err
	}
	if vType != "CREDIT_NOTE" && len(from) == 0 && len(chosen) == 0 {
		return nil
	}
	take, err := takeBatches(from, chosen, qty)
	if err != nil {
		return err
	}
	for i, b := range take {
		if _, err := tx.Exec(ctx, `
			INSERT INTO voucher_line_batches (company_id, voucher_line_id, position, godown_name, batch_code, expiry_date, qty_base)
			VALUES ($1,$2,$3,$4,$5,NULLIF($6,'')::date,$7)
		`, companyID, lineID, i, b.Godown, b.Batch, b.Expiry, b.Qty); err != nil {
			return err
		}
	}
	return nil
}

func loadLineBatches(ctx context.Context, tx pgx.Tx, lineID string) ([]lineBatch, error) {
	rows, err := tx.Query(ctx, `
		SELECT godown_name, batch_code, COALESCE(expiry_date::text,''), qty_base::float8
		FROM voucher_line_batches WHERE voucher_line_id = $1 ORDER BY position
	`, lineID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []lineBatch{}
	for rows.Next() {
		var b lineBatch
		if err := rows.Scan(&b.Godown, &b.Batch, &b.Expiry, &b.Qty); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// outboxBatch is one godown and batch of a line on its way to Tally.
type outboxBatch struct {
	Godown string  `json:"godown"`
	Batch  string  `json:"batch"`
	Actual string  `json:"tally_qty"`
	Billed string  `json:"tally_billed_qty"`
	Amount float64 `json:"amount"` // before tax
}

// outboxBatches splits a line over its batches; nil when it has none. Free
// goods come out of the last batches. Amounts add up to the line's.
func outboxBatches(ctx context.Context, tx pgx.Tx, info itemUnitInfo, masters map[string]units.TallyUnit, lineID string, billed, free, taxable float64) ([]outboxBatch, error) {
	list, err := loadLineBatches(ctx, tx, lineID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	sum := 0.0
	for _, b := range list {
		sum += b.Qty
	}
	if rest := billed + free - sum; rest > 1e-4 {
		list = append(list, lineBatch{Godown: list[0].Godown, Qty: rest})
	}
	base := info.TallyBaseUnits
	if base == "" {
		base = info.RateUnit
	}
	out := []outboxBatch{}
	toBill, done := billed, 0.0
	for i, b := range list {
		q := math.Min(b.Qty, math.Max(0, toBill))
		toBill -= q
		amount := 0.0
		if billed > 0 {
			amount = math.Round(taxable*q/billed*100) / 100
		}
		if i == len(list)-1 {
			amount = math.Round((taxable-done)*100) / 100
		}
		done += amount
		batch := b.Batch
		if batch == "" {
			batch = plainBatch
		}
		out = append(out, outboxBatch{Godown: b.Godown, Batch: batch, Amount: amount,
			Actual: info.Ladder.TallyQty(b.Qty, base, masters), Billed: info.Ladder.TallyQty(q, base, masters)})
	}
	return out, nil
}

// handleOrderBatches: GET /v1/vouchers/{id}/batches: for each line of an order,
// the stock it can be billed from.
func (s *Server) handleOrderBatches(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type lineDTO struct {
		LineNo  int         `json:"line_no"`
		Batches []lineBatch `json:"batches"`
	}
	out := []lineDTO{}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		ctx := r.Context()
		inv, err := loadInvoicing(ctx, tx, claims.CompanyID)
		if err != nil || !inv.TrackBatches {
			return err
		}
		var owner string
		if err := tx.QueryRow(ctx, `SELECT COALESCE(created_by::text,'') FROM vouchers WHERE id::text = $1`, r.PathValue("id")).Scan(&owner); errors.Is(err, pgx.ErrNoRows) {
			return statusError{http.StatusNotFound, "order not found"}
		} else if err != nil {
			return err
		}
		scope, err := resolveDataScope(ctx, tx, claims)
		if err != nil {
			return err
		}
		if claims.Role != RoleAdmin && claims.Role != RoleAccountant && !scope.Contains(owner) {
			return statusError{http.StatusNotFound, "order not found"}
		}
		rows, err := tx.Query(ctx, `SELECT line_no, item_id::text FROM voucher_lines WHERE voucher_id::text = $1 ORDER BY line_no`, r.PathValue("id"))
		if err != nil {
			return err
		}
		type row struct {
			no   int
			item string
		}
		var list []row
		for rows.Next() {
			var x row
			if err := rows.Scan(&x.no, &x.item); err != nil {
				rows.Close()
				return err
			}
			list = append(list, x)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, x := range list {
			b, err := freeBatches(ctx, tx, x.item, inv.Godown, false)
			if err != nil {
				return err
			}
			out = append(out, lineDTO{x.no, b})
		}
		return nil
	})
	if err != nil {
		s.statusErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": out})
}

// tallyStockList is the stock by godown and batch, for the items page.
func tallyStockList(ctx context.Context, tx pgx.Tx) ([]map[string]any, error) {
	rows, err := tx.Query(ctx, `
		SELECT t.item_id::text, si.sku, si.name, t.godown_name, t.batch_code, COALESCE(t.expiry_date::text,''), t.qty_base::float8,
		       COALESCE(t.expiry_date - $1::date, 99999)
		FROM tally_stock t JOIN stock_items si ON si.id = t.item_id
		ORDER BY t.expiry_date NULLS LAST, si.name, t.godown_name, t.batch_code LIMIT 2000
	`, todayIST().Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	type rec struct {
		item, sku, name, godown, batch, expiry string
		qty                                    float64
		days                                   int
	}
	var list []rec
	for rows.Next() {
		var x rec
		if err := rows.Scan(&x.item, &x.sku, &x.name, &x.godown, &x.batch, &x.expiry, &x.qty, &x.days); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, x)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []map[string]any{}
	ladders := map[string]itemUnitInfo{}
	for _, x := range list {
		info, ok := ladders[x.item]
		if !ok {
			if info, err = loadItemUnits(ctx, tx, x.item); err != nil {
				return nil, err
			}
			ladders[x.item] = info
		}
		out = append(out, map[string]any{"id": x.item + "|" + x.godown + "|" + x.batch, "item_id": x.item, "sku": x.sku, "item_name": x.name,
			"godown_name": x.godown, "batch_code": x.batch, "expiry_date": x.expiry, "qty_text": info.Ladder.Format(x.qty),
			"expired": x.days < 0, "expires_soon": x.days >= 0 && x.days <= 60, "available_boxes": 0, "reserved_boxes": 0})
	}
	return out, nil
}

// batchText is what a printed invoice says about a line's batches.
func batchText(list []lineBatch) string {
	var out []string
	for _, b := range list {
		if b.Batch == "" {
			continue
		}
		t := b.Batch
		if b.Expiry != "" {
			t += " (exp " + b.Expiry + ")"
		}
		out = append(out, t)
	}
	return strings.Join(out, ", ")
}

func jsonBool(p *bool, cur bool) bool {
	if p == nil {
		return cur
	}
	return *p
}

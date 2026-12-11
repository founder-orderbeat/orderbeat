package httpapi

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/orderbeat/backend-api/backend/internal/money"
	"github.com/orderbeat/backend-api/backend/internal/rules"
)

// Vouchers, balances and stock read from Tally.

// tallyVoucherTypes maps a sync stream to the voucher type it holds.
var tallyVoucherTypes = map[string]string{
	"VCH_SALES_ORDER": "SALES_ORDER", "VCH_SALES": "SALES_INVOICE", "VCH_RECEIPT": "RECEIPT", "VCH_CREDIT_NOTE": "CREDIT_NOTE",
}

// figureStreams change without a Tally alter ID, so they keep no position.
var figureStreams = map[string]bool{"BALANCE": true, "STOCK": true, "BATCHES": true}

type tallyLine struct {
	item, rateUnit  string
	qty, free, rate float64
	amount          float64
	orderNo, itemID string
	gstRate         float64
	info            itemUnitInfo
}

func tallyDate(snap map[string]any) string {
	for _, layout := range []string{"2006-01-02", "20060102", "2-Jan-2006", "2-Jan-06"} {
		if d, err := time.Parse(layout, snapStr(snap, "voucher_date", "date")); err == nil {
			return d.Format("2006-01-02")
		}
	}
	return ""
}

// readTallyLines matches the lines Tally sent to items; unknown items are skipped.
func readTallyLines(ctx context.Context, tx pgx.Tx, companyID string, snap map[string]any) ([]tallyLine, error) {
	raw, _ := snap["lines"].([]any)
	var out []tallyLine
	for _, x := range raw {
		m, ok := x.(map[string]any)
		if !ok {
			continue
		}
		l := tallyLine{item: snapStr(m, "item"), amount: snapFloat(m, "amount"), orderNo: snapStr(m, "order_no")}
		rows, err := tx.Query(ctx, `
			SELECT id::text, gst_rate::float8 FROM stock_items
			WHERE company_id = $1 AND (lower(tally_name) = lower($2) OR lower(name) = lower($2))
			ORDER BY (lower(tally_name) = lower($2)) DESC NULLS LAST LIMIT 1
		`, companyID, l.item)
		if err != nil {
			return nil, err
		}
		found := rows.Next()
		if found {
			err = rows.Scan(&l.itemID, &l.gstRate)
		}
		rows.Close()
		if err == nil {
			err = rows.Err()
		}
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		if l.info, err = loadItemUnits(ctx, tx, l.itemID); err != nil {
			return nil, err
		}
		actual, billed := l.info.Ladder.ParseQtyText(snapStr(m, "actual")), l.info.Ladder.ParseQtyText(snapStr(m, "billed"))
		l.qty = billed
		if l.qty <= 0 {
			l.qty = actual
		}
		l.free = math.Max(0, actual-l.qty)
		rate := snapStr(m, "rate")
		l.rate, _ = leadingNumber(rate)
		l.rateUnit = l.info.RateUnit
		if i := strings.LastIndex(rate, "/"); i >= 0 {
			if u, ok := l.info.Ladder.Find(rate[i+1:]); ok {
				l.rateUnit = u.Name
			}
		}
		out = append(out, l)
	}
	return out, nil
}

// saveTallyVoucher stores a voucher entered in Tally, or what changed on it.
// id is "" for one not seen before.
func saveTallyVoucher(ctx context.Context, tx pgx.Tx, companyID, vType, id string, in syncPullDelta, snap map[string]any) (string, error) {
	lines, err := readTallyLines(ctx, tx, companyID, snap)
	if err != nil {
		return "", err
	}
	net := in.TallyNetAmt
	if net == 0 {
		net = snapFloat(snap, "net_amount")
	}
	net = math.Abs(net)
	gross := net
	if len(lines) > 0 {
		gross = 0
		for _, l := range lines {
			gross += l.amount
		}
		gross = math.Min(gross, net)
	}
	tax := math.Max(0, net-gross)
	state := "COMMITTED"
	if c, _ := snap["cancelled"].(bool); c {
		state = "CANCELLED"
	}
	var partyID *string
	var partyState, companyState string
	if err := tx.QueryRow(ctx, `SELECT state_code FROM companies WHERE id = $1`, companyID).Scan(&companyState); err != nil {
		return "", err
	}
	if name := snapStr(snap, "party_name"); name != "" {
		var pid string
		err := tx.QueryRow(ctx, `
			SELECT id::text, COALESCE(state_code,'') FROM parties
			WHERE company_id = $1 AND (lower(tally_name) = lower($2) OR lower(name) = lower($2))
			ORDER BY (lower(tally_name) = lower($2)) DESC NULLS LAST LIMIT 1
		`, companyID, name).Scan(&pid, &partyState)
		if err == nil {
			partyID = &pid
		} else if err != pgx.ErrNoRows {
			return "", err
		}
	}
	date := tallyDate(snap)
	if id == "" {
		id = uuid.NewString()
		txn := "TALLY-" + in.TallyRemoteID
		if in.TallyRemoteID == "" {
			txn = "TALLY-" + uuid.NewString()
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO vouchers (id, company_id, app_sync_txn_id, tally_remote_id, tally_alter_id, voucher_type, voucher_number, voucher_date,
				party_id, workflow_state, sync_status, origin_mode, gross_amount, tax_amount, net_amount)
			VALUES ($1,$2,$3,NULLIF($4,''),$5,$6,$7,COALESCE(NULLIF($8,'')::date, CURRENT_DATE),$9,$10,'SYNCED','MANUAL',$11,$12,$13)
		`, id, companyID, txn, in.TallyRemoteID, in.TallyAlterID, vType, snapStr(snap, "voucher_number"), date, partyID, state, gross, tax, net); err != nil {
			return "", err
		}
	} else if _, err := tx.Exec(ctx, `
		UPDATE vouchers SET tally_alter_id = $2, voucher_date = COALESCE(NULLIF($3,'')::date, voucher_date), party_id = COALESCE($4, party_id),
			workflow_state = $5, gross_amount = $6, tax_amount = $7, net_amount = $8, updated_at = NOW() WHERE id = $1
	`, id, in.TallyAlterID, date, partyID, state, gross, tax, net); err != nil {
		return "", err
	}
	if vType == "RECEIPT" {
		return id, nil
	}

	// Which order it bills: the one its lines name, else an unbilled order of the
	// same customer for the same amount.
	var orderID string
	if vType == "SALES_INVOICE" && partyID != nil {
		named := ""
		for _, l := range lines {
			if l.orderNo != "" {
				named = l.orderNo
				break
			}
		}
		err := tx.QueryRow(ctx, `
			SELECT v.id::text FROM vouchers v
			WHERE v.voucher_type = 'SALES_ORDER' AND v.party_id = $1 AND v.workflow_state = 'COMMITTED' AND (
				($2 <> '' AND v.voucher_number = $2) OR
				($2 = '' AND v.net_amount > 0 AND abs(v.net_amount - $3) <= 1 AND NOT v.billing_closed
				 AND v.voucher_date <= COALESCE(NULLIF($4,'')::date, CURRENT_DATE) AND v.voucher_date >= COALESCE(NULLIF($4,'')::date, CURRENT_DATE) - 60
				 AND NOT EXISTS (SELECT 1 FROM vouchers i WHERE i.order_id = v.id AND i.id <> $5 AND i.workflow_state <> 'CANCELLED')))
			ORDER BY v.voucher_date DESC, v.created_at DESC LIMIT 1
		`, *partyID, named, net, date, id).Scan(&orderID)
		if err != nil && err != pgx.ErrNoRows {
			return "", err
		}
		if _, err := tx.Exec(ctx, `UPDATE vouchers SET order_id = NULLIF($2,'')::uuid,
			credited_user_id = (SELECT COALESCE(o.credited_user_id, o.created_by) FROM vouchers o WHERE o.id = NULLIF($2,'')::uuid),
			created_by = (SELECT o.created_by FROM vouchers o WHERE o.id = NULLIF($2,'')::uuid) WHERE id = $1`, id, orderID); err != nil {
			return "", err
		}
	}

	if vType == "CREDIT_NOTE" && partyID != nil { // comes off the sales of whoever looks after the customer
		if _, err := tx.Exec(ctx, `
			UPDATE vouchers SET credited_user_id = COALESCE(credited_user_id, x.rep), created_by = COALESCE(created_by, x.rep)
			FROM (SELECT COALESCE(NULLIF($2,'')::uuid, (
				SELECT COALESCE(o.credited_user_id, o.created_by) FROM vouchers o
				WHERE o.party_id = $3 AND o.voucher_type = 'SALES_ORDER' ORDER BY o.voucher_date DESC, o.created_at DESC LIMIT 1)) AS rep) x
			WHERE vouchers.id = $1
		`, id, partyOwnerRep(ctx, tx, *partyID), *partyID); err != nil {
			return "", err
		}
	}

	if _, err := tx.Exec(ctx, `DELETE FROM voucher_lines WHERE voucher_id = $1`, id); err != nil {
		return "", err
	}
	used := map[string]bool{}
	for i, l := range lines {
		gst := rules.ComputeGSTPaise(companyState, partyState, money.FromRupees(l.amount), l.gstRate)
		var orderLine *string
		if orderID != "" {
			rows, err := tx.Query(ctx, `SELECT id::text FROM voucher_lines WHERE voucher_id = $1 AND item_id = $2 ORDER BY line_no`, orderID, l.itemID)
			if err != nil {
				return "", err
			}
			ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return "", err
			}
			for _, x := range ids {
				if !used[x] || orderLine == nil {
					v := x
					orderLine = &v
				}
				if !used[x] {
					break
				}
			}
			if orderLine != nil {
				used[*orderLine] = true
			}
		}
		per := 1.0
		if u, ok := l.info.Ladder.Find(l.rateUnit); ok && u.Factor > 0 {
			per = u.Factor
		}
		boxes := math.Floor(l.qty/per + 1e-9)
		if _, err := tx.Exec(ctx, `
			INSERT INTO voucher_lines (company_id, voucher_id, line_no, item_id, boxes, loose_pcs, free_boxes, unit_rate, gst_rate,
				cgst_amount, sgst_amount, igst_amount, scheme_hint, line_total, qty_base, free_qty_base, rate_unit, order_line_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,'',$13,$14,$15,$16,$17)
		`, companyID, id, i+1, l.itemID, int(boxes), int(math.Round(l.qty-boxes*per)), int(l.free/per), l.rate, l.gstRate,
			gst.CGST, gst.SGST, gst.IGST, gst.GrossTotal, l.qty, l.free, l.rateUnit, orderLine); err != nil {
			return "", err
		}
	}
	return id, nil
}

// markCancelledInTally follows a cancellation made in Tally of a voucher made here.
func markCancelledInTally(ctx context.Context, tx pgx.Tx, id string, snap map[string]any) error {
	if c, _ := snap["cancelled"].(bool); !c {
		return nil
	}
	_, err := tx.Exec(ctx, `
		UPDATE vouchers SET workflow_state = 'CANCELLED', cancelled_reason = COALESCE(cancelled_reason, 'Cancelled in Tally'), updated_at = NOW()
		WHERE id = $1 AND workflow_state <> 'CANCELLED'
	`, id)
	return err
}

// applyTallyFigure stores a balance or a stock figure.
func applyTallyFigure(ctx context.Context, tx pgx.Tx, companyID string, in syncPullDelta, snap map[string]any) (string, error) {
	table := "parties"
	if strings.EqualFold(in.StreamName, "STOCK") {
		table = "stock_items"
	}
	var id string
	err := tx.QueryRow(ctx, fmt.Sprintf(`
		SELECT id::text FROM %s WHERE company_id = $1 AND (tally_guid = $2 OR lower(tally_name) = lower($3))
		ORDER BY (tally_guid = $2) DESC NULLS LAST LIMIT 1`, table), companyID, in.TallyRemoteID, snapStr(snap, "name")).Scan(&id)
	if err == pgx.ErrNoRows {
		return "", nil // not a record OrderBeat keeps
	}
	if err != nil {
		return "", err
	}
	if table == "parties" {
		return id, setBalance(ctx, tx, id, -snapFloat(snap, "amount"))
	}
	info, err := loadItemUnits(ctx, tx, id)
	if err != nil {
		return "", err
	}
	text := snapStr(snap, "closing")
	qty := info.Ladder.ParseQtyText(strings.TrimLeft(text, "-( "))
	if qty == 0 && strings.Trim(text, "-0. ") != "" && !strings.HasPrefix(strings.TrimLeft(text, "-( "), "0") {
		return id, nil // written in a way we cannot read: keep the last figure
	}
	if strings.HasPrefix(text, "-") || strings.HasPrefix(text, "(-)") {
		qty = -qty
	}
	_, err = tx.Exec(ctx, `UPDATE stock_items SET tally_stock = $2, tally_stock_at = NOW() WHERE id = $1`, id, qty)
	return id, err
}

// setBalance stores what a customer owes by Tally's books, allowing for
// payments and invoices made here that Tally does not have yet.
func setBalance(ctx context.Context, tx pgx.Tx, partyID string, due float64) error {
	_, err := tx.Exec(ctx, `
		UPDATE parties SET open_due = $2::numeric + COALESCE((
			SELECT SUM(CASE v.voucher_type WHEN 'SALES_INVOICE' THEN v.net_amount ELSE -v.net_amount END) FROM vouchers v
			WHERE v.party_id = parties.id AND v.workflow_state = 'COMMITTED' AND v.sync_status IN ('QUEUED_OUTBOX', 'FAILED_DLQ')
			  AND v.voucher_type IN ('SALES_INVOICE', 'RECEIPT', 'CREDIT_NOTE')), 0)
		WHERE id = $1
	`, partyID, due)
	return err
}

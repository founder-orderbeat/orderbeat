package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orderbeat/backend-api/backend/internal/tdlplan"
)

// Order fields kept in step with custom fields on Tally's vouchers. The field
// is named on the Order Fields page; what Tally needs to write it (its type
// and number) comes from the search for custom fields, kept in tally_fields
// with entity ORDER.

func (f orderField) reads() bool  { return f.TallyMode == modeFrom || f.TallyMode == modeBoth }
func (f orderField) writes() bool { return f.TallyMode == modeTo || f.TallyMode == modeBoth }

// tallyOrderField is a custom field found on Tally's vouchers.
type tallyOrderField struct {
	Name    string   `json:"name"`
	Samples []string `json:"samples"`
	udfType string
	index   int
}

func loadTallyOrderFields(ctx context.Context, tx pgx.Tx) ([]tallyOrderField, error) {
	rows, err := tx.Query(ctx, `SELECT tally_name, samples, udf_type, udf_index FROM tally_fields WHERE entity = 'ORDER' ORDER BY tally_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []tallyOrderField{}
	for rows.Next() {
		f := tallyOrderField{Samples: []string{}}
		var raw []byte
		if err := rows.Scan(&f.Name, &raw, &f.udfType, &f.index); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &f.Samples)
		out = append(out, f)
	}
	return out, rows.Err()
}

// checkOrderFieldSync checks and tidies the Tally part of the fields.
func checkOrderFieldSync(ctx context.Context, tx pgx.Tx, fields []orderField) error {
	found, err := loadTallyOrderFields(ctx, tx)
	if err != nil {
		return err
	}
	addon, err := usesAddon(ctx, tx)
	if err != nil {
		return err
	}
	old, err := oldAddon(ctx, tx, tdlplan.InvoiceVersion)
	if err != nil {
		return err
	}
	used := map[string]string{}
	for i := range fields {
		f := &fields[i]
		f.TallyName = strings.TrimSpace(f.TallyName)
		switch f.TallyMode {
		case "", modeOff:
			f.TallyMode, f.TallyName = modeOff, ""
			continue
		case modeFrom, modeTo, modeBoth:
		default:
			return inputError{f.Label + ": choose how it syncs with Tally"}
		}
		if !reTallyName.MatchString(f.TallyName) {
			return inputError{f.Label + ": enter the field's name in Tally: letters, numbers, spaces and _ only"}
		}
		if addon && f.AppliesTo == "INVOICE" {
			return inputError{"the Tally add-on cannot read or write " + f.Label + " on invoices yet; this needs the LAN connector"}
		}
		if addon && f.writes() {
			return inputError{"the Tally add-on can only read " + f.Label + " from Tally: choose From Tally, or use the LAN connector"}
		}
		key := strings.ToUpper(f.TallyName)
		if other := used[key]; other != "" {
			return inputError{f.Label + " and " + other + " use the same Tally field"}
		}
		used[key] = f.Label
		if old {
			return inputError{"your Tally add-on is too old to read order fields. Install version " + tdlplan.InvoiceVersion + " or later"}
		}
		if f.writes() {
			known := false
			for _, t := range found {
				known = known || (strings.EqualFold(t.Name, f.TallyName) && t.index > 0)
			}
			if !known {
				return inputError{"OrderBeat has not seen " + f.TallyName + " on a Tally order yet. Fill it in on one order there, then use Find fields in Tally"}
			}
		}
	}
	return nil
}

// agentVoucherFields is what the connector reads from each order and invoice.
func agentVoucherFields(ctx context.Context, tx pgx.Tx) ([]map[string]string, error) {
	all, err := loadOrderFields(ctx, tx)
	if err != nil {
		return nil, err
	}
	out := []map[string]string{}
	for _, f := range all {
		if f.reads() && !f.archived {
			out = append(out, map[string]string{"id": f.ID, "tag": f.TallyName})
		}
	}
	return out, nil
}

// outgoingOrderFields returns a function that turns an order's values into the
// Tally fields to write with it.
func outgoingOrderFields(ctx context.Context, tx pgx.Tx) (func(raw []byte) []outboxTallyField, error) {
	all, err := loadOrderFields(ctx, tx)
	if err != nil {
		return nil, err
	}
	found, err := loadTallyOrderFields(ctx, tx)
	if err != nil {
		return nil, err
	}
	return func(raw []byte) []outboxTallyField {
		vals := map[string]string{}
		_ = json.Unmarshal(raw, &vals)
		var out []outboxTallyField
		for _, f := range all {
			v := vals[f.ID]
			if v == "" || f.archived || !f.writes() {
				continue
			}
			if f.Kind == "DATE" {
				v = strings.ReplaceAll(v, "-", "")
			}
			for _, t := range found {
				if strings.EqualFold(t.Name, f.TallyName) && t.index > 0 {
					out = append(out, outboxTallyField{TallyName: t.Name, UDFType: t.udfType, UDFIndex: t.index, Value: v})
				}
			}
		}
		return out
	}, nil
}

// fromTally turns a value as Tally writes it into one the field can hold.
func (f orderField) fromTally(v string) (string, bool) {
	v = strings.TrimSpace(v)
	switch f.Kind {
	case "NUMBER":
		n, ok := leadingNumber(v)
		if !ok {
			return "", false
		}
		v = fmt.Sprint(n)
	case "DATE":
		ok := false
		for _, layout := range []string{"2006-01-02", "20060102", "2-Jan-2006", "2-Jan-06"} {
			if d, err := time.Parse(layout, v); err == nil {
				v, ok = d.Format("2006-01-02"), true
				break
			}
		}
		if !ok {
			return "", false
		}
	case "YESNO":
		switch strings.ToLower(v) {
		case "yes", "y", "true", "1":
			v = "Yes"
		case "no", "n", "false", "0":
			v = "No"
		}
	case "LIST":
		for _, o := range f.Options {
			if strings.EqualFold(o, v) {
				v = o
			}
		}
	}
	v, err := f.clean(v)
	return v, err == nil && v != ""
}

// applyTallyOrderFields stores the values Tally has on an order or invoice.
// An invoice's order fields belong to the order it bills; its invoice fields
// stay on the invoice.
func applyTallyOrderFields(ctx context.Context, tx pgx.Tx, voucherID string, sent map[string]any) error {
	all, err := loadOrderFields(ctx, tx)
	if err != nil {
		return err
	}
	order, invoice := map[string]string{}, map[string]string{}
	for _, f := range all {
		raw, ok := sent[f.ID]
		if !ok || !f.reads() || f.archived {
			continue
		}
		if v, ok := f.fromTally(fmt.Sprint(raw)); ok {
			if f.on("INVOICE") {
				invoice[f.ID] = v
			} else {
				order[f.ID] = v
			}
		}
	}
	if len(order) > 0 {
		raw, _ := json.Marshal(order)
		if _, err := tx.Exec(ctx, `
			UPDATE vouchers SET extra_fields = extra_fields || $2::jsonb
			WHERE id = (SELECT CASE WHEN voucher_type = 'SALES_INVOICE' THEN COALESCE(order_id, id) ELSE id END FROM vouchers WHERE id::text = $1)
		`, voucherID, string(raw)); err != nil {
			return err
		}
	}
	if len(invoice) > 0 {
		raw, _ := json.Marshal(invoice)
		if _, err := tx.Exec(ctx, `
			UPDATE vouchers SET extra_fields = extra_fields || $2::jsonb WHERE id::text = $1 AND voucher_type = 'SALES_INVOICE'
		`, voucherID, string(raw)); err != nil {
			return err
		}
	}
	return nil
}

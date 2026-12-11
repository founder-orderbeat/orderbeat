//go:build e2e

package e2e

import "testing"

// Vouchers, balances and stock as the connector sends them from Tally.
func TestVouchersAndStockFromTally(t *testing.T) {
	tn := w.B
	admin := tn.admin()
	key := agentKey(t, tn)
	pull := func(recs ...map[string]any) {
		t.Helper()
		for _, x := range recs {
			x["company_id"] = tn.CompanyID
		}
		r, err := call("POST", "/v1/sync/pull", key, map[string]any{"company_id": tn.CompanyID, "items": recs}, "X-Company-ID", tn.CompanyID)
		if err != nil || r.Status != 200 {
			t.Fatalf("pull: %v %s", err, r)
		}
	}
	rec := func(stream, id string, alter int, snap map[string]any) map[string]any {
		return map[string]any{"stream_name": stream, "tally_remote_id": id + "-" + w.Run, "tally_alter_id": alter, "tally_snapshot": snap}
	}
	shop, item := "E2E Books Store "+w.Run, "E2E Books Item "+w.Run
	pull(rec("LEDGER_PARTY", "bk-led", 1000, map[string]any{"name": shop, "parent": "Sundry Debtors", "state_name": "Karnataka", "closing_balance": -500}),
		rec("STOCK_ITEM", "bk-item", 1001, map[string]any{"name": item, "stock_group": "Any Group", "gst_rate": 5, "wholesale_rate": 100, "base_units": "Pcs"}))
	party := func() map[string]any {
		return findBy(items(t, ok(t, admin, "GET", "/v1/parties?q="+"E2E+Books+Store+"+w.Run, nil)), "name", shop)
	}
	stock := func() map[string]any {
		return findBy(items(t, ok(t, admin, "GET", "/v1/items?q="+"E2E+Books+Item+"+w.Run, nil)), "name", item)
	}
	if p := party(); p == nil || !near(num(p, "open_due"), 500) {
		t.Fatalf("a Tally debit of 500 is 500 owed: %v", p)
	}
	if s := stock(); s == nil || s["available"] != nil {
		t.Fatalf("stock shown before Tally gave it: %v", s)
	}
	pull(rec("BALANCE", "bk-led", 0, map[string]any{"name": shop, "closing": "750.00 Dr", "amount": -750}),
		rec("STOCK", "bk-item", 0, map[string]any{"name": item, "closing": " 100 Pcs"}),
		rec("STOCK", "no-such", 0, map[string]any{"name": "unknown", "closing": "5 Pcs"}))
	if p := party(); !near(num(p, "open_due"), 750) {
		t.Errorf("balance %v", p["open_due"])
	}
	if s := stock(); !near(num(s, "available"), 100) {
		t.Errorf("stock %v", s["available"])
	}

	// An order and the invoice that bills it, both entered in Tally.
	line := func(qty, no string, amount float64) []map[string]any {
		return []map[string]any{{"item": item, "actual": qty, "billed": qty, "rate": "100.00/Pcs", "amount": amount, "order_no": no}}
	}
	today := "2026-12-10"
	if d := str(placeOrder(t, tn.Users["FIELD_REP"], tn.PartyID, []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}, nil), "voucher_date"); len(d) == 10 {
		today = d
	}
	voucher := func(no string, lines any, net float64, extra map[string]any) map[string]any {
		s := map[string]any{"voucher_number": no, "party_name": shop, "voucher_date": today, "net_amount": net, "lines": lines}
		for k, v := range extra {
			s[k] = v
		}
		return s
	}
	find := func(no string) map[string]any {
		return findBy(items(t, ok(t, admin, "GET", "/v1/vouchers?q="+no, nil)), "voucher_number", no)
	}
	so, si, rc := "TSO"+w.Run, "TSI"+w.Run, "TRC"+w.Run
	pull(rec("VCH_SALES_ORDER", "bk-so", 1010, voucher(so, line("10 Pcs", "", 1000), 1050, nil)))
	if v := find(so); v == nil || str(v, "party_name") != shop || str(v, "voucher_date") != today {
		t.Fatalf("order from Tally without its customer or date: %v", v)
	}
	pull(rec("VCH_SALES", "bk-si", 1011, voucher(si, line("4 Pcs", so, 400), 420, nil)))
	if v := find(so); str(v, "billing") != "PART" {
		t.Errorf("order billing %v", v["billing"])
	}
	inv := find(si)
	if inv == nil || str(inv, "voucher_type") != "SALES_INVOICE" || str(inv, "order_number") != so || inv["made_here"] == true {
		t.Fatalf("invoice from Tally: %v", inv)
	}
	// Edited in Tally: the rest is billed on it too. The same record twice is one invoice.
	pull(rec("VCH_SALES", "bk-si", 1012, voucher(si, line("10 Pcs", so, 1000), 1050, nil)),
		rec("VCH_SALES", "bk-si", 1012, voucher(si, line("10 Pcs", so, 1000), 1050, nil)))
	if v := find(si); !near(num(v, "net_amount"), 1050) {
		t.Errorf("edited invoice: %v", v)
	}
	if v := find(so); str(v, "billing") != "BILLED" {
		t.Errorf("order billing %v", v["billing"])
	}
	admin.must(t, []int{404}, "POST", "/v1/invoices/"+str(inv, "id")+"/cancel", map[string]any{"reason": "x"})
	pull(rec("VCH_RECEIPT", "bk-rc", 1013, voucher(rc, nil, 300, nil)), rec("VCH_CREDIT_NOTE", "bk-cn", 1014, voucher("TCN"+w.Run, line("1 Pcs", "", 100), 105, nil)))
	if v := find(rc); str(v, "voucher_type") != "RECEIPT" || !near(num(v, "net_amount"), 300) {
		t.Errorf("payment: %v", v)
	}
	if v := find("TCN" + w.Run); str(v, "voucher_type") != "CREDIT_NOTE" {
		t.Errorf("credit note: %v", v)
	}
	// Cancelled in Tally: the order is open again.
	pull(rec("VCH_SALES", "bk-si", 1015, voucher(si, line("10 Pcs", so, 1000), 1050, map[string]any{"cancelled": true})))
	if v := find(so); str(v, "billing") != "" {
		t.Errorf("order billing after its invoice was cancelled: %v", v["billing"])
	}
	if s := stock(); !near(num(s, "available"), 90) {
		t.Errorf("ten on order, so 90 available, not %v", s["available"])
	}
}

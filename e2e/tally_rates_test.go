//go:build e2e

package e2e

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Addresses, price levels and dated rates as the connector sends them from Tally.
func TestAddressesAndRatesFromTally(t *testing.T) {
	tn := w.B
	admin := tn.admin()
	key := agentKey(t, tn)
	alter := 2000
	pull := func(stream, id string, snap map[string]any) {
		t.Helper()
		alter++
		x := map[string]any{"company_id": tn.CompanyID, "stream_name": stream, "tally_remote_id": id + "-" + w.Run, "tally_alter_id": alter, "tally_snapshot": snap}
		r, err := call("POST", "/v1/sync/pull", key, map[string]any{"company_id": tn.CompanyID, "items": []any{x}}, "X-Company-ID", tn.CompanyID)
		if err != nil || r.Status != 200 {
			t.Fatalf("pull: %v %s", err, r)
		}
	}
	day := func(n int) string { return time.Now().AddDate(0, 0, n).Format("2006-01-02") }
	shop, item, level := "E2E Rates Store "+w.Run, "E2E Rates Item "+w.Run, "Wholesale "+w.Run
	rate := func(list, from, rate, disc string) map[string]any {
		return map[string]any{"list": list, "from": from, "rate": rate, "discount": disc}
	}
	ledger := func(addr, level string) {
		pull("LEDGER_PARTY", "rt-led", map[string]any{"name": shop, "parent": "Sundry Debtors", "state_name": "Karnataka",
			"fields": map[string]any{"std.CUSTOMER.address": addr, "std.CUSTOMER.pincode": "560001", "std.CUSTOMER.price_level": level}})
	}
	stock := func(rates ...any) {
		pull("STOCK_ITEM", "rt-item", map[string]any{"name": item, "stock_group": "Any Group", "gst_rate": 5, "wholesale_rate": 100, "base_units": "Pcs", "rates": rates})
	}
	ledger("Shop 9\nBrigade Road\nBengaluru", level)
	stock(rate("", day(-30), "90/Pcs", ""), rate("", day(-1), "100/Pcs", ""), rate("", day(10), "110/Pcs", ""),
		rate(level, day(-5), "80/Pcs", "10"), rate(level, day(10), "85/Pcs", ""))

	find := func(path, name string) map[string]any {
		return findBy(items(t, ok(t, admin, "GET", path+"?q="+url.QueryEscape(name), nil)), "name", name)
	}
	p := find("/v1/parties", shop)
	if str(p, "address_line1") != "Shop 9" || str(p, "address_line2") != "Brigade Road, Bengaluru" || str(p, "pincode") != "560001" || str(p, "price_list") != level {
		t.Fatalf("customer from Tally: %v", p)
	}
	it := find("/v1/items", item)
	if !near(num(it, "wholesale_rate"), 100) {
		t.Errorf("rate in force %v", it["wholesale_rate"])
	}
	lists := items(t, ok(t, admin, "GET", "/v1/price-lists", nil))
	l := findBy(lists, "name", level)
	if l == nil || str(l, "source") != "TALLY" || num(l, "items") != 1 || num(l, "customers") != 1 || num(l, "upcoming") != 1 {
		t.Fatalf("price list from Tally: %v", l)
	}
	// An order is priced from it: 80 less 10%.
	o := placeOrder(t, tn.Users["FIELD_REP"], str(p, "id"), []map[string]any{{"sku": str(it, "sku"), "quantities": []map[string]any{{"unit": "Pcs", "qty": 10}}}}, map[string]any{"rep_lat": nil, "rep_lng": nil})
	if !near(num(o, "gross_amount"), 720) {
		t.Errorf("order at the Tally price level: %v", o)
	}
	listURL := "/v1/price-lists/" + url.PathEscape(level)
	admin.must(t, []int{409}, "PUT", listURL, map[string]any{"rates": []any{}})
	admin.must(t, []int{409}, "DELETE", listURL, nil)

	// The level loses its price; the address changes in Tally; ours is not lost when Tally says nothing new.
	stock(rate("", day(-1), "100/Pcs", ""))
	if l := findBy(items(t, ok(t, admin, "GET", "/v1/price-lists", nil)), "name", level); num(l, "items") != 0 {
		t.Errorf("a price taken away in Tally: %v", l)
	}
	ok(t, admin, "PATCH", "/v1/parties/"+str(p, "id"), map[string]any{"address_line1": "Shop 10"})
	ledger("Shop 9\nBrigade Road\nBengaluru", level)
	if p := find("/v1/parties", shop); str(p, "address_line1") != "Shop 10" {
		t.Errorf("an edit here was undone: %v", p["address_line1"])
	}

	// A list made here is not taken over by a price level of the same name.
	own := "Own " + w.Run
	ok(t, admin, "PUT", "/v1/price-lists/"+url.PathEscape(own), map[string]any{"rates": []map[string]any{{"sku": str(it, "sku"), "rate": 70}}})
	stock(rate(own, day(-1), "60/Pcs", ""))
	rates := items(t, ok(t, admin, "GET", "/v1/price-lists/"+url.PathEscape(own)+"/rates", nil))
	if len(rates) != 1 || !near(num(rates[0], "rate"), 70) {
		t.Errorf("own list taken over: %v", rates)
	}
}

// Stock by godown and batch, and invoices that take from it.
func TestGodownsAndBatches(t *testing.T) {
	tn := w.A
	admin, rep := tn.admin(), tn.Users["FIELD_REP"]
	key := agentKey(t, tn)
	pull := func(stream string, alter int, snap map[string]any) {
		t.Helper()
		x := map[string]any{"company_id": tn.CompanyID, "stream_name": stream, "tally_remote_id": stream + "-btc-" + w.Run, "tally_alter_id": alter, "tally_snapshot": snap}
		r, err := call("POST", "/v1/sync/pull", key, map[string]any{"company_id": tn.CompanyID, "items": []any{x}}, "X-Company-ID", tn.CompanyID)
		if err != nil || r.Status != 200 {
			t.Fatalf("pull: %v %s", err, r)
		}
	}
	day := func(n int) string { return time.Now().AddDate(0, 0, n).Format("2006-01-02") }
	ok(t, admin, "PUT", "/v1/invoicing", map[string]any{"place": "ORDERBEAT", "track_batches": true, "default_godown": "Shop"})
	t.Cleanup(func() {
		ok(t, admin, "PUT", "/v1/invoicing", map[string]any{"place": "TALLY", "track_batches": false, "default_godown": ""})
	})
	item, shop := "E2E Batch Item "+w.Run, "E2E Batch Store "+w.Run
	pull("LEDGER_PARTY", 3000, map[string]any{"name": shop, "parent": "Sundry Debtors", "state_name": "Karnataka", "credit_limit": 1000000})
	party := str(findBy(items(t, ok(t, admin, "GET", "/v1/parties?q="+url.QueryEscape(shop), nil)), "name", shop), "id")
	pull("STOCK_ITEM", 3001, map[string]any{"name": item, "stock_group": "Any Group", "gst_rate": 5, "wholesale_rate": 10, "base_units": "Pcs"})
	b := func(godown, batch, expiry, closing string) map[string]any {
		return map[string]any{"godown": godown, "batch": batch, "expiry": expiry, "closing": closing}
	}
	pull("BATCHES", 0, map[string]any{"name": item, "batches": []any{b("Shop", "B-OLD", day(-3), " 50 Pcs"), b("Shop", "B-LATE", day(200), " 30 Pcs"),
		b("Shop", "B-SOON", day(20), " 10 Pcs"), b("Far", "B-FIRST", day(5), " 99 Pcs"), b("Shop", "B-NEG", "", "(-)5 Pcs")}})
	sku := str(findBy(items(t, ok(t, admin, "GET", "/v1/items?q="+url.QueryEscape(item), nil)), "name", item), "sku")
	seen := 0
	for _, x := range items(t, ok(t, admin, "GET", "/v1/batches", nil)) {
		if str(x, "sku") == sku {
			seen++
		}
	}
	if seen != 4 {
		t.Fatalf("%d batches listed, want 4", seen)
	}
	order := func(qty int) string {
		return str(placeOrder(t, rep, party, []map[string]any{{"sku": sku, "quantities": []map[string]any{{"unit": "Pcs", "qty": qty}}}}, map[string]any{"rep_lat": nil, "rep_lng": nil}), "voucher_id")
	}
	batches := func(id string) string {
		out := ""
		for _, l := range listOf(ok(t, admin, "GET", "/v1/vouchers/"+id, nil).m(t)["lines"]) {
			for _, x := range listOf(l["batches"]) {
				out += str(x, "godown") + "/" + str(x, "batch") + "=" + strconv.Itoa(int(num(x, "qty"))) + " "
			}
		}
		return out
	}
	// Left to OrderBeat: the usual godown, soonest expiry first, nothing expired.
	o1 := order(15)
	i1 := str(admin.must(t, []int{201}, "POST", "/v1/vouchers/"+o1+"/invoice", nil).m(t), "invoice_id")
	if got := batches(i1); got != "Shop/B-SOON=10 Shop/B-LATE=5 " {
		t.Errorf("chosen by itself: %s", got)
	}
	// What it took is gone for the next one, until Tally says otherwise.
	o2 := order(6)
	free := listOf(listOf(ok(t, admin, "GET", "/v1/vouchers/"+o2+"/batches", nil).m(t)["lines"])[0]["batches"])
	if len(free) != 3 || str(free[0], "batch") != "B-OLD" || num(free[1], "qty") != 25 {
		t.Errorf("left to take: %v", free)
	}
	tn.Rep2.must(t, []int{404}, "GET", "/v1/vouchers/"+o2+"/batches", nil)
	pick := func(want int, qty int, godown, batch string, n int) map[string]any {
		t.Helper()
		return admin.must(t, []int{want}, "POST", "/v1/vouchers/"+o2+"/invoice", map[string]any{"lines": []map[string]any{{"line_no": 1, "qty": qty,
			"batches": []map[string]any{{"godown": godown, "batch": batch, "qty": n}}}}}).m(t)
	}
	pick(409, 6, "Shop", "B-OLD", 6)  // expired
	pick(409, 6, "Shop", "B-SOON", 6) // used up
	pick(400, 6, "Far", "B-FIRST", 5) // does not add up
	i2 := str(pick(201, 6, "Far", "B-FIRST", 6), "invoice_id")
	if got := batches(i2); got != "Far/B-FIRST=6 " {
		t.Errorf("chosen by hand: %s", got)
	}
	// Goods taken back go to the batch they came from.
	cn := str(admin.must(t, []int{201}, "POST", "/v1/invoices/"+i2+"/credit-note", map[string]any{"reason": "x", "lines": []map[string]any{{"line_no": 1, "qty": 2}}}).m(t), "credit_note_id")
	if got := batches(cn); got != "Far/B-FIRST=2 " {
		t.Errorf("credit note: %s", got)
	}
	// The connector is told.
	for _, id := range []string{o1, o2, i1, i2} {
		if txn := str(ok(t, admin, "GET", "/v1/vouchers/"+id, nil).m(t), "app_sync_txn_id"); id != i2 {
			r, err := call("POST", "/v1/sync/outbox/"+txn+"/ack", key, map[string]any{"company_id": tn.CompanyID, "status": "SYNCED", "remote_id": txn, "alter_id": 1}, "X-Company-ID", tn.CompanyID)
			if err != nil || r.Status != 200 {
				t.Fatalf("ack: %v %s", err, r)
			}
		}
	}
	r, err := call("GET", "/v1/sync/outbox/pending?company_id="+tn.CompanyID, key, nil, "X-Company-ID", tn.CompanyID)
	if err != nil || !strings.Contains(string(r.Body), `"batch":"B-FIRST"`) {
		t.Errorf("outbox without batches: %v", err)
	}
	pull("BATCHES", 0, map[string]any{"all_items": []any{"something else"}})
	for _, x := range items(t, ok(t, admin, "GET", "/v1/batches", nil)) {
		if str(x, "sku") == sku {
			t.Error("an item Tally no longer lists kept its batches")
		}
	}
}

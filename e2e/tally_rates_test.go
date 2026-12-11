//go:build e2e

package e2e

import (
	"net/url"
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

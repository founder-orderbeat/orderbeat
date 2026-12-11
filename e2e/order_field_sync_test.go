//go:build e2e

package e2e

import (
	"net/url"
	"strings"
	"testing"
)

func vFields(t *testing.T, u *user, id string) string {
	t.Helper()
	out := ""
	for _, f := range listOf(ok(t, u, "GET", "/v1/vouchers/"+id, nil).m(t)["fields"]) {
		out += str(f, "label") + "=" + str(f, "value") + ";"
	}
	return out
}

// An order field that goes to a custom field in Tally and comes back from it.
func TestOrderFieldsWithTally(t *testing.T) {
	tn := w.B
	admin := tn.admin()
	key := agentKey(t, tn)
	agent := func(method, path string, body any) res {
		t.Helper()
		r, err := call(method, path, key, body, "X-Company-ID", tn.CompanyID)
		if err != nil || r.Status != 200 {
			t.Fatalf("%s %s: %v %s", method, path, err, r)
		}
		return r
	}
	pull := func(stream, id string, alter int, snap map[string]any) {
		t.Helper()
		agent("POST", "/v1/sync/pull", map[string]any{"company_id": tn.CompanyID, "items": []any{map[string]any{"company_id": tn.CompanyID, "stream_name": stream,
			"tally_remote_id": id + "-" + w.Run, "tally_alter_id": alter, "tally_snapshot": snap}}})
	}
	put := func(want int, f ...map[string]any) []map[string]any {
		t.Helper()
		return listOf(admin.must(t, []int{want}, "PUT", "/v1/order-fields", map[string]any{"fields": f}).m(t)["fields"])
	}
	t.Cleanup(func() { put(200) })
	vehicle := map[string]any{"label": "Vehicle", "kind": "TEXT", "tally_name": "Vehicle No", "tally_mode": "BOTH"}
	put(400, vehicle) // not seen in Tally yet
	put(400, map[string]any{"label": "Vehicle", "kind": "TEXT", "tally_name": "<x>", "tally_mode": "FROM_TALLY"})
	put(400, map[string]any{"label": "A", "kind": "TEXT", "tally_name": "Same", "tally_mode": "FROM_TALLY"}, map[string]any{"label": "B", "kind": "TEXT", "tally_name": "same", "tally_mode": "FROM_TALLY"})

	ok(t, admin, "POST", "/v1/tally/fields/discover", map[string]any{})
	cfg := func() map[string]any {
		return agent("GET", "/v1/sync/agent/config?reads=2&company_id="+tn.CompanyID, nil).m(t)
	}
	var token string
	if f, _ := cfg()["tally_fields"].(map[string]any); f != nil {
		token = str(f, "discover")
	}
	if token == "" {
		t.Fatalf("the connector was not asked to look: %v", cfg())
	}
	agent("POST", "/v1/sync/agent/fields", map[string]any{"company_id": tn.CompanyID, "discover": token,
		"found": []map[string]any{{"entity": "ORDER", "name": "Vehicle No", "udf_type": "String", "udf_index": 9001, "samples": []string{"KA01"}}}})
	if strings.Contains(string(ok(t, admin, "GET", "/v1/tally/fields", nil).Body), "Vehicle No") {
		t.Error("an order's field is listed among customers' and items'")
	}
	id := str(put(200, vehicle, map[string]any{"label": "Due", "kind": "DATE", "tally_name": "Due On", "tally_mode": "FROM_TALLY"})[0], "id")
	fields := listOf(ok(t, admin, "GET", "/v1/order-fields", nil).m(t)["fields"])
	due := str(fields[1], "id")
	if vf := listOf(cfg()["tally_fields"].(map[string]any)["voucher_fields"]); len(vf) != 2 {
		t.Errorf("the connector reads %v", vf)
	}

	// Out: the customer is one Tally knows, so the order goes at once.
	shop, item := "E2E Field Sync Store "+w.Run, "E2E Field Sync Item "+w.Run
	pull("LEDGER_PARTY", "fs-led", 4000, map[string]any{"name": shop, "parent": "Sundry Debtors", "state_name": "Karnataka", "credit_limit": 1000000})
	pull("STOCK_ITEM", "fs-item", 4001, map[string]any{"name": item, "stock_group": "Any Group", "gst_rate": 5, "wholesale_rate": 10, "base_units": "Pcs"})
	party := str(findBy(items(t, ok(t, admin, "GET", "/v1/parties?q="+url.QueryEscape(shop), nil)), "name", shop), "id")
	sku := str(findBy(items(t, ok(t, admin, "GET", "/v1/items?q="+url.QueryEscape(item), nil)), "name", item), "sku")
	o := admin.must(t, []int{201}, "POST", "/v1/orders", map[string]any{"party_id": party, "fields": map[string]string{id: "MH12 <AB>"},
		"lines": []map[string]any{{"sku": sku, "quantities": []map[string]any{{"unit": "Pcs", "qty": 2}}}}}).m(t)
	body := string(agent("GET", "/v1/sync/outbox/pending?company_id="+tn.CompanyID, nil).Body)
	if !strings.Contains(body, `"tally_name":"Vehicle No"`) || !strings.Contains(body, `"udf_index":9001`) {
		t.Errorf("order %v sent without its field: %s", o["voucher_id"], body)
	}

	// In: what Tally has, in Tally's own spelling.
	no := "FSO" + w.Run
	pull("VCH_SALES_ORDER", "fs-so", 4002, map[string]any{"voucher_number": no, "party_name": shop, "voucher_date": "2026-04-01", "net_amount": 21,
		"lines": []map[string]any{{"item": item, "qty": "2 Pcs", "rate": "10/Pcs", "amount": 20}}, "fields": map[string]any{id: "KA05", due: "20261231", "nonsense": "x"}})
	v := findBy(items(t, ok(t, admin, "GET", "/v1/vouchers?q="+no, nil)), "voucher_number", no)
	if v == nil {
		t.Fatal("order from Tally missing")
	}
	if got := vFields(t, admin, str(v, "id")); got != "Vehicle=KA05;Due=2026-12-31;" {
		t.Errorf("order from Tally has %q", got)
	}
}

// Edits made on both sides: money waits for a person, the rest is settled and listed.
func TestConflictingEdits(t *testing.T) {
	tn := w.B
	admin := tn.admin()
	key := agentKey(t, tn)
	shop := "E2E Clash Store " + w.Run
	alter := 5000
	pull := func(limit int, email string) {
		t.Helper()
		alter++
		x := map[string]any{"company_id": tn.CompanyID, "stream_name": "LEDGER_PARTY", "tally_remote_id": "cl-" + w.Run, "tally_alter_id": alter,
			"tally_snapshot": map[string]any{"name": shop, "parent": "Sundry Debtors", "state_name": "Karnataka", "credit_limit": limit, "phone": email}}
		r, err := call("POST", "/v1/sync/pull", key, map[string]any{"company_id": tn.CompanyID, "items": []any{x}}, "X-Company-ID", tn.CompanyID)
		if err != nil || r.Status != 200 {
			t.Fatalf("pull: %v %s", err, r)
		}
	}
	party := func() map[string]any {
		return findBy(items(t, ok(t, admin, "GET", "/v1/parties?q="+url.QueryEscape(shop), nil)), "name", shop)
	}
	mine := func() (out []map[string]any) {
		for _, c := range items(t, ok(t, admin, "GET", "/v1/sync/conflicts", nil)) {
			if str(c, "record") == shop && (str(c, "resolution_status") == "OPEN" || c["auto"] == true) {
				out = append(out, c)
			}
		}
		return out
	}
	settle := func(want int, keep string, cs ...map[string]any) {
		t.Helper()
		ids := []string{}
		for _, c := range cs {
			ids = append(ids, str(c, "id"))
		}
		admin.must(t, []int{want}, "POST", "/v1/sync/conflicts/resolve", map[string]any{"ids": ids, "resolution": keep})
	}
	pull(10000, "9000000001")
	p := party()
	ok(t, admin, "PATCH", "/v1/parties/"+str(p, "id"), map[string]any{"credit_limit": 20000, "phone": "9000000002"})
	pull(30000, "9000000003")
	cs := mine()
	money, phone := findBy(cs, "field", "Credit limit"), findBy(cs, "field", "Phone")
	if len(cs) != 2 || money == nil || phone == nil {
		t.Fatalf("conflicts: %v", cs)
	}
	if str(money, "app_value") != "20000.00" || str(money, "tally_value") != "30000.00" || str(money, "kind") != "CUSTOMER" || money["auto"] == true {
		t.Errorf("money conflict: %v", money)
	}
	if phone["auto"] != true || str(phone, "tally_value") != "9000000003" {
		t.Errorf("phone conflict: %v", phone)
	}
	settle(400, "EITHER", money)
	settle(400, "KEPT_APP")
	tn.Users["FIELD_REP"].must(t, []int{403}, "POST", "/v1/sync/conflicts/resolve", map[string]any{"ids": []string{str(money, "id")}, "resolution": "KEPT_APP"})
	w.A.admin().must(t, []int{400}, "POST", "/v1/sync/conflicts/resolve", map[string]any{"ids": []string{str(money, "id")}, "resolution": "KEPT_APP"})
	settle(200, "KEPT_TALLY", money, phone)
	if p := party(); !near(num(p, "credit_limit"), 30000) || str(p, "phone") != "9000000003" {
		t.Errorf("after choosing Tally's: %v", p)
	}
	settle(400, "KEPT_APP", money) // already settled
	if cs := mine(); len(cs) != 0 {
		t.Errorf("still listed: %v", cs)
	}
}

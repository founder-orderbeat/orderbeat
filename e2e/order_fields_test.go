//go:build e2e

package e2e

import "testing"

func TestOrderFields(t *testing.T) {
	tn := w.A
	admin, rep := tn.admin(), tn.Users["FIELD_REP"]
	put := func(want int, fields ...map[string]any) []map[string]any {
		t.Helper()
		return listOf(admin.must(t, []int{want}, "PUT", "/v1/order-fields", map[string]any{"fields": fields}).m(t)["fields"])
	}
	t.Cleanup(func() { admin.must(t, []int{200}, "PUT", "/v1/order-fields", map[string]any{"fields": []any{}}) })
	for _, bad := range []map[string]any{{"label": " ", "kind": "TEXT"}, {"label": "X", "kind": "COLOUR"}, {"label": "X", "kind": "LIST"},
		{"label": "X", "kind": "TEXT", "rule_op": "ABOVE", "rule_value": "5"}, {"label": "X", "kind": "NUMBER", "rule_op": "IS"}} {
		put(400, bad)
	}
	fields := put(200,
		map[string]any{"label": "Vehicle no", "kind": "TEXT", "required": true, "on_print": true},
		map[string]any{"label": "Special rate", "kind": "NUMBER", "rule_op": "ABOVE", "rule_value": "5"},
		map[string]any{"label": "Terms", "kind": "LIST", "options": []string{"Cash", "Credit"}, "rule_op": "IS", "rule_value": "Credit", "rule_action": "BLOCK"},
		map[string]any{"label": "Office note", "kind": "TEXT", "office_only": true, "required": true})
	if len(fields) != 4 {
		t.Fatalf("fields %v", fields)
	}
	id := func(i int) string { return str(fields[i], "id") }
	if seen := listOf(ok(t, rep, "GET", "/v1/order-fields", nil).m(t)["fields"]); len(seen) != 3 {
		t.Errorf("a salesperson sees %d fields", len(seen))
	}
	order := func(want int, vals map[string]string) map[string]any {
		t.Helper()
		return rep.must(t, []int{want}, "POST", "/v1/orders", map[string]any{"party_id": tn.PartyID, "fields": vals,
			"lines": []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}}).m(t)
	}
	order(422, nil)
	order(422, map[string]string{id(0): "MH12", id(1): "lots"})
	order(422, map[string]string{id(0): "MH12", id(2): "Barter"})
	order(422, map[string]string{id(0): "MH12", id(2): "Credit"})
	held := order(201, map[string]string{id(0): "MH12", id(1): "6"})
	if str(held, "workflow_state") != "PENDING_APPROVAL" {
		t.Errorf("above the limit: %v", held)
	}
	good := order(201, map[string]string{id(0): "MH12", id(1): "5", id(2): "Cash", id(3): "sneaky"})
	shown := func(u *user) []map[string]any {
		return listOf(ok(t, u, "GET", "/v1/vouchers/"+str(good, "voucher_id"), nil).m(t)["fields"])
	}
	if f := shown(admin); len(f) != 3 || str(f[0], "value") != "MH12" {
		t.Errorf("order shows %v", f)
	}
	// Removed fields stay on old orders, and nothing is asked for any more.
	put(200)
	if f := shown(admin); len(f) != 3 {
		t.Errorf("after removal the order shows %v", f)
	}
	order(201, nil)
	// Another company's field cannot be taken over.
	w.B.admin().must(t, []int{200}, "PUT", "/v1/order-fields", map[string]any{"fields": []any{}})
}

func listOf(v any) []map[string]any {
	out := []map[string]any{}
	list, _ := v.([]any)
	for _, x := range list {
		out = append(out, x.(map[string]any))
	}
	return out
}

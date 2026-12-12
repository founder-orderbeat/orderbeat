//go:build e2e

package e2e

import (
	"fmt"
	"testing"
)

// TestLineAndPaymentFields: fields on each order line and on payments.
func TestLineAndPaymentFields(t *testing.T) {
	tn := w.A
	admin, rep, acc := tn.admin(), tn.Users["FIELD_REP"], tn.Users["ACCOUNTANT"]
	put := func(want int, f ...map[string]any) []map[string]any {
		t.Helper()
		return listOf(admin.must(t, []int{want}, "PUT", "/v1/order-fields", map[string]any{"fields": f}).m(t)["fields"])
	}
	t.Cleanup(func() { put(200) })
	put(400, map[string]any{"label": "Paid by", "kind": "TEXT", "applies_to": "PAYMENT", "rule_op": "IS", "rule_value": "x"})
	put(400, map[string]any{"label": "Lot", "kind": "TEXT", "applies_to": "LINE", "tally_name": "Lot", "tally_mode": "FROM_TALLY"})
	put(400, map[string]any{"label": "Lot", "kind": "TEXT", "applies_to": "SHELF"})
	saved := put(200,
		map[string]any{"label": "Condition", "kind": "LIST", "options": []string{"Good", "Damaged"}, "applies_to": "LINE", "required": true, "rule_op": "IS", "rule_value": "Damaged"},
		map[string]any{"label": "Paid by", "kind": "LIST", "options": []string{"Owner", "Staff"}, "applies_to": "PAYMENT", "required": true})
	cond, paid := str(findBy(saved, "label", "Condition"), "id"), str(findBy(saved, "label", "Paid by"), "id")
	if str(findBy(saved, "label", "Condition"), "applies_to") != "LINE" {
		t.Fatalf("saved as %v", saved)
	}
	// Changing where a field is filled in is not possible once made.
	again := put(200, map[string]any{"id": cond, "label": "Condition", "kind": "LIST", "options": []string{"Good", "Damaged"}, "applies_to": "ORDER", "required": true, "rule_op": "IS", "rule_value": "Damaged"},
		map[string]any{"id": paid, "label": "Paid by", "kind": "LIST", "options": []string{"Owner", "Staff"}, "applies_to": "PAYMENT", "required": true})
	if str(findBy(again, "label", "Condition"), "applies_to") != "LINE" {
		t.Errorf("moved to %v", again)
	}

	line := func(v any) []map[string]any {
		l := map[string]any{"sku": tn.ItemSKU, "boxes": 1}
		if v != nil {
			l["fields"] = v
		}
		return []map[string]any{l}
	}
	noGeo := map[string]any{"rep_lat": nil, "rep_lng": nil}
	// An older app sends no line fields: the order still goes through.
	placeOrder(t, rep, tn.PartyID, line(nil), noGeo)
	rep.must(t, []int{422}, "POST", "/v1/orders", map[string]any{"party_id": tn.PartyID, "lines": line(map[string]string{}), "rep_lat": nil, "rep_lng": nil})
	rep.must(t, []int{422}, "POST", "/v1/orders", map[string]any{"party_id": tn.PartyID, "lines": line(map[string]string{cond: "Broken"}), "rep_lat": nil, "rep_lng": nil})
	good := placeOrder(t, rep, tn.PartyID, line(map[string]string{cond: "Good"}), noGeo)
	v := ok(t, admin, "GET", "/v1/vouchers/"+str(good, "voucher_id"), nil).m(t)
	if l := listOf(v["lines"]); len(l) != 1 || fmt.Sprint(l[0]["fields"]) != "[map[label:Condition on_print:false value:Good]]" {
		t.Errorf("line fields shown: %v", l)
	}
	if str(good, "workflow_state") == "PENDING_APPROVAL" {
		t.Errorf("held without reason: %v", good)
	}
	if held := placeOrder(t, rep, tn.PartyID, line(map[string]string{cond: "Damaged"}), noGeo); str(held, "workflow_state") != "PENDING_APPROVAL" {
		t.Errorf("a damaged line did not send the order for approval: %v", held)
	}

	// Payments.
	pay := func(want int, f map[string]string) map[string]any {
		t.Helper()
		body := map[string]any{"party_id": tn.PartyID, "amount": 100, "payment_mode": "CASH"}
		if f != nil {
			body["fields"] = f
		}
		return acc.must(t, []int{want}, "POST", "/v1/receipts", body).m(t)
	}
	pay(400, map[string]string{})
	pay(400, map[string]string{paid: "Neighbour"})
	pay(201, nil)
	r := pay(201, map[string]string{paid: "Staff"})
	id := str(r, "voucher_id")
	if id == "" {
		id = str(r, "id")
	}
	if f := fmt.Sprint(ok(t, admin, "GET", "/v1/vouchers/"+id, nil).m(t)["fields"]); f != "[map[label:Paid by on_print:false value:Staff]]" {
		t.Errorf("payment fields shown: %s (%v)", f, r)
	}
}

// TestInvoiceFields: fields filled in on the invoice itself, shown with the order's.
func TestInvoiceFields(t *testing.T) {
	tn := w.A
	admin, rep := tn.admin(), tn.Users["FIELD_REP"]
	put := func(want int, f ...map[string]any) []map[string]any {
		t.Helper()
		return listOf(admin.must(t, []int{want}, "PUT", "/v1/order-fields", map[string]any{"fields": f}).m(t)["fields"])
	}
	ok(t, admin, "PUT", "/v1/invoicing", map[string]any{"place": "ORDERBEAT"})
	t.Cleanup(func() {
		put(200)
		ok(t, admin, "PUT", "/v1/invoicing", map[string]any{"place": "TALLY"})
	})
	put(400, map[string]any{"label": "LR no", "kind": "TEXT", "applies_to": "INVOICE", "rule_op": "IS", "rule_value": "x"})
	saved := put(200,
		map[string]any{"label": "Vehicle", "kind": "TEXT", "on_print": true},
		map[string]any{"label": "LR no", "kind": "TEXT", "applies_to": "INVOICE", "required": true, "on_print": true})
	vehicle, lr := str(findBy(saved, "label", "Vehicle"), "id"), str(findBy(saved, "label", "LR no"), "id")
	if str(findBy(saved, "label", "LR no"), "applies_to") != "INVOICE" {
		t.Fatalf("saved as %v", saved)
	}
	order := func() string {
		return str(placeOrder(t, rep, tn.PartyID, []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}, map[string]any{"rep_lat": nil, "rep_lng": nil, "fields": map[string]string{vehicle: "KA01"}}), "voucher_id")
	}
	o := order()
	admin.must(t, []int{400, 422}, "POST", "/v1/vouchers/"+o+"/invoice", map[string]any{"fields": map[string]string{}})
	inv := str(admin.must(t, []int{201}, "POST", "/v1/vouchers/"+o+"/invoice", map[string]any{"fields": map[string]string{lr: "LR-9"}}).m(t), "invoice_id")
	got := fmt.Sprint(ok(t, admin, "GET", "/v1/vouchers/"+inv, nil).m(t)["fields"])
	if got != "[map[label:Vehicle on_print:true value:KA01] map[label:LR no on_print:true value:LR-9]]" {
		t.Errorf("invoice shows %s", got)
	}
	if got := fmt.Sprint(ok(t, admin, "GET", "/v1/vouchers/"+o, nil).m(t)["fields"]); got != "[map[label:Vehicle on_print:true value:KA01]]" {
		t.Errorf("the order shows %s", got)
	}
	// Screens that do not show invoice fields still bill.
	admin.must(t, []int{201}, "POST", "/v1/vouchers/"+order()+"/invoice", nil)
}

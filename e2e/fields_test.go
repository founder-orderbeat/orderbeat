//go:build e2e

package e2e

import (
	"testing"
	"time"
)

// The customer, item, order and payment fields added in migration 027, and the
// GST checks that come with them.
func TestNewInputFields(t *testing.T) {
	tn := w.A
	admin, rep, acc := tn.admin(), tn.Users["FIELD_REP"], tn.Users["ACCOUNTANT"]

	// Customer with full details. No state given: it comes from the GSTIN (27 = Maharashtra).
	code := "E2E-FLD-" + w.Run
	pid := mustField(ok(t, admin, "POST", "/v1/parties", map[string]any{
		"party_code": code, "name": "Fields Store " + w.Run, "address_line1": "Shop 4, MG Road", "address_line2": "Near bus stand",
		"area_name": "Kothrud", "city_name": "Pune", "pincode": "411038", "contact_person": "Ravi", "phone": "9800000001",
		"alt_phone": "9800000002", "email": "ravi@example.com", "gstin": "27abcde1234f1z5", "credit_days": 30,
	}), "id")
	p := findBy(items(t, ok(t, admin, "GET", "/v1/parties?q="+code, nil)), "party_code", code)
	if p == nil {
		t.Fatalf("new customer not listed")
	}
	for k, want := range map[string]string{"state_code": "27", "gstin": "27ABCDE1234F1Z5", "gst_registration_type": "REGULAR",
		"pincode": "411038", "email": "ravi@example.com", "address_line1": "Shop 4, MG Road", "contact_person": "Ravi", "alt_phone": "9800000002"} {
		if got := str(p, k); got != want {
			t.Errorf("customer %s = %q, want %q", k, got, want)
		}
	}
	if num(p, "credit_days") != 30 {
		t.Errorf("credit days: %v", p["credit_days"])
	}
	// Search by PIN finds it.
	if findBy(items(t, ok(t, admin, "GET", "/v1/parties?q=411038", nil)), "party_code", code) == nil {
		t.Errorf("search by PIN code did not find the customer")
	}

	// Wrong input is refused with a reason.
	for name, body := range map[string]map[string]any{
		"short PIN":            {"name": "Bad PIN " + w.Run, "pincode": "4110"},
		"GSTIN of other state": {"name": "Bad GST " + w.Run, "state_code": "29", "gstin": "27ABCDE1234F1Z5"},
		"bad PAN":              {"name": "Bad PAN " + w.Run, "pan": "12345"},
		"composition no GSTIN": {"name": "Bad Reg " + w.Run, "gst_registration_type": "COMPOSITION"},
		"bad email":            {"name": "Bad Mail " + w.Run, "email": "ravi@"},
	} {
		if r := admin.do(t, "POST", "/v1/parties", body); r.Status != 400 {
			t.Errorf("%s: want 400, got %s", name, r)
		}
	}

	// Edits: a rep may fix the address, not the PAN or credit days.
	ok(t, rep, "PATCH", "/v1/parties/"+pid, map[string]any{"pincode": "411001", "address_line2": "Opp. temple"})
	rep.must(t, []int{403}, "PATCH", "/v1/parties/"+pid, map[string]any{"pan": "ABCDE1234F"})
	rep.must(t, []int{403}, "PATCH", "/v1/parties/"+pid, map[string]any{"credit_days": 60})
	admin.must(t, []int{400}, "PATCH", "/v1/parties/"+pid, map[string]any{"pincode": "12"})
	admin.must(t, []int{400}, "PATCH", "/v1/parties/"+pid, map[string]any{"state_code": "29"}) // GSTIN is Maharashtra's
	ok(t, admin, "PATCH", "/v1/parties/"+pid, map[string]any{"gst_registration_type": "COMPOSITION", "pan": "abcde1234f"})
	// Removing the GSTIN makes the shop unregistered.
	ok(t, admin, "PATCH", "/v1/parties/"+pid, map[string]any{"gstin": ""})
	p = findBy(items(t, ok(t, admin, "GET", "/v1/parties?q="+code, nil)), "party_code", code)
	if str(p, "gst_registration_type") != "UNREGISTERED" || str(p, "pan") != "ABCDE1234F" || str(p, "pincode") != "411001" {
		t.Errorf("after edits: reg=%s pan=%s pin=%s", str(p, "gst_registration_type"), str(p, "pan"), str(p, "pincode"))
	}

	// Items: 0% GST stays 0% (exempt goods), HSN is checked, extras are saved.
	sku := "E2E-RICE-" + w.Run
	iid := mustField(ok(t, admin, "POST", "/v1/items", map[string]any{
		"sku": sku, "name": "E2E Rice 25kg " + w.Run, "stock_group": "Grains", "hsn_code": "1006", "gst_rate": 0, "box_qty": 1,
		"wholesale_rate": 1500, "mrp": 1650, "cost_rate": 1380, "barcode": "8901234567890", "brand": "E2E Farms", "reorder_level": 10,
	}), "id")
	admin.must(t, []int{400}, "POST", "/v1/items", map[string]any{"name": "Bad HSN " + w.Run, "hsn_code": "10061", "wholesale_rate": 1})
	admin.must(t, []int{400}, "POST", "/v1/items", map[string]any{"name": "Bad GST " + w.Run, "gst_rate": 50, "wholesale_rate": 1})
	admin.must(t, []int{400}, "PATCH", "/v1/items/"+iid, map[string]any{"hsn_code": "12"})
	it := findBy(items(t, ok(t, admin, "GET", "/v1/items?q=8901234567890", nil)), "sku", sku)
	if it == nil {
		t.Fatalf("barcode search did not find the item")
	}
	if num(it, "gst_rate") != 0 || num(it, "mrp") != 1650 || num(it, "cost_rate") != 1380 || str(it, "brand") != "E2E Farms" {
		t.Errorf("item fields: %v", it)
	}
	if ri := findBy(items(t, ok(t, rep, "GET", "/v1/items?q="+sku, nil)), "sku", sku); ri != nil {
		if _, seen := ri["cost_rate"]; seen {
			t.Errorf("a rep can see the cost price")
		}
	}
	ok(t, admin, "PATCH", "/v1/items/"+iid, map[string]any{"mrp": 1700, "brand": ""})

	// Order with delivery date, PO and note; the detail returns them.
	tomorrow := time.Now().Add(36 * time.Hour).Format("2006-01-02")
	o := placeOrder(t, rep, tn.PartyID, []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}},
		map[string]any{"delivery_date": tomorrow, "customer_po": "PO-77", "delivery_note": "Back gate"})
	d := ok(t, rep, "GET", "/v1/vouchers/"+str(o, "voucher_id"), nil).m(t)
	if str(d, "delivery_date") != tomorrow || str(d, "customer_po") != "PO-77" || str(d, "delivery_note") != "Back gate" {
		t.Errorf("order details: %v %v %v", d["delivery_date"], d["customer_po"], d["delivery_note"])
	}
	rep.must(t, []int{400}, "POST", "/v1/orders", map[string]any{"party_id": tn.PartyID, "lines": []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}},
		"voucher_date": tomorrow, "delivery_date": time.Now().Format("2006-01-02")})

	// Cheque payment needs its number; the details come back on the voucher.
	acc.must(t, []int{400}, "POST", "/v1/receipts", map[string]any{"party_id": tn.PartyID, "amount": 500, "payment_mode": "CHEQUE"})
	rc := acc.must(t, []int{201}, "POST", "/v1/receipts", map[string]any{"party_id": tn.PartyID, "amount": 500, "payment_mode": "CHEQUE",
		"instrument_no": "004512", "instrument_date": tomorrow, "bank_name": "SBI"}).m(t)
	rd := ok(t, acc, "GET", "/v1/vouchers/"+str(rc, "voucher_id"), nil).m(t)
	if str(rd, "instrument_no") != "004512" || str(rd, "bank_name") != "SBI" || str(rd, "instrument_date") != tomorrow {
		t.Errorf("cheque details: %v", rd)
	}
}

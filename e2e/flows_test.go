//go:build e2e

package e2e

import (
	"math"
	"strings"
	"testing"
	"time"
)

// Business flows in company A, as the people who do them.

func near(a, b float64) bool { return math.Abs(a-b) < 0.011 }

// placeOrder books an order as usr and returns the decoded answer.
func placeOrder(t *testing.T, usr *user, partyID string, lines []map[string]any, extra map[string]any) map[string]any {
	t.Helper()
	body := map[string]any{"party_id": partyID, "lines": lines, "rep_lat": 18.5074, "rep_lng": 73.8077}
	for k, v := range extra {
		body[k] = v
	}
	return usr.must(t, []int{200, 201}, "POST", "/v1/orders", body).m(t)
}

func TestMastersCustomersAndItems(t *testing.T) {
	tn := w.A
	admin, rep, wh := tn.admin(), tn.Users["FIELD_REP"], tn.Users["WAREHOUSE"]

	// The customer and both items made at set-up are listed for everyone.
	parties := items(t, ok(t, rep, "GET", "/v1/parties?q="+tn.PartyCode, nil))
	if findBy(parties, "party_code", tn.PartyCode) == nil {
		t.Fatalf("rep cannot see customer %s: %v", tn.PartyCode, parties)
	}
	its := items(t, ok(t, rep, "GET", "/v1/items?limit=200", nil))
	for _, sku := range []string{tn.ItemSKU, tn.Item2SKU} {
		if findBy(its, "sku", sku) == nil {
			t.Fatalf("item %s missing from the item list", sku)
		}
	}
	// New masters wait for Tally until the connector creates them.
	p := findBy(parties, "party_code", tn.PartyCode)
	if s := str(p, "tally_status"); s == "IN_TALLY" {
		t.Errorf("a customer made in OrderBeat should not be marked IN_TALLY before sync, got %s", s)
	}

	// A rep can add a customer; duplicate codes are refused.
	code := "E2E-REP-" + w.Run
	ok(t, rep, "POST", "/v1/parties", map[string]any{"party_code": code, "name": "Rep Added Store", "city_name": "Pune", "area_name": "Baner", "state_code": "29"})
	rep.must(t, []int{409, 400}, "POST", "/v1/parties", map[string]any{"party_code": code, "name": "Again", "city_name": "Pune", "area_name": "Baner"})

	// Editing: the office can change the price list; a rep cannot.
	ok(t, admin, "PUT", "/v1/price-lists/E2E%20Modern", map[string]any{"description": "E2E", "rates": []map[string]any{{"sku": tn.ItemSKU, "rate": 2300, "discount_pct": 2}}})
	ok(t, admin, "PATCH", "/v1/parties/"+tn.PartyID, map[string]any{"credit_limit": 100000})
	r := rep.do(t, "PATCH", "/v1/parties/"+tn.PartyID, map[string]any{"price_list": "E2E Modern"})
	if r.Status == 200 {
		t.Errorf("a rep changed a customer's price list: %s", r)
	}

	// Items: warehouse may add, a rep may not.
	ok(t, wh, "POST", "/v1/items", map[string]any{"sku": "E2E-WH-" + w.Run, "name": "Warehouse Added", "stock_group": "Misc", "gst_rate": 18, "box_qty": 6, "wholesale_rate": 120})
	rep.must(t, []int{403}, "POST", "/v1/items", map[string]any{"sku": "E2E-REP-" + w.Run, "name": "Nope", "gst_rate": 18, "box_qty": 1, "wholesale_rate": 1})
}

func TestOrderPricingTaxAndUnits(t *testing.T) {
	tn := w.A
	rep := tn.Users["FIELD_REP"]
	// 2 boxes of tea (5% GST, 2400/box) + 1 case and 2 boxes of biscuits (18%, 600/box; case = 4 boxes).
	out := placeOrder(t, rep, tn.PartyID, []map[string]any{
		{"sku": tn.ItemSKU, "boxes": 2},
		{"sku": tn.Item2SKU, "quantities": []map[string]any{{"unit": "Case", "qty": 1}, {"unit": "Box", "qty": 2}}},
	}, nil)
	gross, tax, net := num(out, "gross_amount"), num(out, "tax_amount"), num(out, "net_amount")
	wantGross := 2*2400.0 + 6*600.0
	wantTax := 2*2400*0.05 + 6*600*0.18
	if !near(gross, wantGross) || !near(tax, wantTax) || !near(net, wantGross+wantTax) {
		t.Fatalf("order totals: gross %.2f tax %.2f net %.2f; want %.2f %.2f %.2f (%v)", gross, tax, net, wantGross, wantTax, wantGross+wantTax, out)
	}
	if !strings.HasPrefix(str(out, "voucher_number"), "SO/") {
		t.Errorf("voucher number %q should start SO/", str(out, "voucher_number"))
	}
	// Same company state: CGST and SGST halves, no IGST.
	detail := ok(t, rep, "GET", "/v1/vouchers/"+str(out, "voucher_id"), nil).m(t)
	lines, _ := detail["lines"].([]any)
	if len(lines) != 2 {
		t.Fatalf("want 2 lines, got %v", detail["lines"])
	}
	for _, l := range lines {
		lm := l.(map[string]any)
		if !near(num(lm, "cgst_amount"), num(lm, "sgst_amount")) || num(lm, "igst_amount") != 0 {
			t.Errorf("line %v: want equal CGST/SGST and no IGST", lm)
		}
	}
	// Retrying the same request (same app_sync_txn_id) returns the same order, not a second one.
	txn := "e2e-idem-" + w.Run
	first := placeOrder(t, rep, tn.PartyID, []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}, map[string]any{"app_sync_txn_id": txn})
	again := placeOrder(t, rep, tn.PartyID, []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}, map[string]any{"app_sync_txn_id": txn})
	if str(first, "voucher_id") != str(again, "voucher_id") || again["idempotent_replay"] != true {
		t.Errorf("retry made a new order: %v / %v", first, again)
	}
	// The same id with different contents is a conflict.
	rep.must(t, []int{409}, "POST", "/v1/orders", map[string]any{"party_id": tn.PartyID, "app_sync_txn_id": txn,
		"lines": []map[string]any{{"sku": tn.ItemSKU, "boxes": 5}}, "rep_lat": 18.5074, "rep_lng": 73.8077})
	// Unknown item and missing lines are refused.
	rep.must(t, []int{400, 422}, "POST", "/v1/orders", map[string]any{"party_id": tn.PartyID, "lines": []map[string]any{{"sku": "NO-SUCH-SKU", "boxes": 1}}})
	rep.must(t, []int{400}, "POST", "/v1/orders", map[string]any{"party_id": tn.PartyID, "lines": []map[string]any{}})
}

func TestGeofence(t *testing.T) {
	tn := w.A
	rep := tn.Users["FIELD_REP"]
	// About 5 km from the shop.
	r := rep.do(t, "POST", "/v1/orders", map[string]any{"party_id": tn.PartyID, "lines": []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}},
		"rep_lat": 18.5500, "rep_lng": 73.8077})
	if r.Status != 422 {
		t.Fatalf("an order 5 km from the shop should be blocked (422), got %s", r)
	}
	v := rep.must(t, []int{201}, "POST", "/v1/visits", map[string]any{"party_id": tn.PartyID, "geo_lat": 18.5075, "geo_lng": 73.8078, "outcome": "STOCK_AVAILABLE"}).m(t)
	if v["geofence_passed"] != true {
		t.Errorf("a visit at the shop should pass the geofence: %v", v)
	}
	// "Shop closed" needs a photo as proof.
	rep.must(t, []int{422}, "POST", "/v1/visits", map[string]any{"party_id": tn.PartyID, "geo_lat": 18.5075, "geo_lng": 73.8078, "outcome": "SHOP_CLOSED"})
}

func TestCreditLimitApprovalAndOutbox(t *testing.T) {
	tn := w.A
	rep, mgr, admin := tn.Users["FIELD_REP"], tn.Users["SALES_MGR"], tn.admin()
	code := "E2E-CR-" + w.Run
	pid := mustField(ok(t, admin, "POST", "/v1/parties", map[string]any{"party_code": code, "name": "Credit Test Store", "city_name": "Pune",
		"area_name": "Aundh", "state_code": "29", "credit_limit": 1000}), "id")
	out := placeOrder(t, rep, pid, []map[string]any{{"sku": tn.ItemSKU, "boxes": 3}}, map[string]any{"rep_lat": nil, "rep_lng": nil})
	if str(out, "workflow_state") != "PENDING_APPROVAL" {
		t.Fatalf("an order over the credit limit should wait for approval, got %v", out)
	}
	vid := str(out, "voucher_id")
	rep.must(t, []int{403}, "POST", "/v1/vouchers/"+vid+"/approve", map[string]any{})
	ap := ok(t, mgr, "POST", "/v1/vouchers/"+vid+"/approve", map[string]any{}).m(t)
	if str(ap, "workflow_state") != "COMMITTED" || str(ap, "sync_status") != "QUEUED_OUTBOX" {
		t.Fatalf("approved order: %v", ap)
	}
	// Approving twice does not succeed twice.
	r := mgr.do(t, "POST", "/v1/vouchers/"+vid+"/approve", map[string]any{})
	if r.Status == 200 && str(r.m(t), "workflow_state") != "COMMITTED" {
		t.Errorf("second approval: %s", r)
	}
}

func TestRepsSeeOnlyTheirOwnOrders(t *testing.T) {
	tn := w.A
	rep, rep2, mgr := tn.Users["FIELD_REP"], tn.Rep2, tn.Users["SALES_MGR"]
	mine := str(placeOrder(t, rep, tn.PartyID, []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}, nil), "voucher_id")
	theirs := str(placeOrder(t, rep2, tn.PartyID, []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}, nil), "voucher_id")
	list := items(t, ok(t, rep, "GET", "/v1/vouchers?limit=200", nil))
	if findBy(list, "id", theirs) != nil {
		t.Errorf("rep 1 sees rep 2's order in the list")
	}
	if findBy(list, "id", mine) == nil {
		t.Errorf("rep 1 does not see their own order")
	}
	if r := rep.do(t, "GET", "/v1/vouchers/"+theirs, nil); r.Status == 200 {
		t.Errorf("rep 1 opened rep 2's order: %s", r)
	}
	// The admin sees both.
	all := items(t, ok(t, tn.admin(), "GET", "/v1/vouchers?limit=500", nil))
	if findBy(all, "id", theirs) == nil || findBy(all, "id", mine) == nil {
		t.Errorf("admin does not see both reps' orders")
	}
	_ = mgr
}

func TestPaymentsDeliveryReturnsCancel(t *testing.T) {
	tn := w.A
	rep, del, acc := tn.Users["FIELD_REP"], tn.Users["DELIVERY_EXEC"], tn.Users["ACCOUNTANT"]
	// Payment collected by the rep.
	rc := rep.must(t, []int{201}, "POST", "/v1/receipts", map[string]any{"party_id": tn.PartyID, "amount": 1500, "payment_mode": "UPI"}).m(t)
	if !strings.HasPrefix(str(rc, "voucher_number"), "RCT/") && str(rc, "voucher_number") == "" {
		t.Errorf("receipt number: %v", rc)
	}
	acc.must(t, []int{400}, "POST", "/v1/receipts", map[string]any{"party_id": tn.PartyID, "amount": -5, "payment_mode": "UPI"})

	// Delivery: the delivery person marks a committed order delivered.
	o := placeOrder(t, rep, tn.PartyID, []map[string]any{{"sku": tn.ItemSKU, "boxes": 2}}, nil)
	vid := str(o, "voucher_id")
	if str(o, "workflow_state") == "COMMITTED" {
		d := ok(t, del, "POST", "/v1/vouchers/"+vid+"/delivery", map[string]any{"complete": true}).m(t)
		if str(d, "delivery_status") != "DELIVERED" {
			t.Errorf("delivery: %v", d)
		}
		rep.must(t, []int{403}, "POST", "/v1/vouchers/"+vid+"/delivery", map[string]any{"complete": true})
	} else {
		t.Logf("order not committed (%s); delivery step skipped", str(o, "workflow_state"))
	}

	// A return against the item.
	rep.must(t, []int{200, 201}, "POST", "/v1/returns", map[string]any{"party_id": tn.PartyID, "sku": tn.ItemSKU, "qty_base": 6, "reason": "DAMAGED"})
	rets := ok(t, rep, "GET", "/v1/parties/"+tn.PartyID+"/returns", nil)
	if len(items(t, rets)) == 0 {
		t.Errorf("return not listed for the customer: %s", rets)
	}

	// Cancelling an order.
	c := placeOrder(t, rep, tn.PartyID, []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}, nil)
	cr := rep.do(t, "POST", "/v1/vouchers/"+str(c, "voucher_id")+"/cancel", map[string]any{"reason": "Customer changed mind"})
	if cr.Status != 200 && cr.Status != 409 {
		t.Errorf("cancel: %s", cr)
	}
	del.must(t, []int{403}, "POST", "/v1/vouchers/"+str(c, "voucher_id")+"/cancel", map[string]any{"reason": "x"})
}

func TestFieldDay(t *testing.T) {
	tn := w.A
	rep, mgr := tn.Users["FIELD_REP"], tn.Users["SALES_MGR"]
	ok(t, rep, "POST", "/v1/shifts/start", map[string]any{"city_name": "Pune", "area_name": "Kothrud"})
	ok(t, rep, "POST", "/v1/presence/ping", map[string]any{"lat": 18.5074, "lng": 73.8077, "gps_enabled": true, "battery_pct": 80})
	ok(t, rep, "GET", "/v1/plan", nil)
	ok(t, rep, "GET", "/v1/reports/day", nil)
	ok(t, rep, "POST", "/v1/shifts/end", map[string]any{})

	// Territory and route set up by the manager.
	terr := ok(t, mgr, "POST", "/v1/territories", map[string]any{"city_name": "Pune", "area_name": "Kothrud " + w.Run, "assigned_rep_id": rep.ID}).m(t)
	ok(t, mgr, "POST", "/v1/routes", map[string]any{"route_name": "E2E beat " + w.Run, "territory_id": str(terr, "id"), "rep_user_id": rep.ID})
	// Only admins and sales managers plan routes.
	rep.must(t, []int{403}, "POST", "/v1/routes/optimize", map[string]any{"city_name": "Pune"})
	rep.must(t, []int{403}, "POST", "/v1/routes", map[string]any{"route_name": "rep route"})
	ok(t, mgr, "POST", "/v1/routes/optimize", map[string]any{"city_name": "Pune"})
	routes := ok(t, rep, "GET", "/v1/routes", nil)
	if !strings.Contains(string(routes.Body), "E2E beat "+w.Run) {
		t.Errorf("rep does not see the new route: %s", routes)
	}

	// Monthly target: set by the rep's manager, seen by the rep. Another manager's team is refused.
	ok(t, tn.admin(), "POST", "/v1/admin/users/assign-manager", map[string]any{"manager_user_id": mgr.ID, "user_ids": []string{rep.ID}})
	month := time.Now().Format("2006-01")
	ok(t, mgr, "POST", "/v1/targets", map[string]any{"user_id": rep.ID, "period_month": month, "revenue_target": 250000, "order_count_target": 40, "outlet_visit_target": 120})
	tg := items(t, ok(t, rep, "GET", "/v1/targets?period_month="+month, nil))
	if mine := findBy(tg, "user_id", rep.ID); mine == nil || num(mine, "revenue_target") != 250000 {
		t.Errorf("rep's target not visible: %v", tg)
	}
	rep.must(t, []int{403}, "POST", "/v1/targets", map[string]any{"user_id": rep.ID, "period_month": month, "revenue_target": 1})

	// Expense: submitted by the rep, approved by the manager.
	ex := rep.must(t, []int{201}, "POST", "/v1/expenses", map[string]any{"expense_date": time.Now().Format("2006-01-02"), "category": "FUEL", "amount": 350, "notes": "E2E"}).m(t)
	rep.must(t, []int{403}, "POST", "/v1/expenses/"+str(ex, "id")+"/decide", map[string]any{"action": "APPROVE"})
	dec := ok(t, mgr, "POST", "/v1/expenses/"+str(ex, "id")+"/decide", map[string]any{"action": "APPROVE"}).m(t)
	if str(dec, "approval_state") == "PENDING_APPROVAL" {
		t.Errorf("expense still pending after approval: %v", dec)
	}

	// Team chat.
	msg := "E2E hello " + w.Run
	ok(t, rep, "POST", "/v1/chat/messages", map[string]any{"channel": "GENERAL", "body": msg})
	chat := ok(t, mgr, "GET", "/v1/chat/messages?channel=GENERAL", nil)
	if !strings.Contains(string(chat.Body), msg) {
		t.Errorf("manager does not see the rep's chat message")
	}

	// A survey form: made by the manager, filled by the rep.
	f := ok(t, mgr, "POST", "/v1/forms", map[string]any{"title": "E2E shelf check " + w.Run, "fields": []map[string]any{{"key": "facings", "label": "Facings", "type": "number"}}}).m(t)
	fid := str(f, "id")
	ok(t, rep, "POST", "/v1/forms/"+fid+"/responses", map[string]any{"party_id": tn.PartyID, "answers": map[string]any{"facings": 4}})
	resp := items(t, ok(t, mgr, "GET", "/v1/forms/"+fid+"/responses", nil))
	if len(resp) != 1 {
		t.Errorf("want 1 form response, got %d", len(resp))
	}
}

func TestReorderLinkForRetailer(t *testing.T) {
	tn := w.A
	rep := tn.Users["FIELD_REP"]
	// The shop needs an earlier order for "your usual" lines; earlier tests made some.
	link := rep.must(t, []int{201}, "POST", "/v1/parties/"+tn.PartyID+"/reorder-link", map[string]any{}).m(t)
	token := str(link, "token")
	if token == "" || !strings.Contains(str(link, "url"), token) {
		t.Fatalf("reorder link: %v", link)
	}
	page, err := call("GET", "/v1/public/reorder/"+token, "", nil)
	if err != nil || page.Status != 200 {
		t.Fatalf("retailer page: %v %s", err, page)
	}
	sub, err := call("POST", "/v1/public/reorder/"+token, "", map[string]any{"lines": []map[string]any{{"sku": tn.ItemSKU, "qty": 2, "unit": "Box"}}})
	if err != nil || (sub.Status != 200 && sub.Status != 201) {
		t.Fatalf("retailer order: %v %s", err, sub)
	}
	// A made-up token opens nothing.
	bad, _ := call("GET", "/v1/public/reorder/"+tn.CompanyID+".deadbeef", "", nil)
	if bad.Status == 200 {
		t.Errorf("a made-up reorder token opened a shop page")
	}
	// The order arrives in the office, marked as from the link.
	list := items(t, ok(t, tn.admin(), "GET", "/v1/vouchers?limit=500", nil))
	found := false
	for _, v := range list {
		if str(v, "origin_mode") == "REORDER_LINK" {
			found = true
		}
	}
	if !found {
		t.Errorf("no REORDER_LINK order in the office list")
	}
}

func TestUsersAndSessions(t *testing.T) {
	tn := w.A
	admin := tn.admin()
	// Companies cannot make platform staff.
	admin.must(t, []int{400, 403}, "POST", "/v1/admin/users", map[string]any{"full_name": "Sneaky", "phone_e164": phoneFor(0, 90), "role": "SUPER_ADMIN"})
	// Everyone gets names and roles for pickers; only managers get phone numbers.
	rep := tn.Users["FIELD_REP"]
	team := ok(t, rep, "GET", "/v1/team", nil)
	if strings.Contains(string(team.Body), "phone") || len(items(t, team)) < len(tenantRoles) {
		t.Errorf("team list for reps: %s", team)
	}
	rep.must(t, []int{403}, "GET", "/v1/admin/users", nil)
	// Delivery and warehouse staff do not book orders; warehouse staff do not take payments.
	tn.Users["DELIVERY_EXEC"].must(t, []int{403}, "POST", "/v1/orders", map[string]any{"party_id": tn.PartyID, "lines": []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}})
	tn.Users["WAREHOUSE"].must(t, []int{403}, "POST", "/v1/receipts", map[string]any{"party_id": tn.PartyID, "amount": 10, "payment_mode": "CASH"})
	// A suspended person is signed out and cannot sign in again.
	phone := phoneFor(0, 91)
	nu := admin.must(t, []int{201}, "POST", "/v1/admin/users", map[string]any{"full_name": "Temp Rep", "phone_e164": phone, "role": "FIELD_REP"}).m(t)
	temp, err := signIn(tn.Workspace, phone)
	if err != nil {
		t.Fatal(err)
	}
	ok(t, temp, "GET", "/v1/items", nil)
	ok(t, admin, "PATCH", "/v1/admin/users/"+str(nu, "user_id"), map[string]any{"status": "SUSPENDED", "force_logout": true})
	if r := temp.do(t, "GET", "/v1/items", nil); r.Status == 200 {
		t.Errorf("a suspended user's session still works: %s", r)
	}
	if _, err := signIn(tn.Workspace, phone); err == nil {
		t.Errorf("a suspended user could sign in again")
	}
	// Wrong code, unknown workspace.
	if r, _ := call("POST", "/v1/auth/otp/verify", "", map[string]string{"workspace_code": tn.Workspace, "phone_e164": tn.Users["FIELD_REP"].Phone, "otp_code": "000000"}); r.Status == 200 {
		t.Errorf("a wrong code signed in")
	}
	if r, _ := call("POST", "/v1/auth/otp/verify", "", map[string]string{"workspace_code": "NOPE" + w.Run, "phone_e164": tn.Users["FIELD_REP"].Phone, "otp_code": devOTP}); r.Status == 200 {
		t.Errorf("an unknown workspace signed in")
	}
	// Refresh gives a working token; logout ends it.
	temp2, err := signIn(tn.Workspace, tn.Users["WAREHOUSE"].Phone)
	if err != nil {
		t.Fatal(err)
	}
	rf, _ := call("POST", "/v1/auth/refresh", "", map[string]string{"refresh_token": temp2.Refresh})
	if rf.Status != 200 {
		t.Fatalf("refresh: %s", rf)
	}
	temp2.Token = mustField(rf, "access_token")
	ok(t, temp2, "GET", "/v1/items", nil)
	ok(t, temp2, "POST", "/v1/auth/logout", map[string]any{"force": true})
	if r := temp2.do(t, "GET", "/v1/items", nil); r.Status != 401 {
		t.Errorf("token works after logout: %s", r)
	}
	// The audit log records the work.
	ev := ok(t, admin, "GET", "/v1/audit-events", nil)
	if !strings.Contains(string(ev.Body), "ORDER_CREATED") && !strings.Contains(string(ev.Body), "LOGIN_SUCCESS") {
		t.Errorf("audit log has no order or sign-in events: %s", ev)
	}
}

func TestOverviewFigures(t *testing.T) {
	tn := w.A
	sum := ok(t, tn.admin(), "GET", "/v1/analytics/summary", nil).m(t)
	if num(sum, "committed_order_total") <= 0 {
		t.Errorf("overview shows no orders after the flows: %v", sum)
	}
	for _, p := range []string{"/v1/reports/outlet-health", "/v1/reports/no-order", "/v1/reports/data-quality", "/v1/reports/stocking", "/v1/analytics/timeseries", "/v1/kpis"} {
		ok(t, tn.admin(), "GET", p, nil)
	}
	ok(t, tn.admin(), "GET", "/v1/reports/csv?type=orders", nil)
}

func TestDemoWorkspace(t *testing.T) {
	sa := w.Platform["SUPER_ADMIN"]
	ok(t, sa, "POST", "/v1/super-admin/demo/reset", map[string]any{})
	info, _ := call("GET", "/v1/public/demo", "", nil)
	d := info.m(t)
	if d["enabled"] != true {
		t.Fatalf("demo not enabled after reset: %v", d)
	}
	us, _ := d["users"].([]any)
	if len(us) < 5 {
		t.Fatalf("demo users: %v", d["users"])
	}
	var adminID string
	for _, x := range us {
		m := x.(map[string]any)
		if str(m, "role") == "ADMIN" {
			adminID = str(m, "user_id")
		}
	}
	r, _ := call("POST", "/v1/public/demo/login", "", map[string]any{"user_id": adminID})
	if r.Status != 200 {
		t.Fatalf("demo sign-in: %s", r)
	}
	demo := &user{Role: "ADMIN", Name: "demo admin", Token: mustField(r, "access_token")}
	if n := len(items(t, ok(t, demo, "GET", "/v1/parties?limit=200", nil))); n < 20 {
		t.Errorf("demo has %d customers, want about 24", n)
	}
	demo.must(t, []int{403}, "POST", "/v1/admin/users", map[string]any{"full_name": "x", "phone_e164": "+91-98000-00000", "role": "FIELD_REP"})
	// The demo sign-in only works for demo users.
	r, _ = call("POST", "/v1/public/demo/login", "", map[string]any{"user_id": w.A.admin().ID})
	if r.Status == 200 {
		t.Errorf("the demo sign-in let someone into a real company")
	}
	// Demo numbers never get an SMS code.
	r, _ = call("POST", "/v1/auth/otp/request", "", map[string]string{"phone_e164": "+91-00000-00001"})
	if r.Status == 200 {
		t.Errorf("an SMS code was issued for a demo number")
	}
}

func TestApprovalsNeedSomeoneElse(t *testing.T) {
	tn := w.A
	mgr, admin, rep, rep2 := tn.Users["SALES_MGR"], tn.admin(), tn.Users["FIELD_REP"], tn.Rep2
	// A manager's own over-limit order needs an admin.
	pid := mustField(ok(t, admin, "POST", "/v1/parties", map[string]any{"party_code": "E2E-SELF-" + w.Run, "name": "Self Approval Store",
		"city_name": "Pune", "area_name": "Aundh", "state_code": "29", "credit_limit": 1000}), "id")
	own := placeOrder(t, mgr, pid, []map[string]any{{"sku": tn.ItemSKU, "boxes": 3}}, map[string]any{"rep_lat": nil, "rep_lng": nil})
	if str(own, "workflow_state") == "PENDING_APPROVAL" {
		mgr.must(t, []int{403}, "POST", "/v1/vouchers/"+str(own, "voucher_id")+"/approve", map[string]any{})
		mgr.must(t, []int{403}, "POST", "/v1/vouchers/"+str(own, "voucher_id")+"/hold", map[string]any{})
		ok(t, admin, "POST", "/v1/vouchers/"+str(own, "voucher_id")+"/approve", map[string]any{})
	} else {
		t.Errorf("manager's over-limit order was not held for approval: %v", own)
	}
	// A committed order cannot be put on hold.
	c := placeOrder(t, rep, tn.PartyID, []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}, nil)
	if str(c, "workflow_state") == "COMMITTED" {
		if r := admin.do(t, "POST", "/v1/vouchers/"+str(c, "voucher_id")+"/hold", map[string]any{}); r.Status == 200 {
			t.Errorf("a committed order was put on hold: %s", r)
		}
	}
	// One rep cannot cancel another's order.
	other := placeOrder(t, rep2, tn.PartyID, []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}, nil)
	if r := rep.do(t, "POST", "/v1/vouchers/"+str(other, "voucher_id")+"/cancel", map[string]any{"reason": "not mine"}); r.Status == 200 {
		t.Errorf("rep cancelled another rep's order: %s", r)
	}
	// Expenses: people see their own claims; a manager cannot approve their own.
	day := time.Now().Format("2006-01-02")
	mine := mgr.must(t, []int{201}, "POST", "/v1/expenses", map[string]any{"expense_date": day, "category": "FUEL", "amount": 120}).m(t)
	mgr.must(t, []int{403}, "POST", "/v1/expenses/"+str(mine, "id")+"/decide", map[string]any{"action": "APPROVE"})
	ok(t, admin, "POST", "/v1/expenses/"+str(mine, "id")+"/decide", map[string]any{"action": "APPROVE"})
	r2 := rep2.must(t, []int{201}, "POST", "/v1/expenses", map[string]any{"expense_date": day, "category": "FOOD", "amount": 80}).m(t)
	for _, e := range items(t, ok(t, rep, "GET", "/v1/expenses", nil)) {
		if str(e, "user_id") != rep.ID {
			t.Errorf("rep sees someone else's expense claim %s (%v)", str(e, "id"), str(r2, "id"))
			break
		}
	}
	// Beat-change requests: reps see only their own.
	ok(t, rep2, "POST", "/v1/pjp/requests", map[string]any{"journey_date": day, "planned_area": "Baner", "reason": "E2E"})
	for _, p := range items(t, ok(t, rep, "GET", "/v1/pjp/requests", nil)) {
		if str(p, "user_id") != rep.ID {
			t.Errorf("rep sees another rep's beat change request")
			break
		}
	}
}

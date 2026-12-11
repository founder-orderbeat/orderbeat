//go:build e2e

package e2e

import (
	"encoding/base64"
	"strings"
	"testing"
)

// Company B must never see or change company A's data, and the other way round.

func TestCompaniesCannotSeeEachOther(t *testing.T) {
	a, b := w.A, w.B
	aOrder := str(placeOrder(t, a.Users["FIELD_REP"], a.PartyID, []map[string]any{{"sku": a.ItemSKU, "boxes": 1}}, nil), "voucher_id")

	for _, role := range tenantRoles {
		bu := b.Users[role]
		for _, p := range []string{"/v1/parties?limit=500", "/v1/items?limit=500", "/v1/vouchers?limit=500", "/v1/sync/bootstrap", "/v1/price-lists", "/v1/routes", "/v1/territories", "/v1/chat/messages?channel=GENERAL"} {
			r := bu.do(t, "GET", p, nil)
			if r.Status != 200 {
				continue // access rules are checked elsewhere
			}
			body := string(r.Body)
			for _, leak := range []string{a.PartyCode, a.ItemSKU, a.PartyID, aOrder, a.Workspace} {
				if strings.Contains(body, leak) {
					t.Errorf("%s of company B sees company A's %q in %s", role, leak, p)
				}
			}
		}
	}
	bAdmin := b.admin()
	if r := bAdmin.do(t, "GET", "/v1/vouchers/"+aOrder, nil); r.Status == 200 {
		t.Errorf("company B opened company A's order: %s", r)
	}
	if r := bAdmin.do(t, "GET", "/v1/parties/"+a.PartyID+"/brief", nil); r.Status == 200 && strings.Contains(string(r.Body), "E2E Kirana A") {
		t.Errorf("company B read company A's customer brief")
	}
	// Changing A's records from B fails, and A's records stay as they were.
	bAdmin.do(t, "PATCH", "/v1/parties/"+a.PartyID, map[string]any{"name": "Hijacked by B"})
	bAdmin.do(t, "POST", "/v1/vouchers/"+aOrder+"/cancel", map[string]any{"reason": "B cancels A"})
	bAdmin.do(t, "POST", "/v1/vouchers/"+aOrder+"/approve", map[string]any{})
	if r := b.Users["FIELD_REP"].do(t, "POST", "/v1/orders", map[string]any{"party_id": a.PartyID, "lines": []map[string]any{{"sku": b.ItemSKU, "boxes": 1}}}); r.Status == 201 || r.Status == 200 {
		t.Errorf("company B booked an order on company A's customer: %s", r)
	}
	pa := findBy(items(t, ok(t, a.admin(), "GET", "/v1/parties?q="+a.PartyCode, nil)), "id", a.PartyID)
	if pa == nil || strings.Contains(str(pa, "name"), "Hijacked") {
		t.Errorf("company A's customer was changed by company B: %v", pa)
	}
	d := ok(t, a.admin(), "GET", "/v1/vouchers/"+aOrder, nil).m(t)
	if s := str(d, "workflow_state"); s == "CANCELLED" {
		t.Errorf("company B cancelled company A's order")
	}
	// A reorder link from A cannot be pointed at B by editing the token.
	link := a.Users["FIELD_REP"].must(t, []int{201}, "POST", "/v1/parties/"+a.PartyID+"/reorder-link", map[string]any{}).m(t)
	tok := str(link, "token")
	forged := b.CompanyID + tok[strings.Index(tok, "."):]
	if r, _ := call("GET", "/v1/public/reorder/"+forged, "", nil); r.Status == 200 {
		t.Errorf("a reorder token edited to company B opened a page")
	}
	// Platform staff on their own workspace see no company's customers.
	for _, role := range []string{SA, PS} {
		if r := w.Platform[role].do(t, "GET", "/v1/parties?limit=500", nil); r.Status == 200 && strings.Contains(string(r.Body), a.PartyCode) {
			t.Errorf("%s sees company A's customers without support access", role)
		}
	}
}

func TestTamperedTokensAreRejected(t *testing.T) {
	rep := w.A.Users["FIELD_REP"]
	parts := strings.Split(rep.Token, ".")
	if len(parts) != 3 {
		t.Skip("token is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	// Point the token at company B and promote it to admin, keeping the old signature.
	p := strings.Replace(string(payload), w.A.CompanyID, w.B.CompanyID, 1)
	p = strings.Replace(p, `"FIELD_REP"`, `"ADMIN"`, 1)
	forged := parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(p)) + "." + parts[2]
	if r, _ := call("GET", "/v1/parties", forged, nil); r.Status != 401 {
		t.Errorf("an edited token was accepted: %s", r)
	}
	// "alg: none" with no signature.
	none := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`)) + "." + base64.RawURLEncoding.EncodeToString([]byte(p)) + "."
	if r, _ := call("GET", "/v1/parties", none, nil); r.Status != 401 {
		t.Errorf("an unsigned token was accepted: %s", r)
	}
	if r, _ := call("GET", "/v1/parties", "garbage", nil); r.Status != 401 {
		t.Errorf("a garbage token was accepted: %s", r)
	}
	// X-Company-ID cannot switch a person's company.
	r := rep.do(t, "GET", "/v1/parties?limit=500", nil, "X-Company-ID", w.B.CompanyID)
	if strings.Contains(string(r.Body), w.B.PartyCode) {
		t.Errorf("X-Company-ID switched a signed-in person to company B")
	}
}

// agentKey creates a Tally connector key for the company.
func agentKey(t *testing.T, tn *tenant) string {
	t.Helper()
	k := ok(t, tn.admin(), "POST", "/v1/admin/agent-keys", map[string]any{"label": "E2E " + w.Run}).m(t)
	tok := str(k, "token")
	if tok == "" {
		t.Fatalf("agent key: %v", k)
	}
	return tok
}

func TestConnectorKeysStayInTheirCompany(t *testing.T) {
	a, b := w.A, w.B
	bKey := agentKey(t, b)
	// B's key, asking for A's outbox.
	for _, how := range [][]string{{"X-Company-ID", a.CompanyID}, {"X-Workspace-Code", a.Workspace}} {
		r, _ := call("GET", "/v1/sync/outbox/pending?company_id="+a.CompanyID, bKey, nil, how...)
		if r.Status == 200 {
			t.Errorf("company B's connector key read company A's outbox (%s)", how[0])
		}
		r, _ = call("GET", "/v1/tdl/sync/start?check_only=1", bKey, nil, how...)
		if r.Status == 200 {
			t.Errorf("company B's add-on key opened company A's Tally add-on sync (%s)", how[0])
		}
	}
	// B's key, presenting itself correctly but naming A in the body.
	txn := "e2e-x-" + w.Run
	r, _ := call("POST", "/v1/sync/vouchers/idempotent", bKey, map[string]any{"company_id": a.CompanyID, "app_sync_txn_id": txn,
		"voucher_type": "SALES_ORDER", "net_amount": 1}, "X-Company-ID", b.CompanyID)
	_ = r
	if strings.Contains(string(ok(t, a.admin(), "GET", "/v1/vouchers?limit=500", nil).Body), txn) {
		t.Errorf("company B's connector key wrote a voucher into company A")
	}
	r, _ = call("POST", "/v1/sync/heartbeat", bKey, map[string]any{"company_id": a.CompanyID, "last_alter_id": 999999999}, "X-Company-ID", b.CompanyID)
	if r.Status == 200 {
		wm := ok(t, a.admin(), "GET", "/v1/sync/watermarks", nil)
		if strings.Contains(string(wm.Body), "999999999") {
			t.Errorf("company B's connector key moved company A's Tally position")
		}
	}
	// A revoked key stops working.
	k := ok(t, b.admin(), "POST", "/v1/admin/agent-keys", map[string]any{"label": "E2E revoke"}).m(t)
	ok(t, b.admin(), "POST", "/v1/admin/agent-keys/"+str(k, "id")+"/revoke", map[string]any{})
	if r, _ := call("GET", "/v1/sync/outbox/pending?company_id="+b.CompanyID, str(k, "token"), nil); r.Status == 200 {
		t.Errorf("a revoked connector key still works")
	}
}

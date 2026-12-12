//go:build e2e

package e2e

import (
	"testing"
)

// The connector reports Tally's sales and tax ledgers; an admin chooses which
// ones each GST rate posts to, and the connector is given them.
func TestLedgersPerGSTRate(t *testing.T) {
	tn := w.B
	admin := tn.admin()
	key := agentKey(t, tn)
	r, err := call("POST", "/v1/sync/account-ledgers", key, map[string]any{"company_id": tn.CompanyID, "ledgers": []map[string]any{
		{"name": "Sales @5%", "kind": "SALES"},
		{"name": "OUTPUT CGST 2.5%", "kind": "TAX", "duty_head": "CGST", "rate": 2.5},
		{"name": "OUTPUT SGST 2.5%", "kind": "TAX", "duty_head": "SGST/UTGST", "rate": 2.5},
		{"name": "Odd", "kind": "PURCHASE"},
	}}, "X-Company-ID", tn.CompanyID)
	if err != nil || r.Status != 200 {
		t.Fatalf("connector's ledgers: %v %s", err, r)
	}
	before := ok(t, admin, "GET", "/v1/invoicing/ledgers", nil).m(t)
	if l := listOf(before["ledgers"]); len(l) != 3 || findBy(l, "name", "OUTPUT CGST 2.5%") == nil || num(findBy(l, "name", "OUTPUT CGST 2.5%"), "rate") != 2.5 {
		t.Fatalf("ledgers offered: %v", before["ledgers"])
	}
	if rates, _ := before["rates"].([]any); len(rates) == 0 {
		t.Errorf("no GST rates listed: %v", before)
	}
	old := map[string]any{}
	if m, ok := before["mappings"].(map[string]any); ok {
		old = m
	}
	t.Cleanup(func() { ok(t, admin, "PUT", "/v1/invoicing/ledgers", map[string]any{"mappings": old}) })

	admin.must(t, []int{400}, "PUT", "/v1/invoicing/ledgers", map[string]any{"mappings": map[string]any{"cash_ledger": "Cash"}})
	saved := ok(t, admin, "PUT", "/v1/invoicing/ledgers", map[string]any{"mappings": map[string]any{
		"cgst_ledger": "OUTPUT CGST 9%", "cgst_ledger_5": "OUTPUT CGST 2.5%", "sgst_ledger_5": "OUTPUT SGST 2.5%", "sales_ledger_5": "Sales @5%", "igst_ledger_5": "",
	}}).m(t)
	m, _ := saved["mappings"].(map[string]any)
	if m["cgst_ledger_5"] != "OUTPUT CGST 2.5%" || m["sales_ledger_5"] != "Sales @5%" || m["igst_ledger_5"] != nil {
		t.Errorf("saved: %v", m)
	}
	// The connector is given them with its next batch of work.
	p, err := call("GET", "/v1/sync/outbox/pending?company_id="+tn.CompanyID, key, nil, "X-Company-ID", tn.CompanyID)
	if err != nil || p.Status != 200 {
		t.Fatalf("pending: %v %s", err, p)
	}
	lm, _ := p.m(t)["ledger_mappings"].(map[string]any)
	if lm["cgst_ledger_5"] != "OUTPUT CGST 2.5%" || lm["cgst_ledger"] != "OUTPUT CGST 9%" || lm["cash_ledger"] == nil {
		t.Errorf("connector given: %v", lm)
	}
}

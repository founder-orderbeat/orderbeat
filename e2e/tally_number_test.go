//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

// An invoice Tally saved under its own number: OrderBeat says so, and still
// knows Tally's copy as its own when the connector reads it back.
func TestTallyRenumbered(t *testing.T) {
	tn := w.A
	admin, rep := tn.admin(), tn.Users["FIELD_REP"]
	key := agentKey(t, tn)
	agent := func(method, path string, body any) string {
		t.Helper()
		r, err := call(method, path, key, body, "X-Company-ID", tn.CompanyID)
		if err != nil || r.Status != 200 {
			t.Fatalf("%s %s: %v %s", method, path, err, r)
		}
		return string(r.Body)
	}
	ok(t, admin, "PUT", "/v1/invoicing", map[string]any{"place": "ORDERBEAT"})
	t.Cleanup(func() { ok(t, admin, "PUT", "/v1/invoicing", map[string]any{"place": "TALLY"}) })
	order := str(placeOrder(t, rep, tn.PartyID, []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}, map[string]any{"rep_lat": nil, "rep_lng": nil}), "voucher_id")
	inv := str(admin.must(t, []int{201}, "POST", "/v1/vouchers/"+order+"/invoice", nil).m(t), "invoice_id")
	get := func(id string) map[string]any { return ok(t, admin, "GET", "/v1/vouchers/"+id, nil).m(t) }
	iv, ov := get(inv), get(order)
	guid := "G-RENUM-" + w.Run
	tallyNo := "T" + w.Run
	agent("POST", "/v1/sync/outbox/"+str(iv, "app_sync_txn_id")+"/ack", map[string]any{"company_id": tn.CompanyID, "status": "SYNCED", "remote_id": guid, "alter_id": 1, "tally_number": tallyNo})
	// Tally numbering an order itself is expected.
	agent("POST", "/v1/sync/outbox/"+str(ov, "app_sync_txn_id")+"/ack", map[string]any{"company_id": tn.CompanyID, "status": "SYNCED", "remote_id": "G-O-" + w.Run, "alter_id": 1, "tally_number": "41"})
	if got := str(get(inv), "tally_number"); got != tallyNo {
		t.Errorf("invoice's Tally number: %q", got)
	}
	if got := str(get(order), "tally_number"); got != "41" {
		t.Errorf("order's Tally number: %q", got)
	}
	list := items(t, ok(t, admin, "GET", "/v1/sync/renumbered", nil))
	if x := findBy(list, "id", inv); x == nil || str(x, "tally_number") != tallyNo || str(x, "voucher_number") != str(iv, "voucher_number") {
		t.Errorf("renumbered: %v", list)
	}
	if findBy(list, "id", order) != nil {
		t.Error("an order Tally numbered is not a problem")
	}
	tn.Rep2.must(t, []int{403}, "GET", "/v1/sync/renumbered", nil)
	// Read back from Tally, by its id or by its number: the same invoice, not a new one.
	snap := map[string]any{"voucher_number": tallyNo, "party_name": str(iv, "party_name"), "voucher_date": str(iv, "voucher_date"), "voucher_kind": "Sales", "lines": []any{}}
	for _, id := range []string{guid, "G-OTHER-" + w.Run} {
		body := agent("POST", "/v1/sync/pull", map[string]any{"company_id": tn.CompanyID, "items": []any{map[string]any{"company_id": tn.CompanyID, "stream_name": "VCH_SALES",
			"tally_remote_id": id, "tally_alter_id": 900000, "tally_snapshot": snap}}})
		if !strings.Contains(body, inv) || strings.Contains(body, "UPSERTED_TALLY_VOUCHER") {
			t.Errorf("read back by %s: %s", id, body)
		}
	}
}

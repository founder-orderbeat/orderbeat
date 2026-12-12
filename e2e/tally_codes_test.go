//go:build e2e

package e2e

import (
	"net/url"
	"testing"
)

// Two Tally records whose names differ only near the end stay two records.
func TestTallyLongNamesStayApart(t *testing.T) {
	tn := w.B
	admin := tn.admin()
	key := agentKey(t, tn)
	pull := func(stream, guid string, alter int, snap map[string]any) {
		t.Helper()
		r, err := call("POST", "/v1/sync/pull", key, map[string]any{"company_id": tn.CompanyID, "items": []any{map[string]any{"company_id": tn.CompanyID,
			"stream_name": stream, "tally_remote_id": guid + w.Run, "tally_alter_id": alter, "tally_snapshot": snap}}}, "X-Company-ID", tn.CompanyID)
		if err != nil || r.Status != 200 {
			t.Fatalf("pull: %v %s", err, r)
		}
	}
	base := "APTAMIL GOLD-1 INFANT FORMULA " + w.Run + " 400 G "
	pull("STOCK_ITEM", "it-tin-", 1, map[string]any{"name": base + "TIN", "stock_group": "NUTRICIA", "gst_rate": 18, "wholesale_rate": 900})
	pull("STOCK_ITEM", "it-bib-", 2, map[string]any{"name": base + "BIB", "stock_group": "NUTRICIA", "gst_rate": 18, "wholesale_rate": 500})
	// Read again, as every full re-read does: still two, each with its own rate.
	pull("STOCK_ITEM", "it-tin-", 3, map[string]any{"name": base + "TIN", "stock_group": "NUTRICIA", "gst_rate": 18, "wholesale_rate": 900})
	found := items(t, ok(t, admin, "GET", "/v1/items?q="+url.QueryEscape("INFANT FORMULA "+w.Run), nil))
	tin, bib := findBy(found, "name", base+"TIN"), findBy(found, "name", base+"BIB")
	if len(found) != 2 || tin == nil || bib == nil || str(tin, "sku") == str(bib, "sku") {
		t.Fatalf("items: %v", found)
	}
	shop := "Aadaya Hyper Market Kankarbagh " + w.Run + " Branch "
	pull("LEDGER_PARTY", "pt-a-", 4, map[string]any{"name": shop + "One", "parent": "Sundry Debtors"})
	pull("LEDGER_PARTY", "pt-b-", 5, map[string]any{"name": shop + "Two", "parent": "Sundry Debtors"})
	parties := items(t, ok(t, admin, "GET", "/v1/parties?q="+url.QueryEscape("Kankarbagh "+w.Run), nil))
	if len(parties) != 2 || findBy(parties, "name", shop+"One") == nil || findBy(parties, "name", shop+"Two") == nil {
		t.Fatalf("customers: %v", parties)
	}
}

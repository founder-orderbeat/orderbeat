package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestCleanTallyValue(t *testing.T) {
	for _, c := range []struct {
		key, in, want string
		ok            bool
	}{
		{"mrp", "120.00/Pcs", "120.00", true}, {"mrp", "₹1,250.5", "1250.50", true}, {"mrp", "", "", false}, {"mrp", "-5", "", false}, {"mrp", "n/a", "", false},
		{"credit_days", "30 Days", "30.00", true}, {"credit_days", "9999 Days", "", false},
		{"pincode", "560 001", "560001", true}, {"pincode", "12", "", false}, {"email", "not an email", "", false},
		{"brand", "Not Applicable", "", true}, {"extra.x", "  Blue ", "Blue", true},
	} {
		got, ok := cleanTallyValue(c.key, c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("%s %q = %q %v, want %q %v", c.key, c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestCheckTallyField(t *testing.T) {
	all := []string{modeOff, modeFrom, modeTo, modeBoth}
	f := func(mode, target string, udf int) tallyField {
		return tallyField{ID: "a", Entity: "ITEM", Custom: true, Label: "Printed Price", Target: target, Mode: mode, Modes: all, UDFIndex: udf}
	}
	other := tallyField{ID: "b", Entity: "ITEM", Custom: true, Label: "MRP 2", Target: "mrp", Mode: modeFrom, Modes: all}
	for name, c := range map[string]struct {
		old, new tallyField
		others   []tallyField
		addon    bool
		ok       bool
	}{
		"read":                 {f(modeOff, "", 0), f(modeFrom, "", 0), nil, false, true},
		"write without read":   {f(modeOff, "", 5), f(modeBoth, "", 5), nil, false, false},
		"write after read":     {f(modeFrom, "", 5), f(modeBoth, "", 5), nil, false, true},
		"write, never seen":    {f(modeFrom, "", 0), f(modeTo, "", 0), nil, false, false},
		"target taken":         {f(modeOff, "mrp", 5), f(modeFrom, "mrp", 5), []tallyField{other}, false, false},
		"off is always fine":   {f(modeFrom, "mrp", 5), f(modeOff, "mrp", 5), []tallyField{other}, false, true},
		"unknown target":       {f(modeOff, "", 5), f(modeFrom, "gstin", 5), nil, false, false},
		"add-on reads":         {f(modeOff, "", 0), f(modeFrom, "", 0), nil, true, true},
		"add-on cannot write":  {f(modeFrom, "", 5), f(modeBoth, "", 5), nil, true, false},
		"target while writing": {f(modeBoth, "", 5), f(modeBoth, "mrp", 5), nil, false, false},
	} {
		if err := checkTallyField(c.old, c.new, append(c.others, c.old), c.addon); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A company's fields: standard defaults hold, values come in only while on,
// go out only when edited, and turning one off deletes nothing.
func TestTallyFieldsFlow(t *testing.T) {
	srv, _ := setupTestServer(t)
	h := srv.Handler()
	const coID = "00000000-0000-0000-0000-000000000001"
	ctx := context.Background()
	suffix := strings.ToUpper(uuid.NewString()[:6])
	name := "Fields Tea " + suffix
	inCo := func(fn func(tx pgx.Tx) error) {
		t.Helper()
		if err := srv.Store.WithTenantTx(ctx, coID, fn); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_ = srv.Store.WithTenantTx(ctx, coID, func(tx pgx.Tx) error {
			_, _ = tx.Exec(ctx, `DELETE FROM stock_items WHERE company_id = $1 AND name = $2`, coID, name)
			_, _ = tx.Exec(ctx, `DELETE FROM tally_fields WHERE company_id = $1`, coID)
			_, err := tx.Exec(ctx, `DELETE FROM tally_field_state WHERE company_id = $1`, coID)
			return err
		})
	})
	admin := loginUser(t, h, "ACME26", "+91-98450-44003")
	var ak struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(doReq(t, h, http.MethodPost, "/v1/admin/agent-keys", admin, map[string]string{"label": "Fields"}).Body.Bytes(), &ak)
	do := func(want int, method, path, token string, body any) string {
		t.Helper()
		r := doReq(t, h, method, path, token, body)
		if r.Code != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, r.Code, want, r.Body.String())
		}
		return r.Body.String()
	}
	alter := 70000
	pull := func(fields map[string]any) {
		t.Helper()
		alter++
		do(200, "POST", "/v1/sync/pull", ak.Token, map[string]any{"company_id": coID, "items": []map[string]any{{
			"stream_name": "STOCK_ITEM", "tally_remote_id": "T-F-" + suffix, "tally_alter_id": alter,
			"tally_snapshot": map[string]any{"name": name, "stock_group": "Tea", "fields": fields}}}})
	}
	item := func() (id, mrp, extra, status string) {
		inCo(func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT id::text, COALESCE(mrp::text,''), extra_fields::text, tally_status FROM stock_items WHERE name = $1`, name).Scan(&id, &mrp, &extra, &status)
		})
		return
	}
	put := func(want int, id string, body map[string]any) string {
		t.Helper()
		return do(want, "PUT", "/v1/tally/fields/"+id, admin, body)
	}

	// Off by default: a value Tally sends anyway is ignored.
	pull(map[string]any{"std.ITEM.mrp": "99/Pcs"})
	id, mrp, _, _ := item()
	if mrp != "" {
		t.Fatalf("MRP taken while off: %s", mrp)
	}
	// On: the next read fills it, and a full re-read is asked for.
	put(200, "std.ITEM.mrp", map[string]any{"mode": "FROM_TALLY"})
	if cfg := do(200, "GET", "/v1/sync/agent/config?company_id="+coID, ak.Token, nil); !strings.Contains(cfg, `"tag":"MRPRATE"`) || !strings.Contains(cfg, `"STOCK_ITEM":"`) {
		t.Fatalf("connector not told: %s", cfg)
	}
	pull(map[string]any{"std.ITEM.mrp": "120.00/Pcs"})
	if _, mrp, _, _ = item(); mrp != "120.00" {
		t.Fatalf("mrp %q", mrp)
	}
	put(400, "std.ITEM.mrp", map[string]any{"mode": "BOTH"}) // not offered for MRP
	put(404, uuid.NewString(), map[string]any{"mode": "FROM_TALLY"})

	// The connector finds custom fields; one becomes an extra field.
	do(200, "POST", "/v1/sync/agent/fields", ak.Token, map[string]any{"company_id": coID, "found": []map[string]any{
		{"entity": "ITEM", "name": "Rack No", "udf_type": "String", "udf_index": 7001, "samples": []string{"A1"}},
		{"entity": "ITEM", "name": "OrderBeatSyncTxnID"}, {"entity": "ITEM", "name": "<bad>"}}})
	var rack string
	inCo(func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT min(id::text) FROM tally_fields WHERE tally_name <> '' HAVING count(*) = 1`).Scan(&rack)
	})
	put(400, rack, map[string]any{"mode": "BOTH"}) // must read first
	put(200, rack, map[string]any{"mode": "FROM_TALLY", "label": "Rack"})
	pull(map[string]any{rack: "A1"})
	if b := do(200, "GET", "/v1/items?q="+suffix, admin, nil); !strings.Contains(b, `"label":"Rack","value":"A1"`) {
		t.Fatalf("extra field not shown: %s", b)
	}
	// From Tally only: an edit here is not sent.
	do(200, "PATCH", "/v1/items/"+id, admin, map[string]any{"extra_fields": map[string]string{rack: "B2"}})
	if _, _, extra, status := item(); !strings.Contains(extra, "B2") || status != tallyInTally {
		t.Fatalf("after a local edit: %s %s", extra, status)
	}
	if b := do(200, "GET", "/v1/tally/fields/"+rack+"/differences", admin, nil); !strings.Contains(b, `"total":1`) || !strings.Contains(b, `"tally":"A1"`) {
		t.Fatalf("differences: %s", b)
	}
	// Both ways: the old difference stays put; the next edit goes out.
	put(200, rack, map[string]any{"mode": "BOTH"})
	if b := do(200, "GET", "/v1/sync/outbox/pending?company_id="+coID, ak.Token, nil); strings.Contains(b, id) {
		t.Fatalf("switching on must not send anything: %s", b)
	}
	do(200, "PATCH", "/v1/items/"+id, admin, map[string]any{"extra_fields": map[string]string{rack: "C3"}})
	if b := do(200, "GET", "/v1/sync/outbox/pending?company_id="+coID, ak.Token, nil); !strings.Contains(b, `"tally_name":"Rack No","udf_type":"String","udf_index":7001,"value":"C3"`) {
		t.Fatalf("edit not sent: %s", b)
	}
	do(200, "POST", "/v1/sync/masters/ack", ak.Token, map[string]any{"company_id": coID, "kind": "STOCK_ITEM", "id": id, "status": "SYNCED"})
	// Cleared here: a blank never goes to Tally.
	do(200, "PATCH", "/v1/items/"+id, admin, map[string]any{"extra_fields": map[string]string{rack: ""}})
	if b := do(200, "GET", "/v1/sync/outbox/pending?company_id="+coID, ak.Token, nil); strings.Contains(b, "Rack No") {
		t.Fatalf("blank sent: %s", b)
	}
	do(200, "POST", "/v1/sync/masters/ack", ak.Token, map[string]any{"company_id": coID, "kind": "STOCK_ITEM", "id": id, "status": "SYNCED"})
	pull(map[string]any{rack: "D4"})
	// Off: hidden, and later values ignored, but nothing deleted.
	put(200, rack, map[string]any{"mode": "OFF"})
	pull(map[string]any{rack: "E5"})
	if _, _, extra, _ := item(); !strings.Contains(extra, "D4") {
		t.Fatalf("value lost: %s", extra)
	}
	if b := do(200, "GET", "/v1/items?q="+suffix, admin, nil); strings.Contains(b, "extra_fields") {
		t.Fatalf("still shown while off: %s", b)
	}
	// One target, one field.
	put(400, rack, map[string]any{"mode": "FROM_TALLY", "target": "mrp"})

	// A standard field that is sent by default stops going out when off.
	inCo(func(tx pgx.Tx) error {
		out := []outboxMaster{{Kind: "LEDGER", Email: "a@b.co", Pincode: "560001"}}
		if err := addOutgoingFields(ctx, tx, out); err != nil || out[0].Email == "" {
			t.Errorf("email should go by default: %v %+v", err, out)
		}
		return nil
	})
	put(200, "std.CUSTOMER.email", map[string]any{"mode": "OFF"})
	inCo(func(tx pgx.Tx) error {
		out := []outboxMaster{{Kind: "LEDGER", Email: "a@b.co", Pincode: "560001"}}
		if err := addOutgoingFields(ctx, tx, out); err != nil || out[0].Email != "" || out[0].Pincode == "" {
			t.Errorf("only email should be held back: %v %+v", err, out)
		}
		return nil
	})
	// The re-read flag clears only for the token that was asked for.
	do(200, "POST", "/v1/sync/agent/fields", ak.Token, map[string]any{"company_id": coID, "resync_done": map[string]string{"STOCK_ITEM": "old"}})
	if cfg := do(200, "GET", "/v1/sync/agent/config?company_id="+coID, ak.Token, nil); !strings.Contains(cfg, `"STOCK_ITEM":"`) {
		t.Error("an old token cleared a newer request")
	}
}

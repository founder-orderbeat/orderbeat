//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeTally answers the XML requests TallyPrime answers on port 9000. It
// accepts masters and vouchers, refuses vouchers for a chosen customer the way
// Tally does, and offers one customer that exists only in Tally.
type fakeTally struct {
	mu        sync.Mutex
	company   string
	guid      string
	rejectFor string // vouchers for this customer get a Tally line error
	tallyOnly string // a customer ledger only Tally has
	item      string // an item only Tally has, with a custom field
	next      int64
	imports   []string
}

const fakeItemAlterID = 990002

func (f *fakeTally) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	body := string(raw)
	w.Header().Set("Content-Type", "text/xml")
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case strings.Contains(body, "OrderBeatCompanyInfo"):
		fmt.Fprintf(w, `<ENVELOPE><HEADER><STATUS>1</STATUS></HEADER><BODY><DATA><COMPANY><NAME>%s</NAME><GUID>%s</GUID></COMPANY></DATA></BODY></ENVELOPE>`, xmlEsc(f.company), f.guid)
	case strings.Contains(body, "Import"):
		f.imports = append(f.imports, body)
		if f.rejectFor != "" && strings.Contains(body, "<VOUCHER") && strings.Contains(body, xmlEsc(f.rejectFor)) {
			fmt.Fprintf(w, `<ENVELOPE><BODY><DATA><IMPORTRESULT><LINEERROR>Ledger '%s' does not exist!</LINEERROR></IMPORTRESULT></DATA></BODY></ENVELOPE>`, xmlEsc(f.rejectFor))
			return
		}
		f.next++
		fmt.Fprintf(w, `<ENVELOPE><BODY><DATA><IMPORTRESULT><CREATED>1</CREATED><LASTVCHID>%d</LASTVCHID><REMOTEID>FAKE-%d</REMOTEID></IMPORTRESULT></DATA></BODY></ENVELOPE>`, 70000+f.next, 70000+f.next)
	case strings.Contains(body, "<TYPE>StockItem</TYPE>") && f.item != "":
		// Like Tally: only records changed since, and only fields asked for.
		var from int64
		if i := strings.Index(body, "$AlterID > "); i >= 0 {
			fmt.Sscan(body[i+len("$AlterID > "):], &from)
		}
		rec := ""
		if from < fakeItemAlterID {
			udf := ""
			if strings.Contains(body, "PRINTEDPRICE") || strings.Contains(body, "<NATIVEMETHOD>*") {
				udf = "<UDF:PRINTEDPRICE.LIST DESC=\"`Printed Price`\" ISLIST=\"YES\" TYPE=\"Amount\" INDEX=\"7001\"><UDF:PRINTEDPRICE DESC=\"`Printed Price`\">125.00</UDF:PRINTEDPRICE></UDF:PRINTEDPRICE.LIST>"
			}
			rec = fmt.Sprintf(`<STOCKITEM><GUID>fake-item-1</GUID><ALTERID>%d</ALTERID><NAME>%s</NAME><PARENT>Finished Goods</PARENT><CATEGORY>&#4; Not Applicable</CATEGORY>%s</STOCKITEM>`, fakeItemAlterID, xmlEsc(f.item), udf)
		}
		fmt.Fprintf(w, `<ENVELOPE><BODY><DATA><COLLECTION>%s</COLLECTION></DATA></BODY></ENVELOPE>`, rec)
	case strings.Contains(body, "OrderBeatDeltaLedgers") && f.tallyOnly != "":
		fmt.Fprintf(w, `<ENVELOPE><BODY><DATA><COLLECTION><LEDGER><GUID>fake-ledger-1</GUID><ALTERID>90001</ALTERID><NAME>%s</NAME><PARENT>Sundry Debtors</PARENT><LEDGERPHONE>9800000001</LEDGERPHONE><CREDITLIMIT>50000</CREDITLIMIT><CLOSINGBALANCE>-1250</CLOSINGBALANCE></LEDGER></COLLECTION></DATA></BODY></ENVELOPE>`, xmlEsc(f.tallyOnly))
	default:
		_, _ = w.Write([]byte(`<ENVELOPE><BODY><DATA><COLLECTION></COLLECTION></DATA></BODY></ENVELOPE>`))
	}
}

func (f *fakeTally) importsContaining(s string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, b := range f.imports {
		if strings.Contains(b, s) {
			n++
		}
	}
	return n
}

func xmlEsc(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "'", "&apos;", `"`, "&quot;").Replace(s)
}

func voucherState(t *testing.T, admin *user, id string) (workflow, sync string) {
	t.Helper()
	d := ok(t, admin, "GET", "/v1/vouchers/"+id, nil).m(t)
	return str(d, "workflow_state"), str(d, "sync_status")
}

// TestTallyConnectorEndToEnd runs the real LAN connector (agent-lan) between
// the API and the fake Tally. Needs E2E_AGENT_BIN (scripts/e2e.sh builds it).
func TestTallyConnectorEndToEnd(t *testing.T) {
	bin := os.Getenv("E2E_AGENT_BIN")
	if bin == "" {
		t.Skip("E2E_AGENT_BIN not set; run ./scripts/e2e.sh to include the real connector")
	}
	tn := w.A
	admin, rep := tn.admin(), tn.Users["FIELD_REP"]
	company := "E2E A Distributors " + w.Run

	rejectName := "E2E Reject Store " + w.Run
	rejectID := mustField(ok(t, admin, "POST", "/v1/parties", map[string]any{"party_code": "E2E-REJ-" + w.Run, "name": rejectName,
		"city_name": "Pune", "area_name": "Warje", "state_code": "29", "credit_limit": 1000000}), "id")
	good := placeOrder(t, rep, tn.PartyID, []map[string]any{{"sku": tn.ItemSKU, "boxes": 2}, {"sku": tn.Item2SKU, "quantities": []map[string]any{{"unit": "Case", "qty": 1}}}}, nil)
	goodID := str(good, "voucher_id")
	time.Sleep(1100 * time.Millisecond) // keep the outbox order: good first
	bad := placeOrder(t, rep, rejectID, []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}, map[string]any{"rep_lat": nil, "rep_lng": nil})
	badID := str(bad, "voucher_id")
	for _, o := range []map[string]any{good, bad} {
		if str(o, "workflow_state") != "COMMITTED" {
			t.Fatalf("order not committed, cannot test sync: %v", o)
		}
	}

	ft := &fakeTally{company: company, guid: "E2E-GUID-" + w.Run, rejectFor: rejectName, tallyOnly: "E2E Tally Only Traders " + w.Run}
	tally := httptest.NewServer(ft)
	defer tally.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = append(os.Environ(),
		"AGENT_DEV=1", "TALLY_HTTP_URL="+tally.URL, "CLOUD_API_URL="+apiURL, "COMPANY_ID="+tn.CompanyID,
		"AGENT_LAN_TOKEN="+agentKey(t, tn), "TALLY_COMPANY_NAME="+company, "TALLY_COMPANY_GUID=E2E-GUID-"+w.Run,
		"TDL_INSTALL_DIR="+t.TempDir())
	logf, _ := os.Create(envOr("E2E_REPORT_DIR", "../.verify") + "/agent-lan.log")
	if logf != nil {
		defer logf.Close()
		cmd.Stdout, cmd.Stderr = logf, logf
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start connector: %v", err)
	}

	// The customer, items (with their Case/Box/Pcs units) and the good order reach Tally.
	eventually(t, 90*time.Second, "good order synced to Tally", func() string {
		if _, s := voucherState(t, admin, goodID); s != "SYNCED" {
			return "sync_status " + s
		}
		return ""
	})
	if ft.importsContaining(xmlEsc("E2E Kirana A")) == 0 {
		t.Errorf("Tally never received the customer ledger or an order for it")
	}
	if ft.importsContaining("Case") == 0 {
		t.Errorf("Tally never received the Case unit")
	}
	// Tally's refusal comes back as a failed voucher people can see and retry.
	eventually(t, 60*time.Second, "rejected order marked failed", func() string {
		if _, s := voucherState(t, admin, badID); s != "FAILED_DLQ" {
			return "sync_status " + s
		}
		return ""
	})
	dlq := ok(t, admin, "GET", "/v1/sync/dlq", nil)
	if !strings.Contains(string(dlq.Body), "does not exist") {
		t.Errorf("the failed voucher's Tally reason is not shown: %s", dlq)
	}
	// A customer made in Tally appears in OrderBeat.
	eventually(t, 60*time.Second, "Tally-only customer pulled in", func() string {
		if !strings.Contains(string(ok(t, admin, "GET", "/v1/parties?q=Tally%20Only&limit=50", nil).Body), "E2E Tally Only Traders") {
			return "not in the customer list yet"
		}
		return ""
	})
	// Sync Center shows the connector as recently seen.
	sum := ok(t, admin, "GET", "/v1/analytics/summary", nil).m(t)
	if str(sum, "tally_last_seen") == "" {
		t.Errorf("overview still says Tally was never seen: %v", sum)
	}
}

// TestConnectorProtocol drives the connector's API directly, as a connector would.
func TestConnectorProtocol(t *testing.T) {
	tn := w.B
	admin := tn.admin()
	key := agentKey(t, tn)
	o := placeOrder(t, tn.Users["FIELD_REP"], tn.PartyID, []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}, nil)
	vid, txn := str(o, "voucher_id"), str(o, "app_sync_txn_id")
	agentDo := func(method, path string, body any) res {
		t.Helper()
		r, err := call(method, path, key, body, "X-Company-ID", tn.CompanyID)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := agentDo("POST", "/v1/sync/heartbeat", map[string]any{"company_id": tn.CompanyID, "last_alter_id": 100}); r.Status != 200 {
		t.Fatalf("heartbeat: %s", r)
	}
	// New customer and items go first; the order waits for them.
	p := agentDo("GET", "/v1/sync/outbox/pending?company_id="+tn.CompanyID, nil)
	if p.Status != 200 {
		t.Fatalf("pending: %s", p)
	}
	var pend struct {
		Items   []map[string]any `json:"items"`
		Masters []map[string]any `json:"masters"`
	}
	p.decode(t, &pend)
	if len(pend.Masters) == 0 {
		t.Fatalf("new customer/items not offered to Tally: %s", p)
	}
	if findBy(pend.Items, "app_sync_txn_id", txn) != nil {
		t.Errorf("order released before its customer exists in Tally")
	}
	for _, m := range pend.Masters {
		r := agentDo("POST", "/v1/sync/masters/ack", map[string]any{"company_id": tn.CompanyID, "kind": str(m, "kind"), "id": str(m, "id"), "status": "SYNCED", "remote_id": "T-" + str(m, "id")})
		if r.Status != 200 {
			t.Fatalf("master ack: %s", r)
		}
	}
	p = agentDo("GET", "/v1/sync/outbox/pending?company_id="+tn.CompanyID, nil)
	p.decode(t, &pend)
	it := findBy(pend.Items, "app_sync_txn_id", txn)
	if it == nil {
		t.Fatalf("order not released after its masters were created: %s", p)
	}
	if !near(num(it, "net_amount"), num(o, "net_amount")) {
		t.Errorf("outbox amount %v differs from the order %v", it["net_amount"], o["net_amount"])
	}
	// A refusal is listed for people to fix; once Tally takes the voucher on a
	// retry, it no longer counts as needing attention.
	if r := agentDo("POST", "/v1/sync/outbox/"+txn+"/ack", map[string]any{"company_id": tn.CompanyID, "status": "FAILED", "error_detail": "Ledger 'Nobody' does not exist!"}); r.Status != 200 {
		t.Fatalf("failed ack: %s", r)
	}
	dlqEntry := func() map[string]any {
		for _, d := range items(t, ok(t, admin, "GET", "/v1/sync/dlq", nil)) {
			if str(d, "app_sync_txn_id") == txn {
				return d
			}
		}
		return map[string]any{}
	}
	dlqStatus := func() string { return str(dlqEntry(), "status") }
	if s := dlqStatus(); s != "FAILED_DLQ" {
		t.Errorf("refused order listed as %q, want FAILED_DLQ", s)
	}
	admin.must(t, []int{200}, "POST", "/v1/sync/dlq/"+str(dlqEntry(), "id")+"/retry", map[string]any{})
	admin.must(t, []int{200}, "POST", "/v1/sync/resume", map[string]any{})
	if r := agentDo("POST", "/v1/sync/outbox/"+txn+"/ack", map[string]any{"company_id": tn.CompanyID, "status": "SYNCED", "remote_id": "T-ORDER-1", "alter_id": 101}); r.Status != 200 {
		t.Fatalf("ack: %s", r)
	}
	if _, s := voucherState(t, admin, vid); s != "SYNCED" {
		t.Errorf("order not SYNCED after the connector's ack: %s", s)
	}
	if s := dlqStatus(); s != "RESOLVED" {
		t.Errorf("refusal still listed as %q after Tally took the order", s)
	}
	// Customers marked as in Tally now.
	pa := findBy(items(t, ok(t, admin, "GET", "/v1/parties?q="+tn.PartyCode, nil)), "id", tn.PartyID)
	if str(pa, "tally_status") != "IN_TALLY" {
		t.Errorf("customer not IN_TALLY after master ack: %v", pa)
	}
}

// TestTallyAddonProtocol replays what the TDL add-on inside Tally does, in company B.
func TestTallyAddonProtocol(t *testing.T) {
	tn := w.B
	key := agentKey(t, tn)
	o := placeOrder(t, tn.Users["FIELD_REP"], tn.PartyID, []map[string]any{{"sku": tn.ItemSKU, "boxes": 3}}, nil)
	txn := str(o, "app_sync_txn_id")
	hdr := []string{"X-Workspace-Code", tn.Workspace, "X-OrderBeat-TDL-Version", "13.28.0",
		"X-Tally-Company", "E2E B Distributors", "X-Tally-Company-GUID", "E2E-B-GUID"}
	tdl := func(method, path string, body any) map[string]any {
		t.Helper()
		r, err := call(method, path, key, body, hdr...)
		if err != nil || r.Status != 200 {
			t.Fatalf("%s %s: %v %s", method, path, err, r)
		}
		return r.m(t)
	}
	// Is the order waiting for Tally at all? (Logged to explain a failure below.)
	diag := []string{}
	if pend, err := call("GET", "/v1/sync/outbox/pending?company_id="+tn.CompanyID, key, nil, "X-Company-ID", tn.CompanyID); err == nil {
		diag = append(diag, fmt.Sprintf("outbox has order: %v (status %d, %d bytes)", strings.Contains(string(pend.Body), txn), pend.Status, len(pend.Body)))
		if !strings.Contains(string(pend.Body), txn) {
			diag = append(diag, "outbox: "+truncate(string(pend.Body), 600))
		}
	}
	d := ok(t, tn.admin(), "GET", "/v1/vouchers/"+str(o, "voucher_id"), nil).m(t)
	diag = append(diag, fmt.Sprintf("order %s/%s", str(d, "workflow_state"), str(d, "sync_status")))
	// The minute check: settings and version gate, no run.
	chk := tdl("GET", "/v1/tdl/sync/start?check_only=1", nil)
	if str(chk, "blocked") != "No" || str(chk, "run_id") != "" {
		t.Fatalf("check: %v", chk)
	}
	// A full run: masters (if any) then the order.
	for round := 0; round < 3; round++ {
		st := tdl("GET", "/v1/tdl/sync/start?trigger=E2E", nil)
		run := str(st, "run_id")
		diag = append(diag, fmt.Sprintf("run %d: masters %v vouchers %v halted %v %s", round, st["masters_count"], st["vouchers_count"], st["sync_halted"], str(st, "halt_reason")))
		if run == "" {
			t.Fatalf("no run opened: %v", st)
		}
		var masters, vouchers struct {
			Items []map[string]any `json:"items"`
		}
		r, _ := call("GET", "/v1/tdl/sync/runs/"+run+"/masters", key, nil, hdr...)
		if r.Status != 200 {
			t.Fatalf("masters list: %s", r)
		}
		r.decode(t, &masters)
		for _, m := range masters.Items {
			tdl("POST", "/v1/tdl/sync/runs/"+run+"/result", map[string]any{"kind": str(m, "kind"), "ref": str(m, "id"), "name": str(m, "name"), "status": "SYNCED", "remote_id": "TDL-" + str(m, "id")})
		}
		r, _ = call("GET", "/v1/tdl/sync/runs/"+run+"/vouchers", key, nil, hdr...)
		if r.Status != 200 {
			t.Fatalf("vouchers list: %s", r)
		}
		r.decode(t, &vouchers)
		got := false
		for _, v := range vouchers.Items {
			id := str(v, "txn_id") // the add-on's voucher list names it txn_id
			lines, _ := call("GET", "/v1/tdl/sync/runs/"+run+"/vouchers/"+id+"/lines", key, nil, hdr...)
			if id == txn && !strings.Contains(string(lines.Body), tn.ItemSKU) && !strings.Contains(string(lines.Body), "E2E Tea") {
				t.Errorf("voucher lines do not name the item: %s", lines)
			}
			tdl("POST", "/v1/tdl/sync/runs/"+run+"/result", map[string]any{"kind": "VOUCHER", "ref": id, "status": "SYNCED", "remote_id": "TDL-V-" + id, "alter_id": "500"})
			if id == txn {
				got = true
			}
		}
		fin := tdl("POST", "/v1/tdl/sync/runs/"+run+"/finish", map[string]any{"message": "E2E", "alter_id": "500"})
		if got {
			if num(fin, "failed_count") != 0 {
				t.Errorf("finish reports failures: %v", fin)
			}
			_, s := voucherState(t, tn.admin(), str(o, "voucher_id"))
			if s != "SYNCED" {
				t.Errorf("order not SYNCED after the add-on reported it: %s", s)
			}
			ov := ok(t, tn.admin(), "GET", "/v1/tdl/overview", nil)
			if !strings.Contains(string(ov.Body), run) {
				t.Errorf("Sync Center does not list the add-on run %s", run)
			}
			return
		}
	}
	t.Fatalf("the add-on never received order %s in three runs:\n  %s", txn, strings.Join(diag, "\n  "))
}

// TestTallyFieldsWithConnector switches a customer's own Tally field on, edits
// it, and switches it off, with the real connector in between.
func TestTallyFieldsWithConnector(t *testing.T) {
	bin := os.Getenv("E2E_AGENT_BIN")
	if bin == "" {
		t.Skip("E2E_AGENT_BIN not set; run ./scripts/e2e.sh to include the real connector")
	}
	tn := w.A
	admin := tn.admin()
	ft := &fakeTally{company: "E2E A Distributors " + w.Run, guid: "E2E-GUID-" + w.Run, item: "E2E Field Tea " + w.Run}
	tally := httptest.NewServer(ft)
	defer tally.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = append(os.Environ(),
		"AGENT_DEV=1", "TALLY_HTTP_URL="+tally.URL, "CLOUD_API_URL="+apiURL, "COMPANY_ID="+tn.CompanyID,
		"AGENT_LAN_TOKEN="+agentKey(t, tn), "TALLY_COMPANY_NAME="+ft.company, "TALLY_COMPANY_GUID="+ft.guid,
		"TDL_INSTALL_DIR="+t.TempDir())
	if logf, _ := os.Create(envOr("E2E_REPORT_DIR", "../.verify") + "/agent-lan-fields.log"); logf != nil {
		defer logf.Close()
		cmd.Stdout, cmd.Stderr = logf, logf
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start connector: %v", err)
	}
	item := func() map[string]any {
		return findBy(items(t, ok(t, admin, "GET", "/v1/items?limit=200", nil)), "name", ft.item)
	}
	eventually(t, 60*time.Second, "Tally's item pulled in", func() string {
		if item() == nil {
			return "not in the item list"
		}
		return ""
	})
	// Find the custom field.
	ok(t, admin, "POST", "/v1/tally/fields/discover", map[string]any{})
	var field map[string]any
	eventually(t, 60*time.Second, "custom field found", func() string {
		var page struct {
			Fields []map[string]any `json:"fields"`
		}
		ok(t, admin, "GET", "/v1/tally/fields", nil).decode(t, &page)
		if field = findBy(page.Fields, "tally_name", "Printed Price"); field == nil {
			return "not listed"
		}
		return ""
	})
	if !strings.Contains(fmt.Sprint(field["samples"]), "125") || str(field, "mode") != "OFF" {
		t.Errorf("found field: %v", field)
	}
	// Switch it on as MRP. The item has not changed in Tally, so only a full
	// re-read can bring the value.
	path := "/v1/tally/fields/" + str(field, "id")
	ok(t, admin, "PUT", path, map[string]any{"mode": "FROM_TALLY", "target": "mrp"})
	eventually(t, 60*time.Second, "MRP read from the custom field", func() string {
		if m := num(item(), "mrp"); !near(m, 125) {
			return fmt.Sprintf("mrp %v", m)
		}
		return ""
	})
	// Both ways: an edit goes to Tally's custom field.
	ok(t, admin, "PUT", path, map[string]any{"mode": "BOTH"})
	ok(t, admin, "PATCH", "/v1/items/"+str(item(), "id"), map[string]any{"mrp": 130})
	eventually(t, 60*time.Second, "edit sent to Tally", func() string {
		if ft.importsContaining(`INDEX="7001"`) == 0 || ft.importsContaining(">130.00</UDF:PRINTEDPRICE>") == 0 {
			return "no import with the custom field"
		}
		return ""
	})
	eventually(t, 30*time.Second, "item settled", func() string {
		if s := str(item(), "tally_status"); s != "IN_TALLY" {
			return s
		}
		return ""
	})
	// Off: an edit stays in OrderBeat.
	ok(t, admin, "PUT", path, map[string]any{"mode": "OFF"})
	ok(t, admin, "PATCH", "/v1/items/"+str(item(), "id"), map[string]any{"mrp": 140})
	time.Sleep(22 * time.Second) // two sync cycles
	if ft.importsContaining("140.00") != 0 {
		t.Errorf("a switched-off field was sent to Tally")
	}
	if it := item(); !near(num(it, "mrp"), 140) || str(it, "tally_status") != "IN_TALLY" {
		t.Errorf("after switching off: mrp %v, %v", it["mrp"], it["tally_status"])
	}
}

// TestTallyFieldsAreSeparate: one company's fields never show in another's.
func TestTallyFieldsAreSeparate(t *testing.T) {
	name := "Only A " + w.Run
	ok(t, w.A.admin(), "POST", "/v1/tally/fields", map[string]any{"entity": "CUSTOMER", "tally_name": name})
	if !strings.Contains(string(ok(t, w.A.admin(), "GET", "/v1/tally/fields", nil).Body), name) {
		t.Error("the field is not listed for its own company")
	}
	if strings.Contains(string(ok(t, w.B.admin(), "GET", "/v1/tally/fields", nil).Body), name) {
		t.Error("another company sees the field")
	}
}

// TestTallyAddonFields: the add-on's switchable fields are kept
// only when switched on.
func TestTallyAddonFields(t *testing.T) {
	tn := w.B
	key := agentKey(t, tn)
	hdr := []string{"X-Workspace-Code", tn.Workspace, "X-OrderBeat-TDL-Version", "13.30.0"}
	start, err := call("GET", "/v1/tdl/sync/start?trigger=E2E", key, nil, hdr...)
	if err != nil || start.Status != 200 {
		t.Fatalf("start: %v %s", err, start)
	}
	run := str(start.m(t), "run_id")
	name := "E2E Addon Fields " + w.Run
	send := func(alter string) {
		t.Helper()
		r, err := call("POST", "/v1/tdl/sync/runs/"+run+"/inbound", key, map[string]any{"kind": "LEDGER", "guid": "ADDON-F-" + w.Run, "alter_id": alter,
			"name": name, "parent": "Sundry Debtors", "f_contact_person": "Asha", "f_email": "shop@example.com"}, hdr...)
		if err != nil || r.Status != 200 || str(r.m(t), "ok") != "Yes" {
			t.Fatalf("inbound: %v %s", err, r)
		}
	}
	party := func() map[string]any {
		return findBy(items(t, ok(t, tn.admin(), "GET", "/v1/parties?q=Addon%20Fields", nil)), "name", name)
	}
	send("600001")
	if p := party(); p == nil || str(p, "contact_person") != "" {
		t.Fatalf("contact taken while the field does not read from Tally: %v", p)
	}
	ok(t, tn.admin(), "PUT", "/v1/tally/fields/std.CUSTOMER.contact_person", map[string]any{"mode": "BOTH"})
	st, _ := call("GET", "/v1/tdl/sync/start?trigger=E2E", key, nil, hdr...)
	run = str(st.m(t), "run_id")
	if num(st.m(t), "ledger_from") != 0 {
		t.Errorf("the add-on is not sent back to read every customer: %v", st.m(t)["ledger_from"])
	}
	send("600001")
	if p := party(); str(p, "contact_person") != "Asha" || str(p, "email") != "" {
		t.Errorf("contact %q email %q", str(p, "contact_person"), str(p, "email"))
	}
	ok(t, tn.admin(), "PUT", "/v1/tally/fields/std.CUSTOMER.contact_person", map[string]any{"mode": "TO_TALLY"})
	// The company's own field: switched on here, read through the fields file.
	ok(t, tn.admin(), "POST", "/v1/tally/fields", map[string]any{"entity": "CUSTOMER", "tally_name": "Beat Name"})
	var page struct {
		Fields []map[string]any `json:"fields"`
	}
	ok(t, tn.admin(), "GET", "/v1/tally/fields", nil).decode(t, &page)
	id := str(findBy(page.Fields, "tally_name", "Beat Name"), "id")
	tn.admin().must(t, []int{409}, "GET", "/v1/tally/fields/addon-file", nil)
	ok(t, tn.admin(), "PUT", "/v1/tally/fields/std.CUSTOMER.email", map[string]any{"mode": "OFF"})
	ok(t, tn.admin(), "PUT", "/v1/tally/fields/"+id, map[string]any{"mode": "FROM_TALLY", "target": "email"})
	if f := string(ok(t, tn.admin(), "GET", "/v1/tally/fields/addon-file", nil).Body); !strings.Contains(f, "$BeatName:Ledger") || !strings.Contains(f, "c_"+id) {
		t.Errorf("fields file: %s", f)
	}
	st, _ = call("GET", "/v1/tdl/sync/start?trigger=E2E", key, nil, hdr...)
	run = str(st.m(t), "run_id")
	r, err := call("POST", "/v1/tdl/sync/runs/"+run+"/inbound", key, map[string]any{"kind": "LEDGER", "guid": "ADDON-F-" + w.Run, "alter_id": "600002",
		"name": name, "parent": "Sundry Debtors", "c_" + id: "beat@example.com", "c_nonsense": "x"}, hdr...)
	if err != nil || r.Status != 200 || str(party(), "email") != "beat@example.com" {
		t.Errorf("custom field through the add-on: %v %s %v", err, r, party())
	}
	ok(t, tn.admin(), "PUT", "/v1/tally/fields/"+id, map[string]any{"mode": "OFF"})
	ok(t, tn.admin(), "PUT", "/v1/tally/fields/std.CUSTOMER.email", map[string]any{"mode": "TO_TALLY"})

	// Invoices need a newer add-on.
	tn.admin().must(t, []int{422, 400}, "PUT", "/v1/invoicing", map[string]any{"place": "ORDERBEAT"})
	newer := []string{"X-Workspace-Code", tn.Workspace, "X-OrderBeat-TDL-Version", "13.31.0"}
	_, _ = call("GET", "/v1/tdl/sync/start?check_only=1", key, nil, newer...)
	ok(t, tn.admin(), "PUT", "/v1/invoicing", map[string]any{"place": "ORDERBEAT"})
	t.Cleanup(func() { ok(t, tn.admin(), "PUT", "/v1/invoicing", map[string]any{"place": "TALLY"}) })
	order := str(placeOrder(t, tn.Users["FIELD_REP"], str(party(), "id"), []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}, map[string]any{"rep_lat": nil, "rep_lng": nil}), "voucher_id")
	inv := tn.admin().must(t, []int{201}, "POST", "/v1/vouchers/"+order+"/invoice", nil).m(t)
	txn := func(id string) string {
		return str(ok(t, tn.admin(), "GET", "/v1/vouchers/"+id, nil).m(t), "app_sync_txn_id")
	}
	if r, err := call("POST", "/v1/sync/outbox/"+txn(order)+"/ack", key, map[string]any{"company_id": tn.CompanyID, "status": "SYNCED", "remote_id": "x", "alter_id": 1}, "X-Company-ID", tn.CompanyID); err != nil || r.Status != 200 {
		t.Fatalf("ack: %v %s", err, r)
	}
	invTxn := txn(str(inv, "invoice_id"))
	listed := func(hdr []string) bool {
		st, _ := call("GET", "/v1/tdl/sync/start?trigger=E2E", key, nil, hdr...)
		run = str(st.m(t), "run_id")
		l, _ := call("GET", "/v1/tdl/sync/runs/"+run+"/vouchers", key, nil, hdr...)
		return strings.Contains(string(l.Body), invTxn)
	}
	if listed(hdr) || !listed(newer) {
		t.Errorf("invoice given to the old add-on, or kept from the new one")
	}
	_, _ = call("POST", "/v1/tdl/sync/runs/"+run+"/finish", key, map[string]any{"alter_id": "600001"}, newer...)
	_, _ = call("POST", "/v1/sync/outbox/"+invTxn+"/ack", key, map[string]any{"company_id": tn.CompanyID, "status": "SYNCED", "remote_id": "y", "alter_id": 1}, "X-Company-ID", tn.CompanyID)

	// Order fields: read through the fields file; the add-on cannot write them.
	putFields := func(want int, f ...map[string]any) []map[string]any {
		t.Helper()
		return listOf(tn.admin().must(t, []int{want}, "PUT", "/v1/order-fields", map[string]any{"fields": f}).m(t)["fields"])
	}
	t.Cleanup(func() { putFields(200) })
	putFields(400, map[string]any{"label": "Truck", "kind": "TEXT", "tally_name": "Truck No", "tally_mode": "BOTH"})
	truck := str(putFields(200, map[string]any{"label": "Truck", "kind": "TEXT", "tally_name": "Truck No", "tally_mode": "FROM_TALLY"})[0], "id")
	if f := string(ok(t, tn.admin(), "GET", "/v1/tally/fields/addon-file", nil).Body); !strings.Contains(f, "[#Collection: OBTallyOrders]") || !strings.Contains(f, `"o_`+truck+`=" + $$String:$TruckNo`) {
		t.Errorf("fields file: %s", f)
	}
	no := "ADF" + w.Run
	st, _ = call("GET", "/v1/tdl/sync/start?trigger=E2E", key, nil, newer...)
	run = str(st.m(t), "run_id")
	r, err = call("POST", "/v1/tdl/sync/runs/"+run+"/inbound", key, map[string]any{"kind": "VOUCHER", "guid": "ADDON-SO-" + w.Run, "alter_id": "600003",
		"voucher_type": "Sales Order", "voucher_number": no, "net_amount": "100", "date": "20260401", "party_name": name, "extras": "o_" + truck + "=KA09 T 1|~|o_nonsense=x|~|"}, newer...)
	if err != nil || r.Status != 200 || str(r.m(t), "ok") != "Yes" {
		t.Fatalf("order from the add-on: %v %s", err, r)
	}
	v := findBy(items(t, ok(t, tn.admin(), "GET", "/v1/vouchers?q="+no, nil)), "voucher_number", no)
	if v == nil {
		t.Fatal("order from the add-on missing")
	}
	if got := vFields(t, tn.admin(), str(v, "id")); got != "Truck=KA09 T 1;" {
		t.Errorf("order field from the add-on: %q", got)
	}
}

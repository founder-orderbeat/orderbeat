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
	next      int64
	imports   []string
}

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
	case strings.Contains(body, "OrderBeatDeltaLedgers") && f.tallyOnly != "":
		fmt.Fprintf(w, `<ENVELOPE><BODY><DATA><COLLECTION><LEDGER><GUID>fake-ledger-1</GUID><ALTERID>90001</ALTERID><NAME>%s</NAME><PARENT>Sundry Debtors</PARENT><LEDGERPHONE>9800000001</LEDGERPHONE><CREDITLIMIT>50000</CREDITLIMIT><CLOSINGBALANCE>1250</CLOSINGBALANCE></LEDGER></COLLECTION></DATA></BODY></ENVELOPE>`, xmlEsc(f.tallyOnly))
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
	if r := agentDo("POST", "/v1/sync/outbox/"+txn+"/ack", map[string]any{"company_id": tn.CompanyID, "status": "SYNCED", "remote_id": "T-ORDER-1", "alter_id": 101}); r.Status != 200 {
		t.Fatalf("ack: %s", r)
	}
	if _, s := voucherState(t, admin, vid); s != "SYNCED" {
		t.Errorf("order not SYNCED after the connector's ack: %s", s)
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

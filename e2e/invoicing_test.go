//go:build e2e

package e2e

import (
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// Invoices made in OrderBeat, from the setting to the voucher in Tally.
func TestInvoicesMadeInOrderBeat(t *testing.T) {
	tn := w.A
	admin, rep, acc := tn.admin(), tn.Users["FIELD_REP"], tn.Users["ACCOUNTANT"]
	party := mustField(ok(t, admin, "POST", "/v1/parties", map[string]any{"party_code": "E2E-INV-" + w.Run, "name": "E2E Invoice Store " + w.Run,
		"city_name": "Pune", "area_name": "Warje", "state_code": "29", "credit_limit": 10000000}), "id")
	order := func(lines ...map[string]any) string {
		return str(placeOrder(t, rep, party, lines, map[string]any{"rep_lat": nil, "rep_lng": nil}), "voucher_id")
	}
	bill := func(who *user, want int, id string, body map[string]any) map[string]any {
		t.Helper()
		return who.must(t, []int{want}, "POST", "/v1/vouchers/"+id+"/invoice", body).m(t)
	}
	detail := func(id string) map[string]any { return ok(t, admin, "GET", "/v1/vouchers/"+id, nil).m(t) }

	// By default Tally makes them.
	first := order(map[string]any{"sku": tn.ItemSKU, "boxes": 3})
	bill(admin, 409, first, nil)
	for _, p := range []map[string]any{{"place": "BOTH"}, {"prefix": "TOOLONG"}, {"prefix": "SO"}, {"tally_type": " "}} {
		admin.must(t, []int{400}, "PUT", "/v1/invoicing", p)
	}
	ok(t, admin, "PUT", "/v1/invoicing", map[string]any{"place": "ORDERBEAT"})
	t.Cleanup(func() { ok(t, admin, "PUT", "/v1/invoicing", map[string]any{"place": "TALLY", "direct": false}) })

	// Salespeople only when allowed.
	bill(rep, 403, first, nil)
	rep.must(t, []int{409}, "POST", "/v1/invoices", map[string]any{"party_id": party, "lines": []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}})

	sales := func() (sum float64) {
		for _, day := range items(t, ok(t, admin, "GET", "/v1/analytics/timeseries?days=7", nil)) {
			sum += num(day, "sales")
		}
		return sum
	}
	before := sales()
	if before <= 0 {
		t.Fatal("no sales to compare")
	}

	// One third first; the same request again gives the same invoice.
	l := detail(first)["lines"].([]any)[0].(map[string]any)
	qty := num(l, "qty")
	part := map[string]any{"request_id": "e2e-1", "lines": []map[string]any{{"line_no": 1, "qty": qty / 3}}}
	i1 := bill(admin, 201, first, part)
	if again := bill(admin, 201, first, part); str(again, "invoice_id") != str(i1, "invoice_id") {
		t.Errorf("a repeated request made a second invoice: %v", again)
	}
	if !strings.HasPrefix(str(i1, "invoice_number"), "OB/") || len(str(i1, "invoice_number")) > 16 {
		t.Errorf("invoice number %v", i1)
	}
	if d := detail(first); str(d, "billing") != "PART" {
		t.Errorf("billing %v", d["billing"])
	}
	bill(admin, 409, first, map[string]any{"lines": []map[string]any{{"line_no": 1, "qty": qty}}}) // more than is left
	admin.must(t, []int{400, 409}, "POST", "/v1/vouchers/"+first+"/cancel", map[string]any{"reason": "x"})

	// Several people bill the rest at once: only one can.
	var wg sync.WaitGroup
	var mu sync.Mutex
	made := []map[string]any{}
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := call("POST", "/v1/vouchers/"+first+"/invoice", acc.Token, map[string]any{})
			mu.Lock()
			defer mu.Unlock()
			if err == nil && r.Status == 201 {
				m := map[string]any{}
				_ = jsonUnmarshal(r.Body, &m)
				made = append(made, m)
			}
		}()
	}
	wg.Wait()
	if len(made) != 1 {
		t.Fatalf("%d invoices for the rest of one order", len(made))
	}
	d := detail(first)
	if total := num(i1, "net_amount") + num(made[0], "net_amount"); !near(total, num(d, "net_amount")) || str(d, "billing") != "BILLED" {
		t.Errorf("invoices add up to %v, order %v, billing %v", total, d["net_amount"], d["billing"])
	}
	if after := sales(); !near(before, after) {
		t.Errorf("billing an order changed sales from %v to %v", before, after)
	}

	// Cancelling frees the goods but not the number.
	rep.must(t, []int{403}, "POST", "/v1/invoices/"+str(made[0], "invoice_id")+"/cancel", map[string]any{"reason": "x"})
	acc.must(t, []int{400}, "POST", "/v1/invoices/"+str(made[0], "invoice_id")+"/cancel", map[string]any{})
	ok(t, acc, "POST", "/v1/invoices/"+str(made[0], "invoice_id")+"/cancel", map[string]any{"reason": "wrong price"})
	i3 := bill(acc, 201, first, map[string]any{})
	if str(i3, "invoice_number") <= str(made[0], "invoice_number") {
		t.Errorf("number reused: %v after %v", i3, made[0])
	}

	// A credit note takes part of it back; the invoice can then not be cancelled.
	note := map[string]any{"request_id": "cn-1", "reason": "damaged", "lines": []map[string]any{{"line_no": 1, "qty": 1}}}
	noteURL := "/v1/invoices/" + str(i1, "invoice_id") + "/credit-note"
	rep.must(t, []int{403}, "POST", noteURL, note)
	acc.must(t, []int{400}, "POST", noteURL, map[string]any{})
	acc.must(t, []int{409}, "POST", noteURL, map[string]any{"reason": "x", "lines": []map[string]any{{"line_no": 1, "qty": qty}}})
	acc.must(t, []int{404}, "POST", "/v1/invoices/"+first+"/credit-note", note)
	beforeNote := sales()
	cn := acc.must(t, []int{201}, "POST", noteURL, note).m(t)
	if got := sales(); !near(got, beforeNote-num(cn, "net_amount")) {
		t.Errorf("a credit note of %v took sales from %v to %v", cn["net_amount"], beforeNote, got)
	}
	if again := acc.must(t, []int{201}, "POST", noteURL, note).m(t); str(again, "credit_note_id") != str(cn, "credit_note_id") {
		t.Errorf("a repeated request made a second credit note")
	}
	if !strings.HasPrefix(str(cn, "credit_note_number"), "CN/") || num(cn, "net_amount") <= 0 {
		t.Errorf("credit note %v", cn)
	}
	acc.must(t, []int{409}, "POST", "/v1/invoices/"+str(i1, "invoice_id")+"/cancel", map[string]any{"reason": "x"})

	// Closing: the rest will never be billed.
	second := order(map[string]any{"sku": tn.Item2SKU, "quantities": []map[string]any{{"unit": "Case", "qty": 1}, {"unit": "Pcs", "qty": 5}}})
	bill(acc, 201, second, map[string]any{"lines": []map[string]any{{"line_no": 1, "qty": 7}}, "close_rest": true})
	if d := detail(second); str(d, "billing") != "BILLED" {
		t.Errorf("closed order: %v", d["billing"])
	}
	bill(acc, 409, second, map[string]any{})

	// A salesperson bills on the spot, their own orders only.
	ok(t, admin, "PUT", "/v1/invoicing", map[string]any{"direct": true})
	now := rep.must(t, []int{200, 201}, "POST", "/v1/invoices", map[string]any{"party_id": party, "lines": []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}}).m(t)
	if str(now, "invoice_number") == "" {
		t.Fatalf("not billed on the spot: %v", now)
	}
	third := order(map[string]any{"sku": tn.ItemSKU, "boxes": 1})
	bill(tn.Rep2, 403, third, map[string]any{})
	// Over the credit limit it waits as an order.
	poor := mustField(ok(t, admin, "POST", "/v1/parties", map[string]any{"party_code": "E2E-POOR-" + w.Run, "name": "E2E Poor Store " + w.Run,
		"city_name": "Pune", "area_name": "Warje", "state_code": "29", "credit_limit": 10}), "id")
	held := rep.must(t, []int{200, 201, 202}, "POST", "/v1/invoices", map[string]any{"party_id": poor, "lines": []map[string]any{{"sku": tn.ItemSKU, "boxes": 1}}}).m(t)
	if str(held, "invoice_number") != "" || str(held, "workflow_state") != "PENDING_APPROVAL" {
		t.Errorf("over the limit: %v", held)
	}

	bin := os.Getenv("E2E_AGENT_BIN")
	if bin == "" {
		t.Skip("E2E_AGENT_BIN not set; run ./scripts/e2e.sh to include the real connector")
	}
	ft := &fakeTally{company: "E2E A Distributors " + w.Run, guid: "E2E-GUID-" + w.Run}
	tally := httptest.NewServer(ft)
	defer tally.Close()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = append(os.Environ(), "AGENT_DEV=1", "TALLY_HTTP_URL="+tally.URL, "CLOUD_API_URL="+apiURL, "COMPANY_ID="+tn.CompanyID,
		"AGENT_LAN_TOKEN="+agentKey(t, tn), "TALLY_COMPANY_NAME="+ft.company, "TALLY_COMPANY_GUID="+ft.guid, "TDL_INSTALL_DIR="+t.TempDir())
	if logf, _ := os.Create(envOr("E2E_REPORT_DIR", "../.verify") + "/agent-lan-invoices.log"); logf != nil {
		defer logf.Close()
		cmd.Stdout, cmd.Stderr = logf, logf
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{str(i1, "invoice_id"), str(i3, "invoice_id"), str(now, "invoice_id"), str(cn, "credit_note_id")} {
		eventually(t, 120*time.Second, "invoice in Tally", func() string {
			if _, s := voucherState(t, admin, id); s != "SYNCED" {
				return "sync_status " + s
			}
			return ""
		})
	}
	orderNo := "<ORDERNO>" + str(d, "voucher_number") + "<"
	ft.mu.Lock()
	defer ft.mu.Unlock()
	orderAt, billAt := -1, -1
	for i, x := range ft.imports {
		switch {
		case strings.Contains(x, "<VOUCHERNUMBER>"+str(d, "voucher_number")+"<"):
			orderAt = i
		case strings.Contains(x, "<VOUCHERNUMBER>"+str(i1, "invoice_number")+"<"):
			billAt = i
			if !strings.Contains(x, `VCHTYPE="OrderBeat Sales"`) || !strings.Contains(x, orderNo) {
				t.Errorf("invoice sent to Tally:\n%s", x)
			}
		case strings.Contains(x, "<VOUCHERNUMBER>"+str(made[0], "invoice_number")+"<"):
			t.Error("a cancelled invoice went to Tally")
		case strings.Contains(x, "<VOUCHERNUMBER>"+str(now, "voucher_number")+"<"):
			t.Error("an order billed on the spot went to Tally as well as its invoice")
		}
	}
	if orderAt < 0 || billAt < orderAt {
		t.Errorf("the invoice must follow its order (order %d, invoice %d)", orderAt, billAt)
	}
}

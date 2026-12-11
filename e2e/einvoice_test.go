//go:build e2e

package e2e

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// fakeGST stands in for the GST provider.
type fakeGST struct {
	mu     sync.Mutex
	last   map[string]any
	header http.Header
	refuse bool
}

func (f *fakeGST) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.last, f.header = map[string]any{}, r.Header.Clone()
	_ = json.NewDecoder(r.Body).Decode(&f.last)
	if r.Header.Get("x-cleartax-auth-token") != "e2e-token" {
		w.WriteHeader(401)
		return
	}
	if f.refuse {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"Success":"N","ErrorDetails":[{"error_code":"3038","error_message":"Pincode does not exist","error_source":"GOVT"}]}`))
		return
	}
	irn := strings.Repeat("a1", 32)
	switch {
	case strings.HasSuffix(r.URL.Path, "/Invoice/"):
		_, _ = w.Write([]byte(`{"Success":"Y","AckNo":112010036563310123,"AckDt":"2026-12-11 10:00:00","Irn":"` + irn + `","SignedQRCode":"` + strings.Repeat("eyJ.", 250) + `","Status":"ACT"}`))
	case strings.HasSuffix(r.URL.Path, "/Cancel"):
		_, _ = w.Write([]byte(`{"Success":"Y","Irn":"` + irn + `","CancelDate":"2026-12-11 10:30:00"}`))
	case strings.HasSuffix(r.URL.Path, "/einvewb/ewaybill"):
		_, _ = w.Write([]byte(`{"Success":"Y","EwbNo":321009218808,"EwbDt":"2026-12-11 10:05:00","EwbValidTill":"2026-12-13 23:59:00"}`))
	default:
		w.WriteHeader(404)
	}
}

func TestEinvoice(t *testing.T) {
	gst := &fakeGST{}
	l, err := net.Listen("tcp", "127.0.0.1:18299") // EINVOICE_API_URL in scripts/e2e.sh
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: gst}
	go func() { _ = srv.Serve(l) }()
	defer srv.Close()

	tn := w.A
	admin, acc := tn.admin(), tn.Users["ACCOUNTANT"]
	ok(t, admin, "PUT", "/v1/invoicing", map[string]any{"place": "ORDERBEAT"})
	t.Cleanup(func() {
		ok(t, admin, "PUT", "/v1/einvoice/settings", map[string]any{"mode": "OFF"})
		ok(t, admin, "PUT", "/v1/invoicing", map[string]any{"place": "TALLY"})
	})
	pol := ok(t, admin, "GET", "/v1/admin/policies", nil).m(t)
	pol["company_gstin"], pol["state_code"] = "29AAAAA0000A1Z5", "29"
	ok(t, admin, "PUT", "/v1/admin/policies", pol)
	item := findBy(items(t, ok(t, admin, "GET", "/v1/items?limit=200", nil)), "sku", tn.ItemSKU)
	ok(t, admin, "PATCH", "/v1/items/"+str(item, "id"), map[string]any{"hsn_code": "090240"})
	invoice := func(p map[string]any) string {
		t.Helper()
		party := mustField(ok(t, admin, "POST", "/v1/parties", p), "id")
		o := placeOrder(t, tn.Users["FIELD_REP"], party, []map[string]any{{"sku": tn.ItemSKU, "boxes": 2}}, map[string]any{"rep_lat": nil, "rep_lng": nil})
		return str(admin.must(t, []int{201}, "POST", "/v1/vouchers/"+str(o, "voucher_id")+"/invoice", nil).m(t), "invoice_id")
	}
	base := func(code string) map[string]any {
		return map[string]any{"party_code": code + w.Run, "name": "E2E " + code + " " + w.Run, "city_name": "Mysuru", "area_name": "Fort", "state_code": "29", "credit_limit": 10000000}
	}
	reg := base("GST")
	for k, v := range map[string]any{"gstin": "29BBBBB1111B1Z5", "address_line1": "12 Market Road", "pincode": "570001"} {
		reg[k] = v
	}
	id, unregistered := invoice(reg), invoice(base("NOGST"))

	// Connecting.
	acc.must(t, []int{409}, "POST", "/v1/invoices/"+id+"/irn", nil)
	set := map[string]any{"mode": "TEST", "seller_address": "1 Main Road", "seller_place": "Bengaluru", "seller_pincode": "560001"}
	admin.must(t, []int{400}, "PUT", "/v1/einvoice/settings", set) // no token
	set["token"] = "wrong"
	ok(t, admin, "PUT", "/v1/einvoice/settings", set)
	acc.must(t, []int{502}, "POST", "/v1/invoices/"+id+"/irn", nil)
	if r := string(ok(t, admin, "PUT", "/v1/einvoice/settings", map[string]any{"token": "e2e-token"}).Body); strings.Contains(r, "e2e-token") || !strings.Contains(r, `"has_token":true`) {
		t.Errorf("settings: %s", r)
	}

	// Refusals are passed on in words.
	if r := acc.must(t, []int{422}, "POST", "/v1/invoices/"+unregistered+"/irn", nil); !strings.Contains(string(r.Body), "no GSTIN") {
		t.Errorf("%s", r.Body)
	}
	r := acc.do(t, "POST", "/v1/invoices/"+id+"/irn", nil)
	if r.Status != 201 {
		t.Fatalf("%s", r)
	}
	gst.mu.Lock()
	doc, _ := json.Marshal(gst.last)
	if gst.header.Get("gstin") != "29AAAAA0000A1Z5" {
		t.Errorf("gstin header %q", gst.header.Get("gstin"))
	}
	for _, want := range []string{`"Version":"1.1"`, `"Typ":"INV"`, `"Pin":570001`, `"Pin":560001`, `"Pos":"29"`, `"SupTyp":"B2B"`} {
		if !strings.Contains(string(doc), want) {
			t.Errorf("file has no %s: %s", want, doc)
		}
	}
	val := gst.last["ValDtls"].(map[string]any)
	it := gst.last["ItemList"].([]any)[0].(map[string]any)
	gst.mu.Unlock()
	if !near(num(val, "AssVal")+num(val, "CgstVal")+num(val, "SgstVal")+num(val, "IgstVal")+num(val, "RndOffAmt"), num(val, "TotInvVal")) ||
		!near(num(it, "TotAmt")-num(it, "Discount"), num(it, "AssAmt")) {
		t.Errorf("amounts do not add up: %s", doc)
	}
	e, _ := ok(t, acc, "GET", "/v1/vouchers/"+id, nil).m(t)["einvoice"].(map[string]any)
	if len(str(e, "irn")) != 64 || str(e, "ack_no") != "112010036563310123" || e["test"] != true || num(e, "qr_size") < 100 || str(e, "qr_bits") == "" {
		t.Errorf("shown: %v", e)
	}
	acc.must(t, []int{409}, "POST", "/v1/invoices/"+id+"/irn", nil)
	tn.Users["FIELD_REP"].must(t, []int{403}, "POST", "/v1/invoices/"+id+"/irn", nil)
	w.B.admin().must(t, []int{404}, "POST", "/v1/invoices/"+id+"/irn", nil)
	w.B.admin().must(t, []int{404}, "GET", "/v1/invoices/"+id+"/einvoice-file", nil)
	if f := string(ok(t, acc, "GET", "/v1/invoices/"+id+"/einvoice-file", nil).Body); !strings.HasPrefix(f, "[{") || !strings.Contains(f, "29BBBBB1111B1Z5") {
		t.Errorf("file: %s", f)
	}

	// E-way bill, then taking it all back.
	ewb := "/v1/invoices/" + id + "/eway-bill"
	acc.must(t, []int{400}, "POST", ewb, map[string]any{"distance": 100})
	b := acc.must(t, []int{201}, "POST", ewb, map[string]any{"distance": 100, "vehicle": "ka 01 ab 1234"}).m(t)
	if str(b, "ewb_no") != "321009218808" {
		t.Errorf("e-way bill: %v", b)
	}
	gst.mu.Lock()
	if gst.last["VehNo"] != "KA01AB1234" || gst.last["TransMode"] != "1" {
		t.Errorf("e-way bill sent: %v", gst.last)
	}
	gst.mu.Unlock()
	acc.must(t, []int{409}, "POST", ewb, map[string]any{"vehicle": "KA01AB1234"})
	cancel := "/v1/invoices/" + id + "/irn-cancel"
	acc.must(t, []int{409}, "POST", cancel, map[string]any{"reason": "2"}) // its e-way bill stands
	acc.must(t, []int{200}, "POST", cancel, map[string]any{"reason": "2", "ewb_cancelled": true})
	acc.must(t, []int{404}, "POST", cancel, map[string]any{"reason": "2"})

	// The real thing: needs its own token, gives way to nothing, and holds the invoice.
	admin.must(t, []int{400}, "PUT", "/v1/einvoice/settings", map[string]any{"mode": "LIVE"})
	ok(t, admin, "PUT", "/v1/einvoice/settings", map[string]any{"mode": "LIVE", "token": "e2e-token"})
	gst.mu.Lock()
	gst.refuse = true
	gst.mu.Unlock()
	if r := acc.must(t, []int{422}, "POST", "/v1/invoices/"+id+"/irn", nil); !strings.Contains(string(r.Body), "Pincode does not exist (3038)") {
		t.Errorf("%s", r.Body)
	}
	gst.mu.Lock()
	gst.refuse = false
	gst.mu.Unlock()
	acc.must(t, []int{201}, "POST", "/v1/invoices/"+id+"/irn", nil)
	admin.must(t, []int{409}, "POST", "/v1/invoices/"+id+"/cancel", map[string]any{"reason": "x"})

	// A credit note names the invoice it takes back.
	cn := str(admin.must(t, []int{201}, "POST", "/v1/invoices/"+id+"/credit-note", map[string]any{"reason": "x", "lines": []map[string]any{{"line_no": 1, "qty": 1}}}).m(t), "credit_note_id")
	acc.must(t, []int{201}, "POST", "/v1/invoices/"+cn+"/irn", nil)
	gst.mu.Lock()
	doc, _ = json.Marshal(gst.last)
	gst.mu.Unlock()
	if !strings.Contains(string(doc), `"Typ":"CRN"`) || !strings.Contains(string(doc), `"PrecDocDtls":[{"InvDt"`) {
		t.Errorf("credit note file: %s", doc)
	}
	acc.must(t, []int{409}, "POST", "/v1/invoices/"+cn+"/eway-bill", map[string]any{"vehicle": "KA01AB1234"})
}

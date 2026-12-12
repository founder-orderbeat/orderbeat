package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// As Tally exports custom fields, with the &#4; it puts in "Not Applicable".
const fieldsXML = `<ENVELOPE><BODY><DATA><COLLECTION>
<STOCKITEM NAME="Tea"><GUID>g1</GUID><ALTERID> 12</ALTERID><NAME>Tea</NAME><DESCRIPTION>Assam leaf</DESCRIPTION><CATEGORY>&#4; Not Applicable</CATEGORY>
 <MRPDETAILS.LIST><FROMDATE>20240401</FROMDATE><MRPRATEDETAILS.LIST><STATENAME>Any</STATENAME><MRPRATE>120.00/Pcs</MRPRATE></MRPRATEDETAILS.LIST></MRPDETAILS.LIST>
 <UDF:PRINTEDPRICE.LIST DESC="` + "`Printed Price`" + `" ISLIST="YES" TYPE="Amount" INDEX="7001"><UDF:PRINTEDPRICE DESC="` + "`Printed Price`" + `">125.00</UDF:PRINTEDPRICE></UDF:PRINTEDPRICE.LIST>
 <UDF:CATEGORY.LIST DESC="` + "`Category`" + `" ISLIST="YES" TYPE="String" INDEX="7002"><UDF:CATEGORY>House</UDF:CATEGORY></UDF:CATEGORY.LIST>
</STOCKITEM>
<STOCKITEM NAME="Coffee"><GUID>g2</GUID><ALTERID>13</ALTERID><NAME>Coffee</NAME></STOCKITEM>
</COLLECTION></DATA></BODY></ENVELOPE>`

func TestExtraValues(t *testing.T) {
	items, err := ParseTallyItemExportResponse(cleanTallyXML([]byte(fieldsXML)))
	if err != nil || len(items) != 2 {
		t.Fatalf("%v %d", err, len(items))
	}
	cfg := []tallyFieldCfg{
		{ID: "mrp", Entity: "ITEM", Fetch: "MRPDETAILS", Tag: "MRPRATE"},
		{ID: "brand", Entity: "ITEM", Fetch: "CATEGORY", Tag: "CATEGORY"},
		{ID: "pp", Entity: "ITEM", Custom: true, Fetch: "Printed Price", Tag: "Printed Price"},
		{ID: "cat", Entity: "ITEM", Custom: true, Fetch: "Category", Tag: "Category"},
		{ID: "other", Entity: "CUSTOMER", Custom: true, Fetch: "Printed Price", Tag: "Printed Price"},
	}
	got := extraValues(cfg, "ITEM", items[0].Rest)
	want := map[string]any{"mrp": "120.00/Pcs", "brand": "Not Applicable", "pp": "125.00", "cat": "House"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	if x := extraValues(cfg, "ITEM", items[1].Rest); len(x) != 0 {
		t.Errorf("blank fields must be left out: %v", x)
	}
}

func TestExtraFetch(t *testing.T) {
	got := extraFetch([]tallyFieldCfg{{Entity: "ITEM", Fetch: "Printed Price"}, {Entity: "ITEM", Fetch: ""}, {Entity: "ITEM", Fetch: "</FETCH>"},
		{Entity: "CUSTOMER", Fetch: "EMAIL"}}, "ITEM")
	if got != ",PRINTEDPRICE,FETCH" {
		t.Errorf("got %q", got)
	}
	if x := BuildExportStockItemDeltaXML(5, "A & B", ",MRPDETAILS"); !strings.Contains(x, "CONVERSION,MRPDETAILS</FETCH>") || !strings.Contains(x, "$AlterID > 5") || !strings.Contains(x, "A &amp; B") {
		t.Error(x)
	}
	if x := BuildExportLedgerDeltaXML(7, "X", ",EMAIL"); !strings.Contains(x, "CLOSINGBALANCE,EMAIL</FETCH>") || !strings.Contains(x, "$AlterID > 7") {
		t.Error(x)
	}
}

func TestParseDiscovered(t *testing.T) {
	f, err := ParseDiscovered(cleanTallyXML([]byte(fieldsXML)), "ITEM")
	if err != nil || len(f) != 3 {
		t.Fatalf("%v %+v", err, f)
	}
	// Tally's own: Category says nothing; MRP holds several values; GUID and Name are read anyway.
	if f[2].Name != "DESCRIPTION" || !f[2].Standard || f[2].Samples[0] != "Assam leaf" {
		t.Errorf("%+v", f[2])
	}
	if f[0].Name != "Printed Price" || f[0].UDFIndex != 7001 || f[0].UDFType != "Amount" || f[0].Samples[0] != "125.00" {
		t.Errorf("%+v", f[0])
	}
}

func TestUDFXML(t *testing.T) {
	m := OutboxMaster{Kind: "STOCK_ITEM", Action: "Alter", TallyName: "Tea", Name: "Tea", Fields: []OutboxField{
		{TallyName: "Printed Price", UDFType: "Amount", UDFIndex: 7001, Value: "<130>"},
		{TallyName: "Blank", UDFIndex: 7002}, {TallyName: "NoIndex", Value: "x"}}}
	x := BuildStockItemMasterXML(m, "X")
	if !strings.Contains(x, `<UDF:PRINTEDPRICE.LIST DESC="`+"`Printed Price`"+`" ISLIST="YES" TYPE="Amount" INDEX="7001">`) || !strings.Contains(x, "&lt;130&gt;") {
		t.Error(x)
	}
	if strings.Contains(x, "BLANK") || strings.Contains(x, "NOINDEX") {
		t.Error("blank values and unknown fields must not be sent")
	}
}

func TestCleanTallyXML(t *testing.T) {
	if got := string(cleanTallyXML([]byte("a&#4;b&#x04;c\x04d&#65;&#10;&amp;₹"))); got != "abcd&#65;&#10;&amp;₹" {
		t.Errorf("%q", got)
	}
}

// A full re-read goes oldest first in batches, and stops at the first failure.
func TestPostMasterBatches(t *testing.T) {
	var sizes []int
	var first float64
	fail := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Items []map[string]any `json:"items"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if len(sizes) == 0 {
			first = in.Items[0]["tally_alter_id"].(float64)
		}
		sizes = append(sizes, len(in.Items))
		if fail {
			w.WriteHeader(500)
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	cfg := Config{CloudBaseURL: srv.URL, HTTPClient: srv.Client()}
	batch := func() (b []map[string]any) {
		for i := 250; i > 0; i-- {
			b = append(b, map[string]any{"tally_alter_id": int64(i)})
		}
		return
	}
	if ok, stop := postMasterBatches(cfg, batch()); !ok || stop || len(sizes) != 3 || sizes[2] != 50 || first != 1 {
		t.Errorf("ok %v stop %v sizes %v first %v", ok, stop, sizes, first)
	}
	sizes, fail = nil, true
	if ok, stop := postMasterBatches(cfg, batch()); ok || stop || len(sizes) != 1 {
		t.Errorf("failure: ok %v stop %v sizes %v", ok, stop, sizes)
	}
}

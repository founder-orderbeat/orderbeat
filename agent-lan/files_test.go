package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
)

const exportedFile = `<?xml version="1.0" encoding="UTF-16"?><ENVELOPE><BODY><IMPORTDATA><REQUESTDESC><STATICVARIABLES><SVCURRENTCOMPANY>Acme</SVCURRENTCOMPANY></STATICVARIABLES></REQUESTDESC><REQUESTDATA>
<TALLYMESSAGE xmlns:UDF="TallyUDF"><GROUP NAME="Pune Shops"><PARENT>Sundry Debtors</PARENT></GROUP></TALLYMESSAGE>
<TALLYMESSAGE><VOUCHERTYPE NAME="GST Sales"><PARENT>Sales</PARENT></VOUCHERTYPE></TALLYMESSAGE>
<TALLYMESSAGE><LEDGER NAME="Rao &amp; Sons"><GUID>g1</GUID><ALTERID> 5</ALTERID><PARENT>Pune Shops</PARENT></LEDGER></TALLYMESSAGE>
<TALLYMESSAGE><LEDGER NAME="Rent"><GUID>g2</GUID><ALTERID> 6</ALTERID><PARENT>Indirect Expenses</PARENT></LEDGER></TALLYMESSAGE>
<TALLYMESSAGE><STOCKITEM NAME="Tea"><GUID>g3</GUID><ALTERID>7</ALTERID><PARENT>Drinks&#4;</PARENT><BASEUNITS>Pcs</BASEUNITS></STOCKITEM></TALLYMESSAGE>
<TALLYMESSAGE><VOUCHER REMOTEID="r1"><GUID>g4</GUID><ALTERID>8</ALTERID><VOUCHERNUMBER>S/1</VOUCHERNUMBER><VOUCHERTYPENAME>GST Sales</VOUCHERTYPENAME><PARTYLEDGERNAME>Rao &amp; Sons</PARTYLEDGERNAME></VOUCHER></TALLYMESSAGE>
</REQUESTDATA></IMPORTDATA></BODY></ENVELOPE>`

func TestFileExchange(t *testing.T) {
	var mu sync.Mutex
	pulled := map[string][]map[string]any{}
	acked := []string{}
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/sync/pull"):
			var in struct {
				Items []map[string]any `json:"items"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			for _, x := range in.Items {
				k := x["stream_name"].(string)
				pulled[k] = append(pulled[k], x)
			}
		case strings.HasSuffix(r.URL.Path, "/ack"):
			acked = append(acked, r.URL.Path)
		case strings.HasSuffix(r.URL.Path, "/outbox/pending") && len(acked) == 0:
			_, _ = w.Write([]byte(`{"items":[{"app_sync_txn_id":"txn-1","voucher_type":"SALES_ORDER","voucher_number":"SO/1","voucher_date":"2026-12-01","party_name":"Rao","net_amount":10}]}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer cloud.Close()
	cfg := Config{CloudBaseURL: cloud.URL, CompanyID: "c", AgentToken: "t", CompanyName: "Acme", CompanyGUID: "g", HTTPClient: &http.Client{Timeout: 5 * time.Second}}
	dir := t.TempDir()

	utf := []byte{0xFF, 0xFE}
	for _, c := range utf16.Encode([]rune(exportedFile)) {
		utf = append(utf, byte(c), byte(c>>8))
	}
	in := filepath.Join(dir, "in.xml")
	if err := os.WriteFile(in, utf, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := importFile(cfg, in); err != nil {
		t.Fatal(err)
	}
	if n := pulled["LEDGER_PARTY"]; len(n) != 1 || n[0]["tally_snapshot"].(map[string]any)["name"] != "Rao & Sons" {
		t.Errorf("customers %v", n)
	} else if _, ok := n[0]["tally_snapshot"].(map[string]any)["closing_balance"]; ok {
		t.Error("a file without balances must not clear them")
	}
	if len(pulled["STOCK_ITEM"]) != 1 || len(pulled["VCH_SALES"]) != 1 || len(pulled["VCH_SALES_ORDER"]) != 0 {
		t.Errorf("read %v", pulled)
	}
	other := cfg
	other.CompanyName = "Someone Else"
	if err := importFile(other, in); err == nil {
		t.Error("took a file from another company")
	}

	out := filepath.Join(dir, "out.xml")
	if err := exportFile(cfg, out); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(out)
	if !strings.Contains(string(raw), "<VOUCHERNUMBER>SO/1<") || !strings.HasSuffix(strings.TrimSpace(string(raw)), "</ENVELOPE>") || len(acked) != 1 {
		t.Errorf("exported %s, acked %v", raw, acked)
	}
	if err := exportFile(cfg, out); err == nil {
		t.Error("wrote over an earlier file")
	}
}

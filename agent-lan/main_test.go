package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseTallyImportResponse(t *testing.T) {
	okXML := []byte(`<ENVELOPE><BODY><DATA><IMPORTRESULT><CREATED>1</CREATED><LASTVCHID>49001</LASTVCHID><REMOTEID>TALLY-GUID-49001</REMOTEID></IMPORTRESULT></DATA></BODY></ENVELOPE>`)
	rem, alt, lerr, err := ParseTallyImportResponse(okXML, "txn-1", 48964)
	if err != nil || lerr != "" || rem != "TALLY-GUID-49001" || alt != 49001 {
		t.Fatalf("unexpected parse result: rem=%s alt=%d lerr=%s err=%v", rem, alt, lerr, err)
	}

	errXML := []byte(`<ENVELOPE><BODY><DATA><IMPORTRESULT><LINEERROR>Ledger 'Unknown Shop' does not exist!</LINEERROR></IMPORTRESULT></DATA></BODY></ENVELOPE>`)
	_, _, lerr, err = ParseTallyImportResponse(errXML, "txn-2", 48965)
	if err != nil || !strings.Contains(lerr, "does not exist") {
		t.Fatalf("expected LINEERROR, got lerr=%q err=%v", lerr, err)
	}
}

func TestAgentLanSyncCycleEndToEnd(t *testing.T) {
	var mu sync.Mutex
	var acks []map[string]any

	mockTally := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		w.Header().Set("Content-Type", "text/xml")
		if strings.Contains(body, "CompanyInfo") {
			_, _ = w.Write([]byte(`<ENVELOPE><HEADER><STATUS>1</STATUS></HEADER></ENVELOPE>`))
			return
		}
		if strings.Contains(body, "Bad Ledger Shop") {
			_, _ = w.Write([]byte(`<ENVELOPE><BODY><DATA><IMPORTRESULT><LINEERROR>Ledger 'Bad Ledger Shop' does not exist!</LINEERROR></IMPORTRESULT></DATA></BODY></ENVELOPE>`))
			return
		}
		_, _ = w.Write([]byte(`<ENVELOPE><BODY><DATA><IMPORTRESULT><CREATED>1</CREATED><LASTVCHID>49010</LASTVCHID><REMOTEID>TALLY-49010</REMOTEID></IMPORTRESULT></DATA></BODY></ENVELOPE>`))
	}))
	defer mockTally.Close()

	mockCloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/sync/heartbeat":
			_, _ = w.Write([]byte(`{"status":"acknowledged"}`))
		case r.URL.Path == "/v1/sync/outbox/pending":
			_, _ = w.Write([]byte(`{"items":[
				{"app_sync_txn_id":"txn-ok-1","voucher_type":"SALES_ORDER","voucher_number":"SO/1","voucher_date":"2026-11-28","party_name":"Sharma General Stores","net_amount":14160},
				{"app_sync_txn_id":"txn-dlq-2","voucher_type":"SALES_ORDER","voucher_number":"SO/2","voucher_date":"2026-11-28","party_name":"Bad Ledger Shop","net_amount":5000}
			]}`))
		case strings.HasPrefix(r.URL.Path, "/v1/sync/outbox/") && strings.HasSuffix(r.URL.Path, "/ack"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			acks = append(acks, body)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockCloud.Close()

	cfg := Config{
		TallyHTTPURL: mockTally.URL,
		CloudBaseURL: mockCloud.URL,
		CompanyID:    "00000000-0000-0000-0000-000000000001",
		CompanyName:  "Acme Distribution Pvt Ltd",
		CompanyGUID:  "ACME-GUID-2627",
		AgentToken:   "dev-lan-token",
		HTTPClient:   &http.Client{Timeout: 5 * time.Second},
	}

	var alterID int64 = 48963
	runSyncCycle(cfg, &alterID)

	mu.Lock()
	defer mu.Unlock()
	if len(acks) != 2 {
		t.Fatalf("expected 2 outbox acks, got %d", len(acks))
	}
	if acks[0]["status"] != "SYNCED" || acks[0]["remote_id"] != "TALLY-49010" {
		t.Fatalf("expected first voucher SYNCED, got %+v", acks[0])
	}
	if acks[1]["status"] != "FAILED_DLQ" || acks[1]["error_code"] != "TALLY_LINEERROR" {
		t.Fatalf("expected second voucher FAILED_DLQ, got %+v", acks[1])
	}

	// Verify export delta parsing
	expXML := []byte(`<ENVELOPE><BODY><DATA><COLLECTION><VOUCHER><REMOTEID>T-99</REMOTEID><ALTERID>49099</ALTERID><VOUCHERNUMBER>SO/99</VOUCHERNUMBER><AMOUNT>9900</AMOUNT></VOUCHER></COLLECTION></DATA></BODY></ENVELOPE>`)
	deltas, err := ParseVoucherDeltas(expXML, "VCH_SALES_ORDER", "c")
	if err != nil || len(deltas) != 1 || deltas[0]["tally_remote_id"] != "T-99" || deltas[0]["tally_alter_id"] != int64(49099) {
		t.Fatalf("unexpected export delta parse: %+v err=%v", deltas, err)
	}
}

func TestBuildItemizedImportXMLAndMasterDeltaPull(t *testing.T) {
	so := OutboxVoucher{
		AppSyncTxnID:  "txn-xml-1",
		VoucherType:   "SALES_ORDER",
		VoucherNumber: "SO/26-27/999",
		VoucherDate:   "2026-11-30",
		PartyName:     "Sharma General Stores",
		GrossAmount:   10000,
		CGSTTotal:     900,
		SGSTTotal:     900,
		NetAmount:     11800,
		Lines: []OutboxLine{
			{LineNo: 1, SKU: "SKU-TEA-500", ItemName: "Assam CTC Tea 500g", Boxes: 10, UnitRate: 1000, CGSTAmount: 900, SGSTAmount: 900, LineTotal: 11800},
		},
	}
	mappings := map[string]string{"sales_ledger": "Wholesale GST Sales", "cgst_ledger": "CGST Payable 9%", "sgst_ledger": "SGST Payable 9%"}
	xmlStr := BuildImportVoucherXML(so, "Acme Distribution Pvt Ltd", mappings)
	for _, want := range []string{
		"<ALLINVENTORYENTRIES.LIST>",
		"<STOCKITEMNAME>Assam CTC Tea 500g</STOCKITEMNAME>",
		"<LEDGERNAME>Wholesale GST Sales</LEDGERNAME>",
		"<LEDGERNAME>CGST Payable 9%</LEDGERNAME>",
		"<LEDGERNAME>SGST Payable 9%</LEDGERNAME>",
	} {
		if !strings.Contains(xmlStr, want) {
			t.Fatalf("expected %q in sales order XML, got:\n%s", want, xmlStr)
		}
	}

	rcp := OutboxVoucher{
		AppSyncTxnID:  "txn-rcp-1",
		VoucherType:   "RECEIPT",
		VoucherNumber: "RCP/26-27/11",
		VoucherDate:   "2026-11-30",
		PartyName:     "Sharma General Stores",
		NetAmount:     5000,
		PaymentMode:   "UPI",
		AgstRefNumber: "INV/26-27/42",
	}
	rcpXML := BuildImportVoucherXML(rcp, "Acme Distribution Pvt Ltd", map[string]string{"bank_ledger": "ICICI Current A/c"})
	if !strings.Contains(rcpXML, "<BILLALLOCATIONS.LIST>") || !strings.Contains(rcpXML, "ICICI Current A/c") {
		t.Fatalf("expected BILLALLOCATIONS and bank_ledger in receipt XML, got:\n%s", rcpXML)
	}

	// End-to-end master delta pull (LEDGER_PARTY + STOCK_ITEM)
	var mu sync.Mutex
	var pullBatches [][]map[string]any
	mockTally := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		w.Header().Set("Content-Type", "text/xml")
		switch {
		case strings.Contains(body, "CompanyInfo"):
			_, _ = w.Write([]byte(`<ENVELOPE><HEADER><STATUS>1</STATUS></HEADER></ENVELOPE>`))
		case strings.Contains(body, "OrderBeatDeltaLedgers"):
			_, _ = w.Write([]byte(`<ENVELOPE><BODY><DATA><COLLECTION><LEDGER><GUID>G-L1</GUID><ALTERID>49200</ALTERID><NAME>Deccan Traders</NAME><PARENT>Sundry Debtors</PARENT><CREDITLIMIT>80000</CREDITLIMIT></LEDGER></COLLECTION></DATA></BODY></ENVELOPE>`))
		case strings.Contains(body, "OrderBeatDeltaItems"):
			_, _ = w.Write([]byte(`<ENVELOPE><BODY><DATA><COLLECTION><STOCKITEM><GUID>G-I1</GUID><ALTERID>49201</ALTERID><NAME>Cardamom Pods 1kg</NAME><PARENT>Spices</PARENT><GSTRATE>5</GSTRATE><STANDARDPRICE>650</STANDARDPRICE></STOCKITEM></COLLECTION></DATA></BODY></ENVELOPE>`))
		default:
			_, _ = w.Write([]byte(`<ENVELOPE><BODY><DATA><COLLECTION></COLLECTION></DATA></BODY></ENVELOPE>`))
		}
	}))
	defer mockTally.Close()

	mockCloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/sync/heartbeat":
			_, _ = w.Write([]byte(`{"status":"acknowledged"}`))
		case "/v1/sync/outbox/pending":
			_, _ = w.Write([]byte(`{"items":[]}`))
		case "/v1/sync/agent/watermarks":
			_, _ = w.Write([]byte(`{"watermarks":{"LEDGER_PARTY":49100,"STOCK_ITEM":49100}}`))
		case "/v1/sync/pull":
			var payload struct {
				Items []map[string]any `json:"items"`
			}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			mu.Lock()
			pullBatches = append(pullBatches, payload.Items)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"count":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockCloud.Close()

	cfg := Config{
		TallyHTTPURL: mockTally.URL,
		CloudBaseURL: mockCloud.URL,
		CompanyID:    "00000000-0000-0000-0000-000000000001",
		CompanyName:  "Acme Distribution Pvt Ltd",
		AgentToken:   "dev-lan-token",
		HTTPClient:   &http.Client{Timeout: 5 * time.Second},
	}
	var alterID int64 = 49100
	runSyncCycle(cfg, &alterID)

	mu.Lock()
	defer mu.Unlock()
	if len(pullBatches) != 2 {
		t.Fatalf("expected 2 pull batches (LEDGER_PARTY & STOCK_ITEM), got %d", len(pullBatches))
	}
	if pullBatches[0][0]["stream_name"] != "LEDGER_PARTY" || pullBatches[1][0]["stream_name"] != "STOCK_ITEM" {
		t.Fatalf("unexpected pull batches: %+v", pullBatches)
	}
}

func TestHaltOnTallyErrorAndCompanyMismatch(t *testing.T) {
	// 1. Outbox stops immediately on first LINEERROR without pushing remaining vouchers
	var acks []string
	var pushedCount int
	mockTally1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := string(raw)
		w.Header().Set("Content-Type", "text/xml")
		if strings.Contains(body, "CompanyInfo") {
			_, _ = w.Write([]byte(`<ENVELOPE><HEADER><STATUS>1</STATUS></HEADER></ENVELOPE>`))
			return
		}
		pushedCount++
		_, _ = w.Write([]byte(`<ENVELOPE><BODY><DATA><IMPORTRESULT><LINEERROR>Ledger 'Missing Party' does not exist!</LINEERROR></IMPORTRESULT></DATA></BODY></ENVELOPE>`))
	}))
	defer mockTally1.Close()

	mockCloud1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/sync/heartbeat":
			_, _ = w.Write([]byte(`{"status":"acknowledged"}`))
		case r.URL.Path == "/v1/sync/outbox/pending":
			_, _ = w.Write([]byte(`{"items":[
				{"app_sync_txn_id":"txn-fail-first","voucher_type":"SALES_ORDER","voucher_number":"SO/1","voucher_date":"2026-11-30","party_name":"Missing Party","net_amount":1000},
				{"app_sync_txn_id":"txn-should-not-run","voucher_type":"SALES_ORDER","voucher_number":"SO/2","voucher_date":"2026-11-30","party_name":"Sharma General Stores","net_amount":2000}
			]}`))
		case strings.HasSuffix(r.URL.Path, "/ack"):
			acks = append(acks, r.URL.Path)
			_, _ = w.Write([]byte(`{"sync_halted":true}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer mockCloud1.Close()

	cfg := Config{
		TallyHTTPURL: mockTally1.URL,
		CloudBaseURL: mockCloud1.URL,
		CompanyID:    "00000000-0000-0000-0000-000000000001",
		CompanyName:  "Acme Distribution Pvt Ltd",
		AgentToken:   "dev-lan-token",
		HTTPClient:   &http.Client{Timeout: 5 * time.Second},
	}
	var alter int64 = 49100
	runSyncCycle(cfg, &alter)
	if pushedCount != 1 || len(acks) != 1 {
		t.Fatalf("expected strict halt after 1st failed push, got pushed=%d acks=%d", pushedCount, len(acks))
	}

	// 2. Company GUID mismatch triggers /v1/sync/halt immediately
	var haltCodes []string
	mockTally2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/xml")
		_, _ = w.Write([]byte(`<ENVELOPE><BODY><DATA><COMPANY><NAME>Wrong Company LLP</NAME><GUID>WRONG-GUID</GUID></COMPANY></DATA></BODY></ENVELOPE>`))
	}))
	defer mockTally2.Close()

	mockCloud2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/sync/halt" {
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			haltCodes = append(haltCodes, body["error_code"])
			_, _ = w.Write([]byte(`{"sync_halted":true}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer mockCloud2.Close()

	cfg2 := Config{
		TallyHTTPURL: mockTally2.URL,
		CloudBaseURL: mockCloud2.URL,
		CompanyID:    "00000000-0000-0000-0000-000000000001",
		CompanyName:  "Acme Distribution Pvt Ltd",
		CompanyGUID:  "ACME-GUID-2627",
		AgentToken:   "dev-lan-token",
		HTTPClient:   &http.Client{Timeout: 5 * time.Second},
	}
	runSyncCycle(cfg2, &alter)
	if len(haltCodes) != 1 || haltCodes[0] != "COMPANY_GUID_MISMATCH" {
		t.Fatalf("expected COMPANY_GUID_MISMATCH halt report, got %+v", haltCodes)
	}
}

// A real TallyPrime answers with bare counts, and reports a refusal as an
// exception with no reason.
func TestParseRealTallyImportResponse(t *testing.T) {
	_, _, lerr, err := ParseTallyImportResponse([]byte(`<RESPONSE><CREATED>0</CREATED><ALTERED>0</ALTERED><LASTVCHID>0</LASTVCHID><ERRORS>0</ERRORS><EXCEPTIONS>1</EXCEPTIONS></RESPONSE>`), "t", 0)
	if err != nil || lerr == "" {
		t.Errorf("an exception was taken as saved: %q %v", lerr, err)
	}
	_, _, lerr, _ = ParseTallyImportResponse([]byte(`<RESPONSE><LINEERROR>Bad Order Number in Voucher!</LINEERROR><EXCEPTIONS>1</EXCEPTIONS></RESPONSE>`), "t", 0)
	if lerr != "Bad Order Number in Voucher!" {
		t.Errorf("reason: %q", lerr)
	}
	rem, alt, lerr, err := ParseTallyImportResponse([]byte(`<RESPONSE><CREATED>0</CREATED><ALTERED>1</ALTERED><LASTVCHID>7</LASTVCHID><ERRORS>0</ERRORS><EXCEPTIONS>0</EXCEPTIONS></RESPONSE>`), "t", 0)
	if err != nil || lerr != "" || alt != 7 || rem != "TALLY-REM-t" {
		t.Errorf("saved: %q %d %q %v", rem, alt, lerr, err)
	}
	if _, _, lerr, _ = ParseTallyImportResponse([]byte(`<RESPONSE><CREATED>0</CREATED><ALTERED>0</ALTERED><IGNORED>1</IGNORED></RESPONSE>`), "t", 0); lerr == "" {
		t.Error("nothing saved was taken as saved")
	}
	if got := tallyDueDate("2026-12-13"); got != `<ORDERDUEDATE JD="46368" P="13-Dec-2026">13-Dec-2026</ORDERDUEDATE>` {
		t.Errorf("due date: %s", got)
	}
}

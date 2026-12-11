package main

import (
	"encoding/xml"
	"strings"
	"testing"
)

func testInvoice() OutboxVoucher {
	return OutboxVoucher{AppSyncTxnID: "inv-1", VoucherType: "SALES_INVOICE", VoucherNumber: "OB/26-27/00001", VoucherDate: "2026-12-11",
		PartyName: "Rao & Sons", NetAmount: 5040, GrossAmount: 4800, CGSTTotal: 120, SGSTTotal: 120,
		TallyType: "OrderBeat Sales", OrderNumber: "SO/26-27/00009", OrderDate: "2026-12-10", PartyState: "Karnataka",
		Lines: []OutboxLine{{ItemName: "Tea", LineTotal: 5040, CGSTAmount: 120, SGSTAmount: 120, TallyQty: "2 Box", TallyBilled: "2 Box", TallyRate: 2400, TallyRateUnit: "Box"}}}
}

func TestSalesInvoiceXML(t *testing.T) {
	x := BuildImportVoucherXML(testInvoice(), "Acme", map[string]string{"sales_ledger": "GST Sales"})
	if err := xml.Unmarshal([]byte(x), new(struct{})); err != nil {
		t.Fatalf("not XML: %v", err)
	}
	for _, want := range []string{`VCHTYPE="OrderBeat Sales"`, "<VOUCHERNUMBER>OB/26-27/00001<", "<ORDERNO>SO/26-27/00009<", "<ORDERDUEDATE>20261210<",
		"<ISINVOICE>Yes<", "<LEDGERNAME>GST Sales<", "Rao &amp; Sons", "<AMOUNT>-5040.00<", "<BILLTYPE>New Ref<"} {
		if !strings.Contains(x, want) {
			t.Errorf("missing %s", want)
		}
	}
	v := testInvoice()
	v.OrderNumber = ""
	if x := BuildImportVoucherXML(v, "Acme"); strings.Contains(x, "ORDER") && strings.Contains(x, "<ORDERNO>") {
		t.Error("an invoice without an order must not name one")
	}
}

func TestOrderNamesItselfOnlyWhenAsked(t *testing.T) {
	v := testInvoice()
	v.VoucherType, v.VoucherNumber = "SALES_ORDER", "SO/26-27/00009"
	if x := BuildImportVoucherXML(v, "Acme"); !strings.Contains(x, "<ORDERNO>SO/26-27/00009<") || !strings.Contains(x, `VCHTYPE="Sales Order"`) {
		t.Error("the order must carry its number on its lines")
	}
	v.OrderNumber = ""
	if strings.Contains(BuildImportVoucherXML(v, "Acme"), "BATCHALLOCATIONS") {
		t.Error("companies billing in Tally must get the same order as before")
	}
}

func TestOnlySalesOrdersArePulled(t *testing.T) {
	if x := BuildExportDeltaXML(5, "Acme"); !strings.Contains(x, `"Sales Order"`) || xml.Unmarshal([]byte(x), new(struct{})) != nil {
		t.Errorf("bad export: %s", x)
	}
}

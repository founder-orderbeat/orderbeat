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
	for _, want := range []string{`VCHTYPE="OrderBeat Sales"`, "<VOUCHERNUMBER>OB/26-27/00001<", "<ORDERNO>SO/26-27/00009<", `<ORDERDUEDATE JD="46365" P="10-Dec-2026">`,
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

// A real TallyPrime refuses an order whose lines lack its number and due date.
func TestOrderNamesItself(t *testing.T) {
	v := testInvoice()
	v.VoucherType, v.VoucherNumber = "SALES_ORDER", "SO/26-27/00009"
	if x := BuildImportVoucherXML(v, "Acme"); !strings.Contains(x, "<ORDERNO>SO/26-27/00009<") || !strings.Contains(x, `VCHTYPE="Sales Order"`) {
		t.Error("the order must carry its number on its lines")
	}
	v.OrderNumber = ""
	x := BuildImportVoucherXML(v, "Acme")
	for _, want := range []string{"<ORDERNO>SO/26-27/00009<", `<ORDERDUEDATE JD="46366" P="11-Dec-2026">`, "<GODOWNNAME>Main Location<", "<REFERENCE>SO/26-27/00009<", `OBJVIEW="Invoice Voucher View"`} {
		if !strings.Contains(x, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(x, "BILLALLOCATIONS") {
		t.Error("an order makes no bill")
	}
}

func TestInvoiceBatches(t *testing.T) {
	v := testInvoice()
	v.Lines[0].Batches = []OutboxBatch{{Godown: "Shop", Batch: "B1", TallyQty: "1 Box", TallyBilled: "1 Box", Amount: 2400}, {Godown: "Shop", Batch: "B2", TallyQty: "1 Box", TallyBilled: "1 Box", Amount: 2400}}
	x := BuildImportVoucherXML(v, "Acme")
	if strings.Count(x, "<BATCHALLOCATIONS.LIST>") != 2 || !strings.Contains(x, "<BATCHNAME>B2<") || strings.Count(x, "<ORDERNO>") != 2 || strings.Contains(x, "Main Location") {
		t.Errorf("batches:\n%s", x)
	}
	v = testInvoice()
	v.OrderNumber, v.Godown = "", "Shop"
	if x := BuildImportVoucherXML(v, "Acme"); !strings.Contains(x, "<GODOWNNAME>Shop<") || strings.Contains(x, "<ORDERNO>") {
		t.Errorf("usual godown:\n%s", x)
	}
	// As a real TallyPrime answers for one item: no item name, expiry as text.
	items, err := parseBatches([]byte(`<ENVELOPE><BODY><DATA><COLLECTION><BATCH NAME="B1" RESERVEDNAME=""><NAME TYPE="String">B1</NAME><GODOWNNAME>Shop</GODOWNNAME><CLOSINGBALANCE TYPE="Quantity"> 12 Box</CLOSINGBALANCE><OBEXPIRY TYPE="String">1-Jan-27</OBEXPIRY></BATCH><BATCH NAME="B2"></BATCH></COLLECTION></DATA></BODY></ENVELOPE>`), "Tea")
	if err != nil || len(items["Tea"]) != 1 || items["Tea"][0]["expiry"] != "2027-01-01" || items["Tea"][0]["batch"] != "B1" {
		t.Errorf("%v %v", err, items)
	}
}

// A real TallyPrime saved a receipt named only in VCHTYPE as a Sales voucher.
func TestReceiptNamesItsType(t *testing.T) {
	x := BuildImportVoucherXML(OutboxVoucher{AppSyncTxnID: "r", VoucherType: "RECEIPT", VoucherNumber: "R1", VoucherDate: "2026-12-13", PartyName: "Rao", NetAmount: 10, AgstRefNumber: "INV1"}, "Acme")
	if !strings.Contains(x, "<VOUCHERTYPENAME>Receipt</VOUCHERTYPENAME>") {
		t.Errorf("no voucher type:\n%s", x)
	}
}

// After saving, the connector asks Tally for the voucher by the id its answer gave.
func TestSavedVoucher(t *testing.T) {
	if x := buildSavedVoucherXML("A & B", 868); !strings.Contains(x, "$MasterID = 868") || !strings.Contains(x, "A &amp; B") {
		t.Errorf("request:\n%s", x)
	}
	g, n := parseSavedVoucher([]byte(`<ENVELOPE><BODY><DATA><COLLECTION><VOUCHER REMOTEID="x" VCHTYPE="Sales Return"><GUID>d03-364</GUID><VOUCHERNUMBER>6</VOUCHERNUMBER></VOUCHER></COLLECTION></DATA></BODY></ENVELOPE>`))
	if g != "d03-364" || n != "6" {
		t.Errorf("parsed %q %q", g, n)
	}
	if g, _ := parseSavedVoucher([]byte(`<ENVELOPE><BODY><DATA><COLLECTION></COLLECTION></DATA></BODY></ENVELOPE>`)); g != "" {
		t.Error("none found")
	}
}

// As a real TallyPrime keeps them: address, state and GST registration in
// dated lists; GST rates under CGST, SGST/UTGST and IGST; HSN in its own list.
func TestMastersAsTallyPrimeKeepsThem(t *testing.T) {
	l := BuildLedgerMasterXML(OutboxMaster{Name: "Shop", StateName: "Bihar", Address: []string{"Road 1"}, Pincode: "800001", GSTIN: "10ABCDE1234F1Z5"}, "Acme")
	for _, want := range []string{"<LEDMAILINGDETAILS.LIST><APPLICABLEFROM>", "<STATE>Bihar</STATE>", "<PINCODE>800001</PINCODE>", "<ADDRESS>Road 1</ADDRESS>",
		"<LEDGSTREGDETAILS.LIST>", "<PLACEOFSUPPLY>Bihar</PLACEOFSUPPLY>", "<GSTIN>10ABCDE1234F1Z5</GSTIN>", "<GSTREGISTRATIONTYPE>Regular</GSTREGISTRATIONTYPE>"} {
		if !strings.Contains(l, want) {
			t.Errorf("customer missing %s", want)
		}
	}
	i := BuildStockItemMasterXML(OutboxMaster{Name: "Tea", BaseUnit: "pcs", HSNCode: "0902", GSTRate: 18}, "Acme")
	for _, want := range []string{"<GSTRATEDUTYHEAD>CGST</GSTRATEDUTYHEAD>", "<GSTRATEDUTYHEAD>SGST/UTGST</GSTRATEDUTYHEAD>", "<GSTRATEDUTYHEAD>IGST</GSTRATEDUTYHEAD><GSTRATEVALUATIONTYPE>Based on Value</GSTRATEVALUATIONTYPE><GSTRATE>18</GSTRATE>",
		"<HSNDETAILS.LIST>", "Specify Details Here"} {
		if !strings.Contains(i, want) {
			t.Errorf("item missing %s", want)
		}
	}
}

// A 5% and an 18% item on one invoice: each line's sales and each tax go to
// the ledgers kept for its rate; a rate with none uses the general ledger.
func TestLedgersPerGSTRate(t *testing.T) {
	v := testInvoice()
	v.NetAmount, v.GrossAmount, v.CGSTTotal, v.SGSTTotal = 223.01, 200, 11.51, 11.5
	v.Lines = []OutboxLine{
		{ItemName: "Rice", GSTRate: 5, LineTotal: 105.01, CGSTAmount: 2.51, SGSTAmount: 2.5, TallyQty: "1 Bag", TallyBilled: "1 Bag", TallyRate: 100, TallyRateUnit: "Bag"},
		{ItemName: "Soap", GSTRate: 18, LineTotal: 118, CGSTAmount: 9, SGSTAmount: 9, TallyQty: "1 Box", TallyBilled: "1 Box", TallyRate: 100, TallyRateUnit: "Box"},
	}
	lm := map[string]string{"sales_ledger": "Sales A/c", "sales_ledger_5": "Sales @5%", "cgst_ledger": "OUTPUT CGST 9%", "sgst_ledger": "OUTPUT SGST 9%",
		"cgst_ledger_5": "OUTPUT CGST 2.5%", "sgst_ledger_5": "OUTPUT SGST 2.5%"}
	x := BuildImportVoucherXML(v, "Acme", lm)
	for _, want := range []string{"<LEDGERNAME>Sales @5%</LEDGERNAME>", "<LEDGERNAME>Sales A/c</LEDGERNAME>",
		"<LEDGERNAME>OUTPUT CGST 2.5%</LEDGERNAME>\n              <ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE>\n              <AMOUNT>2.51</AMOUNT>",
		"<LEDGERNAME>OUTPUT SGST 2.5%</LEDGERNAME>\n              <ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE>\n              <AMOUNT>2.50</AMOUNT>",
		"<LEDGERNAME>OUTPUT CGST 9%</LEDGERNAME>\n              <ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE>\n              <AMOUNT>9.00</AMOUNT>"} {
		if !strings.Contains(x, want) {
			t.Errorf("missing %q", want)
		}
	}
	// No per-rate ledgers: one entry per tax, for the voucher's total.
	y := BuildImportVoucherXML(v, "Acme", map[string]string{"cgst_ledger": "CGST"})
	if strings.Count(y, "<LEDGERNAME>CGST</LEDGERNAME>") != 1 || !strings.Contains(y, "<LEDGERNAME>CGST</LEDGERNAME>\n              <ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE>\n              <AMOUNT>11.51</AMOUNT>") {
		t.Errorf("one CGST entry of 11.51 expected:\n%s", y)
	}
	if rateKey(0.25) != "0.25" || rateKey(12) != "12" {
		t.Errorf("rate keys: %s %s", rateKey(0.25), rateKey(12))
	}
}

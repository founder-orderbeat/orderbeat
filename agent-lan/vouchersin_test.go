package main

import (
	"strings"
	"testing"
)

const salesXML = `<ENVELOPE><BODY><DATA><COLLECTION>
<VOUCHER REMOTEID="r-1" VCHTYPE="GST Sales"><GUID>g-1</GUID><ALTERID> 501</ALTERID><DATE>20261210</DATE><VOUCHERNUMBER>S/12</VOUCHERNUMBER>
 <PARTYLEDGERNAME>Rao &amp; Sons</PARTYLEDGERNAME><ISCANCELLED>No</ISCANCELLED><AMOUNT>-5040.00</AMOUNT>
 <ALLINVENTORYENTRIES.LIST><STOCKITEMNAME>Tea</STOCKITEMNAME><RATE>2400.00/Box</RATE><AMOUNT>4800.00</AMOUNT><ACTUALQTY> 2 Box</ACTUALQTY><BILLEDQTY> 2 Box</BILLEDQTY>
  <BATCHALLOCATIONS.LIST><ORDERNO>SO/26-27/00009</ORDERNO></BATCHALLOCATIONS.LIST></ALLINVENTORYENTRIES.LIST>
 <LEDGERENTRIES.LIST><LEDGERNAME>Rao &amp; Sons</LEDGERNAME><AMOUNT>-5040.00</AMOUNT></LEDGERENTRIES.LIST>
 <ALLLEDGERENTRIES.LIST><LEDGERNAME>Rao &amp; Sons</LEDGERNAME><AMOUNT>-5040.00</AMOUNT></ALLLEDGERENTRIES.LIST>
</VOUCHER>
<VOUCHER><ALTERID>502</ALTERID></VOUCHER>
</COLLECTION></DATA></BODY></ENVELOPE>`

func TestParseVoucherDeltas(t *testing.T) {
	recs, err := ParseVoucherDeltas([]byte(salesXML), "VCH_SALES", "c")
	if err != nil || len(recs) != 1 {
		t.Fatalf("%v %v", err, recs)
	}
	r := recs[0]
	snap := r["tally_snapshot"].(map[string]any)
	if r["tally_remote_id"] != "r-1" || r["tally_alter_id"] != int64(501) || r["tally_net_amount"] != 5040.0 || snap["voucher_date"] != "2026-12-10" || snap["party_name"] != "Rao & Sons" {
		t.Errorf("%v", r)
	}
	l := snap["lines"].([]map[string]any)[0]
	if l["order_no"] != "SO/26-27/00009" || l["amount"] != 4800.0 || l["billed"] != "2 Box" {
		t.Errorf("%v", l)
	}
}

func TestMasterDetails(t *testing.T) {
	items, err := ParseTallyItemExportResponse([]byte(`<ENVELOPE><BODY><DATA><COLLECTION><STOCKITEM><GUID>g</GUID><ALTERID>1</ALTERID><NAME>Soap</NAME><STANDARDPRICE>10.00/Pcs</STANDARDPRICE>
 <HSNDETAILS.LIST><HSNCODE>3401</HSNCODE></HSNDETAILS.LIST><HSNDETAILS.LIST><HSNCODE>340111</HSNCODE></HSNDETAILS.LIST>
 <GSTDETAILS.LIST><STATEWISEDETAILS.LIST><RATEDETAILS.LIST><GSTRATEDUTYHEAD>CGST</GSTRATEDUTYHEAD><GSTRATE> 9</GSTRATE></RATEDETAILS.LIST>
 <RATEDETAILS.LIST><GSTRATEDUTYHEAD>Integrated Tax</GSTRATEDUTYHEAD><GSTRATE> 18</GSTRATE></RATEDETAILS.LIST></STATEWISEDETAILS.LIST></GSTDETAILS.LIST>
 <STANDARDCOSTLIST.LIST><RATE>8.00/Pcs</RATE></STANDARDCOSTLIST.LIST></STOCKITEM></COLLECTION></DATA></BODY></ENVELOPE>`))
	if err != nil || len(items) != 1 {
		t.Fatal(err)
	}
	if it := items[0]; it.hsn() != "340111" || it.gstRate() != "18" || TallyNumber(it.price()) != 10 || TallyNumber(it.cost()) != 8 {
		t.Errorf("%q %q %q %q", it.hsn(), it.gstRate(), it.price(), it.cost())
	}
	ls, err := ParseTallyLedgerExportResponse([]byte(`<ENVELOPE><BODY><DATA><COLLECTION><LEDGER><GUID>g</GUID><ALTERID>1</ALTERID><NAME>Rao</NAME><LEDGERMOBILE>98</LEDGERMOBILE><CREDITLIMIT>50,000.00</CREDITLIMIT><CLOSINGBALANCE>-1250.00</CLOSINGBALANCE>
 <LEDGSTREGDETAILS.LIST><GSTIN>29ABCDE1234F1Z5</GSTIN></LEDGSTREGDETAILS.LIST><LEDMAILINGDETAILS.LIST><STATE>Goa</STATE></LEDMAILINGDETAILS.LIST></LEDGER></COLLECTION></DATA></BODY></ENVELOPE>`))
	if err != nil || len(ls) != 1 {
		t.Fatal(err)
	}
	if l := ls[0]; l.phone() != "98" || l.gstin() != "29ABCDE1234F1Z5" || l.state() != "Goa" || TallyNumber(l.CreditLimit) != 50000 || TallyAmount(*l.ClosingBalance) != -1250 {
		t.Errorf("%+v", l)
	}
}

func TestTallyAmount(t *testing.T) {
	for in, want := range map[string]float64{"-5.00": -5, "5.00": 5, "5.00 Dr": -5, "5.00 Cr": 5, "-5.00 Dr": -5, "": 0} {
		if got := TallyAmount(in); got != want {
			t.Errorf("TallyAmount(%q) = %v", in, got)
		}
	}
}

func TestCreditNoteXML(t *testing.T) {
	v := testInvoice()
	v.VoucherType, v.TallyType, v.VoucherNumber, v.InvoiceNumber, v.OrderNumber = "CREDIT_NOTE", "Credit Note", "CN/26-27/00001", "OB/26-27/00001", ""
	x := BuildImportVoucherXML(v, "Acme")
	for _, want := range []string{`VCHTYPE="Credit Note"`, "<AMOUNT>5040.00<", "<AMOUNT>-4800.00<", "<AMOUNT>-120.00<", "<BILLTYPE>Agst Ref<", "<NAME>OB/26-27/00001<"} {
		if !strings.Contains(x, want) {
			t.Errorf("missing %s in %s", want, x)
		}
	}
}

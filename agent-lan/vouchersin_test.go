package main

import (
	"strings"
	"testing"
	"time"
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

func TestRatesAndAddress(t *testing.T) {
	future := time.Now().AddDate(1, 0, 0).Format("20060102")
	items, err := ParseTallyItemExportResponse([]byte(`<ENVELOPE><BODY><DATA><COLLECTION><STOCKITEM><NAME>Soap</NAME>
 <STANDARDPRICELIST.LIST><DATE>20260401</DATE><RATE>10.00/Pcs</RATE></STANDARDPRICELIST.LIST>
 <STANDARDPRICELIST.LIST><DATE>` + future + `</DATE><RATE>12.00/Pcs</RATE></STANDARDPRICELIST.LIST>
 <FULLPRICELIST.LIST><DATE>20260401</DATE><PRICELEVEL>Wholesale</PRICELEVEL>
  <PRICELEVELLIST.LIST><STARTINGFROM>100 Pcs</STARTINGFROM><RATE>8.00/Pcs</RATE></PRICELEVELLIST.LIST>
  <PRICELEVELLIST.LIST><ENDINGAT>100 Pcs</ENDINGAT><RATE>9.00/Pcs</RATE><DISCOUNT>5</DISCOUNT></PRICELEVELLIST.LIST>
 </FULLPRICELIST.LIST></STOCKITEM></COLLECTION></DATA></BODY></ENVELOPE>`))
	if err != nil || len(items) != 1 {
		t.Fatal(err)
	}
	r := items[0].rates()
	if len(r) != 3 || items[0].price() != "10.00/Pcs" || r[1]["list"] != "Wholesale" || r[1]["rate"] != "9.00/Pcs" || r[1]["discount"] != "5" {
		t.Errorf("price %s, rates %v", items[0].price(), r)
	}
	ls, err := ParseTallyLedgerExportResponse([]byte(`<ENVELOPE><BODY><DATA><COLLECTION><LEDGER><NAME>New</NAME>
 <LEDMAILINGDETAILS.LIST><ADDRESS.LIST TYPE="String"><ADDRESS>Old place</ADDRESS></ADDRESS.LIST><APPLICABLEFROM>20250401</APPLICABLEFROM><PINCODE>411001</PINCODE></LEDMAILINGDETAILS.LIST>
 <LEDMAILINGDETAILS.LIST><ADDRESS.LIST TYPE="String"><ADDRESS>Shop 4</ADDRESS><ADDRESS>MG Road</ADDRESS></ADDRESS.LIST><APPLICABLEFROM>20260401</APPLICABLEFROM><PINCODE>411038</PINCODE></LEDMAILINGDETAILS.LIST></LEDGER>
 <LEDGER><NAME>Older Tally</NAME><ADDRESS.LIST><ADDRESS>12 Lane</ADDRESS><ADDRESS>Pune</ADDRESS></ADDRESS.LIST><PINCODE>411002</PINCODE></LEDGER></COLLECTION></DATA></BODY></ENVELOPE>`))
	if err != nil || len(ls) != 2 {
		t.Fatal(err)
	}
	if a := strings.Join(ls[0].address(), "|"); a != "Shop 4|MG Road" || ls[0].pincode() != "411038" {
		t.Errorf("%s %s", a, ls[0].pincode())
	}
	if a := strings.Join(ls[1].address(), "|"); a != "12 Lane|Pune" || ls[1].pincode() != "411002" {
		t.Errorf("%s %s", a, ls[1].pincode())
	}
}

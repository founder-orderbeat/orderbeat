package main

import "testing"

func TestSalesHistoryParse(t *testing.T) {
	raw := `<ENVELOPE><BODY><DATA><COLLECTION>
<VOUCHER><GUID>g-1</GUID><DATE>20260412</DATE><VOUCHERNUMBER>S-1</VOUCHERNUMBER><PARTYLEDGERNAME>Sharma Stores</PARTYLEDGERNAME>
<ALLINVENTORYENTRIES.LIST><STOCKITEMNAME>Tea 500g</STOCKITEMNAME><BILLEDQTY> 2 Box</BILLEDQTY><AMOUNT>2400.00</AMOUNT></ALLINVENTORYENTRIES.LIST>
<ALLINVENTORYENTRIES.LIST><STOCKITEMNAME>Oil 1L</STOCKITEMNAME><BILLEDQTY> 1.5 Case</BILLEDQTY><AMOUNT>-900.00</AMOUNT></ALLINVENTORYENTRIES.LIST>
</VOUCHER></COLLECTION></DATA></BODY></ENVELOPE>`
	vs, err := ParseSalesHistory([]byte(raw))
	if err != nil || len(vs) != 1 {
		t.Fatalf("parse: %v %d", err, len(vs))
	}
	rows := historyRows(vs)
	if len(rows) != 2 || rows[0]["date"] != "2026-04-12" || rows[1]["qty"] != "1.5 Case" || rows[1]["amount"] != 900.0 || rows[0]["key"] != "g-1" {
		t.Fatalf("rows: %+v", rows)
	}
}

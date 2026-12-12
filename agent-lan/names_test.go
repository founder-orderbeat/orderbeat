package main

import "testing"

// A real TallyPrime puts the name in an attribute and sends no NAME element.
func TestNamesFromAttribute(t *testing.T) {
	ls, err := ParseTallyLedgerExportResponse([]byte(`<ENVELOPE><BODY><DATA><COLLECTION><LEDGER NAME="ABC TESTING" RESERVEDNAME=""><GUID TYPE="String">g</GUID><PARENT TYPE="String">Sundry Debtors</PARENT></LEDGER></COLLECTION></DATA></BODY></ENVELOPE>`))
	if err != nil || len(ls) != 1 || ls[0].Name != "ABC TESTING" {
		t.Errorf("ledger: %v %+v", err, ls)
	}
	its, err := ParseTallyItemExportResponse([]byte(`<ENVELOPE><BODY><DATA><COLLECTION><STOCKITEM NAME="Apple Test"><NAME.LIST><NAME>Apple Test</NAME></NAME.LIST></STOCKITEM></COLLECTION></DATA></BODY></ENVELOPE>`))
	if err != nil || len(its) != 1 || its[0].Name != "Apple Test" {
		t.Errorf("item: %v %+v", err, its)
	}
	names, err := parseNames([]byte(`<ENVELOPE><BODY><DATA><COLLECTION><STOCKITEM NAME="A &amp; B"/><STOCKITEM NAME="C"/></COLLECTION></DATA></BODY></ENVELOPE>`))
	if err != nil || len(names) != 2 || names[0] != "A & B" {
		t.Errorf("names: %v %v", err, names)
	}
}

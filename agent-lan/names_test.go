package main

import (
	"fmt"
	"testing"
	"time"
)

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
	stock, err := parseItemStock([]byte(`<ENVELOPE><BODY><DATA><COLLECTION><STOCKITEM NAME="A &amp; B"><CLOSINGBALANCE TYPE="Quantity"> 51 PIS</CLOSINGBALANCE></STOCKITEM><STOCKITEM NAME="C"/></COLLECTION></DATA></BODY></ENVELOPE>`))
	if err != nil || len(stock) != 2 || stock["A & B"] != "51 PIS" {
		t.Errorf("stock: %v %v", err, stock)
	}
	if tallyUnit(" Not Applicable") != "" || tallyUnit("\x04 Not Applicable") != "" || tallyUnit(" PIS") != "PIS" {
		t.Error("units")
	}
}

// Batches are read again only for items whose stock changed, and a few others in turn.
func TestBatchesToRead(t *testing.T) {
	st := &figures{batchStock: map[string]string{}, batchRead: map[string]time.Time{}, batches: map[string][]map[string]string{}}
	stock := map[string]string{}
	for i := 0; i < 10; i++ {
		stock[fmt.Sprint("i", i)] = "1"
	}
	if got := batchesToRead(st, stock, 4, 2); fmt.Sprint(got) != "[i0 i1 i2 i3]" {
		t.Fatalf("first: %v", got)
	}
	now := time.Now()
	for i := 0; i < 10; i++ {
		n := fmt.Sprint("i", i)
		st.batches[n], st.batchStock[n], st.batchRead[n] = nil, "1", now.Add(time.Duration(i)*time.Second)
	}
	stock["i7"] = "2"
	if got := batchesToRead(st, stock, 4, 2); fmt.Sprint(got) != "[i7 i0 i1]" {
		t.Errorf("then: %v", got)
	}
}

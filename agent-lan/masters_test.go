package main

import (
	"encoding/xml"
	"strings"
	"testing"
)

func mustWellFormed(t *testing.T, s string) {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(strings.ReplaceAll(s, "&#4;", "")))
	for {
		if _, err := d.Token(); err != nil {
			if err.Error() == "EOF" {
				return
			}
			t.Fatalf("malformed XML: %v\n%s", err, s)
		}
	}
}

func TestLedgerMasterXML(t *testing.T) {
	x := BuildLedgerMasterXML(OutboxMaster{
		Name: "Sharma & Sons", Parent: "Sundry Debtors", GSTIN: "29ABCDE1234F1Z5",
		StateName: "Karnataka", Address: []string{"Indiranagar", "Bengaluru"}, CreditLimit: 50000,
	}, "Acme")
	mustWellFormed(t, x)
	for _, want := range []string{`NAME="Sharma &amp; Sons" ACTION="Create"`, "<PARENT>Sundry Debtors</PARENT>",
		"<PARTYGSTIN>29ABCDE1234F1Z5</PARTYGSTIN>", "<LEDSTATENAME>Karnataka</LEDSTATENAME>", "<ISBILLWISEON>Yes</ISBILLWISEON>"} {
		if !strings.Contains(x, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestStockItemMasterXML(t *testing.T) {
	x := BuildStockItemMasterXML(OutboxMaster{
		Name: "Tea 500g", Parent: "Beverages", BaseUnit: "Pcs", AltUnit: "Box", Denominator: 12, Conversion: 1,
		HSNCode: "0902", GSTRate: 5, Rate: 1416, RateUnit: "Box",
	}, "Acme")
	mustWellFormed(t, x)
	for _, want := range []string{"<BASEUNITS>Pcs</BASEUNITS>", "<ADDITIONALUNITS>Box</ADDITIONALUNITS>",
		"<DENOMINATOR>12</DENOMINATOR><CONVERSION>1</CONVERSION>", "<HSNCODE>0902</HSNCODE>", "<GSTRATE>2.5</GSTRATE>", "<RATE>1416/Box</RATE>", "<PARENT>Beverages</PARENT>"} {
		if !strings.Contains(x, want) {
			t.Errorf("missing %q", want)
		}
	}
	mustWellFormed(t, BuildUnitMasterXML("Pcs", "Acme"))
	mustWellFormed(t, BuildStockGroupMasterXML("Beverages", "Acme"))
}

func TestLedgerPostalAndGSTType(t *testing.T) {
	x := BuildLedgerMasterXML(OutboxMaster{
		Name: "Rao Stores", Parent: "Sundry Debtors", GSTIN: "29ABCDE1234F1Z5", RegType: "COMPOSITION",
		Pincode: "560038", Email: "rao@example.com", Contact: "Suresh Rao", PAN: "ABCDE1234F",
	}, "Acme")
	mustWellFormed(t, x)
	for _, want := range []string{"<GSTREGISTRATIONTYPE>Composition</GSTREGISTRATIONTYPE>", "<PINCODE>560038</PINCODE>",
		"<EMAIL>rao@example.com</EMAIL>", "<LEDGERCONTACT>Suresh Rao</LEDGERCONTACT>", "<INCOMETAXNUMBER>ABCDE1234F</INCOMETAXNUMBER>"} {
		if !strings.Contains(x, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestZeroRatedItemIsExempt(t *testing.T) {
	x := BuildStockItemMasterXML(OutboxMaster{Name: "Rice 25kg", Parent: "Grains", BaseUnit: "Bag", HSNCode: "1006", GSTRate: 0}, "Acme")
	mustWellFormed(t, x)
	if !strings.Contains(x, "<TAXABILITY>Exempt</TAXABILITY>") {
		t.Errorf("0%% item not exempt:\n%s", x)
	}
}

func TestAlreadyExistsIsLink(t *testing.T) {
	if !isAlreadyExists("Ledger 'Sharma' already exists") || isAlreadyExists("Group 'X' does not exist") {
		t.Fatal("already-exists detection wrong")
	}
}

func TestAlterUsesTallyName(t *testing.T) {
	x := BuildLedgerMasterXML(OutboxMaster{Action: "Alter", TallyName: "Sharma Stores", Name: "Sharma General Stores"}, "Acme")
	mustWellFormed(t, x)
	if !strings.Contains(x, `NAME="Sharma Stores" ACTION="Alter"`) || !strings.Contains(x, "<NAME>Sharma General Stores</NAME>") {
		t.Fatalf("alter must address the old name and rename:\n%s", x)
	}
	it := BuildStockItemMasterXML(OutboxMaster{Action: "Alter", TallyName: "Tea", Name: "Tea 500g", BaseUnit: "Pcs", AltUnit: "Box", Conversion: 12, GSTRate: 5}, "Acme")
	mustWellFormed(t, it)
	if strings.Contains(it, "BASEUNITS") || strings.Contains(it, "20170701") {
		t.Fatalf("alter must not touch units or back-date tax:\n%s", it)
	}
}

func TestCompoundUnitMasterXML(t *testing.T) {
	x := BuildCompoundUnitMasterXML(CompoundUnit{Name: "Case of 12 Box of 12 Pcs", First: "Case", Second: "Box of 12 Pcs", Conversion: 12}, "Acme")
	mustWellFormed(t, x)
	for _, want := range []string{`NAME="Case of 12 Box of 12 Pcs" ACTION="Create"`, "<ISSIMPLEUNIT>No</ISSIMPLEUNIT>",
		"<BASEUNITS>Case</BASEUNITS>", "<ADDITIONALUNITS>Box of 12 Pcs</ADDITIONALUNITS>", "<CONVERSION>12</CONVERSION>"} {
		if !strings.Contains(x, want) {
			t.Fatalf("missing %q in\n%s", want, x)
		}
	}
}

func TestVoucherNarration(t *testing.T) {
	x := BuildImportVoucherXML(OutboxVoucher{AppSyncTxnID: "t1", VoucherType: "RECEIPT", VoucherNumber: "R1", VoucherDate: "2026-12-11",
		PartyName: "Rao", NetAmount: 500, PaymentMode: "CHEQUE", Narration: "Cheque 004512 dated 15 Dec 2026, SBI"}, "Acme")
	mustWellFormed(t, x)
	if !strings.Contains(x, "<NARRATION>Cheque 004512 dated 15 Dec 2026, SBI</NARRATION>") {
		t.Errorf("narration missing:\n%s", x)
	}
	if strings.Contains(BuildImportVoucherXML(OutboxVoucher{AppSyncTxnID: "t2", VoucherType: "RECEIPT", PartyName: "Rao", NetAmount: 1}, "Acme"), "NARRATION") {
		t.Error("empty narration written")
	}
}

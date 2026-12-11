package tdlplan

import (
	"testing"
	"time"
)

func TestBuildMastersAndUnits(t *testing.T) {
	o := Outbox{Masters: []Master{
		{Kind: "LEDGER", ID: "p1", Action: "Create", Name: "Sharma & Sons", GSTIN: "29AB", Address: []string{"a", "b", "c", "d"}, CreditLimit: 50000},
		{Kind: "STOCK_ITEM", ID: "i1", Action: "Create", Name: "Soap", Parent: "Personal Care", BaseUnit: "Case of 12 Box of 12 Pcs",
			Units: []string{"Pcs", "Box", "Case"}, CompoundUnits: []CompoundUnit{{Name: "Box of 12 Pcs", First: "Box", Second: "Pcs", Conversion: 12},
				{Name: "Case of 12 Box of 12 Pcs", First: "Case", Second: "Box of 12 Pcs", Conversion: 12}}, GSTRate: 18, Rate: 50, RateUnit: "Box"},
		{Kind: "STOCK_ITEM", ID: "i2", Action: "Create", Name: "Oil", Parent: "Personal Care", BaseUnit: "Pcs", AltUnit: "Box", Conversion: 12, Units: []string{"Pcs", "Box"}},
		{Kind: "STOCK_ITEM", ID: "i3", Action: "Alter", TallyName: "Old Name", Name: "New Name", BaseUnit: "Pcs", Units: []string{"Nos"}},
	}}
	p := Build(o, Settings{}, time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC))
	if len(p.Units) != 5 || p.Units[3].IsSimple != "No" || p.Units[4].Second != "Box of 12 Pcs" {
		t.Fatalf("units: %+v", p.Units)
	}
	if len(p.Groups) != 1 || p.Groups[0].Name != "Personal Care" {
		t.Fatalf("groups: %+v", p.Groups)
	}
	led := p.Masters[0]
	if led.CreditLimit != -50000 || led.Address3 != "c, d" || led.GSTRegType != "Regular" || led.Parent != "Sundry Debtors" {
		t.Fatalf("ledger: %+v", led)
	}
	soap := p.Masters[1]
	if soap.AltUnit != "" || soap.BaseUnit != "Case of 12 Box of 12 Pcs" || soap.RateText != "50.00/Box" || soap.HalfRate != 9 {
		t.Fatalf("soap: %+v", soap)
	}
	if oil := p.Masters[2]; oil.Denominator != 1 || oil.Conversion != 12 {
		t.Fatalf("oil: %+v", oil)
	}
	alt := p.Masters[3]
	if alt.IsAlter != "Yes" || alt.BaseUnit != "" || alt.GSTFrom != "8-Dec-2026" {
		t.Fatalf("alter must not touch units and must date GST today: %+v", alt)
	}
}

func TestBuildVouchers(t *testing.T) {
	o := Outbox{LedgerMappings: map[string]string{"sales_ledger": "Sales 18%"}, Items: []Voucher{
		{AppSyncTxnID: "T1", VoucherType: "SALES_ORDER", VoucherNumber: "SO-1", VoucherDate: "2026-11-28", PartyName: "Sharma",
			GrossAmount: 100, NetAmount: 118, CGSTTotal: 9, SGSTTotal: 9,
			Lines: []Line{{ItemName: "Soap", LineTotal: 118, CGSTAmount: 9, SGSTAmount: 9, TallyQty: "1 Case 2 Box", TallyBilled: "1 Case 2 Box", TallyRate: 50, TallyRateUnit: "Box"}}},
		{AppSyncTxnID: "T2", VoucherType: "RECEIPT", VoucherDate: "2026-11-29", PartyName: "Sharma", NetAmount: 500, PaymentMode: "UPI", AgstRefNumber: "INV-9"},
	}}
	p := Build(o, Settings{OrderVoucherType: "OB Order"}, time.Now())
	v := p.Vouchers[0]
	if v.VoucherType != "OB Order" || v.Date != "28-Nov-2026" || v.LineCount != 1 || v.LedgerCount != 4 {
		t.Fatalf("order: %+v", v)
	}
	l := p.Lines["T1"][0]
	if l.ActualQty != "1 Case 2 Box" || l.RateText != "50.00/Box" || l.Amount != 100 {
		t.Fatalf("line: %+v", l)
	}
	le := p.Ledgers["T1"]
	if le[0].Amount != -118 || le[0].IsParty != "Yes" || le[0].DeemedPositive != "Yes" || le[1].Ledger != "Sales 18%" || le[1].Amount != 100 {
		t.Fatalf("ledgers: %+v", le)
	}
	r := p.Ledgers["T2"]
	if p.Vouchers[1].VoucherType != "Receipt" || len(p.Lines["T2"]) != 0 || r[0].BillRef != "INV-9" || r[0].BillAmount != 500 || r[1].Ledger != "HDFC Bank" || r[1].Amount != -500 {
		t.Fatalf("receipt: %+v %+v", p.Vouchers[1], r)
	}
}

func TestInboundStream(t *testing.T) {
	if InboundStream("VOUCHER", "Sales Order") != "VCH_SALES_ORDER" || InboundStream("VOUCHER", "Sales") != "" || InboundStream("LEDGER", "") != "LEDGER_PARTY" {
		t.Fatal("streams")
	}
}

func TestLedgerExtrasAndNarration(t *testing.T) {
	o := Outbox{
		Masters: []Master{{Kind: "LEDGER", ID: "p1", Action: "Create", Name: "Rao", GSTIN: "29ABCDE1234F1Z5", RegType: "COMPOSITION",
			Pincode: "560038", Email: "rao@example.com", Contact: "Suresh", PAN: "ABCDE1234F"}},
		Items: []Voucher{{AppSyncTxnID: "T9", VoucherType: "RECEIPT", VoucherDate: "2026-12-11", PartyName: "Rao", NetAmount: 10, Narration: "Ref UTR123"}},
	}
	p := Build(o, Settings{}, time.Now())
	m := p.Masters[0]
	if m.GSTRegType != "Composition" || m.Pincode != "560038" || m.Email != "rao@example.com" || m.Contact != "Suresh" || m.PAN != "ABCDE1234F" {
		t.Fatalf("ledger extras: %+v", m)
	}
	if p.Vouchers[0].Narration != "Ref UTR123" {
		t.Fatalf("narration: %+v", p.Vouchers[0])
	}
}

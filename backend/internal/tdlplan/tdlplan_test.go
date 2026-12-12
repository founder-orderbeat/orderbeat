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
		{Kind: "STOCK_ITEM", ID: "i2", Action: "Create", Name: "Oil", Parent: "Personal Care", BaseUnit: "Pcs", AltUnit: "Box", Denominator: 12, Conversion: 1, Units: []string{"Pcs", "Box"}},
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
	if oil := p.Masters[2]; oil.Denominator != 12 || oil.Conversion != 1 {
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

func TestBuildInvoices(t *testing.T) {
	line := Line{ItemName: "Soap", LineTotal: 118, CGSTAmount: 9, SGSTAmount: 9, TallyQty: "10 Pcs", TallyBilled: "10 Pcs", TallyRate: 10, TallyRateUnit: "Pcs"}
	split := line
	split.Batches = []Batch{{Godown: "Shop", Batch: "B1", Qty: "4 Pcs", Billed: "4 Pcs", Amount: 40}, {Godown: "Far", Batch: "B2", Qty: "6 Pcs", Billed: "6 Pcs", Amount: 60}}
	o := Outbox{Items: []Voucher{
		{AppSyncTxnID: "I", VoucherType: "SALES_INVOICE", VoucherNumber: "INV/1", VoucherDate: "2026-12-01", PartyName: "Sharma", NetAmount: 118, CGSTTotal: 9, SGSTTotal: 9,
			TallyType: "OB Sales", OrderNumber: "SO-1", OrderDate: "2026-11-28", PartyState: "Karnataka", Lines: []Line{split}},
		{AppSyncTxnID: "C", VoucherType: "CREDIT_NOTE", VoucherNumber: "CN/1", VoucherDate: "2026-12-02", PartyName: "Sharma", NetAmount: 118, CGSTTotal: 9, SGSTTotal: 9,
			InvoiceNumber: "INV/1", Lines: []Line{line}},
		{AppSyncTxnID: "O", VoucherType: "SALES_ORDER", VoucherNumber: "SO-2", PartyName: "Sharma", NetAmount: 118, Lines: []Line{line}},
	}}
	if p := Build(o, Settings{}, time.Now()); len(p.Vouchers) != 1 || p.Vouchers[0].TxnID != "O" {
		t.Fatalf("an older add-on was given invoices: %+v", p.Vouchers)
	}
	p := Build(o, Settings{Invoices: true}, time.Now())
	if v := p.Vouchers[0]; v.VoucherType != "OB Sales" || v.IsInvoice != "Yes" || v.OrderNo != "SO-1" || v.OrderDate != "28-Nov-2026" || v.LineCount != 2 {
		t.Errorf("invoice: %+v", v)
	}
	if l := p.Lines["I"]; len(l) != 2 || l[1].Godown != "Far" || l[1].Batch != "B2" || l[1].ActualQty != "6 Pcs" || l[1].Amount != 60 || l[1].SalesLedger != "Sales - GST" || l[1].OrderDue != "28-Nov-2026" {
		t.Errorf("invoice lines: %+v", l)
	}
	if v := p.Vouchers[2]; v.IsInvoice != "No" || p.Lines["O"][0].SalesLedger != "" || p.Lines["O"][0].Godown != "" {
		t.Errorf("order: %+v", v)
	}
	// Each voucher adds up to nothing, as Tally demands.
	for _, id := range []string{"I", "C"} {
		sum := 0.0
		for _, l := range p.Lines[id] {
			sum += l.Amount
		}
		for _, l := range p.Ledgers[id] {
			sum += l.Amount
		}
		if round2(sum) != 0 {
			t.Errorf("%s does not balance: %v", id, sum)
		}
	}
	if l := p.Ledgers["I"][0]; l.Amount != -118 || l.BillRef != "INV/1" || l.BillType != "New Ref" {
		t.Errorf("invoice's customer entry: %+v", l)
	}
	if l := p.Ledgers["C"][0]; l.Amount != 118 || l.BillRef != "INV/1" || l.BillType != "Agst Ref" || l.DeemedPositive != "No" || p.Lines["C"][0].DeemedPositive != "Yes" {
		t.Errorf("credit note's customer entry: %+v", l)
	}
}

func TestLedgersPerGSTRate(t *testing.T) {
	lm := map[string]string{"sales_ledger": "Sales A/c", "sales_ledger_5": "Sales @5%", "cgst_ledger": "CGST 9%", "cgst_ledger_5": "CGST 2.5%", "sgst_ledger": "SGST 9%"}
	lines := []Line{
		{ItemName: "Rice", GSTRate: 5, LineTotal: 105, CGSTAmount: 2.5, SGSTAmount: 2.5, TallyQty: "1 Bag", TallyBilled: "1 Bag", TallyRate: 100, TallyRateUnit: "Bag"},
		{ItemName: "Soap", GSTRate: 18, LineTotal: 118, CGSTAmount: 9, SGSTAmount: 9, TallyQty: "1 Box", TallyBilled: "1 Box", TallyRate: 100, TallyRateUnit: "Box"},
	}
	o := Outbox{LedgerMappings: lm, Items: []Voucher{{AppSyncTxnID: "O", VoucherType: "SALES_ORDER", VoucherNumber: "SO-1", VoucherDate: "2026-12-01", PartyName: "Sharma",
		GrossAmount: 200, NetAmount: 223, CGSTTotal: 11.5, SGSTTotal: 11.5, Lines: lines}}}
	got := map[string]float64{}
	for _, l := range Build(o, Settings{}, time.Now()).Ledgers["O"] {
		got[l.Ledger] = l.Amount
	}
	want := map[string]float64{"Sharma": -223, "Sales @5%": 100, "Sales A/c": 100, "CGST 2.5%": 2.5, "CGST 9%": 9, "SGST 9%": 11.5}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: got %v, want %v (all: %v)", k, got[k], v, got)
		}
	}
}

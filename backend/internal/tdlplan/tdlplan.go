// Package tdlplan turns OrderBeat's Tally outbox (the same work the LAN agent
// receives) into flat lists the TallyPrime add-on can walk one at a time.
// TDL reads flat JSON reliably; nested arrays are not, so every list here is
// one level deep and children (voucher lines, ledger entries) are fetched
// separately by voucher.
package tdlplan

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ---- Input: the outbox JSON from GET /v1/sync/outbox/pending ----

type Outbox struct {
	Items          []Voucher         `json:"items"`
	Masters        []Master          `json:"masters"`
	LedgerMappings map[string]string `json:"ledger_mappings"`
	SyncHalted     bool              `json:"sync_halted"`
	HaltReason     string            `json:"halt_reason"`
}

type CompoundUnit struct {
	Name       string  `json:"name"`
	First      string  `json:"first"`
	Second     string  `json:"second"`
	Conversion float64 `json:"conversion"`
}

type Master struct {
	Kind          string         `json:"kind"`
	ID            string         `json:"id"`
	Action        string         `json:"action"`
	TallyName     string         `json:"tally_name"`
	ChangedAt     string         `json:"changed_at"`
	Name          string         `json:"name"`
	Parent        string         `json:"parent"`
	Phone         string         `json:"phone"`
	GSTIN         string         `json:"gstin"`
	StateName     string         `json:"state_name"`
	Address       []string       `json:"address"`
	CreditLimit   float64        `json:"credit_limit"`
	Pincode       string         `json:"pincode"`
	Email         string         `json:"email"`
	Contact       string         `json:"contact_person"`
	PAN           string         `json:"pan"`
	RegType       string         `json:"gst_registration_type"`
	HSNCode       string         `json:"hsn_code"`
	GSTRate       float64        `json:"gst_rate"`
	BaseUnit      string         `json:"base_unit"`
	AltUnit       string         `json:"alt_unit"`
	Denominator   float64        `json:"denominator"`
	Conversion    float64        `json:"conversion"`
	Rate          float64        `json:"rate"`
	RateUnit      string         `json:"rate_unit"`
	Units         []string       `json:"units"`
	CompoundUnits []CompoundUnit `json:"compound_units"`
}

type Line struct {
	ItemName      string  `json:"item_name"`
	Boxes         int     `json:"boxes"`
	FreeBoxes     int     `json:"free_boxes"`
	UnitRate      float64 `json:"unit_rate"`
	GSTRate       float64 `json:"gst_rate"`
	CGSTAmount    float64 `json:"cgst_amount"`
	SGSTAmount    float64 `json:"sgst_amount"`
	IGSTAmount    float64 `json:"igst_amount"`
	LineTotal     float64 `json:"line_total"`
	TallyQty      string  `json:"tally_qty"`
	TallyBilled   string  `json:"tally_billed_qty"`
	TallyRate     float64 `json:"tally_rate"`
	TallyRateUnit string  `json:"tally_rate_unit"`
	Batches       []Batch `json:"batches"`
}

// Batch is the part of a line taken from one godown and batch.
type Batch struct {
	Godown string  `json:"godown"`
	Batch  string  `json:"batch"`
	Qty    string  `json:"tally_qty"`
	Billed string  `json:"tally_billed_qty"`
	Amount float64 `json:"amount"`
}

type Voucher struct {
	AppSyncTxnID  string  `json:"app_sync_txn_id"`
	VoucherType   string  `json:"voucher_type"`
	VoucherNumber string  `json:"voucher_number"`
	VoucherDate   string  `json:"voucher_date"` // YYYY-MM-DD
	PartyName     string  `json:"party_name"`
	GrossAmount   float64 `json:"gross_amount"`
	NetAmount     float64 `json:"net_amount"`
	CGSTTotal     float64 `json:"cgst_total"`
	SGSTTotal     float64 `json:"sgst_total"`
	IGSTTotal     float64 `json:"igst_total"`
	PaymentMode   string  `json:"payment_mode"`
	AgstRefNumber string  `json:"agst_ref_number"`
	Narration     string  `json:"narration"`
	// Invoices and credit notes made in OrderBeat.
	TallyType     string `json:"tally_voucher_type"`
	OrderNumber   string `json:"order_number"`
	OrderDate     string `json:"order_date"`
	DueDate       string `json:"due_date"`
	InvoiceNumber string `json:"invoice_number"` // credit notes: the invoice taken back
	PartyGSTIN    string `json:"party_gstin"`
	PartyState    string `json:"party_state"`
	Godown        string `json:"godown"`
	Lines         []Line `json:"lines"`
}

// Settings are the company's add-on settings that shape the plan.
type Settings struct {
	OrderVoucherType   string
	ReceiptVoucherType string
	// Invoices is false for an add-on too old to write them.
	Invoices bool
}

// InvoiceVersion is the first add-on that writes invoices and credit notes.
const InvoiceVersion = "13.31.0"

// ---- Output: flat lists for TDL. Booleans are "Yes"/"No" text, dates are
// Tally's "2-Jan-2006" form, amounts follow Tally's sign (negative = debit).

type Unit struct {
	Name       string  `json:"name"`
	IsSimple   string  `json:"is_simple"`
	First      string  `json:"first"`
	Second     string  `json:"second"`
	Conversion float64 `json:"conversion"`
}

type Group struct {
	Name string `json:"name"`
}

type MasterOut struct {
	Kind        string  `json:"kind"` // LEDGER | STOCK_ITEM
	ID          string  `json:"id"`
	IsAlter     string  `json:"is_alter"`
	TallyName   string  `json:"tally_name"` // object to alter (current Tally name)
	ChangedAt   string  `json:"changed_at"`
	Name        string  `json:"name"`
	Parent      string  `json:"parent"`
	Phone       string  `json:"phone"`
	GSTIN       string  `json:"gstin"`
	GSTRegType  string  `json:"gst_reg_type"`
	StateName   string  `json:"state_name"`
	Address1    string  `json:"address1"`
	Address2    string  `json:"address2"`
	Address3    string  `json:"address3"`
	Pincode     string  `json:"pincode"`
	Email       string  `json:"email"`
	Contact     string  `json:"contact_person"`
	PAN         string  `json:"pan"`
	CreditLimit float64 `json:"credit_limit"` // Tally sign: negative for a debtor
	HSNCode     string  `json:"hsn_code"`
	GSTRate     float64 `json:"gst_rate"`
	HalfRate    float64 `json:"half_rate"`
	GSTFrom     string  `json:"gst_from"`
	BaseUnit    string  `json:"base_unit"`
	AltUnit     string  `json:"alt_unit"`
	Denominator float64 `json:"denominator"`
	Conversion  float64 `json:"conversion"`
	RateText    string  `json:"rate_text"` // "50.00/Box", "" when none
}

type VoucherOut struct {
	TxnID       string  `json:"txn_id"`
	VoucherType string  `json:"voucher_type"` // Tally voucher type name
	Kind        string  `json:"kind"`         // ORDER | RECEIPT | SALES | CREDIT_NOTE | DELIVERY_NOTE
	Number      string  `json:"number"`
	Date        string  `json:"date"`
	Party       string  `json:"party"`
	Narration   string  `json:"narration"`
	Amount      float64 `json:"amount"`
	LineCount   int     `json:"line_count"`
	LedgerCount int     `json:"ledger_count"`
	IsInvoice   string  `json:"is_invoice"` // Yes: an invoice or credit note
	Reference   string  `json:"reference"`
	OrderNo     string  `json:"order_no"`
	OrderDate   string  `json:"order_date"`
	PartyGSTIN  string  `json:"party_gstin"`
	PartyState  string  `json:"party_state"`
}

type LineOut struct {
	LineNo    int     `json:"line_no"`
	Item      string  `json:"item"`
	ActualQty string  `json:"actual_qty"`
	BilledQty string  `json:"billed_qty"`
	RateText  string  `json:"rate_text"`
	Amount    float64 `json:"amount"`
	// A line from several batches is sent as several lines, so nothing is nested.
	DeemedPositive string `json:"deemed_positive"`
	SalesLedger    string `json:"sales_ledger"` // invoices: the ledger the goods are booked to
	Godown         string `json:"godown"`       // "" = leave it to Tally
	Batch          string `json:"batch"`
	OrderNo        string `json:"order_no"`
	OrderDue       string `json:"order_due"`
}

type LedgerOut struct {
	EntryNo        int     `json:"entry_no"`
	Ledger         string  `json:"ledger"`
	Amount         float64 `json:"amount"`
	DeemedPositive string  `json:"deemed_positive"`
	IsParty        string  `json:"is_party"`
	BillRef        string  `json:"bill_ref"`
	BillAmount     float64 `json:"bill_amount"`
	BillType       string  `json:"bill_type"`
}

type Plan struct {
	Units    []Unit                 `json:"units"`
	Groups   []Group                `json:"groups"`
	Masters  []MasterOut            `json:"masters"`
	Vouchers []VoucherOut           `json:"vouchers"`
	Lines    map[string][]LineOut   `json:"lines"`
	Ledgers  map[string][]LedgerOut `json:"ledgers"`
}

func yn(b bool) string {
	if b {
		return "Yes"
	}
	return "No"
}

// TallyDate turns "2026-11-28" into "28-Nov-2026"; anything else is kept.
func TallyDate(iso string) string {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(iso))
	if err != nil {
		return strings.TrimSpace(iso)
	}
	return t.Format("2-Jan-2006")
}

func rateText(rate float64, unit string) string {
	if strings.TrimSpace(unit) == "" || rate <= 0 {
		return ""
	}
	r := strconv.FormatFloat(rate, 'f', -1, 64)
	if !strings.Contains(r, ".") {
		r += ".00"
	}
	return r + "/" + strings.TrimSpace(unit)
}

func mapping(m map[string]string, key, fallback string) string {
	if v := strings.TrimSpace(m[key]); v != "" {
		return v
	}
	return fallback
}

func round2(v float64) float64 {
	s := strconv.FormatFloat(v, 'f', 2, 64)
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

// Build makes the plan. now is the date edits apply from (GST/price on alter).
func Build(o Outbox, st Settings, now time.Time) Plan {
	if st.OrderVoucherType == "" {
		st.OrderVoucherType = "Sales Order"
	}
	if st.ReceiptVoucherType == "" {
		st.ReceiptVoucherType = "Receipt"
	}
	p := Plan{Units: []Unit{}, Groups: []Group{}, Masters: []MasterOut{}, Vouchers: []VoucherOut{},
		Lines: map[string][]LineOut{}, Ledgers: map[string][]LedgerOut{}}
	seenUnit, seenGroup := map[string]bool{}, map[string]bool{}
	addUnit := func(u Unit) {
		k := strings.ToLower(strings.TrimSpace(u.Name))
		if k == "" || seenUnit[k] {
			return
		}
		seenUnit[k] = true
		p.Units = append(p.Units, u)
	}

	for _, m := range o.Masters {
		alter := strings.EqualFold(m.Action, "Alter") && strings.TrimSpace(m.TallyName) != ""
		out := MasterOut{Kind: strings.ToUpper(m.Kind), ID: m.ID, IsAlter: yn(alter), TallyName: m.TallyName,
			ChangedAt: m.ChangedAt, Name: strings.TrimSpace(m.Name), Parent: strings.TrimSpace(m.Parent)}
		switch out.Kind {
		case "LEDGER":
			if out.Parent == "" {
				out.Parent = "Sundry Debtors"
			}
			out.Phone, out.GSTIN, out.StateName = m.Phone, strings.TrimSpace(m.GSTIN), m.StateName
			out.GSTRegType = "Unregistered/Consumer"
			if out.GSTIN != "" {
				out.GSTRegType = "Regular"
				if strings.EqualFold(m.RegType, "COMPOSITION") {
					out.GSTRegType = "Composition"
				}
			}
			out.Pincode, out.Email, out.Contact, out.PAN = m.Pincode, m.Email, m.Contact, m.PAN
			addr := append([]string{}, m.Address...)
			for len(addr) > 3 { // Tally shows any number; keep the add-on simple
				addr[2] = addr[2] + ", " + addr[3]
				addr = append(addr[:3], addr[4:]...)
			}
			for i, a := range addr {
				switch i {
				case 0:
					out.Address1 = a
				case 1:
					out.Address2 = a
				case 2:
					out.Address3 = a
				}
			}
			if m.CreditLimit > 0 {
				out.CreditLimit = -m.CreditLimit // a debtor's limit is a debit
			}
		case "STOCK_ITEM":
			if strings.EqualFold(out.Parent, "Primary") {
				out.Parent = ""
			}
			if !alter {
				for _, u := range m.Units {
					addUnit(Unit{Name: strings.TrimSpace(u), IsSimple: "Yes"})
				}
				for _, c := range m.CompoundUnits {
					addUnit(Unit{Name: c.Name, IsSimple: "No", First: c.First, Second: c.Second, Conversion: c.Conversion})
				}
				out.BaseUnit, out.AltUnit = m.BaseUnit, m.AltUnit
				if m.AltUnit != "" && m.Conversion > 0 {
					out.Denominator, out.Conversion = m.Denominator, m.Conversion
					if out.Denominator <= 0 {
						out.Denominator = 1
					}
				}
			}
			if g := out.Parent; g != "" && !seenGroup[strings.ToLower(g)] {
				seenGroup[strings.ToLower(g)] = true
				p.Groups = append(p.Groups, Group{Name: g})
			}
			out.HSNCode, out.GSTRate, out.HalfRate = m.HSNCode, m.GSTRate, m.GSTRate/2
			out.GSTFrom = "1-Jul-2017"
			if alter {
				out.GSTFrom = now.Format("2-Jan-2006")
			}
			out.RateText = rateText(m.Rate, m.RateUnit)
		default:
			continue
		}
		p.Masters = append(p.Masters, out)
	}

	for _, v := range o.Items {
		kind := strings.ToUpper(v.VoucherType)
		invoice := kind == "SALES_INVOICE" || kind == "CREDIT_NOTE"
		if invoice && !st.Invoices {
			continue // an older add-on would book it wrongly; it waits
		}
		vo := VoucherOut{IsInvoice: yn(invoice), TxnID: v.AppSyncTxnID, Number: v.VoucherNumber, Date: TallyDate(v.VoucherDate),
			Party: v.PartyName, Narration: v.Narration, Amount: round2(v.NetAmount)}
		switch strings.ToUpper(v.VoucherType) {
		case "RECEIPT":
			vo.Kind, vo.VoucherType = "RECEIPT", st.ReceiptVoucherType
		case "SALES_INVOICE", "SALES":
			vo.Kind, vo.VoucherType = "SALES", "Sales"
		case "CREDIT_NOTE":
			vo.Kind, vo.VoucherType, vo.Reference = "CREDIT_NOTE", "Credit Note", v.InvoiceNumber
		case "DELIVERY_NOTE":
			vo.Kind, vo.VoucherType = "DELIVERY_NOTE", "Delivery Note"
		default:
			vo.Kind, vo.VoucherType = "ORDER", st.OrderVoucherType
		}
		sign, goodsIn, salesLedger := 1.0, "No", ""
		if invoice {
			vo.OrderNo, vo.OrderDate = v.OrderNumber, TallyDate(v.OrderDate)
			vo.PartyGSTIN, vo.PartyState = v.PartyGSTIN, v.PartyState
			salesLedger = mapping(o.LedgerMappings, "sales_ledger", "Sales - GST")
			if t := strings.TrimSpace(v.TallyType); t != "" {
				vo.VoucherType = t
			}
			if vo.Kind == "CREDIT_NOTE" {
				sign, goodsIn = -1, "Yes"
			}
		}
		due := v.DueDate
		if due == "" {
			due = v.OrderDate
		}
		lines := []LineOut{}
		for i, l := range v.Lines {
			actual, billed, rt := lineQty(l)
			taxable := l.LineTotal - (l.CGSTAmount + l.SGSTAmount + l.IGSTAmount)
			if taxable <= 0 {
				taxable = l.LineTotal
			}
			lo := LineOut{LineNo: i + 1, Item: l.ItemName, ActualQty: actual, BilledQty: billed, RateText: rt, Amount: round2(sign * taxable),
				DeemedPositive: goodsIn, SalesLedger: salesLedger, OrderNo: v.OrderNumber}
			if invoice {
				lo.SalesLedger = ledgerFor(o.LedgerMappings, "sales_ledger", l.GSTRate, salesLedger)
			}
			if v.OrderNumber != "" {
				lo.OrderDue = TallyDate(due)
			}
			if len(l.Batches) == 0 {
				if lo.OrderNo != "" || (invoice && v.Godown != "") {
					lo.Godown, lo.Batch = v.Godown, "Primary Batch"
					if lo.Godown == "" {
						lo.Godown = "Main Location"
					}
				}
				lines = append(lines, lo)
			}
			for _, b := range l.Batches {
				part := lo
				part.Godown, part.Batch, part.ActualQty, part.BilledQty, part.Amount = b.Godown, b.Batch, b.Qty, b.Billed, round2(sign*b.Amount)
				lines = append(lines, part)
			}
		}
		if vo.Kind == "RECEIPT" {
			lines = []LineOut{}
		}
		ledgers := ledgerEntries(v, vo.Kind, invoice, o.LedgerMappings)
		vo.LineCount, vo.LedgerCount = len(lines), len(ledgers)
		p.Lines[vo.TxnID] = lines
		p.Ledgers[vo.TxnID] = ledgers
		p.Vouchers = append(p.Vouchers, vo)
	}
	return p
}

// lineQty mirrors the LAN agent: unit-aware text when the server knows the
// item's units, otherwise the legacy box quantity.
func lineQty(l Line) (actual, billed, rate string) {
	if strings.TrimSpace(l.TallyBilled) != "" && strings.TrimSpace(l.TallyRateUnit) != "" {
		actual = l.TallyQty
		if strings.TrimSpace(actual) == "" {
			actual = l.TallyBilled
		}
		r := strconv.FormatFloat(l.TallyRate, 'f', -1, 64)
		if !strings.Contains(r, ".") {
			r += ".00"
		}
		return actual, l.TallyBilled, r + "/" + l.TallyRateUnit
	}
	actualBoxes := l.Boxes + l.FreeBoxes
	if actualBoxes <= 0 {
		actualBoxes = 1
	}
	billedBoxes := l.Boxes
	if billedBoxes <= 0 {
		billedBoxes = actualBoxes
	}
	return fmt.Sprintf("%d Box", actualBoxes), fmt.Sprintf("%d Box", billedBoxes), fmt.Sprintf("%.2f/Box", l.UnitRate)
}

// ledgerEntries mirrors the LAN agent's voucher XML, with Tally's signs.
func ledgerEntries(v Voucher, kind string, invoice bool, lm map[string]string) []LedgerOut {
	var out []LedgerOut
	billType := "Agst Ref"
	add := func(name string, amount float64, deemed, party bool, ref string) {
		out = append(out, LedgerOut{EntryNo: len(out) + 1, Ledger: name, Amount: round2(amount),
			DeemedPositive: yn(deemed), IsParty: yn(party), BillRef: ref, BillType: map[bool]string{true: billType, false: ""}[ref != ""], BillAmount: map[bool]float64{true: round2(amount), false: 0}[ref != ""]})
	}
	if kind == "RECEIPT" {
		counter := mapping(lm, "cash_ledger", "Cash")
		switch strings.ToUpper(strings.TrimSpace(v.PaymentMode)) {
		case "BANK", "UPI", "CHEQUE", "NEFT":
			counter = mapping(lm, "bank_ledger", "HDFC Bank")
		}
		add(v.PartyName, v.NetAmount, false, true, strings.TrimSpace(v.AgstRefNumber))
		add(counter, -v.NetAmount, true, false, "")
		return out
	}
	taxable := v.GrossAmount
	if taxable <= 0 {
		taxable = v.NetAmount - (v.CGSTTotal + v.SGSTTotal + v.IGSTTotal)
	}
	if taxable <= 0 {
		taxable = v.NetAmount
	}
	// An invoice's goods are booked on its item lines, not here.
	sign, ref := 1.0, ""
	if kind == "CREDIT_NOTE" {
		sign, ref = -1, strings.TrimSpace(v.InvoiceNumber)
	} else if invoice {
		billType, ref = "New Ref", strings.TrimSpace(v.VoucherNumber)
	}
	add(v.PartyName, -sign*v.NetAmount, sign > 0, true, ref)
	if !invoice {
		lineTaxable := func(l Line) float64 { return l.LineTotal - (l.CGSTAmount + l.SGSTAmount + l.IGSTAmount) }
		for _, p := range splitByRate(lm, "sales_ledger", "Sales - GST", taxable, v.Lines, lineTaxable) {
			add(p.ledger, p.amount, false, false, "")
		}
	}
	for _, t := range []struct {
		key, ledger string
		total       float64
		line        func(Line) float64
	}{
		{"cgst_ledger", "Output CGST", v.CGSTTotal, func(l Line) float64 { return l.CGSTAmount }},
		{"sgst_ledger", "Output SGST", v.SGSTTotal, func(l Line) float64 { return l.SGSTAmount }},
		{"igst_ledger", "Output IGST", v.IGSTTotal, func(l Line) float64 { return l.IGSTAmount }},
	} {
		for _, p := range splitByRate(lm, t.key, t.ledger, t.total, v.Lines, t.line) {
			add(p.ledger, sign*p.amount, sign < 0, false, "")
		}
	}
	return out
}

// InboundStream says which OrderBeat stream a Tally voucher type belongs to,
// matching what the LAN agent sends; "" means OrderBeat does not take it.
func InboundStream(kind, voucherType string) string {
	switch strings.ToUpper(strings.TrimSpace(kind)) {
	case "LEDGER":
		return "LEDGER_PARTY"
	case "STOCK_ITEM":
		return "STOCK_ITEM"
	case "VOUCHER":
		if strings.Contains(strings.ToLower(voucherType), "order") {
			return "VCH_SALES_ORDER"
		}
	}
	return ""
}

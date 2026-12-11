package main

import (
	"fmt"
	"html"
	"strings"
)

// Sales vouchers for invoices made in OrderBeat, and the order numbers that
// let Tally tick an order off when it is billed.

// batchesXML is the part of an item line that says which godown and batch it
// is from and which order it belongs to. The server sends an order number only
// to companies that bill in OrderBeat, and batches only to those that asked.
func batchesXML(v OutboxVoucher, l OutboxLine, actualQty, billedQty string, sign, amount float64) string {
	list := l.Batches
	if len(list) == 0 {
		if v.OrderNumber == "" && (v.Godown == "" || v.VoucherType == "SALES_ORDER") {
			return ""
		}
		godown := v.Godown
		if godown == "" {
			godown = "Main Location"
		}
		list = []OutboxBatch{{Godown: godown, Batch: "Primary Batch", TallyQty: actualQty, TallyBilled: billedQty, Amount: amount}}
	}
	order := ""
	if v.OrderNumber != "" {
		due := v.DueDate
		if due == "" {
			due = v.OrderDate
		}
		order = fmt.Sprintf(`
                <ORDERNO>%s</ORDERNO>
                <ORDERDUEDATE>%s</ORDERDUEDATE>`, html.EscapeString(v.OrderNumber), strings.ReplaceAll(due, "-", ""))
	}
	out := ""
	for _, b := range list {
		out += fmt.Sprintf(`
              <BATCHALLOCATIONS.LIST>
                <GODOWNNAME>%s</GODOWNNAME>
                <BATCHNAME>%s</BATCHNAME>%s
                <AMOUNT>%.2f</AMOUNT>
                <ACTUALQTY>%s</ACTUALQTY>
                <BILLEDQTY>%s</BILLEDQTY>
              </BATCHALLOCATIONS.LIST>`,
			html.EscapeString(b.Godown), html.EscapeString(b.Batch), order, sign*b.Amount,
			html.EscapeString(b.TallyQty), html.EscapeString(b.TallyBilled))
	}
	return out
}

// BuildSalesVoucherXML is an item invoice: each line carries its sales ledger,
// then the customer and the taxes. A credit note is the same with the signs
// turned round.
func BuildSalesVoucherXML(v OutboxVoucher, companyName string, lm map[string]string) string {
	esc := html.EscapeString
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	tallyType := v.TallyType
	if tallyType == "" {
		tallyType = "Sales"
	}
	// Tally's signs: what the customer owes is a debit, which is negative.
	credit := v.VoucherType == "CREDIT_NOTE"
	sign, goodsIn, partyIn := 1.0, "No", "Yes"
	billName, billType := v.VoucherNumber, "New Ref"
	if credit {
		sign, goodsIn, partyIn = -1, "Yes", "No"
		billName, billType = v.InvoiceNumber, "Agst Ref"
	}
	date := strings.ReplaceAll(v.VoucherDate, "-", "")
	w(`<ENVELOPE>
  <HEADER><TALLYREQUEST>Import Data</TALLYREQUEST></HEADER>
  <BODY>
    <IMPORTDATA>
      <REQUESTDESC>
        <REPORTNAME>Vouchers</REPORTNAME>
        <STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY></STATICVARIABLES>
      </REQUESTDESC>
      <REQUESTDATA>
        <TALLYMESSAGE xmlns:UDF="TallyUDF">
          <VOUCHER REMOTEID="%s" VCHTYPE="%s" ACTION="Create" OBJVIEW="Invoice Voucher View">
            <DATE>%s</DATE>
            <VOUCHERTYPENAME>%s</VOUCHERTYPENAME>
            <VOUCHERNUMBER>%s</VOUCHERNUMBER>
            <PARTYLEDGERNAME>%s</PARTYLEDGERNAME>
            <PARTYNAME>%s</PARTYNAME>
            <PERSISTEDVIEW>Invoice Voucher View</PERSISTEDVIEW>
            <ISINVOICE>Yes</ISINVOICE>%s`,
		esc(companyName), esc(v.AppSyncTxnID), esc(tallyType), date, esc(tallyType), esc(v.VoucherNumber),
		esc(v.PartyName), esc(v.PartyName), narrationXML(v.Narration))
	if v.PartyState != "" {
		w(`
            <STATENAME>%s</STATENAME>
            <PLACEOFSUPPLY>%s</PLACEOFSUPPLY>
            <COUNTRYOFRESIDENCE>India</COUNTRYOFRESIDENCE>`, esc(v.PartyState), esc(v.PartyState))
	}
	if v.PartyGSTIN != "" {
		w(`
            <PARTYGSTIN>%s</PARTYGSTIN>`, esc(v.PartyGSTIN))
	}
	if v.OrderNumber != "" {
		w(`
            <INVOICEORDERLIST.LIST>
              <BASICORDERDATE>%s</BASICORDERDATE>
              <BASICPURCHASEORDERNO>%s</BASICPURCHASEORDERNO>
            </INVOICEORDERLIST.LIST>`, strings.ReplaceAll(v.OrderDate, "-", ""), esc(v.OrderNumber))
	}
	if credit {
		w(`
            <REFERENCE>%s</REFERENCE>`, esc(v.InvoiceNumber))
	}
	b.WriteString(udfXML(v.Fields))
	sales := resolveLedgerMapping(lm, "sales_ledger", "Sales - GST")
	for _, l := range v.Lines {
		taxable := l.LineTotal - (l.CGSTAmount + l.SGSTAmount + l.IGSTAmount)
		actual, billed, rate := lineTallyQty(l)
		w(`
            <ALLINVENTORYENTRIES.LIST>
              <STOCKITEMNAME>%s</STOCKITEMNAME>
              <ISDEEMEDPOSITIVE>%s</ISDEEMEDPOSITIVE>
              <RATE>%s</RATE>
              <ACTUALQTY>%s</ACTUALQTY>
              <BILLEDQTY>%s</BILLEDQTY>
              <AMOUNT>%.2f</AMOUNT>%s
              <ACCOUNTINGALLOCATIONS.LIST>
                <LEDGERNAME>%s</LEDGERNAME>
                <ISDEEMEDPOSITIVE>%s</ISDEEMEDPOSITIVE>
                <AMOUNT>%.2f</AMOUNT>
              </ACCOUNTINGALLOCATIONS.LIST>
            </ALLINVENTORYENTRIES.LIST>`,
			esc(l.ItemName), goodsIn, esc(rate), esc(actual), esc(billed), sign*taxable, batchesXML(v, l, actual, billed, sign, taxable), esc(sales), goodsIn, sign*taxable)
	}
	w(`
            <LEDGERENTRIES.LIST>
              <LEDGERNAME>%s</LEDGERNAME>
              <ISDEEMEDPOSITIVE>%s</ISDEEMEDPOSITIVE>
              <ISPARTYLEDGER>Yes</ISPARTYLEDGER>
              <AMOUNT>%.2f</AMOUNT>
              <BILLALLOCATIONS.LIST>
                <NAME>%s</NAME>
                <BILLTYPE>%s</BILLTYPE>
                <AMOUNT>%.2f</AMOUNT>
              </BILLALLOCATIONS.LIST>
            </LEDGERENTRIES.LIST>`, esc(v.PartyName), partyIn, -sign*v.NetAmount, esc(billName), billType, -sign*v.NetAmount)
	for _, t := range []struct {
		key, ledger string
		amount      float64
	}{
		{"cgst_ledger", "Output CGST", v.CGSTTotal},
		{"sgst_ledger", "Output SGST", v.SGSTTotal},
		{"igst_ledger", "Output IGST", v.IGSTTotal},
	} {
		if t.amount > 0 {
			w(`
            <LEDGERENTRIES.LIST>
              <LEDGERNAME>%s</LEDGERNAME>
              <ISDEEMEDPOSITIVE>%s</ISDEEMEDPOSITIVE>
              <AMOUNT>%.2f</AMOUNT>
            </LEDGERENTRIES.LIST>`, esc(resolveLedgerMapping(lm, t.key, t.ledger)), goodsIn, sign*t.amount)
		}
	}
	b.WriteString(`
          </VOUCHER>
        </TALLYMESSAGE>
      </REQUESTDATA>
    </IMPORTDATA>
  </BODY>
</ENVELOPE>`)
	return b.String()
}

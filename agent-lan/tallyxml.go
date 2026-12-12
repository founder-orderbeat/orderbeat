package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"
)

type TallyResponse struct {
	Created     int    `xml:"BODY>DATA>IMPORTRESULT>CREATED"`
	Altered     int    `xml:"BODY>DATA>IMPORTRESULT>ALTERED"`
	LastVchID   int64  `xml:"BODY>DATA>IMPORTRESULT>LASTVCHID"`
	RemoteID    string `xml:"BODY>DATA>IMPORTRESULT>REMOTEID"`
	LineError   string `xml:"BODY>DATA>IMPORTRESULT>LINEERROR"`
	FlatErr     string `xml:"LINEERROR"`
	BodyErr     string `xml:"BODY>DATA>LINEERROR"`
	Status      int    `xml:"HEADER>STATUS"`
	CompanyName string `xml:"BODY>DATA>COMPANY>NAME"`
	CompanyGUID string `xml:"BODY>DATA>COMPANY>GUID"`
	// A real TallyPrime answers an import with a bare RESPONSE of counts.
	FlatCreated    *int  `xml:"CREATED"`
	FlatAltered    *int  `xml:"ALTERED"`
	FlatCombined   *int  `xml:"COMBINED"`
	FlatErrors     int   `xml:"ERRORS"`
	FlatExceptions int   `xml:"EXCEPTIONS"`
	FlatLastVchID  int64 `xml:"LASTVCHID"`
	Errors         int   `xml:"BODY>DATA>IMPORTRESULT>ERRORS"`
	Exceptions     int   `xml:"BODY>DATA>IMPORTRESULT>EXCEPTIONS"`
}

func CheckTallyExportError(raw []byte) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "empty XML response from Tally"
	}
	var parsed TallyResponse
	if err := xml.Unmarshal(trimmed, &parsed); err != nil {
		return fmt.Sprintf("malformed Tally XML: %v", err)
	}
	if strings.TrimSpace(parsed.LineError) != "" {
		return strings.TrimSpace(parsed.LineError)
	}
	if strings.TrimSpace(parsed.FlatErr) != "" {
		return strings.TrimSpace(parsed.FlatErr)
	}
	if strings.TrimSpace(parsed.BodyErr) != "" {
		return strings.TrimSpace(parsed.BodyErr)
	}
	return ""
}

func CheckCompanyInfo(raw []byte, expectedName, expectedGUID string) string {
	var parsed TallyResponse
	if err := xml.Unmarshal(bytes.TrimSpace(raw), &parsed); err != nil {
		return ""
	}
	if parsed.CompanyGUID != "" && expectedGUID != "" && !strings.EqualFold(strings.TrimSpace(parsed.CompanyGUID), strings.TrimSpace(expectedGUID)) {
		return fmt.Sprintf("Tally active company GUID mismatch: open=%q expected=%q", parsed.CompanyGUID, expectedGUID)
	}
	if parsed.CompanyName != "" && expectedName != "" && !strings.EqualFold(strings.TrimSpace(parsed.CompanyName), strings.TrimSpace(expectedName)) {
		return fmt.Sprintf("Tally active company mismatch: open=%q expected=%q", parsed.CompanyName, expectedName)
	}
	return ""
}

func BuildCompanyInfoXML() string {
	return `<ENVELOPE><HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Data</TYPE><ID>OrderBeatCompanyInfo</ID></HEADER></ENVELOPE>`
}

type TallyDeltaLedger struct {
	GUID           string    `xml:"GUID"`
	AlterID        int64     `xml:"ALTERID"`
	Name           string    `xml:"NAME"`
	NameAttr       string    `xml:"NAME,attr"` // where Tally actually puts it
	Parent         string    `xml:"PARENT"`
	Phone          string    `xml:"LEDGERPHONE"`
	GSTIN          string    `xml:"PARTYGSTIN"`
	StateName      string    `xml:"LEDSTATENAME"`
	Mobile         string    `xml:"LEDGERMOBILE"`
	CreditLimit    string    `xml:"CREDITLIMIT"`
	ClosingBalance *string   `xml:"CLOSINGBALANCE"`
	Rest           []xmlNode `xml:",any"` // everything else: the switched-on fields
}

type TallyDeltaItem struct {
	GUID          string `xml:"GUID"`
	AlterID       int64  `xml:"ALTERID"`
	Name          string `xml:"NAME"`
	NameAttr      string `xml:"NAME,attr"` // where Tally actually puts it
	Parent        string `xml:"PARENT"`
	HSNCode       string `xml:"HSNCODE"`
	GSTRate       string `xml:"GSTRATE"`
	StandardPrice string `xml:"STANDARDPRICE"`
	StandardCost  string `xml:"STANDARDCOST"`
	// Unit fields. Tally renders numbers with padding/units (" 12", "12 Pcs"),
	// so they are kept as strings and parsed with TallyNumber.
	BaseUnits       string    `xml:"BASEUNITS"`
	AdditionalUnits string    `xml:"ADDITIONALUNITS"`
	Rest            []xmlNode `xml:",any"` // everything else: the switched-on fields
	Denominator     string    `xml:"DENOMINATOR"`
	Conversion      string    `xml:"CONVERSION"`
}

// TallyDeltaUnit is a Unit of Measure master (simple or compound).
type TallyDeltaUnit struct {
	GUID            string `xml:"GUID"`
	AlterID         int64  `xml:"ALTERID"`
	Name            string `xml:"NAME"`
	NameAttr        string `xml:"NAME,attr"`
	IsSimpleUnit    string `xml:"ISSIMPLEUNIT"`
	BaseUnits       string `xml:"BASEUNITS"`
	AdditionalUnits string `xml:"ADDITIONALUNITS"`
	Conversion      string `xml:"CONVERSION"`
}

// TallyNumber parses the leading number of a Tally field such as " 12",
// "12 Pcs" or "1,000". Returns 0 when there is none.
func TallyNumber(s string) float64 {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	end := 0
	for end < len(s) && (s[end] == '.' || s[end] == '-' || (s[end] >= '0' && s[end] <= '9')) {
		end++
	}
	if end == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(s[:end], 64)
	if err != nil {
		return 0
	}
	return v
}

// TallyYes reports whether a Tally logical field is set ("Yes").
func TallyYes(s string) bool { return strings.EqualFold(strings.TrimSpace(s), "yes") }

func BuildExportLedgerDeltaXML(fromAlterID int64, companyName, extraFetch string, scope ...string) string {
	if companyName == "" {
		companyName = "Acme Distribution Pvt Ltd"
	}
	return fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>OrderBeatDeltaLedgers</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY><SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT></STATICVARIABLES>
      <TDL><TDLMESSAGE><COLLECTION NAME="OrderBeatDeltaLedgers"><TYPE>Ledger</TYPE>%s<FETCH>GUID,ALTERID,NAME,PARENT,LEDGERPHONE,LEDGERMOBILE,PARTYGSTIN,LEDSTATENAME,LEDGSTREGDETAILS,LEDMAILINGDETAILS,CREDITLIMIT,CLOSINGBALANCE%s</FETCH><FILTER>AlterFilter</FILTER></COLLECTION><SYSTEM TYPE="Formula" NAME="AlterFilter">$AlterID > %d</SYSTEM></TDLMESSAGE></TDL>
    </DESC>
  </BODY>
</ENVELOPE>`, html.EscapeString(companyName), strings.Join(scope, ""), extraFetch, fromAlterID)
}

func ParseTallyLedgerExportResponse(raw []byte) ([]TallyDeltaLedger, error) {
	var env struct {
		Ledgers []TallyDeltaLedger `xml:"BODY>DATA>COLLECTION>LEDGER"`
	}
	if err := xml.Unmarshal(bytes.TrimSpace(raw), &env); err != nil {
		return nil, err
	}
	// A real Tally names the record in its NAME attribute, with no NAME element.
	for i := range env.Ledgers {
		env.Ledgers[i].Name = firstText(env.Ledgers[i].Name, env.Ledgers[i].NameAttr)
	}
	return env.Ledgers, nil
}

func BuildExportStockItemDeltaXML(fromAlterID int64, companyName, extraFetch string) string {
	if companyName == "" {
		companyName = "Acme Distribution Pvt Ltd"
	}
	return fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>OrderBeatDeltaItems</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY><SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT></STATICVARIABLES>
      <TDL><TDLMESSAGE><COLLECTION NAME="OrderBeatDeltaItems"><TYPE>StockItem</TYPE><FETCH>GUID,ALTERID,NAME,PARENT,HSNCODE,GSTRATE,STANDARDPRICE,STANDARDCOST,BASEUNITS,GSTDETAILS,HSNDETAILS,STANDARDPRICELIST,STANDARDCOSTLIST.RATE,FULLPRICELIST,ADDITIONALUNITS,DENOMINATOR,CONVERSION%s</FETCH><FILTER>AlterFilter</FILTER></COLLECTION><SYSTEM TYPE="Formula" NAME="AlterFilter">$AlterID > %d</SYSTEM></TDLMESSAGE></TDL>
    </DESC>
  </BODY>
</ENVELOPE>`, html.EscapeString(companyName), extraFetch, fromAlterID)
}

// BuildExportUnitXML fetches all Unit masters. Units are few, so the full
// list is sent every time (no AlterID filter) and the server upserts.
func BuildExportUnitXML(companyName string) string {
	if companyName == "" {
		companyName = "Acme Distribution Pvt Ltd"
	}
	return fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>OrderBeatUnits</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY><SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT></STATICVARIABLES>
      <TDL><TDLMESSAGE><COLLECTION NAME="OrderBeatUnits"><TYPE>Unit</TYPE><FETCH>GUID,ALTERID,NAME,ISSIMPLEUNIT,BASEUNITS,ADDITIONALUNITS,CONVERSION</FETCH></COLLECTION></TDLMESSAGE></TDL>
    </DESC>
  </BODY>
</ENVELOPE>`, html.EscapeString(companyName))
}

func ParseTallyUnitExportResponse(raw []byte) ([]TallyDeltaUnit, error) {
	var env struct {
		Units []TallyDeltaUnit `xml:"BODY>DATA>COLLECTION>UNIT"`
	}
	if err := xml.Unmarshal(bytes.TrimSpace(raw), &env); err != nil {
		return nil, err
	}
	for i := range env.Units {
		env.Units[i].Name = firstText(env.Units[i].Name, env.Units[i].NameAttr)
	}
	return env.Units, nil
}

// lineTallyQty returns ACTUALQTY, BILLEDQTY and RATE text for a voucher line.
// Servers with item units send ready-made Tally text; older servers send only
// boxes, which are written as before.
func lineTallyQty(line OutboxLine) (actual, billed, rate string) {
	if strings.TrimSpace(line.TallyBilled) != "" && strings.TrimSpace(line.TallyRateUnit) != "" {
		actual = line.TallyQty
		if strings.TrimSpace(actual) == "" {
			actual = line.TallyBilled
		}
		r := strconv.FormatFloat(line.TallyRate, 'f', -1, 64)
		if !strings.Contains(r, ".") {
			r += ".00"
		}
		return actual, line.TallyBilled, r + "/" + line.TallyRateUnit
	}
	actualBoxes := line.Boxes + line.FreeBoxes
	if actualBoxes <= 0 {
		actualBoxes = 1
	}
	billedBoxes := line.Boxes
	if billedBoxes <= 0 {
		billedBoxes = actualBoxes
	}
	return fmt.Sprintf("%d Box", actualBoxes), fmt.Sprintf("%d Box", billedBoxes), fmt.Sprintf("%.2f/Box", line.UnitRate)
}

func ParseTallyItemExportResponse(raw []byte) ([]TallyDeltaItem, error) {
	var env struct {
		Items []TallyDeltaItem `xml:"BODY>DATA>COLLECTION>STOCKITEM"`
	}
	if err := xml.Unmarshal(bytes.TrimSpace(raw), &env); err != nil {
		return nil, err
	}
	for i := range env.Items {
		env.Items[i].Name = firstText(env.Items[i].Name, env.Items[i].NameAttr)
	}
	return env.Items, nil
}

func resolveLedgerMapping(mappings map[string]string, key, fallback string) string {
	if mappings != nil {
		if v := strings.TrimSpace(mappings[key]); v != "" {
			return v
		}
	}
	return fallback
}

func BuildImportVoucherXML(v OutboxVoucher, companyName string, mappings ...map[string]string) string {
	if companyName == "" {
		companyName = "Acme Distribution Pvt Ltd"
	}
	var lm map[string]string
	if len(mappings) > 0 {
		lm = mappings[0]
	}
	if v.VoucherType == "SALES_INVOICE" || v.VoucherType == "CREDIT_NOTE" || v.VoucherType == "SALES_ORDER" {
		return BuildSalesVoucherXML(v, companyName, lm)
	}
	vDate := strings.ReplaceAll(v.VoucherDate, "-", "")
	if vDate == "" {
		vDate = "20261128"
	}
	tallyType := "Sales Order"
	switch v.VoucherType {
	case "RECEIPT":
		tallyType = "Receipt"
	case "DELIVERY_NOTE":
		tallyType = "Delivery Note"
	}

	var extraXML strings.Builder
	for _, line := range v.Lines {
		taxable := line.LineTotal - (line.CGSTAmount + line.SGSTAmount + line.IGSTAmount)
		if taxable <= 0 {
			taxable = line.LineTotal
		}
		actualQty, billedQty, rateText := lineTallyQty(line)
		extraXML.WriteString(fmt.Sprintf(`
            <ALLINVENTORYENTRIES.LIST>
              <STOCKITEMNAME>%s</STOCKITEMNAME>
              <ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE>
              <RATE>%s</RATE>
              <ACTUALQTY>%s</ACTUALQTY>
              <BILLEDQTY>%s</BILLEDQTY>
              <AMOUNT>%.2f</AMOUNT>%s
            </ALLINVENTORYENTRIES.LIST>`,
			html.EscapeString(line.ItemName),
			html.EscapeString(rateText),
			html.EscapeString(actualQty),
			html.EscapeString(billedQty),
			taxable,
			batchesXML(v, line, actualQty, billedQty, 1, taxable),
		))
	}

	if v.VoucherType == "RECEIPT" {
		mode := strings.ToUpper(strings.TrimSpace(v.PaymentMode))
		counterLedger := resolveLedgerMapping(lm, "cash_ledger", "Cash")
		if mode == "BANK" || mode == "UPI" || mode == "CHEQUE" || mode == "NEFT" {
			counterLedger = resolveLedgerMapping(lm, "bank_ledger", "HDFC Bank")
		}
		billAlloc := ""
		if strings.TrimSpace(v.AgstRefNumber) != "" {
			billAlloc = fmt.Sprintf(`
              <BILLALLOCATIONS.LIST>
                <NAME>%s</NAME>
                <BILLTYPE>Agst Ref</BILLTYPE>
                <AMOUNT>%.2f</AMOUNT>
              </BILLALLOCATIONS.LIST>`, html.EscapeString(v.AgstRefNumber), v.NetAmount)
		}
		extraXML.WriteString(fmt.Sprintf(`
            <ALLLEDGERENTRIES.LIST>
              <LEDGERNAME>%s</LEDGERNAME>
              <ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE>
              <AMOUNT>%.2f</AMOUNT>%s
            </ALLLEDGERENTRIES.LIST>
            <ALLLEDGERENTRIES.LIST>
              <LEDGERNAME>%s</LEDGERNAME>
              <ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE>
              <AMOUNT>-%.2f</AMOUNT>
            </ALLLEDGERENTRIES.LIST>`,
			html.EscapeString(v.PartyName), v.NetAmount, billAlloc,
			html.EscapeString(counterLedger), v.NetAmount,
		))
	} else {
		salesLedger := resolveLedgerMapping(lm, "sales_ledger", "Sales - GST")
		taxableTotal := v.GrossAmount
		if taxableTotal <= 0 {
			taxableTotal = v.NetAmount - (v.CGSTTotal + v.SGSTTotal + v.IGSTTotal)
		}
		if taxableTotal <= 0 {
			taxableTotal = v.NetAmount
		}
		extraXML.WriteString(fmt.Sprintf(`
            <ALLLEDGERENTRIES.LIST>
              <LEDGERNAME>%s</LEDGERNAME>
              <ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE>
              <ISPARTYLEDGER>Yes</ISPARTYLEDGER>
              <AMOUNT>-%.2f</AMOUNT>
            </ALLLEDGERENTRIES.LIST>
            <ALLLEDGERENTRIES.LIST>
              <LEDGERNAME>%s</LEDGERNAME>
              <ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE>
              <AMOUNT>%.2f</AMOUNT>
            </ALLLEDGERENTRIES.LIST>`,
			html.EscapeString(v.PartyName), v.NetAmount,
			html.EscapeString(salesLedger), taxableTotal,
		))
		if v.CGSTTotal > 0 {
			extraXML.WriteString(fmt.Sprintf(`
            <ALLLEDGERENTRIES.LIST>
              <LEDGERNAME>%s</LEDGERNAME>
              <ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE>
              <AMOUNT>%.2f</AMOUNT>
            </ALLLEDGERENTRIES.LIST>`, html.EscapeString(resolveLedgerMapping(lm, "cgst_ledger", "Output CGST")), v.CGSTTotal))
		}
		if v.SGSTTotal > 0 {
			extraXML.WriteString(fmt.Sprintf(`
            <ALLLEDGERENTRIES.LIST>
              <LEDGERNAME>%s</LEDGERNAME>
              <ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE>
              <AMOUNT>%.2f</AMOUNT>
            </ALLLEDGERENTRIES.LIST>`, html.EscapeString(resolveLedgerMapping(lm, "sgst_ledger", "Output SGST")), v.SGSTTotal))
		}
		if v.IGSTTotal > 0 {
			extraXML.WriteString(fmt.Sprintf(`
            <ALLLEDGERENTRIES.LIST>
              <LEDGERNAME>%s</LEDGERNAME>
              <ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE>
              <AMOUNT>%.2f</AMOUNT>
            </ALLLEDGERENTRIES.LIST>`, html.EscapeString(resolveLedgerMapping(lm, "igst_ledger", "Output IGST")), v.IGSTTotal))
		}
	}

	return fmt.Sprintf(`<ENVELOPE>
  <HEADER><TALLYREQUEST>Import Data</TALLYREQUEST></HEADER>
  <BODY>
    <IMPORTDATA>
      <REQUESTDESC>
        <REPORTNAME>Vouchers</REPORTNAME>
        <STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY></STATICVARIABLES>
      </REQUESTDESC>
      <REQUESTDATA>
        <TALLYMESSAGE xmlns:UDF="TallyUDF">
          <VOUCHER REMOTEID="%s" VCHTYPE="%s" ACTION="Create">
            <DATE>%s</DATE>
            <VOUCHERTYPENAME>%s</VOUCHERTYPENAME>
            <VOUCHERNUMBER>%s</VOUCHERNUMBER>
            <PARTYLEDGERNAME>%s</PARTYLEDGERNAME>%s
            <AMOUNT>%.2f</AMOUNT>%s
          </VOUCHER>
        </TALLYMESSAGE>
      </REQUESTDATA>
    </IMPORTDATA>
  </BODY>
</ENVELOPE>`,
		html.EscapeString(companyName),
		html.EscapeString(v.AppSyncTxnID),
		html.EscapeString(tallyType),
		html.EscapeString(vDate),
		html.EscapeString(tallyType), // a real TallyPrime goes by this, not VCHTYPE
		html.EscapeString(v.VoucherNumber),
		html.EscapeString(v.PartyName),
		narrationXML(v.Narration)+udfXML(v.Fields),
		v.NetAmount,
		extraXML.String(),
	)
}

func ParseTallyImportResponse(raw []byte, fallbackTxnID string, fallbackAlterID int64) (remoteID string, alterID int64, lineErr string, err error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", 0, "", fmt.Errorf("empty tally xml response")
	}
	var parsed TallyResponse
	if xmlErr := xml.Unmarshal(trimmed, &parsed); xmlErr != nil {
		return "", 0, "", fmt.Errorf("invalid tally xml: %w", xmlErr)
	}
	if parsed.LineError != "" {
		return "", 0, strings.TrimSpace(parsed.LineError), nil
	}
	if parsed.FlatErr != "" {
		return "", 0, strings.TrimSpace(parsed.FlatErr), nil
	}
	// Tally reports a refused voucher as an exception, often with no reason.
	if n := parsed.FlatErrors + parsed.FlatExceptions + parsed.Errors + parsed.Exceptions; n > 0 {
		return "", 0, fmt.Sprintf("Tally did not accept it (%d error(s)) and gave no reason; check its party, items, godowns, batches and ledgers in Tally", n), nil
	}
	if parsed.FlatCreated != nil && parsed.Created+parsed.Altered+*parsed.FlatCreated+deref(parsed.FlatAltered)+deref(parsed.FlatCombined) == 0 {
		return "", 0, "Tally did not save it and gave no reason", nil
	}
	remoteID = strings.TrimSpace(parsed.RemoteID)
	if remoteID == "" {
		remoteID = "TALLY-REM-" + fallbackTxnID
	}
	alterID = parsed.LastVchID
	if alterID <= 0 {
		alterID = parsed.FlatLastVchID
	}
	if alterID <= 0 {
		alterID = fallbackAlterID
	}
	return remoteID, alterID, "", nil
}

func deref(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// tallyDueDate is an ORDERDUEDATE element as TallyPrime writes it, with its
// day number (days since 31 Dec 1899): given as plain text, Tally refuses the
// voucher with "Bad Order Number".
func tallyDueDate(day string) string {
	d, err := time.Parse("2006-01-02", strings.TrimSpace(day))
	if err != nil {
		d, err = time.Parse("20060102", strings.TrimSpace(day))
	}
	if err != nil {
		return ""
	}
	jd := int(d.Sub(time.Date(1899, 12, 31, 0, 0, 0, 0, time.UTC)).Hours() / 24)
	p := d.Format("2-Jan-2006")
	return fmt.Sprintf(`<ORDERDUEDATE JD="%d" P="%s">%s</ORDERDUEDATE>`, jd, p, p)
}

// narrationXML is the voucher's NARRATION element, or nothing when there is no note.
func narrationXML(n string) string {
	n = strings.TrimSpace(n)
	if n == "" {
		return ""
	}
	return "\n            <NARRATION>" + html.EscapeString(n) + "</NARRATION>"
}

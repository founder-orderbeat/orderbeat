package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// OutboxMaster is a customer (LEDGER) or item (STOCK_ITEM) created in OrderBeat
// that must exist in Tally before orders using it are sent.
type OutboxMaster struct {
	Kind        string   `json:"kind"`
	ID          string   `json:"id"`
	Action      string   `json:"action"`     // Create | Alter
	TallyName   string   `json:"tally_name"` // current name in Tally, for Alter
	ChangedAt   string   `json:"changed_at"`
	Name        string   `json:"name"`
	Parent      string   `json:"parent"`
	Phone       string   `json:"phone"`
	GSTIN       string   `json:"gstin"`
	StateName   string   `json:"state_name"`
	Address     []string `json:"address"`
	CreditLimit float64  `json:"credit_limit"`
	Pincode     string   `json:"pincode"`
	Email       string   `json:"email"`
	Contact     string   `json:"contact_person"`
	PAN         string   `json:"pan"`
	RegType     string   `json:"gst_registration_type"` // REGULAR | COMPOSITION | UNREGISTERED
	HSNCode     string   `json:"hsn_code"`
	GSTRate     float64  `json:"gst_rate"`
	BaseUnit    string   `json:"base_unit"`
	AltUnit     string   `json:"alt_unit"`
	Denominator float64  `json:"denominator"`
	Conversion  float64  `json:"conversion"`
	Rate        float64  `json:"rate"`
	RateUnit    string   `json:"rate_unit"`
	Units       []string `json:"units"`
	// CompoundUnits are created in order (innermost first) before an item with
	// three or more units; BaseUnit is then the last of them.
	CompoundUnits []CompoundUnit `json:"compound_units"`
	// Fields are the customer's own Tally fields (UDFs) to write.
	Fields []OutboxField `json:"fields"`
}

// CompoundUnit is a Tally compound unit such as "Box of 12 Pcs".
type CompoundUnit struct {
	Name       string  `json:"name"`
	First      string  `json:"first"`
	Second     string  `json:"second"`
	Conversion float64 `json:"conversion"`
}

// isAlter reports an edit of a master that already exists in Tally.
func (m OutboxMaster) isAlter() bool {
	return strings.EqualFold(m.Action, "Alter") && strings.TrimSpace(m.TallyName) != ""
}

// header returns the NAME attribute and ACTION for the master element: an
// alter addresses the record by its current Tally name and renames it through
// NAME.LIST.
func (m OutboxMaster) header() (name, action string) {
	if m.isAlter() {
		return m.TallyName, "Alter"
	}
	return m.Name, "Create"
}

func esc(s string) string { return html.EscapeString(strings.TrimSpace(s)) }

func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// wrapMasterImport puts master XML into Tally's "All Masters" import envelope.
func wrapMasterImport(companyName, body string) string {
	if companyName == "" {
		companyName = "Acme Distribution Pvt Ltd"
	}
	return fmt.Sprintf(`<ENVELOPE>
  <HEADER><TALLYREQUEST>Import Data</TALLYREQUEST></HEADER>
  <BODY>
    <IMPORTDATA>
      <REQUESTDESC><REPORTNAME>All Masters</REPORTNAME><STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY></STATICVARIABLES></REQUESTDESC>
      <REQUESTDATA>
        <TALLYMESSAGE xmlns:UDF="TallyUDF">%s
        </TALLYMESSAGE>
      </REQUESTDATA>
    </IMPORTDATA>
  </BODY>
</ENVELOPE>`, esc(companyName), body)
}

// BuildLedgerMasterXML creates a customer ledger (bill-wise on, GST details).
func BuildLedgerMasterXML(m OutboxMaster, companyName string) string {
	parent := m.Parent
	if strings.TrimSpace(parent) == "" {
		parent = "Sundry Debtors"
	}
	var b strings.Builder
	hdrName, action := m.header()
	fmt.Fprintf(&b, `
          <LEDGER NAME="%s" ACTION="%s">
            <NAME.LIST TYPE="String"><NAME>%s</NAME></NAME.LIST>
            <PARENT>%s</PARENT>
            <ISBILLWISEON>Yes</ISBILLWISEON>`, esc(hdrName), action, esc(m.Name), esc(parent))
	if len(m.Address) > 0 {
		b.WriteString("\n            <ADDRESS.LIST>")
		for _, a := range m.Address {
			fmt.Fprintf(&b, "<ADDRESS>%s</ADDRESS>", esc(a))
		}
		b.WriteString("</ADDRESS.LIST>")
	}
	if m.StateName != "" {
		fmt.Fprintf(&b, "\n            <LEDSTATENAME>%s</LEDSTATENAME><COUNTRYNAME>India</COUNTRYNAME>", esc(m.StateName))
	}
	if m.Pincode != "" {
		fmt.Fprintf(&b, "\n            <PINCODE>%s</PINCODE>", esc(m.Pincode))
	}
	if m.Email != "" {
		fmt.Fprintf(&b, "\n            <EMAIL>%s</EMAIL>", esc(m.Email))
	}
	if m.Contact != "" {
		fmt.Fprintf(&b, "\n            <LEDGERCONTACT>%s</LEDGERCONTACT>", esc(m.Contact))
	}
	if m.PAN != "" {
		fmt.Fprintf(&b, "\n            <INCOMETAXNUMBER>%s</INCOMETAXNUMBER>", esc(m.PAN))
	}
	if m.Phone != "" {
		fmt.Fprintf(&b, "\n            <LEDGERMOBILE>%s</LEDGERMOBILE>", esc(m.Phone))
	}
	regType := "Unregistered/Consumer"
	if m.GSTIN != "" {
		regType = "Regular"
		if m.RegType == "COMPOSITION" {
			regType = "Composition"
		}
		fmt.Fprintf(&b, "\n            <GSTREGISTRATIONTYPE>%s</GSTREGISTRATIONTYPE><PARTYGSTIN>%s</PARTYGSTIN>", regType, esc(m.GSTIN))
	} else {
		b.WriteString("\n            <GSTREGISTRATIONTYPE>Unregistered/Consumer</GSTREGISTRATIONTYPE>")
	}
	// TallyPrime 4 and later keep the address, state and GST registration in
	// dated lists and ignore the fields above; older versions ignore these.
	if len(m.Address) > 0 || m.StateName != "" || m.Pincode != "" {
		fmt.Fprintf(&b, "\n            <LEDMAILINGDETAILS.LIST><APPLICABLEFROM>%s</APPLICABLEFROM><MAILINGNAME>%s</MAILINGNAME>", gstFrom(m), esc(m.Name))
		if len(m.Address) > 0 {
			b.WriteString("<ADDRESS.LIST>")
			for _, a := range m.Address {
				fmt.Fprintf(&b, "<ADDRESS>%s</ADDRESS>", esc(a))
			}
			b.WriteString("</ADDRESS.LIST>")
		}
		if m.StateName != "" {
			fmt.Fprintf(&b, "<STATE>%s</STATE>", esc(m.StateName))
		}
		if m.Pincode != "" {
			fmt.Fprintf(&b, "<PINCODE>%s</PINCODE>", esc(m.Pincode))
		}
		b.WriteString("<COUNTRY>India</COUNTRY></LEDMAILINGDETAILS.LIST>")
	}
	fmt.Fprintf(&b, "\n            <LEDGSTREGDETAILS.LIST><APPLICABLEFROM>%s</APPLICABLEFROM><GSTREGISTRATIONTYPE>%s</GSTREGISTRATIONTYPE>", gstFrom(m), regType)
	if m.StateName != "" {
		fmt.Fprintf(&b, "<PLACEOFSUPPLY>%s</PLACEOFSUPPLY>", esc(m.StateName))
	}
	if m.GSTIN != "" {
		fmt.Fprintf(&b, "<GSTIN>%s</GSTIN>", esc(m.GSTIN))
	}
	b.WriteString("</LEDGSTREGDETAILS.LIST>")
	if m.CreditLimit > 0 {
		// Tally stores a debtor's credit limit as a negative (debit) amount.
		fmt.Fprintf(&b, "\n            <CREDITLIMIT>-%s</CREDITLIMIT>", num(m.CreditLimit))
	}
	b.WriteString(udfXML(m.Fields))
	b.WriteString("\n          </LEDGER>")
	return wrapMasterImport(companyName, b.String())
}

// BuildUnitMasterXML creates a simple unit such as "Pcs" or "Box".
func BuildUnitMasterXML(name, companyName string) string {
	return wrapMasterImport(companyName, fmt.Sprintf(`
          <UNIT NAME="%s" ACTION="Create">
            <NAME>%s</NAME>
            <ISSIMPLEUNIT>Yes</ISSIMPLEUNIT>
          </UNIT>`, esc(name), esc(name)))
}

// BuildCompoundUnitMasterXML creates a compound unit: 1 First = Conversion Second.
func BuildCompoundUnitMasterXML(u CompoundUnit, companyName string) string {
	return wrapMasterImport(companyName, fmt.Sprintf(`
          <UNIT NAME="%s" ACTION="Create">
            <NAME>%s</NAME>
            <ISSIMPLEUNIT>No</ISSIMPLEUNIT>
            <BASEUNITS>%s</BASEUNITS>
            <ADDITIONALUNITS>%s</ADDITIONALUNITS>
            <CONVERSION>%s</CONVERSION>
          </UNIT>`, esc(u.Name), esc(u.Name), esc(u.First), esc(u.Second), num(u.Conversion)))
}

// BuildStockGroupMasterXML creates a stock group under Primary.
func BuildStockGroupMasterXML(name, companyName string) string {
	return wrapMasterImport(companyName, fmt.Sprintf(`
          <STOCKGROUP NAME="%s" ACTION="Create">
            <NAME.LIST><NAME>%s</NAME></NAME.LIST>
            <PARENT/>
          </STOCKGROUP>`, esc(name), esc(name)))
}

// BuildStockItemMasterXML creates an item with its units, GST rate and selling price.
func BuildStockItemMasterXML(m OutboxMaster, companyName string) string {
	var b strings.Builder
	hdrName, action := m.header()
	fmt.Fprintf(&b, `
          <STOCKITEM NAME="%s" ACTION="%s">
            <NAME.LIST TYPE="String"><NAME>%s</NAME></NAME.LIST>`, esc(hdrName), action, esc(m.Name))
	if p := strings.TrimSpace(m.Parent); p != "" && !strings.EqualFold(p, "Primary") {
		fmt.Fprintf(&b, "\n            <PARENT>%s</PARENT>", esc(p))
	}
	// Units are set when the item is created; Tally refuses unit changes on items
	// with transactions, so an alter leaves them alone.
	if !m.isAlter() {
		fmt.Fprintf(&b, "\n            <BASEUNITS>%s</BASEUNITS>", esc(m.BaseUnit))
	}
	if !m.isAlter() && m.AltUnit != "" && m.Conversion > 0 {
		den := m.Denominator
		if den <= 0 {
			den = 1
		}
		fmt.Fprintf(&b, "\n            <ADDITIONALUNITS>%s</ADDITIONALUNITS><DENOMINATOR>%s</DENOMINATOR><CONVERSION>%s</CONVERSION>",
			esc(m.AltUnit), num(den), num(m.Conversion))
	}
	if m.GSTRate > 0 || m.HSNCode != "" {
		half := m.GSTRate / 2
		// A 0% item with an HSN code is exempt in Tally, not taxable at 0.
		taxability := "Taxable"
		if m.GSTRate == 0 {
			taxability = "Exempt"
		}
		fmt.Fprintf(&b, `
            <GSTAPPLICABLE>&#4; Applicable</GSTAPPLICABLE>
            <GSTTYPEOFSUPPLY>Goods</GSTTYPEOFSUPPLY>
            <GSTDETAILS.LIST>
              <APPLICABLEFROM>%s</APPLICABLEFROM>
              <HSNCODE>%s</HSNCODE>
              <TAXABILITY>%s</TAXABILITY>
              <SRCOFGSTDETAILS>Specify Details Here</SRCOFGSTDETAILS>
              <STATEWISEDETAILS.LIST>
                <STATENAME>&#4; Any</STATENAME>
                <RATEDETAILS.LIST><GSTRATEDUTYHEAD>CGST</GSTRATEDUTYHEAD><GSTRATEVALUATIONTYPE>Based on Value</GSTRATEVALUATIONTYPE><GSTRATE>%s</GSTRATE></RATEDETAILS.LIST>
                <RATEDETAILS.LIST><GSTRATEDUTYHEAD>SGST/UTGST</GSTRATEDUTYHEAD><GSTRATEVALUATIONTYPE>Based on Value</GSTRATEVALUATIONTYPE><GSTRATE>%s</GSTRATE></RATEDETAILS.LIST>
                <RATEDETAILS.LIST><GSTRATEDUTYHEAD>IGST</GSTRATEDUTYHEAD><GSTRATEVALUATIONTYPE>Based on Value</GSTRATEVALUATIONTYPE><GSTRATE>%s</GSTRATE></RATEDETAILS.LIST>
              </STATEWISEDETAILS.LIST>
            </GSTDETAILS.LIST>`, gstFrom(m), esc(m.HSNCode), taxability, num(half), num(half), num(m.GSTRate))
		// TallyPrime 4 and later keep the HSN code in a list of its own.
		if m.HSNCode != "" {
			fmt.Fprintf(&b, `
            <HSNDETAILS.LIST><APPLICABLEFROM>%s</APPLICABLEFROM><HSNCODE>%s</HSNCODE><SRCOFHSNDETAILS>Specify Details Here</SRCOFHSNDETAILS></HSNDETAILS.LIST>`, gstFrom(m), esc(m.HSNCode))
		}
	}
	if m.Rate > 0 && m.RateUnit != "" {
		fmt.Fprintf(&b, `
            <STANDARDPRICELIST.LIST><DATE>%s</DATE><RATE>%s/%s</RATE></STANDARDPRICELIST.LIST>`, gstFrom(m), num(m.Rate), esc(m.RateUnit))
	}
	b.WriteString(udfXML(m.Fields))
	b.WriteString("\n          </STOCKITEM>")
	return wrapMasterImport(companyName, b.String())
}

// gstFrom is the date new tax/price details apply from: GST start for a new
// item, today for an edit (so earlier invoices keep their old rate).
func gstFrom(m OutboxMaster) string {
	if m.isAlter() {
		return time.Now().Format("20060102")
	}
	return "20170701"
}

// isAlreadyExists reports Tally's "already exists" error, which for masters
// means the record is there and we only need to link to it.
func isAlreadyExists(detail string) bool {
	low := strings.ToLower(detail)
	return strings.Contains(low, "already exists") || strings.Contains(low, "duplicate")
}

// postMasterXML sends one import to Tally. lineErr is Tally's rejection text;
// err is a transport problem (Tally down), which stops the cycle.
func postMasterXML(cfg Config, xmlBody string) (lineErr string, err error) {
	req, err := http.NewRequest(http.MethodPost, cfg.TallyHTTPURL, bytes.NewBufferString(xmlBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "text/xml")
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("tally HTTP %d", resp.StatusCode)
	}
	_, _, lineErr, err = ParseTallyImportResponse(raw, "master", 0)
	return lineErr, err
}

// ensureMasterPrereq creates a unit or stock group, ignoring "already exists".
func ensureMasterPrereq(cfg Config, xmlBody, what string, done map[string]bool) error {
	if done[what] {
		return nil
	}
	lineErr, err := postMasterXML(cfg, xmlBody)
	if err != nil {
		return err
	}
	if lineErr != "" && !isAlreadyExists(lineErr) {
		log.Printf("[AGENT_LAN] could not create %s in Tally: %s", what, lineErr)
	}
	done[what] = true
	return nil
}

// pushMasters creates pending customers and items in Tally and reports each
// result. Returns false when Tally is unreachable, so vouchers are not tried.
func pushMasters(cfg Config, masters []OutboxMaster) bool {
	done := map[string]bool{}
	for _, m := range masters {
		var body string
		switch strings.ToUpper(m.Kind) {
		case "LEDGER":
			body = BuildLedgerMasterXML(m, cfg.CompanyName)
		case "STOCK_ITEM":
			units := m.Units
			if m.isAlter() {
				units = nil
			}
			for _, u := range units {
				if strings.TrimSpace(u) == "" {
					continue
				}
				if err := ensureMasterPrereq(cfg, BuildUnitMasterXML(u, cfg.CompanyName), "unit:"+strings.ToLower(u), done); err != nil {
					log.Printf("[AGENT_LAN] Tally unreachable while creating masters: %v", err)
					return false
				}
			}
			if !m.isAlter() {
				for _, c := range m.CompoundUnits {
					if err := ensureMasterPrereq(cfg, BuildCompoundUnitMasterXML(c, cfg.CompanyName), "unit:"+strings.ToLower(c.Name), done); err != nil {
						log.Printf("[AGENT_LAN] Tally unreachable while creating masters: %v", err)
						return false
					}
				}
			}
			if g := strings.TrimSpace(m.Parent); g != "" && !strings.EqualFold(g, "Primary") {
				if err := ensureMasterPrereq(cfg, BuildStockGroupMasterXML(g, cfg.CompanyName), "group:"+strings.ToLower(g), done); err != nil {
					log.Printf("[AGENT_LAN] Tally unreachable while creating masters: %v", err)
					return false
				}
			}
			body = BuildStockItemMasterXML(m, cfg.CompanyName)
		default:
			continue
		}
		lineErr, err := postMasterXML(cfg, body)
		if err != nil {
			log.Printf("[AGENT_LAN] Tally unreachable while creating %s: %v", m.Name, err)
			return false
		}
		status := "SYNCED"
		// "Already exists" on a create means it is there already (link it); on an
		// alter it means the new name is taken, which the server treats as a failure.
		if lineErr != "" && (m.isAlter() || !isAlreadyExists(lineErr)) {
			status = "FAILED"
		}
		if ackErr := ackMaster(cfg, m, status, lineErr); ackErr != nil {
			log.Printf("[AGENT_LAN] master ack failed for %s: %v", m.Name, ackErr)
		} else {
			log.Printf("[AGENT_LAN] master %s %q -> %s %s", m.Kind, m.Name, status, lineErr)
		}
	}
	return true
}

func ackMaster(cfg Config, m OutboxMaster, status, detail string) error {
	raw, _ := json.Marshal(map[string]any{
		"company_id":   cfg.CompanyID,
		"kind":         m.Kind,
		"id":           m.ID,
		"status":       status,
		"error_detail": detail,
		"changed_at":   m.ChangedAt,
	})
	req, err := http.NewRequest(http.MethodPost, cfg.CloudBaseURL+"/v1/sync/masters/ack", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.AgentToken)
	req.Header.Set("X-Company-ID", cfg.CompanyID)
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 400 {
		return fmt.Errorf("ack HTTP %d", resp.StatusCode)
	}
	return nil
}

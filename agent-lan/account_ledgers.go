package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

// Sales and tax ledgers, read from Tally so OrderBeat can offer them when the
// company maps which ledger each GST rate posts to. A wrong name stops sync,
// so people choose from what Tally has instead of typing it.

const accountLedgersEvery = time.Hour

var accountLedgersLast time.Time

type accountLedger struct {
	Name     string  `json:"name"`
	Kind     string  `json:"kind"`      // SALES or TAX
	DutyHead string  `json:"duty_head"` // CGST, SGST/UTGST, IGST, Cess; "" if not set
	Rate     float64 `json:"rate"`      // the ledger's own rate: 2.5 for a 5% item's CGST
}

func buildAccountLedgersXML(companyName string) string {
	return fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>OrderBeatAccountLedgers</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY><SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT></STATICVARIABLES>
      <TDL><TDLMESSAGE>
        <COLLECTION NAME="OrderBeatAccountLedgers"><TYPE>Ledger</TYPE>
          <NATIVEMETHOD>Name</NATIVEMETHOD><NATIVEMETHOD>GSTDutyHead</NATIVEMETHOD><NATIVEMETHOD>RateOfTaxCalculation</NATIVEMETHOD>
          <COMPUTE>OBSALES:$$IsBelongsTo:"Sales Accounts"</COMPUTE>
          <FILTER>OBAccountLedgers</FILTER>
        </COLLECTION>
        <SYSTEM TYPE="Formula" NAME="OBAccountLedgers">$$IsBelongsTo:"Sales Accounts" OR $$IsBelongsTo:"Duties &amp; Taxes"</SYSTEM>
      </TDLMESSAGE></TDL>
    </DESC>
  </BODY>
</ENVELOPE>`, esc(companyName))
}

func parseAccountLedgers(raw []byte) ([]accountLedger, error) {
	var env struct {
		Ledgers []struct {
			NameAttr string `xml:"NAME,attr"`
			Name     string `xml:"NAME"`
			Head     string `xml:"GSTDUTYHEAD"`
			Rate     string `xml:"RATEOFTAXCALCULATION"`
			Sales    string `xml:"OBSALES"`
		} `xml:"BODY>DATA>COLLECTION>LEDGER"`
	}
	if err := xml.Unmarshal(bytes.TrimSpace(raw), &env); err != nil {
		return nil, err
	}
	out := []accountLedger{}
	for _, l := range env.Ledgers {
		name := strings.TrimSpace(l.NameAttr)
		if name == "" {
			name = strings.TrimSpace(l.Name)
		}
		if name == "" {
			continue
		}
		kind := "TAX"
		if strings.EqualFold(strings.TrimSpace(l.Sales), "Yes") {
			kind = "SALES"
		}
		head := strings.TrimSpace(strings.TrimPrefix(l.Head, "\x04"))
		if strings.HasPrefix(head, "&#4;") || strings.EqualFold(head, "Not Applicable") {
			head = ""
		}
		out = append(out, accountLedger{Name: name, Kind: kind, DutyHead: head, Rate: TallyAmount(l.Rate)})
	}
	return out, nil
}

// pullAccountLedgers reports the sales and tax ledgers once an hour.
func pullAccountLedgers(cfg Config) {
	if time.Since(accountLedgersLast) < accountLedgersEvery {
		return
	}
	accountLedgersLast = time.Now()
	raw, err := queryTallyXML(cfg, buildAccountLedgersXML(cfg.CompanyName))
	if err != nil || CheckTallyExportError(raw) != "" {
		log.Printf("[AGENT_LAN] reading sales and tax ledgers: %v %s", err, CheckTallyExportError(raw))
		return
	}
	ledgers, err := parseAccountLedgers(raw)
	if err != nil {
		log.Printf("[AGENT_LAN] reading sales and tax ledgers: %v", err)
		return
	}
	body, _ := json.Marshal(map[string]any{"company_id": cfg.CompanyID, "ledgers": ledgers})
	req, _ := http.NewRequest(http.MethodPost, cfg.CloudBaseURL+"/v1/sync/account-ledgers", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.AgentToken)
	req.Header.Set("X-Company-ID", cfg.CompanyID)
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		log.Printf("[AGENT_LAN] sending sales and tax ledgers: %v", err)
		accountLedgersLast = time.Time{}
		return
	}
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		log.Printf("[AGENT_LAN] sending sales and tax ledgers: HTTP %d", resp.StatusCode)
		accountLedgersLast = time.Time{}
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"log"
	"math"
	"net/http"
	"strings"
	"time"
)

// Past sales invoices read from Tally at onboarding (roadmap item 10), so
// suggestions work from day one. The server asks for it through the agent
// config; one month is read per sync cycle to keep cycles short.

type historyImportReq struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type tallyHistVoucher struct {
	GUID   string `xml:"GUID"`
	Date   string `xml:"DATE"`
	Number string `xml:"VOUCHERNUMBER"`
	Party  string `xml:"PARTYLEDGERNAME"`
	Lines  []struct {
		Item   string `xml:"STOCKITEMNAME"`
		Billed string `xml:"BILLEDQTY"`
		Amount string `xml:"AMOUNT"`
	} `xml:"ALLINVENTORYENTRIES.LIST"`
}

// BuildExportSalesHistoryXML lists sales vouchers between two dates with their
// inventory lines.
func BuildExportSalesHistoryXML(companyName string, from, to time.Time) string {
	if companyName == "" {
		companyName = "Acme Distribution Pvt Ltd"
	}
	return fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>OrderBeatSalesHistory</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY><SVFROMDATE>%s</SVFROMDATE><SVTODATE>%s</SVTODATE><SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT></STATICVARIABLES>
      <TDL><TDLMESSAGE><COLLECTION NAME="OrderBeatSalesHistory"><TYPE>Voucher</TYPE><FETCH>GUID,DATE,VOUCHERNUMBER,PARTYLEDGERNAME,ALLINVENTORYENTRIES.STOCKITEMNAME,ALLINVENTORYENTRIES.BILLEDQTY,ALLINVENTORYENTRIES.AMOUNT</FETCH><FILTER>OBIsSales</FILTER></COLLECTION><SYSTEM TYPE="Formula" NAME="OBIsSales">$$IsSales:$VoucherTypeName</SYSTEM></TDLMESSAGE></TDL>
    </DESC>
  </BODY>
</ENVELOPE>`, html.EscapeString(companyName), from.Format("20060102"), to.Format("20060102"))
}

func ParseSalesHistory(raw []byte) ([]tallyHistVoucher, error) {
	var env struct {
		Vouchers []tallyHistVoucher `xml:"BODY>DATA>COLLECTION>VOUCHER"`
	}
	if err := xml.Unmarshal(bytes.TrimSpace(raw), &env); err != nil {
		return nil, err
	}
	return env.Vouchers, nil
}

// historyRows flattens vouchers into the rows the server stores.
func historyRows(vs []tallyHistVoucher) []map[string]any {
	rows := []map[string]any{}
	for _, v := range vs {
		d, err := time.Parse("20060102", strings.TrimSpace(v.Date))
		if err != nil {
			continue
		}
		key := strings.TrimSpace(v.GUID)
		if key == "" {
			key = strings.TrimSpace(v.Number) + "@" + d.Format("2006-01-02")
		}
		for i, l := range v.Lines {
			if strings.TrimSpace(l.Item) == "" {
				continue
			}
			rows = append(rows, map[string]any{
				"key":        key,
				"line_no":    i + 1,
				"date":       d.Format("2006-01-02"),
				"party_name": strings.TrimSpace(v.Party),
				"item_name":  strings.TrimSpace(l.Item),
				"qty":        strings.TrimSpace(l.Billed),
				"amount":     math.Abs(TallyNumber(l.Amount)),
			})
		}
	}
	return rows
}

// importSalesHistoryChunk reads one month from req.From and reports it.
func importSalesHistoryChunk(cfg Config, req *historyImportReq) {
	from, err1 := time.Parse("2006-01-02", req.From)
	to, err2 := time.Parse("2006-01-02", req.To)
	if err1 != nil || err2 != nil || from.After(to) {
		return
	}
	end := from.AddDate(0, 1, -1)
	done := false
	if !end.Before(to) {
		end, done = to, true
	}
	payload := map[string]any{"company_id": cfg.CompanyID, "through": end.AddDate(0, 0, 1).Format("2006-01-02"), "done": done}
	raw, err := queryTallyXML(cfg, BuildExportSalesHistoryXML(cfg.CompanyName, from, end))
	if err != nil {
		log.Printf("[AGENT_LAN] history import: Tally unreachable: %v", err)
		return
	}
	if tErr := CheckTallyExportError(raw); tErr != "" {
		payload["error"] = tErr
	} else if vs, err := ParseSalesHistory(raw); err != nil {
		payload["error"] = "could not read Tally sales vouchers: " + err.Error()
	} else {
		payload["rows"] = historyRows(vs)
	}
	body, _ := json.Marshal(payload)
	hreq, err := http.NewRequest(http.MethodPost, cfg.CloudBaseURL+"/v1/sync/history", bytes.NewReader(body))
	if err != nil {
		return
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Authorization", "Bearer "+cfg.AgentToken)
	hreq.Header.Set("X-Company-ID", cfg.CompanyID)
	resp, err := cfg.HTTPClient.Do(hreq)
	if err != nil {
		log.Printf("[AGENT_LAN] history import upload failed: %v", err)
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	log.Printf("[AGENT_LAN] history import %s..%s -> HTTP %d", from.Format("2006-01-02"), end.Format("2006-01-02"), resp.StatusCode)
}

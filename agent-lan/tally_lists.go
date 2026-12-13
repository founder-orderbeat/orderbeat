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

// Tally's ledger groups, stock groups and godowns with their parents, read
// hourly so Settings > Tally Mapping can offer them as a tree. OrderBeat sends
// a selected group back with every group under it, so the connector still
// compares a customer's or item's own group with a plain list.

const tallyListsEvery = time.Hour

var tallyListsLast time.Time

type tallyListItem struct {
	Name   string `json:"name"`
	Parent string `json:"parent"`
}

// tallyListTypes: OrderBeat's list name and Tally's object type.
var tallyListTypes = []struct{ Key, Type, Tag string }{
	{"ledger_groups", "Group", "GROUP"},
	{"stock_groups", "StockGroup", "STOCKGROUP"},
	{"godowns", "Godown", "GODOWN"},
}

func buildTallyListXML(companyName, tallyType string) string {
	return fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>OrderBeatList</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY><SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT></STATICVARIABLES>
      <TDL><TDLMESSAGE>
        <COLLECTION NAME="OrderBeatList"><TYPE>%s</TYPE><NATIVEMETHOD>Name</NATIVEMETHOD><NATIVEMETHOD>Parent</NATIVEMETHOD></COLLECTION>
      </TDLMESSAGE></TDL>
    </DESC>
  </BODY>
</ENVELOPE>`, esc(companyName), tallyType)
}

// parseTallyList reads <GROUP NAME="..."><PARENT>...</PARENT></GROUP> (or
// STOCKGROUP, GODOWN). Tally marks built-in names: "&#4; Primary".
func parseTallyList(raw []byte, tag string) ([]tallyListItem, error) {
	var env struct {
		Items []struct {
			XMLName  xml.Name
			NameAttr string `xml:"NAME,attr"`
			Name     string `xml:"NAME"`
			Parent   string `xml:"PARENT"`
		} `xml:",any"`
	}
	var body struct {
		Data struct {
			Collection struct {
				Inner []byte `xml:",innerxml"`
			} `xml:"COLLECTION"`
		} `xml:"BODY>DATA"`
	}
	if err := xml.Unmarshal(bytes.TrimSpace(cleanTallyXML(raw)), &body); err != nil {
		return nil, err
	}
	if err := xml.Unmarshal(append(append([]byte("<X>"), body.Data.Collection.Inner...), "</X>"...), &env); err != nil {
		return nil, err
	}
	out := []tallyListItem{}
	for _, it := range env.Items {
		if it.XMLName.Local != tag {
			continue
		}
		name := strings.TrimSpace(it.NameAttr)
		if name == "" {
			name = strings.TrimSpace(it.Name)
		}
		if name == "" {
			continue
		}
		parent := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(it.Parent, "\x04", ""), "&#4;", ""))
		if strings.EqualFold(parent, "Primary") {
			parent = ""
		}
		out = append(out, tallyListItem{Name: name, Parent: parent})
	}
	return out, nil
}

// pullTallyLists reports the three lists once an hour.
func pullTallyLists(cfg Config) {
	if time.Since(tallyListsLast) < tallyListsEvery {
		return
	}
	tallyListsLast = time.Now()
	body := map[string]any{"company_id": cfg.CompanyID}
	for _, lt := range tallyListTypes {
		raw, err := queryTallyXML(cfg, buildTallyListXML(cfg.CompanyName, lt.Type))
		if err != nil || CheckTallyExportError(raw) != "" {
			log.Printf("[AGENT_LAN] reading Tally's %s: %v %s", lt.Key, err, CheckTallyExportError(raw))
			continue // the others still go; a list left out is kept as it was
		}
		items, err := parseTallyList(raw, lt.Tag)
		if err != nil {
			log.Printf("[AGENT_LAN] reading Tally's %s: %v", lt.Key, err)
			continue
		}
		body[lt.Key] = items
	}
	if len(body) == 1 {
		tallyListsLast = time.Time{}
		return
	}
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, cfg.CloudBaseURL+"/v1/sync/tally-lists", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.AgentToken)
	req.Header.Set("X-Company-ID", cfg.CompanyID)
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		log.Printf("[AGENT_LAN] sending Tally's groups and godowns: %v", err)
		tallyListsLast = time.Time{}
		return
	}
	resp.Body.Close()
	if resp.StatusCode >= 400 {
		log.Printf("[AGENT_LAN] sending Tally's groups and godowns: HTTP %d", resp.StatusCode)
		tallyListsLast = time.Time{}
	}
}

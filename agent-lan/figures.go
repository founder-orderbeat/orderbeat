package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"log"
	"os"
	"strings"
	"time"
)

// Balances and stock. They change with every voucher without the customer or
// item itself changing in Tally, so they are read on a timer, and only what
// changed since last time is sent.

type figures struct {
	last time.Time
	sent map[string]string // stream + GUID -> figure last sent
}

var figuresEvery = func() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("FIGURES_INTERVAL")); err == nil && d > 0 {
		return d
	}
	return 5 * time.Minute
}()

var figuresState = figures{sent: map[string]string{}}

func buildFiguresXML(id, tallyType, extra, companyName string) string {
	return fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>%s</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY><SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT></STATICVARIABLES>
      <TDL><TDLMESSAGE><COLLECTION NAME="%s"><TYPE>%s</TYPE>%s<FETCH>GUID,NAME,PARENT,CLOSINGBALANCE</FETCH></COLLECTION></TDLMESSAGE></TDL>
    </DESC>
  </BODY>
</ENVELOPE>`, id, esc(companyName), id, tallyType, extra)
}

type tallyFigure struct {
	GUID    string  `xml:"GUID"`
	Name    string  `xml:"NAME"`
	Parent  string  `xml:"PARENT"`
	Closing *string `xml:"CLOSINGBALANCE"`
}

func parseFigures(raw []byte) ([]tallyFigure, error) {
	var env struct {
		Ledgers []tallyFigure `xml:"BODY>DATA>COLLECTION>LEDGER"`
		Items   []tallyFigure `xml:"BODY>DATA>COLLECTION>STOCKITEM"`
	}
	err := xml.Unmarshal(bytes.TrimSpace(raw), &env)
	return append(env.Ledgers, env.Items...), err
}

// TallyAmount reads a Tally amount the way Tally signs it: debit is negative.
func TallyAmount(s string) float64 {
	v := TallyNumber(s)
	up := strings.ToUpper(strings.TrimSpace(s))
	switch {
	case strings.HasSuffix(up, "DR") && v > 0:
		return -v
	case strings.HasSuffix(up, "CR") && v < 0:
		return -v
	}
	return v
}

func pullFigures(cfg Config, allowed agentSyncConfig) {
	st := &figuresState
	if time.Since(st.last) < figuresEvery {
		return
	}
	st.last = time.Now()
	for _, k := range []struct{ id, typ, stream, extra string }{
		{"OrderBeatBalances", "Ledger", "BALANCE", debtorsOnly(allowed.IncludedGroups.Ledger)},
		{"OrderBeatStock", "StockItem", "STOCK", ""},
	} {
		raw, err := queryTallyXML(cfg, buildFiguresXML(k.id, k.typ, k.extra, cfg.CompanyName))
		if err != nil || CheckTallyExportError(raw) != "" {
			log.Printf("[AGENT_LAN] reading %s: %v %s", k.stream, err, CheckTallyExportError(raw))
			continue
		}
		recs, err := parseFigures(raw)
		if err != nil {
			log.Printf("[AGENT_LAN] reading %s: %v", k.stream, err)
			continue
		}
		// Tally leaves out or blanks a zero; when no record has a figure at all
		// it did not give them, and zero would be wrong.
		given := false
		for _, r := range recs {
			given = given || (r.Closing != nil && strings.TrimSpace(*r.Closing) != "")
		}
		if !given {
			continue
		}
		batch, keys := []map[string]any{}, []string{}
		flush := func() bool {
			if len(batch) == 0 {
				return true
			}
			halted, err := postPull(cfg, batch)
			if err != nil || halted {
				return false
			}
			for i, b := range batch {
				st.sent[keys[i]] = b["tally_snapshot"].(map[string]any)["closing"].(string)
			}
			batch, keys = nil, nil
			return true
		}
		for _, r := range recs {
			v := ""
			if r.Closing != nil {
				v = strings.TrimSpace(*r.Closing)
			}
			key := k.stream + r.GUID
			if old, ok := st.sent[key]; r.GUID == "" || (ok && old == v) {
				continue
			}
			snap := map[string]any{"name": r.Name, "closing": v}
			if k.stream == "BALANCE" {
				snap["amount"] = TallyAmount(v)
			}
			batch = append(batch, map[string]any{"company_id": cfg.CompanyID, "stream_name": k.stream, "tally_remote_id": r.GUID, "tally_alter_id": int64(0), "tally_snapshot": snap})
			keys = append(keys, key)
			if len(batch) == 100 && !flush() {
				return
			}
		}
		if !flush() {
			return
		}
	}
}

// debtorsOnly limits a ledger collection to customers: everything under Sundry
// Debtors, at any depth, unless the company chose particular groups.
func debtorsOnly(groups []string) string {
	if len(groups) == 0 || (len(groups) == 1 && strings.EqualFold(strings.TrimSpace(groups[0]), "Sundry Debtors")) {
		return "<CHILDOF>$$GroupSundryDebtors</CHILDOF><BELONGSTO>Yes</BELONGSTO>"
	}
	return ""
}

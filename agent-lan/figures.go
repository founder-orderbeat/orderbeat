package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"log"
	"os"
	"sort"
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
	if allowed.TrackBatches {
		pullBatches(cfg, st)
	}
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

// maxBatchItems caps how many items' batches are read in one cycle: Tally
// answers batches one item at a time.
const maxBatchItems = 2000

// pullBatches sends each item's stock by godown and batch, when it changed.
// Tally lists batches only for one named item, so it asks for the items kept
// by batch first, then for each one's batches.
func pullBatches(cfg Config, st *figures) {
	raw, err := queryTallyXML(cfg, buildBatchItemsXML(cfg.CompanyName))
	if err != nil || CheckTallyExportError(raw) != "" {
		log.Printf("[AGENT_LAN] reading batches: %v %s", err, CheckTallyExportError(raw))
		return
	}
	names, err := parseNames(raw)
	if err != nil {
		log.Printf("[AGENT_LAN] reading batches: %v", err)
		return
	}
	if len(names) == 0 {
		return // no item is kept by batch: leave what OrderBeat has
	}
	if len(names) > maxBatchItems {
		log.Printf("[AGENT_LAN] %d items are kept by batch; reading the first %d", len(names), maxBatchItems)
		names = names[:maxBatchItems]
	}
	items := map[string][]map[string]string{}
	for _, n := range names {
		raw, err := queryTallyXML(cfg, buildBatchesXML(cfg.CompanyName, n))
		if err != nil || CheckTallyExportError(raw) != "" {
			log.Printf("[AGENT_LAN] reading batches of %s: %v %s", n, err, CheckTallyExportError(raw))
			return // try again next cycle rather than send a part as the whole
		}
		b, err := parseBatches(raw, n)
		if err != nil {
			log.Printf("[AGENT_LAN] reading batches of %s: %v", n, err)
			return
		}
		items[n] = b[n]
	}
	sort.Strings(names)
	var batch []map[string]any
	var keys, vals []string
	flush := func() bool {
		if len(batch) == 0 {
			return true
		}
		halted, err := postPull(cfg, batch)
		if err != nil || halted {
			return false
		}
		for i := range keys {
			st.sent[keys[i]] = vals[i]
		}
		batch, keys, vals = nil, nil, nil
		return true
	}
	add := func(key string, snap map[string]any) {
		b, _ := json.Marshal(snap)
		if st.sent["BATCHES"+key] == string(b) {
			return
		}
		batch = append(batch, map[string]any{"company_id": cfg.CompanyID, "stream_name": "BATCHES", "tally_remote_id": "", "tally_alter_id": int64(0), "tally_snapshot": snap})
		keys, vals = append(keys, "BATCHES"+key), append(vals, string(b))
	}
	for _, n := range names {
		add("|"+n, map[string]any{"name": n, "batches": items[n]})
		if len(batch) >= 100 && !flush() {
			return
		}
	}
	add("*", map[string]any{"all_items": names})
	flush()
}

// buildBatchItemsXML lists the items kept by batch.
func buildBatchItemsXML(companyName string) string {
	return fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>OrderBeatBatchItems</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY><SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT></STATICVARIABLES>
      <TDL><TDLMESSAGE><COLLECTION NAME="OrderBeatBatchItems"><TYPE>StockItem</TYPE><FETCH>NAME</FETCH><FILTER>OBBatchWise</FILTER></COLLECTION><SYSTEM TYPE="Formula" NAME="OBBatchWise">$IsBatchWiseOn</SYSTEM></TDLMESSAGE></TDL>
    </DESC>
  </BODY>
</ENVELOPE>`, esc(companyName))
}

// parseNames reads the names of the records in an answer.
func parseNames(raw []byte) ([]string, error) {
	var env struct {
		Coll struct {
			Nodes []xmlNode `xml:",any"`
		} `xml:"BODY>DATA>COLLECTION"`
	}
	if err := xml.Unmarshal(bytes.TrimSpace(cleanTallyXML(raw)), &env); err != nil {
		return nil, err
	}
	var out []string
	for _, n := range env.Coll.Nodes {
		if name := firstText(n.attr("NAME"), child(n.Nodes, "NAME")); name != "" {
			out = append(out, name)
		}
	}
	return out, nil
}

// buildBatchesXML asks for one item's stock by batch and godown. The expiry
// is asked for as text: as a date, Tally sends only a day number.
func buildBatchesXML(companyName, item string) string {
	return fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>OrderBeatBatches</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY><SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT></STATICVARIABLES>
      <TDL><TDLMESSAGE><COLLECTION NAME="OrderBeatBatches"><TYPE>Batch</TYPE><CHILDOF>%s</CHILDOF><FETCH>NAME,GODOWNNAME,CLOSINGBALANCE</FETCH><COMPUTE>OBEXPIRY:$$String:$ExpiryPeriod</COMPUTE></COLLECTION></TDLMESSAGE></TDL>
    </DESC>
  </BODY>
</ENVELOPE>`, esc(companyName), esc(item))
}

// parseBatches reads stock by item, godown and batch. Tally names the record
// and its parts differently by version, so it accepts each.
func parseBatches(raw []byte, item string) (map[string][]map[string]string, error) {
	var env struct {
		Coll struct {
			Nodes []xmlNode `xml:",any"`
		} `xml:"BODY>DATA>COLLECTION"`
	}
	if err := xml.Unmarshal(bytes.TrimSpace(raw), &env); err != nil {
		return nil, err
	}
	out := map[string][]map[string]string{}
	for _, n := range env.Coll.Nodes {
		item := firstText(child(n.Nodes, "STOCKITEMNAME"), child(n.Nodes, "PARENT"), item)
		closing := child(n.Nodes, "CLOSINGBALANCE")
		if item == "" || closing == "" {
			continue
		}
		expiry := ""
		for _, layout := range []string{"20060102", "2-Jan-2006", "2-Jan-06"} {
			if d, err := time.Parse(layout, firstText(child(n.Nodes, "OBEXPIRY"), child(n.Nodes, "EXPIRYPERIOD"))); err == nil {
				expiry = d.Format("2006-01-02")
			}
		}
		out[item] = append(out[item], map[string]string{"godown": child(n.Nodes, "GODOWNNAME"),
			"batch": firstText(child(n.Nodes, "BATCHNAME"), child(n.Nodes, "NAME"), n.attr("NAME")), "expiry": expiry, "closing": closing})
	}
	return out, nil
}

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
	// Batches, read one item at a time: each item's stock when last read,
	// when, and what it had.
	batchStock map[string]string
	batchRead  map[string]time.Time
	batches    map[string][]map[string]string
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

// Tally answers batches one item at a time, about 35 ms each, so a cycle reads
// the items whose stock changed and a few others in turn (a move between
// godowns leaves the total unchanged), at most maxBatchItems.
const (
	maxBatchItems    = 400
	batchRefreshEach = 60
)

// pullBatches sends each item's stock by godown and batch, when it changed.
// Tally lists batches only for one named item, so it asks for the items kept
// by batch first, then for each one's batches.
func pullBatches(cfg Config, st *figures) {
	raw, err := queryTallyXML(cfg, buildBatchItemsXML(cfg.CompanyName))
	if err != nil || CheckTallyExportError(raw) != "" {
		log.Printf("[AGENT_LAN] reading batches: %v %s", err, CheckTallyExportError(raw))
		return
	}
	stock, err := parseItemStock(raw)
	if err != nil {
		log.Printf("[AGENT_LAN] reading batches: %v", err)
		return
	}
	if len(stock) == 0 {
		return // no item is kept by batch: leave what OrderBeat has
	}
	if st.batches == nil {
		st.batchStock, st.batchRead, st.batches = map[string]string{}, map[string]time.Time{}, map[string][]map[string]string{}
	}
	names := make([]string, 0, len(stock))
	for n := range stock {
		names = append(names, n)
	}
	// The first read takes every item, about a minute for a big company, once:
	// until then invoices cannot be billed from a batch OrderBeat has not seen.
	limit := maxBatchItems
	if len(st.batches) == 0 {
		limit = len(stock)
	}
	for _, n := range batchesToRead(st, stock, limit, batchRefreshEach) {
		raw, err := queryTallyXML(cfg, buildBatchesXML(cfg.CompanyName, n))
		if err != nil || CheckTallyExportError(raw) != "" {
			log.Printf("[AGENT_LAN] reading batches of %s: %v %s", n, err, CheckTallyExportError(raw))
			break // the rest next cycle
		}
		b, err := parseBatches(raw, n)
		if err != nil {
			log.Printf("[AGENT_LAN] reading batches of %s: %v", n, err)
			break
		}
		st.batches[n], st.batchStock[n], st.batchRead[n] = b[n], stock[n], time.Now()
	}
	// Send only items read at least once: the list of all items waits until
	// every one has been, or the others' batches would be taken as gone.
	items := map[string][]map[string]string{}
	all := true
	for _, n := range names {
		if b, ok := st.batches[n]; ok {
			items[n] = b
		} else {
			all = false
		}
	}
	names = names[:0]
	for n := range items {
		names = append(names, n)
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
	if all {
		add("*", map[string]any{"all_items": names})
	}
	flush()
}

// batchesToRead: items never read or whose stock changed, then the ones read
// longest ago, refresh of them at most, max in all.
func batchesToRead(st *figures, stock map[string]string, max, refresh int) []string {
	var changed, rest []string
	for n, s := range stock {
		if _, ok := st.batches[n]; !ok || st.batchStock[n] != s {
			changed = append(changed, n)
		} else {
			rest = append(rest, n)
		}
	}
	sort.Strings(changed)
	sort.Slice(rest, func(i, j int) bool {
		if a, b := st.batchRead[rest[i]], st.batchRead[rest[j]]; !a.Equal(b) {
			return a.Before(b)
		}
		return rest[i] < rest[j]
	})
	if len(changed) > max {
		changed = changed[:max]
	}
	if n := min(refresh, max-len(changed), len(rest)); n > 0 {
		changed = append(changed, rest[:n]...)
	}
	return changed
}

// parseItemStock reads each item's name and closing stock.
func parseItemStock(raw []byte) (map[string]string, error) {
	var env struct {
		Coll struct {
			Nodes []xmlNode `xml:",any"`
		} `xml:"BODY>DATA>COLLECTION"`
	}
	if err := xml.Unmarshal(bytes.TrimSpace(cleanTallyXML(raw)), &env); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, n := range env.Coll.Nodes {
		if name := firstText(n.attr("NAME"), child(n.Nodes, "NAME")); name != "" {
			out[name] = strings.TrimSpace(child(n.Nodes, "CLOSINGBALANCE"))
		}
	}
	return out, nil
}

// buildBatchItemsXML lists the items kept by batch.
func buildBatchItemsXML(companyName string) string {
	return fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>OrderBeatBatchItems</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY><SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT></STATICVARIABLES>
      <TDL><TDLMESSAGE><COLLECTION NAME="OrderBeatBatchItems"><TYPE>StockItem</TYPE><FETCH>NAME,CLOSINGBALANCE</FETCH><FILTER>OBBatchWise</FILTER></COLLECTION><SYSTEM TYPE="Formula" NAME="OBBatchWise">$IsBatchWiseOn</SYSTEM></TDLMESSAGE></TDL>
    </DESC>
  </BODY>
</ENVELOPE>`, esc(companyName))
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

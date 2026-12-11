package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"log"
	"math"
	"strings"
	"time"
)

// Orders, invoices, payments and credit notes read from Tally.

type voucherKind struct {
	stream string
	filter string // TDL formula
}

var voucherKinds = []voucherKind{
	{"VCH_SALES_ORDER", `$VoucherTypeName = "Sales Order" Or $Parent:VoucherType:$VoucherTypeName = "Sales Order"`},
	{"VCH_SALES", `$$IsSales:$VoucherTypeName`},
	{"VCH_RECEIPT", `$$IsReceipt:$VoucherTypeName`},
	{"VCH_CREDIT_NOTE", `$$IsCreditNote:$VoucherTypeName`},
}

func BuildVoucherDeltaXML(k voucherKind, fromAlterID int64, companyName string, fields ...voucherField) string {
	extra := ""
	for _, f := range fields {
		if m := tagKey(f.Tag); reMethod.MatchString(m) {
			extra += "," + m
		}
	}
	return fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>OrderBeat_%s</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY><SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT></STATICVARIABLES>
      <TDL><TDLMESSAGE><COLLECTION NAME="OrderBeat_%s"><TYPE>Voucher</TYPE><FETCH>GUID,REMOTEID,ALTERID,DATE,VOUCHERNUMBER,VOUCHERTYPENAME,PARTYLEDGERNAME,NARRATION,ISCANCELLED,AMOUNT,ALLINVENTORYENTRIES.STOCKITEMNAME,ALLINVENTORYENTRIES.ACTUALQTY,ALLINVENTORYENTRIES.BILLEDQTY,ALLINVENTORYENTRIES.RATE,ALLINVENTORYENTRIES.AMOUNT,ALLINVENTORYENTRIES.BATCHALLOCATIONS.ORDERNO,ALLLEDGERENTRIES.LEDGERNAME,ALLLEDGERENTRIES.AMOUNT%s</FETCH><FILTER>AlterFilter,KindFilter</FILTER></COLLECTION><SYSTEM TYPE="Formula" NAME="AlterFilter">$AlterID > %d</SYSTEM><SYSTEM TYPE="Formula" NAME="KindFilter">%s</SYSTEM></TDLMESSAGE></TDL>
    </DESC>
  </BODY>
</ENVELOPE>`, k.stream, esc(companyName), k.stream, extra, fromAlterID, k.filter)
}

// child is the text of the named element directly under nodes.
func child(nodes []xmlNode, tag string) string {
	for _, n := range nodes {
		if !n.isUDF() && tagKey(n.XMLName.Local) == tag {
			return n.leaf()
		}
	}
	return ""
}

// ParseVoucherDeltas turns Tally's vouchers into the records OrderBeat takes.
func ParseVoucherDeltas(raw []byte, stream, companyID string, fields ...voucherField) ([]map[string]any, error) {
	var env struct {
		Coll xmlNode `xml:"BODY>DATA>COLLECTION"`
	}
	if err := xml.Unmarshal(bytes.TrimSpace(raw), &env); err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, v := range env.Coll.Nodes {
		if tagKey(v.XMLName.Local) != "VOUCHER" {
			continue
		}
		get := func(tag string) string { return child(v.Nodes, tag) }
		alter := int64(TallyNumber(get("ALTERID")))
		guid, remote := get("GUID"), get("REMOTEID")
		if remote == "" {
			remote = v.attr("REMOTEID")
		}
		if remote == "" {
			remote = guid
		}
		if alter <= 0 || remote == "" || get("VOUCHERNUMBER") == "" {
			continue
		}
		party := get("PARTYLEDGERNAME")
		lines := []map[string]any{}
		partyTotal, inventory := 0.0, 0.0
		seen := map[string]bool{}
		for _, n := range v.Nodes {
			switch tagKey(n.XMLName.Local) {
			case "ALLINVENTORYENTRIES", "INVENTORYENTRIES":
				item := child(n.Nodes, "STOCKITEMNAME")
				if item == "" {
					continue
				}
				order, _ := find(n.Nodes, "ORDERNO", false)
				if strings.Contains(strings.ToLower(order), "not applicable") {
					order = ""
				}
				amount := math.Abs(TallyNumber(child(n.Nodes, "AMOUNT")))
				inventory += amount
				lines = append(lines, map[string]any{"item": item, "actual": child(n.Nodes, "ACTUALQTY"), "billed": child(n.Nodes, "BILLEDQTY"),
					"rate": child(n.Nodes, "RATE"), "amount": amount, "order_no": order})
			case "ALLLEDGERENTRIES", "LEDGERENTRIES":
				// Tally may list the party under both names: count it once.
				key := tagKey(n.XMLName.Local)
				if strings.EqualFold(child(n.Nodes, "LEDGERNAME"), party) && party != "" && !seen[otherEntries(key)] {
					seen[key] = true
					partyTotal += TallyNumber(child(n.Nodes, "AMOUNT"))
				}
			}
		}
		net := math.Abs(partyTotal)
		if net == 0 {
			net = math.Abs(TallyNumber(get("AMOUNT")))
		}
		if net == 0 {
			net = inventory
		}
		snap := map[string]any{"voucher_number": get("VOUCHERNUMBER"), "voucher_kind": get("VOUCHERTYPENAME"), "party_name": party,
			"net_amount": math.Round(net*100) / 100, "narration": get("NARRATION"), "guid": guid, "cancelled": TallyYes(get("ISCANCELLED")), "lines": lines}
		if stream == "VCH_SALES_ORDER" || stream == "VCH_SALES" {
			own := map[string]any{}
			for _, f := range fields {
				if x, ok := find(v.Nodes, tagKey(f.Tag), true); ok && x != "" {
					own[f.ID] = x
				}
			}
			if len(own) > 0 {
				snap["fields"] = own
			}
		}
		if d, err := time.Parse("20060102", get("DATE")); err == nil {
			snap["voucher_date"] = d.Format("2006-01-02")
		}
		rec := map[string]any{"company_id": companyID, "stream_name": stream, "tally_remote_id": remote, "tally_alter_id": alter, "tally_snapshot": snap}
		if partyTotal != 0 && stream != "VCH_RECEIPT" {
			// The customer's own entry is exact, so a difference is a real edit.
			rec["tally_net_amount"] = snap["net_amount"]
		}
		out = append(out, rec)
	}
	return out, nil
}

func otherEntries(key string) string {
	if key == "LEDGERENTRIES" {
		return "ALLLEDGERENTRIES"
	}
	return "LEDGERENTRIES"
}

// Tally looks through every voucher to answer, so not on every cycle.
const vouchersEvery = time.Minute

var vouchersLast time.Time

func pullVouchers(cfg Config, watermarks map[string]int64, fields []voucherField) (stop bool) {
	if time.Since(vouchersLast) < vouchersEvery {
		return false
	}
	vouchersLast = time.Now()
	for _, k := range voucherKinds {
		raw, err := queryTallyXML(cfg, BuildVoucherDeltaXML(k, streamStartAlterID(watermarks, k.stream, 0), cfg.CompanyName, fields...))
		if err != nil {
			log.Printf("[AGENT_LAN] reading %s: %v", k.stream, err)
			continue
		}
		if tErr := CheckTallyExportError(raw); tErr != "" {
			log.Printf("[AGENT_LAN] reading %s: %s", k.stream, tErr)
			continue
		}
		recs, err := ParseVoucherDeltas(raw, k.stream, cfg.CompanyID, fields...)
		if err != nil {
			log.Printf("[AGENT_LAN] reading %s: %v", k.stream, err)
			continue
		}
		if _, stop := postMasterBatches(cfg, recs); stop {
			return true
		}
	}
	return false
}

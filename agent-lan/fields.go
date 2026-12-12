package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Tally Fields: extra fields each company switches on in OrderBeat. The server
// says which to read (tallyFieldsConfig) and sends the values to write with
// each master. It can also ask for a full re-read, after a field is switched
// on, and for a search for the company's own custom fields (UDFs).

type tallyFieldsConfig struct {
	Fields   []tallyFieldCfg   `json:"fields"`
	Resync   map[string]string `json:"resync"`   // stream -> token
	Discover string            `json:"discover"` // token
	// Custom fields to read from orders and invoices.
	Vouchers []voucherField `json:"voucher_fields"`
}

type voucherField struct {
	ID  string `json:"id"`
	Tag string `json:"tag"`
}

type tallyFieldCfg struct {
	ID     string `json:"id"`
	Entity string `json:"entity"` // CUSTOMER | ITEM
	Custom bool   `json:"custom"`
	Fetch  string `json:"fetch"`
	Tag    string `json:"tag"`
}

// OutboxField is a custom field to write on a Tally record.
type OutboxField struct {
	TallyName string `json:"tally_name"`
	UDFType   string `json:"udf_type"`
	UDFIndex  int    `json:"udf_index"`
	Value     string `json:"value"`
}

// xmlNode is any element of Tally's answer.
type xmlNode struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Text    string     `xml:",chardata"`
	Nodes   []xmlNode  `xml:",any"`
}

func (n xmlNode) attr(name string) string {
	for _, a := range n.Attrs {
		if strings.EqualFold(a.Name.Local, name) {
			return a.Value
		}
	}
	return ""
}

func (n xmlNode) isUDF() bool {
	return strings.EqualFold(n.XMLName.Space, "UDF") || n.XMLName.Space == "TallyUDF"
}

// leaf is the text of the element, or of the first element inside it with text.
func (n xmlNode) leaf() string {
	if len(n.Nodes) == 0 {
		return strings.TrimSpace(n.Text)
	}
	for _, c := range n.Nodes {
		if v := c.leaf(); v != "" {
			return v
		}
	}
	return ""
}

// tagKey makes names comparable: Tally drops spaces and case in XML tags, and
// adds ".LIST" to repeated fields.
func tagKey(s string) string {
	s = strings.TrimSuffix(strings.ToUpper(strings.TrimSpace(s)), ".LIST")
	return strings.Map(func(r rune) rune {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			return r
		}
		return -1
	}, s)
}

// find returns the value of the named element anywhere under nodes. A custom
// field only matches a UDF element and a standard one only a plain element:
// companies do name their own fields like Tally's.
func find(nodes []xmlNode, tag string, custom bool) (string, bool) {
	for _, n := range nodes {
		if n.isUDF() == custom && tagKey(n.XMLName.Local) == tag {
			return n.leaf(), true
		}
	}
	for _, n := range nodes {
		if n.isUDF() == custom && len(n.Nodes) > 0 {
			if v, ok := find(n.Nodes, tag, custom); ok {
				return v, true
			}
		}
	}
	return "", false
}

// reMethod is what may go into a Tally FETCH list; anything else is ignored.
var reMethod = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// extraFetch is the part of a FETCH list for the fields switched on.
func extraFetch(fields []tallyFieldCfg, entity string) string {
	out := ""
	for _, f := range fields {
		if m := tagKey(f.Fetch); f.Entity == entity && reMethod.MatchString(m) {
			out += "," + m
		}
	}
	return out
}

// extraValues reads the switched-on fields of one record. A field Tally did
// not send is left out (Tally omits custom fields that are blank).
func extraValues(fields []tallyFieldCfg, entity string, nodes []xmlNode) map[string]any {
	out := map[string]any{}
	for _, f := range fields {
		if f.Entity != entity {
			continue
		}
		if v, ok := find(nodes, tagKey(f.Tag), f.Custom); ok {
			out[f.ID] = v
		}
	}
	return out
}

// reCharRef matches numeric character references; Tally uses &#4; (not allowed
// in XML) in values such as "Not Applicable", which would fail the whole answer.
var reCharRef = regexp.MustCompile(`&#(x[0-9A-Fa-f]+|[0-9]+);`)

// cleanTallyXML removes characters XML does not allow.
func cleanTallyXML(raw []byte) []byte {
	raw = reCharRef.ReplaceAllFunc(raw, func(m []byte) []byte {
		s := string(m[2 : len(m)-1])
		base := 10
		if s[0] == 'x' {
			s, base = s[1:], 16
		}
		if n, err := strconv.ParseInt(s, base, 32); err != nil || (n < 32 && n != 9 && n != 10 && n != 13) {
			return nil
		}
		return m
	})
	return bytes.Map(func(r rune) rune {
		if r < 32 && r != 9 && r != 10 && r != 13 {
			return -1
		}
		return r
	}, raw)
}

// udfXML writes custom fields on a master, in the form Tally exports them.
func udfXML(fields []OutboxField) string {
	var b strings.Builder
	for _, f := range fields {
		tag := tagKey(f.TallyName)
		if !reMethod.MatchString(tag) || f.UDFIndex <= 0 || strings.TrimSpace(f.Value) == "" {
			continue // never sends a blank, which would wipe Tally's value
		}
		typ := f.UDFType
		if typ == "" {
			typ = "String"
		}
		fmt.Fprintf(&b, "\n            <UDF:%s.LIST DESC=\"`%s`\" ISLIST=\"YES\" TYPE=\"%s\" INDEX=\"%d\"><UDF:%s DESC=\"`%s`\">%s</UDF:%s></UDF:%s.LIST>",
			tag, esc(f.TallyName), esc(typ), f.UDFIndex, tag, esc(f.TallyName), esc(f.Value), tag, tag)
	}
	return b.String()
}

// resyncStart is where to read a stream from: the beginning when a full
// re-read is asked for.
func (c tallyFieldsConfig) resyncStart(stream string, normal int64) int64 {
	if c.Resync[stream] != "" {
		return 0
	}
	return normal
}

// postMasterBatches sends records oldest first in small batches, so a full
// re-read of a big company fits the server's limits and a break part-way
// leaves the saved position right. ok is false when any batch did not go
// through; stop is true when sync must stop altogether.
func postMasterBatches(cfg Config, batch []map[string]any) (ok, stop bool) {
	sort.SliceStable(batch, func(i, j int) bool {
		return batch[i]["tally_alter_id"].(int64) < batch[j]["tally_alter_id"].(int64)
	})
	const size = 100
	for len(batch) > 0 {
		n := min(size, len(batch))
		halted, err := postPull(cfg, batch[:n])
		if halted {
			return false, true
		}
		if err != nil {
			log.Printf("[AGENT_LAN] sending Tally records: %v", err)
			return false, false
		}
		batch = batch[n:]
	}
	return true, false
}

// reportFields tells the server what was finished. Best effort: whatever is
// not recorded is asked for again on the next cycle.
func reportFields(cfg Config, body map[string]any) {
	body["company_id"] = cfg.CompanyID
	raw, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, cfg.CloudBaseURL+"/v1/sync/agent/fields", bytes.NewReader(raw))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.AgentToken)
	req.Header.Set("X-Company-ID", cfg.CompanyID)
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		log.Printf("[AGENT_LAN] Tally fields report failed: %v", err)
		return
	}
	_ = resp.Body.Close()
}

type foundField struct {
	Entity   string   `json:"entity"`
	Name     string   `json:"name"`
	UDFType  string   `json:"udf_type"`
	UDFIndex int      `json:"udf_index"`
	Samples  []string `json:"samples"`
	Standard bool     `json:"standard,omitempty"` // one of Tally's own fields
}

// maxStandardFound caps Tally's own fields listed per kind of record.
const maxStandardFound = 60

// skipStandard are Tally's own fields that are never worth offering: what
// OrderBeat reads anyway, and Tally's bookkeeping.
var skipStandard = map[string]bool{}

func init() {
	for _, t := range strings.Fields(`GUID ALTERID MASTERID NAME PARENT LANGUAGENAME OLDAUDITENTRYIDS ALTEREDON ENTEREDBY ALTEREDBY
		RESERVEDNAME VOUCHERKEY VCHKEY PERSISTEDVIEW OBJVIEW CREATEDDATE ALTEREDDATE UPDATEDDATETIME
		LEDGERMOBILE PARTYGSTIN LEDSTATENAME STATENAME CREDITLIMIT CLOSINGBALANCE BASEUNITS ADDITIONALUNITS DENOMINATOR CONVERSION
		HSNCODE GSTDETAILS GSTAPPLICABLE GSTREGISTRATIONTYPE OPENINGVALUE CLOSINGVALUE CLOSINGRATE CLOSINGQTY
		DATE VOUCHERNUMBER VOUCHERTYPENAME PARTYLEDGERNAME AMOUNT ORDERBEATSYNCTXNID ORDERBEATORIGIN`) {
		skipStandard[t] = true
	}
}

// emptyValue is a value that says nothing about a field.
func emptyValue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "no", "yes", "0", "0.00", "not applicable", "applicable", "?", "000000000":
		return true
	}
	return reGUID.MatchString(strings.TrimSpace(v))
}

var reGUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// housekeeping: Tally's own settings, flags and tax set-up, seen on a real
// TallyPrime, which nobody wants as a field.
func housekeeping(key string) bool {
	for _, p := range []string{"IS", "VAT", "EXCISE", "SALESTAX", "SERVICETAX", "TDS", "TCS", "FBT", "BANK", "REMOTE", "GST", "AFFECTS", "TAXTYPE", "SORTPOSITION", "COSTING", "VALUATION",
		"OPENING", "CREATEDBY", "STARTINGFROM", "PRIOR", "OLD", "TAXCLASSIFICATION", "RATEOF", "ROUNDING", "BASICTYPEOFDUTY", "APPROPRIATEFOR", "IFSCODE", "LEDGERPHONE", "LEDGEREMAIL"} {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	for _, p := range []string{"GUID", "DATETIME", "ISDCODE", "APPLICAB", "METHOD"} {
		if strings.Contains(key, p) {
			return true
		}
	}
	return false
}

// discoverSample is how many of the newest records to look at: enough to meet
// each custom field filled in at least once, without holding Tally up.
const discoverSample = 500

// BuildDiscoverXML asks for every field of records changed after fromAlterID.
func BuildDiscoverXML(tallyType string, fromAlterID int64, companyName string, only ...string) string {
	kind, kindFormula := "", ""
	if len(only) > 0 {
		kind, kindFormula = ",KindFilter", `<SYSTEM TYPE="Formula" NAME="KindFilter">`+only[0]+`</SYSTEM>`
	}
	return fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>OrderBeatDiscover%s</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY><SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT></STATICVARIABLES>
      <TDL><TDLMESSAGE><COLLECTION NAME="OrderBeatDiscover%s"><TYPE>%s</TYPE><NATIVEMETHOD>*</NATIVEMETHOD><FILTER>AlterFilter%s</FILTER></COLLECTION><SYSTEM TYPE="Formula" NAME="AlterFilter">$AlterID > %d</SYSTEM>%s</TDLMESSAGE></TDL>
    </DESC>
  </BODY>
</ENVELOPE>`, tallyType, esc(companyName), tallyType, tallyType, kind, fromAlterID, kindFormula)
}

// ParseDiscovered lists the custom fields on the records in Tally's answer,
// then Tally's own single-value fields that have a value somewhere.
func ParseDiscovered(raw []byte, entity string) ([]foundField, error) {
	var env struct {
		Coll xmlNode `xml:"BODY>DATA>COLLECTION"`
	}
	if err := xml.Unmarshal(bytes.TrimSpace(raw), &env); err != nil {
		return nil, err
	}
	var out []foundField
	at := map[string]int{}
	type std struct {
		name    string
		samples []string
	}
	var stds []*std
	stdAt := map[string]*std{}
	for _, rec := range env.Coll.Nodes {
		for _, n := range rec.Nodes {
			if !n.isUDF() {
				// A field with one value: plain text, or a list holding just that.
				key := tagKey(n.XMLName.Local)
				v := n.leaf()
				single := len(n.Nodes) == 0 || (len(n.Nodes) == 1 && len(n.Nodes[0].Nodes) == 0 && !n.Nodes[0].isUDF())
				if !single || emptyValue(v) || skipStandard[key] || housekeeping(key) || !reMethod.MatchString(key) {
					continue
				}
				s := stdAt[key]
				if s == nil {
					if len(stds) >= maxStandardFound {
						continue
					}
					s = &std{name: key}
					stdAt[key] = s
					stds = append(stds, s)
				}
				dup := false
				for _, x := range s.samples {
					dup = dup || x == v
				}
				if !dup && len(s.samples) < 3 {
					s.samples = append(s.samples, v)
				}
				continue
			}
			key, v := tagKey(n.XMLName.Local), n.leaf()
			i, seen := at[key]
			if !seen {
				name := strings.Trim(strings.TrimSpace(n.attr("DESC")), "`")
				if tagKey(name) != key {
					name = key
				}
				idx, _ := strconv.Atoi(strings.TrimSpace(n.attr("INDEX")))
				out = append(out, foundField{Entity: entity, Name: name, UDFType: n.attr("TYPE"), UDFIndex: idx, Samples: []string{}})
				i = len(out) - 1
				at[key] = i
			}
			dup := v == ""
			for _, s := range out[i].Samples {
				dup = dup || s == v
			}
			if !dup && len(out[i].Samples) < 3 {
				out[i].Samples = append(out[i].Samples, v)
			}
		}
	}
	for _, s := range stds {
		if _, clash := at[s.name]; !clash { // a custom field of the same name wins
			out = append(out, foundField{Entity: entity, Name: s.name, Samples: s.samples, Standard: true})
		}
	}
	return out, nil
}

// discoverFields looks for custom fields on the newest customers, items and orders.
func discoverFields(cfg Config, token string, watermarks map[string]int64) {
	found := []foundField{}
	for _, k := range []struct{ entity, typ, stream, only string }{
		// Customers only: tax, bank and sales ledgers have fields of their own.
		{"CUSTOMER", "Ledger", "LEDGER_PARTY", "$$IsBelongsTo:$$GroupSundryDebtors"}, {"ITEM", "StockItem", "STOCK_ITEM", ""},
		{"ORDER", "Voucher", "VCH_SALES_ORDER", voucherKinds[0].filter}, {"ORDER", "Voucher", "VCH_SALES", voucherKinds[1].filter},
	} {
		// Orders: only custom fields, which are what order fields use.
		var only []string
		if k.only != "" {
			only = []string{k.only}
		}
		raw, err := queryTallyXML(cfg, BuildDiscoverXML(k.typ, max(0, watermarks[k.stream]-discoverSample), cfg.CompanyName, only...))
		if err != nil {
			log.Printf("[AGENT_LAN] looking for custom fields: %v", err)
			return // asked again next cycle
		}
		f, err := ParseDiscovered(raw, k.entity)
		if err != nil {
			log.Printf("[AGENT_LAN] looking for custom fields: %v", err)
			continue
		}
		for _, x := range f {
			if !x.Standard || k.entity != "ORDER" {
				found = append(found, x)
			}
		}
	}
	log.Printf("[AGENT_LAN] custom Tally fields found: %d", len(found))
	reportFields(cfg, map[string]any{"discover": token, "found": found})
}

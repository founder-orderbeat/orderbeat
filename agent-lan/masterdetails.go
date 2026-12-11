package main

import (
	"sort"
	"strings"
	"time"
)

// Tally keeps some details of a customer or item in different places, by
// version and by what the company has switched on. These look in each.

// lastFind is like find, but the last match: Tally lists dated details oldest first.
func lastFind(nodes []xmlNode, tag string) string {
	out := ""
	for _, n := range nodes {
		if n.isUDF() {
			continue
		}
		if tagKey(n.XMLName.Local) == tag {
			if v := n.leaf(); v != "" {
				out = v
			}
		} else if v := lastFind(n.Nodes, tag); v != "" {
			out = v
		}
	}
	return out
}

func section(nodes []xmlNode, tag string) []xmlNode {
	var out []xmlNode
	for _, n := range nodes {
		if !n.isUDF() && tagKey(n.XMLName.Local) == tag {
			out = append(out, n.Nodes...)
		}
	}
	return out
}

func firstText(vs ...string) string {
	for _, v := range vs {
		if v = strings.TrimSpace(v); v != "" && !strings.Contains(strings.ToLower(v), "not applicable") {
			return v
		}
	}
	return ""
}

func (l TallyDeltaLedger) phone() string { return firstText(l.Mobile, l.Phone) }
func (l TallyDeltaLedger) gstin() string {
	return firstText(lastFind(section(l.Rest, "LEDGSTREGDETAILS"), "GSTIN"), l.GSTIN)
}
func (l TallyDeltaLedger) state() string {
	return firstText(lastFind(section(l.Rest, "LEDMAILINGDETAILS"), "STATE"), l.StateName, lastFind(section(l.Rest, "LEDGSTREGDETAILS"), "STATE"))
}

func (it TallyDeltaItem) hsn() string {
	return firstText(lastFind(section(it.Rest, "HSNDETAILS"), "HSNCODE"), lastFind(section(it.Rest, "GSTDETAILS"), "HSNCODE"), it.HSNCode)
}

// gstRate is the item's whole GST rate (its IGST rate), "" when Tally does not say.
func (it TallyDeltaItem) gstRate() string {
	best := ""
	var walk func([]xmlNode)
	walk = func(ns []xmlNode) {
		for _, n := range ns {
			if head := strings.ToLower(child(n.Nodes, "GSTRATEDUTYHEAD")); strings.Contains(head, "integrated") || head == "igst" {
				if v := child(n.Nodes, "GSTRATE"); v != "" {
					best = v
				}
			}
			walk(n.Nodes)
		}
	}
	walk(section(it.Rest, "GSTDETAILS"))
	return firstText(best, it.GSTRate)
}

func (it TallyDeltaItem) price() string {
	// The rate in force today: a price may be entered ahead of its date.
	best := ""
	today := time.Now().Format("2006-01-02")
	for _, r := range it.rates() {
		if r["list"] == "" && r["from"] <= today {
			best = r["rate"]
		}
	}
	return firstText(best, it.StandardPrice)
}
func (it TallyDeltaItem) cost() string {
	return firstText(it.StandardCost, lastFind(section(it.Rest, "STANDARDCOSTLIST"), "RATE"))
}

// rates are the item's selling prices, oldest first: its own (list "") and its
// price levels', each from a date. A level with prices by quantity gives the
// price of the smallest quantity.
func (it TallyDeltaItem) rates() []map[string]string {
	out := []map[string]string{}
	add := func(list, date, rate, discount string) {
		d, err := time.Parse("20060102", strings.TrimSpace(date))
		if err != nil || rate == "" {
			return
		}
		out = append(out, map[string]string{"list": list, "from": d.Format("2006-01-02"), "rate": rate, "discount": discount})
	}
	for _, n := range it.Rest {
		if n.isUDF() {
			continue
		}
		switch tagKey(n.XMLName.Local) {
		case "STANDARDPRICELIST":
			add("", child(n.Nodes, "DATE"), child(n.Nodes, "RATE"), "")
		case "FULLPRICELIST":
			list := firstText(child(n.Nodes, "PRICELEVEL"))
			if list == "" {
				continue
			}
			rate, discount, least := "", "", 0.0
			for _, l := range n.Nodes {
				if tagKey(l.XMLName.Local) != "PRICELEVELLIST" {
					continue
				}
				from := TallyNumber(child(l.Nodes, "STARTINGFROM"))
				if r := child(l.Nodes, "RATE"); r != "" && (rate == "" || from < least) {
					rate, discount, least = r, child(l.Nodes, "DISCOUNT"), from
				}
			}
			add(list, child(n.Nodes, "DATE"), rate, discount)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i]["from"] < out[j]["from"] })
	return out
}

// mailing is the customer's newest mailing details (TallyPrime 3 and later keep them by date).
func (l TallyDeltaLedger) mailing() []xmlNode {
	var best []xmlNode
	from := ""
	for _, n := range l.Rest {
		if !n.isUDF() && tagKey(n.XMLName.Local) == "LEDMAILINGDETAILS" {
			if d := child(n.Nodes, "APPLICABLEFROM"); best == nil || d >= from {
				best, from = n.Nodes, d
			}
		}
	}
	return best
}

// address is the customer's address, line by line.
func (l TallyDeltaLedger) address() []string {
	for _, from := range [][]xmlNode{l.mailing(), l.Rest} {
		var out []string
		for _, n := range section(from, "ADDRESS") {
			if v := n.leaf(); v != "" {
				out = append(out, v)
			}
		}
		if out == nil { // written without a list
			for _, n := range from {
				if v := n.leaf(); !n.isUDF() && tagKey(n.XMLName.Local) == "ADDRESS" && len(n.Nodes) == 0 && v != "" {
					out = append(out, v)
				}
			}
		}
		if out != nil {
			return out
		}
	}
	return nil
}

func (l TallyDeltaLedger) pincode() string {
	pin, _ := find(l.Rest, "PINCODE", false)
	return firstText(child(l.mailing(), "PINCODE"), pin)
}

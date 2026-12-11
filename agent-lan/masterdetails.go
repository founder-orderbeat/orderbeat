package main

import "strings"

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
	return firstText(it.StandardPrice, lastFind(section(it.Rest, "STANDARDPRICELIST"), "RATE"))
}
func (it TallyDeltaItem) cost() string {
	return firstText(it.StandardCost, lastFind(section(it.Rest, "STANDARDCOSTLIST"), "RATE"))
}

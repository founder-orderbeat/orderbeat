package units

import "strings"

// DefaultAliases maps common Indian trade words for units to canonical names.
// Companies can add their own (unit_aliases table); these are the fallback.
var DefaultAliases = map[string]string{
	"pc": "Pcs", "pcs": "Pcs", "piece": "Pcs", "pieces": "Pcs", "nos": "Nos", "no": "Nos", "nag": "Pcs",
	"box": "Box", "boxes": "Box", "dabba": "Box", "dibba": "Box",
	"case": "Case", "cases": "Case", "carton": "Case", "cartons": "Case", "ctn": "Case", "peti": "Case", "peti's": "Case",
	"pkt": "Pkt", "packet": "Pkt", "packets": "Pkt", "pack": "Pkt",
	"dozen": "Dozen", "dz": "Dozen", "darjan": "Dozen",
	"kg": "Kg", "kgs": "Kg", "kilo": "Kg", "g": "g", "gm": "g", "gram": "g",
	"ltr": "Ltr", "litre": "Ltr", "liter": "Ltr", "l": "Ltr", "ml": "ml",
	"bag": "Bag", "bori": "Bag", "jar": "Jar", "tin": "Tin", "bottle": "Btl", "btl": "Btl",
}

// Resolve maps a word a rep typed or said to one of this item's units, using the
// company's aliases first, then the defaults. Returns "" when nothing matches.
func (l Ladder) Resolve(word string, companyAliases map[string]string) string {
	w := strings.ToLower(strings.TrimSpace(word))
	if u, ok := l.Find(w); ok {
		return u.Name
	}
	for _, table := range []map[string]string{companyAliases, DefaultAliases} {
		if canon, ok := table[w]; ok {
			if u, ok := l.Find(canon); ok {
				return u.Name
			}
		}
	}
	return ""
}

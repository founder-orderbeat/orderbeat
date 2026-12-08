// Package orderparse reads an order written or spoken by a rep or retailer
// ("2 peti tata tea aur 5 dabba parle g", "Sharma ko 10 box coffee bhejo") and
// grounds it in the company's own catalogue and customers. It never guesses:
// anything it cannot match confidently comes back as Unclear with candidates,
// for the rep to pick. Used by AI drafting and voice ordering.
package orderparse

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/orderbeat/backend-api/backend/internal/search"
	"github.com/orderbeat/backend-api/backend/internal/units"
)

// Item is a catalogue entry with every name it goes by.
type Item struct {
	ID      string
	SKU     string
	Name    string
	Aliases []string
	Ladder  units.Ladder
	// RateUnit is the unit a bare number means ("10 tea" = 10 of RateUnit).
	RateUnit string
}

// Customer is a shop with every name it goes by.
type Customer struct {
	ID      string
	Name    string
	Aliases []string
}

// Candidate is a possible match shown to the rep when a match is unclear.
type Candidate struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Score float64 `json:"score"`
}

// Line is one ordered item.
type Line struct {
	Text       string      `json:"text"` // the words this line came from
	ItemID     string      `json:"item_id,omitempty"`
	SKU        string      `json:"sku,omitempty"`
	ItemName   string      `json:"item_name,omitempty"`
	Quantities []units.Qty `json:"quantities,omitempty"`
	QtyBase    float64     `json:"qty_base"`
	Confidence float64     `json:"confidence"`
	Unclear    bool        `json:"unclear"`
	Why        string      `json:"why,omitempty"` // what is unclear
	Candidates []Candidate `json:"candidates,omitempty"`
}

// Result is the parsed order.
type Result struct {
	PartyID         string      `json:"party_id,omitempty"`
	PartyName       string      `json:"party_name,omitempty"`
	PartyConfidence float64     `json:"party_confidence"`
	PartyUnclear    bool        `json:"party_unclear"`
	PartyCandidates []Candidate `json:"party_candidates,omitempty"`
	Lines           []Line      `json:"lines"`
	Confidence      float64     `json:"confidence"` // lowest line confidence
}

// Hindi/Hinglish and English number words. Fractions as spoken in trade.
var numberWords = map[string]float64{
	"ek": 1, "do": 2, "teen": 3, "tin": 3, "char": 4, "chaar": 4, "paanch": 5, "panch": 5, "chhe": 6, "che": 6, "chheh": 6,
	"saat": 7, "sat": 7, "aath": 8, "ath": 8, "nau": 9, "das": 10, "gyarah": 11, "barah": 12, "baarah": 12, "pandrah": 15,
	"bees": 20, "bis": 20, "pachees": 25, "tees": 30, "chalis": 40, "pachas": 50, "pachaas": 50, "sau": 100,
	"dedh": 1.5, "dhai": 2.5, "dhaai": 2.5, "aadha": 0.5, "adha": 0.5, "sawa": 1.25,
	"one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10,
	"eleven": 11, "twelve": 12, "fifteen": 15, "twenty": 20, "thirty": 30, "forty": 40, "fifty": 50, "hundred": 100,
	"half": 0.5, "dozen": 12,
	"एक": 1, "दो": 2, "तीन": 3, "चार": 4, "पांच": 5, "पाँच": 5, "छह": 6, "सात": 7, "आठ": 8, "नौ": 9, "दस": 10, "बीस": 20,
}

// Words that carry no item meaning in an order message.
var fillerWords = map[string]bool{
	"bhejo": true, "bhej": true, "dena": true, "de": true, "do_": true, "chahiye": true, "chaiye": true, "please": true, "pls": true,
	"send": true, "order": true, "need": true, "want": true, "bhai": true, "ji": true, "sir": true, "ko": true, "ke": true, "ka": true,
	"ki": true, "liye": true, "for": true, "to": true, "of": true, "the": true, "a": true, "x": true, "nos": true, "qty": true,
	"aaj": true, "kal": true, "tak": true, "tk": true, "jaldi": true, "urgent": true, "today": true, "tomorrow": true, "hai": true, "h": true, "bhi": true, "add": true, "karo": true, "kar": true,
	"भेजो": true, "चाहिए": true, "को": true, "के": true, "लिए": true,
}

// Size units belong to the product name ("500 g", "1 l"), never to quantity.
// Spellings are folded to one form so "500 gm" matches "500g".
var sizeUnits = map[string]string{"g": "g", "gm": "g", "gms": "g", "gram": "g", "grams": "g", "kg": "kg", "kgs": "kg",
	"ml": "ml", "l": "l", "ltr": "l", "litre": "l", "liter": "l", "lt": "l"}

func devanagariDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '०' && r <= '९' {
			b.WriteRune('0' + (r - '०'))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// splitSegments breaks a message into one segment per item.
func splitSegments(text string) []string {
	t := " " + strings.ToLower(devanagariDigits(text)) + " "
	for _, sep := range []string{"\n", ";", ",", " aur ", " and ", " & ", " + ", " और ", " tatha "} {
		t = strings.ReplaceAll(t, sep, "|")
	}
	var out []string
	for _, s := range strings.Split(t, "|") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

type token struct {
	text string
	num  float64
	isNum bool
}

func tokenize(seg string) []token {
	var out []token
	for _, w := range search.Normalize(seg) {
		if n, err := strconv.ParseFloat(w, 64); err == nil {
			out = append(out, token{text: w, num: n, isNum: true})
			continue
		}
		if n, ok := numberWords[w]; ok && w != "do" { // "do" (2) clashes with "do"/"de do" (give)
			out = append(out, token{text: w, num: n, isNum: true})
			continue
		}
		out = append(out, token{text: w})
	}
	// "do" means 2 only right before a unit or item word, e.g. "do peti".
	return out
}

func isWordy(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

// matchItems scores every catalogue item for a query.
func matchItems(query string, items []Item) []Candidate {
	var cands []Candidate
	for _, it := range items {
		names := append([]string{it.Name, it.SKU}, it.Aliases...)
		if s := search.Score(query, names...); s > 0 {
			cands = append(cands, Candidate{ID: it.ID, Name: it.Name, Score: s})
		}
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].Score > cands[j].Score })
	if len(cands) > 3 {
		cands = cands[:3]
	}
	return cands
}

// confidenceOf turns a best score and the gap to the runner-up into 0..1.
func confidenceOf(best, second float64) float64 {
	c := math.Min(best/3.5, 1)
	if second > 0 {
		gap := best - second
		if gap < 0.3 {
			c *= 0.5 + gap
		}
	}
	return math.Round(c*100) / 100
}

const minConfidence = 0.55

// parseSegment reads one item: quantities with units, and the item words.
func parseSegment(seg string, items []Item, unitAliases map[string]string) Line {
	line := Line{Text: seg}
	toks := tokenize(seg)
	// "do" handled here: number 2 when followed by a unit word.
	type qtyPart struct {
		n    float64
		unit string
	}
	var qtys []qtyPart
	var words []string
	var bare []float64
	isUnitWord := func(w string) (string, bool) {
		if canon, ok := unitAliases[w]; ok {
			return canon, true
		}
		if canon, ok := units.DefaultAliases[w]; ok {
			return canon, true
		}
		return "", false
	}
	for i := 0; i < len(toks); i++ {
		tk := toks[i]
		next := ""
		if i+1 < len(toks) {
			next = toks[i+1].text
		}
		if tk.text == "do" {
			if _, ok := isUnitWord(next); ok {
				tk = token{text: "do", num: 2, isNum: true}
			}
		}
		if tk.isNum {
			if su, ok := sizeUnits[next]; ok {
				words = append(words, tk.text, su) // part of the product name
				i++
				continue
			}
			if u, ok := isUnitWord(next); ok && sizeUnits[next] == "" {
				qtys = append(qtys, qtyPart{tk.num, u})
				i++
				continue
			}
			bare = append(bare, tk.num)
			words = append(words, tk.text)
			continue
		}
		if fillerWords[tk.text] || tk.text == "do" {
			continue
		}
		if _, ok := isUnitWord(tk.text); ok && sizeUnits[tk.text] == "" && len(qtys) > 0 {
			continue
		}
		words = append(words, tk.text)
	}
	// Bare numbers: try the item query with and without each one; a number
	// that helps the match belongs to the name ("parle g 100"), the rest is
	// the quantity ("tata tea 10").
	query := strings.Join(words, " ")
	cands := matchItems(query, items)
	if len(bare) > 0 && len(qtys) == 0 {
		qn := bare[len(bare)-1]
		without := strings.Join(removeLast(words, strconv.FormatFloat(qn, 'f', -1, 64)), " ")
		alt := matchItems(without, items)
		if len(alt) > 0 && (len(cands) == 0 || alt[0].Score >= cands[0].Score-0.2) {
			cands, query = alt, without
			qtys = append(qtys, qtyPart{qn, ""})
		}
	}
	line.Candidates = cands
	if len(cands) == 0 || !isWordy(query) {
		line.Unclear, line.Why = true, "item not recognised"
		return line
	}
	second := 0.0
	if len(cands) > 1 {
		second = cands[1].Score
	}
	line.Confidence = confidenceOf(cands[0].Score, second)
	var it Item
	for _, x := range items {
		if x.ID == cands[0].ID {
			it = x
		}
	}
	if line.Confidence < minConfidence {
		line.Unclear, line.Why = true, "several items match"
		return line
	}
	line.ItemID, line.SKU, line.ItemName = it.ID, it.SKU, it.Name
	if len(qtys) == 0 {
		line.Unclear, line.Why = true, "quantity missing"
		line.Confidence = math.Min(line.Confidence, 0.5)
		return line
	}
	for _, q := range qtys {
		u := q.unit
		if u == "" {
			u = it.RateUnit
			if u == "" {
				u = it.Ladder.Base
			}
		}
		name := it.Ladder.Resolve(u, nil)
		if name == "" && u == "Dozen" {
			// A dozen is 12 pieces even when the item has no Dozen unit.
			if bu := strings.ToLower(it.Ladder.Base); bu == "pcs" || bu == "nos" {
				line.Quantities = append(line.Quantities, units.Qty{Unit: it.Ladder.Base, Qty: q.n * 12})
				continue
			}
		}
		if name == "" {
			line.Unclear, line.Why = true, "unit "+u+" is not used for "+it.Name
			line.Confidence = math.Min(line.Confidence, 0.5)
			return line
		}
		line.Quantities = append(line.Quantities, units.Qty{Unit: name, Qty: q.n})
	}
	if base, err := it.Ladder.ToBase(line.Quantities); err == nil {
		line.QtyBase = base
	}
	if qtys[0].unit == "" {
		line.Confidence = math.Round(line.Confidence*0.9*100) / 100 // unit assumed
	}
	return line
}

func removeLast(words []string, w string) []string {
	out := append([]string(nil), words...)
	for i := len(out) - 1; i >= 0; i-- {
		if out[i] == w {
			return append(out[:i], out[i+1:]...)
		}
	}
	return out
}

// genericShopWords weigh little when matching customer names.
var genericShopWords = map[string]bool{"stores": true, "store": true, "general": true, "traders": true, "trading": true, "enterprises": true,
	"agency": true, "agencies": true, "kirana": true, "mart": true, "super": true, "market": true, "shop": true, "and": true, "sons": true, "co": true,
	"new": true, "shri": true, "sri": true, "shree": true, "provision": true, "provisions": true, "bhandar": true, "centre": true, "center": true}

// MatchCustomer finds the shop named in a text: the match, or candidates when
// it is ambiguous. ok is false when nothing or several shops match.
func MatchCustomer(text string, customers []Customer) (best Candidate, candidates []Candidate, ok bool) {
	return matchCustomer(text, customers)
}

// matchCustomer finds the shop named in the message, if any. Distinctive
// words ("Sharma") must all appear; generic ones ("General Stores") only add a
// little, so "sharma" alone stays ambiguous between two Sharma shops.
func matchCustomer(text string, customers []Customer) (Candidate, []Candidate, bool) {
	tt := search.Normalize(text)
	present := func(w string) bool {
		for _, t := range tt {
			if len([]rune(t)) >= 3 && search.Score(t, w) >= 1.4 {
				return true
			}
		}
		return false
	}
	var cands []Candidate
	for _, c := range customers {
		best := 0.0
		for _, name := range append([]string{c.Name}, c.Aliases...) {
			var keyTotal, keyHit, genTotal, genHit float64
			for _, w := range search.Normalize(name) {
				if genericShopWords[w] {
					genTotal++
					if present(w) {
						genHit++
					}
					continue
				}
				keyTotal++
				if present(w) {
					keyHit++
				}
			}
			if keyTotal == 0 || keyHit < keyTotal {
				continue
			}
			s := 1.0
			if genTotal > 0 {
				s += 0.25 * genHit / genTotal
			}
			if s > best {
				best = s
			}
		}
		if best > 0 {
			cands = append(cands, Candidate{ID: c.ID, Name: c.Name, Score: math.Round(best*100) / 100})
		}
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].Score > cands[j].Score })
	if len(cands) == 0 {
		return Candidate{}, nil, false
	}
	if len(cands) > 1 && cands[0].Score-cands[1].Score < 0.1 {
		if len(cands) > 3 {
			cands = cands[:3]
		}
		return Candidate{}, cands, false
	}
	return cands[0], nil, true
}

// Parse reads a whole message. When partyID is already known (the rep is at
// the shop), customers can be nil.
func Parse(text string, items []Item, customers []Customer, unitAliases map[string]string) Result {
	res := Result{Lines: []Line{}, Confidence: 1}
	if len(customers) > 0 {
		best, cands, ok := matchCustomer(text, customers)
		switch {
		case ok:
			res.PartyID, res.PartyName, res.PartyConfidence = best.ID, best.Name, best.Score
		case len(cands) > 0:
			res.PartyUnclear, res.PartyCandidates = true, cands
		}
	}
	// Words of the matched (or candidate) customers are not item words.
	custWords := map[string]bool{}
	names := []string{res.PartyName}
	for _, c := range res.PartyCandidates {
		names = append(names, c.Name)
	}
	for _, n := range names {
		for _, w := range search.Normalize(n) {
			custWords[w] = true
		}
	}
	for _, w := range search.Normalize(text) {
		for _, n := range names {
			for _, cw := range search.Normalize(n) {
				if len([]rune(w)) >= 3 && search.Score(w, cw) >= 1.4 {
					custWords[w] = true
				}
			}
		}
	}
	for _, seg := range splitSegments(text) {
		// Drop the customer's name from the segment so it is not read as an item.
		var kept []string
		for _, w := range strings.Fields(seg) {
			lw := strings.Trim(w, ".:!?")
			if !custWords[lw] {
				kept = append(kept, w)
			}
		}
		seg = strings.Join(kept, " ")
		if strings.TrimSpace(seg) == "" {
			continue
		}
		l := parseSegment(seg, items, unitAliases)
		if l.Unclear && len(l.Candidates) == 0 && l.Why == "item not recognised" && !hasNumber(seg) {
			continue // chit-chat such as "namaste bhai"
		}
		res.Lines = append(res.Lines, l)
		if l.Confidence < res.Confidence {
			res.Confidence = l.Confidence
		}
	}
	if len(res.Lines) == 0 {
		res.Confidence = 0
	}
	return res
}

func hasNumber(s string) bool {
	for _, t := range tokenize(s) {
		if t.isNum {
			return true
		}
	}
	return false
}

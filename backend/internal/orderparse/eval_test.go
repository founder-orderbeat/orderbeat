package orderparse

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/orderbeat/backend-api/backend/internal/units"
)

func testCatalogue() []Item {
	pcs := units.New("Pcs", units.Unit{Name: "Box", Factor: 12}, units.Unit{Name: "Case", Factor: 144})
	bag := units.New("Bag")
	mk := func(sku, name string, aliases ...string) Item {
		return Item{ID: sku, SKU: sku, Name: name, Aliases: aliases, Ladder: pcs, RateUnit: "Box"}
	}
	items := []Item{
		mk("TT500", "Tata Tea Premium 500g", "TT500"),
		mk("TT1K", "Tata Tea Premium 1kg"),
		mk("RL500", "Red Label Tea 500g", "redlabel"),
		mk("TAJ250", "Taj Mahal Tea 250g"),
		mk("PG100", "Parle-G Biscuit 100g", "parle g"),
		mk("PG800", "Parle-G Biscuit 800g"),
		mk("GD100", "Good Day Cashew 100g"),
		mk("MG250", "Marie Gold 250g"),
		mk("MAG70", "Maggi Noodles 70g"),
		mk("MAG280", "Maggi Masala Noodles 280g"),
		mk("FSO1L", "Fortune Sunflower Oil 1L"),
		mk("FMO1L", "Fortune Mustard Oil 1L"),
		mk("SAF1L", "Saffola Gold Oil 1L"),
		mk("TS1K", "Tata Salt 1kg"),
		mk("SE1K", "Surf Excel Easy Wash 1kg"),
		mk("RIN250", "Rin Bar 250g"),
		mk("LUX100", "Lux Soap 100g"),
		mk("DET75", "Dettol Soap 75g"),
		mk("COL200", "Colgate Strong Teeth 200g"),
		mk("CP6", "Clinic Plus Shampoo Sachet 6ml"),
		mk("AB100", "Amul Butter 100g"),
		mk("BRU200", "Bru Coffee 200g"),
		mk("NES50", "Nescafe Classic 50g"),
		{ID: "AA5", SKU: "AA5", Name: "Aashirvaad Atta 5kg", Ladder: bag, RateUnit: "Bag"},
		{ID: "AA10", SKU: "AA10", Name: "Aashirvaad Atta 10kg", Ladder: bag, RateUnit: "Bag"},
	}
	return items
}

func testCustomers() []Customer {
	return []Customer{
		{ID: "P-SHARMA", Name: "Sharma General Stores"},
		{ID: "P-SHARMA-T", Name: "Sharma Traders"},
		{ID: "P-LAKSHMI", Name: "Lakshmi Super Market"},
		{ID: "P-GUPTA", Name: "Gupta Kirana"},
		{ID: "P-PATEL", Name: "Patel Provision"},
		{ID: "P-BALAJI", Name: "New Balaji Stores"},
	}
}

type evalCase struct {
	Text    string          `json:"text"`
	Party   string          `json:"party"`
	Lines   [][]json.Number `json:"-"`
	RawLines [][]any        `json:"lines"`
	Unclear bool            `json:"unclear"`
}

// TestEvalSet measures the parser on testdata/messages.json. Hard rule: a line
// the parser is confident about must never be wrong (wrong item or quantity).
// The pass rate is reported so changes can be compared; it must not drop
// below the floor set here.
func TestEvalSet(t *testing.T) {
	raw, err := os.ReadFile("testdata/messages.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []evalCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	items, customers := testCatalogue(), testCustomers()
	pass, confidentWrong := 0, 0
	for _, c := range cases {
		res := Parse(c.Text, items, customers, nil)
		want := map[string]float64{}
		for _, l := range c.RawLines {
			want[l[0].(string)] = l[1].(float64)
		}
		anyUnclear := res.PartyUnclear
		exact := len(res.Lines) == len(want)
		for _, l := range res.Lines {
			if l.Unclear {
				anyUnclear = true
				exact = false
				continue
			}
			q, ok := want[l.SKU]
			if !ok || q != l.QtyBase {
				exact = false
				confidentWrong++
				t.Errorf("CONFIDENT BUT WRONG: %q -> %s %.4g (conf %.2f), want %v", c.Text, l.SKU, l.QtyBase, l.Confidence, want)
			}
		}
		if c.Party != "" && res.PartyID != c.Party {
			exact = false
			if res.PartyID != "" {
				confidentWrong++
				t.Errorf("CONFIDENT BUT WRONG customer: %q -> %s, want %s", c.Text, res.PartyID, c.Party)
			}
		}
		if c.Party == "" && res.PartyID != "" && !c.Unclear {
			exact = false
		}
		ok := exact || (c.Unclear && anyUnclear)
		if ok {
			pass++
		} else {
			t.Logf("miss: %q -> %s", c.Text, summary(res))
		}
	}
	rate := float64(pass) / float64(len(cases))
	t.Logf("order parser: %d/%d messages right (%.0f%%), %d confident-but-wrong lines", pass, len(cases), rate*100, confidentWrong)
	if confidentWrong > 0 {
		t.Fatalf("%d confident-but-wrong lines: the parser must ask instead of guessing", confidentWrong)
	}
	if rate < 0.90 {
		t.Fatalf("accuracy %.0f%% below the 90%% floor", rate*100)
	}
}

func summary(r Result) string {
	s := ""
	if r.PartyID != "" {
		s += "party=" + r.PartyID + " "
	}
	if r.PartyUnclear {
		s += "party=? "
	}
	for _, l := range r.Lines {
		if l.Unclear {
			s += fmt.Sprintf("[? %s: %s %v] ", l.Text, l.Why, l.Candidates)
		} else {
			s += fmt.Sprintf("[%s %.4g %.2f] ", l.SKU, l.QtyBase, l.Confidence)
		}
	}
	return s
}

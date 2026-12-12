package units

import (
	"math"
	"strings"
	"testing"

	"github.com/orderbeat/backend-api/backend/internal/money"
)

func TestLegacyLadderMatchesOldBehaviour(t *testing.T) {
	l := Legacy(12)
	base, err := l.ToBase([]Qty{{Unit: "Box", Qty: 2}, {Unit: "Pcs", Qty: 5}})
	if err != nil || base != 29 {
		t.Fatalf("2 Box + 5 Pcs = %v (%v), want 29", base, err)
	}
	if got := l.Format(29); got != "2 Box 5 Pcs" {
		t.Fatalf("format = %q", got)
	}
	// ₹1,416 per box: 2 boxes + 5 pieces = 2832 + 590 = 3422
	p, err := l.LinePrice(money.FromRupees(1416), "Box", 29)
	if err != nil || p != money.FromRupees(3422) {
		t.Fatalf("price = %s (%v)", p, err)
	}
}

func TestCompoundAndNestedTallyUnits(t *testing.T) {
	masters := map[string]TallyUnit{
		"case of 12 box": {Name: "Case of 12 Box", First: "Case", Second: "Box of 10 Pcs", Conversion: 12},
		"box of 10 pcs":  {Name: "Box of 10 Pcs", First: "Box", Second: "Pcs", Conversion: 10},
		"pcs":            {Name: "Pcs", IsSimple: true},
	}
	l := FromTally(TallyItemUnits{BaseUnits: "Case of 12 Box"}, masters)
	if l.Base != "Pcs" || len(l.Units) != 3 {
		t.Fatalf("ladder = %+v", l)
	}
	if c, _ := l.Find("case"); c.Factor != 120 {
		t.Fatalf("Case factor = %v, want 120", c.Factor)
	}
	base, _ := l.ToBase([]Qty{{Unit: "Case", Qty: 2}, {Unit: "Box", Qty: 3}, {Unit: "Pcs", Qty: 4}})
	if base != 274 || l.Format(base) != "2 Case 3 Box 4 Pcs" {
		t.Fatalf("base=%v format=%q", base, l.Format(base))
	}
	// Tally quantity is expressed in the compound's first unit.
	if got := l.TallyQty(270, "Case of 12 Box", masters); got != "2.25 Case" {
		t.Fatalf("tally qty = %q", got)
	}
	if got := TallyRateUnit("Case of 12 Box", masters, "Box"); got != "Case" {
		t.Fatalf("rate unit = %q", got)
	}
}

func TestAlternateUnit(t *testing.T) {
	// Base Pcs, alternate Box where 1 Box = 24 Pcs: Tally keeps "24 Pcs = 1 Box".
	l := FromTally(TallyItemUnits{BaseUnits: "Pcs", AltUnits: "Box", Denominator: 24, Conversion: 1}, nil)
	if b, _ := l.Find("Box"); b.Factor != 24 {
		t.Fatalf("Box factor = %v", b.Factor)
	}
	if got := l.TallyQty(48, "Pcs", nil); got != "48 Pcs" {
		t.Fatalf("tally qty = %q", got)
	}
	// Weight: base Kg, alternate Bag where 1 Bag = 25 Kg; half bag allowed.
	w := FromTally(TallyItemUnits{BaseUnits: "Kg", AltUnits: "Bag", Denominator: 25, Conversion: 1}, nil)
	base, _ := w.ToBase([]Qty{{Unit: "Bag", Qty: 1.5}})
	if base != 37.5 || w.Format(base) != "1 Bag 12.5 Kg" {
		t.Fatalf("weight base=%v format=%q", base, w.Format(base))
	}
	// As a real TallyPrime keeps them: Box of 12 pkt is 12 = 1; a quintal of
	// 200 pkt is 1 = 0.005.
	for _, c := range []struct {
		alt       string
		den, conv float64
		want      float64
	}{{"Box", 12, 1, 12}, {"qtl", 1, 0.005, 200}} {
		r := FromTally(TallyItemUnits{BaseUnits: "pkt", AltUnits: c.alt, Denominator: c.den, Conversion: c.conv}, nil)
		if u, _ := r.Find(c.alt); math.Abs(u.Factor-c.want) > 1e-9 {
			t.Errorf("%s: %v pkt, want %v", c.alt, u.Factor, c.want)
		}
	}
}

func TestRoundToPackAndErrors(t *testing.T) {
	l := New("Pcs", Unit{Name: "Box", Factor: 12}, Unit{Name: "Case", Factor: 144})
	if got := l.RoundToPack(140, "Case"); got != 144 {
		t.Fatalf("140 pcs -> %v, want 144", got)
	}
	if got := l.RoundToPack(5, "Box"); got != 12 {
		t.Fatalf("a positive quantity rounds to at least one pack, got %v", got)
	}
	if _, err := l.ToBase([]Qty{{Unit: "Tray", Qty: 1}}); err == nil {
		t.Fatal("unknown unit must error")
	}
	if _, err := l.ToBase([]Qty{{Unit: "Box", Qty: -1}}); err == nil {
		t.Fatal("negative quantity must error")
	}
}

func TestResolveAliases(t *testing.T) {
	l := New("Pcs", Unit{Name: "Box", Factor: 12}, Unit{Name: "Case", Factor: 144})
	cases := map[string]string{"peti": "Case", "Dabba": "Box", "pc": "Pcs", "carton": "Case", "tray": ""}
	for word, want := range cases {
		if got := l.Resolve(word, nil); got != want {
			t.Errorf("Resolve(%q) = %q, want %q", word, got, want)
		}
	}
	if got := l.Resolve("strip", map[string]string{"strip": "Box"}); got != "Box" {
		t.Fatalf("company alias = %q", got)
	}
}

func TestParseQtyText(t *testing.T) {
	l := New("Pcs", Unit{Name: "Box", Factor: 12}, Unit{Name: "Case", Factor: 144})
	cases := map[string]float64{"12 Box": 144, " 2.5 Case": 360, "2 Case 3 Box": 324, "1,200 Pcs": 1200, "7": 7, "3 Nos": 3, "-2 Box": 24}
	for in, want := range cases {
		if got := l.ParseQtyText(in); got != want {
			t.Errorf("ParseQtyText(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestCompoundChain(t *testing.T) {
	l := New("Pcs", Unit{Name: "Box", Factor: 12}, Unit{Name: "Case", Factor: 144})
	chain, top := l.CompoundChain(nil)
	if len(chain) != 2 || chain[0].Name != "Box of 12 Pcs" || chain[1].Name != "Case of 12 Box of 12 Pcs" || top != chain[1].Name ||
		chain[1].Second != "Box of 12 Pcs" || chain[1].Conversion != 12 {
		t.Fatalf("chain: %+v top %q", chain, top)
	}
	// Tally already has the inner unit under its own name: reuse it.
	masters := map[string]TallyUnit{"box of 12 nos": {Name: "Box of 12 Nos", First: "Box", Second: "Pcs", Conversion: 12}}
	chain, top = l.CompoundChain(masters)
	if chain[0].Name != "Box of 12 Nos" || chain[1].Second != "Box of 12 Nos" || top != "Case of 12 Box of 12 Nos" {
		t.Fatalf("reuse: %+v top %q", chain, top)
	}
	// The chain reads back into the same ladder, and Tally quantities are in Cases.
	m := map[string]TallyUnit{}
	for _, c := range chain {
		m[strings.ToLower(c.Name)] = c
	}
	back := FromTally(TallyItemUnits{BaseUnits: top}, m)
	if len(back.Units) != 3 || back.Units[0].Factor != 144 {
		t.Fatalf("round trip: %+v", back)
	}
	if got := back.TallyQty(162, top, m); got != "1.125 Case" {
		t.Fatalf("tally qty %q", got)
	}
	if c, _ := New("Pcs", Unit{Name: "Box", Factor: 12}).CompoundChain(nil); c != nil {
		t.Fatal("two units need no compound")
	}
}

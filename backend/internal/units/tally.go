package units

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Tally describes units in two places:
//   - Unit masters. A simple unit is just a name ("Pcs"). A compound unit such as
//     "Case of 12 Box" has a first unit (Case), a second unit (Box) and a
//     conversion: 1 Case = 12 Box. Units can nest ("Box of 10 Pcs").
//   - Stock items: BASEUNITS (simple or compound unit name) and optionally an
//     alternate unit, "Where DENOMINATOR <base> = CONVERSION <alternate>".
//     Checked on a real TallyPrime: an item in pkt with a Box of 12 has
//     DENOMINATOR 12, CONVERSION 1.
//
// NOTE: compound units are not yet confirmed against a real Tally company.

// TallyUnit is one Unit master as exported by Tally.
type TallyUnit struct {
	Name       string  `json:"name"`
	IsSimple   bool    `json:"is_simple"`
	First      string  `json:"first"`      // compound: BASEUNITS of the unit master
	Second     string  `json:"second"`     // compound: ADDITIONALUNITS of the unit master
	Conversion float64 `json:"conversion"` // compound: 1 First = Conversion Second
}

// TallyItemUnits is the unit part of a Tally stock item.
type TallyItemUnits struct {
	BaseUnits   string  `json:"base_units"`
	AltUnits    string  `json:"alt_units"`
	Denominator float64 `json:"denominator"` // base quantity
	Conversion  float64 `json:"conversion"`  // alternate quantity
}

// expand turns a (possibly compound) unit name into a list of simple units with
// their size in the innermost unit, largest first.
func expand(name string, masters map[string]TallyUnit, depth int) ([]Unit, string) {
	name = strings.TrimSpace(name)
	m, ok := masters[strings.ToLower(name)]
	if !ok || m.IsSimple || m.Second == "" || m.Conversion <= 0 || depth > 5 {
		return []Unit{{Name: name, Factor: 1}}, name
	}
	inner, base := expand(m.Second, masters, depth+1)
	out := make([]Unit, 0, len(inner)+1)
	out = append(out, Unit{Name: strings.TrimSpace(m.First), Factor: m.Conversion * inner[0].Factor})
	out = append(out, inner...)
	return out, base
}

// FromTally builds an item's ladder from its Tally unit fields and the company's
// unit masters (keyed by lower-case name).
func FromTally(item TallyItemUnits, masters map[string]TallyUnit) Ladder {
	if strings.TrimSpace(item.BaseUnits) == "" {
		return Legacy(12)
	}
	chain, base := expand(item.BaseUnits, masters, 0)
	others := []Unit{}
	for _, u := range chain {
		if !strings.EqualFold(u.Name, base) {
			others = append(others, u)
		}
	}
	alt := strings.TrimSpace(item.AltUnits)
	if alt != "" && item.Conversion > 0 {
		den := item.Denominator
		if den <= 0 {
			den = 1
		}
		// "Where den <base units> = conv <alt>": one alt holds den/conv of the item's
		// base unit, which may itself be compound (its top unit's factor applies).
		topFactor := chain[0].Factor
		altChain, _ := expand(alt, masters, 0)
		perAlt := den / item.Conversion * topFactor
		others = append(others, Unit{Name: altChain[0].Name, Factor: perAlt})
		// a compound alternate unit also brings its inner units
		for _, u := range altChain[1:] {
			others = append(others, Unit{Name: u.Name, Factor: perAlt / altChain[0].Factor * u.Factor})
		}
	}
	return New(base, others...)
}

// TallyQty formats a base quantity the way Tally expects it for this item: in the
// item's BASEUNITS. For a compound base unit the quantity is given in its first
// (largest) unit with decimals, e.g. "2.5 Case" for 2 Case 6 Box.
func (l Ladder) TallyQty(base float64, tallyBaseUnits string, masters map[string]TallyUnit) string {
	name := strings.TrimSpace(tallyBaseUnits)
	if name == "" {
		name = l.Base
	}
	chain, _ := expand(name, masters, 0)
	top := chain[0]
	if u, ok := l.Find(top.Name); ok {
		top = u
	}
	return fmt.Sprintf("%s %s", trimNum(base/top.Factor), top.Name)
}

// TallyRateUnit is the unit Tally rates are quoted in for this item (its top
// base unit), so RATE reads e.g. "1416.00/Box".
func TallyRateUnit(tallyBaseUnits string, masters map[string]TallyUnit, fallback string) string {
	name := strings.TrimSpace(tallyBaseUnits)
	if name == "" {
		return fallback
	}
	chain, _ := expand(name, masters, 0)
	return chain[0].Name
}

// ParseQtyText turns Tally quantity text ("12 Box", "2.5 Case", "2 Case 3 Box",
// "1,200 Pcs") into base units. A number without a known unit counts as base units.
func (l Ladder) ParseQtyText(text string) float64 {
	fields := strings.Fields(strings.ReplaceAll(text, ",", ""))
	total := 0.0
	for i := 0; i < len(fields); i++ {
		n, err := strconv.ParseFloat(fields[i], 64)
		if err != nil {
			continue
		}
		factor := 1.0
		if i+1 < len(fields) {
			if _, numErr := strconv.ParseFloat(fields[i+1], 64); numErr != nil {
				if u, ok := l.Find(fields[i+1]); ok {
					factor = u.Factor
				}
				i++
			}
		}
		total += n * factor
	}
	return round4(math.Abs(total))
}

// CompoundChain describes a ladder of three or more units as Tally compound
// units, innermost first, e.g. for Pcs < Box(12) < Case(144):
//
//	Box of 12 Pcs            (first Box, second Pcs, conversion 12)
//	Case of 12 Box of 12 Pcs (first Case, second "Box of 12 Pcs", conversion 12)
//
// and returns the outermost name, which becomes the item's BASEUNITS. A
// compound master that already exists with the same parts (masters, keyed by
// lower-case name) is reused under its own name instead of being duplicated.
// Ladders of one or two units return no chain.
func (l Ladder) CompoundChain(masters map[string]TallyUnit) ([]TallyUnit, string) {
	if len(l.Units) < 3 {
		return nil, ""
	}
	// l.Units is largest first; build from the smallest up.
	inner := l.Units[len(l.Units)-1].Name
	innerFactor := l.Units[len(l.Units)-1].Factor
	var chain []TallyUnit
	for i := len(l.Units) - 2; i >= 0; i-- {
		u := l.Units[i]
		conv := round4(u.Factor / innerFactor)
		cu := TallyUnit{Name: fmt.Sprintf("%s of %s %s", u.Name, trimNum(conv), inner), First: u.Name, Second: inner, Conversion: conv}
		for _, m := range masters {
			if !m.IsSimple && strings.EqualFold(m.First, cu.First) && strings.EqualFold(m.Second, cu.Second) && round4(m.Conversion) == conv {
				cu.Name = m.Name
				break
			}
		}
		chain = append(chain, cu)
		inner, innerFactor = cu.Name, u.Factor
	}
	return chain, inner
}

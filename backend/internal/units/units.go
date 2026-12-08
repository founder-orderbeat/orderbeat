// Package units models how an item can be counted and sold: a ladder of units
// (e.g. Pcs -> Box -> Case) where every unit's Factor is its size in the base
// (smallest) unit. All quantities are stored and compared in base units; units
// only matter for input, display, pricing and the quantity text sent to Tally.
package units

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/orderbeat/backend-api/backend/internal/money"
)

// Unit is one way of counting an item. Factor = how many base units it holds.
type Unit struct {
	Name   string  `json:"name"`
	Factor float64 `json:"factor"`
}

// Ladder is an item's units, largest first. The base unit has Factor 1.
type Ladder struct {
	Base  string `json:"base"`
	Units []Unit `json:"units"`
}

// Qty is an amount in one unit, as a rep enters it ("2 Case").
type Qty struct {
	Unit string  `json:"unit"`
	Qty  float64 `json:"qty"`
}

var ErrUnknownUnit = errors.New("unknown unit for this item")

const eps = 1e-6

// round4 keeps quantities at Tally's precision and hides float noise.
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }

// New builds a ladder from a base unit and any larger units. Duplicate names and
// non-positive factors are dropped; units are sorted largest first.
func New(base string, others ...Unit) Ladder {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "Pcs"
	}
	seen := map[string]bool{strings.ToLower(base): true}
	units := []Unit{{Name: base, Factor: 1}}
	for _, u := range others {
		n := strings.TrimSpace(u.Name)
		if n == "" || u.Factor <= 0 || seen[strings.ToLower(n)] {
			continue
		}
		seen[strings.ToLower(n)] = true
		units = append(units, Unit{Name: n, Factor: u.Factor})
	}
	sort.SliceStable(units, func(i, j int) bool { return units[i].Factor > units[j].Factor })
	return Ladder{Base: base, Units: units}
}

// Legacy reproduces OrderBeat's original model: pieces, and boxes of boxQty pieces.
func Legacy(boxQty int) Ladder {
	if boxQty <= 0 {
		boxQty = 12
	}
	if boxQty == 1 {
		return New("Box")
	}
	return New("Pcs", Unit{Name: "Box", Factor: float64(boxQty)})
}

// Find returns a unit by name, ignoring case.
func (l Ladder) Find(name string) (Unit, bool) {
	n := strings.TrimSpace(name)
	for _, u := range l.Units {
		if strings.EqualFold(u.Name, n) {
			return u, true
		}
	}
	return Unit{}, false
}

// ToBase converts mixed quantities ("2 Case + 3 Box") to base units.
func (l Ladder) ToBase(qs []Qty) (float64, error) {
	total := 0.0
	for _, q := range qs {
		if q.Qty == 0 {
			continue
		}
		if q.Qty < 0 {
			return 0, fmt.Errorf("quantity for %s cannot be negative", q.Unit)
		}
		u, ok := l.Find(q.Unit)
		if !ok {
			return 0, fmt.Errorf("%w: %q", ErrUnknownUnit, q.Unit)
		}
		total += q.Qty * u.Factor
	}
	return round4(total), nil
}

// Breakdown splits a base quantity into the friendliest mix, largest units first
// (e.g. 150 Pcs -> 1 Case, 0 Box, 6 Pcs). Whole counts are used for every unit
// except the base, which takes any remainder.
func (l Ladder) Breakdown(base float64) []Qty {
	out := []Qty{}
	rest := round4(base)
	for i, u := range l.Units {
		if i == len(l.Units)-1 || u.Factor == 1 {
			if rest > eps {
				out = append(out, Qty{Unit: u.Name, Qty: round4(rest / u.Factor)})
			}
			break
		}
		n := math.Floor(rest/u.Factor + eps)
		if n >= 1 {
			out = append(out, Qty{Unit: u.Name, Qty: n})
			rest = round4(rest - n*u.Factor)
		}
	}
	return out
}

// Format renders a base quantity for people, e.g. "2 Case 6 Box".
func (l Ladder) Format(base float64) string {
	parts := l.Breakdown(base)
	if len(parts) == 0 {
		return "0 " + l.Base
	}
	s := make([]string, len(parts))
	for i, p := range parts {
		s[i] = trimNum(p.Qty) + " " + p.Unit
	}
	return strings.Join(s, " ")
}

// RoundToPack rounds a base quantity to whole packs of the given unit (at least
// one pack when the quantity is positive). Used for suggested quantities.
func (l Ladder) RoundToPack(base float64, pack string) float64 {
	u, ok := l.Find(pack)
	if !ok || base <= 0 {
		return round4(math.Max(base, 0))
	}
	packs := math.Round(base / u.Factor)
	if packs < 1 {
		packs = 1
	}
	return round4(packs * u.Factor)
}

// LinePrice prices a base quantity at a rate quoted per rateUnit, in paise.
func (l Ladder) LinePrice(rate money.Paise, rateUnit string, base float64) (money.Paise, error) {
	u, ok := l.Find(rateUnit)
	if !ok {
		return 0, fmt.Errorf("%w: rate unit %q", ErrUnknownUnit, rateUnit)
	}
	return money.Paise(math.Round(float64(rate) * base / u.Factor)), nil
}

func trimNum(v float64) string {
	return strconv.FormatFloat(round4(v), 'f', -1, 64)
}

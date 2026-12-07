// Package money does currency arithmetic in integer paise (1 rupee = 100 paise),
// so totals and GST splits never drift by a paisa the way float64 sums can.
// Convert from rupees once at the edge (database or API), compute in Paise, and
// convert back with Rupees() or String() only for output.
package money

import (
	"fmt"
	"math"
)

// Paise is an amount in Indian paise.
type Paise int64

// FromRupees converts a rupee amount (e.g. a NUMERIC(14,2) read as float64) to paise,
// rounding to the nearest paisa.
func FromRupees(r float64) Paise { return Paise(math.Round(r * 100)) }

// Rupees returns the amount in rupees for JSON output and database parameters.
func (p Paise) Rupees() float64 { return float64(p) / 100 }

// String formats the amount as "1234.50" (no currency symbol).
func (p Paise) String() string {
	sign := ""
	v := int64(p)
	if v < 0 {
		sign, v = "-", -v
	}
	return fmt.Sprintf("%s%d.%02d", sign, v/100, v%100)
}

// divRound divides with rounding half away from zero (the convention for tax amounts).
func divRound(n, d int64) int64 {
	if d == 0 {
		return 0
	}
	if (n < 0) != (d < 0) {
		return -((abs(n) + abs(d)/2) / abs(d))
	}
	return (abs(n) + abs(d)/2) / abs(d)
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// Percent returns pct% of p, rounded to the nearest paisa. pct may have up to two
// decimals (e.g. 0.25 or 18).
func (p Paise) Percent(pct float64) Paise {
	basisPoints := int64(math.Round(pct * 100))
	return Paise(divRound(int64(p)*basisPoints, 10000))
}

// LineAmount prices whole boxes plus loose pieces at a per-box rate.
func LineAmount(perBox Paise, boxes, loosePcs, piecesPerBox int) Paise {
	total := int64(perBox) * int64(boxes)
	if loosePcs != 0 && piecesPerBox > 0 {
		total += divRound(int64(perBox)*int64(loosePcs), int64(piecesPerBox))
	}
	return Paise(total)
}

// SplitHalf splits an amount into two parts that always add back to the whole
// (CGST gets the rounded half, SGST the remainder).
func (p Paise) SplitHalf() (Paise, Paise) {
	half := Paise(divRound(int64(p), 2))
	return half, p - half
}

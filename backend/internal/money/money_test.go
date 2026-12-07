package money

import "testing"

func TestPercentAndSplitNeverDrift(t *testing.T) {
	// 18% of ₹12,000 = ₹2,160; split 1,080 + 1,080
	tax := FromRupees(12000).Percent(18)
	if tax != 216000 {
		t.Fatalf("tax = %d", tax)
	}
	c, s := Paise(101).SplitHalf() // odd paise: parts must add back exactly
	if c+s != 101 || c != 51 || s != 50 {
		t.Fatalf("split = %d + %d", c, s)
	}
	// Summing many float rupees drifts; summing paise does not.
	var total Paise
	for i := 0; i < 1000; i++ {
		total += FromRupees(0.1)
	}
	if total != 10000 || total.String() != "100.00" {
		t.Fatalf("total = %s", total)
	}
}

func TestLineAmountLoosePieces(t *testing.T) {
	// ₹1,416 per box of 12; 2 boxes + 5 loose = 2832 + 590 = ₹3,422
	if got := LineAmount(FromRupees(1416), 2, 5, 12); got != FromRupees(3422) {
		t.Fatalf("line = %s", got)
	}
	if got := Paise(-150).String(); got != "-1.50" {
		t.Fatalf("negative format = %s", got)
	}
	// Amounts arrive from NUMERIC(14,2) columns, so at most two decimals.
	if FromRupees(14.16) != 1416 || FromRupees(0.29) != 29 || FromRupees(1234567.89) != 123456789 {
		t.Fatal("rupee to paise conversion")
	}
	// Half-paise tax rounds away from zero: 18% of ₹0.25 = 4.5 paise -> 5.
	if got := FromRupees(0.25).Percent(18); got != 5 {
		t.Fatalf("half-paise rounding = %d", got)
	}
}

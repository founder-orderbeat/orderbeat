package units

import "testing"

// Items never imported with Tally units keep sending quantities in Box, now with
// loose pieces as a fraction instead of being dropped.
func TestLegacyTallyQtyIncludesLoosePieces(t *testing.T) {
	l := Legacy(12)
	if got := l.TallyQty(18, "Box", nil); got != "1.5 Box" {
		t.Fatalf("got %q", got)
	}
	if got := TallyRateUnit("Box", nil, "Box"); got != "Box" {
		t.Fatalf("rate unit %q", got)
	}
}

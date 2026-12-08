package plan

import (
	"strings"
	"testing"
	"time"

	"github.com/orderbeat/backend-api/backend/internal/units"
)

func d(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }

func testItems() map[string]Item {
	l := units.New("Pcs", units.Unit{Name: "Box", Factor: 12})
	return map[string]Item{
		"tea":  {ID: "tea", Name: "Tea", Ladder: l, SaleUnit: "Box", RateUnit: "Box", InStock: true},
		"oil":  {ID: "oil", Name: "Oil", Ladder: l, SaleUnit: "Pcs", RateUnit: "Box", InStock: false},
		"soap": {ID: "soap", Name: "Soap", Ladder: l, SaleUnit: "Box", RateUnit: "Box", InStock: true},
	}
}

func TestStatsAndCart(t *testing.T) {
	today := d("2026-12-08")
	hist := []HistoryLine{
		{d("2026-11-10"), "tea", 96}, {d("2026-11-10"), "oil", 30},
		{d("2026-11-17"), "tea", 120}, {d("2026-11-17"), "soap", 12},
		{d("2026-11-24"), "tea", 96}, {d("2026-11-24"), "oil", 24},
		{d("2026-12-01"), "tea", 108},
	}
	st := Stats(hist, today)
	if st.Orders != 4 || st.CycleDays != 7 || st.DaysSince != 7 || st.DueInDays != 0 {
		t.Fatalf("stats: %+v", st)
	}
	if strings.Join(st.RegularItems, ",") != "oil,tea" || strings.Join(st.MissedRegular, ",") != "oil" {
		t.Fatalf("regulars: %+v", st)
	}
	cart := SuggestCart(hist, testItems(), Adjustments{}, today)
	if len(cart) != 2 || cart[0].ItemID != "tea" || cart[1].InStock {
		t.Fatalf("cart order (in stock first): %+v", cart)
	}
	// tea median of 108,96,120,96 = 102 Pcs -> rounded down to 8 Box (96).
	if cart[0].QtyBase != 96 || !strings.Contains(cart[0].Reason, "usual 8 Box 6 Pcs") || !strings.Contains(cart[0].Reason, "7 days ago") {
		t.Fatalf("tea line: %+v", cart[0])
	}
	// oil sells by the piece: median(24,30)=27 Pcs.
	if cart[1].QtyBase != 27 {
		t.Fatalf("oil line: %+v", cart[1])
	}
}

func TestAdjustmentsLowerSuggestion(t *testing.T) {
	today := d("2026-12-08")
	hist := []HistoryLine{{d("2026-11-17"), "tea", 120}, {d("2026-11-24"), "tea", 120}, {d("2026-12-01"), "tea", 120}}
	cart := SuggestCart(hist, testItems(), Adjustments{PendingBase: map[string]float64{"tea": 48}, ReturnedBase: map[string]float64{"tea": 24}}, today)
	if len(cart) != 1 || cart[0].QtyBase != 48 || !strings.Contains(cart[0].Reason, "still to be delivered") || !strings.Contains(cart[0].Reason, "returned unsold") {
		t.Fatalf("adjusted: %+v", cart)
	}
	gone := SuggestCart(hist, testItems(), Adjustments{PendingBase: map[string]float64{"tea": 200}}, today)
	if len(gone) != 0 {
		t.Fatalf("fully pending item should not be suggested: %+v", gone)
	}
}

func TestNoHistoryAndOneOrder(t *testing.T) {
	today := d("2026-12-08")
	if st := Stats(nil, today); st.Orders != 0 || st.CycleDays != 0 {
		t.Fatalf("empty: %+v", st)
	}
	one := []HistoryLine{{d("2026-12-01"), "tea", 24}}
	if c := SuggestCart(one, testItems(), Adjustments{}, today); len(c) != 0 {
		t.Fatal("one order is not a pattern")
	}
	old := []HistoryLine{{d("2025-01-01"), "tea", 24}, {d("2025-02-01"), "tea", 24}}
	if st := Stats(old, today); st.Orders != 0 {
		t.Fatal("orders older than the lookback are ignored")
	}
}

func TestNearbyAndSchemes(t *testing.T) {
	items := testItems()
	lines := SuggestNearby([]NearbyItem{
		{ItemID: "soap", Shops: 9, MedianQty: 30, AreaName: "Indiranagar"},
		{ItemID: "tea", Shops: 4, MedianQty: 24, AreaName: "Indiranagar", SameType: true},
		{ItemID: "oil", Shops: 1, MedianQty: 6, AreaName: "Indiranagar"},
	}, items, 5)
	if len(lines) != 2 || lines[0].ItemID != "tea" || !strings.Contains(lines[0].Reason, "similar shops") || lines[1].QtyBase != 24 {
		t.Fatalf("nearby: %+v", lines)
	}
	hints := SchemeHints([]Line{{ItemID: "tea", QtyBase: 96}}, items, []Slab{{ItemID: "tea", Code: "B10G1", MinBoxes: 10, FreeBoxes: 1}, {ItemID: "tea", Code: "B20G3", MinBoxes: 20, FreeBoxes: 3}})
	if len(hints) != 1 || !strings.Contains(hints[0].Text, "Add 2 Box of Tea for 1 Box free") {
		t.Fatalf("hints: %+v", hints)
	}
}

func TestFestivalScaling(t *testing.T) {
	items := testItems()
	lines := []Line{{ItemID: "tea", QtyBase: 96, Source: "USUAL", Reason: "usual 8 Box"}, {ItemID: "soap", QtyBase: 12, Source: "NEARBY"}}
	got := ScaleForFestival(lines, items, "Diwali", 1.4)
	if got[0].QtyBase != 132 || !strings.Contains(got[0].Reason, "Diwali: last year +40%") || got[1].QtyBase != 12 {
		t.Fatalf("scaled: %+v", got)
	}
	if same := ScaleForFestival(lines, items, "Diwali", 1.02); same[0].QtyBase != 96 {
		t.Fatal("tiny uplift ignored")
	}
}

package httpapi

import (
	"testing"
	"time"
)

func TestCheckVisits(t *testing.T) {
	base := time.Date(2026, 12, 8, 5, 0, 0, 0, time.UTC) // 10:30 IST
	pts := []visitPoint{
		{UserID: "u", Name: "Ravi", PartyID: "a", Party: "A", Lat: 12.97, Lng: 77.64, At: base, Passed: true},
		{UserID: "u", Name: "Ravi", PartyID: "b", Party: "B", Lat: 12.97, Lng: 77.64, At: base.Add(5 * time.Minute), Passed: true},
		{UserID: "u", Name: "Ravi", PartyID: "c", Party: "C", Lat: 12.97, Lng: 77.64, At: base.Add(9 * time.Minute), Passed: true},
		{UserID: "u", Name: "Ravi", PartyID: "d", Party: "D", Lat: 13.10, Lng: 77.64, At: base.Add(15 * time.Minute), Passed: false},
	}
	kinds := map[string]int{}
	for _, f := range checkVisits(pts) {
		kinds[f.Kind]++
	}
	if kinds["SAME_SPOT"] != 1 || kinds["IMPOSSIBLE_SPEED"] != 1 || kinds["OUTSIDE_SHOP"] != 1 {
		t.Fatalf("flags: %v", kinds)
	}
	evening := time.Date(2026, 12, 8, 13, 30, 0, 0, time.UTC) // 19:00 IST
	var batch []visitPoint
	for i := 0; i < 5; i++ {
		batch = append(batch, visitPoint{UserID: "v", Name: "Sita", PartyID: string(rune('a' + i)), Lat: 12.9 + float64(i)*0.001, Lng: 77.6, At: evening.Add(time.Duration(i*3) * time.Minute), Passed: true})
	}
	found := false
	for _, f := range checkVisits(batch) {
		found = found || f.Kind == "END_OF_DAY_BATCH"
	}
	if !found {
		t.Fatal("expected end-of-day batch flag")
	}
}

func TestFindShopIssues(t *testing.T) {
	lat, lng := 12.97, 77.64
	far := 13.9
	shops := []dqShop{
		{ID: "1", Name: "Sharma General Stores", Area: "Indiranagar", Lat: &lat, Lng: &lng},
		{ID: "2", Name: "Sharma General Store", Area: "Indiranagar", Lat: &lat, Lng: &lng},
		{ID: "3", Name: "Lakshmi Mart", Area: "Indiranagar", Phone: "9845077101"},
		{ID: "4", Name: "Laxmi Super Market", Area: "Indiranagar", Phone: "+91 98450 77101"},
		{ID: "5", Name: "Gupta Kirana", Area: "Indiranagar", Lat: &far, Lng: &lng},
	}
	kinds := map[string]int{}
	for _, i := range findShopIssues(shops) {
		kinds[i.Kind]++
	}
	if kinds["DUPLICATE_SHOP"] != 2 || kinds["SHARED_GPS"] != 1 || kinds["FAR_GPS"] != 1 {
		t.Fatalf("issues: %v", kinds)
	}
}

func TestTrendStatus(t *testing.T) {
	cases := map[[2]float64]string{{0, 100}: "QUIET", {100, 0}: "NEW", {130, 100}: "GROWING", {70, 100}: "SLIPPING", {100, 100}: "STEADY", {0, 0}: ""}
	for in, want := range cases {
		if got := trendStatus(in[0], in[1]); got != want {
			t.Errorf("trendStatus(%v) = %q, want %q", in, got, want)
		}
	}
}

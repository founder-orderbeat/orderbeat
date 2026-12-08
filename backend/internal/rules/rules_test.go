package rules

import "testing"

func TestGeofencePerimeter(t *testing.T) {
	// Identical coords -> 0m -> inside
	inside := CheckGeofence(12.978369, 77.640836, 12.978369, 77.640836, 150)
	if !inside.Allowed || inside.Reason != ReasonGeofenceInside || inside.DistanceM != 0 {
		t.Fatalf("expected inside perimeter, got %+v", inside)
	}

	// ~350m north
	outside := CheckGeofence(12.981500, 77.640836, 12.978369, 77.640836, 150)
	if outside.Allowed || outside.Reason != ReasonGeofenceOutside || outside.DistanceM <= 150 {
		t.Fatalf("expected outside perimeter (>150m), got %+v", outside)
	}
}

func TestGSTAndSchemeAndFEFOAndCredit(t *testing.T) {
	intra := ComputeGST("29", "29", 12000, 18)
	if intra.CGST != 1080 || intra.SGST != 1080 || intra.IGST != 0 || intra.GrossTotal != 14160 {
		t.Fatalf("unexpected intra-state GST: %+v", intra)
	}

	inter := ComputeGST("29", "27", 12000, 18)
	if inter.CGST != 0 || inter.SGST != 0 || inter.IGST != 2160 || inter.GrossTotal != 14160 {
		t.Fatalf("unexpected inter-state GST: %+v", inter)
	}

	slabs := []SchemeSlab{{Code: "B10G1", MinBoxes: 10, FreeBoxes: 1}}
	near := EvaluateScheme(8, slabs)
	if near.FreeBoxes != 0 || len(near.ReasonCodes) == 0 || near.ReasonCodes[0] != ReasonSchemeNearSlab {
		t.Fatalf("expected near slab nudge at 8 boxes, got %+v", near)
	}
	hit := EvaluateScheme(10, slabs)
	if hit.FreeBoxes != 1 || hit.AppliedCode != "B10G1" {
		t.Fatalf("expected B10G1 at 10 boxes, got %+v", hit)
	}

	allocs, ok := AllocateFEFO(12, []BatchStock{
		{BatchID: "b1", BatchCode: "EARLY", AvailableBoxes: 10, ReservedBoxes: 5},
		{BatchID: "b2", BatchCode: "LATE", AvailableBoxes: 20, ReservedBoxes: 0},
	})
	if !ok || len(allocs) != 2 || allocs[0].Boxes != 5 || allocs[1].Boxes != 7 {
		t.Fatalf("unexpected FEFO allocation: ok=%v allocs=%+v", ok, allocs)
	}

	reqAppr, code := EvaluateCreditGate(60000, 50000, 14160)
	if !reqAppr || code != ReasonCreditExceeded {
		t.Fatalf("expected credit gate trigger, got req=%v code=%s", reqAppr, code)
	}
}

func TestBestSchemeByValue(t *testing.T) {
	slabs := []SchemeSlab{
		{Code: "B10G1", MinBoxes: 10, FreeBoxes: 1},
		{Code: "B12D5", MinBoxes: 12, DiscountPct: 5}, // 0.6 box of value at 12
		{Code: "B12G2", MinBoxes: 12, FreeBoxes: 2},
	}
	if got := EvaluateScheme(12, slabs).AppliedCode; got != "B12G2" {
		t.Fatalf("best slab = %s", got)
	}
	if got := EvaluateScheme(12, slabs[:2]).AppliedCode; got != "B10G1" {
		t.Fatalf("1 free box beats 5%% of 12 boxes, got %s", got)
	}
}

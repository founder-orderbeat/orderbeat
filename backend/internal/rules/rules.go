package rules

import (
	"fmt"
	"math"

	"github.com/orderbeat/backend-api/backend/internal/money"
)

const (
	ReasonGeofenceInside     = "GEOFENCE_INSIDE_PERIMETER"
	ReasonGeofenceOutside    = "GEOFENCE_OUTSIDE_PERIMETER"
	ReasonDeterministicGST   = "DETERMINISTIC_GST_APPLIED"
	ReasonFEFOAllocated      = "FEFO_BATCH_ALLOCATED"
	ReasonInsufficientStock  = "INSUFFICIENT_BATCH_STOCK"
	ReasonCreditOK           = "CREDIT_LIMIT_WITHIN_THRESHOLD"
	ReasonCreditExceeded     = "CREDIT_LIMIT_EXCEEDED_APPROVAL_REQUIRED"
	ReasonSchemeNearSlab     = "SCHEME_NUDGE_NEAR_SLAB"
	ReasonShopClosedPhotoReq = "SHOP_CLOSED_PHOTO_REQUIRED"
)

// DistanceMeters computes the Haversine distance in whole meters between two lat/lng coordinates.
func DistanceMeters(lat1, lng1, lat2, lng2 float64) int {
	const earthRadiusM = 6371000.0
	rad := func(deg float64) float64 { return deg * math.Pi / 180.0 }
	dLat := rad(lat2 - lat1)
	dLng := rad(lng2 - lng1)
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(rad(lat1))*math.Cos(rad(lat2))*math.Sin(dLng/2)*math.Sin(dLng/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return int(math.Round(earthRadiusM * c))
}

type GeofenceResult struct {
	DistanceM int
	Allowed   bool
	Reason    string
}

func CheckGeofence(repLat, repLng, shopLat, shopLng float64, radiusM int) GeofenceResult {
	if radiusM <= 0 {
		radiusM = 150
	}
	dist := DistanceMeters(repLat, repLng, shopLat, shopLng)
	if dist > radiusM {
		return GeofenceResult{DistanceM: dist, Allowed: false, Reason: ReasonGeofenceOutside}
	}
	return GeofenceResult{DistanceM: dist, Allowed: true, Reason: ReasonGeofenceInside}
}

// GSTBreakdown holds a line's tax split. The *Paise fields are exact and should be
// summed for totals; the float fields are the same values in rupees, for output.
type GSTBreakdown struct {
	TaxableAmount float64
	CGST          float64
	SGST          float64
	IGST          float64
	TotalTax      float64
	GrossTotal    float64

	TaxablePaise money.Paise
	CGSTPaise    money.Paise
	SGSTPaise    money.Paise
	IGSTPaise    money.Paise
	TaxPaise     money.Paise
	GrossPaise   money.Paise
}

// ComputeGST splits GST deterministically: 50/50 CGST+SGST for intra-state, IGST for inter-state.
// taxableAmount is in rupees; use ComputeGSTPaise when you already have paise.
func ComputeGST(companyStateCode, partyStateCode string, taxableAmount, gstRatePct float64) GSTBreakdown {
	return ComputeGSTPaise(companyStateCode, partyStateCode, money.FromRupees(taxableAmount), gstRatePct)
}

// ComputeGSTPaise computes GST in integer paise. CGST and SGST always add up to the
// total tax exactly.
func ComputeGSTPaise(companyStateCode, partyStateCode string, taxable money.Paise, gstRatePct float64) GSTBreakdown {
	tax := taxable.Percent(gstRatePct)
	out := GSTBreakdown{TaxablePaise: taxable, TaxPaise: tax, GrossPaise: taxable + tax}
	if companyStateCode == "" || partyStateCode == "" || companyStateCode == partyStateCode {
		out.CGSTPaise, out.SGSTPaise = tax.SplitHalf()
	} else {
		out.IGSTPaise = tax
	}
	out.TaxableAmount = out.TaxablePaise.Rupees()
	out.CGST = out.CGSTPaise.Rupees()
	out.SGST = out.SGSTPaise.Rupees()
	out.IGST = out.IGSTPaise.Rupees()
	out.TotalTax = out.TaxPaise.Rupees()
	out.GrossTotal = out.GrossPaise.Rupees()
	return out
}

type SchemeSlab struct {
	Code        string
	MinBoxes    int
	FreeBoxes   int
	DiscountPct float64
}

type SchemeResult struct {
	AppliedCode string
	FreeBoxes   int
	DiscountPct float64
	Hint        string
	ReasonCodes []string
}

func EvaluateScheme(orderedBoxes int, slabs []SchemeSlab) SchemeResult {
	var best *SchemeSlab
	var nextClosest *SchemeSlab
	for i := range slabs {
		s := &slabs[i]
		if orderedBoxes >= s.MinBoxes {
			// Item 32: the slab worth most to the shop wins, counting free boxes
			// and discounts in boxes, not just the highest threshold reached.
			if best == nil || schemeBenefit(s, orderedBoxes) > schemeBenefit(best, orderedBoxes) {
				best = s
			}
		} else if s.MinBoxes-orderedBoxes <= 2 {
			if nextClosest == nil || s.MinBoxes < nextClosest.MinBoxes {
				nextClosest = s
			}
		}
	}
	if best != nil {
		return SchemeResult{
			AppliedCode: best.Code,
			FreeBoxes:   best.FreeBoxes,
			DiscountPct: best.DiscountPct,
			Hint:        fmt.Sprintf("%s applied (+%d Box free)", best.Code, best.FreeBoxes),
			ReasonCodes: []string{"SCHEME_" + best.Code + "_ELIGIBLE"},
		}
	}
	if nextClosest != nil {
		needed := nextClosest.MinBoxes - orderedBoxes
		return SchemeResult{
			Hint:        fmt.Sprintf("Add +%d Box(es) to unlock %s (+%d Box free)", needed, nextClosest.Code, nextClosest.FreeBoxes),
			ReasonCodes: []string{ReasonSchemeNearSlab},
		}
	}
	return SchemeResult{Hint: "Standard wholesale slab"}
}

type BatchStock struct {
	BatchID        string
	BatchCode      string
	AvailableBoxes float64
	ReservedBoxes  float64
}

type BatchAllocation struct {
	BatchID   string
	BatchCode string
	Boxes     float64
}

// AllocateFEFO consumes earliest-expiry batches first (batches slice must be pre-sorted by expiry_date ASC).
func AllocateFEFO(neededBoxes float64, batches []BatchStock) ([]BatchAllocation, bool) {
	remaining := neededBoxes
	var allocs []BatchAllocation
	for _, b := range batches {
		free := b.AvailableBoxes - b.ReservedBoxes
		if free <= 0 {
			continue
		}
		take := math.Min(remaining, free)
		if take > 0 {
			allocs = append(allocs, BatchAllocation{
				BatchID:   b.BatchID,
				BatchCode: b.BatchCode,
				Boxes:     take,
			})
			remaining = round2(remaining - take)
		}
		if remaining <= 0 {
			return allocs, true
		}
	}
	return allocs, remaining <= 0
}

// EvaluateCreditGate determines whether an order exceeds credit_limit and requires approval.
func EvaluateCreditGate(creditLimit, openDue, orderNet float64) (requiresApproval bool, reason string) {
	if creditLimit > 0 && openDue+orderNet > creditLimit {
		return true, ReasonCreditExceeded
	}
	return false, ReasonCreditOK
}

// round2 rounds box quantities (not money) to two decimals.
func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// schemeBenefit is a slab's value in boxes for an order of orderedBoxes.
func schemeBenefit(s *SchemeSlab, orderedBoxes int) float64 {
	return float64(s.FreeBoxes) + s.DiscountPct/100*float64(orderedBoxes)
}

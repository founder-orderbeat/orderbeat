// Package plan works out a shop's usual order, its visit brief and a rep's day
// from order history. It is plain arithmetic on the distributor's own data, so
// it is fast, free and every number can be explained to the rep.
package plan

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/orderbeat/backend-api/backend/internal/units"
)

// HistoryLine is one item on one past order of a shop.
type HistoryLine struct {
	Date    time.Time
	ItemID  string
	QtyBase float64
}

// Item is what the planner needs to know about a product.
type Item struct {
	ID       string
	Name     string
	Ladder   units.Ladder
	SaleUnit string  // smallest pack reps may sell; suggestions round to it
	RateUnit string  // schemes count in this unit
	InStock  bool    // false: greyed out in the cart
	Rate     float64 // per RateUnit, after the shop's price list
}

// Slab is a scheme: buy MinBoxes (in rate units), get FreeBoxes free.
type Slab struct {
	ItemID    string
	Code      string
	MinBoxes  int
	FreeBoxes int
}

// Line is one suggested cart line.
type Line struct {
	ItemID     string  `json:"item_id"`
	ItemName   string  `json:"item_name"`
	QtyBase    float64 `json:"qty_base"`
	QtyText    string  `json:"qty_text"`
	Reason     string  `json:"reason"`
	Source     string  `json:"source"` // USUAL | NEARBY | EXPIRY | LAUNCH
	InStock    bool    `json:"in_stock"`
	UsualBase  float64 `json:"usual_qty_base,omitempty"`
	LastDaysAg int     `json:"last_ordered_days_ago,omitempty"`
}

// ShopStats summarises a shop's ordering rhythm.
type ShopStats struct {
	Orders        int      `json:"orders"`
	LastOrderDate string   `json:"last_order_date,omitempty"`
	DaysSince     int      `json:"days_since_order"`
	CycleDays     int      `json:"usual_cycle_days"` // 0 = not enough history
	DueInDays     int      `json:"due_in_days"`      // negative = overdue
	RegularItems  []string `json:"regular_item_ids"`
	MissedRegular []string `json:"missed_regular_item_ids"`
}

const (
	lookbackDays  = 180
	maxOrders     = 10
	minShare      = 0.3 // item is "regular" when on at least 30% of orders
	minAppearance = 2
)

type order struct {
	date  time.Time
	lines map[string]float64
}

func groupOrders(hist []HistoryLine, today time.Time) []order {
	byDay := map[string]*order{}
	for _, h := range hist {
		if h.QtyBase <= 0 || today.Sub(h.Date) > lookbackDays*24*time.Hour || h.Date.After(today) {
			continue
		}
		k := h.Date.Format("2006-01-02")
		o, ok := byDay[k]
		if !ok {
			o = &order{date: h.Date, lines: map[string]float64{}}
			byDay[k] = o
		}
		o.lines[h.ItemID] += h.QtyBase
	}
	out := make([]order, 0, len(byDay))
	for _, o := range byDay {
		out = append(out, *o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].date.After(out[j].date) }) // newest first
	if len(out) > maxOrders {
		out = out[:maxOrders]
	}
	return out
}

func median(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	m := len(s) / 2
	if len(s)%2 == 1 {
		return s[m]
	}
	return (s[m-1] + s[m]) / 2
}

func days(a, b time.Time) int {
	return int(math.Round(a.Sub(b).Hours() / 24))
}

// Stats works out the shop's rhythm and regular items.
func Stats(hist []HistoryLine, today time.Time) ShopStats {
	orders := groupOrders(hist, today)
	st := ShopStats{Orders: len(orders)}
	if len(orders) == 0 {
		return st
	}
	st.LastOrderDate = orders[0].date.Format("2006-01-02")
	st.DaysSince = days(today, orders[0].date)
	if len(orders) >= 2 {
		var gaps []float64
		for i := 0; i+1 < len(orders); i++ {
			gaps = append(gaps, float64(days(orders[i].date, orders[i+1].date)))
		}
		st.CycleDays = int(math.Round(median(gaps)))
		st.DueInDays = st.CycleDays - st.DaysSince
	}
	count := map[string]int{}
	for _, o := range orders {
		for id := range o.lines {
			count[id]++
		}
	}
	for id, c := range count {
		if c >= minAppearance && float64(c)/float64(len(orders)) >= minShare {
			st.RegularItems = append(st.RegularItems, id)
			if _, inLast := orders[0].lines[id]; !inLast {
				st.MissedRegular = append(st.MissedRegular, id)
			}
		}
	}
	sort.Strings(st.RegularItems)
	sort.Strings(st.MissedRegular)
	return st
}

// roundDownToPack rounds a base quantity down to whole packs of the sale unit,
// never below one pack: suggestions start conservative.
func roundDownToPack(l units.Ladder, base float64, pack string) float64 {
	u, ok := l.Find(pack)
	if !ok || u.Factor <= 0 {
		return math.Max(math.Floor(base), 1)
	}
	packs := math.Floor(base/u.Factor + 1e-9)
	if packs < 1 {
		packs = 1
	}
	return packs * u.Factor
}

// Adjustments lower a suggestion: undelivered quantities and recent unsold or
// expired returns of the same item.
type Adjustments struct {
	PendingBase  map[string]float64 // ordered, not yet delivered
	ReturnedBase map[string]float64 // UNSOLD/EXPIRED returns, last 30 days
}

// SuggestCart returns the shop's usual items at usual quantities, newest
// regulars first, each with the reason.
func SuggestCart(hist []HistoryLine, items map[string]Item, adj Adjustments, today time.Time) []Line {
	orders := groupOrders(hist, today)
	st := Stats(hist, today)
	lines := []Line{}
	for _, id := range st.RegularItems {
		it, ok := items[id]
		if !ok {
			continue
		}
		var qtys []float64
		var last time.Time
		for _, o := range orders {
			if q, ok := o.lines[id]; ok {
				if last.IsZero() {
					last = o.date
				}
				if len(qtys) < 5 {
					qtys = append(qtys, q)
				}
			}
		}
		usual := median(qtys)
		want := usual
		reason := fmt.Sprintf("usual %s · last ordered %d days ago", it.Ladder.Format(usual), days(today, last))
		if p := adj.PendingBase[id]; p > 0 {
			want -= p
			reason += fmt.Sprintf(" · %s still to be delivered", it.Ladder.Format(p))
		}
		if rt := adj.ReturnedBase[id]; rt > 0 {
			cut := math.Min(rt, usual/2)
			want -= cut
			reason += fmt.Sprintf(" · %s returned unsold recently", it.Ladder.Format(rt))
		}
		if want <= 0 {
			continue
		}
		pack := it.SaleUnit
		if pack == "" {
			pack = it.Ladder.Base
		}
		q := roundDownToPack(it.Ladder, want, pack)
		lines = append(lines, Line{
			ItemID: id, ItemName: it.Name, QtyBase: q, QtyText: it.Ladder.Format(q), Reason: reason,
			Source: "USUAL", InStock: it.InStock, UsualBase: usual, LastDaysAg: days(today, last),
		})
	}
	sort.SliceStable(lines, func(i, j int) bool {
		if lines[i].InStock != lines[j].InStock {
			return lines[i].InStock
		}
		return lines[i].LastDaysAg > lines[j].LastDaysAg
	})
	return lines
}

// NearbyItem is an item popular with similar shops in the same area.
type NearbyItem struct {
	ItemID    string
	Shops     int     // distinct shops that bought it
	MedianQty float64 // per order, base units
	AreaName  string
	SameType  bool
}

// SuggestNearby is for shops with no history: what similar shops nearby buy.
// Clearly labelled so the rep knows it is not this shop's own pattern.
func SuggestNearby(nearby []NearbyItem, items map[string]Item, limit int) []Line {
	sort.SliceStable(nearby, func(i, j int) bool {
		if nearby[i].SameType != nearby[j].SameType {
			return nearby[i].SameType
		}
		return nearby[i].Shops > nearby[j].Shops
	})
	lines := []Line{}
	for _, n := range nearby {
		if len(lines) >= limit {
			break
		}
		it, ok := items[n.ItemID]
		if !ok || n.Shops < 2 {
			continue
		}
		pack := it.SaleUnit
		if pack == "" {
			pack = it.Ladder.Base
		}
		q := roundDownToPack(it.Ladder, n.MedianQty, pack)
		who := "shops"
		if n.SameType {
			who = "similar shops"
		}
		lines = append(lines, Line{
			ItemID: n.ItemID, ItemName: it.Name, QtyBase: q, QtyText: it.Ladder.Format(q),
			Reason: fmt.Sprintf("popular nearby: bought by %d %s in %s", n.Shops, who, n.AreaName),
			Source: "NEARBY", InStock: it.InStock,
		})
	}
	return lines
}

// SchemeHint says how close a cart line is to the next scheme slab.
type SchemeHint struct {
	ItemID string `json:"item_id"`
	Text   string `json:"text"`
}

// SchemeHints finds slabs a line is within reach of (at least 70% there).
// They are shown next to the cart, never added to suggested quantities.
func SchemeHints(lines []Line, items map[string]Item, slabs []Slab) []SchemeHint {
	var out []SchemeHint
	for _, l := range lines {
		it, ok := items[l.ItemID]
		if !ok {
			continue
		}
		ru, ok := it.Ladder.Find(it.RateUnit)
		if !ok || ru.Factor <= 0 {
			continue
		}
		have := l.QtyBase / ru.Factor
		var best *Slab
		for i := range slabs {
			sl := slabs[i]
			if sl.ItemID != l.ItemID || float64(sl.MinBoxes) <= have {
				continue
			}
			if have >= 0.7*float64(sl.MinBoxes) && (best == nil || sl.MinBoxes < best.MinBoxes) {
				best = &sl
			}
		}
		if best != nil {
			more := math.Ceil(float64(best.MinBoxes) - have)
			out = append(out, SchemeHint{ItemID: l.ItemID, Text: fmt.Sprintf("Add %s %s of %s for %d %s free (%s)",
				trim(more), ru.Name, it.Name, best.FreeBoxes, ru.Name, best.Code)})
		}
	}
	return out
}

func trim(v float64) string {
	if v == math.Trunc(v) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%.2f", v)
}

// OnePack is one sellable pack of an item (its sale unit), in base units.
func OnePack(it Item) float64 {
	if u, ok := it.Ladder.Find(it.SaleUnit); ok && u.Factor > 0 {
		return u.Factor
	}
	return 1
}

// ScaleForFestival raises usual-order lines by a festival uplift (capped by
// the caller), rounded down to sellable packs, and says why.
func ScaleForFestival(lines []Line, items map[string]Item, festival string, uplift float64) []Line {
	if uplift <= 1.05 || festival == "" {
		return lines
	}
	out := make([]Line, len(lines))
	for i, l := range lines {
		out[i] = l
		it, ok := items[l.ItemID]
		if !ok || l.Source != "USUAL" {
			continue
		}
		pack := it.SaleUnit
		if pack == "" {
			pack = it.Ladder.Base
		}
		q := roundDownToPack(it.Ladder, l.QtyBase*uplift, pack)
		if q > l.QtyBase {
			out[i].QtyBase, out[i].QtyText = q, it.Ladder.Format(q)
			out[i].Reason += fmt.Sprintf(" · %s: last year %+.0f%%", festival, (uplift-1)*100)
		}
	}
	return out
}

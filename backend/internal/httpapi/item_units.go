package httpapi

import (
	"context"
	"math"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/orderbeat/backend-api/backend/internal/units"
)

// dbQuerier is what both pgx.Tx and *pgxpool.Pool offer.
type dbQuerier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// loadTallyUnits returns the company's Tally unit masters keyed by lower-case name.
func loadTallyUnits(ctx context.Context, q dbQuerier, companyID string) (map[string]units.TallyUnit, error) {
	rows, err := q.Query(ctx, `
		SELECT name, is_simple, COALESCE(first_unit,''), COALESCE(second_unit,''), COALESCE(conversion,0)::float8
		FROM tally_units WHERE company_id = $1
	`, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]units.TallyUnit{}
	for rows.Next() {
		var u units.TallyUnit
		if err := rows.Scan(&u.Name, &u.IsSimple, &u.First, &u.Second, &u.Conversion); err != nil {
			return nil, err
		}
		out[strings.ToLower(u.Name)] = u
	}
	return out, rows.Err()
}

// itemUnitInfo is everything needed to price an item and write it back to Tally.
type itemUnitInfo struct {
	Ladder         units.Ladder
	RateUnit       string
	SaleUnit       string
	TallyBaseUnits string
}

// loadItemUnits reads an item's ladder. Items without unit rows fall back to the
// legacy Pcs/Box ladder from box_qty, so old data keeps working.
func loadItemUnits(ctx context.Context, q dbQuerier, itemID string) (itemUnitInfo, error) {
	var info itemUnitInfo
	var base string
	var boxQty int
	if err := q.QueryRow(ctx, `
		SELECT COALESCE(base_unit,''), COALESCE(rate_unit,''), COALESCE(sale_unit,''), COALESCE(tally_base_units,''), box_qty
		FROM stock_items WHERE id = $1
	`, itemID).Scan(&base, &info.RateUnit, &info.SaleUnit, &info.TallyBaseUnits, &boxQty); err != nil {
		return info, err
	}
	rows, err := q.Query(ctx, `SELECT unit_name, factor::float8 FROM item_units WHERE item_id = $1`, itemID)
	if err != nil {
		return info, err
	}
	defer rows.Close()
	var others []units.Unit
	for rows.Next() {
		var u units.Unit
		if err := rows.Scan(&u.Name, &u.Factor); err != nil {
			return info, err
		}
		if !strings.EqualFold(u.Name, base) {
			others = append(others, u)
		}
	}
	if err := rows.Err(); err != nil {
		return info, err
	}
	if base == "" {
		info.Ladder = units.Legacy(boxQty)
	} else {
		info.Ladder = units.New(base, others...)
	}
	if _, ok := info.Ladder.Find(info.RateUnit); !ok {
		info.RateUnit = info.Ladder.Units[0].Name
	}
	if _, ok := info.Ladder.Find(info.SaleUnit); !ok {
		info.SaleUnit = info.Ladder.Base
	}
	return info, nil
}

// saveItemLadder replaces an item's unit rows and keeps box_qty in step with the
// rate unit, which older clients still read as "pieces per box".
func saveItemLadder(ctx context.Context, q dbQuerier, companyID, itemID string, l units.Ladder, rateUnit, tallyBaseUnits string) error {
	if _, err := q.Exec(ctx, `DELETE FROM item_units WHERE item_id = $1`, itemID); err != nil {
		return err
	}
	for _, u := range l.Units {
		if _, err := q.Exec(ctx, `
			INSERT INTO item_units (company_id, item_id, unit_name, factor) VALUES ($1,$2,$3,$4)
			ON CONFLICT (item_id, unit_name) DO UPDATE SET factor = EXCLUDED.factor
		`, companyID, itemID, u.Name, u.Factor); err != nil {
			return err
		}
	}
	ru, ok := l.Find(rateUnit)
	if !ok {
		ru = l.Units[0]
	}
	boxQty := int(math.Max(1, math.Round(ru.Factor)))
	_, err := q.Exec(ctx, `
		UPDATE stock_items SET
			base_unit = $2,
			rate_unit = $3,
			tally_base_units = NULLIF($4,''),
			sale_unit = CASE WHEN sale_unit IS NULL OR NOT EXISTS (
				SELECT 1 FROM item_units iu WHERE iu.item_id = stock_items.id AND lower(iu.unit_name) = lower(stock_items.sale_unit)
			) THEN $2 ELSE sale_unit END,
			box_qty = $5
		WHERE id = $1
	`, itemID, l.Base, ru.Name, tallyBaseUnits, boxQty)
	return err
}

// lineUnits is the unit part of an outbox line. The agent writes TallyQty,
// TallyBilled and TallyRate/TallyRateUnit verbatim into the voucher; the legacy
// box fields stay on the line for older agents.
type lineUnits struct {
	QtyBase       float64 `json:"qty_base"`
	FreeQtyBase   float64 `json:"free_qty_base"`
	RateUnit      string  `json:"rate_unit"`
	TallyQty      string  `json:"tally_qty"`        // ACTUALQTY: billed + free
	TallyBilled   string  `json:"tally_billed_qty"` // BILLEDQTY
	TallyRate     float64 `json:"tally_rate"`
	TallyRateUnit string  `json:"tally_rate_unit"`
}

// fillLineUnits computes the Tally quantity and rate text for one line.
// unitRate is the line's rate per lu.RateUnit (per Box for legacy lines).
func fillLineUnits(ctx context.Context, q dbQuerier, companyID string, masters *map[string]units.TallyUnit, itemID string, unitRate float64, lu *lineUnits) error {
	if *masters == nil {
		m, err := loadTallyUnits(ctx, q, companyID)
		if err != nil {
			return err
		}
		*masters = m
	}
	info, err := loadItemUnits(ctx, q, itemID)
	if err != nil {
		return err
	}
	if lu.RateUnit == "" {
		lu.RateUnit = info.RateUnit
	}
	rateU, ok := info.Ladder.Find(lu.RateUnit)
	if !ok {
		rateU = info.Ladder.Units[0]
		lu.RateUnit = rateU.Name
	}
	// Items never imported with Tally units keep the old contract: quantities and
	// rates in the rate unit (Box), now with loose pieces as a fraction ("1.5 Box").
	tallyBase := info.TallyBaseUnits
	if tallyBase == "" {
		tallyBase = rateU.Name
	}
	lu.TallyBilled = info.Ladder.TallyQty(lu.QtyBase, tallyBase, *masters)
	lu.TallyQty = info.Ladder.TallyQty(lu.QtyBase+lu.FreeQtyBase, tallyBase, *masters)
	lu.TallyRateUnit = units.TallyRateUnit(tallyBase, *masters, rateU.Name)
	tallyU, ok := info.Ladder.Find(lu.TallyRateUnit)
	if !ok {
		tallyU = rateU
		lu.TallyRateUnit = rateU.Name
	}
	// Re-express the rate per Tally's rate unit (e.g. ₹1416/Box -> ₹118/Pcs).
	lu.TallyRate = math.Round(unitRate*tallyU.Factor/rateU.Factor*10000) / 10000
	return nil
}

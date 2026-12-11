package httpapi

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Prices read from Tally. Tally keeps an item's selling price, and its price
// for each price level, as a list of rates each starting on a date. All of
// them are kept in tally_rates; the ones in force are copied to where every
// price is looked up: stock_items.wholesale_rate and price_list_rates.

// agentReads is the newest set of things a connector can read (see agentFieldConfig).
const agentReads = 2

type tallyRate struct {
	list, from     string
	rate, discount float64
}

// saveTallyRates stores the rates sent with one item and puts the current ones to use.
func saveTallyRates(ctx context.Context, tx pgx.Tx, companyID, itemID string, sent []any) error {
	info, err := loadItemUnits(ctx, tx, itemID)
	if err != nil {
		return err
	}
	perUnit := 1.0
	if u, ok := info.Ladder.Find(info.RateUnit); ok && u.Factor > 0 {
		perUnit = u.Factor
	}
	rates := map[string]tallyRate{}
	for _, x := range sent {
		m, ok := x.(map[string]any)
		if !ok {
			continue
		}
		d, err := time.Parse("2006-01-02", snapStr(m, "from"))
		if err != nil {
			continue
		}
		text := snapStr(m, "rate")
		n, ok := leadingNumber(text)
		if !ok || n < 0 || n > 1e9 {
			continue
		}
		// "120.00/Box": bring it to the unit OrderBeat prices the item in.
		if i := strings.LastIndex(text, "/"); i >= 0 {
			if u, ok := info.Ladder.Find(strings.TrimSpace(text[i+1:])); ok && u.Factor > 0 {
				n = n * perUnit / u.Factor
			}
		}
		r := tallyRate{list: clip(snapStr(m, "list"), 80), from: d.Format("2006-01-02"), rate: n}
		if disc, _ := leadingNumber(snapStr(m, "discount")); disc > 0 && disc < 100 {
			r.discount = disc
		}
		rates[r.list+"\x00"+r.from] = r
	}
	// Lists that have no rate for this item any more.
	if _, err := tx.Exec(ctx, `
		DELETE FROM price_list_rates r USING price_lists l
		WHERE r.item_id = $1 AND l.company_id = r.company_id AND l.name = r.price_list AND l.source = 'TALLY'
	`, itemID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM tally_rates WHERE item_id = $1`, itemID); err != nil {
		return err
	}
	keys := make([]string, 0, len(rates))
	for k := range rates {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		r := rates[k]
		if r.list != "" {
			// A list of the same name made in OrderBeat stays OrderBeat's.
			if _, err := tx.Exec(ctx, `
				INSERT INTO price_lists (company_id, name, description, source) VALUES ($1,$2,'Price level in Tally','TALLY')
				ON CONFLICT (company_id, name) DO NOTHING
			`, companyID, r.list); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO tally_rates (company_id, item_id, price_list, starts_on, rate, discount_pct) VALUES ($1,$2,$3,$4::date,$5,$6)
		`, companyID, itemID, r.list, r.from, r.rate, r.discount); err != nil {
			return err
		}
	}
	return applyTallyRates(ctx, tx, companyID, itemID)
}

// applyTallyRates puts the rates whose date has come to use, for one item.
func applyTallyRates(ctx context.Context, tx pgx.Tx, companyID, itemID string) error {
	today := todayIST().Format("2006-01-02")
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT ON (price_list) price_list, rate::float8, discount_pct::float8, applied FROM tally_rates
		WHERE item_id = $1 AND starts_on <= $2::date ORDER BY price_list, starts_on DESC
	`, itemID, today)
	if err != nil {
		return err
	}
	type due struct {
		tallyRate
		applied bool
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.list, &d.rate, &d.discount, &d.applied); err != nil {
			rows.Close()
			return err
		}
		list = append(list, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, d := range list {
		switch {
		case d.applied:
		case d.list == "" && d.rate > 0:
			// Through the merge, so a price changed in OrderBeat meanwhile is not lost.
			v := map[string]string{"wholesale_rate": normField(itemSyncFields[4], d.rate)}
			if _, err := applyTallyToMaster(ctx, tx, companyID, "stock_items", itemID, v, false, "", 0); err != nil {
				return err
			}
		case d.list != "" && d.rate > 0:
			if _, err := tx.Exec(ctx, `
				INSERT INTO price_list_rates (company_id, price_list, item_id, rate, discount_pct)
				SELECT $1, name, $3, $4, $5 FROM price_lists WHERE company_id = $1 AND name = $2 AND source = 'TALLY'
				ON CONFLICT (company_id, price_list, item_id) DO UPDATE SET rate = EXCLUDED.rate, discount_pct = EXCLUDED.discount_pct, updated_at = NOW()
			`, companyID, d.list, itemID, d.rate, d.discount); err != nil {
				return err
			}
		case d.list != "":
			if _, err := tx.Exec(ctx, `
				DELETE FROM price_list_rates r USING price_lists l
				WHERE r.item_id = $1 AND r.price_list = $2 AND l.company_id = r.company_id AND l.name = r.price_list AND l.source = 'TALLY'
			`, itemID, d.list); err != nil {
				return err
			}
		}
	}
	_, err = tx.Exec(ctx, `UPDATE tally_rates SET applied = TRUE WHERE item_id = $1 AND starts_on <= $2::date AND NOT applied`, itemID, today)
	return err
}

// applyDueRates puts to use every rate whose date has come.
func (s *Server) applyDueRates(ctx context.Context) {
	rows, err := s.Store.Pool.Query(ctx, `SELECT id::text FROM companies WHERE COALESCE(license_status,'ACTIVE') <> 'SUSPENDED'`)
	if err != nil {
		log.Printf("[RATES] list companies: %v", err)
		return
	}
	companies, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		log.Printf("[RATES] list companies: %v", err)
		return
	}
	for _, co := range companies {
		if err := s.Store.WithTenantTx(ctx, co, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT DISTINCT item_id::text FROM tally_rates WHERE NOT applied AND starts_on <= $1::date`, todayIST().Format("2006-01-02"))
			if err != nil {
				return err
			}
			items, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			for _, id := range items {
				if err := applyTallyRates(ctx, tx, co, id); err != nil {
					return fmt.Errorf("item %s: %w", id, err)
				}
			}
			return nil
		}); err != nil {
			log.Printf("[RATES] company %s: %v", co, err)
		}
	}
}

// checkOwnPriceList refuses a change to a price list that Tally keeps.
func checkOwnPriceList(ctx context.Context, tx pgx.Tx, name string) error {
	var source string
	if tx.QueryRow(ctx, `SELECT source FROM price_lists WHERE name = $1`, name).Scan(&source) == nil && source == "TALLY" {
		return statusError{409, "this price list comes from Tally: change it there"}
	}
	return nil
}

// tallyAddress turns the address lines of a Tally ledger into OrderBeat's two.
// What OrderBeat sends ends with the area and city, which it keeps apart, so
// those are left off again.
func tallyAddress(text, area, city string) (line1, line2 string) {
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(strings.Trim(strings.TrimSpace(l), ",")); l != "" && !strings.Contains(strings.ToLower(l), "not applicable") {
			lines = append(lines, l)
		}
	}
	for _, own := range []string{city, area} {
		if n := len(lines); n > 0 && own != "" && strings.EqualFold(lines[n-1], strings.TrimSpace(own)) {
			lines = lines[:n-1]
		}
	}
	if len(lines) == 0 {
		return "", ""
	}
	return clip(lines[0], 120), clip(strings.Join(lines[1:], ", "), 120)
}

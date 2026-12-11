package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

var istZone = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Kolkata"); err == nil {
		return loc
	}
	return time.FixedZone("IST", 5*3600+1800)
}()

// FinancialYear returns the Indian financial year label (April to March) for t, e.g. "26-27".
func FinancialYear(t time.Time) string {
	t = t.In(istZone)
	start := t.Year()
	if t.Month() < time.April {
		start--
	}
	return fmt.Sprintf("%02d-%02d", start%100, (start+1)%100)
}

// Today is the date in India, YYYY-MM-DD.
func Today() string { return time.Now().In(istZone).Format("2006-01-02") }

// NextVoucherNumber allocates the next sequential number for a prefix in the
// current financial year, e.g. "SO/26-27/00042". The counter row is locked by the
// upsert, so concurrent transactions never receive the same number. Must run inside
// a tenant transaction.
func NextVoucherNumber(ctx context.Context, tx pgx.Tx, companyID, prefix string, at time.Time) (string, error) {
	fy := FinancialYear(at)
	var n int
	if err := tx.QueryRow(ctx, `
		INSERT INTO voucher_series (company_id, prefix, fy, last_no) VALUES ($1, $2, $3, 1)
		ON CONFLICT (company_id, prefix, fy) DO UPDATE SET last_no = voucher_series.last_no + 1
		RETURNING last_no
	`, companyID, prefix, fy).Scan(&n); err != nil {
		return "", fmt.Errorf("allocate %s number: %w", prefix, err)
	}
	return fmt.Sprintf("%s/%s/%05d", prefix, fy, n), nil
}

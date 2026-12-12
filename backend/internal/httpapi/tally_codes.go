package httpapi

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// freeTallyCode makes a code made from a Tally name unique. Codes are cut to a
// length, so two records whose names differ only after it (such as "... 400 G
// TIN" and "... 400 G BIB") would share one and the second would overwrite the
// first. A code already used by another Tally record, or by a record of another
// name, gets "-2", "-3" and so on.
func freeTallyCode(ctx context.Context, tx pgx.Tx, table, column, companyID, code string, max int, guid, name string) (string, error) {
	query := fmt.Sprintf(`
		SELECT count(*) FROM %s WHERE company_id = $1 AND %s = $2
		  AND NOT ((NULLIF($3, '') IS NOT NULL AND tally_guid = $3) OR (lower(name) = lower($4) AND (tally_guid IS NULL OR NULLIF($3, '') IS NULL)))
	`, table, column)
	for n := 1; n < 1000; n++ {
		try := code
		if n > 1 {
			suffix := fmt.Sprintf("-%d", n)
			try = code
			if len(try)+len(suffix) > max {
				try = try[:max-len(suffix)]
			}
			try += suffix
		}
		var taken int
		if err := tx.QueryRow(ctx, query, companyID, try, guid, name).Scan(&taken); err != nil {
			return "", err
		}
		if taken == 0 {
			return try, nil
		}
	}
	return code, nil
}

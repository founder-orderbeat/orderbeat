package httpapi

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
)

// dataScope describes whose records a caller may see.
// UserIDs == nil means the whole company (admins and accountants).
type dataScope struct {
	UserIDs []string
}

// Whole reports whether the caller sees company-wide data.
func (d dataScope) Whole() bool { return d.UserIDs == nil }

// resolveDataScope returns the caller's visibility:
//   - ADMIN, ACCOUNTANT: whole company
//   - SALES_MGR: themselves plus users whose manager_user_id is them
//   - everyone else: only their own records
func resolveDataScope(ctx context.Context, tx pgx.Tx, claims *auth.Claims) (dataScope, error) {
	switch claims.Role {
	case RoleAdmin, RoleAccountant:
		return dataScope{}, nil
	case RoleSalesMgr:
		ids := []string{claims.UserID}
		rows, err := tx.Query(ctx, `SELECT id::text FROM users WHERE manager_user_id = $1`, claims.UserID)
		if err != nil {
			return dataScope{}, err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return dataScope{}, err
			}
			ids = append(ids, id)
		}
		return dataScope{UserIDs: ids}, rows.Err()
	default:
		return dataScope{UserIDs: []string{claims.UserID}}, nil
	}
}

// Arg returns the value to bind to a "($N::text[] IS NULL OR col::text = ANY($N::text[]))" filter.
func (d dataScope) Arg() any {
	if d.UserIDs == nil {
		return nil
	}
	return d.UserIDs
}

// Label names the scope for display: "company", "team" or "own".
func (d dataScope) Label(claims *auth.Claims) string {
	switch {
	case d.Whole():
		return "company"
	case claims.Role == RoleSalesMgr:
		return "team"
	default:
		return "own"
	}
}

// Contains reports whether userID is inside a restricted scope (always true for whole-company scope).
func (d dataScope) Contains(userID string) bool {
	if d.Whole() {
		return true
	}
	for _, id := range d.UserIDs {
		if id == userID {
			return true
		}
	}
	return false
}

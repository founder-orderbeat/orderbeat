package httpapi

import (
	"context"
	"errors"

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

// checkDecider guards approvals (orders, expenses, beat changes): an admin may
// decide anything; others may not approve their own request, and a sales
// manager may not decide for someone in another manager's team. Accountants
// decide company-wide. ownerID "" (unknown owner) is allowed.
func checkDecider(ctx context.Context, tx pgx.Tx, claims *auth.Claims, ownerID string) error {
	if claims.Role == RoleAdmin || ownerID == "" {
		return nil
	}
	if ownerID == claims.UserID {
		return errDecideOwn
	}
	if claims.Role != RoleSalesMgr {
		return nil
	}
	var mgr string
	_ = tx.QueryRow(ctx, `SELECT COALESCE(manager_user_id::text, '') FROM users WHERE id = $1`, ownerID).Scan(&mgr)
	if mgr != "" && mgr != claims.UserID {
		return errNotYourTeam
	}
	return nil
}

var (
	errDecideOwn   = errors.New("you cannot approve your own request; ask an admin")
	errNotYourTeam = errors.New("not your team")
)

// decideStatus maps checkDecider refusals to 403, other errors to def.
func decideStatus(err error, def int) int {
	if errors.Is(err, errDecideOwn) || errors.Is(err, errNotYourTeam) {
		return 403
	}
	return def
}

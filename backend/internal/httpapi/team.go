package httpapi

import (
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
)

// handleTeam: GET /v1/team — the company's active people by name and role, for
// pickers (assigning a route, a territory). No phone numbers or emails: the
// full staff list (/v1/admin/users) is for admins and sales managers.
func (s *Server) handleTeam(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type member struct {
		ID       string `json:"id"`
		FullName string `json:"full_name"`
		Role     string `json:"role"`
		Status   string `json:"status"`
	}
	out := make([]member, 0)
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT id::text, full_name, role, status FROM users
			WHERE users.company_id = $1 AND status = 'ACTIVE'
			ORDER BY full_name
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var m member
			if err := rows.Scan(&m.ID, &m.FullName, &m.Role, &m.Status); err != nil {
				return err
			}
			out = append(out, m)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

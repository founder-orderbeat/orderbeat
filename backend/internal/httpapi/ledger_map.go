package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
)

// Which Tally ledger sales and GST post to, in general and per GST rate.
// A per-rate key is "<key>_<rate>" with the item's full GST rate, e.g.
// cgst_ledger_5 for the CGST of 5% items. The connector and the Tally add-on
// use the per-rate ledger when set, else the general one
// (agent-lan/rate_ledgers.go, internal/tdlplan/rate_ledgers.go).

var ledgerMapKey = regexp.MustCompile(`^(sales|cgst|sgst|igst)_ledger(_[0-9]{1,2}(\.[0-9]{1,2})?)?$`)

type accountLedgerDTO struct {
	Name     string  `json:"name"`
	Kind     string  `json:"kind"`
	DutyHead string  `json:"duty_head"`
	Rate     float64 `json:"rate"`
}

// handleAccountLedgers takes the connector's list of sales and tax ledgers,
// replacing the last one.
func (s *Server) handleAccountLedgers(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CompanyID string             `json:"company_id"`
		Ledgers   []accountLedgerDTO `json:"ledgers"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "ledgers required")
		return
	}
	companyID, ok := s.resolveAgentCompany(r, in.CompanyID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid agent token")
		return
	}
	if len(in.Ledgers) > 2000 {
		writeError(w, http.StatusBadRequest, "too many ledgers")
		return
	}
	err := s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `DELETE FROM tally_account_ledgers WHERE company_id = $1`, companyID); err != nil {
			return err
		}
		for _, l := range in.Ledgers {
			name := strings.TrimSpace(l.Name)
			kind := strings.ToUpper(strings.TrimSpace(l.Kind))
			if name == "" || len(name) > 200 || (kind != "SALES" && kind != "TAX") {
				continue
			}
			head := strings.TrimSpace(l.DutyHead)
			if kind == "SALES" {
				head = ""
			}
			if _, err := tx.Exec(r.Context(), `
				INSERT INTO tally_account_ledgers (company_id, name, kind, duty_head, rate) VALUES ($1,$2,$3,$4,$5)
				ON CONFLICT (company_id, name) DO NOTHING
			`, companyID, name, kind, head, l.Rate); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ledgers": len(in.Ledgers)})
}

type ledgerMapDTO struct {
	Mappings map[string]string  `json:"mappings"`
	Rates    []float64          `json:"rates"` // GST rates the company's items use
	Ledgers  []accountLedgerDTO `json:"ledgers"`
	ReadAt   string             `json:"read_at"` // when the connector last reported them
}

func (s *Server) loadLedgerMap(r *http.Request, tx pgx.Tx, companyID string) (ledgerMapDTO, error) {
	out := ledgerMapDTO{Mappings: map[string]string{}, Rates: []float64{}, Ledgers: []accountLedgerDTO{}}
	var raw []byte
	if err := tx.QueryRow(r.Context(), `SELECT COALESCE(ledger_mappings, '{}'::jsonb) FROM company_policies WHERE company_id = $1`, companyID).Scan(&raw); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	var all map[string]any
	_ = json.Unmarshal(raw, &all)
	for k, v := range all {
		if str, ok := v.(string); ok && ledgerMapKey.MatchString(k) && strings.TrimSpace(str) != "" {
			out.Mappings[k] = str
		}
	}
	rows, err := tx.Query(r.Context(), `SELECT DISTINCT gst_rate::float8 FROM stock_items WHERE company_id = $1 ORDER BY 1`, companyID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var rate float64
		if err := rows.Scan(&rate); err != nil {
			rows.Close()
			return out, err
		}
		out.Rates = append(out.Rates, rate)
	}
	rows.Close()
	rows, err = tx.Query(r.Context(), `SELECT name, kind, duty_head, rate::float8, read_at::text FROM tally_account_ledgers WHERE company_id = $1 ORDER BY kind, name`, companyID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var l accountLedgerDTO
		if err := rows.Scan(&l.Name, &l.Kind, &l.DutyHead, &l.Rate, &out.ReadAt); err != nil {
			return out, err
		}
		out.Ledgers = append(out.Ledgers, l)
	}
	return out, rows.Err()
}

// handleLedgerMap shows (GET) or saves (PUT) the sales and GST ledgers. A save
// replaces every sales and GST ledger key, keeping the company's other settings.
func (s *Server) handleLedgerMap(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		Mappings map[string]string `json:"mappings"`
	}
	if r.Method == http.MethodPut {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil || in.Mappings == nil {
			writeError(w, http.StatusBadRequest, "mappings required")
			return
		}
		keys := make([]string, 0, len(in.Mappings))
		for k := range in.Mappings {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !ledgerMapKey.MatchString(k) {
				writeError(w, http.StatusBadRequest, "unknown ledger setting "+k)
				return
			}
			if len(strings.TrimSpace(in.Mappings[k])) > 200 {
				writeError(w, http.StatusBadRequest, "ledger name too long")
				return
			}
		}
	}
	var out ledgerMapDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if r.Method == http.MethodPut {
			var raw []byte
			if err := tx.QueryRow(r.Context(), `SELECT COALESCE(ledger_mappings, '{}'::jsonb) FROM company_policies WHERE company_id = $1 FOR UPDATE`, claims.CompanyID).Scan(&raw); err != nil {
				return err
			}
			all := map[string]any{}
			_ = json.Unmarshal(raw, &all)
			for k := range all {
				if ledgerMapKey.MatchString(k) {
					delete(all, k)
				}
			}
			saved := map[string]string{}
			for k, v := range in.Mappings {
				if v = strings.TrimSpace(v); v != "" {
					all[k], saved[k] = v, v
				}
			}
			next, _ := json.Marshal(all)
			if _, err := tx.Exec(r.Context(), `UPDATE company_policies SET ledger_mappings = $2::jsonb, updated_at = NOW() WHERE company_id = $1`, claims.CompanyID, string(next)); err != nil {
				return err
			}
			if err := db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "LEDGER_MAP_SAVED", "COMPANY", claims.CompanyID, saved); err != nil {
				return err
			}
		}
		var err error
		out, err = s.loadLedgerMap(r, tx, claims.CompanyID)
		return err
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

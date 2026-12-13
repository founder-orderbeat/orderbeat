package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
)

// Tally's ledger groups, stock groups and godowns with their parents. The
// connector (agent-lan/tally_lists.go) and the add-on read them; Settings >
// Tally Mapping offers them as a tree. A selected group stands for itself and
// every group under it: expandSelection turns the selection into the full list
// of names before it goes to the connector or add-on, which then only compare
// a customer's or item's own group with that list.

var tallyListKinds = map[string]string{
	"ledger_groups": "LEDGER_GROUP",
	"stock_groups":  "STOCK_GROUP",
	"godowns":       "GODOWN",
}

type tallyListItem struct {
	Name   string `json:"name"`
	Parent string `json:"parent"`
	Depth  int    `json:"depth"`
}

// cleanTallyName drops Tally's marker for built-in names ("\x04 Primary").
func cleanTallyName(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "&#4;", ""), "\x04", ""))
	return strings.TrimSpace(s)
}

// saveTallyList replaces one kind's list. Top-level entries have parent "".
// When the ledger or stock group tree changed, every customer (or item) is
// read again: a group newly under a selected one brings customers that the
// sync, reading only what changed since last time, would otherwise pass over.
func saveTallyList(ctx context.Context, tx pgx.Tx, companyID, kind string, items []tallyListItem) error {
	before, err := tallyListKey(ctx, tx, companyID, kind)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM tally_lists WHERE company_id = $1 AND kind = $2`, companyID, kind); err != nil {
		return err
	}
	for _, it := range items {
		name, parent := cleanTallyName(it.Name), cleanTallyName(it.Parent)
		if strings.EqualFold(parent, "Primary") {
			parent = ""
		}
		if name == "" || len(name) > 200 || len(parent) > 200 {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO tally_lists (company_id, kind, name, parent) VALUES ($1,$2,$3,$4)
			ON CONFLICT (company_id, kind, name) DO NOTHING
		`, companyID, kind, name, parent); err != nil {
			return err
		}
	}
	after, err := tallyListKey(ctx, tx, companyID, kind)
	if err != nil || after == before {
		return err
	}
	switch kind {
	case "LEDGER_GROUP":
		return requestResync(ctx, tx, companyID, "PARTY")
	case "STOCK_GROUP":
		return requestResync(ctx, tx, companyID, "ITEM")
	}
	return nil
}

// tallyListKey is one kind's list as a comparable string.
func tallyListKey(ctx context.Context, tx pgx.Tx, companyID, kind string) (string, error) {
	var key string
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(string_agg(lower(name) || '<' || lower(parent), '|' ORDER BY lower(name)), '')
		FROM tally_lists WHERE company_id = $1 AND kind = $2
	`, companyID, kind).Scan(&key)
	return key, err
}

// loadTallyLists returns each kind's entries in tree order (a parent, then
// its children, by name), with their depth.
func loadTallyLists(ctx context.Context, tx pgx.Tx, companyID string) (map[string][]tallyListItem, error) {
	rows, err := tx.Query(ctx, `SELECT kind, name, parent FROM tally_lists WHERE company_id = $1`, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	flat := map[string][]tallyListItem{}
	for rows.Next() {
		var kind string
		var it tallyListItem
		if err := rows.Scan(&kind, &it.Name, &it.Parent); err != nil {
			return nil, err
		}
		flat[kind] = append(flat[kind], it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := map[string][]tallyListItem{}
	for key, kind := range tallyListKinds {
		out[key] = treeOrder(flat[kind])
	}
	return out, nil
}

func treeOrder(items []tallyListItem) []tallyListItem {
	known := map[string]bool{}
	for _, it := range items {
		known[strings.ToLower(it.Name)] = true
	}
	children := map[string][]tallyListItem{}
	for _, it := range items {
		p := strings.ToLower(it.Parent)
		if !known[p] {
			p = "" // parent outside the list (or none): shown at the top
		}
		children[p] = append(children[p], it)
	}
	out := []tallyListItem{}
	seen := map[string]bool{}
	var walk func(parent string, depth int)
	walk = func(parent string, depth int) {
		kids := children[parent]
		sort.Slice(kids, func(i, j int) bool { return strings.ToLower(kids[i].Name) < strings.ToLower(kids[j].Name) })
		for _, k := range kids {
			key := strings.ToLower(k.Name)
			if seen[key] || depth > 20 {
				continue
			}
			seen[key] = true
			k.Depth = depth
			out = append(out, k)
			walk(key, depth+1)
		}
	}
	walk("", 0)
	return out
}

// expandSelection adds every group under each selected one. Names not in the
// list (Tally not read yet, or since renamed) are kept as they are.
func expandSelection(selected []string, list []tallyListItem) []string {
	children := map[string][]string{}
	for _, it := range list {
		p := strings.ToLower(it.Parent)
		children[p] = append(children[p], it.Name)
	}
	out := []string{}
	seen := map[string]bool{}
	var add func(name string, depth int)
	add = func(name string, depth int) {
		key := strings.ToLower(strings.TrimSpace(name))
		if key == "" || seen[key] || depth > 20 {
			return
		}
		seen[key] = true
		out = append(out, strings.TrimSpace(name))
		for _, c := range children[key] {
			add(c, depth+1)
		}
	}
	for _, s := range selected {
		add(s, 0)
	}
	return out
}

// POST /v1/sync/tally-lists (connector)
// {company_id, ledger_groups:[{name,parent}], stock_groups:[...], godowns:[...]};
// a list left out is kept as it was.
func (s *Server) handleTallyLists(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CompanyID    string          `json:"company_id"`
		LedgerGroups []tallyListItem `json:"ledger_groups"`
		StockGroups  []tallyListItem `json:"stock_groups"`
		Godowns      []tallyListItem `json:"godowns"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "lists required")
		return
	}
	companyID, ok := s.resolveAgentCompany(r, in.CompanyID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid agent token")
		return
	}
	lists := map[string][]tallyListItem{"LEDGER_GROUP": in.LedgerGroups, "STOCK_GROUP": in.StockGroups, "GODOWN": in.Godowns}
	err := s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		for kind, items := range lists {
			if items == nil {
				continue
			}
			if len(items) > 5000 {
				return inputError{"too many entries in " + kind}
			}
			if err := saveTallyList(r.Context(), tx, companyID, kind, items); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// POST /v1/tdl/sync/tally-list?kind=ledger_groups|stock_groups|godowns (add-on)
// Body as TallyPrime sends a repeated line: {"data":{"rec":[{name,parent},...]}}.
func (s *Server) handleTDLTallyList(w http.ResponseWriter, r *http.Request) {
	companyID, ok := tdlAgentCompany(s, w, r)
	if !ok {
		return
	}
	kind, ok := tallyListKinds[r.URL.Query().Get("kind")]
	if !ok {
		writeError(w, http.StatusBadRequest, "kind must be ledger_groups, stock_groups or godowns")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	var in struct {
		Data struct {
			Rec []tallyListItem `json:"rec"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if len(in.Data.Rec) > 5000 {
		writeError(w, http.StatusBadRequest, "too many entries")
		return
	}
	err = s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		return saveTallyList(r.Context(), tx, companyID, kind, in.Data.Rec)
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": "Yes", "count": len(in.Data.Rec)})
}

// POST /v1/tdl/sync/figures?kind=balances|stock (add-on)
// What every customer owes and every item's stock, sent whole each run as
// {"data":{"rec":[{guid,name,closing},...]}}: a new invoice changes a balance
// without changing the ledger, so the ledger stream never carries it. Debits
// come negative ("-2,756.80"), stock as Tally writes it ("50 bag").
func (s *Server) handleTDLFigures(w http.ResponseWriter, r *http.Request) {
	companyID, ok := tdlAgentCompany(s, w, r)
	if !ok {
		return
	}
	stream := map[string]string{"balances": "BALANCE", "stock": "STOCK"}[r.URL.Query().Get("kind")]
	if stream == "" {
		writeError(w, http.StatusBadRequest, "kind must be balances or stock")
		return
	}
	var in struct {
		Data struct {
			Rec []struct {
				GUID    string `json:"guid"`
				Name    string `json:"name"`
				Closing string `json:"closing"`
			} `json:"rec"`
		} `json:"data"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if len(in.Data.Rec) > 20000 {
		writeError(w, http.StatusBadRequest, "too many entries")
		return
	}
	updated := 0
	err := s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		for _, rec := range in.Data.Rec {
			name := strings.TrimSpace(rec.Name)
			if name == "" && rec.GUID == "" {
				continue
			}
			snap := map[string]any{"name": name, "closing": strings.TrimSpace(rec.Closing)}
			if stream == "BALANCE" {
				amount, ok := tdlNum(rec.Closing)
				if !ok {
					continue // not a figure we can read: keep the last one
				}
				snap["amount"] = amount
			}
			id, err := applyTallyFigure(r.Context(), tx, companyID, syncPullDelta{StreamName: stream, TallyRemoteID: strings.TrimSpace(rec.GUID)}, snap)
			if err != nil {
				return err
			}
			if id != "" {
				updated++
			}
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": "Yes", "count": len(in.Data.Rec), "updated": updated})
}

// GET /v1/tally/lists (admins): the three lists in tree order.
func (s *Server) handleTallyListsGet(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var out map[string][]tallyListItem
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var err error
		out, err = loadTallyLists(r.Context(), tx, claims.CompanyID)
		return err
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// tallyReadPeriod is the period the connector and the add-on ask Tally for:
// from 1 April of last financial year to today, India time, written as Tally
// reads dates ("1-Apr-2025"). Tally otherwise answers for whatever year it has
// loaded, which can be a past one. Each side starts later if its books do.
func tallyReadPeriod(now time.Time) (from, to string) {
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		loc = time.FixedZone("IST", 5*3600+1800)
	}
	now = now.In(loc)
	y := now.Year() - 1
	if now.Month() < time.April {
		y--
	}
	return time.Date(y, time.April, 1, 0, 0, 0, 0, loc).Format("2-Jan-2006"), now.Format("2-Jan-2006")
}

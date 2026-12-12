package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
	"github.com/orderbeat/backend-api/backend/internal/units"
)

// Master sync (roadmap item 3): customers and items created in OrderBeat are
// sent to the LAN agent, which creates them in Tally before any order that uses
// them. See db/migrations/020_master_outbox.sql for the status values.

const (
	tallyInTally       = "IN_TALLY"
	tallyPending       = "PENDING_TALLY"
	tallyNeedsApproval = "NEEDS_APPROVAL"
	tallyFailed        = "FAILED"
)

// gstStateNames maps GST state codes to the state names Tally expects.
var gstStateNames = map[string]string{
	"01": "Jammu & Kashmir", "02": "Himachal Pradesh", "03": "Punjab", "04": "Chandigarh",
	"05": "Uttarakhand", "06": "Haryana", "07": "Delhi", "08": "Rajasthan", "09": "Uttar Pradesh",
	"10": "Bihar", "11": "Sikkim", "12": "Arunachal Pradesh", "13": "Nagaland", "14": "Manipur",
	"15": "Mizoram", "16": "Tripura", "17": "Meghalaya", "18": "Assam", "19": "West Bengal",
	"20": "Jharkhand", "21": "Odisha", "22": "Chhattisgarh", "23": "Madhya Pradesh", "24": "Gujarat",
	"26": "Dadra & Nagar Haveli and Daman & Diu", "27": "Maharashtra", "29": "Karnataka", "30": "Goa",
	"31": "Lakshadweep", "32": "Kerala", "33": "Tamil Nadu", "34": "Puducherry",
	"35": "Andaman & Nicobar Islands", "36": "Telangana", "37": "Andhra Pradesh", "38": "Ladakh",
}

// outboxMaster is one customer or item for the agent to create in Tally.
type outboxMaster struct {
	Kind        string   `json:"kind"` // LEDGER | STOCK_ITEM
	ID          string   `json:"id"`
	Action      string   `json:"action"`               // Create | Alter
	TallyName   string   `json:"tally_name,omitempty"` // name in Tally today (Alter)
	ChangedAt   string   `json:"changed_at,omitempty"` // echo in the ack
	Name        string   `json:"name"`
	Parent      string   `json:"parent"` // ledger group or stock group
	Phone       string   `json:"phone,omitempty"`
	GSTIN       string   `json:"gstin,omitempty"`
	StateName   string   `json:"state_name,omitempty"`
	Address     []string `json:"address,omitempty"`
	CreditLimit float64  `json:"credit_limit,omitempty"`
	Pincode     string   `json:"pincode,omitempty"`
	Email       string   `json:"email,omitempty"`
	Contact     string   `json:"contact_person,omitempty"`
	PAN         string   `json:"pan,omitempty"`
	RegType     string   `json:"gst_registration_type,omitempty"` // REGULAR | COMPOSITION | UNREGISTERED
	// Items
	HSNCode     string   `json:"hsn_code,omitempty"`
	GSTRate     float64  `json:"gst_rate,omitempty"`
	BaseUnit    string   `json:"base_unit,omitempty"`
	AltUnit     string   `json:"alt_unit,omitempty"`
	Denominator float64  `json:"denominator,omitempty"` // "Where Denominator BaseUnit = Conversion AltUnit"
	Conversion  float64  `json:"conversion,omitempty"`
	Rate        float64  `json:"rate,omitempty"` // standard selling price per RateUnit
	RateUnit    string   `json:"rate_unit,omitempty"`
	Units       []string `json:"units,omitempty"` // simple units to create first if missing
	// Compound units to create, innermost first, for items with three or more
	// units; BaseUnit is then the outermost one ("Case of 12 Box of 12 Pcs").
	CompoundUnits []units.TallyUnit `json:"compound_units,omitempty"`
	// Custom Tally fields (UDFs) to write; see tally_fields.go.
	Fields []outboxTallyField `json:"fields,omitempty"`
}

// loadPendingMasters returns masters waiting for Tally: customers first, then
// items, because orders need both and items need their units and group.
func loadPendingMasters(ctx context.Context, tx pgx.Tx, companyID string) ([]outboxMaster, error) {
	out := []outboxMaster{}
	rows, err := tx.Query(ctx, `
		SELECT id::text, name, ledger_group, COALESCE(phone,''), COALESCE(gstin,''), state_code,
		       city_name, area_name, credit_limit::float8, COALESCE(tally_name,''),
		       COALESCE(to_char(app_changed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),''),
		       COALESCE(address_line1,''), COALESCE(address_line2,''), COALESCE(pincode,''),
		       COALESCE(email,''), COALESCE(contact_person,''), COALESCE(pan,''), COALESCE(gst_registration_type,'')
		FROM parties WHERE company_id = $1 AND tally_status = 'PENDING_TALLY'
		ORDER BY created_at ASC LIMIT 50
	`, companyID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m outboxMaster
		var state, city, area, a1, a2 string
		if err := rows.Scan(&m.ID, &m.Name, &m.Parent, &m.Phone, &m.GSTIN, &state, &city, &area, &m.CreditLimit, &m.TallyName, &m.ChangedAt,
			&a1, &a2, &m.Pincode, &m.Email, &m.Contact, &m.PAN, &m.RegType); err != nil {
			rows.Close()
			return nil, err
		}
		m.Kind = "LEDGER"
		m.Action = masterAction(m.TallyName)
		m.StateName = gstStateNames[state]
		m.Address = ledgerAddress(a1, a2, area, city)
		out = append(out, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	type pendingItem struct {
		m      outboxMaster
		itemID string
	}
	var items []pendingItem
	iRows, err := tx.Query(ctx, `
		SELECT id::text, name, stock_group, COALESCE(hsn_code,''), gst_rate::float8, wholesale_rate::float8,
		       COALESCE(tally_name,''),
		       COALESCE(to_char(app_changed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),'')
		FROM stock_items WHERE company_id = $1 AND tally_status = 'PENDING_TALLY'
		ORDER BY created_at ASC LIMIT 50
	`, companyID)
	if err != nil {
		return nil, err
	}
	for iRows.Next() {
		var p pendingItem
		if err := iRows.Scan(&p.itemID, &p.m.Name, &p.m.Parent, &p.m.HSNCode, &p.m.GSTRate, &p.m.Rate, &p.m.TallyName, &p.m.ChangedAt); err != nil {
			iRows.Close()
			return nil, err
		}
		p.m.Kind = "STOCK_ITEM"
		p.m.Action = masterAction(p.m.TallyName)
		p.m.ID = p.itemID
		items = append(items, p)
	}
	iRows.Close()
	if err := iRows.Err(); err != nil {
		return nil, err
	}
	for _, p := range items {
		info, err := loadItemUnits(ctx, tx, p.itemID)
		if err != nil {
			return nil, err
		}
		m := p.m
		m.BaseUnit = info.Ladder.Base
		m.RateUnit = info.RateUnit
		m.Units = []string{info.Ladder.Base}
		// Three or more units: Tally holds them as one compound base unit.
		if m.TallyName == "" && len(info.Ladder.Units) >= 3 {
			masters, err := loadTallyUnits(ctx, tx, companyID)
			if err != nil {
				return nil, err
			}
			chain, top := info.Ladder.CompoundChain(masters)
			m.CompoundUnits, m.BaseUnit = chain, top
			m.Units = nil
			for _, u := range info.Ladder.Units {
				m.Units = append(m.Units, u.Name)
			}
			out = append(out, m)
			continue
		}
		// Tally items carry a base unit and at most one alternate unit. Use the
		// rate unit (usually Box) when it differs from the base, else the largest.
		alt := info.Ladder.Units[0]
		if u, ok := info.Ladder.Find(info.RateUnit); ok && !strings.EqualFold(u.Name, info.Ladder.Base) {
			alt = u
		}
		if !strings.EqualFold(alt.Name, info.Ladder.Base) {
			m.AltUnit = alt.Name
			// Tally: "Where Denominator <base> = Conversion <alt>", so a Box of
			// 12 Pcs is 12 = 1.
			m.Denominator = alt.Factor
			m.Conversion = 1
			m.Units = append(m.Units, alt.Name)
		}
		out = append(out, m)
	}
	return out, addOutgoingFields(ctx, tx, out)
}

func masterAction(tallyName string) string {
	if tallyName != "" {
		return "Alter"
	}
	return "Create"
}

// voucherReadyForTallySQL is a filter for vouchers whose customer and items all
// exist in Tally; other vouchers wait in the outbox. Expects vouchers aliased v.
const voucherReadyForTallySQL = `
	AND (v.party_id IS NULL OR EXISTS (
		SELECT 1 FROM parties mp WHERE mp.id = v.party_id AND mp.tally_status = 'IN_TALLY'))
	AND NOT EXISTS (
		SELECT 1 FROM voucher_lines mvl JOIN stock_items msi ON msi.id = mvl.item_id
		WHERE mvl.voucher_id = v.id AND msi.tally_status <> 'IN_TALLY')
	AND (v.order_id IS NULL OR EXISTS ( -- an invoice follows its order
		SELECT 1 FROM vouchers mo WHERE mo.id = v.order_id AND mo.sync_status IN ('SYNCED', 'LOCAL_ONLY')))`

// isTallyDuplicate reports a Tally error that means the master already exists,
// which for us means "link to it", not a failure.
func isTallyDuplicate(detail string) bool {
	low := strings.ToLower(detail)
	return strings.Contains(low, "already exists") || strings.Contains(low, "duplicate")
}

// handleMasterAck records the agent's result for one master.
// POST /v1/sync/masters/ack {kind, id, status: SYNCED|FAILED, remote_id, error_detail}
func (s *Server) handleMasterAck(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CompanyID   string `json:"company_id"`
		Kind        string `json:"kind"`
		ID          string `json:"id"`
		Status      string `json:"status"`
		RemoteID    string `json:"remote_id"`
		ErrorDetail string `json:"error_detail"`
		ChangedAt   string `json:"changed_at"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.ID == "" {
		writeError(w, http.StatusBadRequest, "kind, id and status required")
		return
	}
	companyID, ok := s.resolveAgentCompany(r, in.CompanyID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid agent token")
		return
	}
	table := ""
	switch strings.ToUpper(in.Kind) {
	case "LEDGER":
		table = "parties"
	case "STOCK_ITEM":
		table = "stock_items"
	default:
		writeError(w, http.StatusBadRequest, "kind must be LEDGER or STOCK_ITEM")
		return
	}
	status, errText := tallyInTally, ""
	updated := false
	err := s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		var cur, tallyName string
		// table is one of two constants above, never user input.
		if err := tx.QueryRow(r.Context(), `SELECT tally_status, COALESCE(tally_name,'') FROM `+table+` WHERE id = $1`, in.ID).Scan(&cur, &tallyName); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		}
		if cur != tallyPending {
			return nil // already settled (e.g. linked by a pull); nothing to do
		}
		updated = true
		// "Already exists" on a create means it is in Tally: link it. On an
		// alter (rename) it means the new name is taken: a real failure.
		if !strings.EqualFold(in.Status, "SYNCED") && !(tallyName == "" && isTallyDuplicate(in.ErrorDetail)) {
			status, errText = tallyFailed, strings.TrimSpace(in.ErrorDetail)
			if errText == "" {
				errText = "Tally rejected this master"
			}
		}
		if status == tallyFailed {
			_, err := tx.Exec(r.Context(), `UPDATE `+table+` SET tally_status = 'FAILED', tally_error = $2 WHERE id = $1`, in.ID, errText)
			return err
		}
		if in.RemoteID != "" {
			if _, err := tx.Exec(r.Context(), `UPDATE `+table+` SET tally_guid = $2 WHERE id = $1`, in.ID, in.RemoteID); err != nil {
				return err
			}
		}
		if table == "stock_items" && tallyName == "" {
			if err := recordCompoundUnits(r.Context(), tx, companyID, in.ID); err != nil {
				return err
			}
		}
		if err := markMasterSyncedToTally(r.Context(), tx, table, in.ID, in.ChangedAt); err != nil {
			return err
		}
		return tx.QueryRow(r.Context(), `SELECT tally_status FROM `+table+` WHERE id = $1`, in.ID).Scan(&status)
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": in.ID, "tally_status": status, "updated": updated})
}

// handleMasterTallyAction lets back-office users approve a rep-created customer
// or retry a master Tally refused (after fixing it).
// POST /v1/parties/{id}/tally {action: approve|retry}, POST /v1/items/{id}/tally {action: retry}
func (s *Server) handleMasterTallyAction(table string) authedHandler {
	return func(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
		id := r.PathValue("id")
		var in struct {
			Action string `json:"action"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		from := ""
		switch strings.ToLower(in.Action) {
		case "approve":
			from = tallyNeedsApproval
		case "retry":
			from = tallyFailed
		default:
			writeError(w, http.StatusBadRequest, "action must be approve or retry")
			return
		}
		var name string
		err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			if err := tx.QueryRow(r.Context(), `
				UPDATE `+table+` SET tally_status = 'PENDING_TALLY', tally_error = NULL
				WHERE id = $1 AND tally_status = $2 RETURNING name
			`, id, from).Scan(&name); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return errNotInState
				}
				return err
			}
			return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "MASTER_TALLY_"+strings.ToUpper(in.Action), strings.ToUpper(table), id, map[string]any{"name": name})
		})
		if errors.Is(err, errNotInState) {
			writeError(w, http.StatusConflict, "nothing to "+strings.ToLower(in.Action)+" for this record")
			return
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "name": name, "tally_status": tallyPending})
	}
}

var errNotInState = errors.New("record is not in the expected state")

// findByName returns the id of a party or item with the same name (any case),
// so creating "sharma stores" when "Sharma Stores" exists links instead of duplicating.
func findByName(ctx context.Context, tx pgx.Tx, table, name string) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `SELECT id::text FROM `+table+` WHERE lower(name) = lower($1) LIMIT 1`, strings.TrimSpace(name)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// newCustomerStatus decides where a newly created customer starts.
func newCustomerStatus(ctx context.Context, tx pgx.Tx, companyID, role string) string {
	if role == RoleAdmin || role == RoleSalesMgr || role == RoleAccountant {
		return tallyPending
	}
	var requireApproval bool
	_ = tx.QueryRow(ctx, `SELECT COALESCE(require_customer_approval, FALSE) FROM company_policies WHERE company_id = $1`, companyID).Scan(&requireApproval)
	if requireApproval {
		return tallyNeedsApproval
	}
	return tallyPending
}

// recordCompoundUnits remembers the compound units a new item was created with
// in Tally, so quantities are written back in that unit.
func recordCompoundUnits(ctx context.Context, tx pgx.Tx, companyID, itemID string) error {
	info, err := loadItemUnits(ctx, tx, itemID)
	if err != nil || len(info.Ladder.Units) < 3 {
		return err
	}
	masters, err := loadTallyUnits(ctx, tx, companyID)
	if err != nil {
		return err
	}
	chain, top := info.Ladder.CompoundChain(masters)
	for _, u := range info.Ladder.Units {
		if _, err := tx.Exec(ctx, `
			INSERT INTO tally_units (company_id, name, is_simple) VALUES ($1,$2,TRUE) ON CONFLICT (company_id, name) DO NOTHING
		`, companyID, u.Name); err != nil {
			return err
		}
	}
	for _, c := range chain {
		if _, err := tx.Exec(ctx, `
			INSERT INTO tally_units (company_id, name, is_simple, first_unit, second_unit, conversion)
			VALUES ($1,$2,FALSE,$3,$4,$5) ON CONFLICT (company_id, name) DO NOTHING
		`, companyID, c.Name, c.First, c.Second, c.Conversion); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE stock_items SET tally_base_units = $2 WHERE id = $1`, itemID, top)
	return err
}

// ledgerAddress gives the Tally address lines: the street lines, then area and
// city (an area or city already written in a street line is not repeated).
func ledgerAddress(line1, line2, area, city string) []string {
	var out []string
	seen := ""
	for _, a := range []string{line1, line2, area, city} {
		a = strings.TrimSpace(a)
		if a == "" || strings.Contains(strings.ToLower(seen), strings.ToLower(a)) {
			continue
		}
		out = append(out, a)
		seen += " " + a
	}
	return out
}

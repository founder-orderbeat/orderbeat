package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
)

// Order fields: what a company asks for on its orders beyond the usual, such
// as a vehicle number. A field may also hold an order back: "when Discount is
// above 5, send for approval".

const maxOrderFields = 20

type orderField struct {
	ID         string   `json:"id"`
	Label      string   `json:"label"`
	Kind       string   `json:"kind"` // TEXT | NUMBER | DATE | YESNO | LIST
	Options    []string `json:"options"`
	Required   bool     `json:"required"`
	OfficeOnly bool     `json:"office_only"`
	OnPrint    bool     `json:"on_print"`
	RuleOp     string   `json:"rule_op"` // "" | IS | ABOVE
	RuleValue  string   `json:"rule_value"`
	RuleAction string   `json:"rule_action"` // APPROVAL | BLOCK
	TallyName  string   `json:"tally_name"`
	TallyMode  string   `json:"tally_mode"` // OFF | FROM_TALLY | TO_TALLY | BOTH
	// Where it is filled in: ORDER (default), LINE (each order line), PAYMENT
	// or INVOICE. Fixed once made. Only order and invoice fields sync with
	// Tally, and only order and line fields have rules.
	AppliesTo string `json:"applies_to"`
	archived  bool
}

// orderFieldsTrusted marks an order OrderBeat places itself (a shop's reorder
// link, an edited order): nobody can be asked for a missing field.
type orderFieldsTrusted struct{}

func trustOrderFields(ctx context.Context) context.Context {
	return context.WithValue(ctx, orderFieldsTrusted{}, true)
}

// loadOrderFields returns every field, removed ones included.
func loadOrderFields(ctx context.Context, tx pgx.Tx) ([]orderField, error) {
	rows, err := tx.Query(ctx, `SELECT id::text, label, kind, options, required, office_only, on_print, rule_op, rule_value, rule_action, archived, tally_name, tally_mode, applies_to
		FROM order_fields ORDER BY sort_order, created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []orderField
	for rows.Next() {
		f := orderField{}
		var opts []byte
		if err := rows.Scan(&f.ID, &f.Label, &f.Kind, &opts, &f.Required, &f.OfficeOnly, &f.OnPrint, &f.RuleOp, &f.RuleValue, &f.RuleAction, &f.archived, &f.TallyName, &f.TallyMode, &f.AppliesTo); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(opts, &f.Options)
		if f.Options == nil {
			f.Options = []string{}
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// on reports whether the field is filled in on kind (ORDER, LINE or PAYMENT).
func (f orderField) on(kind string) bool {
	return f.AppliesTo == kind || (f.AppliesTo == "" && kind == "ORDER")
}

// orderFieldsOf is the list a person fills in on kind.
func orderFieldsOf(all []orderField, role, kind string) []orderField {
	out := []orderField{}
	for _, f := range orderFieldsFor(all, role) {
		if f.on(kind) {
			out = append(out, f)
		}
	}
	return out
}

// orderFieldsFor is the list a person fills in, of every kind.
func orderFieldsFor(all []orderField, role string) []orderField {
	out := []orderField{}
	for _, f := range all {
		if !f.archived && !(f.OfficeOnly && role == RoleFieldRep) {
			out = append(out, f)
		}
	}
	return out
}

func (f orderField) clean(v string) (string, error) {
	v = clip(strings.TrimSpace(v), 200)
	if v == "" {
		return "", nil
	}
	switch f.Kind {
	case "NUMBER":
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || n != n || n > 1e12 || n < -1e12 {
			return "", inputError{f.Label + " must be a number"}
		}
		v = strconv.FormatFloat(n, 'f', -1, 64)
	case "DATE":
		if _, err := time.Parse("2006-01-02", v); err != nil {
			return "", inputError{f.Label + " must be a date"}
		}
	case "YESNO":
		if v != "Yes" && v != "No" {
			return "", inputError{f.Label + " must be Yes or No"}
		}
	case "LIST":
		if !slices.Contains(f.Options, v) {
			return "", inputError{f.Label + ": choose one from the list"}
		}
	}
	return v, nil
}

func (f orderField) held(v string) bool {
	switch f.RuleOp {
	case "IS":
		return v != "" && strings.EqualFold(v, f.RuleValue)
	case "ABOVE":
		n, err := strconv.ParseFloat(v, 64)
		limit, err2 := strconv.ParseFloat(f.RuleValue, 64)
		return err == nil && err2 == nil && n > limit
	}
	return false
}

// orderFieldValues checks the values sent with an order. heldBy names the
// fields that send it for approval.
func orderFieldValues(ctx context.Context, tx pgx.Tx, role string, sent map[string]string) (values []byte, heldBy []string, err error) {
	return checkFieldValues(ctx, tx, role, "ORDER", sent, true)
}

// checkFieldValues checks the values sent for one kind of field. Required ones are
// only insisted on when asked: an app too old to show line fields sends none.
func checkFieldValues(ctx context.Context, tx pgx.Tx, role, kind string, sent map[string]string, insist bool) (values []byte, heldBy []string, err error) {
	all, err := loadOrderFields(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	trusted, _ := ctx.Value(orderFieldsTrusted{}).(bool)
	fields := orderFieldsFor(all, role)
	if trusted {
		fields = all
	}
	keep := map[string]string{}
	for _, f := range fields {
		if !f.on(kind) {
			continue
		}
		v, err := f.clean(sent[f.ID])
		if err != nil {
			if trusted {
				continue
			}
			return nil, nil, err
		}
		if v == "" {
			if f.Required && !trusted && insist {
				return nil, nil, inputError{f.Label + " is required"}
			}
			continue
		}
		keep[f.ID] = v
		if f.archived || !f.held(v) {
			continue
		}
		if f.RuleAction == "BLOCK" {
			return nil, nil, inputError{"This order cannot be placed: " + f.Label + " is " + v}
		}
		heldBy = append(heldBy, f.Label)
	}
	values, err = json.Marshal(keep)
	return values, heldBy, err
}

// viewOrderFields turns stored values into what a voucher shows.
func viewOrderFields(ctx context.Context, tx pgx.Tx, role string, raw []byte) ([]map[string]any, error) {
	vals := map[string]string{}
	_ = json.Unmarshal(raw, &vals)
	out := []map[string]any{}
	if len(vals) == 0 {
		return out, nil
	}
	all, err := loadOrderFields(ctx, tx)
	if err != nil {
		return nil, err
	}
	for _, f := range all {
		if v := vals[f.ID]; v != "" && !(f.OfficeOnly && role == RoleFieldRep) {
			out = append(out, map[string]any{"label": f.Label, "value": v, "on_print": f.OnPrint})
		}
	}
	return out, nil
}

// handleOrderFields: GET /v1/order-fields (what to fill in) and PUT (admin) the
// whole list. A field left out is removed; orders that have it still show it.
func (s *Server) handleOrderFields(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		Fields []orderField `json:"fields"`
	}
	put := r.Method == http.MethodPut
	if put {
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json")
			return
		}
		if msg := checkOrderFields(in.Fields); msg != "" {
			writeError(w, http.StatusBadRequest, msg)
			return
		}
	}
	var fields []orderField
	out := map[string]any{}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		ctx := r.Context()
		if put {
			if _, err := s.ensureWritableCompany(r, tx, claims.CompanyID); err != nil {
				return statusError{http.StatusForbidden, err.Error()}
			}
			if err := checkOrderFieldSync(ctx, tx, in.Fields); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE order_fields SET archived = TRUE WHERE company_id = $1`, claims.CompanyID); err != nil {
				return err
			}
			for i, f := range in.Fields {
				opts, _ := json.Marshal(f.Options)
				id := f.ID
				if _, err := uuid.Parse(id); err != nil {
					id = uuid.NewString()
				}
				// The kind is fixed once made: orders already hold values of it.
				if _, err := tx.Exec(ctx, `
					INSERT INTO order_fields (id, company_id, label, kind, options, required, office_only, on_print, rule_op, rule_value, rule_action, sort_order, tally_name, tally_mode, applies_to)
					VALUES ($1,$2,$3,$4,$5::jsonb,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
					ON CONFLICT (id) DO UPDATE SET label = EXCLUDED.label, options = EXCLUDED.options, required = EXCLUDED.required,
						office_only = EXCLUDED.office_only, on_print = EXCLUDED.on_print, rule_op = EXCLUDED.rule_op, rule_value = EXCLUDED.rule_value,
						rule_action = EXCLUDED.rule_action, sort_order = EXCLUDED.sort_order, tally_name = EXCLUDED.tally_name, tally_mode = EXCLUDED.tally_mode, archived = FALSE
					WHERE order_fields.company_id = EXCLUDED.company_id
				`, id, claims.CompanyID, f.Label, f.Kind, string(opts), f.Required, f.OfficeOnly, f.OnPrint, f.RuleOp, f.RuleValue, f.RuleAction, i, f.TallyName, f.TallyMode, f.AppliesTo); err != nil {
					return err
				}
			}
			if err := db.LogAudit(ctx, tx, claims.CompanyID, claims.UserID, "ORDER_FIELDS_CHANGED", "COMPANY", claims.CompanyID, map[string]any{"fields": len(in.Fields)}); err != nil {
				return err
			}
		}
		all, err := loadOrderFields(ctx, tx)
		if err != nil {
			return err
		}
		fields = orderFieldsFor(all, claims.Role)
		if claims.Role == RoleAdmin {
			found, err := loadTallyOrderFields(ctx, tx)
			out["tally_fields"] = found
			return err
		}
		return nil
	})
	if err != nil {
		s.statusErr(w, r, err)
		return
	}
	out["fields"] = fields
	writeJSON(w, http.StatusOK, out)
}

func checkOrderFields(fields []orderField) string {
	if len(fields) > maxOrderFields {
		return "at most " + strconv.Itoa(maxOrderFields) + " fields"
	}
	seen := map[string]bool{}
	for i := range fields {
		f := &fields[i]
		f.Label = clip(strings.TrimSpace(f.Label), 60)
		if f.Label == "" {
			return "every field needs a name"
		}
		if seen[strings.ToLower(f.Label)] {
			return "two fields are called " + f.Label
		}
		seen[strings.ToLower(f.Label)] = true
		if !slices.Contains([]string{"TEXT", "NUMBER", "DATE", "YESNO", "LIST"}, f.Kind) {
			return f.Label + ": unknown type"
		}
		opts := []string{}
		for _, o := range f.Options {
			if o = clip(strings.TrimSpace(o), 60); o != "" && f.Kind == "LIST" && !slices.Contains(opts, o) && len(opts) < 100 {
				opts = append(opts, o)
			}
		}
		f.Options = opts
		if f.Kind == "LIST" && len(opts) == 0 {
			return f.Label + ": add at least one choice"
		}
		f.RuleValue = clip(strings.TrimSpace(f.RuleValue), 60)
		switch {
		case f.RuleOp == "":
			f.RuleValue = ""
		case f.RuleOp == "ABOVE":
			if _, err := strconv.ParseFloat(f.RuleValue, 64); err != nil || f.Kind != "NUMBER" {
				return f.Label + ": the rule needs a number"
			}
		case f.RuleOp == "IS" && f.RuleValue != "":
			v, err := f.clean(f.RuleValue)
			if err != nil {
				return err.Error()
			}
			f.RuleValue = v
		default:
			return f.Label + ": the rule is not complete"
		}
		switch f.AppliesTo {
		case "":
			f.AppliesTo = "ORDER"
		case "ORDER", "LINE", "PAYMENT", "INVOICE":
		default:
			return f.Label + ": choose where it is filled in"
		}
		if (f.AppliesTo == "PAYMENT" || f.AppliesTo == "INVOICE") && f.RuleOp != "" {
			return f.Label + ": only orders are held back by a field"
		}
		if (f.AppliesTo == "LINE" || f.AppliesTo == "PAYMENT") && f.TallyMode != "" && f.TallyMode != "OFF" {
			return f.Label + ": only fields on orders and invoices are kept in Tally"
		}
		if f.RuleAction == "" {
			f.RuleAction = "APPROVAL"
		}
		if f.RuleAction != "APPROVAL" && f.RuleAction != "BLOCK" {
			return f.Label + ": unknown rule"
		}
	}
	return ""
}

// orderFieldError is the HTTP status for an error from orderFieldValues, 0 for a server fault.
func orderFieldError(err error) int {
	var ie inputError
	if errors.As(err, &ie) {
		return http.StatusUnprocessableEntity
	}
	return 0
}

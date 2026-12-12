package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
	"github.com/orderbeat/backend-api/backend/internal/tdlver"
)

// Tally Fields: which fields a company exchanges with Tally, beyond the core
// ones (name, group, GST, rate...) that always sync. Each is Off, From Tally,
// To Tally or Both ways, per company, changed at any time from the web app.
//
//   - Standard fields are in stdTallyFields below.
//   - Custom fields are the company's own Tally fields (TDL "UDFs"). They are
//     found by the LAN connector or typed in, and fill either one of
//     OrderBeat's own fields or an "extra field" kept in extra_fields JSONB.
//
// Values go through the same merge as the core fields (master_merge.go).

const (
	modeOff  = "OFF"
	modeFrom = "FROM_TALLY"
	modeTo   = "TO_TALLY"
	modeBoth = "BOTH"
)

const maxCustomFieldsOn = 40

type stdTallyField struct {
	Key     string
	Entity  string // CUSTOMER | ITEM
	Label   string
	Tally   string // what Tally calls it on screen
	Fetch   string // method the connector fetches
	Tag     string // XML tag holding the value, when not Fetch
	Columns []string
	Modes   []string
	Default string
	NoAddon bool // the Tally add-on does not send it
}

// extraStd is one of Tally's own fields OrderBeat only shows, kept in extra_fields.
func extraStd(entity, key, label, tally, fetch, tag string) stdTallyField {
	return stdTallyField{Key: key, Entity: entity, Label: label, Tally: tally, Fetch: fetch, Tag: tag,
		Columns: []string{"extra.std." + entity + "." + key}, Modes: []string{modeOff, modeFrom}, Default: modeOff, NoAddon: true}
}

var stdTallyFields = []stdTallyField{
	{Key: "address", Entity: "CUSTOMER", Label: "Address", Tally: "Mailing address", Fetch: "ADDRESS", Columns: []string{"address_line1", "address_line2"}, Modes: []string{modeOff, modeFrom, modeTo, modeBoth}, Default: modeBoth},
	{Key: "pincode", Entity: "CUSTOMER", Label: "PIN code", Tally: "Pincode", Fetch: "PINCODE", Columns: []string{"pincode"}, Modes: []string{modeOff, modeFrom, modeTo, modeBoth}, Default: modeBoth},
	{Key: "email", Entity: "CUSTOMER", Label: "Email", Tally: "E-mail", Fetch: "EMAIL", Columns: []string{"email"}, Modes: []string{modeOff, modeFrom, modeTo, modeBoth}, Default: modeTo},
	{Key: "contact_person", Entity: "CUSTOMER", Label: "Contact person", Tally: "Contact person", Fetch: "LEDGERCONTACT", Columns: []string{"contact_person"}, Modes: []string{modeOff, modeFrom, modeTo, modeBoth}, Default: modeTo},
	{Key: "pan", Entity: "CUSTOMER", Label: "PAN", Tally: "PAN/IT No.", Fetch: "INCOMETAXNUMBER", Columns: []string{"pan"}, Modes: []string{modeOff, modeFrom, modeTo, modeBoth}, Default: modeTo},
	{Key: "credit_days", Entity: "CUSTOMER", Label: "Credit days", Tally: "Default credit period", Fetch: "BILLCREDITPERIOD", Columns: []string{"credit_days"}, Modes: []string{modeOff, modeFrom}, Default: modeOff},
	extraStd("CUSTOMER", "landline", "Landline", "Phone no.", "LEDGERPHONE", ""),
	extraStd("CUSTOMER", "country", "Country", "Country", "COUNTRYNAME", ""),
	{Key: "price_level", Entity: "CUSTOMER", Label: "Price list", Tally: "Price level", Fetch: "PRICELEVEL", Columns: []string{"price_list"}, Modes: []string{modeOff, modeFrom}, Default: modeFrom, NoAddon: true},
	extraStd("CUSTOMER", "opening_balance", "Opening balance", "Opening balance", "OPENINGBALANCE", ""),
	extraStd("CUSTOMER", "narration", "Notes", "Notes", "NARRATION", ""),
	{Key: "mrp", Entity: "ITEM", Label: "MRP", Tally: "MRP", Fetch: "MRPDETAILS", Tag: "MRPRATE", Columns: []string{"mrp"}, Modes: []string{modeOff, modeFrom}, Default: modeOff, NoAddon: true},
	{Key: "brand", Entity: "ITEM", Label: "Brand", Tally: "Stock category", Fetch: "CATEGORY", Columns: []string{"brand"}, Modes: []string{modeOff, modeFrom}, Default: modeOff},
	{Key: "barcode", Entity: "ITEM", Label: "Barcode", Tally: "Part no.", Fetch: "MAILINGNAME", Columns: []string{"barcode"}, Modes: []string{modeOff, modeFrom}, Default: modeOff, NoAddon: true},
	extraStd("ITEM", "description", "Description", "Description", "DESCRIPTION", ""),
	extraStd("ITEM", "opening_stock", "Opening stock", "Opening balance", "OPENINGBALANCE", ""),
	extraStd("ITEM", "opening_rate", "Opening rate", "Opening rate", "OPENINGRATE", ""),
}

// Core fields, shown on the page but not switchable.
var coreTallyFields = map[string][]string{
	"CUSTOMER": {"Name", "Group", "Mobile", "GSTIN and registration", "State", "Credit limit", "Balance due"},
	"ITEM":     {"Name", "Stock group", "Units", "HSN code", "GST rate", "Selling rate", "Cost"},
}

// customTargets are OrderBeat's own fields a custom Tally field may fill.
var customTargets = map[string][]masterField{
	"CUSTOMER": {
		{Name: "contact_person", Label: "Contact person"}, {Name: "email", Label: "Email"}, {Name: "pincode", Label: "PIN code"},
		{Name: "pan", Label: "PAN", Money: true}, {Name: "credit_days", Label: "Credit days", Numeric: true},
	},
	"ITEM": {
		{Name: "mrp", Label: "MRP", Money: true, Numeric: true}, {Name: "brand", Label: "Brand"}, {Name: "barcode", Label: "Barcode"},
	},
}

func targetField(entity, name string) (masterField, bool) {
	for _, f := range customTargets[entity] {
		if f.Name == name {
			return f, true
		}
	}
	return masterField{}, false
}

func stdField(entity, key string) (stdTallyField, bool) {
	for _, d := range stdTallyFields {
		if d.Entity == entity && d.Key == key {
			return d, true
		}
	}
	return stdTallyField{}, false
}

// tallyField is one field as the company has it set, defaults filled in.
type tallyField struct {
	ID       string   `json:"id"` // "std.<entity>.<key>" or the custom field's id
	Entity   string   `json:"entity"`
	Custom   bool     `json:"custom"`
	Label    string   `json:"label"`
	Tally    string   `json:"tally_name"`
	Target   string   `json:"target"` // custom only; "" = extra field
	Mode     string   `json:"mode"`
	Modes    []string `json:"modes"`
	Samples  []string `json:"samples"`
	Found    bool     `json:"found_in_tally"`
	Native   bool     `json:"native"` // one of Tally's own fields: read only
	Kind     string   `json:"kind"`   // custom fields kept here: TEXT | NUMBER | DATE | YESNO | LIST
	Options  []string `json:"options"`
	Required bool     `json:"required"`
	UDFType  string   `json:"-"`
	UDFIndex int      `json:"-"`
	std      stdTallyField
}

func (f tallyField) reads() bool  { return f.Mode == modeFrom || f.Mode == modeBoth }
func (f tallyField) writes() bool { return f.Mode == modeTo || f.Mode == modeBoth }

// keys are the merge keys (see masterRow.Values) the field fills.
func (f tallyField) keys() []string {
	switch {
	case !f.Custom:
		return f.std.Columns
	case f.Target != "":
		return []string{f.Target}
	default:
		return []string{"extra." + f.ID}
	}
}

func entityOf(table string) string {
	if table == "stock_items" {
		return "ITEM"
	}
	return "CUSTOMER"
}

func tableOf(entity string) string {
	if entity == "ITEM" {
		return "stock_items"
	}
	return "parties"
}

// loadTallyFields returns every field of the company (the tenant of tx).
func loadTallyFields(ctx context.Context, tx pgx.Tx) ([]tallyField, error) {
	rows, err := tx.Query(ctx, `
		SELECT id::text, entity, std_key, tally_name, label, target, mode, udf_type, udf_index, samples, found_in_tally, native, kind, options, required
		FROM tally_fields WHERE entity <> 'ORDER' ORDER BY created_at, tally_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stdMode := map[string]string{}
	var custom []tallyField
	for rows.Next() {
		var f tallyField
		var key string
		var samples, options []byte
		if err := rows.Scan(&f.ID, &f.Entity, &key, &f.Tally, &f.Label, &f.Target, &f.Mode, &f.UDFType, &f.UDFIndex, &samples, &f.Found, &f.Native, &f.Kind, &options, &f.Required); err != nil {
			return nil, err
		}
		if key != "" {
			stdMode[f.Entity+"."+key] = f.Mode
			continue
		}
		f.Custom = true
		f.Modes = []string{modeOff, modeFrom, modeTo, modeBoth}
		if f.Native {
			f.Modes = []string{modeOff, modeFrom}
		}
		f.Samples, f.Options = []string{}, []string{}
		_ = json.Unmarshal(samples, &f.Samples)
		_ = json.Unmarshal(options, &f.Options)
		if f.Label == "" {
			f.Label = f.Tally
		}
		custom = append(custom, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]tallyField, 0, len(stdTallyFields)+len(custom))
	for _, d := range stdTallyFields {
		m := stdMode[d.Entity+"."+d.Key]
		if m == "" {
			m = d.Default
		}
		out = append(out, tallyField{ID: "std." + d.Entity + "." + d.Key, Entity: d.Entity, Label: d.Label, Tally: d.Tally,
			Mode: m, Modes: d.Modes, Samples: []string{}, Options: []string{}, Kind: "TEXT", Found: true, std: d})
	}
	return append(out, custom...), nil
}

// mergeFieldsFor is the list of fields to merge for a customer or item:
// the fixed ones plus whatever the company has switched on.
func mergeFieldsFor(ctx context.Context, tx pgx.Tx, table string) ([]masterField, error) {
	all, err := loadTallyFields(ctx, tx)
	if err != nil {
		return nil, err
	}
	return buildMergeFields(table, all), nil
}

func buildMergeFields(table string, all []tallyField) []masterField {
	entity := entityOf(table)
	fields := append([]masterField{}, masterFieldsFor(table)...)
	at := map[string]int{}
	for i, f := range fields {
		at[f.Name] = i
	}
	// A switchable core column goes to Tally only while its field says so.
	for _, d := range stdTallyFields {
		for _, c := range d.Columns {
			if i, ok := at[c]; ok && d.Entity == entity {
				fields[i].NoPush = true
			}
		}
	}
	for _, f := range all {
		if f.Entity != entity || f.Mode == modeOff {
			continue
		}
		for _, k := range f.keys() {
			i, ok := at[k]
			if !ok {
				mf, isTarget := targetField(entity, k)
				if !isTarget {
					mf = masterField{Name: k, Label: f.Label}
				}
				mf.NoPush, mf.Switched = true, true
				fields = append(fields, mf)
				i = len(fields) - 1
				at[k] = i
			}
			if f.Custom {
				fields[i].Switched = true
			}
			if f.writes() {
				fields[i].NoPush = false
			}
		}
	}
	return fields
}

// loadExtraValues adds the switchable columns and extra fields to row.Values.
func loadExtraValues(ctx context.Context, tx pgx.Tx, table, id string, row *masterRow) error {
	var raw []byte
	if table == "stock_items" {
		var mrp *float64
		var brand, barcode string
		if err := tx.QueryRow(ctx, `SELECT mrp::float8, COALESCE(brand,''), COALESCE(barcode,''), extra_fields, tally_name IS NOT NULL FROM stock_items WHERE id = $1`, id).
			Scan(&mrp, &brand, &barcode, &raw, &row.InTally); err != nil {
			return err
		}
		row.Values["mrp"], row.Values["brand"], row.Values["barcode"] = "", brand, barcode
		if mrp != nil {
			row.Values["mrp"] = normField(masterField{Numeric: true}, *mrp)
		}
	} else {
		var days int
		var list string
		if err := tx.QueryRow(ctx, `SELECT credit_days, COALESCE(price_list,''), extra_fields, tally_name IS NOT NULL FROM parties WHERE id = $1`, id).
			Scan(&days, &list, &raw, &row.InTally); err != nil {
			return err
		}
		row.Values["price_list"] = list
		row.Values["credit_days"] = normField(masterField{Numeric: true}, days)
	}
	extra := map[string]string{}
	_ = json.Unmarshal(raw, &extra)
	for k, v := range extra {
		row.Values["extra."+k] = v
	}
	return nil
}

func saveExtraValues(ctx context.Context, tx pgx.Tx, table, id string, v map[string]string) error {
	extra := map[string]string{}
	for k, val := range v {
		if x, ok := strings.CutPrefix(k, "extra."); ok {
			extra[x] = val
		}
	}
	raw, _ := json.Marshal(extra)
	if table == "stock_items" {
		_, err := tx.Exec(ctx, `
			UPDATE stock_items SET mrp = NULLIF($2,'')::numeric, brand = NULLIF($3,''), barcode = NULLIF($4,''),
			       extra_fields = extra_fields || $5::jsonb WHERE id = $1
		`, id, v["mrp"], v["brand"], v["barcode"], string(raw))
		return err
	}
	_, err := tx.Exec(ctx, `
		UPDATE parties SET credit_days = COALESCE(NULLIF($2,'')::numeric::int, credit_days),
		       price_list = NULLIF($4,''),
		       extra_fields = extra_fields || $3::jsonb WHERE id = $1
	`, id, v["credit_days"], string(raw), v["price_list"])
	return err
}

// cleanTallyValue tidies a value read from Tally. ok is false for one
// OrderBeat cannot hold: it is skipped, so one odd record never stops the sync.
func cleanTallyValue(key, v string) (string, bool) {
	v = clip(strings.TrimSpace(v), 500)
	num := func(max float64) (string, bool) {
		n, ok := leadingNumber(v)
		if !ok || n < 0 || n > max {
			return "", false
		}
		return normField(masterField{Numeric: true}, n), true
	}
	var err error
	switch key {
	case "mrp":
		return num(1e9)
	case "credit_days":
		return num(365)
	case "pincode":
		v, err = cleanPincode(v)
	case "email":
		v, err = cleanEmail(v)
	case "pan":
		v, err = cleanPAN(v)
	case "barcode":
		v, err = cleanBarcode(v)
	case "contact_person":
		v = clip(v, 80)
	case "price_list":
		if v = clip(v, 80); strings.Contains(strings.ToLower(v), "not applicable") {
			v = ""
		}
	case "brand":
		v = clip(v, 60)
		if strings.Contains(strings.ToLower(v), "not applicable") {
			v = "" // Tally's way of saying "no stock category"
		}
	}
	return v, err == nil
}

// leadingNumber reads the number in Tally text such as "120.00/Pcs", "1,250" or "30 Days".
func leadingNumber(s string) (float64, bool) {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(s, "₹"), "Rs."))
	end := 0
	for end < len(s) && (s[end] == '.' || (end == 0 && s[end] == '-') || (s[end] >= '0' && s[end] <= '9')) {
		end++
	}
	n, err := strconv.ParseFloat(s[:end], 64)
	return n, err == nil
}

// applyTallyFieldValues stores the switched-on fields sent with one record
// (snapshot key "fields": field id -> value). Anything else sent is ignored.
func applyTallyFieldValues(ctx context.Context, tx pgx.Tx, companyID, table, id string, sent map[string]any, strict bool, alterID int64) error {
	all, err := loadTallyFields(ctx, tx)
	if err != nil {
		return err
	}
	tally := map[string]string{}
	for _, f := range all {
		raw, ok := sent[f.ID]
		if !ok || f.Entity != entityOf(table) || !f.reads() {
			continue
		}
		if !f.Custom && f.std.Key == "address" {
			var area, city string
			if err := tx.QueryRow(ctx, `SELECT COALESCE(area_name,''), COALESCE(city_name,'') FROM parties WHERE id = $1`, id).Scan(&area, &city); err != nil {
				return err
			}
			tally["address_line1"], tally["address_line2"] = tallyAddress(fmt.Sprint(raw), area, city)
			continue
		}
		for _, k := range f.keys() {
			if v, good := cleanTallyValue(k, fmt.Sprint(raw)); good {
				tally[k] = v
			}
		}
	}
	if len(tally) == 0 {
		return nil
	}
	_, err = applyTallyToMaster(ctx, tx, companyID, table, id, tally, strict, "", alterID)
	return err
}

// outboxTallyField is a custom field to write on a Tally record.
type outboxTallyField struct {
	TallyName string `json:"tally_name"`
	UDFType   string `json:"udf_type"`
	UDFIndex  int    `json:"udf_index"`
	Value     string `json:"value"`
}

// sendsValue reports whether a switched-on field goes out with a record: always
// when Tally gets the record for the first time, otherwise only once edited in
// OrderBeat, so a value that merely differs is never overwritten. Blank never goes.
func sendsValue(f masterField, row masterRow) bool {
	return !f.NoPush && row.Values[f.Name] != "" && (!row.InTally || row.AppChanged[f.Name])
}

// addOutgoingFields applies the company's Tally Fields to the masters about to
// go out: blanks fields that are not sent, and adds custom ones that are.
func addOutgoingFields(ctx context.Context, tx pgx.Tx, out []outboxMaster) error {
	if len(out) == 0 {
		return nil
	}
	all, err := loadTallyFields(ctx, tx)
	if err != nil {
		return err
	}
	stdOn := map[string]bool{}
	customOut := map[string][]tallyField{}
	for _, f := range all {
		if f.writes() && !f.Custom {
			stdOn[f.std.Key] = true
		}
		if f.writes() && f.Custom && f.UDFIndex > 0 {
			customOut[f.Entity] = append(customOut[f.Entity], f)
		}
	}
	for i := range out {
		m := &out[i]
		table := "stock_items"
		if m.Kind == "LEDGER" {
			table = "parties"
			for key, blank := range map[string]func(){
				"address": func() { m.Address = nil }, "pincode": func() { m.Pincode = "" }, "email": func() { m.Email = "" },
				"contact_person": func() { m.Contact = "" }, "pan": func() { m.PAN = "" },
			} {
				if !stdOn[key] {
					blank()
				}
			}
		}
		fields := customOut[entityOf(table)]
		if len(fields) == 0 {
			continue
		}
		row, err := loadMasterRow(ctx, tx, table, m.ID)
		if err != nil {
			return err
		}
		for _, f := range fields {
			k := f.keys()[0]
			if sendsValue(masterField{Name: k}, row) {
				m.Fields = append(m.Fields, outboxTallyField{TallyName: f.Tally, UDFType: f.UDFType, UDFIndex: f.UDFIndex, Value: row.Values[k]})
			}
		}
	}
	return nil
}

// extraFieldView is an extra field's value on a customer or item screen.
type extraFieldView struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Value    string   `json:"value"`
	Kind     string   `json:"kind"`
	Options  []string `json:"options"`
	Required bool     `json:"required"`
}

// extraFieldViewer returns a function that turns stored extra_fields into what
// the screens show: only fields switched on, in order.
func extraFieldViewer(ctx context.Context, tx pgx.Tx, table string) (func([]byte) []extraFieldView, error) {
	all, err := loadTallyFields(ctx, tx)
	if err != nil {
		return nil, err
	}
	var on []tallyField
	for _, f := range all {
		if strings.HasPrefix(f.keys()[0], "extra.") && f.Mode != modeOff && f.Entity == entityOf(table) {
			on = append(on, f)
		}
	}
	return func(raw []byte) []extraFieldView {
		if len(on) == 0 {
			return nil
		}
		vals := map[string]string{}
		_ = json.Unmarshal(raw, &vals)
		out := make([]extraFieldView, 0, len(on))
		for _, f := range on {
			out = append(out, extraFieldView{ID: f.ID, Label: f.Label, Value: vals[f.ID], Kind: f.Kind, Options: f.Options, Required: f.Required})
		}
		return out
	}, nil
}

// extraFieldChanges reads {"extra_fields": {"<id>": "value"}} from a PATCH body.
// Only fields switched on can be changed (editMaster ignores the rest).
func extraFieldChanges(in map[string]json.RawMessage, changes map[string]string) error {
	raw, ok := in["extra_fields"]
	if !ok {
		return nil
	}
	var vals map[string]string
	if json.Unmarshal(raw, &vals) != nil {
		return inputError{"extra_fields must be text values"}
	}
	for id, v := range vals {
		changes["extra."+id] = clip(strings.TrimSpace(v), 500)
	}
	return nil
}

// checkExtraChanges checks values typed into a company's own fields against
// their type. A required one cannot be emptied. Values read from Tally are
// not checked: Tally is the record of what was entered there.
func checkExtraChanges(ctx context.Context, tx pgx.Tx, table string, changes map[string]string) error {
	var all []tallyField
	for k, v := range changes {
		id, ok := strings.CutPrefix(k, "extra.")
		if !ok {
			continue
		}
		if all == nil {
			var err error
			if all, err = loadTallyFields(ctx, tx); err != nil {
				return err
			}
		}
		for _, f := range all {
			if f.ID != id || f.Entity != entityOf(table) {
				continue
			}
			clean, err := f.asOrderField().clean(v)
			if err != nil {
				return err
			}
			if f.Required && clean == "" {
				return inputError{f.Label + " is required"}
			}
			changes[k] = clean
		}
	}
	return nil
}

// asOrderField lends a field the order fields' checks of a value.
func (f tallyField) asOrderField() orderField {
	return orderField{Label: f.Label, Kind: f.Kind, Options: f.Options}
}

// ---------------------------------------------------------------- connector --

type agentTallyField struct {
	ID     string `json:"id"`
	Entity string `json:"entity"`
	Custom bool   `json:"custom"`
	Fetch  string `json:"fetch"`
	Tag    string `json:"tag"`
}

// agentFieldConfig is the Tally Fields part of the connector's settings.
// reads says what the connector can read (see agentReads): the first time one
// that can read more calls in, it is asked to read every record again.
func agentFieldConfig(ctx context.Context, tx pgx.Tx, companyID string, reads int) (map[string]any, error) {
	if reads > agentReads {
		reads = agentReads
	}
	if reads > 1 {
		token := uuid.NewString()
		if _, err := tx.Exec(ctx, `
			INSERT INTO tally_field_state (company_id, resync_party, resync_item, reads) VALUES ($1,$2,$2,$3)
			ON CONFLICT (company_id) DO UPDATE SET resync_party = EXCLUDED.resync_party, resync_item = EXCLUDED.resync_item, reads = EXCLUDED.reads
			WHERE tally_field_state.reads < EXCLUDED.reads
		`, companyID, token, reads); err != nil {
			return nil, err
		}
	}
	all, err := loadTallyFields(ctx, tx)
	if err != nil {
		return nil, err
	}
	fields := []agentTallyField{}
	for _, f := range all {
		if !f.reads() {
			continue
		}
		a := agentTallyField{ID: f.ID, Entity: f.Entity, Custom: f.Custom && !f.Native, Fetch: f.std.Fetch, Tag: f.std.Tag}
		if f.Custom {
			a.Fetch = f.Tally
		}
		if a.Tag == "" {
			a.Tag = a.Fetch
		}
		fields = append(fields, a)
	}
	var party, item, discover string
	if err := tx.QueryRow(ctx, `SELECT resync_party, resync_item, discover FROM tally_field_state`).Scan(&party, &item, &discover); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	resync := map[string]string{}
	if party != "" {
		resync["LEDGER_PARTY"] = party
	}
	if item != "" {
		resync["STOCK_ITEM"] = item
	}
	vouchers, err := agentVoucherFields(ctx, tx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"fields": fields, "resync": resync, "discover": discover, "voucher_fields": vouchers}, nil
}

// handleAgentFields: POST /v1/sync/agent/fields. The connector reports what it
// finished: a full re-read, and/or the custom fields it found.
func (s *Server) handleAgentFields(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CompanyID  string            `json:"company_id"`
		ResyncDone map[string]string `json:"resync_done"`
		Discover   string            `json:"discover"` // token being answered
		Found      []struct {
			Entity   string   `json:"entity"`
			Name     string   `json:"name"`
			UDFType  string   `json:"udf_type"`
			UDFIndex int      `json:"udf_index"`
			Samples  []string `json:"samples"`
			Standard bool     `json:"standard"`
		} `json:"found"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	companyID, ok := s.resolveAgentCompany(r, in.CompanyID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid agent token")
		return
	}
	err := s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		// A token that no longer matches means it was asked for again meanwhile.
		if _, err := tx.Exec(r.Context(), `
			UPDATE tally_field_state SET
				resync_party = CASE WHEN resync_party = $2 THEN '' ELSE resync_party END,
				resync_item = CASE WHEN resync_item = $3 THEN '' ELSE resync_item END
			WHERE company_id = $1
		`, companyID, in.ResyncDone["LEDGER_PARTY"], in.ResyncDone["STOCK_ITEM"]); err != nil {
			return err
		}
		n := 0
		for _, f := range in.Found {
			f.Name = strings.TrimSpace(f.Name)
			if (f.Entity != "CUSTOMER" && f.Entity != "ITEM" && f.Entity != "ORDER") || !reTallyName.MatchString(f.Name) || n >= 200 || strings.HasPrefix(strings.ToUpper(f.Name), "ORDERBEAT") {
				continue
			}
			if f.Standard && (f.Entity == "ORDER" || offeredAlready(f.Entity, f.Name)) {
				continue
			}
			if len(f.Samples) > 3 {
				f.Samples = f.Samples[:3]
			}
			for i := range f.Samples {
				f.Samples[i] = clip(f.Samples[i], 60)
			}
			if f.Samples == nil {
				f.Samples = []string{}
			}
			if f.UDFIndex < 0 || f.UDFIndex > 65536 {
				f.UDFIndex = 0
			}
			raw, _ := json.Marshal(f.Samples)
			if _, err := tx.Exec(r.Context(), `
				INSERT INTO tally_fields (company_id, entity, tally_name, label, udf_type, udf_index, samples, found_in_tally, native)
				VALUES ($1,$2,$3,$3,$4,$5,$6::jsonb,TRUE,$7)
				ON CONFLICT (company_id, entity, upper(tally_name)) WHERE tally_name <> '' DO UPDATE SET
					udf_type = EXCLUDED.udf_type, udf_index = EXCLUDED.udf_index, samples = EXCLUDED.samples, found_in_tally = TRUE,
					native = EXCLUDED.native, mode = CASE WHEN EXCLUDED.native AND tally_fields.mode IN ('TO_TALLY','BOTH') THEN 'FROM_TALLY' ELSE tally_fields.mode END
			`, companyID, f.Entity, f.Name, clip(f.UDFType, 20), f.UDFIndex, string(raw), f.Standard); err != nil {
				return err
			}
			n++
		}
		if in.Discover != "" {
			_, err := tx.Exec(r.Context(), `
				UPDATE tally_field_state SET discover = CASE WHEN discover = $2 THEN '' ELSE discover END,
				       discovered_at = NOW(), discovered_count = $3 WHERE company_id = $1
			`, companyID, in.Discover, n)
			return err
		}
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// offeredAlready: Tally's own fields the page lists anyway, or reads always.
func offeredAlready(entity, name string) bool {
	key := strings.ToUpper(strings.ReplaceAll(name, " ", ""))
	for _, d := range stdTallyFields {
		if d.Entity == entity && (key == d.Fetch || key == d.Tag) {
			return true
		}
	}
	return false
}

// requestResync makes the next sync read every customer (or item) again.
func requestResync(ctx context.Context, tx pgx.Tx, companyID, entity string) error {
	col, stream := "resync_party", "LEDGER_PARTY"
	if entity == "ITEM" {
		col, stream = "resync_item", "STOCK_ITEM"
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO tally_field_state (company_id, `+col+`) VALUES ($1, $2)
		ON CONFLICT (company_id) DO UPDATE SET `+col+` = EXCLUDED.`+col, companyID, uuid.NewString()); err != nil {
		return err
	}
	// The add-on reads from the saved position, so it goes back to the start.
	_, err := tx.Exec(ctx, `UPDATE sync_stream_watermarks SET last_alter_id = 0 WHERE company_id = $1 AND stream_name = $2`, companyID, stream)
	return err
}

// ----------------------------------------------------------------- web page --

var reTallyName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_ ]{0,59}$`)

func (s *Server) tallyFieldsPage(ctx context.Context, tx pgx.Tx) (map[string]any, error) {
	all, err := loadTallyFields(ctx, tx)
	if err != nil {
		return nil, err
	}
	targets := map[string][]map[string]string{}
	for e, fs := range customTargets {
		for _, f := range fs {
			targets[e] = append(targets[e], map[string]string{"key": f.Name, "label": f.Label})
		}
	}
	var party, item, discover, at string
	var count int
	if err := tx.QueryRow(ctx, `SELECT resync_party, resync_item, discover, COALESCE(discovered_at::text,''), discovered_count FROM tally_field_state`).
		Scan(&party, &item, &discover, &at, &count); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	addon, err := usesAddon(ctx, tx)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"core": coreTallyFields, "fields": all, "targets": targets, "addon": addon,
		"finding": discover != "", "found_at": at, "found_count": count,
		"rereading": map[string]bool{"CUSTOMER": party != "" && !addon, "ITEM": item != "" && !addon},
	}, nil
}

// usesAddon reports whether the company syncs through the Tally add-on.
func usesAddon(ctx context.Context, tx pgx.Tx) (bool, error) {
	var yes bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tdl_clients WHERE last_seen_at > NOW() - INTERVAL '1 day')`).Scan(&yes)
	return yes, err
}

// oldAddon reports whether the company syncs through an add-on older than version.
func oldAddon(ctx context.Context, tx pgx.Tx, version string) (bool, error) {
	var have string
	err := tx.QueryRow(ctx, `SELECT tdl_version FROM tdl_clients WHERE last_seen_at > NOW() - INTERVAL '1 day'`).Scan(&have)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && tdlver.Compare(have, version) < 0, err
}

func (s *Server) respondTallyFields(w http.ResponseWriter, r *http.Request, claims *auth.Claims, change func(tx pgx.Tx) error) {
	var page map[string]any
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if change != nil {
			if _, err := s.ensureWritableCompany(r, tx, claims.CompanyID); err != nil {
				return err
			}
			if err := change(tx); err != nil {
				return err
			}
		}
		var err error
		page, err = s.tallyFieldsPage(r.Context(), tx)
		return err
	})
	var bad inputError
	switch {
	case errors.As(err, &bad):
		writeError(w, http.StatusBadRequest, bad.msg)
	case errors.Is(err, pgx.ErrNoRows):
		writeError(w, http.StatusNotFound, "field not found")
	case err != nil:
		s.internalError(w, r, err)
	default:
		writeJSON(w, http.StatusOK, page)
	}
}

// GET /v1/tally/fields
func (s *Server) handleTallyFields(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	s.respondTallyFields(w, r, claims, nil)
}

// POST /v1/tally/fields/discover asks the LAN connector to look for custom fields.
func (s *Server) handleTallyFieldsDiscover(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	s.respondTallyFields(w, r, claims, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			INSERT INTO tally_field_state (company_id, discover) VALUES ($1, $2)
			ON CONFLICT (company_id) DO UPDATE SET discover = EXCLUDED.discover
		`, claims.CompanyID, uuid.NewString())
		return err
	})
}

// POST /v1/tally/fields {entity, tally_name, label, target}: adds a custom field by its Tally name.
func (s *Server) handleTallyFieldAdd(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		Entity string `json:"entity"`
		Tally  string `json:"tally_name"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	in.Tally = strings.TrimSpace(in.Tally)
	s.respondTallyFields(w, r, claims, func(tx pgx.Tx) error {
		if in.Entity != "CUSTOMER" && in.Entity != "ITEM" {
			return inputError{"choose customers or items"}
		}
		if !reTallyName.MatchString(in.Tally) {
			return inputError{"enter the field's Tally name: letters, numbers, spaces and _ only"}
		}
		tag, err := tx.Exec(r.Context(), `
			INSERT INTO tally_fields (company_id, entity, tally_name, label) VALUES ($1,$2,$3,$3) ON CONFLICT DO NOTHING
		`, claims.CompanyID, in.Entity, in.Tally)
		if err == nil && tag.RowsAffected() == 0 {
			return inputError{"that field is already in the list"}
		}
		return err
	})
}

// PUT /v1/tally/fields/{id} {mode, label, target}: switches a field, or says
// where a custom field's value is kept. Omitted values stay as they are.
func (s *Server) handleTallyFieldPut(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	id := r.PathValue("id")
	var in struct {
		Mode     *string   `json:"mode"`
		Label    *string   `json:"label"`
		Target   *string   `json:"target"`
		Kind     *string   `json:"kind"`
		Options  *[]string `json:"options"`
		Required *bool     `json:"required"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	s.respondTallyFields(w, r, claims, func(tx pgx.Tx) error {
		ctx := r.Context()
		// One change at a time per company, so two fields cannot both claim a target.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('tally_fields' || $1))`, claims.CompanyID); err != nil {
			return err
		}
		all, err := loadTallyFields(ctx, tx)
		if err != nil {
			return err
		}
		var old tallyField
		for _, f := range all {
			if f.ID == id {
				old = f
			}
		}
		if old.ID == "" {
			return pgx.ErrNoRows
		}
		f := old
		if in.Mode != nil {
			f.Mode = *in.Mode
		}
		if f.Custom && in.Label != nil {
			f.Label = clip(strings.TrimSpace(*in.Label), 60)
		}
		if f.Custom && in.Target != nil {
			f.Target = *in.Target
		}
		if f.Custom && in.Kind != nil {
			f.Kind = *in.Kind
		}
		if f.Custom && in.Options != nil {
			f.Options = []string{}
			for _, o := range *in.Options {
				if o = clip(strings.TrimSpace(o), 60); o != "" && !slices.Contains(f.Options, o) {
					f.Options = append(f.Options, o)
				}
			}
		}
		if f.Custom && in.Required != nil {
			f.Required = *in.Required
		}
		if err := checkFieldKind(f); err != nil {
			return err
		}
		addon, err := usesAddon(ctx, tx)
		if err != nil {
			return err
		}
		if err := checkTallyField(old, f, all, addon); err != nil {
			return err
		}
		if f.Custom {
			opts, _ := json.Marshal(f.Options)
			_, err = tx.Exec(ctx, `UPDATE tally_fields SET mode = $2, label = $3, target = $4, kind = $5, options = $6::jsonb, required = $7, updated_at = NOW() WHERE id = $1`,
				f.ID, f.Mode, f.Label, f.Target, f.Kind, string(opts), f.Required)
		} else {
			_, err = tx.Exec(ctx, `
				INSERT INTO tally_fields (company_id, entity, std_key, label, mode) VALUES ($1,$2,$3,$4,$5)
				ON CONFLICT (company_id, entity, std_key) WHERE std_key <> '' DO UPDATE SET mode = EXCLUDED.mode, updated_at = NOW()
			`, claims.CompanyID, f.Entity, f.std.Key, f.Label, f.Mode)
		}
		if err != nil {
			return err
		}
		if f.reads() && (!old.reads() || f.Target != old.Target) {
			if err := requestResync(ctx, tx, claims.CompanyID, f.Entity); err != nil {
				return err
			}
		}
		return db.LogAudit(ctx, tx, claims.CompanyID, claims.UserID, "TALLY_FIELD_CHANGED", "TALLY_FIELD", "", map[string]any{
			"field": f.Label, "entity": f.Entity, "from": old.Mode, "to": f.Mode, "target": f.Target})
	})
}

// checkFieldKind checks a custom field's type. Types and "required" are for
// fields kept here; one that fills an OrderBeat field has that field's rules.
func checkFieldKind(f tallyField) error {
	switch f.Kind {
	case "TEXT", "NUMBER", "DATE", "YESNO":
	case "LIST":
		if len(f.Options) == 0 || len(f.Options) > 50 {
			return inputError{f.Label + ": enter between 1 and 50 choices"}
		}
	default:
		return inputError{"choose a type for " + f.Label}
	}
	if f.Target != "" && (f.Kind != "TEXT" || f.Required) {
		return inputError{f.Label + " fills " + f.Target + ", which has its own rules: set its type back to text"}
	}
	return nil
}

// checkTallyField says why a change cannot be made, in words for the person making it.
func checkTallyField(old, f tallyField, all []tallyField, addon bool) error {
	allowed := false
	for _, m := range f.Modes {
		allowed = allowed || m == f.Mode
	}
	if !allowed {
		return inputError{"that choice is not available for " + f.Label}
	}
	if f.Label == "" {
		return inputError{"enter a name for the field"}
	}
	if f.Custom && f.Target != "" {
		if _, ok := targetField(f.Entity, f.Target); !ok {
			return inputError{"choose where the field goes in OrderBeat"}
		}
	}
	if f.Custom && f.writes() {
		switch {
		case !old.writes() && !old.reads():
			return inputError{"start " + f.Label + " as From Tally, check the values, then allow changes to Tally"}
		case old.Target != f.Target:
			return inputError{"switch " + f.Label + " to From Tally before changing where it goes"}
		case f.UDFIndex == 0:
			return inputError{"OrderBeat has not seen " + f.Label + " in Tally yet. Use Find custom fields first"}
		}
	}
	if f.Mode == modeOff {
		return nil
	}
	if addon && f.Custom && f.writes() {
		return inputError{"the Tally add-on can read " + f.Label + " but not change it. Choose From Tally, or use the LAN connector"}
	}
	if addon && f.Mode != old.Mode && !f.Custom && f.std.NoAddon {
		return inputError{"the Tally add-on cannot sync " + f.Label + " yet; this needs the LAN connector"}
	}
	on := 0
	mine := map[string]bool{}
	for _, k := range f.keys() {
		mine[k] = true
	}
	for _, o := range all {
		if o.ID == f.ID || o.Mode == modeOff {
			continue
		}
		if o.Custom {
			on++
		}
		if o.Entity != f.Entity {
			continue
		}
		for _, k := range o.keys() {
			if mine[k] {
				return inputError{fmt.Sprintf("%s is already filled by the Tally field %q. Turn that off first", o.Label, o.Tally)}
			}
		}
	}
	if f.Custom && on >= maxCustomFieldsOn {
		return inputError{fmt.Sprintf("at most %d custom fields can be on", maxCustomFieldsOn)}
	}
	return nil
}

// GET /v1/tally/fields/{id}/differences: records where OrderBeat's value is not
// what Tally last had, shown before a field starts going to Tally.
func (s *Server) handleTallyFieldDifferences(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type diff struct {
		Name      string `json:"name"`
		OrderBeat string `json:"orderbeat"`
		Tally     string `json:"tally"`
	}
	out := []diff{}
	total := 0
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		all, err := loadTallyFields(r.Context(), tx)
		if err != nil {
			return err
		}
		for _, f := range all {
			if f.ID != r.PathValue("id") {
				continue
			}
			table, key := tableOf(f.Entity), f.keys()[0]
			expr := "" // a fixed expression per column; the key is a parameter
			switch key {
			case "mrp":
				expr = "COALESCE(to_char(mrp, 'FM9999999999990.00'),'')"
			case "credit_days":
				expr = "to_char(credit_days, 'FM9990.00')"
			case "address_line1", "pincode", "email", "contact_person", "pan", "brand", "barcode":
				expr = "COALESCE(" + key + ",'')"
			default:
				expr = "COALESCE(extra_fields->>substr($1, 7),'')"
			}
			rows, err := tx.Query(r.Context(), `
				SELECT name, v, b, count(*) OVER () FROM (
					SELECT name, `+expr+` AS v, COALESCE(tally_baseline->>$1,'') AS b FROM `+table+`
				) x WHERE v <> '' AND v <> b ORDER BY name LIMIT 5
			`, key)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var d diff
				if err := rows.Scan(&d.Name, &d.OrderBeat, &d.Tally, &total); err != nil {
					return err
				}
				out = append(out, d)
			}
			return rows.Err()
		}
		return pgx.ErrNoRows
	})
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "field not found")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": total, "items": out})
}

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Two-way editing of masters (roadmap item 4). See migration 021 for the rules.

// masterField is one field that is kept in step between OrderBeat and Tally.
type masterField struct {
	Name    string // JSON / baseline key and column name
	Money   bool   // money or tax: a change on both sides needs a person
	Numeric bool
	// Set per company by its Tally Fields (tally_fields.go).
	Label    string // name people see, when Name is not readable
	NoPush   bool   // OrderBeat edits are not sent to Tally
	Switched bool   // a switched-on field: sent only when edited, see sendsValue
}

var partySyncFields = []masterField{
	{Name: "name"},
	{Name: "ledger_group"},
	{Name: "phone"},
	{Name: "gstin", Money: true},
	{Name: "credit_limit", Money: true, Numeric: true},
	// Postal details and contact, sent to the Tally ledger (027).
	{Name: "address_line1"},
	{Name: "address_line2"},
	{Name: "pincode"},
	{Name: "email"},
	{Name: "contact_person"},
	{Name: "pan", Money: true},
	{Name: "gst_registration_type", Money: true},
}

var itemSyncFields = []masterField{
	{Name: "name"},
	{Name: "stock_group"},
	{Name: "hsn_code", Money: true},
	{Name: "gst_rate", Money: true, Numeric: true},
	{Name: "wholesale_rate", Money: true, Numeric: true},
}

func masterFieldsFor(table string) []masterField {
	if table == "stock_items" {
		return itemSyncFields
	}
	return partySyncFields
}

// normField makes values comparable: trimmed text, numbers with two decimals.
func normField(f masterField, v any) string {
	if f.Numeric {
		var x float64
		switch t := v.(type) {
		case float64:
			x = t
		case int:
			x = float64(t)
		case int64:
			x = float64(t)
		case string:
			x, _ = strconv.ParseFloat(strings.TrimSpace(t), 64)
		case nil:
			x = 0
		}
		return strconv.FormatFloat(math.Round(x*100)/100, 'f', 2, 64)
	}
	if v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

// mergeResult says what to store after comparing both sides with the baseline.
type mergeResult struct {
	Values    map[string]string // value to keep in OrderBeat per field
	Conflicts []string          // fields changed on both sides that need a person
	FromTally []string          // fields taken from Tally
	Overruled []string          // fields changed on both sides where OrderBeat's value was kept
}

// mergeMasterFields applies Tally's values field by field. tally only holds the
// fields Tally sent. strict sends every two-sided change to review (policy
// QUARANTINE_COLLISION); otherwise only money/tax fields do and the OrderBeat
// edit, being the latest, wins for the rest.
func mergeMasterFields(fields []masterField, baseline, app, tally map[string]string, appChanged map[string]bool, strict bool) mergeResult {
	res := mergeResult{Values: map[string]string{}}
	for _, f := range fields {
		res.Values[f.Name] = app[f.Name]
		tv, sent := tally[f.Name]
		if !sent {
			continue
		}
		base, known := baseline[f.Name]
		if !known && tv == "" {
			continue // never synced and Tally has nothing: keep what OrderBeat has
		}
		tallyChanged := !known || tv != base
		if !tallyChanged || tv == app[f.Name] {
			continue
		}
		if !appChanged[f.Name] {
			res.Values[f.Name] = tv
			res.FromTally = append(res.FromTally, f.Name)
			continue
		}
		if f.Money || strict {
			res.Conflicts = append(res.Conflicts, f.Name)
		} else {
			res.Overruled = append(res.Overruled, f.Name)
		}
	}
	return res
}

// masterRow is the synced part of a customer or item as stored in OrderBeat.
type masterRow struct {
	ID         string
	Values     map[string]string
	Baseline   map[string]string
	AppChanged map[string]bool
	Status     string
	InTally    bool // Tally has the record
}

func loadMasterRow(ctx context.Context, tx pgx.Tx, table, id string) (masterRow, error) {
	row := masterRow{ID: id, Values: map[string]string{}, Baseline: map[string]string{}, AppChanged: map[string]bool{}}
	var baseRaw []byte
	var changed []string
	var err error
	if table == "stock_items" {
		var name, group, hsn string
		var gst, rate float64
		err = tx.QueryRow(ctx, `
			SELECT name, stock_group, COALESCE(hsn_code,''), gst_rate::float8, wholesale_rate::float8,
			       tally_baseline, app_changed_fields, tally_status
			FROM stock_items WHERE id = $1
		`, id).Scan(&name, &group, &hsn, &gst, &rate, &baseRaw, &changed, &row.Status)
		row.Values = map[string]string{"name": name, "stock_group": group, "hsn_code": hsn,
			"gst_rate": normField(itemSyncFields[3], gst), "wholesale_rate": normField(itemSyncFields[4], rate)}
	} else {
		var name, group, phone, gstin, a1, a2, pin, email, contact, pan, regType string
		var credit float64
		err = tx.QueryRow(ctx, `
			SELECT name, ledger_group, COALESCE(phone,''), COALESCE(gstin,''), credit_limit::float8,
			       COALESCE(address_line1,''), COALESCE(address_line2,''), COALESCE(pincode,''),
			       COALESCE(email,''), COALESCE(contact_person,''), COALESCE(pan,''), COALESCE(gst_registration_type,''),
			       tally_baseline, app_changed_fields, tally_status
			FROM parties WHERE id = $1
		`, id).Scan(&name, &group, &phone, &gstin, &credit, &a1, &a2, &pin, &email, &contact, &pan, &regType, &baseRaw, &changed, &row.Status)
		row.Values = map[string]string{"name": name, "ledger_group": group, "phone": phone, "gstin": gstin,
			"credit_limit":  normField(partySyncFields[4], credit),
			"address_line1": a1, "address_line2": a2, "pincode": pin, "email": email, "contact_person": contact, "pan": pan,
			"gst_registration_type": regType}
	}
	if err != nil {
		return row, err
	}
	if len(baseRaw) > 0 {
		_ = json.Unmarshal(baseRaw, &row.Baseline)
	}
	for _, c := range changed {
		row.AppChanged[c] = true
	}
	return row, loadExtraValues(ctx, tx, table, id, &row)
}

// saveMasterValues writes the synced fields back. Column names come from the
// fixed field lists above, never from input.
func saveMasterValues(ctx context.Context, tx pgx.Tx, table, id string, v map[string]string) error {
	if err := saveExtraValues(ctx, tx, table, id, v); err != nil {
		return err
	}
	if table == "stock_items" {
		_, err := tx.Exec(ctx, `
			UPDATE stock_items SET name = $2, stock_group = $3, hsn_code = NULLIF($4,''),
			       gst_rate = $5::numeric, wholesale_rate = $6::numeric
			WHERE id = $1
		`, id, v["name"], v["stock_group"], v["hsn_code"], v["gst_rate"], v["wholesale_rate"])
		return err
	}
	_, err := tx.Exec(ctx, `
		UPDATE parties SET name = $2, ledger_group = $3, phone = NULLIF($4,''), gstin = NULLIF($5,''),
		       credit_limit = $6::numeric,
		       address_line1 = NULLIF($7,''), address_line2 = NULLIF($8,''), pincode = NULLIF($9,''),
		       email = NULLIF($10,''), contact_person = NULLIF($11,''), pan = NULLIF($12,''),
		       gst_registration_type = NULLIF($13,'')
		WHERE id = $1
	`, id, v["name"], v["ledger_group"], v["phone"], v["gstin"], v["credit_limit"],
		v["address_line1"], v["address_line2"], v["pincode"], v["email"], v["contact_person"], v["pan"],
		v["gst_registration_type"])
	return err
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k, ok := range m {
		if ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func entityTypeFor(table string) string {
	if table == "stock_items" {
		return "ITEM"
	}
	return "PARTY"
}

// openConflictCount counts unresolved field conflicts for a master.
func openConflictCount(ctx context.Context, tx pgx.Tx, id string) int {
	var n int
	_ = tx.QueryRow(ctx, `SELECT count(*) FROM sync_conflicts WHERE entity_id = $1 AND resolution_status = 'OPEN'`, id).Scan(&n)
	return n
}

// settleMasterStatus sets the status from what is left to do for the record.
func settleMasterStatus(ctx context.Context, tx pgx.Tx, table, id string) error {
	_, err := tx.Exec(ctx, `
		UPDATE `+table+` SET tally_status = CASE
			WHEN tally_status IN ('NEEDS_APPROVAL', 'FAILED') AND tally_name IS NULL THEN tally_status
			WHEN EXISTS (SELECT 1 FROM sync_conflicts c WHERE c.entity_id = `+table+`.id AND c.resolution_status = 'OPEN') THEN 'NEEDS_REVIEW'
			WHEN tally_name IS NULL OR cardinality(app_changed_fields) > 0 THEN 'PENDING_TALLY'
			ELSE 'IN_TALLY' END
		WHERE id = $1
	`, id)
	return err
}

// applyTallyToMaster merges a Tally change into an existing customer/item.
// tally holds the synced fields Tally sent (normalised).
func applyTallyToMaster(ctx context.Context, tx pgx.Tx, companyID, table, id string, tally map[string]string, strict bool, remoteID string, alterID int64) (mergeResult, error) {
	row, err := loadMasterRow(ctx, tx, table, id)
	if err != nil {
		return mergeResult{}, err
	}
	fields, err := mergeFieldsFor(ctx, tx, table)
	if err != nil {
		return mergeResult{}, err
	}
	labels := map[string]string{}
	for _, f := range fields {
		labels[f.Name] = f.Name
		if f.Label != "" {
			labels[f.Name] = f.Label
		}
	}
	res := mergeMasterFields(fields, row.Baseline, row.Values, tally, row.AppChanged, strict)
	if err := saveMasterValues(ctx, tx, table, id, res.Values); err != nil {
		return res, err
	}
	// Tally's values are now known: they become the baseline. Pending OrderBeat
	// edits that differ from them stay marked, so they are sent to Tally.
	newBase := map[string]string{}
	for k, v := range row.Baseline {
		newBase[k] = v
	}
	for k, v := range tally {
		newBase[k] = v
	}
	changed := map[string]bool{}
	for f := range row.AppChanged {
		if res.Values[f] != newBase[f] {
			changed[f] = true
		}
	}
	for _, f := range res.Conflicts {
		delete(changed, f) // decided in the Sync Center
		appSnap, _ := json.Marshal(map[string]string{f: row.Values[f]})
		tallySnap, _ := json.Marshal(map[string]string{f: tally[f]})
		summary := fmt.Sprintf("%s changed in both OrderBeat and Tally for %s: OrderBeat %q, Tally %q",
			labels[f], row.Values["name"], row.Values[f], tally[f])
		tag, err := tx.Exec(ctx, `
			UPDATE sync_conflicts SET tally_snapshot = $3::jsonb, reason_summary = $4, tally_alter_id = $5
			WHERE entity_id = $1 AND field_name = $2 AND resolution_status = 'OPEN'
		`, id, f, string(tallySnap), summary, alterID)
		if err != nil {
			return res, err
		}
		if tag.RowsAffected() == 0 {
			if _, err := tx.Exec(ctx, `
				INSERT INTO sync_conflicts (id, company_id, app_sync_txn_id, tally_remote_id, tally_alter_id, reason_summary,
				                            app_snapshot, tally_snapshot, entity_type, entity_id, field_name)
				VALUES ($1,$2,$3,NULLIF($4,''),$5,$6,$7::jsonb,$8::jsonb,$9,$10,$11)
			`, uuid.NewString(), companyID, "MASTER-"+entityTypeFor(table)+"-"+id+"-"+f, remoteID, alterID, summary,
				string(appSnap), string(tallySnap), entityTypeFor(table), id, f); err != nil {
				return res, err
			}
		}
	}
	// Settled without waiting, but listed so a person can choose Tally's value.
	for _, f := range res.Overruled {
		appSnap, _ := json.Marshal(map[string]string{f: row.Values[f]})
		tallySnap, _ := json.Marshal(map[string]string{f: tally[f]})
		if _, err := tx.Exec(ctx, `
			DELETE FROM sync_conflicts WHERE entity_id = $1 AND field_name = $2 AND resolution_status = 'KEPT_APP' AND resolved_by IS NULL
		`, id, f); err != nil {
			return res, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO sync_conflicts (id, company_id, app_sync_txn_id, tally_remote_id, tally_alter_id, reason_summary,
			                            app_snapshot, tally_snapshot, entity_type, entity_id, field_name, resolution_status, resolved_at)
			VALUES ($1,$2,$3,NULLIF($4,''),$5,$6,$7::jsonb,$8::jsonb,$9,$10,$11,'KEPT_APP',NOW())
		`, uuid.NewString(), companyID, "MASTER-"+entityTypeFor(table)+"-"+id+"-"+f, remoteID, alterID,
			fmt.Sprintf("%s changed in both OrderBeat and Tally for %s: OrderBeat's value was kept", labels[f], row.Values["name"]),
			string(appSnap), string(tallySnap), entityTypeFor(table), id, f); err != nil {
			return res, err
		}
	}
	baseJSON, _ := json.Marshal(newBase)
	if _, err := tx.Exec(ctx, `
		UPDATE `+table+` SET tally_baseline = $2::jsonb, app_changed_fields = $3,
		       tally_name = COALESCE(NULLIF($4,''), tally_name), tally_guid = COALESCE(NULLIF($5,''), tally_guid),
		       tally_error = NULL
		WHERE id = $1
	`, id, string(baseJSON), sortedKeys(changed), tally["name"], remoteID); err != nil {
		return res, err
	}
	return res, settleMasterStatus(ctx, tx, table, id)
}

// markMasterSyncedToTally records that Tally now has the record as it was when
// the agent fetched it (changedAt). Edits made after that stay pending.
func markMasterSyncedToTally(ctx context.Context, tx pgx.Tx, table, id, changedAt string) error {
	row, err := loadMasterRow(ctx, tx, table, id)
	if err != nil {
		return err
	}
	fields, err := mergeFieldsFor(ctx, tx, table)
	if err != nil {
		return err
	}
	// The baseline is what Tally has: for anything not sent, what it had before.
	base := map[string]string{}
	for k, v := range row.Baseline {
		base[k] = v
	}
	for _, f := range fields {
		if f.NoPush || (f.Switched && !sendsValue(f, row)) {
			continue
		}
		base[f.Name] = row.Values[f.Name]
	}
	baseJSON, _ := json.Marshal(base)
	if _, err := tx.Exec(ctx, `
		UPDATE `+table+` SET tally_baseline = $2::jsonb, tally_name = name, tally_error = NULL,
		       app_changed_fields = CASE
		           WHEN app_changed_at IS NULL OR $3::text = '' OR app_changed_at <= NULLIF($3::text, '')::timestamptz THEN '{}'::text[]
		           ELSE app_changed_fields END
		WHERE id = $1
	`, id, string(baseJSON), changedAt); err != nil {
		return err
	}
	return settleMasterStatus(ctx, tx, table, id)
}

// resolveMasterConflict applies a Sync Center decision for one field.
func resolveMasterConflict(ctx context.Context, tx pgx.Tx, entityType, entityID, field, resolution string, tallySnap []byte) error {
	table := "parties"
	if entityType == "ITEM" {
		table = "stock_items"
	}
	row, err := loadMasterRow(ctx, tx, table, entityID)
	if err != nil {
		return err
	}
	fields, err := mergeFieldsFor(ctx, tx, table)
	if err != nil {
		return err
	}
	known := false
	for _, f := range fields {
		known = known || f.Name == field
	}
	if !known && isSwitchedName(field) {
		// The field was turned off while the conflict was open: nothing to settle.
		return settleMasterStatus(ctx, tx, table, entityID)
	}
	if !known {
		return errors.New("unknown master field " + field)
	}
	if resolution == "KEPT_TALLY" {
		var snap map[string]string
		_ = json.Unmarshal(tallySnap, &snap)
		row.Values[field] = snap[field]
		// Tally may have been sent OrderBeat's value since: then it goes back.
		if row.AppChanged[field] = row.Baseline[field] != snap[field]; !row.AppChanged[field] {
			delete(row.AppChanged, field)
		}
		if err := saveMasterValues(ctx, tx, table, entityID, row.Values); err != nil {
			return err
		}
	} else {
		row.AppChanged[field] = true // send OrderBeat's value to Tally
	}
	if _, err := tx.Exec(ctx, `UPDATE `+table+` SET app_changed_fields = $2, app_changed_at = NOW() WHERE id = $1`,
		entityID, sortedKeys(row.AppChanged)); err != nil {
		return err
	}
	return settleMasterStatus(ctx, tx, table, entityID)
}

// isSwitchedName reports a field that exists only while switched on.
func isSwitchedName(name string) bool {
	if strings.HasPrefix(name, "extra.") {
		return true
	}
	for _, e := range []string{"CUSTOMER", "ITEM"} {
		if _, ok := targetField(e, name); ok {
			return true
		}
	}
	for _, d := range stdTallyFields {
		for _, c := range d.Columns {
			if c == name {
				return true
			}
		}
	}
	return false
}

package httpapi

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// New customers and items wait for Tally; orders in any unit are priced in base
// units and only leave the outbox once their masters exist in Tally.
func TestMastersToTallyAndOrdersInUnits(t *testing.T) {
	srv, _ := setupTestServer(t)
	h := srv.Handler()
	const coID = "00000000-0000-0000-0000-000000000001"
	suffix := strings.ToUpper(uuid.NewString()[:6])
	partyName := "Units Test Stores " + suffix
	itemName := "Units Test Tea " + suffix
	txn := "txn-mu-" + suffix
	resetHalt := func() {
		_, _ = srv.Store.Pool.Exec(context.Background(), `UPDATE companies SET sync_halted = FALSE, sync_halt_code = NULL, sync_halt_reason = NULL, sync_halt_source = NULL, sync_halted_at = NULL WHERE id = $1`, coID)
	}
	resetHalt()
	t.Cleanup(func() {
		resetHalt()
		_ = srv.Store.WithTenantTx(context.Background(), coID, func(tx pgx.Tx) error {
			_, _ = tx.Exec(context.Background(), `DELETE FROM vouchers WHERE company_id = $1 AND app_sync_txn_id = $2`, coID, txn)
			_, _ = tx.Exec(context.Background(), `DELETE FROM parties WHERE company_id = $1 AND name = $2`, coID, partyName)
			_, _ = tx.Exec(context.Background(), `DELETE FROM stock_items WHERE company_id = $1 AND name = $2`, coID, itemName)
			return nil
		})
	})

	admin := loginUser(t, h, "ACME26", "+91-98450-44003")
	akRec := doReq(t, h, http.MethodPost, "/v1/admin/agent-keys", admin, map[string]string{"label": "Masters test"})
	if akRec.Code != http.StatusCreated {
		t.Fatalf("agent key: %d %s", akRec.Code, akRec.Body.String())
	}
	var ak struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(akRec.Body.Bytes(), &ak)

	// Item with Pcs < Box(12) < Case(144), priced per Box.
	itRec := doReq(t, h, http.MethodPost, "/v1/items", admin, map[string]any{
		"name": itemName, "stock_group": "Beverages", "gst_rate": 18, "wholesale_rate": 1200,
		"base_unit": "Pcs", "rate_unit": "Box",
		"units": []map[string]any{{"name": "Box", "factor": 12}, {"name": "Case", "factor": 144}},
	})
	if itRec.Code != http.StatusCreated || !strings.Contains(itRec.Body.String(), tallyPending) {
		t.Fatalf("create item: %d %s", itRec.Code, itRec.Body.String())
	}
	var item struct {
		ID  string `json:"id"`
		SKU string `json:"sku"`
	}
	_ = json.Unmarshal(itRec.Body.Bytes(), &item)

	pRec := doReq(t, h, http.MethodPost, "/v1/parties", admin, map[string]any{"name": partyName, "credit_limit": 10000000})
	if pRec.Code != http.StatusCreated {
		t.Fatalf("create party: %d %s", pRec.Code, pRec.Body.String())
	}
	var party struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(pRec.Body.Bytes(), &party)
	if dup := doReq(t, h, http.MethodPost, "/v1/parties", admin, map[string]any{"name": strings.ToLower(partyName)}); dup.Code != http.StatusConflict {
		t.Fatalf("duplicate customer name should be refused, got %d %s", dup.Code, dup.Body.String())
	}

	// 1 peti (Case) + 1 Box + 6 Pcs = 162 Pcs = 13.5 Box -> 16200 taxable + 18% GST.
	oRec := doReq(t, h, http.MethodPost, "/v1/orders", admin, map[string]any{
		"app_sync_txn_id": txn,
		"party_id":        party.ID,
		"lines": []map[string]any{{"sku": item.SKU, "quantities": []map[string]any{
			{"unit": "peti", "qty": 1}, {"unit": "Box", "qty": 1}, {"unit": "Pcs", "qty": 6},
		}}},
	})
	if oRec.Code != http.StatusCreated {
		t.Fatalf("order: %d %s", oRec.Code, oRec.Body.String())
	}
	var ord struct {
		GrossAmount float64 `json:"gross_amount"`
		NetAmount   float64 `json:"net_amount"`
	}
	_ = json.Unmarshal(oRec.Body.Bytes(), &ord)
	if math.Abs(ord.GrossAmount-16200) > 0.001 || math.Abs(ord.NetAmount-19116) > 0.001 {
		t.Fatalf("unit pricing wrong: gross %.2f net %.2f", ord.GrossAmount, ord.NetAmount)
	}

	type outbox struct {
		Masters []struct {
			Kind       string  `json:"kind"`
			ID         string  `json:"id"`
			BaseUnit   string  `json:"base_unit"`
			AltUnit    string  `json:"alt_unit"`
			Conversion float64 `json:"conversion"`
		} `json:"masters"`
		Items []struct {
			AppSyncTxnID string `json:"app_sync_txn_id"`
			Lines        []struct {
				TallyBilled   string  `json:"tally_billed_qty"`
				TallyRate     float64 `json:"tally_rate"`
				TallyRateUnit string  `json:"tally_rate_unit"`
				QtyBase       float64 `json:"qty_base"`
			} `json:"lines"`
		} `json:"items"`
	}
	fetch := func() outbox {
		rec := doReq(t, h, http.MethodGet, "/v1/sync/outbox/pending?company_id="+coID, ak.Token, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("outbox: %d %s", rec.Code, rec.Body.String())
		}
		var ob outbox
		if err := json.Unmarshal(rec.Body.Bytes(), &ob); err != nil {
			t.Fatalf("outbox json: %v", err)
		}
		return ob
	}

	ob := fetch()
	gotParty, gotItem := false, false
	for _, m := range ob.Masters {
		if m.ID == party.ID && m.Kind == "LEDGER" {
			gotParty = true
		}
		if m.ID == item.ID && m.Kind == "STOCK_ITEM" {
			// Three units go to Tally as one compound base unit.
			gotItem = m.BaseUnit == "Case of 12 Box of 12 Pcs" && m.AltUnit == ""
		}
	}
	if !gotParty || !gotItem {
		t.Fatalf("new masters not offered to the agent correctly: %+v", ob.Masters)
	}
	for _, v := range ob.Items {
		if v.AppSyncTxnID == txn {
			t.Fatal("order must wait until its customer and item exist in Tally")
		}
	}

	for _, m := range []map[string]any{
		{"company_id": coID, "kind": "LEDGER", "id": party.ID, "status": "SYNCED"},
		// Tally says it already exists: that links it, it is not a failure.
		{"company_id": coID, "kind": "STOCK_ITEM", "id": item.ID, "status": "FAILED", "error_detail": "Stock Item '" + itemName + "' already exists"},
	} {
		if rec := doReq(t, h, http.MethodPost, "/v1/sync/masters/ack", ak.Token, m); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tallyInTally) {
			t.Fatalf("master ack: %d %s", rec.Code, rec.Body.String())
		}
	}

	ob = fetch()
	found := false
	for _, v := range ob.Items {
		if v.AppSyncTxnID != txn {
			continue
		}
		found = true
		if len(v.Lines) != 1 {
			t.Fatalf("lines: %+v", v.Lines)
		}
		l := v.Lines[0]
		// In the item's compound base unit: 162 Pcs = 1.125 Case at 14400 a case = 16200.
		if l.QtyBase != 162 || l.TallyBilled != "1.125 Case" || l.TallyRateUnit != "Case" || l.TallyRate != 14400 {
			t.Fatalf("tally quantity/rate wrong: %+v", l)
		}
	}
	if !found {
		t.Fatal("order should be released once its masters are in Tally")
	}
}

// An item edited in OrderBeat is sent to Tally as an alter; a rate changed on
// both sides goes to the Sync Center; a Tally-only change is taken.
func TestTwoWayMasterEditing(t *testing.T) {
	srv, _ := setupTestServer(t)
	h := srv.Handler()
	const coID = "00000000-0000-0000-0000-000000000001"
	suffix := strings.ToUpper(uuid.NewString()[:6])
	itemName := "Two Way Tea " + suffix
	_, _ = srv.Store.Pool.Exec(context.Background(), `UPDATE companies SET sync_halted = FALSE WHERE id = $1`, coID)
	t.Cleanup(func() {
		_ = srv.Store.WithTenantTx(context.Background(), coID, func(tx pgx.Tx) error {
			_, _ = tx.Exec(context.Background(), `DELETE FROM sync_conflicts WHERE app_sync_txn_id LIKE 'MASTER-ITEM-%' AND reason_summary LIKE '%' || $1 || '%'`, suffix)
			_, _ = tx.Exec(context.Background(), `DELETE FROM stock_items WHERE company_id = $1 AND (name = $2 OR name = $3)`, coID, itemName, itemName+" New")
			return nil
		})
	})
	admin := loginUser(t, h, "ACME26", "+91-98450-44003")
	akRec := doReq(t, h, http.MethodPost, "/v1/admin/agent-keys", admin, map[string]string{"label": "Two way test"})
	var ak struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(akRec.Body.Bytes(), &ak)

	itRec := doReq(t, h, http.MethodPost, "/v1/items", admin, map[string]any{"name": itemName, "stock_group": "Beverages", "gst_rate": 5, "wholesale_rate": 1000})
	var item struct {
		ID  string `json:"id"`
		SKU string `json:"sku"`
	}
	_ = json.Unmarshal(itRec.Body.Bytes(), &item)
	ack := func() {
		rec := doReq(t, h, http.MethodPost, "/v1/sync/masters/ack", ak.Token, map[string]any{"company_id": coID, "kind": "STOCK_ITEM", "id": item.ID, "status": "SYNCED"})
		if rec.Code != http.StatusOK {
			t.Fatalf("ack: %d %s", rec.Code, rec.Body.String())
		}
	}
	ack()

	// Edit in OrderBeat: rename + new rate -> pending alter under the old Tally name.
	ed := doReq(t, h, http.MethodPatch, "/v1/items/"+item.ID, admin, map[string]any{"name": itemName + " New", "wholesale_rate": 1100})
	if ed.Code != http.StatusOK || !strings.Contains(ed.Body.String(), tallyPending) {
		t.Fatalf("edit: %d %s", ed.Code, ed.Body.String())
	}
	ob := doReq(t, h, http.MethodGet, "/v1/sync/outbox/pending?company_id="+coID, ak.Token, nil)
	var obOut struct {
		Masters []struct {
			ID        string `json:"id"`
			Action    string `json:"action"`
			TallyName string `json:"tally_name"`
			Name      string `json:"name"`
		} `json:"masters"`
	}
	_ = json.Unmarshal(ob.Body.Bytes(), &obOut)
	found := false
	for _, m := range obOut.Masters {
		if m.ID == item.ID {
			found = m.Action == "Alter" && m.TallyName == itemName && m.Name == itemName+" New"
		}
	}
	if !found {
		t.Fatalf("edited item should go to Tally as an alter of %q: %s", itemName, ob.Body.String())
	}

	// Before the agent sends it, Tally changes the rate (and GST) on its side.
	pull := doReq(t, h, http.MethodPost, "/v1/sync/pull", ak.Token, map[string]any{
		"company_id": coID,
		"items": []map[string]any{{
			"stream_name": "STOCK_ITEM", "tally_remote_id": "T-2W-" + suffix, "tally_alter_id": 60001,
			"tally_snapshot": map[string]any{"sku": item.SKU, "name": itemName, "stock_group": "Beverages", "gst_rate": 12, "wholesale_rate": 1200},
		}},
	})
	if pull.Code != http.StatusOK || !strings.Contains(pull.Body.String(), "NEEDS_REVIEW") {
		t.Fatalf("both-sided rate change should need review: %d %s", pull.Code, pull.Body.String())
	}
	var gst, rate float64
	var name, status string
	_ = srv.Store.WithTenantTx(context.Background(), coID, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT name, gst_rate::float8, wholesale_rate::float8, tally_status FROM stock_items WHERE id = $1`, item.ID).Scan(&name, &gst, &rate, &status)
	})
	if gst != 12 || rate != 1100 || name != itemName+" New" || status != "NEEDS_REVIEW" {
		t.Fatalf("after merge: name %q gst %v rate %v status %s", name, gst, rate, status)
	}

	// Office keeps Tally's rate: OrderBeat takes 1200 and only the rename stays pending.
	var conflictID string
	_ = srv.Store.WithTenantTx(context.Background(), coID, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT id::text FROM sync_conflicts WHERE entity_id = $1 AND field_name = 'wholesale_rate' AND resolution_status = 'OPEN'`, item.ID).Scan(&conflictID)
	})
	res := doReq(t, h, http.MethodPost, "/v1/sync/conflicts/"+conflictID+"/resolve", admin, map[string]string{"resolution": "KEPT_TALLY"})
	if res.Code != http.StatusOK {
		t.Fatalf("resolve: %d %s", res.Code, res.Body.String())
	}
	var changed []string
	_ = srv.Store.WithTenantTx(context.Background(), coID, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT wholesale_rate::float8, tally_status, app_changed_fields FROM stock_items WHERE id = $1`, item.ID).Scan(&rate, &status, &changed)
	})
	if rate != 1200 || status != tallyPending || len(changed) != 1 || changed[0] != "name" {
		t.Fatalf("after resolve: rate %v status %s changed %v", rate, status, changed)
	}
}

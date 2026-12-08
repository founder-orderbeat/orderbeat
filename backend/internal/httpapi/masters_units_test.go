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
			gotItem = m.BaseUnit == "Pcs" && m.AltUnit == "Box" && m.Conversion == 12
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
		if l.QtyBase != 162 || l.TallyBilled != "13.5 Box" || l.TallyRateUnit != "Box" || l.TallyRate != 1200 {
			t.Fatalf("tally quantity/rate wrong: %+v", l)
		}
	}
	if !found {
		t.Fatal("order should be released once its masters are in Tally")
	}
}

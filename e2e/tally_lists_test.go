//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

// The connector and the add-on report Tally's groups and godowns; admins see
// them as a tree, and a selected group reaches the connector with every group
// under it.
func TestTallyListsAndSubGroups(t *testing.T) {
	tn := w.B
	admin := tn.admin()
	key := agentKey(t, tn)
	post := func(body map[string]any) {
		t.Helper()
		body["company_id"] = tn.CompanyID
		if r, err := call("POST", "/v1/sync/tally-lists", key, body, "X-Company-ID", tn.CompanyID); err != nil || r.Status != 200 {
			t.Fatalf("connector's lists: %v %s", err, r)
		}
	}
	t.Cleanup(func() { post(map[string]any{"ledger_groups": []any{}, "stock_groups": []any{}, "godowns": []any{}}) })
	post(map[string]any{
		"ledger_groups": []map[string]any{
			{"name": "Current Assets", "parent": "\x04 Primary"},
			{"name": "Sundry Debtors", "parent": "Current Assets"},
			{"name": "Retail Customers", "parent": "Sundry Debtors"},
			{"name": "Rural Retail", "parent": "Retail Customers"},
		},
		"godowns": []map[string]any{{"name": "Main Location", "parent": "&#4; Primary"}},
	})
	// The add-on sends one list per call, as TallyPrime repeats a line.
	if r, err := call("POST", "/v1/tdl/sync/tally-list?kind=stock_groups", key, map[string]any{"data": map[string]any{"rec": []map[string]any{
		{"name": "Biscuits", "parent": "Primary"}, {"name": "Cream Biscuits", "parent": "Biscuits"},
	}}}, "X-Workspace-Code", tn.Workspace); err != nil || r.Status != 200 {
		t.Fatalf("add-on's list: %v %s", err, r)
	}

	lists := ok(t, admin, "GET", "/v1/tally/lists", nil).m(t)
	lg := listOf(lists["ledger_groups"])
	names := []string{}
	for _, g := range lg {
		names = append(names, str(g, "name")+"/"+str(g, "parent"))
	}
	if strings.Join(names, ",") != "Current Assets/,Sundry Debtors/Current Assets,Retail Customers/Sundry Debtors,Rural Retail/Retail Customers" {
		t.Errorf("ledger groups in tree order: %v", names)
	}
	if rr := findBy(lg, "name", "Rural Retail"); num(rr, "depth") != 3 {
		t.Errorf("depth: %v", rr)
	}
	if sg := listOf(lists["stock_groups"]); len(sg) != 2 || num(findBy(sg, "name", "Cream Biscuits"), "depth") != 1 {
		t.Errorf("stock groups: %v", lists["stock_groups"])
	}

	// The connector gets the selection with the groups under it.
	r, err := call("GET", "/v1/sync/agent/config?company_id="+tn.CompanyID, key, nil, "X-Company-ID", tn.CompanyID)
	if err != nil || r.Status != 200 {
		t.Fatalf("agent config: %v %s", err, r)
	}
	cfg := r.m(t)
	csv := str(cfg, "included_ledger_groups_csv")
	if strings.Contains(csv, "Sundry Debtors") && !strings.Contains(csv, "Retail Customers") || strings.Contains(csv, "Sundry Debtors") && !strings.Contains(csv, "Rural Retail") {
		t.Errorf("sub-groups not added to the selection: %q", csv)
	}
	if !strings.Contains(csv, "Sundry Debtors") {
		t.Logf("company B does not select Sundry Debtors (%q); expansion checked in unit tests", csv)
	}
	tn.Users["FIELD_REP"].must(t, []int{401, 403}, "GET", "/v1/tally/lists", nil)

	// A changed tree has every customer read again (a new sub-group brings
	// customers the sync passed over); the same tree again does not.
	resync := func() string {
		t.Helper()
		r, err := call("GET", "/v1/sync/agent/config?company_id="+tn.CompanyID, key, nil, "X-Company-ID", tn.CompanyID)
		if err != nil || r.Status != 200 {
			t.Fatalf("agent config: %v %s", err, r)
		}
		tf, _ := r.m(t)["tally_fields"].(map[string]any)
		rs, _ := tf["resync"].(map[string]any)
		v, _ := rs["LEDGER_PARTY"].(string)
		return v
	}
	first := resync()
	if first == "" {
		t.Fatal("a new group tree did not ask for customers to be read again")
	}
	post(map[string]any{"ledger_groups": []map[string]any{
		{"name": "Current Assets", "parent": "Primary"},
		{"name": "Sundry Debtors", "parent": "Current Assets"},
		{"name": "Retail Customers", "parent": "Sundry Debtors"},
		{"name": "Rural Retail", "parent": "Retail Customers"},
	}})
	if again := resync(); again != first {
		t.Errorf("the same tree asked again: %q then %q", first, again)
	}
}

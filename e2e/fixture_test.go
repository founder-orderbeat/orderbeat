//go:build e2e

package e2e

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Tenant roles, in the order users are created.
var tenantRoles = []string{"ADMIN", "SALES_MGR", "ACCOUNTANT", "FIELD_REP", "DELIVERY_EXEC", "WAREHOUSE"}

// Platform users seeded by the migrations on the QS-PLATFORM workspace.
var platformPhones = map[string]string{
	"SUPER_ADMIN":      "+91-90000-00001",
	"PLATFORM_SUPPORT": "+91-90000-00002",
	"PLATFORM_SALES":   "+91-90000-00003",
	"PLATFORM_ADMIN":   "+91-90000-00005",
}

type tenant struct {
	Letter, Workspace, CompanyID string
	Users                        map[string]*user // by role
	Rep2                         *user            // a second field rep, for scope checks
	// Masters created for the flows.
	PartyID, PartyCode string
	ItemSKU, ItemID    string
	Item2SKU, Item2ID  string
}

func (tn *tenant) admin() *user { return tn.Users["ADMIN"] }

type world struct {
	Run      string
	Platform map[string]*user
	A, B, C  *tenant // A: flows, B: the "other company", C: access-rule checks
}

var w *world

func TestMain(m *testing.M) {
	// E2E_STATIC=1 runs only the checks that need no API (go test -run TestEveryRoute).
	if os.Getenv("E2E_STATIC") == "1" {
		os.Exit(m.Run())
	}
	if err := waitForAPI(); err != nil {
		log.Fatal(err)
	}
	var err error
	w, err = setup()
	if err != nil {
		log.Fatalf("e2e setup: %v", err)
	}
	log.Printf("e2e run %s: tenants %s %s %s on %s", w.Run, w.A.Workspace, w.B.Workspace, w.C.Workspace, apiURL)
	os.Exit(m.Run())
}

func setup() (*world, error) {
	run := strings.ToUpper(strconv.FormatInt(time.Now().Unix()%1_000_000_000, 36))
	wd := &world{Run: run, Platform: map[string]*user{}}
	for role, phone := range platformPhones {
		u, err := signIn("QS-PLATFORM", phone)
		if err != nil {
			return nil, fmt.Errorf("platform %s: %w", role, err)
		}
		if u.Role != role {
			return nil, fmt.Errorf("platform user %s has role %s, expected %s", phone, u.Role, role)
		}
		wd.Platform[role] = u
	}
	sa := wd.Platform["SUPER_ADMIN"]
	var err error
	for i, letter := range []string{"A", "B", "C"} {
		tn, e := makeTenant(sa, run, letter, i)
		if e != nil {
			return nil, fmt.Errorf("tenant %s: %w", letter, e)
		}
		switch letter {
		case "A":
			wd.A = tn
		case "B":
			wd.B = tn
		case "C":
			wd.C = tn
		}
	}
	for _, tn := range []*tenant{wd.A, wd.B} {
		if err = makeMasters(tn); err != nil {
			return nil, fmt.Errorf("masters %s: %w", tn.Letter, err)
		}
	}
	return wd, nil
}

func phoneFor(tenantIdx, n int) string { return fmt.Sprintf("+91-7%d000-%05d", tenantIdx+1, n) }

func makeTenant(sa *user, run, letter string, idx int) (*tenant, error) {
	ws := "E2E" + run + letter
	r, err := call("POST", "/v1/super-admin/tenants", sa.Token, map[string]any{
		"workspace_code": ws, "legal_name": "E2E " + letter + " Distributors " + run,
		"admin_name": "Admin " + letter, "admin_phone": phoneFor(idx, 1), "state_code": "29",
		"max_active_users": 50, "ai_credit_balance": 500,
	})
	if err != nil || r.Status != 201 {
		return nil, fmt.Errorf("onboard: %v %s", err, r)
	}
	tn := &tenant{Letter: letter, Workspace: ws, Users: map[string]*user{}}
	admin, err := signIn(ws, phoneFor(idx, 1))
	if err != nil {
		return nil, err
	}
	tn.CompanyID = admin.CompanyID
	tn.Users["ADMIN"] = admin
	for n, role := range tenantRoles[1:] {
		phone := phoneFor(idx, n+2)
		if r, err := call("POST", "/v1/admin/users", admin.Token, map[string]any{
			"full_name":  strings.ReplaceAll(role, "_", " ") + " " + letter,
			"phone_e164": phone, "role": role,
		}); err != nil || r.Status != 201 {
			return nil, fmt.Errorf("create %s: %v %s", role, err, r)
		}
		u, err := signIn(ws, phone)
		if err != nil {
			return nil, err
		}
		tn.Users[role] = u
	}
	// A second field rep: reps must not see each other's orders.
	if r, err := call("POST", "/v1/admin/users", admin.Token, map[string]any{
		"full_name": "Second Rep " + letter, "phone_e164": phoneFor(idx, 20), "role": "FIELD_REP",
	}); err != nil || r.Status != 201 {
		return nil, fmt.Errorf("create rep 2: %v %s", err, r)
	}
	if tn.Rep2, err = signIn(ws, phoneFor(idx, 20)); err != nil {
		return nil, err
	}
	// Switch every optional module on, so the flows reach them.
	r, err = call("GET", "/v1/admin/feature-flags", admin.Token, nil)
	if err == nil && r.Status == 200 {
		var f struct {
			Flags map[string]bool `json:"flags"`
		}
		_ = jsonUnmarshal(r.Body, &f)
		for k, on := range f.Flags {
			if !on {
				_, _ = call("PUT", "/v1/admin/feature-flags", admin.Token, map[string]any{"flag_key": k, "enabled": true})
			}
		}
	}
	return tn, nil
}

func makeMasters(tn *tenant) error {
	admin := tn.admin()
	tn.PartyCode = "E2E-C1-" + tn.Letter
	r, err := call("POST", "/v1/parties", admin.Token, map[string]any{
		"party_code": tn.PartyCode, "name": "E2E Kirana " + tn.Letter, "city_name": "Pune", "area_name": "Kothrud",
		"state_code": "29", "credit_limit": 100000, "geo_lat": 18.5074, "geo_lng": 73.8077,
	})
	if err != nil || r.Status != 201 {
		return fmt.Errorf("customer: %v %s", err, r)
	}
	tn.PartyID = mustField(r, "id")
	tn.ItemSKU = "E2E-TEA-" + tn.Letter
	r, err = call("POST", "/v1/items", admin.Token, map[string]any{
		"sku": tn.ItemSKU, "name": "E2E Tea 250g " + tn.Letter, "stock_group": "Beverages", "hsn_code": "0902",
		"gst_rate": 5, "box_qty": 24, "wholesale_rate": 2400, "opening_boxes": 100, "godown_name": "Main",
	})
	if err != nil || r.Status != 201 {
		return fmt.Errorf("item: %v %s", err, r)
	}
	tn.ItemID = mustField(r, "id")
	// A three-level item: Case = 4 Box, Box = 12 Pcs, priced per Box.
	tn.Item2SKU = "E2E-BIS-" + tn.Letter
	r, err = call("POST", "/v1/items", admin.Token, map[string]any{
		"sku": tn.Item2SKU, "name": "E2E Biscuits " + tn.Letter, "stock_group": "Snacks", "hsn_code": "1905",
		"gst_rate": 18, "box_qty": 12, "wholesale_rate": 600, "opening_boxes": 200, "godown_name": "Main",
		"base_unit": "Pcs", "rate_unit": "Box",
		"units": []map[string]any{{"name": "Pcs", "factor": 1}, {"name": "Box", "factor": 12}, {"name": "Case", "factor": 48}},
	})
	if err != nil || r.Status != 201 {
		return fmt.Errorf("item 2: %v %s", err, r)
	}
	tn.Item2ID = mustField(r, "id")
	return nil
}

func mustField(r res, k string) string {
	m := map[string]any{}
	_ = jsonUnmarshal(r.Body, &m)
	return str(m, k)
}

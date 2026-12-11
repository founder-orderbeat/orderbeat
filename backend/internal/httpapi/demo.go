package httpapi

// Demo workspace: a sample distributor that prospects can sign into from the
// public sandbox page without an SMS code. It is wiped and rebuilt every night
// (and when a super-admin presses "Reset demo"), so whatever visitors change
// is gone the next morning. Settings that reach outside OrderBeat (users,
// devices, licences, Tally add-on, uploads) are read-only in the demo.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"math/rand"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
)

const (
	demoCompanyID     = "0000000d-e300-4000-8000-000000000001"
	demoWorkspaceCode = "DEMO"
	demoDays          = 30 // days of sample history
)

// demoUser is one of the fixed sign-ins listed on the sandbox page.
type demoUser struct {
	ID, Name, Role, Phone, Blurb string
	CanSync                      bool
	ManagerID                    string
}

var demoUsers = []demoUser{
	{ID: "0000000d-e301-4000-8000-000000000001", Name: "Meera Joshi", Role: "ADMIN", CanSync: true,
		Blurb: "Owner: dashboards, approvals, settings, Tally sync"},
	{ID: "0000000d-e301-4000-8000-000000000002", Name: "Rahul Deshmukh", Role: "SALES_MGR", CanSync: true,
		Blurb: "Sales manager: team, beat plans, targets, approvals"},
	{ID: "0000000d-e301-4000-8000-000000000003", Name: "Priya Kulkarni", Role: "ACCOUNTANT",
		Blurb: "Accounts: payments, outstanding, invoices"},
	{ID: "0000000d-e301-4000-8000-000000000004", Name: "Amit Patil", Role: "FIELD_REP",
		ManagerID: "0000000d-e301-4000-8000-000000000002", Blurb: "Field rep (Kothrud beat): visits, orders, collections"},
	{ID: "0000000d-e301-4000-8000-000000000005", Name: "Sneha More", Role: "FIELD_REP",
		ManagerID: "0000000d-e301-4000-8000-000000000002", Blurb: "Field rep (Baner beat)"},
	{ID: "0000000d-e301-4000-8000-000000000006", Name: "Vijay Shinde", Role: "DELIVERY_EXEC",
		Blurb: "Delivery: today's drops and cash collection"},
}

func init() {
	for i := range demoUsers {
		demoUsers[i].Phone = fmt.Sprintf("%s%05d", auth.DemoPhonePrefix, i+1)
	}
}

// isDemoCompany reports whether a signed-in request belongs to the demo workspace.
func isDemoCompany(companyID string) bool { return companyID == demoCompanyID }

// demoBlockedWrite lists the changes the demo refuses: they would reach real
// people or outside services, or lock visitors out until the next reset.
func demoBlockedWrite(method, path string) bool {
	if method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions {
		return false
	}
	for _, p := range []string{
		"/v1/admin/users", "/v1/admin/devices/", "/v1/admin/license", "/v1/admin/companies",
		"/v1/auth/passkeys/register", "/v1/sync/history-import", "/v1/tdl/settings", "/v1/tally/fields", "/v1/invoicing", "/v1/order-fields",
		"/v1/media/upload", "/v1/ai/shelf-photo",
	} {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Public endpoints used by the sandbox page.

// handlePublicDemo: GET /v1/public/demo — whether the demo is open and who can sign in.
func (s *Server) handlePublicDemo(w http.ResponseWriter, r *http.Request) {
	var name string
	var isDemo bool
	err := s.Store.Pool.QueryRow(r.Context(), `SELECT legal_name, is_demo FROM companies WHERE id = $1`, demoCompanyID).Scan(&name, &isDemo)
	if err != nil || !isDemo {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
		return
	}
	users := make([]map[string]any, 0, len(demoUsers))
	for _, u := range demoUsers {
		users = append(users, map[string]any{"user_id": u.ID, "full_name": u.Name, "role": u.Role, "description": u.Blurb})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":        true,
		"company_name":   name,
		"workspace_code": demoWorkspaceCode,
		"resets":         "Every night at 3:00 AM IST",
		"users":          users,
	})
}

// handlePublicDemoLogin: POST /v1/public/demo/login {user_id, device_fingerprint}
func (s *Server) handlePublicDemoLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		UserID      string `json:"user_id"`
		Fingerprint string `json:"device_fingerprint"`
		Label       string `json:"device_label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	known := false
	for _, u := range demoUsers {
		if u.ID == in.UserID {
			known = true
		}
	}
	if !known {
		writeError(w, http.StatusBadRequest, "unknown demo user")
		return
	}
	res, err := s.Auth.DemoLogin(r.Context(), demoCompanyID, in.UserID, in.Fingerprint, in.Label)
	if err != nil {
		code := http.StatusUnauthorized
		if errors.Is(err, auth.ErrForbidden) {
			code = http.StatusForbidden
		}
		s.clientError(w, r, code, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleSuperAdminDemoReset: POST /v1/super-admin/demo/reset — creates the demo
// workspace, or wipes it and loads fresh sample data.
func (s *Server) handleSuperAdminDemoReset(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	if !requireSuperAdmin(w, claims) {
		return
	}
	stats, err := s.resetDemo(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "workspace_code": demoWorkspaceCode, "company_id": demoCompanyID, "loaded": stats})
}

// StartDemoScheduler rebuilds the demo every night after 03:00 IST, but only
// once a super-admin has created it.
func (s *Server) StartDemoScheduler(ctx context.Context) {
	go func() {
		var lastRun string
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		for {
			now := time.Now().In(istZone)
			day := now.Format("2006-01-02")
			if lastRun != day && now.Hour() >= 3 {
				lastRun = day
				var exists bool
				_ = s.Store.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM companies WHERE id = $1 AND is_demo)`, demoCompanyID).Scan(&exists)
				if exists {
					if _, err := s.resetDemo(ctx); err != nil {
						log.Printf("[DEMO] nightly reset failed: %v", err)
					} else {
						log.Printf("[DEMO] nightly reset done")
					}
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// ---------------------------------------------------------------------------
// Sample data.

var demoResetMu sync.Mutex

type demoItem struct {
	SKU, Name, Group, HSN string
	GST                   float64
	BoxQty                int
	Rate, Cost            float64 // per box, before tax
	Inner                 int     // pieces per inner pack; >0 gives a three-level unit
}

var demoItems = []demoItem{
	{"SR-TEA-250", "Sunrise Premium Tea 250g", "Beverages", "0902", 5, 24, 2880, 2510, 0},
	{"SR-COF-100", "Sunrise Filter Coffee 100g", "Beverages", "0901", 18, 24, 3360, 2900, 0},
	{"SR-OIL-1L", "Sunrise Sunflower Oil 1L", "Edible Oils", "1512", 5, 12, 1740, 1610, 0},
	{"SR-GHEE-1L", "Sunrise Cow Ghee 1L", "Edible Oils", "0405", 12, 12, 7200, 6550, 0},
	{"SR-RICE-5K", "Sunrise Basmati Rice 5kg", "Staples", "1006", 5, 4, 2600, 2340, 0},
	{"SR-DAL-1K", "Sunrise Toor Dal 1kg", "Staples", "0713", 5, 10, 1450, 1320, 0},
	{"SR-SUG-1K", "Sunrise Sugar 1kg", "Staples", "1701", 5, 25, 1125, 1050, 0},
	{"SR-ATTA-5K", "Sunrise Chakki Atta 5kg", "Staples", "1101", 5, 4, 1080, 980, 0},
	{"SR-SALT-1K", "Sunrise Iodised Salt 1kg", "Staples", "2501", 0, 25, 575, 520, 0},
	{"SR-BIS-100", "Sunrise Glucose Biscuits 100g", "Snacks", "1905", 18, 48, 480, 420, 12},
	{"SR-NDL-70", "Sunrise Masala Noodles 70g", "Snacks", "1902", 18, 96, 1056, 940, 12},
	{"SR-DET-1K", "Sunrise Detergent Powder 1kg", "Home Care", "3402", 18, 20, 2300, 2020, 0},
	{"SR-SOAP-100", "Sunrise Bath Soap 100g", "Personal Care", "3401", 18, 72, 2160, 1880, 6},
	{"SR-TP-150", "Sunrise Toothpaste 150g", "Personal Care", "3306", 18, 36, 3240, 2830, 0},
}

type demoArea struct {
	City, Area  string
	Lat, Lng    float64
	RepIdx      int // index into demoUsers
	RouteName   string
}

var demoAreas = []demoArea{
	{"Pune", "Kothrud", 18.5074, 73.8077, 3, "Kothrud beat"},
	{"Pune", "Karve Nagar", 18.4890, 73.8205, 3, "Kothrud beat"},
	{"Pune", "Warje", 18.4840, 73.7980, 3, "Kothrud beat"},
	{"Pune", "Baner", 18.5590, 73.7868, 4, "Baner beat"},
	{"Pune", "Aundh", 18.5580, 73.8075, 4, "Baner beat"},
	{"Pune", "Pashan", 18.5380, 73.7920, 4, "Baner beat"},
}

var demoShopNames = []string{
	"Shree Ganesh Kirana", "Laxmi General Stores", "Om Sai Provisions", "Jai Bhavani Traders",
	"Mahalaxmi Super Market", "New Krishna Stores", "Balaji Provision Mart", "Annapurna Grocers",
	"Sai Kripa Kirana", "Gajanan Stores", "Swami Samarth Mart", "Datta General Store",
	"Mauli Provisions", "Shivam Supermarket", "Royal Daily Needs", "Fresh Basket Mart",
	"Siddhivinayak Stores", "Navratna Kirana", "Kalpataru Provisions", "Shubham Traders",
	"Rajlaxmi Stores", "Vighnaharta Mart", "Patil Kirana", "Pooja General Stores",
}

type demoParty struct {
	ID, Code, Name, Area, City, ShopType, PriceList string
	Lat, Lng                                         float64
	CreditLimit                                      float64
	RepIdx                                           int
	Due                                              float64
	LastOrder                                        time.Time
}

type demoLine struct {
	ItemIdx           int
	Boxes, Free       int
	Rate, Tax, Total  float64
}

// resetDemo wipes the demo company and loads fresh sample data dated around today.
func (s *Server) resetDemo(ctx context.Context) (map[string]int, error) {
	demoResetMu.Lock()
	defer demoResetMu.Unlock()

	rng := rand.New(rand.NewSource(20261209))
	today := time.Now().In(istZone)
	today = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, istZone)
	stats := map[string]int{}

	err := s.Store.WithTenantTx(ctx, demoCompanyID, func(tx pgx.Tx) error {
		// Order lines block deleting items, so drop vouchers first; the rest goes with the company.
		if _, err := tx.Exec(ctx, `DELETE FROM vouchers WHERE company_id = $1`, demoCompanyID); err != nil {
			return fmt.Errorf("clear demo vouchers: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM companies WHERE id = $1`, demoCompanyID); err != nil {
			return fmt.Errorf("clear demo company: %w", err)
		}
		// Three batches sent in order: setup, then customers (whose balances come
		// from the history), then the history that points at them.
		setup, cust, hist := &pgx.Batch{}, &pgx.Batch{}, &pgx.Batch{}
		cur := setup
		q := func(sql string, args ...any) { cur.Queue(sql, args...) }

		q(`INSERT INTO companies (id, code, workspace_code, legal_name, fy_label, state_code, company_address,
				retailer_portal_enabled, ai_credit_balance, license_status, is_demo)
			VALUES ($1, 'DEMO', $2, 'Sunrise Distributors (Demo)', $3, '27', 'Kothrud, Pune 411038 (sample address)',
				TRUE, 200, 'ACTIVE', TRUE)`,
			demoCompanyID, demoWorkspaceCode, "FY "+fyLong(today))
		q(`INSERT INTO company_policies (company_id, enforce_geofence_block, require_shop_closed_photo) VALUES ($1, FALSE, FALSE)`, demoCompanyID)
		for _, u := range demoUsers {
			q(`INSERT INTO users (id, company_id, full_name, phone_e164, role, can_manage_sync, status)
				VALUES ($1, $2, $3, $4, $5, $6, 'ACTIVE')`, u.ID, demoCompanyID, u.Name, u.Phone, u.Role, u.CanSync)
		}
		for _, u := range demoUsers {
			if u.ManagerID != "" {
				q(`UPDATE users SET manager_user_id = $1 WHERE id = $2`, u.ManagerID, u.ID)
			}
		}
		stats["users"] = len(demoUsers)

		// Items, units, stock, price lists, a scheme.
		itemIDs := make([]string, len(demoItems))
		q(`INSERT INTO price_lists (company_id, name, description) VALUES ($1, 'Wholesale', 'Standard rates'),
			($1, 'Modern Trade', 'Supermarkets: 3% off wholesale')`, demoCompanyID)
		for i, it := range demoItems {
			itemIDs[i] = uuid.NewString()
			q(`INSERT INTO stock_items (id, company_id, sku, name, stock_group, hsn_code, gst_rate, box_qty, wholesale_rate,
					cost_rate, base_unit, rate_unit, sale_unit, tally_status)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'Pcs', 'Box', $11, 'IN_TALLY')`,
				itemIDs[i], demoCompanyID, it.SKU, it.Name, it.Group, it.HSN, it.GST, it.BoxQty, it.Rate, it.Cost,
				map[bool]string{true: "Pack", false: "Pcs"}[it.Inner > 0])
			q(`INSERT INTO item_units (company_id, item_id, unit_name, factor) VALUES ($1, $2, 'Pcs', 1), ($1, $2, 'Box', $3)`,
				demoCompanyID, itemIDs[i], it.BoxQty)
			if it.Inner > 0 {
				q(`INSERT INTO item_units (company_id, item_id, unit_name, factor) VALUES ($1, $2, 'Pack', $3)`, demoCompanyID, itemIDs[i], it.Inner)
			}
			q(`INSERT INTO stock_batches (company_id, item_id, godown_name, batch_code, expiry_date, available_boxes, reserved_boxes)
				VALUES ($1, $2, 'Main Godown', $3, $4, $5, 0)`,
				demoCompanyID, itemIDs[i], "B-"+it.SKU[3:], today.AddDate(0, 4+rng.Intn(10), 0), 40+rng.Intn(260))
			q(`INSERT INTO price_list_rates (company_id, price_list, item_id, rate, discount_pct) VALUES ($1, 'Wholesale', $2, $3, 0),
				($1, 'Modern Trade', $2, $3, 3)`, demoCompanyID, itemIDs[i], it.Rate)
		}
		q(`INSERT INTO scheme_slabs (company_id, item_id, scheme_code, min_boxes, free_boxes, discount_pct, valid_from, valid_to, is_active)
			VALUES ($1, $2, 'TEA-10+1', 10, 1, 0, $3, $4, TRUE)`, demoCompanyID, itemIDs[0], today.AddDate(0, -2, 0), today.AddDate(0, 3, 0))
		stats["items"] = len(demoItems)

		// Territories, customers, routes.
		parties := make([]*demoParty, 0, len(demoShopNames))
		routeIDs := map[string]string{}
		terrIDs := map[string]string{}
		for ai, a := range demoAreas {
			terrIDs[a.Area] = uuid.NewString()
			q(`INSERT INTO territories (id, company_id, city_name, area_name, assigned_rep_id) VALUES ($1, $2, $3, $4, $5)`,
				terrIDs[a.Area], demoCompanyID, a.City, a.Area, demoUsers[a.RepIdx].ID)
			if _, ok := routeIDs[a.RouteName]; !ok {
				routeIDs[a.RouteName] = uuid.NewString()
				q(`INSERT INTO routes (id, company_id, territory_id, route_name, rep_user_id, optimization_mode, is_active)
					VALUES ($1, $2, $3, $4, $5, 'RECENCY_GPS', TRUE)`,
					routeIDs[a.RouteName], demoCompanyID, terrIDs[a.Area], a.RouteName, demoUsers[a.RepIdx].ID)
			}
			for k := 0; k < 4; k++ {
				n := ai*4 + k
				p := &demoParty{
					ID: uuid.NewString(), Code: fmt.Sprintf("C%03d", n+1), Name: demoShopNames[n],
					Area: a.Area, City: a.City, RepIdx: a.RepIdx,
					Lat: a.Lat + (rng.Float64()-0.5)*0.012, Lng: a.Lng + (rng.Float64()-0.5)*0.012,
					ShopType: []string{"Kirana", "Kirana", "Supermarket", "Medical"}[k], PriceList: "Wholesale",
					CreditLimit: float64(50000 + 10000*rng.Intn(8)),
				}
				if p.ShopType == "Supermarket" {
					p.PriceList = "Modern Trade"
					p.CreditLimit += 75000
				}
				parties = append(parties, p)
			}
		}
		// History: visits, orders, invoices, receipts.
		cur = hist
		serial := map[string]int{}
		next := func(prefix string, at time.Time) string {
			key := prefix + "|" + db.FinancialYear(at)
			serial[key]++
			return fmt.Sprintf("%s/%s/%05d", prefix, db.FinancialYear(at), serial[key])
		}
		type inv struct {
			id, num, party string
			net            float64
			date           time.Time
		}
		var invoices []inv
		byID := map[string]*demoParty{}
		for _, p := range parties {
			byID[p.ID] = p
		}
		addVoucher := func(vtype, prefix, partyID string, at time.Time, lines []demoLine, state, sync, delivery, reasons, createdBy string, net float64) (string, string) {
			id := uuid.NewString()
			num := next(prefix, at)
			var gross, tax float64
			for _, l := range lines {
				gross += float64(l.Boxes) * l.Rate
				tax += l.Tax
			}
			if lines == nil {
				gross = net
			} else {
				net = round2(gross + tax)
			}
			approver := any(nil)
			if state == "COMMITTED" {
				approver = demoUsers[0].ID
			}
			q(`INSERT INTO vouchers (id, company_id, app_sync_txn_id, voucher_type, voucher_number, voucher_date, party_id,
					workflow_state, sync_status, origin_mode, rule_reason_codes, gross_amount, tax_amount, net_amount,
					created_by, credited_user_id, approved_by, delivery_status, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'MANUAL', $10::jsonb, $11, $12, $13, $14, $14, $15, $16, $17, $17)`,
				id, demoCompanyID, "demo-"+id[:13], vtype, num, at, partyID, state, sync, reasons,
				round2(gross), round2(tax), net, createdBy, approver, delivery, at.Add(time.Duration(10+rng.Intn(8))*time.Hour))
			for li, l := range lines {
				it := demoItems[l.ItemIdx]
				qty := float64(l.Boxes * it.BoxQty)
				delivered := any(nil)
				if delivery == "DELIVERED" {
					delivered = qty
				}
				q(`INSERT INTO voucher_lines (company_id, voucher_id, line_no, item_id, boxes, loose_pcs, free_boxes, unit_rate, gst_rate,
						cgst_amount, sgst_amount, igst_amount, line_total, qty_base, qty_entered, rate_unit, free_qty_base, price_list,
						delivered_qty_base)
					VALUES ($1, $2, $3, $4, $5, 0, $6, $7, $8, $9, $9, 0, $10, $11, $12::jsonb, 'Box', $13, $14, $15)`,
					demoCompanyID, id, li+1, itemIDs[l.ItemIdx], l.Boxes, l.Free, l.Rate, it.GST, round2(l.Tax/2), l.Total,
					qty, fmt.Sprintf(`[{"unit":"Box","qty":%d}]`, l.Boxes), float64(l.Free*it.BoxQty), byID[partyID].PriceList, delivered)
			}
			return id, num
		}
		makeLines := func(p *demoParty) []demoLine {
			n := 2 + rng.Intn(3)
			seen := map[int]bool{}
			var out []demoLine
			for len(out) < n {
				i := rng.Intn(len(demoItems))
				if seen[i] {
					continue
				}
				seen[i] = true
				it := demoItems[i]
				boxes := 1 + rng.Intn(3)
				if i == 0 && rng.Intn(3) == 0 {
					boxes = 10
				}
				rate := it.Rate
				if p.PriceList == "Modern Trade" {
					rate = round2(rate * 0.97)
				}
				l := demoLine{ItemIdx: i, Boxes: boxes, Rate: rate}
				if i == 0 && boxes >= 10 {
					l.Free = 1
				}
				l.Tax = round2(float64(boxes) * rate * it.GST / 100)
				l.Total = round2(float64(boxes)*rate + l.Tax)
				out = append(out, l)
			}
			return out
		}
		outcomes := []string{"SHOP_CLOSED", "STOCK_AVAILABLE", "OWNER_ABSENT", "CASH_PROBLEM"}
		orders, visits, receipts := 0, 0, 0
		for d := demoDays; d >= 1; d-- {
			day := today.AddDate(0, 0, -d)
			if day.Weekday() == time.Sunday {
				continue
			}
			for _, p := range parties {
				// Each shop is visited about twice a week.
				if rng.Intn(100) >= 35 {
					continue
				}
				rep := demoUsers[p.RepIdx]
				visitAt := day.Add(time.Duration(10*60+rng.Intn(7*60)) * time.Minute)
				outcome := "ORDER_TAKEN"
				if rng.Intn(100) < 25 {
					outcome = outcomes[rng.Intn(len(outcomes))]
				}
				q(`INSERT INTO visit_logs (company_id, user_id, party_id, geo_lat, geo_lng, distance_m, geofence_passed, outcome, visited_at)
					VALUES ($1, $2, $3, $4, $5, $6, TRUE, $7, $8)`,
					demoCompanyID, rep.ID, p.ID, p.Lat, p.Lng, 5+rng.Intn(60), outcome, visitAt)
				visits++
				if outcome != "ORDER_TAKEN" {
					continue
				}
				lines := makeLines(p)
				delivery := "DELIVERED"
				if d <= 1 {
					delivery = "PENDING"
				}
				reasons := `["CREDIT_LIMIT_WITHIN_THRESHOLD"]`
				addVoucher("SALES_ORDER", "SO", p.ID, day, lines, "COMMITTED", "SYNCED", delivery, reasons, rep.ID, 0)
				orders++
				p.LastOrder = day
				if d <= 1 {
					continue
				}
				invDay := day.AddDate(0, 0, 1)
				id, num := addVoucher("SALES_INVOICE", "SI", p.ID, invDay, lines, "COMMITTED", "SYNCED", "DELIVERED", `["INTRA_STATE_CGST_SGST"]`, demoUsers[2].ID, 0)
				var net float64
				for _, l := range lines {
					net += l.Total
				}
				invoices = append(invoices, inv{id: id, num: num, party: p.ID, net: round2(net), date: invDay})
				p.Due += round2(net)
			}
		}
		// Most invoices older than ~10 days are paid; some only in part.
		modes := []string{"UPI", "UPI", "CASH", "NEFT", "CHEQUE"}
		for _, iv := range invoices {
			age := int(today.Sub(iv.date).Hours() / 24)
			if age < 7 || rng.Intn(100) < 8 {
				continue
			}
			amt := iv.net
			if rng.Intn(100) < 20 {
				amt = math.Round(iv.net*0.5/100) * 100
			}
			payDay := iv.date.AddDate(0, 0, 3+rng.Intn(age-3))
			p := byID[iv.party]
			rid, _ := addVoucher("RECEIPT", "RCT", iv.party, payDay, nil, "COMMITTED", "SYNCED", "DELIVERED", `["AGST_REF_MATCHED"]`, demoUsers[p.RepIdx].ID, amt)
			q(`INSERT INTO receipt_allocations (company_id, receipt_voucher_id, invoice_voucher_id, agst_ref_number, allocated_amount, payment_mode)
				VALUES ($1, $2, $3, $4, $5, $6)`, demoCompanyID, rid, iv.id, iv.num, amt, modes[rng.Intn(len(modes))])
			p.Due -= amt
			receipts++
		}
		// Two orders waiting for approval today: one shop is over its credit limit.
		for k, p := range []*demoParty{parties[1], parties[13]} {
			p.CreditLimit = math.Max(10000, math.Floor(p.Due/10000)*10000)
			lines := makeLines(p)
			reasons := `["CREDIT_LIMIT_EXCEEDED_APPROVAL_REQUIRED"]`
			if k == 1 {
				reasons = `["CREDIT_LIMIT_EXCEEDED_APPROVAL_REQUIRED","OVERDUE_INVOICES"]`
			}
			addVoucher("SALES_ORDER", "SO", p.ID, today, lines, "PENDING_APPROVAL", "LOCAL_ONLY", "PENDING", reasons, demoUsers[p.RepIdx].ID, 0)
			orders++
		}
		for key, n := range serial {
			parts := strings.SplitN(key, "|", 2)
			q(`INSERT INTO voucher_series (company_id, prefix, fy, last_no) VALUES ($1, $2, $3, $4)`, demoCompanyID, parts[0], parts[1], n)
		}

		cur = cust
		seq := map[string]int{}
		for _, p := range parties {
			var last, days any
			if !p.LastOrder.IsZero() {
				last = p.LastOrder.Add(12 * time.Hour)
				days = int(today.Sub(p.LastOrder).Hours() / 24)
			}
			q(`INSERT INTO parties (id, company_id, party_code, name, ledger_group, city_name, area_name, state_code,
					credit_limit, credit_days, open_due, last_order_at, days_since_order, geo_lat, geo_lng, geo_radius_m,
					territory_id, price_list, shop_type, tally_status)
				VALUES ($1, $2, $3, $4, 'Sundry Debtors', $5, $6, '27', $7, 21, $8, $9, $10, $11, $12, 150, $13, $14, $15, 'IN_TALLY')`,
				p.ID, demoCompanyID, p.Code, p.Name, p.City, p.Area, p.CreditLimit, round2(math.Max(p.Due, 0)), last, days,
				round6(p.Lat), round6(p.Lng), terrIDs[p.Area], p.PriceList, p.ShopType)
			route := demoAreaNamed(p.Area).RouteName
			seq[route]++
			q(`INSERT INTO route_stops (company_id, route_id, party_id, stop_sequence) VALUES ($1, $2, $3, $4)`,
				demoCompanyID, routeIDs[route], p.ID, seq[route])
		}
		stats["customers"] = len(parties)
		stats["orders"], stats["visits"], stats["invoices"], stats["receipts"] = orders, visits, len(invoices), receipts

		for _, batch := range []*pgx.Batch{setup, cust, hist} {
			if err := tx.SendBatch(ctx, batch).Close(); err != nil {
				return fmt.Errorf("load demo data: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Build today's beat plans so the reps see suggestions straight away.
	day := todayIST()
	for _, u := range demoUsers {
		if u.Role != "FIELD_REP" && u.Role != "SALES_MGR" {
			continue
		}
		if err := s.Store.WithTenantTx(ctx, demoCompanyID, func(tx pgx.Tx) error {
			_, err := repPlanFor(ctx, tx, demoCompanyID, u.ID, day, 0)
			return err
		}); err != nil {
			log.Printf("[DEMO] plan for %s: %v", u.Name, err)
		}
	}
	return stats, nil
}

func demoAreaNamed(area string) demoArea {
	for _, a := range demoAreas {
		if a.Area == area {
			return a
		}
	}
	return demoAreas[0]
}

// fyLong gives the financial year as "2026-27".
func fyLong(t time.Time) string {
	y := t.Year()
	if t.Month() < time.April {
		y--
	}
	return fmt.Sprintf("%d-%02d", y, (y+1)%100)
}

func round6(v float64) float64 { return math.Round(v*1e6) / 1e6 }

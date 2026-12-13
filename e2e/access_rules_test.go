//go:build e2e

package e2e

// The access rules: who may call each API route. This table is the
// specification the access test checks the live API against. A new route
// without a line here fails TestEveryRouteHasAnAccessRule.

const (
	A  = "ADMIN"
	M  = "SALES_MGR"
	AC = "ACCOUNTANT"
	R  = "FIELD_REP"
	D  = "DELIVERY_EXEC"
	W  = "WAREHOUSE"

	SA  = "SUPER_ADMIN"
	PA  = "PLATFORM_ADMIN"
	PS  = "PLATFORM_SUPPORT"
	PSL = "PLATFORM_SALES"
)

// How a route authenticates.
const (
	kindUser   = "user"   // signed-in user (Bearer JWT)
	kindPublic = "public" // anyone
	kindAgent  = "agent"  // Tally connector or add-on key; a user's sign-in must not work
)

var (
	anyTenant  = []string{A, M, AC, R, D, W}
	managers   = []string{A, M}
	finance    = []string{A, AC}
	backOffice = []string{A, M, AC}
	masters    = []string{A, AC, W}
	customers  = []string{A, M, AC, R}
	delivery   = []string{A, M, D, W}
	masterSync = []string{A, M, AC, W}
	syncAdmins = []string{A, AC} // plus anyone given Tally sync access
	adminOnly  = []string{A}
	allStaff   = []string{SA, PA, PS, PSL}
)

type rule struct {
	kind string
	// who may call it. Tenant roles are checked in a company; platform roles on
	// QS-PLATFORM. Platform roles calling tenant routes are not checked (they
	// only ever see their own, empty, platform company).
	who []string
	// sideEffects: do not call it as an allowed user (only check that others are refused).
	sideEffects bool
	note        string
	// gap: a known difference between this rule and the API, awaiting a
	// decision. Extra access on this route is reported but does not fail.
	gap string
}

func u(who ...[]string) rule {
	var all []string
	for _, w := range who {
		all = append(all, w...)
	}
	return rule{kind: kindUser, who: all}
}
func roles(r ...string) []string { return r }

var public = rule{kind: kindPublic}
var agent = rule{kind: kindAgent}

func (r rule) effects() rule          { r.sideEffects = true; return r }
func (r rule) why(n string) rule      { r.note = n; return r }
func (r rule) knownGap(n string) rule { r.gap = n; return r }

var accessRules = map[string]rule{
	// --- sign-in and public pages ---
	"GET /v1/workspace/resolve":              public,
	"POST /v1/auth/otp/request":              public,
	"POST /v1/auth/otp/verify":               public,
	"POST /v1/auth/refresh":                  public,
	"POST /v1/auth/passkeys/login/begin":     public,
	"POST /v1/auth/passkeys/login/finish":    public,
	"POST /v1/public/demo-requests":          public,
	"GET /v1/public/demo":                    public,
	"POST /v1/public/demo/login":             public,
	"GET /v1/public/reorder/{token}":         public,
	"POST /v1/public/reorder/{token}":        public,
	"POST /v1/auth/logout":                   u(anyTenant).effects(),
	"GET /v1/auth/logs":                      u(adminOnly),
	"GET /v1/auth/passkeys":                  u(anyTenant),
	"POST /v1/auth/passkeys/register/begin":  u(anyTenant),
	"POST /v1/auth/passkeys/register/finish": u(anyTenant),
	"DELETE /v1/auth/passkeys/{id}":          u(anyTenant),

	// --- company administration ---
	"GET /v1/admin/agent-keys":                        u(adminOnly),
	"POST /v1/admin/agent-keys":                       u(adminOnly).effects(),
	"POST /v1/admin/agent-keys/{id}/revoke":           u(adminOnly),
	"GET /v1/admin/billing":                           u(adminOnly),
	"GET /v1/admin/payments":                          u(adminOnly),
	"POST /v1/admin/payments":                         u(adminOnly),
	"GET /v1/admin/companies":                         u(adminOnly, roles(SA)),
	"POST /v1/admin/companies":                        u(adminOnly, roles(SA)),
	"DELETE /v1/admin/companies/{id}":                 u(adminOnly, roles(SA)),
	"POST /v1/admin/companies/{id}/enable-tally-sync": u(adminOnly, roles(SA)),
	"GET /v1/admin/devices":                           u(adminOnly),
	"GET /v1/admin/devices/at-risk":                   u(managers),
	"POST /v1/admin/devices/{id}/revoke":              u(adminOnly),
	"GET /v1/admin/feature-flags":                     u(anyTenant).why("the apps read which modules are on"),
	"PUT /v1/admin/feature-flags":                     u(adminOnly).effects(),
	"POST /v1/admin/fy-split":                         u(adminOnly).effects(),
	"PUT /v1/admin/kpis":                              u(adminOnly),
	"GET /v1/admin/license":                           u(adminOnly),
	"POST /v1/admin/license":                          u(adminOnly),
	"GET /v1/admin/policies":                          u(anyTenant).why("geofence and photo rules reach the phone app"),
	"PUT /v1/admin/policies":                          u(adminOnly).effects(),
	"GET /v1/admin/support-requests":                  u(adminOnly),
	"POST /v1/admin/support-requests/{id}/decide":     u(adminOnly),
	"GET /v1/admin/tdl/latest":                        u(adminOnly),
	"GET /v1/admin/tdl/builds/{id}/artifact":          u(adminOnly),
	"GET /v1/admin/users":                             u(managers).why("lists every staff member's phone"),
	"GET /v1/team":                                    u(anyTenant).why("names and roles only, for pickers"),
	"POST /v1/admin/users":                            u(adminOnly),
	"POST /v1/admin/users/assign-manager":             u(adminOnly),
	"PATCH /v1/admin/users/{id}":                      u(adminOnly),
	"PUT /v1/admin/users/{id}/pilot":                  u(adminOnly),
	"GET /v1/audit-events":                            u(managers, roles(SA, PA)).why("company-wide activity log"),

	// --- masters ---
	"GET /v1/items":                      u(anyTenant),
	"POST /v1/items":                     u(masters),
	"PATCH /v1/items/{id}":               u(masters),
	"POST /v1/items/{id}/tally":          u(masterSync),
	"GET /v1/parties":                    u(anyTenant),
	"POST /v1/parties":                   u(customers),
	"PATCH /v1/parties/{id}":             u(customers),
	"GET /v1/parties/{id}/brief":         u(anyTenant),
	"POST /v1/parties/{id}/tally":        u(backOffice),
	"POST /v1/parties/{id}/reorder-link": u(customers),
	"GET /v1/parties/{id}/returns":       u(anyTenant),
	"GET /v1/batches":                    u(anyTenant),
	"GET /v1/master-aliases":             u(anyTenant),
	"POST /v1/master-aliases":            u(syncAdmins),
	"GET /v1/price-lists":                u(anyTenant),
	"PUT /v1/price-lists/{name}":         u(backOffice),
	"DELETE /v1/price-lists/{name}":      u(backOffice),
	"GET /v1/price-lists/{name}/rates":   u(anyTenant),
	"GET /v1/substitutions":              u(anyTenant),
	"POST /v1/substitutions":             u(managers),
	"DELETE /v1/substitutions/{id}":      u(managers),
	"GET /v1/tenant/branding":            u(anyTenant),
	"GET /v1/festivals":                  u(anyTenant),
	"PUT /v1/festivals":                  u(adminOnly),

	// --- orders, payments, deliveries ---
	"POST /v1/orders":                      u(customers).why("delivery and warehouse staff do not book orders"),
	"POST /v1/receipts":                    u(roles(A, M, AC, R, D)).why("reps and delivery staff collect payments"),
	"POST /v1/returns":                     u(anyTenant),
	"GET /v1/vouchers":                     u(anyTenant),
	"GET /v1/vouchers/{id}":                u(anyTenant),
	"POST /v1/vouchers/{id}/approve":       u(backOffice),
	"POST /v1/vouchers/{id}/hold":          u(backOffice),
	"POST /v1/vouchers/{id}/cancel":        u(customers),
	"GET /v1/order-fields":                 u(anyTenant),
	"PUT /v1/order-fields":                 u(adminOnly),
	"GET /v1/invoicing":                    u(anyTenant),
	"PUT /v1/invoicing":                    u(adminOnly),
	"GET /v1/invoicing/ledgers":            u(adminOnly),
	"GET /v1/tally/lists":                  u(adminOnly),
	"PUT /v1/invoicing/ledgers":            u(adminOnly),
	"POST /v1/invoices":                    u(customers).why("reps only when the admin allows it"),
	"POST /v1/invoices/{id}/cancel":        u(finance),
	"POST /v1/invoices/{id}/credit-note":   u(finance),
	"POST /v1/vouchers/{id}/invoice":       u(customers),
	"GET /v1/vouchers/{id}/batches":        u(customers),
	"POST /v1/vouchers/{id}/close-billing": u(backOffice),
	"POST /v1/vouchers/{id}/replace":       u(customers),
	"POST /v1/vouchers/{id}/delivery":      u(delivery),
	"POST /v1/deliveries/pod":              u(delivery),
	"POST /v1/deliveries/van-eod":          u(delivery),
	"GET /v1/invoices/irn":                 u(finance),
	"POST /v1/invoices/{id}/irn-cancel":    u(finance),
	"POST /v1/invoices/{id}/irn":           u(finance),
	"POST /v1/invoices/{id}/eway-bill":     u(finance),
	"GET /v1/invoices/{id}/einvoice-file":  u(finance),
	"GET /v1/einvoice/settings":            u(adminOnly),
	"PUT /v1/einvoice/settings":            u(adminOnly),

	// --- field work ---
	"POST /v1/shifts/start":             u(anyTenant),
	"POST /v1/shifts/end":               u(anyTenant),
	"POST /v1/visits":                   u(anyTenant),
	"POST /v1/presence/ping":            u(anyTenant),
	"GET /v1/presence":                  u(managers),
	"GET /v1/presence/map":              u(managers).why("shows where each rep is"),
	"POST /v1/devices/heartbeat":        u(anyTenant),
	"GET /v1/plan":                      u(anyTenant),
	"POST /v1/suggestions/feedback":     u(anyTenant),
	"GET /v1/pjp/adherence":             u(anyTenant),
	"GET /v1/pjp/requests":              u(anyTenant),
	"POST /v1/pjp/requests":             u(anyTenant),
	"POST /v1/pjp/requests/{id}/decide": u(managers),
	"GET /v1/routes":                    u(anyTenant),
	"POST /v1/routes":                   u(managers),
	"POST /v1/routes/optimize":          u(managers).why("route planning is for admins and sales managers"),
	"POST /v1/routes/reassign":          u(managers),
	"PUT /v1/routes/{id}/stops":         u(managers),
	"GET /v1/territories":               u(anyTenant),
	"POST /v1/territories":              u(managers),
	"GET /v1/vans":                      u(anyTenant),
	"POST /v1/vans":                     u(managers),
	"GET /v1/targets":                   u(anyTenant),
	"POST /v1/targets":                  u(managers),
	"GET /v1/kpis":                      u(anyTenant),
	"GET /v1/expenses":                  u(anyTenant),
	"POST /v1/expenses":                 u(anyTenant),
	"POST /v1/expenses/{id}/decide":     u(backOffice),
	"POST /v1/expenses/{id}/review":     u(backOffice),
	"GET /v1/forms":                     u(anyTenant),
	"POST /v1/forms":                    u(managers),
	"GET /v1/forms/{id}/responses":      u(managers),
	"POST /v1/forms/{id}/responses":     u(anyTenant),
	"GET /v1/chat/messages":             u(anyTenant),
	"POST /v1/chat/messages":            u(anyTenant),
	"GET /v1/launches":                  u(backOffice),
	"POST /v1/launches":                 u(managers),
	"GET /v1/launches/targets":          u(backOffice),

	// --- reports and analytics ---
	"GET /v1/analytics/summary":      u(anyTenant).why("each person sees their own figures"),
	"GET /v1/analytics/timeseries":   u(anyTenant),
	"GET /v1/analytics/routes":       u(anyTenant).why("the Overview page shows it to everyone"),
	"GET /v1/analytics/pins":         u(anyTenant),
	"POST /v1/analytics/pins":        u(anyTenant),
	"DELETE /v1/analytics/pins/{id}": u(anyTenant),
	"GET /v1/reports/day":            u(anyTenant),
	"GET /v1/reports/coaching":       u(managers),
	"GET /v1/reports/visit-checks":   u(managers),
	"GET /v1/reports/csv":            u(backOffice),
	"GET /v1/reports/data-quality":   u(backOffice),
	"GET /v1/reports/no-order":       u(backOffice),
	"GET /v1/reports/outlet-health":  u(backOffice),
	"GET /v1/reports/stocking":       u(backOffice),
	"GET /v1/reports/suggestions":    u(backOffice),

	// --- AI ---
	"POST /v1/ai/drafts/sales-order":    u(customers),
	"POST /v1/ai/drafts/receipt":        u(customers),
	"POST /v1/ai/parse-order":           u(customers),
	"POST /v1/ai/corrections":           u(anyTenant),
	"POST /v1/ai/shelf-photo":           u(customers),
	"GET /v1/ai/growth-suggestions":     u(customers),
	"POST /v1/ai/analytics/query":       u(customers).why("the AI page's roles; uses AI credits"),
	"GET /v1/ai/proposals":              u(backOffice),
	"POST /v1/ai/proposals/{id}/commit": u(backOffice),
	"POST /v1/ai/sync-triage":           u(syncAdmins),
	"GET /v1/ai/usage":                  u(managers),

	// --- media ---
	"POST /v1/media/upload":  u(anyTenant),
	"GET /v1/media/{key...}": u(anyTenant),

	// --- Tally sync, as seen by people ---
	"GET /v1/sync/bootstrap":                u(anyTenant),
	"GET /v1/sync/watermarks":               u(syncAdmins),
	"GET /v1/sync/conflicts":                u(syncAdmins),
	"POST /v1/sync/conflicts/{id}/resolve":  u(syncAdmins),
	"POST /v1/sync/conflicts/resolve":       u(syncAdmins),
	"GET /v1/sync/dlq":                      u(syncAdmins),
	"GET /v1/sync/renumbered":               u(syncAdmins),
	"POST /v1/sync/dlq/{id}/retry":          u(syncAdmins),
	"POST /v1/sync/resume":                  u(syncAdmins).effects(),
	"GET /v1/sync/history-import":           u(syncAdmins),
	"POST /v1/sync/history-import":          u(syncAdmins).effects(),
	"GET /v1/tdl/overview":                  u(syncAdmins),
	"GET /v1/tdl/runs/{run}/events":         u(syncAdmins),
	"PUT /v1/tdl/settings":                  u(syncAdmins),
	"GET /v1/tally/fields":                  u(syncAdmins),
	"GET /v1/tally/fields/addon-file":       u(syncAdmins),
	"POST /v1/tally/fields":                 u(syncAdmins),
	"POST /v1/tally/fields/discover":        u(syncAdmins).effects(),
	"PUT /v1/tally/fields/{id}":             u(syncAdmins),
	"GET /v1/tally/fields/{id}/differences": u(syncAdmins),
	"POST /v1/sync/vouchers/idempotent":     u(customers).effects().why("phone app offline queue; also takes a connector key"),

	// --- Tally connector and add-on (connector key, never a person's sign-in) ---
	"POST /v1/sync/heartbeat":                            agent,
	"GET /v1/sync/agent/watermarks":                      agent,
	"GET /v1/sync/agent/config":                          agent,
	"POST /v1/sync/agent/fields":                         agent,
	"GET /v1/sync/outbox/pending":                        agent,
	"POST /v1/sync/outbox/{txnID}/ack":                   agent,
	"POST /v1/sync/masters/ack":                          agent,
	"POST /v1/sync/account-ledgers":                      agent,
	"POST /v1/sync/tally-lists":                          agent,
	"POST /v1/tdl/sync/tally-list":                       agent,
	"POST /v1/tdl/sync/figures":                          agent,
	"POST /v1/sync/pull":                                 agent,
	"POST /v1/sync/halt":                                 agent,
	"POST /v1/sync/history":                              agent,
	"GET /v1/agent/tdl/latest":                           agent,
	"GET /v1/agent/tdl/builds/{id}/artifact":             agent,
	"GET /v1/tdl/sync/start":                             agent,
	"GET /v1/tdl/sync/runs/{run}/":                       agent,
	"GET /v1/tdl/sync/runs/{run}/vouchers/{txn}/lines":   agent,
	"GET /v1/tdl/sync/runs/{run}/vouchers/{txn}/ledgers": agent,
	"POST /v1/tdl/sync/runs/{run}/result":                agent,
	"POST /v1/tdl/sync/runs/{run}/inbound":               agent,
	"POST /v1/tdl/sync/runs/{run}/finish":                agent,

	// --- support access ---
	"GET /v1/support/requests":             u(roles(SA, PS)),
	"POST /v1/support/requests":            u(roles(SA, PS)),
	"POST /v1/support/requests/{id}/enter": u(roles(SA, PS)),

	// --- platform (OrderBeat staff) ---
	"GET /v1/platform/team":                                u(roles(SA, PA)),
	"POST /v1/platform/team":                               u(roles(SA, PA)),
	"PATCH /v1/platform/team/{id}":                         u(roles(SA, PA)),
	"GET /v1/platform/license-requests":                    u(allStaff),
	"POST /v1/platform/license-requests":                   u(allStaff),
	"POST /v1/platform/license-requests/{id}/decide":       u(roles(SA, PA)),
	"GET /v1/super-admin/demo-requests":                    u(allStaff),
	"POST /v1/super-admin/demo-requests":                   u(allStaff),
	"PATCH /v1/super-admin/demo-requests/{id}":             u(allStaff),
	"GET /v1/super-admin/demo-requests/{id}/timeline":      u(allStaff),
	"POST /v1/super-admin/demo-requests/{id}/timeline":     u(allStaff),
	"POST /v1/super-admin/demo/reset":                      u(roles(SA)).effects(),
	"GET /v1/super-admin/feature-flags":                    u(roles(SA, PA)),
	"PUT /v1/super-admin/feature-flags":                    u(roles(SA, PA)).effects(),
	"POST /v1/super-admin/feature-flags":                   u(roles(SA)).effects(),
	"GET /v1/super-admin/integrations":                     u(roles(SA)),
	"PUT /v1/super-admin/integrations":                     u(roles(SA)).effects(),
	"GET /v1/super-admin/payments":                         u(roles(SA)),
	"POST /v1/super-admin/payments/{id}/review":            u(roles(SA)),
	"GET /v1/super-admin/pricing":                          u(roles(SA)),
	"PUT /v1/super-admin/pricing":                          u(roles(SA)).effects(),
	"GET /v1/super-admin/tcp-builds":                       u(roles(SA)),
	"POST /v1/super-admin/tcp-builds":                      u(roles(SA)).effects(),
	"POST /v1/super-admin/tcp-builds/{id}/rollout":         u(roles(SA)),
	"GET /v1/super-admin/tenants":                          u(allStaff),
	"POST /v1/super-admin/tenants":                         u(roles(SA)),
	"PATCH /v1/super-admin/tenants":                        u(roles(SA)).effects(),
	"POST /v1/super-admin/tenants/{id}/license":            u(roles(SA)),
	"POST /v1/super-admin/tenants/{id}/ota-channel":        u(roles(SA)),
	"POST /v1/super-admin/tenants/{id}/tally-sync-license": u(roles(SA)),
	"POST /v1/super-admin/tenants/{id}/trial":              u(roles(SA)),
	"GET /v1/super-admin/usage":                            u(roles(SA)),
}

package httpapi

import (
	"net/http"

	"github.com/orderbeat/backend-api/backend/internal/auth"
)

// Tenant role names as stored in users.role.
const (
	RoleAdmin        = "ADMIN"
	RoleSalesMgr     = "SALES_MGR"
	RoleAccountant   = "ACCOUNTANT"
	RoleFieldRep     = "FIELD_REP"
	RoleDeliveryExec = "DELIVERY_EXEC"
	RoleWarehouse    = "WAREHOUSE"
)

// Role groups used by the route table. Every tenant route names one of these
// (or a stricter check inside its handler), so a new route cannot silently
// become available to every signed-in user.
var (
	rolesAnyTenant  = []string{RoleAdmin, RoleSalesMgr, RoleAccountant, RoleFieldRep, RoleDeliveryExec, RoleWarehouse}
	rolesManagers   = []string{RoleAdmin, RoleSalesMgr}
	rolesFinance    = []string{RoleAdmin, RoleAccountant}
	rolesAdminOnly  = []string{RoleAdmin}
	rolesMasters    = []string{RoleAdmin, RoleAccountant, RoleWarehouse}
	rolesCustomers  = []string{RoleAdmin, RoleSalesMgr, RoleAccountant, RoleFieldRep}
	rolesDelivery   = []string{RoleAdmin, RoleSalesMgr, RoleDeliveryExec, RoleWarehouse}
	rolesBackOffice = []string{RoleAdmin, RoleSalesMgr, RoleAccountant}
	rolesMasterSync = []string{RoleAdmin, RoleSalesMgr, RoleAccountant, RoleWarehouse}
	// People who collect payments: office, reps and delivery staff.
	rolesCollectors = []string{RoleAdmin, RoleSalesMgr, RoleAccountant, RoleFieldRep, RoleDeliveryExec}
	// The company activity log: managers, and platform staff for the platform's own log.
	rolesAuditReaders = []string{RoleAdmin, RoleSalesMgr, "SUPER_ADMIN", "PLATFORM_ADMIN"}
)

// requireRoles wraps a handler so only the listed tenant roles reach it.
func requireRoles(roles []string, fn authedHandler) authedHandler {
	allowed := make(map[string]bool, len(roles))
	for _, r := range roles {
		allowed[r] = true
	}
	return func(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
		if !allowed[claims.Role] {
			writeError(w, http.StatusForbidden, "your role does not have access to this action")
			return
		}
		fn(w, r, claims)
	}
}

// requireSyncManager allows admins, accountants and users delegated Tally sync access.
func requireSyncManager(fn authedHandler) authedHandler {
	return func(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
		if !canManageSync(claims) {
			writeError(w, http.StatusForbidden, "Tally sync access required")
			return
		}
		fn(w, r, claims)
	}
}

// requireBackOfficeOrSync allows managers/finance, or anyone delegated sync access.
func requireBackOfficeOrSync(fn authedHandler) authedHandler {
	backOffice := requireRoles(rolesBackOffice, fn)
	return func(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
		if canManageSync(claims) {
			fn(w, r, claims)
			return
		}
		backOffice(w, r, claims)
	}
}

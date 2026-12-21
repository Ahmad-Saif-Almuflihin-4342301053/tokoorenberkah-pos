package auth

import "strings"

// Permission keys follow the Phase 2A blueprint (Bab 5.1) so UI and API
// share a single permission map instead of hardcoding role checks.
const (
	PermCreateQueue       = "can_create_queue"
	PermCollectPayment    = "can_collect_payment"
	PermOpenCloseShift    = "can_open_close_shift"
	PermVoidPaid          = "can_void_paid"
	PermViewCostAndProfit = "can_view_cost_and_profit"
	PermEditPrices        = "can_edit_prices"
	PermManagePurchases   = "can_manage_purchases"
	PermSubmitBlindOpname = "can_submit_blind_opname"
	PermApproveOpname     = "can_approve_opname"
	PermManageSettings    = "can_manage_settings"
)

// RolePresetStoreHead, RolePresetCashier, and RolePresetFloorStaff are ready
// for future multi-role expansion; the database currently only supports
// OWNER, MANAGER, and STAFF.
const (
	RolePresetStoreHead  = "STORE_HEAD"
	RolePresetCashier    = "CASHIER"
	RolePresetFloorStaff = "FLOOR_STAFF"
)

// rolePermissions maps each role (or blueprint preset) to its permission set.
var rolePermissions = map[string]map[string]bool{
	"OWNER": {
		PermCreateQueue:       true,
		PermCollectPayment:    true,
		PermOpenCloseShift:    true,
		PermVoidPaid:          true,
		PermViewCostAndProfit: true,
		PermEditPrices:        true,
		PermManagePurchases:   true,
		PermSubmitBlindOpname: true,
		PermApproveOpname:     true,
		PermManageSettings:    true,
	},
	// MANAGER is treated as STORE_HEAD: operational access + opname approval
	// and cost visibility, without sensitive settings management.
	"MANAGER": {
		PermCreateQueue:       true,
		PermCollectPayment:    true,
		PermOpenCloseShift:    true,
		PermVoidPaid:          true,
		PermViewCostAndProfit: true,
		PermEditPrices:        true,
		PermManagePurchases:   true,
		PermSubmitBlindOpname: true,
		PermApproveOpname:     true,
		PermManageSettings:    false,
	},
	// STAFF currently combines CASHIER + FLOOR_STAFF: can submit blind opname
	// counts, but cannot see system stock/cost or approve differences.
	"STAFF": {
		PermCreateQueue:       true,
		PermCollectPayment:    true,
		PermOpenCloseShift:    true,
		PermVoidPaid:          false,
		PermViewCostAndProfit: false,
		PermEditPrices:        false,
		PermManagePurchases:   false,
		PermSubmitBlindOpname: true,
		PermApproveOpname:     false,
		PermManageSettings:    false,
	},
	RolePresetStoreHead: {
		PermCreateQueue:       true,
		PermCollectPayment:    true,
		PermOpenCloseShift:    true,
		PermVoidPaid:          true,
		PermViewCostAndProfit: true,
		PermEditPrices:        true,
		PermManagePurchases:   true,
		PermSubmitBlindOpname: true,
		PermApproveOpname:     true,
		PermManageSettings:    false,
	},
	RolePresetCashier: {
		PermCreateQueue:       true,
		PermCollectPayment:    true,
		PermOpenCloseShift:    true,
		PermVoidPaid:          false,
		PermViewCostAndProfit: false,
		PermEditPrices:        false,
		PermManagePurchases:   false,
		PermSubmitBlindOpname: false,
		PermApproveOpname:     false,
		PermManageSettings:    false,
	},
	RolePresetFloorStaff: {
		PermCreateQueue:       true,
		PermCollectPayment:    false,
		PermOpenCloseShift:    false,
		PermVoidPaid:          false,
		PermViewCostAndProfit: false,
		PermEditPrices:        false,
		PermManagePurchases:   false,
		PermSubmitBlindOpname: true,
		PermApproveOpname:     false,
		PermManageSettings:    false,
	},
}

// PermissionsForRole returns a copy of the permission map for role.
func PermissionsForRole(role string) map[string]bool {
	perms, ok := rolePermissions[strings.ToUpper(strings.TrimSpace(role))]
	out := make(map[string]bool, len(perms))
	if !ok {
		return out
	}
	for key, value := range perms {
		out[key] = value
	}
	return out
}

// HasPermission reports whether role grants the given permission key.
func HasPermission(role, key string) bool {
	perms, ok := rolePermissions[strings.ToUpper(strings.TrimSpace(role))]
	if !ok {
		return false
	}
	return perms[key]
}

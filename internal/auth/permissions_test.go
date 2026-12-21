package auth_test

import (
	"testing"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
)

func TestPermissionsForRole(t *testing.T) {
	cases := []struct {
		role string
		key  string
		want bool
	}{
		{"OWNER", auth.PermApproveOpname, true},
		{"owner", auth.PermViewCostAndProfit, true},
		{" OWNER ", auth.PermManageSettings, true},
		{"MANAGER", auth.PermApproveOpname, true},
		{"MANAGER", auth.PermViewCostAndProfit, true},
		{"MANAGER", auth.PermSubmitBlindOpname, true},
		{"MANAGER", auth.PermManageSettings, false},
		{"STAFF", auth.PermSubmitBlindOpname, true},
		{"STAFF", auth.PermApproveOpname, false},
		{"STAFF", auth.PermViewCostAndProfit, false},
		{"staff", auth.PermManagePurchases, false},
		{"UNKNOWN", auth.PermSubmitBlindOpname, false},
		{"", auth.PermCreateQueue, false},
		{auth.RolePresetFloorStaff, auth.PermSubmitBlindOpname, true},
		{auth.RolePresetFloorStaff, auth.PermApproveOpname, false},
		{auth.RolePresetCashier, auth.PermCollectPayment, true},
		{auth.RolePresetCashier, auth.PermSubmitBlindOpname, false},
	}
	for _, tc := range cases {
		if got := auth.HasPermission(tc.role, tc.key); got != tc.want {
			t.Fatalf("HasPermission(%q, %q) = %v, want %v", tc.role, tc.key, got, tc.want)
		}
	}
}

func TestPermissionsForRoleReturnsCopy(t *testing.T) {
	perms := auth.PermissionsForRole("STAFF")
	if !perms[auth.PermSubmitBlindOpname] {
		t.Fatalf("expected STAFF to submit blind opname")
	}
	perms[auth.PermApproveOpname] = true
	if auth.HasPermission("STAFF", auth.PermApproveOpname) {
		t.Fatalf("mutating returned map must not affect role permissions")
	}
	if len(auth.PermissionsForRole("UNKNOWN")) != 0 {
		t.Fatalf("unknown role must have empty permissions")
	}
}

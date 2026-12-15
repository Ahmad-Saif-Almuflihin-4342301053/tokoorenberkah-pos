package shifts_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/shifts"
	"github.com/jackc/pgx/v5/pgxpool"
)

func openShiftTestEnv(t *testing.T) (*pgxpool.Pool, *auth.Service, *shifts.Service) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping PostgreSQL shift integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := db.RunMigrations(ctx, dsn); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	pool, err := db.NewPool(ctx, dsn)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool, auth.NewService(pool, 14), shifts.NewService(pool)
}

func TestShiftLifecycleAndBlindCount(t *testing.T) {
	_, authSvc, shiftSvc := openShiftTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: fmt.Sprintf("Toko Shift %d", suffix),
		FullName:  "Owner Shift",
		Email:     fmt.Sprintf("shift-%d@serambi.test", suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("RegisterTenantOwner: %v", err)
	}
	username := fmt.Sprintf("kasir%d", suffix%100000)
	if _, err := authSvc.CreateStaff(ctx, owner.Principal.TenantID, auth.CreateStaffInput{
		FullName: "Kasir Shift",
		Username: username,
		PIN:      "246813",
		Role:     "STAFF",
	}); err != nil {
		t.Fatalf("CreateStaff: %v", err)
	}
	staff, err := authSvc.LoginStaffPIN(ctx, owner.Principal.TenantSlug, username, "246813", "test-agent", "127.0.0.1")
	if err != nil {
		t.Fatalf("LoginStaffPIN: %v", err)
	}

	// Open shift with modal awal 200.000
	opened, err := shiftSvc.OpenShift(ctx, staff.Principal, shifts.OpenShiftInput{
		PICName:     "Kasir Pagi",
		OpeningCash: 200000,
	})
	if err != nil {
		t.Fatalf("OpenShift: %v", err)
	}
	if opened.Status != "OPEN" || opened.OpeningCash != 200000 {
		t.Fatalf("unexpected opened shift: %+v", opened)
	}

	// Duplicate open shift must fail with ErrShiftAlreadyOpen
	if _, err := shiftSvc.OpenShift(ctx, staff.Principal, shifts.OpenShiftInput{
		PICName:     "Kasir Lain",
		OpeningCash: 100000,
	}); !errors.Is(err, shifts.ErrShiftAlreadyOpen) {
		t.Fatalf("expected ErrShiftAlreadyOpen, got %v", err)
	}

	shiftID, err := db.ParseUUID(opened.ID)
	if err != nil {
		t.Fatalf("ParseUUID(opened.ID): %v", err)
	}

	// Record Cash Out 35.000
	afterOut, err := shiftSvc.RecordCashMovement(ctx, staff.Principal, shiftID, shifts.RecordCashMovementInput{
		MovementType: "CASH_OUT",
		Amount:       35000,
		Notes:        "Beli galon air",
		ProofKey:     "/media/tenants/test/galon.webp",
	})
	if err != nil {
		t.Fatalf("RecordCashMovement: %v", err)
	}
	if afterOut.CashOutTotal != 35000 || len(afterOut.Movements) != 1 {
		t.Fatalf("unexpected movements after cash out: %+v", afterOut)
	}

	// STAFF ListShifts must redact expected_cash & variance (blind count)
	staffList, err := shiftSvc.ListShifts(ctx, staff.Principal.TenantID, "STAFF")
	if err != nil {
		t.Fatalf("ListShifts STAFF: %v", err)
	}
	staffJSON, _ := json.Marshal(staffList)
	if strings.Contains(string(staffJSON), "expected_cash") || strings.Contains(string(staffJSON), "variance") {
		t.Fatalf("STAFF shift payload leaked blind-count fields: %s", string(staffJSON))
	}

	// Close shift as STAFF with actual_cash 160.000 (expected = 200.000 - 35.000 = 165.000 -> variance = -5.000)
	actual := int64(160000)
	closedStaffView, err := shiftSvc.CloseShift(ctx, staff.Principal, shiftID, shifts.CloseShiftInput{
		ActualCash: &actual,
	})
	if err != nil {
		t.Fatalf("CloseShift: %v", err)
	}
	if closedStaffView.Status != "CLOSED" {
		t.Fatalf("expected CLOSED, got %s", closedStaffView.Status)
	}
	if closedStaffView.ExpectedCash != nil || closedStaffView.Variance != nil {
		t.Fatalf("expected blind-count redaction on STAFF CloseShift, got expected=%v variance=%v", closedStaffView.ExpectedCash, closedStaffView.Variance)
	}

	// OWNER ListShifts sees exact expected_cash=165000 and variance=-5000
	ownerList, err := shiftSvc.ListShifts(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListShifts OWNER: %v", err)
	}
	if ownerList.ActiveShift != nil || len(ownerList.History) != 1 {
		t.Fatalf("expected 1 closed shift in history and nil ActiveShift, got %+v", ownerList)
	}
	h := ownerList.History[0]
	if h.ExpectedCash == nil || *h.ExpectedCash != 165000 {
		t.Fatalf("expected owner expected_cash=165000, got %v", h.ExpectedCash)
	}
	if h.Variance == nil || *h.Variance != -5000 {
		t.Fatalf("expected owner variance=-5000, got %v", h.Variance)
	}

	// Recording cash movement on a CLOSED shift fails
	if _, err := shiftSvc.RecordCashMovement(ctx, owner.Principal, shiftID, shifts.RecordCashMovementInput{
		Amount: 1000,
		Notes:  "Terlambat",
	}); !errors.Is(err, shifts.ErrShiftClosed) {
		t.Fatalf("expected ErrShiftClosed, got %v", err)
	}
}

func TestOwnerShiftControls(t *testing.T) {
	pool, authSvc, shiftSvc := openShiftTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: fmt.Sprintf("Toko Kontrol %d", suffix),
		FullName:  "Owner Kontrol",
		Email:     fmt.Sprintf("kontrol-%d@serambi.test", suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("RegisterTenantOwner: %v", err)
	}
	username := fmt.Sprintf("kontrol%d", suffix%100000)
	if _, err := authSvc.CreateStaff(ctx, owner.Principal.TenantID, auth.CreateStaffInput{
		FullName: "Kasir Kontrol",
		Username: username,
		PIN:      "864213",
		Role:     "STAFF",
	}); err != nil {
		t.Fatalf("CreateStaff: %v", err)
	}
	staff, err := authSvc.LoginStaffPIN(ctx, owner.Principal.TenantSlug, username, "864213", "test-agent", "127.0.0.1")
	if err != nil {
		t.Fatalf("LoginStaffPIN: %v", err)
	}

	opened, err := shiftSvc.OpenShift(ctx, owner.Principal, shifts.OpenShiftInput{
		PICName:     "Owner Pagi",
		OpeningCash: 100000,
	})
	if err != nil {
		t.Fatalf("OpenShift: %v", err)
	}
	shiftID, err := db.ParseUUID(opened.ID)
	if err != nil {
		t.Fatalf("ParseUUID: %v", err)
	}

	if _, err := shiftSvc.UpdateOpeningCash(ctx, staff.Principal, shiftID, shifts.UpdateOpeningCashInput{
		OpeningCash: 150000,
	}); !errors.Is(err, shifts.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for STAFF edit opening cash, got %v", err)
	}
	if _, err := shiftSvc.UpdateOpeningCash(ctx, owner.Principal, shiftID, shifts.UpdateOpeningCashInput{
		OpeningCash: -1,
	}); !errors.Is(err, shifts.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for negative opening cash, got %v", err)
	}

	updated, err := shiftSvc.UpdateOpeningCash(ctx, owner.Principal, shiftID, shifts.UpdateOpeningCashInput{
		OpeningCash: 150000,
	})
	if err != nil {
		t.Fatalf("UpdateOpeningCash: %v", err)
	}
	if updated.OpeningCash != 150000 {
		t.Fatalf("expected opening_cash=150000, got %d", updated.OpeningCash)
	}
	if updated.ExpectedCash == nil || *updated.ExpectedCash != 150000 {
		t.Fatalf("expected expected_cash proportionally updated to 150000, got %v", updated.ExpectedCash)
	}

	var metadata []byte
	if err := pool.QueryRow(ctx,
		`SELECT metadata FROM activity_logs WHERE tenant_id = $1 AND action = 'SHIFT_OPENING_CASH_UPDATED' ORDER BY created_at DESC LIMIT 1`,
		owner.Principal.TenantID,
	).Scan(&metadata); err != nil {
		t.Fatalf("load audit log: %v", err)
	}
	if !strings.Contains(string(metadata), "old_opening_cash") || !strings.Contains(string(metadata), "150000") {
		t.Fatalf("expected audit log with old/new opening cash, got %s", string(metadata))
	}

	if err := shiftSvc.DeleteShift(ctx, staff.Principal, shiftID); !errors.Is(err, shifts.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for STAFF delete shift, got %v", err)
	}
	if err := shiftSvc.DeleteShift(ctx, owner.Principal, shiftID); err != nil {
		t.Fatalf("DeleteShift empty: %v", err)
	}

	second, err := shiftSvc.OpenShift(ctx, owner.Principal, shifts.OpenShiftInput{
		PICName:     "Owner Kedua",
		OpeningCash: 50000,
	})
	if err != nil {
		t.Fatalf("OpenShift second: %v", err)
	}
	secondID, err := db.ParseUUID(second.ID)
	if err != nil {
		t.Fatalf("ParseUUID second: %v", err)
	}
	if _, err := shiftSvc.RecordCashMovement(ctx, owner.Principal, secondID, shifts.RecordCashMovementInput{
		MovementType: "CASH_OUT",
		Amount:       5000,
		Notes:        "Beli air galon",
	}); err != nil {
		t.Fatalf("RecordCashMovement: %v", err)
	}
	if err := shiftSvc.DeleteShift(ctx, owner.Principal, secondID); !errors.Is(err, shifts.ErrShiftNotEmpty) {
		t.Fatalf("expected ErrShiftNotEmpty when shift has movements, got %v", err)
	}
}

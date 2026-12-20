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

func TestListShiftsBatchingAndTotals(t *testing.T) {
	pool, authSvc, shiftSvc := openShiftTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: fmt.Sprintf("Toko Batch Shift %d", suffix),
		FullName:  "Owner Batch",
		Email:     fmt.Sprintf("batch-shift-%d@serambi.test", suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("RegisterTenantOwner: %v", err)
	}

	// Empty tenant returns nil ActiveShift and empty non-nil History slice.
	emptyResp, err := shiftSvc.ListShifts(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListShifts empty: %v", err)
	}
	if emptyResp.ActiveShift != nil || emptyResp.History == nil || len(emptyResp.History) != 0 {
		t.Fatalf("unexpected empty ListShifts response: %+v", emptyResp)
	}

	insertOrderAndPayment := func(shiftID string, orderNum, orderStatus, payMethod, payStatus string, amount int64) {
		t.Helper()
		shUUID, err := db.ParseUUID(shiftID)
		if err != nil {
			t.Fatalf("ParseUUID shiftID: %v", err)
		}
		var orderID string
		if err := pool.QueryRow(ctx, `
			INSERT INTO orders (tenant_id, order_number, idempotency_key, status, payment_method, grand_total, paid_total, cash_shift_id)
			VALUES ($1, $2, $3, $4, $5, $6, $6, $7)
			RETURNING id::text
		`, owner.Principal.TenantID, orderNum, "idem-"+orderNum, orderStatus, payMethod, amount, shUUID).Scan(&orderID); err != nil {
			t.Fatalf("insert order %s: %v", orderNum, err)
		}
		orderUUID, err := db.ParseUUID(orderID)
		if err != nil {
			t.Fatalf("ParseUUID orderID: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO order_payments (tenant_id, order_id, payment_method, amount, status, cash_shift_id)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, owner.Principal.TenantID, orderUUID, payMethod, amount, payStatus, shUUID); err != nil {
			t.Fatalf("insert order_payment %s: %v", orderNum, err)
		}
	}

	// Shift 1 (closed): CASH 50k, QRIS 30k, VOIDED CASH 99k (ignored), PENDING_APPROVAL CASH 44k (ignored), TRANSFER 15k (ignored), 2 movements (10k + 5k)
	s1, err := shiftSvc.OpenShift(ctx, owner.Principal, shifts.OpenShiftInput{PICName: "PIC Satu", OpeningCash: 100000})
	if err != nil {
		t.Fatalf("OpenShift s1: %v", err)
	}
	s1ID, _ := db.ParseUUID(s1.ID)
	if _, err := shiftSvc.RecordCashMovement(ctx, owner.Principal, s1ID, shifts.RecordCashMovementInput{MovementType: "CASH_OUT", Amount: 10000, Notes: "Beli es batu"}); err != nil {
		t.Fatalf("s1 mv1: %v", err)
	}
	if _, err := shiftSvc.RecordCashMovement(ctx, owner.Principal, s1ID, shifts.RecordCashMovementInput{MovementType: "CASH_DROP", Amount: 5000, Notes: "Setor kas kecil"}); err != nil {
		t.Fatalf("s1 mv2: %v", err)
	}
	insertOrderAndPayment(s1.ID, fmt.Sprintf("S1-C-%d", suffix), "PAID", "CASH", "CONFIRMED", 50000)
	insertOrderAndPayment(s1.ID, fmt.Sprintf("S1-Q-%d", suffix), "PAID", "QRIS", "CONFIRMED", 30000)
	insertOrderAndPayment(s1.ID, fmt.Sprintf("S1-V-%d", suffix), "VOIDED", "CASH", "CONFIRMED", 99000)
	insertOrderAndPayment(s1.ID, fmt.Sprintf("S1-P-%d", suffix), "WAITING_APPROVAL", "CASH", "PENDING_APPROVAL", 44000)
	insertOrderAndPayment(s1.ID, fmt.Sprintf("S1-T-%d", suffix), "PAID", "TRANSFER", "CONFIRMED", 15000)
	actual1 := int64(135000)
	if _, err := shiftSvc.CloseShift(ctx, owner.Principal, s1ID, shifts.CloseShiftInput{ActualCash: &actual1}); err != nil {
		t.Fatalf("CloseShift s1: %v", err)
	}

	// Shift 2 (closed): no payments, no movements
	s2, err := shiftSvc.OpenShift(ctx, owner.Principal, shifts.OpenShiftInput{PICName: "PIC Dua", OpeningCash: 80000})
	if err != nil {
		t.Fatalf("OpenShift s2: %v", err)
	}
	s2ID, _ := db.ParseUUID(s2.ID)
	actual2 := int64(80000)
	if _, err := shiftSvc.CloseShift(ctx, owner.Principal, s2ID, shifts.CloseShiftInput{ActualCash: &actual2}); err != nil {
		t.Fatalf("CloseShift s2: %v", err)
	}

	// Shift 3 (active open): QRIS 20k, 1 movement (7k)
	s3, err := shiftSvc.OpenShift(ctx, owner.Principal, shifts.OpenShiftInput{PICName: "PIC Tiga", OpeningCash: 200000})
	if err != nil {
		t.Fatalf("OpenShift s3: %v", err)
	}
	s3ID, _ := db.ParseUUID(s3.ID)
	if _, err := shiftSvc.RecordCashMovement(ctx, owner.Principal, s3ID, shifts.RecordCashMovementInput{MovementType: "CASH_OUT", Amount: 7000, Notes: "Beli plastik"}); err != nil {
		t.Fatalf("s3 mv1: %v", err)
	}
	insertOrderAndPayment(s3.ID, fmt.Sprintf("S3-Q-%d", suffix), "PAID", "QRIS", "CONFIRMED", 20000)

	// Verify OWNER view
	list, err := shiftSvc.ListShifts(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListShifts OWNER: %v", err)
	}
	if list.ActiveShift == nil || list.ActiveShift.ID != s3.ID {
		t.Fatalf("expected ActiveShift=%s, got %+v", s3.ID, list.ActiveShift)
	}
	if list.ActiveShift.CashInSales != 0 || list.ActiveShift.QrisInSales != 20000 || list.ActiveShift.CashOutTotal != 7000 {
		t.Fatalf("unexpected s3 totals: %+v", list.ActiveShift)
	}
	if list.ActiveShift.ExpectedCash == nil || *list.ActiveShift.ExpectedCash != 193000 {
		t.Fatalf("expected s3 expected_cash=193000, got %v", list.ActiveShift.ExpectedCash)
	}
	if len(list.ActiveShift.Movements) != 1 || list.ActiveShift.Movements[0].ShiftID != s3.ID {
		t.Fatalf("unexpected s3 movements: %+v", list.ActiveShift.Movements)
	}

	if len(list.History) != 2 || list.History[0].ID != s2.ID || list.History[1].ID != s1.ID {
		t.Fatalf("expected history [s2, s1], got %+v", list.History)
	}

	gotS2 := list.History[0]
	if gotS2.CashInSales != 0 || gotS2.QrisInSales != 0 || gotS2.CashOutTotal != 0 || gotS2.Movements == nil || len(gotS2.Movements) != 0 {
		t.Fatalf("unexpected s2 totals/movements: %+v", gotS2)
	}

	gotS1 := list.History[1]
	if gotS1.CashInSales != 50000 || gotS1.QrisInSales != 30000 || gotS1.CashOutTotal != 15000 {
		t.Fatalf("unexpected s1 totals: cash=%d qris=%d out=%d", gotS1.CashInSales, gotS1.QrisInSales, gotS1.CashOutTotal)
	}
	if gotS1.ExpectedCash == nil || *gotS1.ExpectedCash != 135000 || gotS1.Variance == nil || *gotS1.Variance != 0 {
		t.Fatalf("unexpected s1 expected/variance: expected=%v variance=%v", gotS1.ExpectedCash, gotS1.Variance)
	}
	if len(gotS1.Movements) != 2 || gotS1.Movements[0].Notes != "Setor kas kecil" || gotS1.Movements[1].Notes != "Beli es batu" {
		t.Fatalf("unexpected s1 movements order/content: %+v", gotS1.Movements)
	}

	// Verify STAFF blind count redaction across active + history
	staffList, err := shiftSvc.ListShifts(ctx, owner.Principal.TenantID, "STAFF")
	if err != nil {
		t.Fatalf("ListShifts STAFF: %v", err)
	}
	staffJSON, _ := json.Marshal(staffList)
	if strings.Contains(string(staffJSON), "expected_cash") || strings.Contains(string(staffJSON), "variance") {
		t.Fatalf("STAFF ListShifts leaked blind-count fields: %s", string(staffJSON))
	}
}

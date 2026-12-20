package orders_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/catalog"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/customers"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/orders"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/qris"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/shifts"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/storage"
	"github.com/jackc/pgx/v5/pgxpool"
)

type testEnv struct {
	pool     *pgxpool.Pool
	authSvc  *auth.Service
	catSvc   *catalog.Service
	custSvc  *customers.Service
	ordSvc   *orders.Service
	shiftSvc *shifts.Service
}

func openOrderTestEnv(t *testing.T) testEnv {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping PostgreSQL order integration test")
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

	store, err := storage.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	return testEnv{
		pool:     pool,
		authSvc:  auth.NewService(pool, 14),
		catSvc:   catalog.NewService(pool, store),
		custSvc:  customers.NewService(pool),
		ordSvc:   orders.NewService(pool),
		shiftSvc: shifts.NewService(pool),
	}
}

func setupTenantAndStaff(t *testing.T, env testEnv, tag string) (auth.AuthResult, auth.AuthResult) {
	t.Helper()
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	owner, err := env.authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: fmt.Sprintf("Toko %s %d", tag, suffix),
		FullName:  "Owner " + tag,
		Email:     fmt.Sprintf("%s-%d@serambi.test", tag, suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("RegisterTenantOwner(%s): %v", tag, err)
	}
	username := fmt.Sprintf("kasir%d", suffix%100000)
	if _, err := env.authSvc.CreateStaff(ctx, owner.Principal.TenantID, auth.CreateStaffInput{
		FullName: "Kasir " + tag,
		Username: username,
		PIN:      "135791",
		Role:     "STAFF",
	}); err != nil {
		t.Fatalf("CreateStaff(%s): %v", tag, err)
	}
	staff, err := env.authSvc.LoginStaffPIN(ctx, owner.Principal.TenantSlug, username, "135791", "test-agent", "127.0.0.1")
	if err != nil {
		t.Fatalf("LoginStaffPIN(%s): %v", tag, err)
	}
	return owner, staff
}

func seedFEFOProduct(t *testing.T, env testEnv, owner auth.Principal, name string, price int64, qtyA, qtyB float64) catalog.ProductOwnerView {
	t.Helper()
	ctx := context.Background()
	earlyExp := time.Now().AddDate(0, 3, 0).Format("2006-01-02")
	laterExp := time.Now().AddDate(1, 0, 0).Format("2006-01-02")
	batches := []catalog.BatchInput{
		{Code: "B-EARLY", ExpiryDate: earlyExp, RemainingQty: qtyA, UnitCost: 1000, Notes: "Batch awal"},
	}
	if qtyB > 0 {
		batches = append(batches, catalog.BatchInput{
			Code: "B-LATER", ExpiryDate: laterExp, RemainingQty: qtyB, UnitCost: 1200, Notes: "Batch baru",
		})
	}
	created, err := env.catSvc.CreateProduct(ctx, owner.TenantID, owner.UserID, catalog.SaveProductInput{
		Name:        name,
		Rack:        "RAK A",
		CostPrice:   1000,
		TrackExpiry: true,
		Batches:     batches,
		Units: []catalog.UnitPayload{
			{Unit: "PCS", Conversion: 1, RetailPrice: price},
		},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	// Barang baru belum dicek (is_audited=false) dan akan menahan checkout;
	// selesaikan Cek Cepat agar uji alur order bisa berjalan.
	prodID, err := db.ParseUUID(created.ID)
	if err != nil {
		t.Fatalf("ParseUUID(%s): %v", created.ID, err)
	}
	if _, err := env.catSvc.QuickEditProduct(ctx, owner.TenantID, owner.UserID, prodID, catalog.QuickEditInput{
		UnitName:    "PCS",
		CostPrice:   1000,
		RetailPrice: price,
		Stock:       created.Stock,
	}, "pos_quick_edit"); err != nil {
		t.Fatalf("QuickEditProduct(audit): %v", err)
	}
	return created
}

func TestOrderIdempotencyAndStaffPriceOverrideRejected(t *testing.T) {
	env := openOrderTestEnv(t)
	ctx := context.Background()
	owner, staff := setupTenantAndStaff(t, env, "idem")
	prod := seedFEFOProduct(t, env, owner.Principal, "Gula Pasir 1kg", 16000, 3, 5)

	overridePrice := int64(500)
	_, err := env.ordSvc.CreateOrder(ctx, staff.Principal, "staff-override-1", orders.CreateOrderInput{
		PayMethod: "CASH",
		Items: []orders.CreateOrderItemInput{
			{ProductID: prod.ID, Unit: "PCS", Qty: 1, ManualPriceOverride: &overridePrice},
		},
	})
	if !errors.Is(err, orders.ErrForbiddenStaffOverride) {
		t.Fatalf("expected ErrForbiddenStaffOverride on ManualPriceOverride, got %v", err)
	}

	_, err = env.ordSvc.CreateOrder(ctx, staff.Principal, "staff-discount-1", orders.CreateOrderInput{
		PayMethod:     "CASH",
		DiscountTotal: 1000,
		Items: []orders.CreateOrderItemInput{
			{ProductID: prod.ID, Unit: "PCS", Qty: 1},
		},
	})
	if !errors.Is(err, orders.ErrForbiddenStaffOverride) {
		t.Fatalf("expected ErrForbiddenStaffOverride on DiscountTotal, got %v", err)
	}

	// Valid CASH order by STAFF: consumes 4 PCS across FEFO batches (all 3 from B-EARLY + 1 from B-LATER)
	idemKey := fmt.Sprintf("idem-%d", time.Now().UnixNano())
	first, err := env.ordSvc.CreateOrder(ctx, staff.Principal, idemKey, orders.CreateOrderInput{
		PayMethod:    "CASH",
		CashReceived: 70000,
		Items: []orders.CreateOrderItemInput{
			{ProductID: prod.ID, Unit: "PCS", Qty: 4},
		},
	})
	if err != nil {
		t.Fatalf("CreateOrder first: %v", err)
	}
	if first.Replayed {
		t.Fatalf("expected first CreateOrder Replayed=false")
	}
	firstView, ok := first.Order.(orders.OrderPublicView)
	if !ok {
		t.Fatalf("expected OrderPublicView for STAFF, got %T", first.Order)
	}
	if firstView.Status != "PAID" || firstView.GrandTotal != 64000 || firstView.ChangeAmount != 6000 {
		t.Fatalf("unexpected first order summary: %+v", firstView)
	}

	// Idempotent replay with same key must NOT deduct stock again
	replay, err := env.ordSvc.CreateOrder(ctx, staff.Principal, idemKey, orders.CreateOrderInput{
		PayMethod:    "CASH",
		CashReceived: 70000,
		Items: []orders.CreateOrderItemInput{
			{ProductID: prod.ID, Unit: "PCS", Qty: 4},
		},
	})
	if err != nil {
		t.Fatalf("CreateOrder replay: %v", err)
	}
	if !replay.Replayed {
		t.Fatalf("expected replay Replayed=true")
	}
	replayView := replay.Order.(orders.OrderPublicView)
	if replayView.ID != firstView.ID {
		t.Fatalf("replayed ID mismatch: got %s want %s", replayView.ID, firstView.ID)
	}

	// Verify FEFO remaining stock: started 8 (3+5), deducted 4 once -> 4 left in B-LATER only
	prods, _, err := env.catSvc.ListProducts(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListProducts: %v", err)
	}
	var found *catalog.ProductOwnerView
	for _, item := range prods {
		ov := item.(catalog.ProductOwnerView)
		if ov.ID == prod.ID {
			found = &ov
			break
		}
	}
	if found == nil || found.Stock != 4 {
		t.Fatalf("expected Stock=4 after FEFO idempotent replay, got %+v", found)
	}
}

func TestOrderHybridApprovalAndOwnerApprove(t *testing.T) {
	env := openOrderTestEnv(t)
	ctx := context.Background()
	owner, staff := setupTenantAndStaff(t, env, "hybrid")
	prod := seedFEFOProduct(t, env, owner.Principal, "Beras Premium 5kg", 150000, 10, 0)

	opened, err := env.shiftSvc.OpenShift(ctx, owner.Principal, shifts.OpenShiftInput{
		PICName:     "Owner Hybrid",
		OpeningCash: 100000,
	})
	if err != nil {
		t.Fatalf("OpenShift: %v", err)
	}
	if opened.ID == "" {
		t.Fatal("expected opened shift id")
	}

	// 1. STAFF CASH > default 500,000 limit (4 x 150,000 = 600,000) -> WAITING_APPROVAL
	highCash, err := env.ordSvc.CreateOrder(ctx, staff.Principal, fmt.Sprintf("cash-high-%d", time.Now().UnixNano()), orders.CreateOrderInput{
		PayMethod:    "CASH",
		CashReceived: 600000,
		Items: []orders.CreateOrderItemInput{
			{ProductID: prod.ID, Unit: "PCS", Qty: 4},
		},
	})
	if err != nil {
		t.Fatalf("CreateOrder high cash: %v", err)
	}
	hcView := highCash.Order.(orders.OrderPublicView)
	if hcView.Status != "WAITING_APPROVAL" {
		t.Fatalf("expected WAITING_APPROVAL for staff cash > 500k, got %s", hcView.Status)
	}

	// 2. Owner approves -> transitions to PAID & returns OrderOwnerView
	hcUUID, err := db.ParseUUID(hcView.ID)
	if err != nil {
		t.Fatalf("ParseUUID: %v", err)
	}
	approved, err := env.ordSvc.ApproveOrder(ctx, owner.Principal, hcUUID)
	if err != nil {
		t.Fatalf("ApproveOrder: %v", err)
	}
	appView, ok := approved.(orders.OrderOwnerView)
	if !ok || appView.Status != "PAID" {
		t.Fatalf("expected PAID OrderOwnerView, got %+v", approved)
	}

	shiftList, err := env.shiftSvc.ListShifts(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListShifts after approval: %v", err)
	}
	if shiftList.ActiveShift == nil {
		t.Fatal("expected active shift after approval")
	}
	active := shiftList.ActiveShift
	if active.CashInSales != 600000 {
		t.Fatalf("expected approved cash sale 600000 counted in shift, got %d", active.CashInSales)
	}
	if active.ExpectedCash == nil || *active.ExpectedCash != 700000 {
		t.Fatalf("expected shift expected_cash=700000 after approval, got %v", active.ExpectedCash)
	}

	// Approving again must return ErrInvalidOrderState
	if _, err := env.ordSvc.ApproveOrder(ctx, owner.Principal, hcUUID); !errors.Is(err, orders.ErrInvalidOrderState) {
		t.Fatalf("expected ErrInvalidOrderState on duplicate approve, got %v", err)
	}

	// 3. PENDING queue -> ConfirmPendingOrder (QRIS) -> QRIS payload generation
	pendResp, err := env.ordSvc.CreateOrder(ctx, staff.Principal, fmt.Sprintf("pend-%d", time.Now().UnixNano()), orders.CreateOrderInput{
		SaveAsPending: true,
		QueueLabel:    "Antrean 07",
		Items: []orders.CreateOrderItemInput{
			{ProductID: prod.ID, Unit: "PCS", Qty: 1},
		},
	})
	if err != nil {
		t.Fatalf("CreateOrder PENDING: %v", err)
	}
	pendView := pendResp.Order.(orders.OrderPublicView)
	if pendView.Status != "PENDING" {
		t.Fatalf("expected PENDING, got %s", pendView.Status)
	}
	pendUUID, _ := db.ParseUUID(pendView.ID)
	if _, err := env.pool.Exec(ctx, `UPDATE orders SET ordered_at = NOW() - INTERVAL '2 days' WHERE id = $1 AND tenant_id = $2`, pendUUID, owner.Principal.TenantID); err != nil {
		t.Fatalf("age pending order: %v", err)
	}
	confirmed, err := env.ordSvc.ConfirmPendingOrder(ctx, staff.Principal, pendUUID, orders.CreateOrderInput{
		PayMethod: "QRIS",
		Items: []orders.CreateOrderItemInput{
			{ProductID: prod.ID, Unit: "PCS", Qty: 2},
		},
	})
	if err != nil {
		t.Fatalf("ConfirmPendingOrder: %v", err)
	}
	confView := confirmed.(orders.OrderPublicView)
	if confView.Status != "PAID" || confView.GrandTotal != 300000 {
		t.Fatalf("unexpected confirmed pending order: %+v", confView)
	}
	confirmedAt, err := time.Parse(time.RFC3339, confView.OrderedAt)
	if err != nil {
		t.Fatalf("parse confirmed ordered_at %q: %v", confView.OrderedAt, err)
	}
	if time.Since(confirmedAt) > 5*time.Minute {
		t.Fatalf("expected confirmed pending order ordered_at refreshed to now, got %s", confView.OrderedAt)
	}

	qrisShiftList, err := env.shiftSvc.ListShifts(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListShifts after QRIS confirm: %v", err)
	}
	if qrisShiftList.ActiveShift == nil {
		t.Fatal("expected active shift after QRIS confirm")
	}
	if qrisShiftList.ActiveShift.QrisInSales != 300000 {
		t.Fatalf("expected QRIS sales 300000 on shift, got %d", qrisShiftList.ActiveShift.QrisInSales)
	}
	if qrisShiftList.ActiveShift.ExpectedCash == nil || *qrisShiftList.ActiveShift.ExpectedCash != 700000 {
		t.Fatalf("QRIS must not change expected cash, got %v", qrisShiftList.ActiveShift.ExpectedCash)
	}

	if _, err := env.ordSvc.GetOrderQRIS(ctx, staff.Principal.TenantID, pendUUID); !errors.Is(err, orders.ErrQrisNotConfigured) {
		t.Fatalf("expected ErrQrisNotConfigured before QRIS setup, got %v", err)
	}

	staticQris := qris.BuildFallbackStaticQRIS("TOKO TEST ORDER")
	if _, err := env.authSvc.UpdateTenantSettings(ctx, owner.Principal.TenantID, auth.UpdateSettingsInput{
		QrisStaticPayload: &staticQris,
	}); err != nil {
		t.Fatalf("UpdateTenantSettings QRIS: %v", err)
	}

	qrisRes, err := env.ordSvc.GetOrderQRIS(ctx, staff.Principal.TenantID, pendUUID)
	if err != nil {
		t.Fatalf("GetOrderQRIS: %v", err)
	}
	if qrisRes.Amount != 300000 {
		t.Fatalf("unexpected QRIS amount: %+v", qrisRes)
	}
	if _, err := qris.ValidatePayload(qrisRes.Payload); err != nil {
		t.Fatalf("invalid generated dynamic QRIS (%v): %+v", err, qrisRes)
	}
}

func TestOrderConcurrencyLastStock(t *testing.T) {
	env := openOrderTestEnv(t)
	ctx := context.Background()
	owner, staff := setupTenantAndStaff(t, env, "conc")
	prod := seedFEFOProduct(t, env, owner.Principal, "Minyak Goreng 2L", 35000, 1, 0)

	const workers = 2
	var wg sync.WaitGroup
	startGate := make(chan struct{})
	results := make([]error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-startGate
			_, err := env.ordSvc.CreateOrder(ctx, staff.Principal, fmt.Sprintf("conc-%d-%d", time.Now().UnixNano(), idx), orders.CreateOrderInput{
				PayMethod:    "CASH",
				CashReceived: 50000,
				Items: []orders.CreateOrderItemInput{
					{ProductID: prod.ID, Unit: "PCS", Qty: 1},
				},
			})
			results[idx] = err
		}(i)
	}
	close(startGate)
	wg.Wait()

	var okCount, insufficientCount int
	for _, err := range results {
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, orders.ErrInsufficientStock):
			insufficientCount++
		default:
			t.Fatalf("unexpected error in concurrent checkout: %v", err)
		}
	}
	if okCount != 1 || insufficientCount != 1 {
		t.Fatalf("expected exactly 1 success and 1 ErrInsufficientStock, got ok=%d insufficient=%d results=%v", okCount, insufficientCount, results)
	}
}

func TestOrderTenantIsolationAndStaffNoHpp(t *testing.T) {
	env := openOrderTestEnv(t)
	ctx := context.Background()
	ownerA, staffA := setupTenantAndStaff(t, env, "isoA")
	ownerB, _ := setupTenantAndStaff(t, env, "isoB")
	prodA := seedFEFOProduct(t, env, ownerA.Principal, "Sabun Mandi", 8000, 10, 0)

	created, err := env.ordSvc.CreateOrder(ctx, staffA.Principal, fmt.Sprintf("iso-%d", time.Now().UnixNano()), orders.CreateOrderInput{
		PayMethod:    "CASH",
		CashReceived: 20000,
		Items: []orders.CreateOrderItemInput{
			{ProductID: prodA.ID, Unit: "PCS", Qty: 2},
		},
	})
	if err != nil {
		t.Fatalf("CreateOrder A: %v", err)
	}

	// Verify STAFF view JSON leaks zero HPP/cost fields
	staffList, etagA, err := env.ordSvc.ListOrders(ctx, staffA.Principal.TenantID, "STAFF", "")
	if err != nil {
		t.Fatalf("ListOrders STAFF: %v", err)
	}
	if etagA == "" || len(staffList) != 1 {
		t.Fatalf("expected 1 order and non-empty ETag, got len=%d etag=%q", len(staffList), etagA)
	}
	staffJSON, err := json.Marshal(staffList)
	if err != nil {
		t.Fatalf("Marshal staff list: %v", err)
	}
	for _, forbidden := range []string{"total_hpp", "unit_hpp", "batch_allocations", "unit_cost"} {
		if strings.Contains(string(staffJSON), forbidden) {
			t.Fatalf("STAFF JSON leaked %q: %s", forbidden, string(staffJSON))
		}
	}

	// Verify OWNER view DOES expose total_hpp & unit_hpp
	ownerList, _, err := env.ordSvc.ListOrders(ctx, ownerA.Principal.TenantID, "OWNER", "")
	if err != nil {
		t.Fatalf("ListOrders OWNER: %v", err)
	}
	ownerJSON, _ := json.Marshal(ownerList)
	if !strings.Contains(string(ownerJSON), `"total_hpp":2000`) {
		t.Fatalf("OWNER JSON missing expected total_hpp=2000: %s", string(ownerJSON))
	}

	// Verify Tenant B sees 0 orders and cannot touch Tenant A's order ID
	listB, _, err := env.ordSvc.ListOrders(ctx, ownerB.Principal.TenantID, "OWNER", "")
	if err != nil || len(listB) != 0 {
		t.Fatalf("expected 0 orders for Tenant B, got len=%d err=%v", len(listB), err)
	}
	ordAID, _ := db.ParseUUID(created.Order.(orders.OrderPublicView).ID)
	if _, err := env.ordSvc.GetOrderQRIS(ctx, ownerB.Principal.TenantID, ordAID); !errors.Is(err, orders.ErrOrderNotFound) {
		t.Fatalf("expected ErrOrderNotFound across tenants on GetOrderQRIS, got %v", err)
	}
	if _, err := env.ordSvc.ApproveOrder(ctx, ownerB.Principal, ordAID); !errors.Is(err, orders.ErrOrderNotFound) {
		t.Fatalf("expected ErrOrderNotFound across tenants on ApproveOrder, got %v", err)
	}
}

func TestInstallmentsAndVoidOrder(t *testing.T) {
	env := openOrderTestEnv(t)
	ctx := context.Background()
	owner, staff := setupTenantAndStaff(t, env, "voidinst")

	// Seed product with 10 base stock across 2 FEFO batches (4 + 6), price 5.000
	prod := seedFEFOProduct(t, env, owner.Principal, "Gula Pasir", 5000, 4, 6)

	// Hutang (UNPAID/DP) wajib memakai pelanggan bernama dengan nomor HP valid.
	cust, err := env.custSvc.CreateCustomer(ctx, owner.Principal.TenantID, customers.CreateCustomerInput{
		Name:    "Ibu Siti",
		PhoneWA: "0812-3456-7890",
	})
	if err != nil {
		t.Fatalf("CreateCustomer: %v", err)
	}

	if _, err := env.shiftSvc.OpenShift(ctx, owner.Principal, shifts.OpenShiftInput{
		PICName:     "Owner VoidInst",
		OpeningCash: 200000,
	}); err != nil {
		t.Fatalf("OpenShift: %v", err)
	}

	// 1. Create UNPAID order for 6 pcs = 30.000, DP 10.000 CASH (consumes 4 from B-EARLY + 2 from B-LATE)
	created, err := env.ordSvc.CreateOrder(ctx, staff.Principal, "idem-voidinst-1", orders.CreateOrderInput{
		PayMethod:  "UNPAID",
		CustomerID: cust.ID,
		DPAmount:   10000,
		DPMethod:   "CASH",
		Items: []orders.CreateOrderItemInput{
			{ProductID: prod.ID, Unit: "pcs", Qty: 6},
		},
	})
	if err != nil {
		t.Fatalf("CreateOrder UNPAID: %v", err)
	}
	ordID, _ := db.ParseUUID(created.Order.(orders.OrderPublicView).ID)

	// Overpayment (> remaining 20.000) rejected
	if _, err := env.ordSvc.AddInstallment(ctx, staff.Principal, ordID, orders.AddInstallmentInput{
		Amount:        25000,
		PaymentMethod: "CASH",
	}); !errors.Is(err, orders.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on overpay, got %v", err)
	}

	// Partial installment 10.000 stays UNPAID
	part, err := env.ordSvc.AddInstallment(ctx, staff.Principal, ordID, orders.AddInstallmentInput{
		Amount:        10000,
		PaymentMethod: "QRIS",
	})
	if err != nil {
		t.Fatalf("AddInstallment partial: %v", err)
	}
	pv := part.(orders.OrderPublicView)
	if pv.Status != "UNPAID" || pv.PaidTotal != 20000 {
		t.Fatalf("expected UNPAID paid=20000, got status=%s paid=%d", pv.Status, pv.PaidTotal)
	}
	if pv.PaymentMethod == nil || *pv.PaymentMethod != "QRIS" {
		t.Fatalf("expected installment QRIS to update payment_method, got %v", pv.PaymentMethod)
	}

	// Final installment 10.000 transitions to PAID
	full, err := env.ordSvc.AddInstallment(ctx, staff.Principal, ordID, orders.AddInstallmentInput{
		Amount:        10000,
		PaymentMethod: "CASH",
	})
	if err != nil {
		t.Fatalf("AddInstallment full: %v", err)
	}
	fv := full.(orders.OrderPublicView)
	if fv.Status != "PAID" || fv.PaidTotal != 30000 {
		t.Fatalf("expected PAID paid=30000, got status=%s paid=%d", fv.Status, fv.PaidTotal)
	}

	// Verify stock before void is 4
	prodsBefore, _, err := env.catSvc.ListProducts(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListProducts before void: %v", err)
	}
	pBefore := prodsBefore[0].(catalog.ProductOwnerView)
	if pBefore.Stock != 4 {
		t.Fatalf("expected stock=4 before void, got %.2f", pBefore.Stock)
	}

	// STAFF cannot VoidOrder
	if _, err := env.ordSvc.VoidOrder(ctx, staff.Principal, ordID, "Kasir salah input"); !errors.Is(err, orders.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for STAFF void, got %v", err)
	}

	// OWNER VoidOrder succeeds and restores stock + batches back to 10 (4 + 6)
	voided, err := env.ordSvc.VoidOrder(ctx, owner.Principal, ordID, "Salah input qty pelanggan")
	if err != nil {
		t.Fatalf("VoidOrder OWNER: %v", err)
	}
	vv := voided.(orders.OrderOwnerView)
	if vv.Status != "VOIDED" || vv.VoidReason != "Salah input qty pelanggan" {
		t.Fatalf("unexpected voided order: %+v", vv)
	}

	shiftAfterVoid, err := env.shiftSvc.ListShifts(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListShifts after void: %v", err)
	}
	if shiftAfterVoid.ActiveShift == nil {
		t.Fatal("expected active shift after void")
	}
	if shiftAfterVoid.ActiveShift.CashInSales != 0 || shiftAfterVoid.ActiveShift.QrisInSales != 0 {
		t.Fatalf("expected voided sales excluded from shift, got cash=%d qris=%d", shiftAfterVoid.ActiveShift.CashInSales, shiftAfterVoid.ActiveShift.QrisInSales)
	}
	if shiftAfterVoid.ActiveShift.ExpectedCash == nil || *shiftAfterVoid.ActiveShift.ExpectedCash != 200000 {
		t.Fatalf("expected open shift expected_cash back to 200000 after void, got %v", shiftAfterVoid.ActiveShift.ExpectedCash)
	}

	prodsAfter, _, err := env.catSvc.ListProducts(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListProducts after void: %v", err)
	}
	pAfter := prodsAfter[0].(catalog.ProductOwnerView)
	if pAfter.Stock != 10 {
		t.Fatalf("expected restored stock=10 after void, got %.2f", pAfter.Stock)
	}
	if len(pAfter.Batches) != 2 || pAfter.Batches[0].RemainingQty != 4 || pAfter.Batches[1].RemainingQty != 6 {
		t.Fatalf("expected restored batch qtys 4 & 6, got %+v", pAfter.Batches)
	}

	// Double-void rejected
	if _, err := env.ordSvc.VoidOrder(ctx, owner.Principal, ordID, "Void kedua"); !errors.Is(err, orders.ErrInvalidOrderState) {
		t.Fatalf("expected ErrInvalidOrderState on double void, got %v", err)
	}
}

func TestOrderRejectsArchivedProduct(t *testing.T) {
	env := openOrderTestEnv(t)
	ctx := context.Background()
	owner, staff := setupTenantAndStaff(t, env, "archived")

	prod := seedFEFOProduct(t, env, owner.Principal, "Kopi Bubuk", 4000, 5, 0)
	prodID, err := db.ParseUUID(prod.ID)
	if err != nil {
		t.Fatalf("ParseUUID: %v", err)
	}
	if _, err := env.pool.Exec(ctx, "UPDATE products SET is_active = false WHERE id = $1", prodID); err != nil {
		t.Fatalf("archive product: %v", err)
	}

	_, err = env.ordSvc.CreateOrder(ctx, staff.Principal, "idem-archived-1", orders.CreateOrderInput{
		PayMethod:    "CASH",
		CashReceived: 4000,
		Items:        []orders.CreateOrderItemInput{{ProductID: prod.ID, Unit: "pcs", Qty: 1}},
	})
	if !errors.Is(err, orders.ErrProductArchived) {
		t.Fatalf("expected ErrProductArchived on new order, got %v", err)
	}
}

func TestUnpaidRequiresCustomerIdentity(t *testing.T) {
	env := openOrderTestEnv(t)
	ctx := context.Background()
	owner, staff := setupTenantAndStaff(t, env, "debtcust")

	prod := seedFEFOProduct(t, env, owner.Principal, "Teh Celup", 10000, 10, 0)
	item := []orders.CreateOrderItemInput{{ProductID: prod.ID, Unit: "pcs", Qty: 1}}

	// (a) UNPAID tanpa pelanggan sama sekali -> ditolak.
	if _, err := env.ordSvc.CreateOrder(ctx, staff.Principal, "idem-debt-1", orders.CreateOrderInput{
		PayMethod: "UNPAID",
		Items:     item,
	}); !errors.Is(err, orders.ErrCustomerIdentityNeeded) {
		t.Fatalf("expected ErrCustomerIdentityNeeded without customer, got %v", err)
	}

	// (b) Pelanggan default walau diberi nomor HP -> tetap ditolak.
	all, err := env.custSvc.ListCustomers(ctx, owner.Principal.TenantID)
	if err != nil {
		t.Fatalf("ListCustomers: %v", err)
	}
	var defaultCust customers.CustomerDTO
	for _, c := range all {
		if c.IsDefault {
			defaultCust = c
			break
		}
	}
	if defaultCust.ID == "" {
		t.Fatalf("expected seeded default customer")
	}
	defaultID, err := db.ParseUUID(defaultCust.ID)
	if err != nil {
		t.Fatalf("ParseUUID(default): %v", err)
	}
	if _, err := env.custSvc.UpdateCustomer(ctx, owner.Principal.TenantID, defaultID, customers.UpdateCustomerInput{
		Name:        defaultCust.Name,
		PhoneWA:     "081200000000",
		DefaultTier: defaultCust.DefaultTier,
		Type:        defaultCust.Type,
	}); err != nil {
		t.Fatalf("UpdateCustomer(default): %v", err)
	}
	if _, err := env.ordSvc.CreateOrder(ctx, staff.Principal, "idem-debt-2", orders.CreateOrderInput{
		PayMethod:  "UNPAID",
		CustomerID: defaultCust.ID,
		Items:      item,
	}); !errors.Is(err, orders.ErrCustomerIdentityNeeded) {
		t.Fatalf("expected ErrCustomerIdentityNeeded for default customer, got %v", err)
	}

	// (c) UNPAID tanpa HP valid -> ditolak.
	noPhone, err := env.custSvc.CreateCustomer(ctx, owner.Principal.TenantID, customers.CreateCustomerInput{
		Name:    "Bapak Tanpa HP",
		PhoneWA: "0812",
	})
	if err != nil {
		t.Fatalf("CreateCustomer(noPhone): %v", err)
	}
	if _, err := env.ordSvc.CreateOrder(ctx, staff.Principal, "idem-debt-3", orders.CreateOrderInput{
		PayMethod:  "UNPAID",
		CustomerID: noPhone.ID,
		Items:      item,
	}); !errors.Is(err, orders.ErrCustomerIdentityNeeded) {
		t.Fatalf("expected ErrCustomerIdentityNeeded for invalid phone, got %v", err)
	}

	// (d) UNPAID dengan pelanggan bernama + HP valid (10+ digit) -> lolos.
	valid, err := env.custSvc.CreateCustomer(ctx, owner.Principal.TenantID, customers.CreateCustomerInput{
		Name:    "Bapak Budi",
		PhoneWA: "0812-3456-7890",
	})
	if err != nil {
		t.Fatalf("CreateCustomer(valid): %v", err)
	}
	created, err := env.ordSvc.CreateOrder(ctx, staff.Principal, "idem-debt-4", orders.CreateOrderInput{
		PayMethod:  "UNPAID",
		CustomerID: valid.ID,
		DPAmount:   5000,
		DPMethod:   "CASH",
		Items:      item,
	})
	if err != nil {
		t.Fatalf("CreateOrder UNPAID with valid customer: %v", err)
	}
	view := created.Order.(orders.OrderPublicView)
	if view.Status != "UNPAID" {
		t.Fatalf("expected UNPAID order, got %s", view.Status)
	}
}

func TestStaffCashRequiresOpenShift(t *testing.T) {
	env := openOrderTestEnv(t)
	ctx := context.Background()
	owner, staff := setupTenantAndStaff(t, env, "noshift")
	prod := seedFEFOProduct(t, env, owner.Principal, "Teh Kotak", 10000, 10, 0)
	item := []orders.CreateOrderItemInput{{ProductID: prod.ID, Unit: "PCS", Qty: 1}}

	_, err := env.ordSvc.CreateOrder(ctx, staff.Principal, fmt.Sprintf("cash-noshift-%d", time.Now().UnixNano()), orders.CreateOrderInput{
		PayMethod:        "CASH",
		CashReceived:     10000,
		RequireOpenShift: true,
		Items:            item,
	})
	if !errors.Is(err, orders.ErrShiftNotOpen) {
		t.Fatalf("expected ErrShiftNotOpen on staff cash checkout, got %v", err)
	}

	pending, err := env.ordSvc.CreateOrder(ctx, staff.Principal, fmt.Sprintf("pend-noshift-%d", time.Now().UnixNano()), orders.CreateOrderInput{
		SaveAsPending: true,
		Items:         item,
	})
	if err != nil {
		t.Fatalf("CreateOrder PENDING: %v", err)
	}
	pendID, err := db.ParseUUID(pending.Order.(orders.OrderPublicView).ID)
	if err != nil {
		t.Fatalf("ParseUUID pending: %v", err)
	}
	if _, err := env.ordSvc.ConfirmPendingOrder(ctx, staff.Principal, pendID, orders.CreateOrderInput{
		PayMethod:    "CASH",
		CashReceived: 10000,
		Items:        item,
	}); !errors.Is(err, orders.ErrShiftNotOpen) {
		t.Fatalf("expected ErrShiftNotOpen on cash confirm, got %v", err)
	}

	cust, err := env.custSvc.CreateCustomer(ctx, owner.Principal.TenantID, customers.CreateCustomerInput{
		Name:    "Pak Budi",
		PhoneWA: "0812-1111-2222",
	})
	if err != nil {
		t.Fatalf("CreateCustomer: %v", err)
	}
	debt, err := env.ordSvc.CreateOrder(ctx, staff.Principal, fmt.Sprintf("debt-noshift-%d", time.Now().UnixNano()), orders.CreateOrderInput{
		PayMethod:  "UNPAID",
		CustomerID: cust.ID,
		Items:      []orders.CreateOrderItemInput{{ProductID: prod.ID, Unit: "PCS", Qty: 2}},
	})
	if err != nil {
		t.Fatalf("CreateOrder UNPAID: %v", err)
	}
	debtID, err := db.ParseUUID(debt.Order.(orders.OrderPublicView).ID)
	if err != nil {
		t.Fatalf("ParseUUID debt: %v", err)
	}
	if _, err := env.ordSvc.AddInstallment(ctx, staff.Principal, debtID, orders.AddInstallmentInput{
		Amount:        5000,
		PaymentMethod: "CASH",
	}); !errors.Is(err, orders.ErrShiftNotOpen) {
		t.Fatalf("expected ErrShiftNotOpen on cash installment, got %v", err)
	}

	if _, err := env.shiftSvc.OpenShift(ctx, owner.Principal, shifts.OpenShiftInput{
		PICName:     "Kasir Pagi",
		OpeningCash: 50000,
	}); err != nil {
		t.Fatalf("OpenShift: %v", err)
	}
	if _, err := env.ordSvc.ConfirmPendingOrder(ctx, staff.Principal, pendID, orders.CreateOrderInput{
		PayMethod:    "CASH",
		CashReceived: 10000,
		Items:        item,
	}); err != nil {
		t.Fatalf("ConfirmPendingOrder after opening shift: %v", err)
	}
	if _, err := env.ordSvc.AddInstallment(ctx, staff.Principal, debtID, orders.AddInstallmentInput{
		Amount:        5000,
		PaymentMethod: "CASH",
	}); err != nil {
		t.Fatalf("AddInstallment after opening shift: %v", err)
	}
}

func TestVoidClosedShiftAdjustsExpected(t *testing.T) {
	env := openOrderTestEnv(t)
	ctx := context.Background()
	owner, staff := setupTenantAndStaff(t, env, "voidclosed")
	prod := seedFEFOProduct(t, env, owner.Principal, "Kopi Bubuk", 50000, 10, 0)

	opened, err := env.shiftSvc.OpenShift(ctx, owner.Principal, shifts.OpenShiftInput{
		PICName:     "Owner Closed",
		OpeningCash: 100000,
	})
	if err != nil {
		t.Fatalf("OpenShift: %v", err)
	}
	created, err := env.ordSvc.CreateOrder(ctx, staff.Principal, fmt.Sprintf("cash-closed-%d", time.Now().UnixNano()), orders.CreateOrderInput{
		PayMethod:    "CASH",
		CashReceived: 50000,
		Items:        []orders.CreateOrderItemInput{{ProductID: prod.ID, Unit: "PCS", Qty: 1}},
	})
	if err != nil {
		t.Fatalf("CreateOrder: %v", err)
	}
	ordID, err := db.ParseUUID(created.Order.(orders.OrderPublicView).ID)
	if err != nil {
		t.Fatalf("ParseUUID order: %v", err)
	}
	shiftID, err := db.ParseUUID(opened.ID)
	if err != nil {
		t.Fatalf("ParseUUID shift: %v", err)
	}
	actual := int64(150000)
	if _, err := env.shiftSvc.CloseShift(ctx, owner.Principal, shiftID, shifts.CloseShiftInput{ActualCash: &actual}); err != nil {
		t.Fatalf("CloseShift: %v", err)
	}
	if _, err := env.ordSvc.VoidOrder(ctx, owner.Principal, ordID, "Salah input pelanggan"); err != nil {
		t.Fatalf("VoidOrder: %v", err)
	}

	list, err := env.shiftSvc.ListShifts(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListShifts after void: %v", err)
	}
	if list.ActiveShift != nil || len(list.History) != 1 {
		t.Fatalf("expected one closed shift, got %+v", list)
	}
	closed := list.History[0]
	if closed.CashInSales != 0 {
		t.Fatalf("expected voided cash sale removed from closed shift, got %d", closed.CashInSales)
	}
	if closed.ExpectedCash == nil || *closed.ExpectedCash != 100000 {
		t.Fatalf("expected closed shift expected_cash adjusted to 100000, got %v", closed.ExpectedCash)
	}
	if closed.Variance == nil || *closed.Variance != 50000 {
		t.Fatalf("expected closed shift variance recomputed to 50000, got %v", closed.Variance)
	}
}

func TestNormalizeOrdersLimit(t *testing.T) {
	cases := []struct {
		in   int
		want int32
	}{
		{-100, orders.DefaultOrdersLimit},
		{-1, orders.DefaultOrdersLimit},
		{0, orders.DefaultOrdersLimit},
		{1, 1},
		{50, 50},
		{200, 200},
		{500, orders.MaxOrdersLimit},
		{501, orders.MaxOrdersLimit},
		{10000, orders.MaxOrdersLimit},
	}
	for _, tc := range cases {
		if got := orders.NormalizeOrdersLimit(tc.in); got != tc.want {
			t.Fatalf("NormalizeOrdersLimit(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestListOrdersLimitAndClamping(t *testing.T) {
	env := openOrderTestEnv(t)
	ctx := context.Background()
	owner, staff := setupTenantAndStaff(t, env, "limit")
	prod := seedFEFOProduct(t, env, owner.Principal, "Air Mineral", 5000, 10, 0)

	// Create 3 real orders with items & FEFO batch allocations, oldest to newest.
	orderIDs := make([]string, 3)
	for i := 0; i < 3; i++ {
		res, err := env.ordSvc.CreateOrder(ctx, staff.Principal, fmt.Sprintf("limit-real-%d-%d", time.Now().UnixNano(), i), orders.CreateOrderInput{
			PayMethod:    "CASH",
			CashReceived: 5000,
			Items:        []orders.CreateOrderItemInput{{ProductID: prod.ID, Unit: "PCS", Qty: 1}},
		})
		if err != nil {
			t.Fatalf("CreateOrder(%d): %v", i, err)
		}
		ov := res.Order.(orders.OrderPublicView)
		orderIDs[i] = ov.ID
		oid, err := db.ParseUUID(ov.ID)
		if err != nil {
			t.Fatalf("ParseUUID(%s): %v", ov.ID, err)
		}
		// Keep newest orders ahead of synthetic history rows inserted below.
		if _, err := env.pool.Exec(ctx,
			`UPDATE orders SET ordered_at = NOW() + make_interval(mins => $3) WHERE id = $1 AND tenant_id = $2`,
			oid, owner.Principal.TenantID, i+1,
		); err != nil {
			t.Fatalf("set ordered_at(%d): %v", i, err)
		}
	}

	// Insert 205 older historical rows so total = 208 (> default 200).
	if _, err := env.pool.Exec(ctx, `
		INSERT INTO orders (tenant_id, order_number, idempotency_key, status, channel, grand_total, paid_total, created_by, ordered_at)
		SELECT $1, 'HIST-' || lpad(gs::text, 4, '0'), 'hist-idem-' || gs, 'PAID', 'POS', 1000, 1000, $2, NOW() - make_interval(mins => 300 - gs)
		FROM generate_series(1, 205) AS gs
	`, owner.Principal.TenantID, owner.Principal.UserID); err != nil {
		t.Fatalf("seed historical orders: %v", err)
	}

	// Limit=2 returns only the 2 newest orders with their items and owner batch allocations.
	top2, etag2, err := env.ordSvc.ListOrders(ctx, owner.Principal.TenantID, "OWNER", "", 2)
	if err != nil {
		t.Fatalf("ListOrders(limit=2): %v", err)
	}
	if len(top2) != 2 {
		t.Fatalf("expected 2 orders for limit=2, got %d", len(top2))
	}
	first := top2[0].(orders.OrderOwnerView)
	second := top2[1].(orders.OrderOwnerView)
	if first.ID != orderIDs[2] || second.ID != orderIDs[1] {
		t.Fatalf("unexpected newest order IDs: got [%s, %s], want [%s, %s]", first.ID, second.ID, orderIDs[2], orderIDs[1])
	}
	if len(first.Items) != 1 || len(first.Items[0].BatchAllocations) != 1 {
		t.Fatalf("expected items and batch allocations on latest order, got %+v", first.Items)
	}

	// Default (omitted), 0, and negative fall back to 200.
	defList, etagDef, err := env.ordSvc.ListOrders(ctx, owner.Principal.TenantID, "OWNER", "")
	if err != nil {
		t.Fatalf("ListOrders(default): %v", err)
	}
	if len(defList) != orders.DefaultOrdersLimit {
		t.Fatalf("expected default limit %d, got %d", orders.DefaultOrdersLimit, len(defList))
	}
	if etagDef == etag2 {
		t.Fatalf("expected distinct ETags for default limit vs limit=2, both %s", etagDef)
	}
	if zeroList, etagZero, err := env.ordSvc.ListOrders(ctx, owner.Principal.TenantID, "OWNER", "", 0); err != nil || len(zeroList) != orders.DefaultOrdersLimit || etagZero != etagDef {
		t.Fatalf("expected limit=0 to match default (200, %s), got len=%d etag=%s err=%v", etagDef, len(zeroList), etagZero, err)
	}
	if negList, etagNeg, err := env.ordSvc.ListOrders(ctx, owner.Principal.TenantID, "OWNER", "", -5); err != nil || len(negList) != orders.DefaultOrdersLimit || etagNeg != etagDef {
		t.Fatalf("expected limit=-5 to match default (200, %s), got len=%d etag=%s err=%v", etagDef, len(negList), etagNeg, err)
	}

	// Status filter + limit work together.
	paidOne, _, err := env.ordSvc.ListOrders(ctx, owner.Principal.TenantID, "STAFF", "PAID", 1)
	if err != nil {
		t.Fatalf("ListOrders(PAID, limit=1): %v", err)
	}
	if len(paidOne) != 1 || paidOne[0].(orders.OrderPublicView).ID != orderIDs[2] {
		t.Fatalf("unexpected PAID limit=1 result: %+v", paidOne)
	}

	// Over-limit clamps to MaxOrdersLimit (500), matching ETag for 500.
	etag500, err := env.ordSvc.OrdersETag(ctx, owner.Principal.TenantID, "OWNER", "", orders.MaxOrdersLimit)
	if err != nil {
		t.Fatalf("OrdersETag(500): %v", err)
	}
	clamped, etagOver, err := env.ordSvc.ListOrders(ctx, owner.Principal.TenantID, "OWNER", "", 9999)
	if err != nil {
		t.Fatalf("ListOrders(9999): %v", err)
	}
	if len(clamped) != 208 {
		t.Fatalf("expected all 208 orders when clamped to 500, got %d", len(clamped))
	}
	if etagOver != etag500 {
		t.Fatalf("expected clamped ETag %s to match limit=500 ETag %s", etagOver, etag500)
	}
}

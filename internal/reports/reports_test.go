package reports_test

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/catalog"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/customers"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/orders"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/qris"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/reports"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/shifts"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/storage"
)

func openReportsTestEnv(t *testing.T) (*auth.Service, *catalog.Service, *orders.Service, *shifts.Service, *reports.Service, *customers.Service) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping PostgreSQL reports integration test")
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
	return auth.NewService(pool, 14), catalog.NewService(pool, store), orders.NewService(pool), shifts.NewService(pool), reports.NewService(pool), customers.NewService(pool)
}

func TestReportSummaryCSVAndSettings(t *testing.T) {
	authSvc, catSvc, ordSvc, shiftSvc, repSvc, custSvc := openReportsTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: fmt.Sprintf("Toko Laporan %d", suffix),
		FullName:  "Owner Laporan",
		Email:     fmt.Sprintf("laporan-%d@serambi.test", suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("RegisterTenantOwner: %v", err)
	}

	// UpdateTenantSettings: valid QRIS + store info + approval mode
	staticQris := qris.BuildFallbackStaticQRIS("TOKO LAPORAN JAYA")
	newName := "Toko Laporan Jaya"
	newMode := "APPROVAL_ONLY"
	newLimit := int64(250000)
	updatedSettings, err := authSvc.UpdateTenantSettings(ctx, owner.Principal.TenantID, auth.UpdateSettingsInput{
		StoreName:              &newName,
		QrisStaticPayload:      &staticQris,
		StaffPaymentMode:       &newMode,
		StaffCashApprovalLimit: &newLimit,
	})
	if err != nil {
		t.Fatalf("UpdateTenantSettings valid: %v", err)
	}
	if updatedSettings.StoreName != newName || updatedSettings.StaffPaymentMode != newMode || updatedSettings.StaffCashApprovalLimit != 250000 {
		t.Fatalf("unexpected updated settings: %+v", updatedSettings)
	}

	// Invalid QRIS must return ErrInvalidSettings
	badQris := "000201BADQRIS"
	if _, err := authSvc.UpdateTenantSettings(ctx, owner.Principal.TenantID, auth.UpdateSettingsInput{
		QrisStaticPayload: &badQris,
	}); !errors.Is(err, auth.ErrInvalidSettings) {
		t.Fatalf("expected ErrInvalidSettings on invalid QRIS, got %v", err)
	}

	// Open shift so CSV shift export has a row
	sh, err := shiftSvc.OpenShift(ctx, owner.Principal, shifts.OpenShiftInput{
		PICName:     "Owner",
		OpeningCash: 100000,
	})
	if err != nil {
		t.Fatalf("OpenShift: %v", err)
	}
	shID, _ := db.ParseUUID(sh.ID)

	// Seed expiring product (expires in 10 days) and low-stock product (stock 2 <= min 5)
	expSoon := time.Now().AddDate(0, 0, 10).Format("2006-01-02")
	prodA, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		SKU:         fmt.Sprintf("REP-A-%d", suffix%100000),
		Name:        "Susu UHT",
		Stock:       12,
		MinStock:    5,
		TrackExpiry: true,
		Units:       []catalog.UnitPayload{{Unit: "pcs", Conversion: 1, RetailPrice: 6000}},
		Batches: []catalog.BatchInput{
			{Code: "B-EXP-1", ExpiryDate: expSoon, RemainingQty: 12, UnitCost: 4000, Notes: "Batch cepat exp"},
		},
	})
	if err != nil {
		t.Fatalf("CreateProduct A: %v", err)
	}
	prodAID, _ := db.ParseUUID(prodA.ID)

	// Write-off 2 damaged pcs -> loss = 2 * 4000 = 8000
	if _, err := catSvc.WriteOff(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodAID, catalog.WriteOffInput{
		BatchCode: "B-EXP-1",
		Qty:       2,
		Type:      "EXPIRED_DAMAGED",
		Reason:    "Kemasan penyok",
	}); err != nil {
		t.Fatalf("WriteOff: %v", err)
	}

	prodB, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		SKU:      fmt.Sprintf("REP-B-%d", suffix%100000),
		Name:     "Gula Merah",
		Stock:    2,
		MinStock: 5,
		Units:    []catalog.UnitPayload{{Unit: "kg", Conversion: 1, RetailPrice: 15000}},
	})
	if err != nil {
		t.Fatalf("CreateProduct B: %v", err)
	}

	// Order 1: PAID CASH 3 pcs Susu = 18.000 (HPP 12.000)
	if _, err := ordSvc.CreateOrder(ctx, owner.Principal, "rep-ord-1", orders.CreateOrderInput{
		PayMethod:    "CASH",
		CashReceived: 20000,
		Items:        []orders.CreateOrderItemInput{{ProductID: prodA.ID, Unit: "pcs", Qty: 3}},
	}); err != nil {
		t.Fatalf("CreateOrder 1: %v", err)
	}

	// Order 2: UNPAID 1 kg Gula = 15.000, DP 5.000 QRIS -> receivable 10.000
	debtCust, err := custSvc.CreateCustomer(ctx, owner.Principal.TenantID, customers.CreateCustomerInput{
		Name:    "Ibu Laporan",
		PhoneWA: "081234567890",
	})
	if err != nil {
		t.Fatalf("CreateCustomer UNPAID: %v", err)
	}
	if _, err := ordSvc.CreateOrder(ctx, owner.Principal, "rep-ord-2", orders.CreateOrderInput{
		PayMethod:  "UNPAID",
		CustomerID: debtCust.ID,
		DPAmount:   5000,
		DPMethod:   "QRIS",
		Items:      []orders.CreateOrderItemInput{{ProductID: prodB.ID, Unit: "kg", Qty: 1}},
	}); err != nil {
		t.Fatalf("CreateOrder 2: %v", err)
	}

	// Order 3: Created then VOIDED -> excluded from revenue/HPP, counted in void_count
	ord3, err := ordSvc.CreateOrder(ctx, owner.Principal, "rep-ord-3", orders.CreateOrderInput{
		PayMethod:    "CASH",
		CashReceived: 10000,
		Items:        []orders.CreateOrderItemInput{{ProductID: prodA.ID, Unit: "pcs", Qty: 1}},
	})
	if err != nil {
		t.Fatalf("CreateOrder 3: %v", err)
	}
	ord3ID, _ := db.ParseUUID(ord3.Order.(orders.OrderOwnerView).ID)
	if _, err := ordSvc.VoidOrder(ctx, owner.Principal, ord3ID, "Salah pencet"); err != nil {
		t.Fatalf("VoidOrder 3: %v", err)
	}

	sum, err := repSvc.GetSummary(ctx, owner.Principal.TenantID, "today", "", "")
	if err != nil {
		t.Fatalf("GetSummary: %v", err)
	}
	if sum.RecordedRevenue != 33000 {
		t.Fatalf("expected recorded_revenue=33000, got %d", sum.RecordedRevenue)
	}
	if sum.CashTotal != 18000 || sum.QRISTotal != 5000 || sum.ReceivableTotal != 10000 {
		t.Fatalf("unexpected payment/receivable totals: cash=%d qris=%d rec=%d", sum.CashTotal, sum.QRISTotal, sum.ReceivableTotal)
	}
	if sum.TotalHPP != 12000 || sum.GrossProfit != 21000 || sum.WriteOffLoss != 8000 || sum.NetProfit != 13000 {
		t.Fatalf("unexpected profit breakdown: %+v", sum)
	}
	if sum.PaidCount != 1 || sum.UnpaidCount != 1 || sum.VoidCount != 1 || sum.VoidTotal != 6000 {
		t.Fatalf("unexpected status counts: %+v", sum)
	}
	if len(sum.LowStock) != 1 || sum.LowStock[0].ProductID != prodB.ID {
		t.Fatalf("expected 1 low stock item (%s), got %+v", prodB.ID, sum.LowStock)
	}
	if len(sum.ExpiringBatches) != 1 || sum.ExpiringBatches[0].BatchCode != "B-EXP-1" {
		t.Fatalf("expected 1 expiring batch, got %+v", sum.ExpiringBatches)
	}
	if len(sum.WriteOffs) != 1 || sum.WriteOffs[0].ProductName != "Susu UHT" || sum.WriteOffs[0].Type != "EXPIRED_DAMAGED" || sum.WriteOffs[0].LossAmount != 8000 {
		t.Fatalf("expected 1 damaged write-off row, got %+v", sum.WriteOffs)
	}
	if len(sum.SalesMatrix) != 2 {
		t.Fatalf("expected 2 SKU rows in sales_matrix, got %d", len(sum.SalesMatrix))
	}

	// CSV Sales export
	salesBytes, salesFilename, err := repSvc.ExportSalesCSV(ctx, owner.Principal.TenantID, "today", "", "")
	if err != nil || !strings.HasPrefix(salesFilename, "serambi-barang-today-") {
		t.Fatalf("ExportSalesCSV: err=%v filename=%s", err, salesFilename)
	}
	salesRecords, err := csv.NewReader(strings.NewReader(string(salesBytes))).ReadAll()
	if err != nil || len(salesRecords) != 3 { // header + 2 SKUs
		t.Fatalf("unexpected sales CSV records (%d): %v", len(salesRecords), err)
	}

	// Close shift and test ExportShiftsCSV
	actual := int64(118000)
	if _, err := shiftSvc.CloseShift(ctx, owner.Principal, shID, shifts.CloseShiftInput{ActualCash: &actual}); err != nil {
		t.Fatalf("CloseShift: %v", err)
	}
	shiftBytes, shiftFilename, err := repSvc.ExportShiftsCSV(ctx, owner.Principal.TenantID, "today", "", "")
	if err != nil || !strings.HasPrefix(shiftFilename, "serambi-shift-laci-today-") {
		t.Fatalf("ExportShiftsCSV: err=%v filename=%s", err, shiftFilename)
	}
	shiftRecords, err := csv.NewReader(strings.NewReader(string(shiftBytes))).ReadAll()
	if err != nil || len(shiftRecords) != 2 { // header + 1 shift
		t.Fatalf("unexpected shift CSV records (%d): %v", len(shiftRecords), err)
	}
}

func TestResolvePeriodUsesJakartaTimezone(t *testing.T) {
	// 22:30 UTC on 14 Dec == 05:30 WIB on 15 Dec; "today" must follow WIB.
	nowUTC := time.Date(2026, 12, 14, 22, 30, 0, 0, time.UTC)
	start, end, canonical, _, err := reports.ResolvePeriod("today", "", "", nowUTC)
	if err != nil {
		t.Fatalf("ResolvePeriod: %v", err)
	}
	loc := time.FixedZone("Asia/Jakarta", 7*60*60)
	wantStart := time.Date(2026, 12, 15, 0, 0, 0, 0, loc)
	if canonical != "today" || !start.Equal(wantStart) || !end.Equal(wantStart.AddDate(0, 0, 1)) {
		t.Fatalf("expected WIB day %s..%s, got %s..%s", wantStart, wantStart.AddDate(0, 0, 1), start, end)
	}

	start7d, _, _, _, err := reports.ResolvePeriod("7d", "", "", nowUTC)
	if err != nil {
		t.Fatalf("ResolvePeriod 7d: %v", err)
	}
	if !start7d.Equal(time.Date(2026, 12, 9, 0, 0, 0, 0, loc)) {
		t.Fatalf("expected 7d start 2026-12-09 WIB, got %s", start7d)
	}
}

package purchases_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/catalog"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/purchases"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/storage"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// minimalWebP is a valid 12-byte RIFF/WEBP header recognized by http.DetectContentType.
var minimalWebP = []byte("RIFF\x1a\x00\x00\x00WEBPVP8 \x0e\x00\x00\x00\x30\x01\x00\x9d\x01\x2a\x01\x00\x01\x00\x02\x00\x34\x25")

func openPurchasesTestEnv(t *testing.T) (*pgxpool.Pool, *auth.Service, *catalog.Service, *purchases.Service, *storage.LocalStore, string) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping PostgreSQL purchases integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := db.RunMigrations(ctx, dsn); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	pool, err := db.NewPool(ctx, dsn)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	t.Cleanup(pool.Close)

	mediaDir := t.TempDir()
	store, err := storage.NewLocalStore(mediaDir)
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	return pool, auth.NewService(pool, 14), catalog.NewService(pool, store), purchases.NewService(pool, store), store, mediaDir
}

func TestNormalizeStatusAndPaymentStatus(t *testing.T) {
	validStatuses := map[string]string{
		"draft":          purchases.StatusDraft,
		" NEEDS_SUPPLIER ": purchases.StatusNeedsSupplier,
		"Completed":      purchases.StatusCompleted,
	}
	for raw, want := range validStatuses {
		got, err := purchases.NormalizeStatus(raw)
		if err != nil || got != want {
			t.Fatalf("NormalizeStatus(%q) = (%q, %v), want (%q, nil)", raw, got, err, want)
		}
	}
	if _, err := purchases.NormalizeStatus("VOIDED"); !errors.Is(err, purchases.ErrInvalidStatus) {
		t.Fatalf("expected ErrInvalidStatus for VOIDED, got %v", err)
	}

	validPayments := map[string]string{
		"unpaid":   purchases.PaymentUnpaid,
		" partial ": purchases.PaymentPartial,
		"PAID":     purchases.PaymentPaid,
	}
	for raw, want := range validPayments {
		got, err := purchases.NormalizePaymentStatus(raw)
		if err != nil || got != want {
			t.Fatalf("NormalizePaymentStatus(%q) = (%q, %v), want (%q, nil)", raw, got, err, want)
		}
	}
	if _, err := purchases.NormalizePaymentStatus("BON"); !errors.Is(err, purchases.ErrInvalidPaymentStatus) {
		t.Fatalf("expected ErrInvalidPaymentStatus for BON, got %v", err)
	}
}

func TestParseDatesAndTotals(t *testing.T) {
	fallback := time.Date(2026, 12, 20, 15, 30, 0, 0, time.UTC)

	d, err := purchases.ParsePurchaseDate("", fallback)
	if err != nil || !d.Valid || d.Time.Format("2006-01-02") != "2026-12-20" {
		t.Fatalf("empty date fallback failed: %+v err=%v", d, err)
	}

	d, err = purchases.ParsePurchaseDate("2026-05-09", fallback)
	if err != nil || d.Time.Format("2006-01-02") != "2026-05-09" {
		t.Fatalf("ISO date parse failed: %+v err=%v", d, err)
	}

	d, err = purchases.ParsePurchaseDate("09/05/2026", fallback)
	if err != nil || d.Time.Format("2006-01-02") != "2026-05-09" {
		t.Fatalf("DD/MM/YYYY date parse failed: %+v err=%v", d, err)
	}

	if _, err := purchases.ParsePurchaseDate("2026-13-45", fallback); !errors.Is(err, purchases.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for invalid date, got %v", err)
	}

	if got := purchases.ComputeItemSubtotal(2.5, 10000, nil); got != 25000 {
		t.Fatalf("ComputeItemSubtotal auto = %d, want 25000", got)
	}
	override := int64(24000)
	if got := purchases.ComputeItemSubtotal(2.5, 10000, &override); got != 24000 {
		t.Fatalf("ComputeItemSubtotal override = %d, want 24000", got)
	}
	if got := purchases.ComputePurchaseTotal(nil, []int64{12000, 8500}); got != 20500 {
		t.Fatalf("ComputePurchaseTotal auto = %d, want 20500", got)
	}
	totalOverride := int64(20000)
	if got := purchases.ComputePurchaseTotal(&totalOverride, []int64{12000, 8500}); got != 20000 {
		t.Fatalf("ComputePurchaseTotal override = %d, want 20000", got)
	}
	if got := purchases.ParseLimitParam("9999"); got != purchases.MaxListLimit {
		t.Fatalf("ParseLimitParam(9999) = %d, want %d", got, purchases.MaxListLimit)
	}
	if got := purchases.ParseLimitParam("abc"); got != purchases.DefaultListLimit {
		t.Fatalf("ParseLimitParam(abc) = %d, want %d", got, purchases.DefaultListLimit)
	}
}

func TestReceiptPhotoStorageAndURL(t *testing.T) {
	store, err := storage.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}

	key, err := store.Put(context.Background(), "tenant-abc", "nota.webp", "image/webp", minimalWebP)
	if err != nil {
		t.Fatalf("store.Put webp failed: %v", err)
	}
	if !strings.HasPrefix(key, "tenant-abc/") || !strings.HasSuffix(key, ".webp") {
		t.Fatalf("unexpected storage key %q", key)
	}
	if got := purchases.ResolveReceiptPhotoURL(store, key); got != "/media/"+key {
		t.Fatalf("ResolveReceiptPhotoURL = %q, want %q", got, "/media/"+key)
	}
	if got := purchases.ResolveReceiptPhotoURL(store, ""); got != "" {
		t.Fatalf("expected empty URL for empty key, got %q", got)
	}
	if _, err := store.Put(context.Background(), "tenant-abc", "evil.txt", "text/plain", []byte("not an image")); !errors.Is(err, storage.ErrUnsupportedMedia) {
		t.Fatalf("expected ErrUnsupportedMedia, got %v", err)
	}
}

func TestSuppliersAndPurchasesTenantIsolation(t *testing.T) {
	pool, authSvc, catSvc, purSvc, _, _ := openPurchasesTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	tokoA, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Kulakan A",
		FullName:  "Owner A",
		Email:     fmt.Sprintf("pur-a-%d@serambi.test", suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register A: %v", err)
	}
	tokoB, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Kulakan B",
		FullName:  "Owner B",
		Email:     fmt.Sprintf("pur-b-%d@serambi.test", suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register B: %v", err)
	}

	// Create supplier under Tenant A
	supA, err := purSvc.CreateSupplier(ctx, tokoA.Principal.TenantID, purchases.CreateSupplierInput{
		Name:    "Distributor Maju",
		Phone:   "081234567890",
		Address: "Jl. Pasar Baru 12",
		Notes:   "Kirim tiap Senin",
	})
	if err != nil {
		t.Fatalf("CreateSupplier A: %v", err)
	}
	supAUUID, _ := db.ParseUUID(supA.ID)

	// Tenant B cannot see or update Tenant A's supplier
	listSupB, err := purSvc.ListSuppliers(ctx, tokoB.Principal.TenantID)
	if err != nil {
		t.Fatalf("ListSuppliers B: %v", err)
	}
	if len(listSupB) != 0 {
		t.Fatalf("expected Tenant B suppliers empty, got %d", len(listSupB))
	}
	newName := "Bajakan"
	if _, err := purSvc.UpdateSupplier(ctx, tokoB.Principal.TenantID, supAUUID, purchases.UpdateSupplierInput{
		Name: &newName,
	}); !errors.Is(err, purchases.ErrSupplierNotFound) {
		t.Fatalf("expected ErrSupplierNotFound on cross-tenant supplier update, got %v", err)
	}

	// Create product under Tenant A
	prodA, err := catSvc.CreateProduct(ctx, tokoA.Principal.TenantID, tokoA.Principal.UserID, catalog.SaveProductInput{
		Name:        "Gula Pasir 1kg",
		CostPrice:   14000,
		Stock:       10,
		TrackExpiry: true,
		Units: []catalog.UnitPayload{
			{Unit: "PCS", Conversion: 1, RetailPrice: 17000},
			{Unit: "BAL", Conversion: 10, RetailPrice: 165000},
		},
	})
	if err != nil {
		t.Fatalf("CreateProduct A: %v", err)
	}

	// Tenant B cannot attach Tenant A's supplier or product when creating a purchase
	if _, err := purSvc.CreatePurchase(ctx, tokoB.Principal.TenantID, tokoB.Principal.UserID, purchases.CreatePurchaseInput{
		SupplierID: supA.ID,
		InvoiceNo:  "INV-X",
	}); !errors.Is(err, purchases.ErrSupplierNotFound) {
		t.Fatalf("expected ErrSupplierNotFound cross-tenant purchase supplier, got %v", err)
	}
	if _, err := purSvc.CreatePurchase(ctx, tokoB.Principal.TenantID, tokoB.Principal.UserID, purchases.CreatePurchaseInput{
		InvoiceNo: "INV-X2",
		Items: []purchases.CreatePurchaseItemInput{
			{ProductID: prodA.ID, UnitName: "PCS", Qty: 2, UnitCost: 14000},
		},
	}); !errors.Is(err, purchases.ErrProductNotFound) {
		t.Fatalf("expected ErrProductNotFound cross-tenant purchase product, got %v", err)
	}

	// Create NEEDS_SUPPLIER purchase under Tenant A (no supplier_id -> defaults to NEEDS_SUPPLIER)
	purNeeds, err := purSvc.CreatePurchase(ctx, tokoA.Principal.TenantID, tokoA.Principal.UserID, purchases.CreatePurchaseInput{
		InvoiceNo:    "INV-001",
		PurchaseDate: "2026-12-19",
		ApplyStock:   true,
		Items: []purchases.CreatePurchaseItemInput{
			{
				ProductID:  prodA.ID,
				UnitName:   "BAL",
				Qty:        2,
				UnitCost:   145000,
				ExpiryDate: "2027-06-30",
			},
		},
	})
	if err != nil {
		t.Fatalf("CreatePurchase needs supplier: %v", err)
	}
	if purNeeds.Status != purchases.StatusNeedsSupplier {
		t.Fatalf("expected default status NEEDS_SUPPLIER, got %q", purNeeds.Status)
	}
	if purNeeds.TotalAmount != 290000 {
		t.Fatalf("expected total 290000, got %d", purNeeds.TotalAmount)
	}
	if len(purNeeds.Items) != 1 || purNeeds.Items[0].BatchID == "" {
		t.Fatalf("expected created batch_id on purchase item, got %+v", purNeeds.Items)
	}

	// Verify stock incremented by 2 BAL * 10 = 20 PCS (10 + 20 = 30)
	var curStock pgtype.Numeric
	prodAUUID, _ := db.ParseUUID(prodA.ID)
	if err := pool.QueryRow(ctx, `SELECT current_stock FROM products WHERE id = $1 AND tenant_id = $2`, prodAUUID, tokoA.Principal.TenantID).Scan(&curStock); err != nil {
		t.Fatalf("query current_stock: %v", err)
	}
	if got := db.FloatFromNumeric(curStock); got != 30 {
		t.Fatalf("expected stock 30, got %v", got)
	}

	// Filter by status=NEEDS_SUPPLIER
	needsList, err := purSvc.ListPurchases(ctx, tokoA.Principal.TenantID, purchases.ListPurchasesFilter{
		Status: purchases.StatusNeedsSupplier,
	})
	if err != nil || len(needsList) != 1 || needsList[0].ID != purNeeds.ID {
		t.Fatalf("status filter mismatch: len=%d err=%v", len(needsList), err)
	}

	// Tenant B cannot see or mutate Tenant A's purchase
	listPurB, err := purSvc.ListPurchases(ctx, tokoB.Principal.TenantID, purchases.ListPurchasesFilter{})
	if err != nil || len(listPurB) != 0 {
		t.Fatalf("expected Tenant B purchases empty, got len=%d err=%v", len(listPurB), err)
	}
	purUUID, _ := db.ParseUUID(purNeeds.ID)
	if _, err := purSvc.GetPurchase(ctx, tokoB.Principal.TenantID, purUUID); !errors.Is(err, purchases.ErrPurchaseNotFound) {
		t.Fatalf("expected ErrPurchaseNotFound cross-tenant GetPurchase, got %v", err)
	}

	// Assign supplier and mark COMPLETED; verify supplier_id propagates to product_batches
	completed := purchases.StatusCompleted
	paid := purchases.PaymentPaid
	updated, err := purSvc.UpdatePurchase(ctx, tokoA.Principal.TenantID, purUUID, purchases.UpdatePurchaseInput{
		SupplierID:    &supA.ID,
		Status:        &completed,
		PaymentStatus: &paid,
	})
	if err != nil {
		t.Fatalf("UpdatePurchase: %v", err)
	}
	if updated.SupplierID != supA.ID || updated.SupplierName != supA.Name || updated.Status != purchases.StatusCompleted || updated.PaymentStatus != purchases.PaymentPaid {
		t.Fatalf("unexpected updated purchase: %+v", updated)
	}

	var batchSupplierID pgtype.UUID
	batchUUID, _ := db.ParseUUID(purNeeds.Items[0].BatchID)
	if err := pool.QueryRow(ctx, `SELECT supplier_id FROM product_batches WHERE id = $1 AND tenant_id = $2`, batchUUID, tokoA.Principal.TenantID).Scan(&batchSupplierID); err != nil {
		t.Fatalf("query batch supplier_id: %v", err)
	}
	if !batchSupplierID.Valid || batchSupplierID.String() != supA.ID {
		t.Fatalf("expected batch supplier_id=%s, got %+v", supA.ID, batchSupplierID)
	}

	// Filter by supplier_id
	bySup, err := purSvc.ListPurchases(ctx, tokoA.Principal.TenantID, purchases.ListPurchasesFilter{
		SupplierID: supAUUID,
	})
	if err != nil || len(bySup) != 1 || bySup[0].ID != purNeeds.ID {
		t.Fatalf("supplier_id filter mismatch: len=%d err=%v", len(bySup), err)
	}
}

func TestPurchaseReceiptPhotoUploadIsolation(t *testing.T) {
	_, authSvc, _, purSvc, _, mediaDir := openPurchasesTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	tokoA, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Nota A",
		FullName:  "Owner A",
		Email:     fmt.Sprintf("rcpt-a-%d@serambi.test", suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register A: %v", err)
	}
	tokoB, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Nota B",
		FullName:  "Owner B",
		Email:     fmt.Sprintf("rcpt-b-%d@serambi.test", suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register B: %v", err)
	}

	purA, err := purSvc.CreatePurchase(ctx, tokoA.Principal.TenantID, tokoA.Principal.UserID, purchases.CreatePurchaseInput{
		InvoiceNo: "INV-RCPT-1",
	})
	if err != nil {
		t.Fatalf("CreatePurchase: %v", err)
	}
	purUUID, _ := db.ParseUUID(purA.ID)

	// Cross-tenant upload must fail BEFORE writing any file under Tenant B's folder
	if _, _, err := purSvc.UploadReceiptPhoto(ctx, tokoB.Principal.TenantID, purUUID, "nota.webp", "image/webp", minimalWebP); !errors.Is(err, purchases.ErrPurchaseNotFound) {
		t.Fatalf("expected ErrPurchaseNotFound cross-tenant receipt upload, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(mediaDir, tokoB.Principal.TenantID.String())); !os.IsNotExist(err) {
		t.Fatalf("cross-tenant upload should not create storage dir for Tenant B")
	}

	// Valid WebP upload succeeds for Tenant A
	updated, key, err := purSvc.UploadReceiptPhoto(ctx, tokoA.Principal.TenantID, purUUID, "nota.webp", "image/webp", minimalWebP)
	if err != nil {
		t.Fatalf("UploadReceiptPhoto A: %v", err)
	}
	if !strings.HasPrefix(key, tokoA.Principal.TenantID.String()+"/") || !strings.HasSuffix(key, ".webp") {
		t.Fatalf("unexpected receipt key %q", key)
	}
	if updated.ReceiptPhotoURL != "/media/"+key {
		t.Fatalf("unexpected receipt URL %q", updated.ReceiptPhotoURL)
	}
}

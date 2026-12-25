package catalog_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/catalog"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/storage"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

func openCatalogTestEnv(t *testing.T) (*pgxpool.Pool, *auth.Service, *catalog.Service) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping PostgreSQL catalog integration test")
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

	store, err := storage.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	return pool, auth.NewService(pool, 14), catalog.NewService(pool, store)
}

func TestCatalogTenantIsolationAndStaffHppRedaction(t *testing.T) {
	_, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	tokoA, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Katalog A",
		FullName:  "Owner A",
		Email:     fmt.Sprintf("cat-a-%d@serambi.test", suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register A: %v", err)
	}
	tokoB, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Katalog B",
		FullName:  "Owner B",
		Email:     fmt.Sprintf("cat-b-%d@serambi.test", suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register B: %v", err)
	}

	created, err := catSvc.CreateProduct(ctx, tokoA.Principal.TenantID, tokoA.Principal.UserID, catalog.SaveProductInput{
		Name:        "Kopi Sachet Susu",
		Rack:        "ETALASE A1",
		CostPrice:   1150,
		TrackExpiry: true,
		Batches: []catalog.BatchInput{
			{Code: "KP-01", ExpiryDate: "2027-03-01", RemainingQty: 80, UnitCost: 1150, Notes: "Batch awal"},
		},
		Units: []catalog.UnitPayload{
			{Unit: "PCS", Conversion: 1, RetailPrice: 1500},
			{Unit: "RENTENG", Conversion: 10, RetailPrice: 14500},
		},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}

	// Tenant B must not see or mutate Tenant A's product
	listB, _, err := catSvc.ListProducts(ctx, tokoB.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListProducts B: %v", err)
	}
	if len(listB) != 0 {
		t.Fatalf("expected Tenant B catalog empty, got %d items", len(listB))
	}

	prodUUID, _ := db.ParseUUID(created.ID)
	if _, err := catSvc.StockIn(ctx, tokoB.Principal.TenantID, tokoB.Principal.UserID, prodUUID, catalog.StockInInput{
		UnitName: "PCS", Qty: 10, UnitBuyPrice: 1200,
	}); !errors.Is(err, catalog.ErrProductNotFound) {
		t.Fatalf("expected ErrProductNotFound cross-tenant StockIn, got %v", err)
	}

	// STAFF JSON must contain zero HPP fields (cost_price, unit_cost)
	staffItems, etagStaff, err := catSvc.ListProducts(ctx, tokoA.Principal.TenantID, "STAFF")
	if err != nil || etagStaff == "" {
		t.Fatalf("ListProducts STAFF failed: err=%v etag=%q", err, etagStaff)
	}
	staffJSON, _ := json.Marshal(staffItems)
	if strings.Contains(string(staffJSON), "cost_price") || strings.Contains(string(staffJSON), "unit_cost") {
		t.Fatalf("STAFF catalog JSON leaked HPP: %s", string(staffJSON))
	}

	// OWNER JSON includes cost_price and unit_cost
	ownerItems, _, err := catSvc.ListProducts(ctx, tokoA.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListProducts OWNER failed: %v", err)
	}
	ownerJSON, _ := json.Marshal(ownerItems)
	if !strings.Contains(string(ownerJSON), "cost_price") || !strings.Contains(string(ownerJSON), "unit_cost") {
		t.Fatalf("OWNER catalog JSON missing HPP fields: %s", string(ownerJSON))
	}
}

func TestStockInAndWriteOffAtomic(t *testing.T) {
	_, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()

	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Stok Batch",
		FullName:  "Owner Stok",
		Email:     fmt.Sprintf("stok-%d@serambi.test", time.Now().UnixNano()),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	prod, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		Name:        "Cup Puding 120ml",
		Rack:        "RAK A1",
		CostPrice:   260,
		TrackExpiry: true,
		Batches: []catalog.BatchInput{
			{Code: "CUP-01", ExpiryDate: "2027-01-15", RemainingQty: 100, UnitCost: 260},
		},
		Units: []catalog.UnitPayload{
			{Unit: "PCS", Conversion: 1, RetailPrice: 400},
			{Unit: "SLOP", Conversion: 50, RetailPrice: 16500},
		},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)

	// StockIn 2 SLOP (= 100 PCS) at Rp 15.000/SLOP (= Rp 300/PCS) and new sell price Rp 450/PCS
	afterIn, err := catSvc.StockIn(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.StockInInput{
		UnitName:     "SLOP",
		Qty:          2,
		UnitBuyPrice: 15000,
		SellPrice:    450,
		ExpiryDate:   "2027-06-01",
		Notes:        "Kulakan baru",
	})
	if err != nil {
		t.Fatalf("StockIn: %v", err)
	}
	if afterIn.Stock != 200 || afterIn.CostPrice != 300 {
		t.Fatalf("expected stock=200 cost=300 after 2 SLOP in, got stock=%.2f cost=%.2f", afterIn.Stock, afterIn.CostPrice)
	}

	// WriteOff EXPIRED_DAMAGED of 20 PCS from CUP-01 (unitCost=260 -> loss=5200)
	woDmg, err := catSvc.WriteOff(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.WriteOffInput{
		BatchCode: "CUP-01",
		Qty:       20,
		Type:      "EXPIRED_DAMAGED",
		Reason:    "Rusak kena air hujan",
	})
	if err != nil {
		t.Fatalf("WriteOff EXPIRED_DAMAGED: %v", err)
	}
	if woDmg.LossAmount != 5200 || woDmg.NewStock != 180 {
		t.Fatalf("unexpected damaged write-off result: %+v", woDmg)
	}

	// WriteOff RETURN_SUPPLIER of 30 PCS -> loss=0, stock=150
	woRet, err := catSvc.WriteOff(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.WriteOffInput{
		BatchCode: "CUP-01",
		Qty:       30,
		Type:      "RETURN_SUPPLIER",
		Reason:    "Tukar guling supplier",
	})
	if err != nil {
		t.Fatalf("WriteOff RETURN_SUPPLIER: %v", err)
	}
	if woRet.LossAmount != 0 || woRet.NewStock != 150 {
		t.Fatalf("unexpected return write-off result: %+v", woRet)
	}
}

// --- Tahap 1 (#3): mode shadow normalisasi katalog ---

func strPtr(s string) *string { return &s }

// captureShadowLogs mengganti slog default dengan handler ke buffer agar
// warning shadow bisa diverifikasi; default logger dikembalikan saat cleanup.
func captureShadowLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestCatalogShadowModeReportsDriftWithoutBlocking(t *testing.T) {
	_, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()
	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Shadow",
		FullName:  "Owner Shadow",
		Email:     fmt.Sprintf("shadow-%d@serambi.test", time.Now().UnixNano()),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	// Mode default (off) tidak boleh menulis satu pun log shadow.
	t.Setenv("CATALOG_STRANGLE_MODE", "")
	logs := captureShadowLogs(t)
	if _, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		Name:      "Teh  Botol   Kris",
		CostPrice: 3000,
		Units:     []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 5000}},
	}); err != nil {
		t.Fatalf("CreateProduct off-mode: %v", err)
	}
	if logs.Len() != 0 {
		t.Fatalf("mode off tidak boleh menulis log shadow: %s", logs.String())
	}

	// Mode shadow melaporkan drift, tetapi data yang tersimpan dan kontrak
	// JSON tidak berubah (zero-domino).
	t.Setenv("CATALOG_STRANGLE_MODE", "shadow")
	logs.Reset()
	in := catalog.SaveProductInput{
		Name:      "Kopi  Sachet   Susu",
		SKU:       "KP 001",
		CostPrice: 1150.123456,
		Units: []catalog.UnitPayload{{
			Unit: "PCS", Conversion: 1, RetailPrice: 1500, Barcode: strPtr("8998 8998"),
		}},
		Batches: []catalog.BatchInput{{
			Code: "KP 01", ExpiryDate: "2027-03-01", RemainingQty: 10, UnitCost: 1150.123456,
		}},
	}
	created, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, in)
	if err != nil {
		t.Fatalf("CreateProduct shadow-mode tidak boleh memblokir data bermasalah: %v", err)
	}
	// Perilaku lama dipertahankan: hanya TrimSpace, tanpa normalisasi whitespace baru.
	if created.Name != strings.TrimSpace(in.Name) {
		t.Fatalf("shadow mode tidak boleh menormalkan name: got %q want %q", created.Name, strings.TrimSpace(in.Name))
	}
	out := logs.String()
	for _, want := range []string{"normalisasi whitespace", "spasi/tanda hubung", "pembulatan 4 desimal"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected shadow log containing %q, got: %s", want, out)
		}
	}
	// Kontrak JSON view tidak boleh bertambah field diagnostik shadow.
	raw, err := json.Marshal(created)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var view map[string]any
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, forbidden := range []string{"warnings", "findings", "shadow"} {
		if _, ok := view[forbidden]; ok {
			t.Fatalf("shadow mode menambah field %q pada kontrak JSON: %s", forbidden, raw)
		}
	}
}

func TestCatalogShadowDuplicateNameIsTenantScoped(t *testing.T) {
	_, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	tokoA, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Dup A",
		FullName:  "Owner Dup A",
		Email:     fmt.Sprintf("dup-a-%d@serambi.test", suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register A: %v", err)
	}
	tokoB, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Dup B",
		FullName:  "Owner Dup B",
		Email:     fmt.Sprintf("dup-b-%d@serambi.test", suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register B: %v", err)
	}

	t.Setenv("CATALOG_STRANGLE_MODE", "shadow")
	logs := captureShadowLogs(t)

	units := []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 1500}}
	prodA, err := catSvc.CreateProduct(ctx, tokoA.Principal.TenantID, tokoA.Principal.UserID, catalog.SaveProductInput{
		Name:  "Kopi Sachet Susu",
		Units: units,
	})
	if err != nil {
		t.Fatalf("CreateProduct A: %v", err)
	}

	// Nama sama di tenant B tidak boleh memicu peringatan duplikat dari data
	// tenant A (isolasi tenant_id pada pemeriksaan shadow).
	if _, err := catSvc.CreateProduct(ctx, tokoB.Principal.TenantID, tokoB.Principal.UserID, catalog.SaveProductInput{
		Name:  "KOPI  SACHET SUSU",
		Units: units,
	}); err != nil {
		t.Fatalf("CreateProduct B: %v", err)
	}
	if strings.Contains(logs.String(), "sama dengan produk") {
		t.Fatalf("peringatan duplikat nama bocor antar tenant: %s", logs.String())
	}

	// Update produk A dengan nama yang sama tidak boleh dianggap duplikat dirinya.
	prodAUUID, _ := db.ParseUUID(prodA.ID)
	logs.Reset()
	if _, err := catSvc.UpdateProduct(ctx, tokoA.Principal.TenantID, tokoA.Principal.UserID, prodAUUID, tokoA.Principal.Role, catalog.SaveProductInput{
		Name:  "Kopi Sachet Susu",
		Units: units,
	}); err != nil {
		t.Fatalf("UpdateProduct A: %v", err)
	}
	if strings.Contains(logs.String(), "sama dengan produk") {
		t.Fatalf("produk tidak boleh dianggap duplikat dirinya sendiri: %s", logs.String())
	}

	// Barang kedua di tenant A dengan nama serupa harus terdeteksi.
	logs.Reset()
	if _, err := catSvc.CreateProduct(ctx, tokoA.Principal.TenantID, tokoA.Principal.UserID, catalog.SaveProductInput{
		Name:  "Kopi  Sachet Susu",
		Units: units,
	}); err != nil {
		t.Fatalf("CreateProduct A kedua: %v", err)
	}
	if !strings.Contains(logs.String(), "sama dengan produk") || !strings.Contains(logs.String(), "Kopi Sachet Susu") {
		t.Fatalf("expected warning duplikat nama dalam tenant A, got: %s", logs.String())
	}
}

func TestStockInShadowModeReportsDriftWithoutBlocking(t *testing.T) {
	_, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()
	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Shadow Stok",
		FullName:  "Owner Shadow Stok",
		Email:     fmt.Sprintf("shadow-stok-%d@serambi.test", time.Now().UnixNano()),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	prod, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		Name:        "Kopi Sachet Susu",
		TrackExpiry: true,
		Batches: []catalog.BatchInput{
			{Code: "KP-01", ExpiryDate: "2027-03-01", RemainingQty: 80, UnitCost: 1150},
		},
		Units: []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 1500}},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)

	t.Setenv("CATALOG_STRANGLE_MODE", "shadow")
	logs := captureShadowLogs(t)

	// Tanggal non-ISO (iPOS DD/MM/YYYY) tetap ditolak sesuai perilaku lama,
	// tetapi drift-nya tercatat sebagai warning shadow.
	_, err = catSvc.StockIn(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.StockInInput{
		UnitName:   "PCS",
		Qty:        10,
		ExpiryDate: "01/03/2027",
	})
	if err == nil {
		t.Fatal("expiry_date non-ISO harus tetap ditolak (perilaku lama dipertahankan)")
	}
	if !strings.Contains(logs.String(), "non-ISO") {
		t.Fatalf("expected warning expiry_date non-ISO, got: %s", logs.String())
	}

	// Kuantitas yang akan dibulatkan dilaporkan tanpa memblokir stok masuk.
	logs.Reset()
	after, err := catSvc.StockIn(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.StockInInput{
		UnitName:     "PCS",
		Qty:          1.23456,
		UnitBuyPrice: 1200,
		ExpiryDate:   "2027-06-01",
		Notes:        "Kulakan baru",
	})
	if err != nil {
		t.Fatalf("StockIn shadow-mode tidak boleh memblokir: %v", err)
	}
	if !strings.Contains(logs.String(), "dibulatkan") {
		t.Fatalf("expected warning pembulatan qty, got: %s", logs.String())
	}
	if math.Abs(after.Stock-81.235) > 0.0005 {
		t.Fatalf("expected stok 81.235 (pembulatan lama dipertahankan), got %.3f", after.Stock)
	}
}

// --- Tahap 2 (#3): mode enforce menormalkan payload impor iPOS ---

func TestCatalogEnforceModeNormalizesIposPayload(t *testing.T) {
	_, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()
	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Enforce",
		FullName:  "Owner Enforce",
		Email:     fmt.Sprintf("enforce-%d@serambi.test", time.Now().UnixNano()),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	t.Setenv("CATALOG_STRANGLE_MODE", "enforce")
	logs := captureShadowLogs(t)

	created, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		Name:        "  Kopi  Sachet   Susu ",
		SKU:         "KP 001",
		Alias:       " Kopi\nSusu  ",
		Rack:        " etalase  b2 ",
		CostPrice:   1150.123456,
		TrackExpiry: true,
		Batches: []catalog.BatchInput{
			{Code: "KP  01", ExpiryDate: "01/03/2027", RemainingQty: 10, UnitCost: 1150.123456},
		},
		Units: []catalog.UnitPayload{
			{Unit: " pcs ", Conversion: 1, RetailPrice: 1500, Barcode: strPtr("8998 8998")},
		},
	})
	if err != nil {
		t.Fatalf("CreateProduct enforce-mode: %v", err)
	}

	if created.Name != "Kopi Sachet Susu" {
		t.Fatalf("nama harus dinormalisasi: got %q", created.Name)
	}
	if created.SKU != "KP001" {
		t.Fatalf("SKU harus kanonik tanpa spasi: got %q", created.SKU)
	}
	if created.Alias != "Kopi Susu" {
		t.Fatalf("alias harus dinormalisasi: got %q", created.Alias)
	}
	if created.Rack != "ETALASE B2" {
		t.Fatalf("rak harus huruf besar & spasi tunggal: got %q", created.Rack)
	}
	if math.Abs(created.CostPrice-1150.1235) > 0.0001 {
		t.Fatalf("HPP harus dibulatkan 4 desimal: got %v", created.CostPrice)
	}
	if len(created.Units) != 1 || created.Units[0].Unit != "PCS" {
		t.Fatalf("nama satuan harus kanonik: %+v", created.Units)
	}
	if created.Units[0].Barcode == nil || *created.Units[0].Barcode != "89988998" {
		t.Fatalf("barcode harus tanpa spasi: %+v", created.Units[0].Barcode)
	}
	if len(created.Batches) != 1 {
		t.Fatalf("expected 1 batch, got %d", len(created.Batches))
	}
	if created.Batches[0].Code != "KP 01" {
		t.Fatalf("kode batch harus dinormalisasi: got %q", created.Batches[0].Code)
	}
	if created.Batches[0].ExpiryDate != "2027-03-01" {
		t.Fatalf("expiry DD/MM/YYYY harus dikonversi: got %q", created.Batches[0].ExpiryDate)
	}
	if math.Abs(created.Batches[0].UnitCost-1150.1235) > 0.0001 {
		t.Fatalf("unit_cost batch harus 4 desimal: got %v", created.Batches[0].UnitCost)
	}
	if created.Stock != 10 {
		t.Fatalf("stok harus mengikuti total batch: got %.3f", created.Stock)
	}

	// Temuan drift tetap dicatat sebagai warning agar operator bisa audit.
	if !strings.Contains(logs.String(), "normalisasi whitespace") {
		t.Fatalf("expected warning normalisasi pada mode enforce, got: %s", logs.String())
	}

	// Kontrak JSON view tidak boleh bertambah field diagnostik.
	raw, err := json.Marshal(created)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var view map[string]any
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, forbidden := range []string{"warnings", "findings", "shadow"} {
		if _, ok := view[forbidden]; ok {
			t.Fatalf("mode enforce menambah field %q pada kontrak JSON: %s", forbidden, raw)
		}
	}
	if _, ok := view["cost_price"]; !ok {
		t.Fatalf("kontrak JSON OWNER harus tetap memuat cost_price: %s", raw)
	}
}

func TestCatalogEnforceModeStockInUnitHppAndPriceConsistency(t *testing.T) {
	_, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()
	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Enforce Stok",
		FullName:  "Owner Enforce Stok",
		Email:     fmt.Sprintf("enforce-stok-%d@serambi.test", time.Now().UnixNano()),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	t.Setenv("CATALOG_STRANGLE_MODE", "enforce")
	captureShadowLogs(t)

	prod, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		Name: "Kopi Sachet Susu",
		Units: []catalog.UnitPayload{
			{Unit: "PCS", Conversion: 1, RetailPrice: 1500},
			{Unit: "RENTENG", Conversion: 3, RetailPrice: 4500},
		},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)

	// Satuan tak dikenal harus ditolak, bukan diam-diam dikonversi 1:1.
	if _, err := catSvc.StockIn(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.StockInInput{
		UnitName: "DUS", Qty: 1, UnitBuyPrice: 1000,
	}); err == nil || !strings.Contains(err.Error(), "tidak dikenal") {
		t.Fatalf("expected satuan tak dikenal ditolak, got %v", err)
	}

	// Nama satuan dengan spasi ganda / huruf kecil tetap mengenai konversi yang benar.
	afterPcs, err := catSvc.StockIn(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.StockInInput{
		UnitName: "  pcs  ", Qty: 5, UnitBuyPrice: 1200, SellPrice: 600,
	})
	if err != nil {
		t.Fatalf("StockIn PCS: %v", err)
	}
	if afterPcs.Stock != 5 {
		t.Fatalf("expected stok 5, got %.3f", afterPcs.Stock)
	}
	if math.Abs(afterPcs.CostPrice-1200) > 0.0001 {
		t.Fatalf("expected HPP 1200, got %v", afterPcs.CostPrice)
	}

	// HPP satuan dasar memakai presisi NUMERIC(14,4): Rp 1.000 / 3 = 333,3333.
	afterRenteng, err := catSvc.StockIn(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.StockInInput{
		UnitName: "renteng", Qty: 1, UnitBuyPrice: 1000,
	})
	if err != nil {
		t.Fatalf("StockIn RENTENG: %v", err)
	}
	if afterRenteng.Stock != 8 {
		t.Fatalf("expected stok 8 (5 PCS + 1 RENTENG x3), got %.3f", afterRenteng.Stock)
	}
	if math.Abs(afterRenteng.CostPrice-333.3333) > 0.0001 {
		t.Fatalf("expected HPP 333,3333 (4 desimal), got %v", afterRenteng.CostPrice)
	}

	// Harga jual satuan dasar tersebar konsisten ke semua satuan (x konversi).
	wantRetail := map[string]int64{"PCS": 600, "RENTENG": 1800}
	for _, u := range afterRenteng.Units {
		want, ok := wantRetail[u.Unit]
		if !ok {
			continue
		}
		if u.RetailPrice != want {
			t.Fatalf("harga jual satuan %s harus %d, got %d", u.Unit, want, u.RetailPrice)
		}
	}
}

func TestCatalogEnforceModeCanonicalSkuIsTenantScoped(t *testing.T) {
	_, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	tokoA, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Kanonik A",
		FullName:  "Owner Kanonik A",
		Email:     fmt.Sprintf("kanonik-a-%d@serambi.test", suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register A: %v", err)
	}
	tokoB, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Kanonik B",
		FullName:  "Owner Kanonik B",
		Email:     fmt.Sprintf("kanonik-b-%d@serambi.test", suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register B: %v", err)
	}

	t.Setenv("CATALOG_STRANGLE_MODE", "enforce")
	captureShadowLogs(t)
	units := []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 1500}}

	prodA, err := catSvc.CreateProduct(ctx, tokoA.Principal.TenantID, tokoA.Principal.UserID, catalog.SaveProductInput{
		Name: "Kopi A", SKU: "KP 001", Units: units,
	})
	if err != nil {
		t.Fatalf("CreateProduct A: %v", err)
	}
	prodB, err := catSvc.CreateProduct(ctx, tokoB.Principal.TenantID, tokoB.Principal.UserID, catalog.SaveProductInput{
		Name: "Kopi B", SKU: "KP-001", Units: units,
	})
	if err != nil {
		t.Fatalf("SKU kanonik yang sama harus boleh lintas tenant: %v", err)
	}
	if prodA.SKU != "KP001" || prodB.SKU != "KP001" {
		t.Fatalf("expected SKU kanonik KP001 pada kedua tenant, got %q & %q", prodA.SKU, prodB.SKU)
	}

	listB, _, err := catSvc.ListProducts(ctx, tokoB.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListProducts B: %v", err)
	}
	jsonB, _ := json.Marshal(listB)
	if len(listB) != 1 || !strings.Contains(string(jsonB), "Kopi B") || strings.Contains(string(jsonB), "Kopi A") {
		t.Fatalf("katalog tenant B bocor / tidak terisolasi: %s", string(jsonB))
	}

	// SKU kanonik duplikat dalam tenant yang sama harus ditolak.
	if _, err := catSvc.CreateProduct(ctx, tokoA.Principal.TenantID, tokoA.Principal.UserID, catalog.SaveProductInput{
		Name: "Kopi A Dua", SKU: "kp001", Units: units,
	}); !errors.Is(err, catalog.ErrDuplicateSKU) {
		t.Fatalf("expected ErrDuplicateSKU untuk SKU kanonik duplikat, got %v", err)
	}

	listA, _, err := catSvc.ListProducts(ctx, tokoA.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListProducts A: %v", err)
	}
	jsonA, _ := json.Marshal(listA)
	if len(listA) != 1 || !strings.Contains(string(jsonA), "Kopi A") {
		t.Fatalf("katalog tenant A tidak boleh berubah: %s", string(jsonA))
	}
}

// --- Sesi #2: sinkronisasi stok fisik, batch, & write-off non-batch ---

func batchState(t *testing.T, pool *pgxpool.Pool, tenantID, productID pgtype.UUID) (float64, int) {
	t.Helper()
	var sum float64
	var count int
	if err := pool.QueryRow(context.Background(),
		`SELECT COALESCE(SUM(remaining_qty), 0)::double precision, COUNT(*)
		 FROM product_batches WHERE tenant_id = $1 AND product_id = $2`,
		tenantID, productID).Scan(&sum, &count); err != nil {
		t.Fatalf("query batch state: %v", err)
	}
	return sum, count
}

func TestQuickEditProductSyncsBatchLayerToPhysicalStock(t *testing.T) {
	pool, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()

	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Cek Cepat Batch",
		FullName:  "Owner Cek Cepat",
		Email:     fmt.Sprintf("qcbatch-%d@serambi.test", time.Now().UnixNano()),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	prod, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		Name:        "Sirup Batch",
		CostPrice:   1000,
		TrackExpiry: true,
		Batches:     []catalog.BatchInput{{Code: "SB-01", ExpiryDate: "2027-02-01", RemainingQty: 10, UnitCost: 1000}},
		Units:       []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 1500}},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)

	after, err := catSvc.QuickEditProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.QuickEditInput{
		UnitName:    "PCS",
		CostPrice:   1000,
		RetailPrice: 1500,
		Stock:       25,
	}, "pos_quick_edit")
	if err != nil {
		t.Fatalf("QuickEditProduct: %v", err)
	}
	if after.Stock != 25 {
		t.Fatalf("expected header stock 25, got %.3f", after.Stock)
	}
	sum, _ := batchState(t, pool, owner.Principal.TenantID, prodUUID)
	if math.Abs(sum-25) > 0.0001 {
		t.Fatalf("expected batch sum 25, got %.3f", sum)
	}

	var adjustCount int
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM stock_movements
		 WHERE tenant_id = $1 AND product_id = $2 AND movement_type = 'ADJUSTMENT' AND qty_delta = 15`,
		owner.Principal.TenantID, prodUUID).Scan(&adjustCount); err != nil {
		t.Fatalf("query adjustment movement: %v", err)
	}
	if adjustCount != 1 {
		t.Fatalf("expected 1 ADJUSTMENT movement of +15, got %d", adjustCount)
	}
}

func TestUpdateProductBatchGuards(t *testing.T) {
	pool, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()

	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Edit Batch",
		FullName:  "Owner Edit Batch",
		Email:     fmt.Sprintf("editbatch-%d@serambi.test", time.Now().UnixNano()),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	prod, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		Name:        "Kopi Batch",
		CostPrice:   2000,
		TrackExpiry: true,
		Batches: []catalog.BatchInput{
			{Code: "KB-01", ExpiryDate: "2027-01-01", RemainingQty: 10, UnitCost: 2000},
			{Code: "KB-02", ExpiryDate: "2027-06-01", RemainingQty: 5, UnitCost: 2000},
		},
		Units: []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 3000}},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)
	tenantID := owner.Principal.TenantID

	kb01 := func(qty, cost float64) catalog.BatchInput {
		return catalog.BatchInput{Code: "KB-01", ExpiryDate: "2027-01-01", RemainingQty: qty, UnitCost: cost}
	}
	kb02 := func(qty, cost float64) catalog.BatchInput {
		return catalog.BatchInput{Code: "KB-02", ExpiryDate: "2027-06-01", RemainingQty: qty, UnitCost: cost}
	}
	kb03 := catalog.BatchInput{Code: "KB-03", ExpiryDate: "2027-07-01", RemainingQty: 0, UnitCost: 2000}
	saveInput := func(reason string, batches ...catalog.BatchInput) catalog.SaveProductInput {
		return catalog.SaveProductInput{
			Name:         "Kopi Batch",
			Rack:         "RAK A1",
			CostPrice:    2000,
			TrackExpiry:  true,
			ChangeReason: reason,
			Batches:      batches,
			Units:        []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 3000}},
		}
	}
	update := func(role string, in catalog.SaveProductInput) (catalog.ProductOwnerView, error) {
		return catSvc.UpdateProduct(ctx, tenantID, owner.Principal.UserID, prodUUID, role, in)
	}

	// 1. Batch bersisa tidak boleh dihilangkan walau alasan diisi.
	if _, err := update("OWNER", saveInput("koreksi batch", kb01(10, 2000))); !errors.Is(err, catalog.ErrBatchRemoveBlocked) {
		t.Fatalf("expected ErrBatchRemoveBlocked, got %v", err)
	}

	// 2. Penurunan sisa wajib alasan.
	if _, err := update("OWNER", saveInput("", kb01(8, 2000), kb02(5, 2000))); !errors.Is(err, catalog.ErrBatchChangeReason) {
		t.Fatalf("expected ErrBatchChangeReason for qty decrease, got %v", err)
	}

	// 3. Edit metadata tanpa perubahan sisa/HPP tidak memicu alasan palsu.
	if _, err := update("OWNER", saveInput("", kb01(10, 2000), kb02(5, 2000))); err != nil {
		t.Fatalf("metadata-only update should succeed without reason: %v", err)
	}

	// 4. Penurunan sisa dengan alasan sukses dan tercatat bersama aktor.
	updated, err := update("OWNER", saveInput("stok rusak", kb01(8, 2000), kb02(5, 2000)))
	if err != nil {
		t.Fatalf("decrease with reason: %v", err)
	}
	if updated.Stock != 13 {
		t.Fatalf("expected stock 13, got %.3f", updated.Stock)
	}
	var oldVal, newVal, source string
	var changeActor pgtype.UUID
	if err := pool.QueryRow(ctx,
		`SELECT old_value, new_value, source_context, actor_id FROM product_field_changes
		 WHERE tenant_id = $1 AND product_id = $2 AND field_name = 'batch_remaining:KB-01'`,
		tenantID, prodUUID).Scan(&oldVal, &newVal, &source, &changeActor); err != nil {
		t.Fatalf("query batch field change: %v", err)
	}
	if oldVal != "10" || newVal != "8" || source != "edit_barang: stok rusak" || changeActor != owner.Principal.UserID {
		t.Fatalf("unexpected batch field change: old=%s new=%s source=%s actor=%v", oldVal, newVal, source, changeActor)
	}
	var moveReason string
	if err := pool.QueryRow(ctx,
		`SELECT reason FROM stock_movements
		 WHERE tenant_id = $1 AND product_id = $2 AND movement_type = 'ADJUSTMENT' AND qty_delta = -2`,
		tenantID, prodUUID).Scan(&moveReason); err != nil {
		t.Fatalf("query adjustment movement: %v", err)
	}
	if moveReason != "Edit Barang · stok rusak" {
		t.Fatalf("expected adjustment reason to include change reason, got %q", moveReason)
	}

	// 5. HPP batch > 0 menjadi nol hanya boleh OWNER dan tetap wajib alasan.
	zeroCost := saveInput("koreksi HPP", kb01(8, 0), kb02(5, 2000))
	zeroCost.CostPrice = 0
	if _, err := update("MANAGER", zeroCost); !errors.Is(err, catalog.ErrBatchCostZeroNeedsOwner) {
		t.Fatalf("expected ErrBatchCostZeroNeedsOwner, got %v", err)
	}
	if _, err := update("OWNER", zeroCost); err != nil {
		t.Fatalf("owner cost-zero with reason: %v", err)
	}
	if _, err := update("OWNER", saveInput("", kb01(8, 2000), kb02(5, 2000))); err != nil {
		t.Fatalf("restore batch cost: %v", err)
	}

	// 6. Batch kosong tanpa faktur/penjualan hanya terhapus dengan alasan.
	if _, err := update("OWNER", saveInput("", kb01(8, 2000), kb02(5, 2000), kb03)); err != nil {
		t.Fatalf("add empty batch: %v", err)
	}
	if _, err := update("OWNER", saveInput("", kb01(8, 2000), kb02(5, 2000))); !errors.Is(err, catalog.ErrBatchChangeReason) {
		t.Fatalf("expected ErrBatchChangeReason for deletion without reason, got %v", err)
	}
	if _, err := update("OWNER", saveInput("hapus batch salah input", kb01(8, 2000), kb02(5, 2000))); err != nil {
		t.Fatalf("delete empty batch with reason: %v", err)
	}
	var deletedBatches int
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM product_batches WHERE tenant_id = $1 AND product_id = $2 AND batch_code = 'KB-03'`,
		tenantID, prodUUID).Scan(&deletedBatches); err != nil {
		t.Fatalf("count deleted batch: %v", err)
	}
	if deletedBatches != 0 {
		t.Fatalf("expected empty batch deleted, got %d rows", deletedBatches)
	}
	var deleteLogs int
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM product_field_changes
		 WHERE tenant_id = $1 AND product_id = $2 AND field_name = 'batch_deleted:KB-03'
		   AND source_context = 'edit_barang: hapus batch salah input'`,
		tenantID, prodUUID).Scan(&deleteLogs); err != nil {
		t.Fatalf("query batch delete log: %v", err)
	}
	if deleteLogs != 1 {
		t.Fatalf("expected 1 batch delete log, got %d", deleteLogs)
	}

	// 7. Batch terhubung faktur tidak boleh dihilangkan walau sisanya nol.
	if _, err := update("OWNER", saveInput("koreksi sisa", kb01(8, 2000), kb02(0, 2000))); err != nil {
		t.Fatalf("zero KB-02: %v", err)
	}
	var purchaseID pgtype.UUID
	if err := pool.QueryRow(ctx,
		`INSERT INTO purchases (tenant_id, supplier_id, purchase_date) VALUES ($1, NULL, '2026-12-01') RETURNING id`,
		tenantID).Scan(&purchaseID); err != nil {
		t.Fatalf("insert purchase: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`UPDATE product_batches SET purchase_id = $3 WHERE tenant_id = $1 AND product_id = $2 AND batch_code = 'KB-02'`,
		tenantID, prodUUID, purchaseID); err != nil {
		t.Fatalf("link purchase to batch: %v", err)
	}
	if _, err := update("OWNER", saveInput("hapus batch", kb01(8, 2000))); !errors.Is(err, catalog.ErrBatchRemoveBlocked) {
		t.Fatalf("expected purchase-linked batch removal blocked, got %v", err)
	}

	// 8. Batch pernah terjual tidak boleh dihilangkan walau sisanya nol.
	if _, err := update("OWNER", saveInput("koreksi sisa", kb01(0, 2000), kb02(0, 2000))); err != nil {
		t.Fatalf("zero KB-01: %v", err)
	}
	var orderID, itemID, kb01ID pgtype.UUID
	if err := pool.QueryRow(ctx,
		`INSERT INTO orders (tenant_id, order_number, idempotency_key, status)
		 VALUES ($1, 'INV-GUARD', $2, 'PAID') RETURNING id`,
		tenantID, fmt.Sprintf("guard-%d", time.Now().UnixNano())).Scan(&orderID); err != nil {
		t.Fatalf("insert order: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO order_items (tenant_id, order_id, product_id, sku, name, unit_name, conversion_qty, qty, unit_price, line_total)
		 VALUES ($1, $2, $3, 'KB', 'Kopi Batch', 'PCS', 1, 1, 3000, 3000) RETURNING id`,
		tenantID, orderID, prodUUID).Scan(&itemID); err != nil {
		t.Fatalf("insert order item: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`SELECT id FROM product_batches WHERE tenant_id = $1 AND product_id = $2 AND batch_code = 'KB-01'`,
		tenantID, prodUUID).Scan(&kb01ID); err != nil {
		t.Fatalf("query KB-01 id: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO order_item_batches (tenant_id, order_item_id, batch_id, batch_code, qty_base, unit_cost)
		 VALUES ($1, $2, $3, 'KB-01', 1, 2000)`,
		tenantID, itemID, kb01ID); err != nil {
		t.Fatalf("insert order item batch: %v", err)
	}
	if _, err := update("OWNER", saveInput("hapus batch", kb02(0, 2000))); !errors.Is(err, catalog.ErrBatchRemoveBlocked) {
		t.Fatalf("expected sold batch removal blocked, got %v", err)
	}
}

func TestProductBatchOwnerTraceability(t *testing.T) {
	pool, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()

	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Trace Batch",
		FullName:  "Owner Trace Batch",
		Email:     fmt.Sprintf("tracebatch-%d@serambi.test", time.Now().UnixNano()),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	tenantID := owner.Principal.TenantID

	prod, err := catSvc.CreateProduct(ctx, tenantID, owner.Principal.UserID, catalog.SaveProductInput{
		Name:        "Kopi Trace",
		CostPrice:   2000,
		TrackExpiry: true,
		Batches:     []catalog.BatchInput{{Code: "TR-01", ExpiryDate: "2027-01-01", RemainingQty: 3, UnitCost: 2000}},
		Units:       []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 3000}},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)

	var supplierID, purchaseID, batchID pgtype.UUID
	if err := pool.QueryRow(ctx,
		`INSERT INTO suppliers (tenant_id, name) VALUES ($1, 'CV Sumber Berkah') RETURNING id`,
		tenantID).Scan(&supplierID); err != nil {
		t.Fatalf("insert supplier: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO purchases (tenant_id, supplier_id, purchase_date, receipt_photo_url)
		 VALUES ($1, $2, '2026-12-01', 'tenant-abc/struk.webp') RETURNING id`,
		tenantID, supplierID).Scan(&purchaseID); err != nil {
		t.Fatalf("insert purchase: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`UPDATE product_batches SET supplier_id = $3, purchase_id = $4
		 WHERE tenant_id = $1 AND product_id = $2 AND batch_code = 'TR-01' RETURNING id`,
		tenantID, prodUUID, supplierID, purchaseID).Scan(&batchID); err != nil {
		t.Fatalf("link batch to purchase: %v", err)
	}

	var orderID, itemID pgtype.UUID
	if err := pool.QueryRow(ctx,
		`INSERT INTO orders (tenant_id, order_number, idempotency_key, status)
		 VALUES ($1, 'INV-TRACE', $2, 'PAID') RETURNING id`,
		tenantID, fmt.Sprintf("trace-%d", time.Now().UnixNano())).Scan(&orderID); err != nil {
		t.Fatalf("insert order: %v", err)
	}
	if err := pool.QueryRow(ctx,
		`INSERT INTO order_items (tenant_id, order_id, product_id, sku, name, unit_name, conversion_qty, qty, unit_price, line_total)
		 VALUES ($1, $2, $3, 'TR', 'Kopi Trace', 'PCS', 1, 1, 3000, 3000) RETURNING id`,
		tenantID, orderID, prodUUID).Scan(&itemID); err != nil {
		t.Fatalf("insert order item: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO order_item_batches (tenant_id, order_item_id, batch_id, batch_code, qty_base, unit_cost)
		 VALUES ($1, $2, $3, 'TR-01', 1, 2000)`,
		tenantID, itemID, batchID); err != nil {
		t.Fatalf("insert order item batch: %v", err)
	}

	ownerList, _, err := catSvc.ListProducts(ctx, tenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListProducts owner: %v", err)
	}
	ownerView, ok := ownerList[0].(catalog.ProductOwnerView)
	if !ok {
		t.Fatalf("expected ProductOwnerView, got %T", ownerList[0])
	}
	if len(ownerView.Batches) != 1 {
		t.Fatalf("expected 1 batch, got %d", len(ownerView.Batches))
	}
	b := ownerView.Batches[0]
	if b.PurchaseID != purchaseID.String() || b.SupplierName != "CV Sumber Berkah" || b.PurchaseDate != "2026-12-01" {
		t.Fatalf("unexpected batch traceability: %+v", b)
	}
	if b.ReceiptPhotoURL != "/media/tenant-abc/struk.webp" {
		t.Fatalf("expected resolved receipt URL, got %q", b.ReceiptPhotoURL)
	}
	if !b.HasSales {
		t.Fatalf("expected has_sales true for sold batch")
	}

	staffList, _, err := catSvc.ListProducts(ctx, tenantID, "STAFF")
	if err != nil {
		t.Fatalf("ListProducts staff: %v", err)
	}
	if _, ok := staffList[0].(catalog.ProductPublicView); !ok {
		t.Fatalf("expected ProductPublicView for staff, got %T", staffList[0])
	}

	if _, err := pool.Exec(ctx,
		`INSERT INTO product_field_changes (tenant_id, product_id, field_name, old_value, new_value, actor_id, source_context)
		 VALUES ($1, $2, 'seed_system', '', 'ok', NULL, 'seed')`,
		tenantID, prodUUID); err != nil {
		t.Fatalf("insert system field change: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO product_field_changes (tenant_id, product_id, field_name, old_value, new_value, actor_id, source_context)
		 VALUES ($1, $2, 'seed_user', '', 'ok', $3, 'seed')`,
		tenantID, prodUUID, owner.Principal.UserID); err != nil {
		t.Fatalf("insert user field change: %v", err)
	}
	changes, err := catSvc.ListProductFieldChanges(ctx, tenantID, prodUUID)
	if err != nil {
		t.Fatalf("ListProductFieldChanges: %v", err)
	}
	byField := make(map[string]catalog.ProductFieldChangeView, len(changes))
	for _, c := range changes {
		byField[c.FieldName] = c
	}
	if got := byField["seed_user"].ActorName; got != "Owner Trace Batch" {
		t.Fatalf("expected actor name from users join, got %q", got)
	}
	if got := byField["seed_system"].ActorName; got != "" {
		t.Fatalf("expected empty actor name for system row, got %q", got)
	}
}

func TestStockInConsecutiveCreatesUniqueBatches(t *testing.T) {
	pool, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()

	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Stok Beruntun",
		FullName:  "Owner Stok Beruntun",
		Email:     fmt.Sprintf("stockuniq-%d@serambi.test", time.Now().UnixNano()),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	prod, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		Name:        "Teh Batch",
		CostPrice:   1000,
		TrackExpiry: true,
		Units:       []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 1500}},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)

	for i := 0; i < 2; i++ {
		if _, err := catSvc.StockIn(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.StockInInput{
			UnitName:     "PCS",
			Qty:          10,
			UnitBuyPrice: 1000,
			ExpiryDate:   "2027-03-01",
			Notes:        "kulakan",
		}); err != nil {
			t.Fatalf("StockIn #%d: %v", i+1, err)
		}
	}

	sum, count := batchState(t, pool, owner.Principal.TenantID, prodUUID)
	if count != 2 || math.Abs(sum-20) > 0.0001 {
		t.Fatalf("expected 2 unique batches with sum 20, got count=%d sum=%.3f", count, sum)
	}
	var distinct int
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(DISTINCT batch_code) FROM product_batches WHERE tenant_id = $1 AND product_id = $2`,
		owner.Principal.TenantID, prodUUID).Scan(&distinct); err != nil {
		t.Fatalf("query distinct codes: %v", err)
	}
	if distinct != 2 {
		t.Fatalf("expected 2 distinct batch codes, got %d", distinct)
	}
}

func TestWriteOffNonBatchProduct(t *testing.T) {
	pool, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()

	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Non Batch",
		FullName:  "Owner Non Batch",
		Email:     fmt.Sprintf("nonbatch-%d@serambi.test", time.Now().UnixNano()),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	prod, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		Name:        "Gula Non Batch",
		CostPrice:   500,
		TrackExpiry: false,
		Stock:       100,
		Units:       []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 800}},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)

	dmg, err := catSvc.WriteOff(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.WriteOffInput{
		Qty:    20,
		Type:   "EXPIRED_DAMAGED",
		Reason: "rusak",
	})
	if err != nil {
		t.Fatalf("WriteOff EXPIRED_DAMAGED: %v", err)
	}
	if dmg.LossAmount != 10000 || dmg.NewStock != 80 || dmg.BatchCode != "" {
		t.Fatalf("unexpected non-batch damaged write-off: %+v", dmg)
	}

	ret, err := catSvc.WriteOff(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.WriteOffInput{
		Qty:  30,
		Type: "RETURN_SUPPLIER",
	})
	if err != nil {
		t.Fatalf("WriteOff RETURN_SUPPLIER: %v", err)
	}
	if ret.LossAmount != 0 || ret.NewStock != 50 {
		t.Fatalf("unexpected non-batch return write-off: %+v", ret)
	}

	var nullBatch int
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM stock_movements
		 WHERE tenant_id = $1 AND product_id = $2
		   AND movement_type IN ('WRITE_OFF_DAMAGED', 'WRITE_OFF_RETURN') AND batch_id IS NULL`,
		owner.Principal.TenantID, prodUUID).Scan(&nullBatch); err != nil {
		t.Fatalf("query non-batch movements: %v", err)
	}
	if nullBatch != 2 {
		t.Fatalf("expected 2 movements with NULL batch_id, got %d", nullBatch)
	}
}

func TestCatalogFingerprintTracksBatchQuantity(t *testing.T) {
	pool, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()

	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Fingerprint",
		FullName:  "Owner Fingerprint",
		Email:     fmt.Sprintf("fp-%d@serambi.test", time.Now().UnixNano()),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	prod, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		Name:        "Fingerprint Batch",
		CostPrice:   1000,
		TrackExpiry: true,
		Batches:     []catalog.BatchInput{{Code: "FP-01", ExpiryDate: "2027-01-01", RemainingQty: 10, UnitCost: 1000}},
		Units:       []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 1500}},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)

	etag1, err := catSvc.ProductsETag(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ProductsETag #1: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`UPDATE product_batches SET remaining_qty = remaining_qty + 5
		 WHERE tenant_id = $1 AND product_id = $2`, owner.Principal.TenantID, prodUUID); err != nil {
		t.Fatalf("mutate batch directly: %v", err)
	}
	etag2, err := catSvc.ProductsETag(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ProductsETag #2: %v", err)
	}
	if etag1 == etag2 {
		t.Fatalf("ETag should change when batch quantity mutates, got %s", etag1)
	}
}

func TestUpdateProductBaseUnitRenameOnly(t *testing.T) {
	pool, authSvc, catSvc := openCatalogTestEnv(t)
	defer pool.Close()

	ctx := context.Background()
	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Rename Unit",
		FullName:  "Pemilik",
		Email:     fmt.Sprintf("rename-%d@example.com", time.Now().UnixNano()),
		Password:  "rahasia123",
	})
	if err != nil {
		t.Fatalf("RegisterOwner: %v", err)
	}

	prod, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		SKU:         fmt.Sprintf("RNM-%d", time.Now().UnixNano()%100000),
		Name:        "Kertas HVS",
		CostPrice:   1000,
		Stock:       24,
		TrackExpiry: true,
		Batches:     []catalog.BatchInput{{Code: "B-01", ExpiryDate: "2027-01-01", RemainingQty: 24, UnitCost: 1000}},
		Units:       []catalog.UnitPayload{{Unit: "PAK", Conversion: 1, RetailPrice: 1500}},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)

	updated, err := catSvc.UpdateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, "OWNER", catalog.SaveProductInput{
		SKU:         prod.SKU,
		Name:        prod.Name,
		CostPrice:   1000,
		Stock:       24,
		TrackExpiry: true,
		Batches:     []catalog.BatchInput{{Code: "B-01", ExpiryDate: "2027-01-01", RemainingQty: 24, UnitCost: 1000}},
		Units:       []catalog.UnitPayload{{Unit: "LBR", Conversion: 1, RetailPrice: 1500}},
	})
	if err != nil {
		t.Fatalf("UpdateProduct rename: %v", err)
	}
	if updated.BaseUnit != "LBR" {
		t.Fatalf("expected base_unit LBR, got %s", updated.BaseUnit)
	}
	if math.Abs(updated.Stock-24) > 0.0001 {
		t.Fatalf("expected stock unchanged at 24, got %v", updated.Stock)
	}
	if math.Abs(updated.CostPrice-1000) > 0.0001 {
		t.Fatalf("expected cost unchanged at 1000, got %v", updated.CostPrice)
	}
	if len(updated.Batches) != 1 || math.Abs(updated.Batches[0].RemainingQty-24) > 0.0001 {
		t.Fatalf("expected batch unchanged, got %+v", updated.Batches)
	}

	var oldVal, newVal string
	err = pool.QueryRow(ctx,
		`SELECT old_value, new_value FROM product_field_changes
		 WHERE tenant_id = $1 AND product_id = $2 AND field_name = 'base_unit'
		 ORDER BY id DESC LIMIT 1`, owner.Principal.TenantID, prodUUID).Scan(&oldVal, &newVal)
	if err != nil {
		t.Fatalf("query base_unit change log: %v", err)
	}
	if oldVal != "PAK" || newVal != "LBR" {
		t.Fatalf("expected PAK->LBR in change log, got %s->%s", oldVal, newVal)
	}
}

func TestUpdateProductBaseUnitConversionAtomic(t *testing.T) {
	pool, authSvc, catSvc := openCatalogTestEnv(t)
	defer pool.Close()

	ctx := context.Background()
	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Convert Unit",
		FullName:  "Pemilik",
		Email:     fmt.Sprintf("conv-%d@example.com", time.Now().UnixNano()),
		Password:  "rahasia123",
	})
	if err != nil {
		t.Fatalf("RegisterOwner: %v", err)
	}

	prod, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		SKU:         fmt.Sprintf("CNV-%d", time.Now().UnixNano()%100000),
		Name:        "Sabun Mandi",
		CostPrice:   1000,
		Stock:       36,
		TrackExpiry: true,
		Batches: []catalog.BatchInput{
			{Code: "B-1", ExpiryDate: "2027-01-01", RemainingQty: 24, UnitCost: 1000},
			{Code: "B-2", ExpiryDate: "2027-06-01", RemainingQty: 12, UnitCost: 1200},
		},
		Units: []catalog.UnitPayload{
			{Unit: "PCS", Conversion: 1, RetailPrice: 1500},
			{Unit: "DUS", Conversion: 12, RetailPrice: 17000},
		},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)

	// Switch base unit PCS -> DUS (auto-detected k=12), no batches in payload (Case B without ErrBatchChangeReason).
	updated, err := catSvc.UpdateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, "OWNER", catalog.SaveProductInput{
		SKU:         prod.SKU,
		Name:        prod.Name,
		TrackExpiry: true,
		Units: []catalog.UnitPayload{
			{Unit: "DUS", Conversion: 1, RetailPrice: 17000},
			{Unit: "PCS", Conversion: 0.083, RetailPrice: 1500},
		},
	})
	if err != nil {
		t.Fatalf("UpdateProduct convert PCS->DUS: %v", err)
	}
	if updated.BaseUnit != "DUS" {
		t.Fatalf("expected base_unit DUS, got %s", updated.BaseUnit)
	}
	if math.Abs(updated.Stock-3) > 0.0001 {
		t.Fatalf("expected stock 3 (36/12), got %v", updated.Stock)
	}
	if math.Abs(updated.CostPrice-12000) > 0.0001 {
		t.Fatalf("expected cost 12000 (1000*12), got %v", updated.CostPrice)
	}
	if len(updated.Batches) != 2 {
		t.Fatalf("expected 2 batches preserved, got %d", len(updated.Batches))
	}
	if math.Abs(updated.Batches[0].RemainingQty-2) > 0.0001 || math.Abs(updated.Batches[0].UnitCost-12000) > 0.0001 {
		t.Fatalf("unexpected B-1 after conversion: %+v", updated.Batches[0])
	}
	if math.Abs(updated.Batches[1].RemainingQty-1) > 0.0001 || math.Abs(updated.Batches[1].UnitCost-14400) > 0.0001 {
		t.Fatalf("unexpected B-2 after conversion: %+v", updated.Batches[1])
	}

	var adjCount int
	err = pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM stock_movements
		 WHERE tenant_id = $1 AND product_id = $2 AND movement_type = 'ADJUSTMENT'`,
		owner.Principal.TenantID, prodUUID).Scan(&adjCount)
	if err != nil {
		t.Fatalf("count ADJUSTMENT movements: %v", err)
	}
	if adjCount != 0 {
		t.Fatalf("expected 0 ADJUSTMENT movements on base unit conversion, got %d", adjCount)
	}

	// Explicit negative conversion factor must fail.
	_, err = catSvc.UpdateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, "OWNER", catalog.SaveProductInput{
		SKU:                      prod.SKU,
		Name:                     prod.Name,
		BaseUnitConversionFactor: -2,
		Units:                    []catalog.UnitPayload{{Unit: "DUS", Conversion: 1, RetailPrice: 17000}},
	})
	if err == nil {
		t.Fatalf("expected error for negative BaseUnitConversionFactor")
	}

	// Multiple base units (conversion == 1) must fail.
	_, err = catSvc.UpdateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, "OWNER", catalog.SaveProductInput{
		SKU:  prod.SKU,
		Name: prod.Name,
		Units: []catalog.UnitPayload{
			{Unit: "DUS", Conversion: 1, RetailPrice: 17000},
			{Unit: "PCS", Conversion: 1, RetailPrice: 1500},
		},
	})
	if err == nil {
		t.Fatalf("expected error for multiple units with conversion == 1")
	}
}

func TestProductPublicViewOmitsReceiptFields(t *testing.T) {
	pub := catalog.ProductPublicView{
		ID:       "p-1",
		SKU:      "SKU-1",
		Name:     "Plastik OPP 10x10",
		BaseUnit: "PCS",
		Stock:    10,
	}
	pubRaw, err := json.Marshal(pub)
	if err != nil {
		t.Fatalf("marshal public view: %v", err)
	}
	pubStr := string(pubRaw)
	for _, forbidden := range []string{
		"has_receipt",
		"last_purchase_id",
		"last_purchase_date",
		"last_supplier_id",
		"last_supplier_name",
		"last_receipt_unit",
		"last_receipt_unit_cost",
		"last_receipt_photo_url",
		"cost_price",
		"unit_cost",
	} {
		if strings.Contains(pubStr, forbidden) {
			t.Fatalf("ProductPublicView leaked %q: %s", forbidden, pubStr)
		}
	}

	own := catalog.ProductOwnerView{
		ID:                  "p-1",
		SKU:                 "SKU-1",
		Name:                "Plastik OPP 10x10",
		BaseUnit:            "PCS",
		CostPrice:           24.48,
		HasReceipt:          true,
		LastPurchaseID:      "pu-1",
		LastPurchaseDate:    "2026-12-20",
		LastSupplierID:      "sup-1",
		LastSupplierName:    "PT Bukit Inti",
		LastReceiptUnit:     "PCS",
		LastReceiptUnitCost: 24.48,
		LastReceiptPhotoURL: "/media/receipts/nota.webp",
	}
	ownRaw, err := json.Marshal(own)
	if err != nil {
		t.Fatalf("marshal owner view: %v", err)
	}
	ownStr := string(ownRaw)
	for _, expected := range []string{
		`"has_receipt":true`,
		`"last_purchase_id":"pu-1"`,
		`"last_supplier_name":"PT Bukit Inti"`,
		`"last_receipt_unit_cost":24.48`,
	} {
		if !strings.Contains(ownStr, expected) {
			t.Fatalf("ProductOwnerView missing %s in %s", expected, ownStr)
		}
	}
}

func TestCatalogReceiptMetaAndETagOnAffectStockFalse(t *testing.T) {
	pool, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Jembatan Nota",
		FullName:  "Owner Nota",
		Email:     fmt.Sprintf("nota-bridge-%d@serambi.test", suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}

	prod, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		Name:      "Mika Bento 4 Sekat",
		Rack:      "RAK B2",
		CostPrice: 1200,
		Stock:     50,
		Units:     []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 1800}},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, err := db.ParseUUID(prod.ID)
	if err != nil {
		t.Fatalf("ParseUUID: %v", err)
	}

	ownerBefore, etagBefore, err := catSvc.ListProducts(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListProducts before: %v", err)
	}
	if len(ownerBefore) != 1 {
		t.Fatalf("expected 1 product, got %d", len(ownerBefore))
	}
	if v, ok := ownerBefore[0].(catalog.ProductOwnerView); !ok || v.HasReceipt {
		t.Fatalf("expected HasReceipt=false before purchase_items, got %+v", ownerBefore[0])
	}

	// Insert a supplier + COMPLETED purchase with affect_stock = false (no product_batches created!)
	var supplierID, purchaseID pgtype.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO suppliers (tenant_id, name) VALUES ($1, 'PT Kemasan Jaya') RETURNING id
	`, owner.Principal.TenantID).Scan(&supplierID); err != nil {
		t.Fatalf("insert supplier: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO purchases (
			tenant_id, supplier_id, invoice_no, purchase_date, status,
			expense_category, affect_stock, total_amount, receipt_photo_url
		) VALUES (
			$1, $2, 'INV-ARSIP-01', '2026-12-18', 'COMPLETED',
			'STOK_DAGANG', FALSE, 125000, 'receipts/arsip-01.webp'
		) RETURNING id
	`, owner.Principal.TenantID, supplierID).Scan(&purchaseID); err != nil {
		t.Fatalf("insert purchase: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO purchase_items (
			tenant_id, purchase_id, product_id, raw_item_name, unit_name, qty, unit_cost, subtotal
		) VALUES (
			$1, $2, $3, 'Mika Bento 4 Sekat', 'PCS', 100, 1250.5, 125050
		)
	`, owner.Principal.TenantID, purchaseID, prodUUID); err != nil {
		t.Fatalf("insert purchase_item: %v", err)
	}

	ownerAfter, etagAfter, err := catSvc.ListProducts(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ListProducts after: %v", err)
	}
	if etagAfter == etagBefore {
		t.Fatalf("expected ETag to change after affect_stock=false purchase_items commit, still %q", etagAfter)
	}
	v, ok := ownerAfter[0].(catalog.ProductOwnerView)
	if !ok {
		t.Fatalf("expected ProductOwnerView, got %T", ownerAfter[0])
	}
	if !v.HasReceipt || v.LastPurchaseID != purchaseID.String() || v.LastSupplierName != "PT Kemasan Jaya" || v.LastReceiptUnit != "PCS" || math.Abs(v.LastReceiptUnitCost-1250.5) > 0.001 {
		t.Fatalf("unexpected receipt meta on ProductOwnerView: %+v", v)
	}

	// STAFF must receive zero receipt/supplier/HPP fields
	staffAfter, _, err := catSvc.ListProducts(ctx, owner.Principal.TenantID, "STAFF")
	if err != nil {
		t.Fatalf("ListProducts STAFF after: %v", err)
	}
	staffJSON, _ := json.Marshal(staffAfter)
	for _, forbidden := range []string{"has_receipt", "last_purchase_id", "last_supplier_name", "last_receipt_unit_cost", "last_receipt_photo_url", "cost_price"} {
		if strings.Contains(string(staffJSON), forbidden) {
			t.Fatalf("STAFF JSON leaked %q: %s", forbidden, string(staffJSON))
		}
	}
}

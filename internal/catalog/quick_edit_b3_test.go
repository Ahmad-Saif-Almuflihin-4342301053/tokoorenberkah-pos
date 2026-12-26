package catalog_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/catalog"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

func int64Ptr(v int64) *int64       { return &v }
func float64Ptr(v float64) *float64 { return &v }

func registerQuickEditB3Tenant(t *testing.T, authSvc *auth.Service, prefix string) auth.AuthResult {
	t.Helper()
	res, err := authSvc.RegisterTenantOwner(context.Background(), auth.RegisterInput{
		StoreName: "Toko B3 " + prefix,
		FullName:  "Owner " + prefix,
		Email:     fmt.Sprintf("b3-%s-%d@serambi.test", prefix, time.Now().UnixNano()),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("RegisterTenantOwner(%s): %v", prefix, err)
	}
	return res
}

func insertCustomerPriceForUnit(t *testing.T, pool *pgxpool.Pool, tenantID, productID pgtype.UUID, unitName string, customPrice int64) pgtype.UUID {
	t.Helper()
	ctx := context.Background()
	var unitID pgtype.UUID
	if err := pool.QueryRow(ctx, `
		SELECT id FROM product_units
		WHERE tenant_id = $1 AND product_id = $2 AND unit_name = $3
	`, tenantID, productID, unitName).Scan(&unitID); err != nil {
		t.Fatalf("find product_unit %s: %v", unitName, err)
	}
	var custID pgtype.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO customers (tenant_id, code, name, customer_type, default_tier)
		VALUES ($1, 'SPPG-B3', 'SPPG Kontrak B3', 'B2B', 'CUSTOM')
		RETURNING id
	`, tenantID).Scan(&custID); err != nil {
		t.Fatalf("insert customer: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO customer_prices (tenant_id, customer_id, product_unit_id, custom_price)
		VALUES ($1, $2, $3, $4)
	`, tenantID, custID, unitID, customPrice); err != nil {
		t.Fatalf("insert customer_price: %v", err)
	}
	return unitID
}

func insertOpnameSessionForProduct(t *testing.T, pool *pgxpool.Pool, tenantID, actorID, productID pgtype.UUID, status string) pgtype.UUID {
	t.Helper()
	ctx := context.Background()
	var areaID, locID, sessID pgtype.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO storage_areas (tenant_id, name, sort_order)
		VALUES ($1, $2, 1)
		RETURNING id
	`, tenantID, fmt.Sprintf("AREA-%d", time.Now().UnixNano())).Scan(&areaID); err != nil {
		t.Fatalf("insert storage_area: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO storage_locations (tenant_id, area_id, code, name)
		VALUES ($1, $2, $3, 'Rak Opname')
		RETURNING id
	`, tenantID, areaID, fmt.Sprintf("RAK-%d", time.Now().UnixNano())).Scan(&locID); err != nil {
		t.Fatalf("insert storage_location: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO opname_sessions (tenant_id, location_id, status, created_by)
		VALUES ($1, $2, $3, $4)
		RETURNING id
	`, tenantID, locID, status, actorID).Scan(&sessID); err != nil {
		t.Fatalf("insert opname_session: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO opname_items (tenant_id, session_id, product_id, system_qty)
		VALUES ($1, $2, $3, 10)
	`, tenantID, sessID, productID); err != nil {
		t.Fatalf("insert opname_item: %v", err)
	}
	return sessID
}

func TestQuickEditB3MultiUnitBaseConversionAndValidation(t *testing.T) {
	pool, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()
	owner := registerQuickEditB3Tenant(t, authSvc, "multiunit")

	// Buat produk awal dalam basis PAK dengan batch FEFO yang punya FK purchase_id & supplier_id.
	prod, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		SKU:         "B3-PAK-001",
		Name:        "Tisu Wajah 1 Pak",
		Rack:        "RAK A1",
		CostPrice:   10001, // 10001 * 0.125 = 1250.125 (menguji presisi roundCost4)
		Stock:       3,
		TrackExpiry: true,
		Batches: []catalog.BatchInput{
			{Code: "B3-L1", ExpiryDate: "2027-03-01", RemainingQty: 2, UnitCost: 10001},
			{Code: "B3-L2", ExpiryDate: "2027-06-01", RemainingQty: 1, UnitCost: 12000},
		},
		Units: []catalog.UnitPayload{
			{Unit: "PAK", Conversion: 1, RetailPrice: 15000},
		},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)

	// Tambat supplier_id & purchase_id ke batch B3-L1 untuk memastikan FK & ID batch tidak terhapus.
	var supplierID, purchaseID, batch1IDBefore pgtype.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO suppliers (tenant_id, name) VALUES ($1, 'PT Kertas Jaya') RETURNING id`, owner.Principal.TenantID).Scan(&supplierID); err != nil {
		t.Fatalf("insert supplier: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO purchases (tenant_id, supplier_id, invoice_no, purchase_date, status, expense_category, total_amount)
		VALUES ($1, $2, 'INV-B3-01', '2026-12-20', 'COMPLETED', 'BARANG', 32002)
		RETURNING id
	`, owner.Principal.TenantID, supplierID).Scan(&purchaseID); err != nil {
		t.Fatalf("insert purchase: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		UPDATE product_batches
		SET supplier_id = $3, purchase_id = $4
		WHERE tenant_id = $1 AND product_id = $2 AND batch_code = 'B3-L1'
		RETURNING id
	`, owner.Principal.TenantID, prodUUID, supplierID, purchaseID).Scan(&batch1IDBefore); err != nil {
		t.Fatalf("link batch FK: %v", err)
	}

	// Validasi sebelum side-effect: wholesale_price > 0 tanpa wholesale_min_qty > 0 ditolak.
	if _, err := catSvc.QuickEditProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.QuickEditInput{
		BaseUnit: "PCS",
		Units: []catalog.UnitPayload{
			{Unit: "PCS", Conversion: 1, RetailPrice: 2000},
			{Unit: "PAK", Conversion: 8, RetailPrice: 15000, WholesalePrice: int64Ptr(14000)},
		},
	}, "beranda_tidy"); err == nil {
		t.Fatalf("expected error when wholesale_price > 0 without wholesale_min_qty > 0")
	}

	// Validasi sebelum side-effect: tanpa satuan conversion_qty == 1 ditolak.
	if _, err := catSvc.QuickEditProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.QuickEditInput{
		Units: []catalog.UnitPayload{
			{Unit: "PAK", Conversion: 8, RetailPrice: 15000},
		},
	}, "beranda_tidy"); err == nil {
		t.Fatalf("expected error when no unit has conversion_qty == 1")
	}

	// Validasi sebelum side-effect: stok negatif ditolak.
	if _, err := catSvc.QuickEditProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.QuickEditInput{
		Stock:     -1,
		CostPrice: 1000,
	}, "beranda_tidy"); err == nil {
		t.Fatalf("expected error for negative stock")
	}

	// (a) Quick Edit pecah multi-satuan: 1 PAK -> PCS (1) + PAK (8) dengan harga ecer & grosir + pindah base_unit.
	updated, err := catSvc.QuickEditProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.QuickEditInput{
		BaseUnit:                 "PCS",
		BaseUnitConversionFactor: 0.125, // 1 PCS = 1/8 PAK
		Rack:                     "RAK B3",
		Units: []catalog.UnitPayload{
			{Unit: "PCS", Conversion: 1, RetailPrice: 2000},
			{Unit: "PAK", Conversion: 8, RetailPrice: 15500, WholesaleMinQty: float64Ptr(3), WholesalePrice: int64Ptr(14500)},
		},
	}, "beranda_tidy")
	if err != nil {
		t.Fatalf("QuickEditProduct multi-unit split: %v", err)
	}

	if updated.BaseUnit != "PCS" {
		t.Fatalf("expected base_unit PCS, got %q", updated.BaseUnit)
	}
	if updated.Rack != "RAK B3" {
		t.Fatalf("expected rack RAK B3, got %q", updated.Rack)
	}
	if !updated.IsAudited {
		t.Fatalf("expected is_audited=true")
	}
	// 3 PAK / 0.125 = 24 PCS; HPP 10001 * 0.125 = 1250.125
	if math.Abs(updated.Stock-24) > 0.0001 {
		t.Fatalf("expected stock 24 PCS, got %.4f", updated.Stock)
	}
	if math.Abs(updated.CostPrice-1250.125) > 0.00001 {
		t.Fatalf("expected cost_price 1250.125, got %.6f", updated.CostPrice)
	}
	if len(updated.Units) != 2 {
		t.Fatalf("expected 2 units, got %d", len(updated.Units))
	}
	// Pastikan in.Units tidak terkena double conversion (PCS=1, PAK=8 utuh).
	byUnit := map[string]catalog.UnitPayload{}
	for _, u := range updated.Units {
		byUnit[u.Unit] = u
	}
	if math.Abs(byUnit["PCS"].Conversion-1) > 0.0001 || byUnit["PCS"].RetailPrice != 2000 {
		t.Fatalf("unexpected PCS unit: %+v", byUnit["PCS"])
	}
	if math.Abs(byUnit["PAK"].Conversion-8) > 0.0001 || byUnit["PAK"].RetailPrice != 15500 ||
		byUnit["PAK"].WholesalePrice == nil || *byUnit["PAK"].WholesalePrice != 14500 ||
		byUnit["PAK"].WholesaleMinQty == nil || math.Abs(*byUnit["PAK"].WholesaleMinQty-3) > 0.0001 {
		t.Fatalf("unexpected PAK unit: %+v", byUnit["PAK"])
	}

	// Pastikan batch FEFO dikonversi in-place tanpa menghapus ID/FK.
	if len(updated.Batches) != 2 {
		t.Fatalf("expected 2 batches preserved, got %d", len(updated.Batches))
	}
	var batch1IDAfter pgtype.UUID
	if err := pool.QueryRow(ctx, `
		SELECT id FROM product_batches
		WHERE tenant_id = $1 AND product_id = $2 AND batch_code = 'B3-L1'
	`, owner.Principal.TenantID, prodUUID).Scan(&batch1IDAfter); err != nil {
		t.Fatalf("query B3-L1 id after conversion: %v", err)
	}
	if batch1IDAfter != batch1IDBefore || updated.Batches[0].PurchaseID != purchaseID.String() {
		t.Fatalf("batch B3-L1 ID or purchase_id FK lost: before=%s after=%s batch=%+v", batch1IDBefore, batch1IDAfter, updated.Batches[0])
	}
	if math.Abs(updated.Batches[0].RemainingQty-16) > 0.0001 || math.Abs(updated.Batches[0].UnitCost-1250.125) > 0.00001 {
		t.Fatalf("unexpected converted B3-L1: %+v", updated.Batches[0])
	}
	if math.Abs(updated.Batches[1].RemainingQty-8) > 0.0001 || math.Abs(updated.Batches[1].UnitCost-1500) > 0.00001 {
		t.Fatalf("unexpected converted B3-L2: %+v", updated.Batches[1])
	}

	// Konversi base_unit murni TIDAK boleh memicu stock_movements ADJUSTMENT palsu.
	var adjCount int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM stock_movements
		WHERE tenant_id = $1 AND product_id = $2 AND movement_type = 'ADJUSTMENT'
	`, owner.Principal.TenantID, prodUUID).Scan(&adjCount); err != nil {
		t.Fatalf("count ADJUSTMENT movements: %v", err)
	}
	if adjCount != 0 {
		t.Fatalf("expected 0 ADJUSTMENT movements on pure base_unit conversion, got %d", adjCount)
	}

	// Pastikan source_context beranda_tidy tercatat di product_field_changes (tidak tertimpa pos_quick_edit).
	changes, err := catSvc.ListProductFieldChanges(ctx, owner.Principal.TenantID, prodUUID)
	if err != nil {
		t.Fatalf("ListProductFieldChanges: %v", err)
	}
	seenFields := map[string]string{}
	for _, ch := range changes {
		seenFields[ch.FieldName] = ch.SourceContext
	}
	for _, wantField := range []string{"base_unit", "cost_price", "current_stock", "rack_location", "retail_price:PCS", "wholesale_price:PAK", "wholesale_min_qty:PAK"} {
		gotSrc, ok := seenFields[wantField]
		if !ok {
			t.Fatalf("expected field %q logged in product_field_changes, got keys=%v", wantField, seenFields)
		}
		if gotSrc != "beranda_tidy" {
			t.Fatalf("expected source_context beranda_tidy for %q, got %q", wantField, gotSrc)
		}
	}

	// Uji roundCost4 eksplisit saat edit HPP non-konversi.
	updated2, err := catSvc.QuickEditProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.QuickEditInput{
		UnitName:    "PCS",
		CostPrice:   1250.12346,
		RetailPrice: 2100,
		Stock:       24,
	}, "barang_quick_edit")
	if err != nil {
		t.Fatalf("QuickEditProduct roundCost4: %v", err)
	}
	if math.Abs(updated2.CostPrice-1250.1235) > 0.00001 {
		t.Fatalf("expected roundCost4 1250.1235, got %.6f", updated2.CostPrice)
	}
}

func TestQuickEditB3CustomerPricesGuardAndUpsertPreservation(t *testing.T) {
	pool, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()
	owner := registerQuickEditB3Tenant(t, authSvc, "custprice")

	prod, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		SKU:       "B3-CP-001",
		Name:      "Beras Kontrak SPPG",
		CostPrice: 12000,
		Stock:     50,
		Units: []catalog.UnitPayload{
			{Unit: "KG", Conversion: 1, RetailPrice: 14000},
			{Unit: "KARUNG", Conversion: 25, RetailPrice: 340000},
		},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)
	karungUnitID := insertCustomerPriceForUnit(t, pool, owner.Principal.TenantID, prodUUID, "KARUNG", 330000)

	// (b.1) Mengubah harga ecer/grosir pada satuan KARUNG tanpa menghapusnya HARUS mempertahankan product_units.id & customer_prices.
	_, err = catSvc.QuickEditProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.QuickEditInput{
		CostPrice: 12000,
		Stock:     50,
		Units: []catalog.UnitPayload{
			{Unit: "KG", Conversion: 1, RetailPrice: 14500},
			{Unit: "KARUNG", Conversion: 25, RetailPrice: 345000, WholesaleMinQty: float64Ptr(4), WholesalePrice: int64Ptr(335000)},
		},
	}, "barang_quick_edit")
	if err != nil {
		t.Fatalf("QuickEditProduct update prices with customer_prices: %v", err)
	}

	var unitIDAfter pgtype.UUID
	var cpPrice int64
	if err := pool.QueryRow(ctx, `
		SELECT pu.id, cp.custom_price
		FROM product_units pu
		JOIN customer_prices cp ON cp.product_unit_id = pu.id AND cp.tenant_id = pu.tenant_id
		WHERE pu.tenant_id = $1 AND pu.product_id = $2 AND pu.unit_name = 'KARUNG'
	`, owner.Principal.TenantID, prodUUID).Scan(&unitIDAfter, &cpPrice); err != nil {
		t.Fatalf("verify customer_prices intact after price update: %v", err)
	}
	if unitIDAfter != karungUnitID || cpPrice != 330000 {
		t.Fatalf("expected KARUNG unit ID %s & price 330000 preserved, got %s & %d", karungUnitID, unitIDAfter, cpPrice)
	}

	// (b.2) Menghapus satuan KARUNG yang masih punya customer_prices HARUS ditolak dengan ErrUnitHasCustomerPrices.
	_, err = catSvc.QuickEditProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.QuickEditInput{
		CostPrice: 12500,
		Stock:     55,
		Units: []catalog.UnitPayload{
			{Unit: "KG", Conversion: 1, RetailPrice: 15000},
		},
	}, "barang_quick_edit")
	if !errors.Is(err, catalog.ErrUnitHasCustomerPrices) {
		t.Fatalf("expected ErrUnitHasCustomerPrices on QuickEditProduct, got %v", err)
	}

	// Pastikan transaksi benar-benar rollback (stok tetap 50 dan KARUNG + customer_prices masih ada).
	var stockNow float64
	var cpCount int
	if err := pool.QueryRow(ctx, `SELECT current_stock::float8 FROM products WHERE id = $1`, prodUUID).Scan(&stockNow); err != nil {
		t.Fatalf("query stock after rollback: %v", err)
	}
	if math.Abs(stockNow-50) > 0.0001 {
		t.Fatalf("expected rollback to preserve stock 50, got %.3f", stockNow)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM customer_prices WHERE tenant_id = $1 AND product_unit_id = $2`, owner.Principal.TenantID, karungUnitID).Scan(&cpCount); err != nil {
		t.Fatalf("count customer_prices: %v", err)
	}
	if cpCount != 1 {
		t.Fatalf("expected customer_prices row preserved, got %d", cpCount)
	}

	// UpdateProduct juga terlindungi oleh guard syncUnits yang sama.
	_, err = catSvc.UpdateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, "OWNER", catalog.SaveProductInput{
		SKU:       prod.SKU,
		Name:      prod.Name,
		CostPrice: 12000,
		Stock:     50,
		Units:     []catalog.UnitPayload{{Unit: "KG", Conversion: 1, RetailPrice: 14500}},
	})
	if !errors.Is(err, catalog.ErrUnitHasCustomerPrices) {
		t.Fatalf("expected ErrUnitHasCustomerPrices on UpdateProduct, got %v", err)
	}
}

func TestQuickEditB3ActiveOpnameGuard(t *testing.T) {
	pool, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()
	owner := registerQuickEditB3Tenant(t, authSvc, "opnameguard")

	prod, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		SKU:       "B3-OPN-001",
		Name:      "Gula Pasir 1 Bal",
		CostPrice: 150000,
		Stock:     4,
		Units: []catalog.UnitPayload{
			{Unit: "BAL", Conversion: 1, RetailPrice: 170000},
		},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)
	sessID := insertOpnameSessionForProduct(t, pool, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, "DRAFT")

	// (c.1) Ubah base_unit dengan k != 1 saat opname aktif ditolak dengan ErrProductInActiveOpname.
	_, err = catSvc.QuickEditProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.QuickEditInput{
		BaseUnit:                 "KG",
		BaseUnitConversionFactor: 0.1,
		Units: []catalog.UnitPayload{
			{Unit: "KG", Conversion: 1, RetailPrice: 18000},
			{Unit: "BAL", Conversion: 10, RetailPrice: 170000},
		},
	}, "barang_quick_edit")
	if !errors.Is(err, catalog.ErrProductInActiveOpname) {
		t.Fatalf("expected ErrProductInActiveOpname when changing base_unit during DRAFT opname, got %v", err)
	}

	// (c.2) Edit harga/grosir TANPA mengubah base_unit tetap diperbolehkan saat opname aktif.
	if _, err := catSvc.QuickEditProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.QuickEditInput{
		CostPrice: 150000,
		Stock:     4,
		Units: []catalog.UnitPayload{
			{Unit: "BAL", Conversion: 1, RetailPrice: 172000, WholesaleMinQty: float64Ptr(2), WholesalePrice: int64Ptr(168000)},
		},
	}, "barang_quick_edit"); err != nil {
		t.Fatalf("expected price-only quick edit allowed during active opname, got %v", err)
	}

	// (c.3) Setelah sesi opname berstatus APPROVED, ubah base_unit kembali diizinkan.
	if _, err := pool.Exec(ctx, `UPDATE opname_sessions SET status = 'APPROVED' WHERE id = $1`, sessID); err != nil {
		t.Fatalf("approve opname session: %v", err)
	}
	converted, err := catSvc.QuickEditProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, prodUUID, catalog.QuickEditInput{
		BaseUnit: "KG",
		Units: []catalog.UnitPayload{
			{Unit: "KG", Conversion: 1, RetailPrice: 18000},
			{Unit: "BAL", Conversion: 10, RetailPrice: 172000},
		},
	}, "barang_quick_edit")
	if err != nil {
		t.Fatalf("expected base_unit conversion allowed after opname APPROVED, got %v", err)
	}
	if converted.BaseUnit != "KG" || math.Abs(converted.Stock-40) > 0.0001 || math.Abs(converted.CostPrice-15000) > 0.0001 {
		t.Fatalf("unexpected converted product after opname approved: %+v", converted)
	}
}

func TestQuickEditB3ETagWholesaleChanges(t *testing.T) {
	pool, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()
	owner := registerQuickEditB3Tenant(t, authSvc, "etagws")

	prod, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		SKU:       "B3-ETAG-001",
		Name:      "Minyak Goreng 1L",
		CostPrice: 14000,
		Stock:     20,
		Units: []catalog.UnitPayload{
			{Unit: "PCS", Conversion: 1, RetailPrice: 16500, WholesaleMinQty: float64Ptr(6), WholesalePrice: int64Ptr(15800)},
		},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)

	etag0, err := catSvc.ProductsETag(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ProductsETag initial: %v", err)
	}

	// (d.1) Ubah HANYA wholesale_price langsung di product_units (tanpa menyentuh products.updated_at).
	if _, err := pool.Exec(ctx, `
		UPDATE product_units SET wholesale_price = 15500
		WHERE tenant_id = $1 AND product_id = $2 AND unit_name = 'PCS'
	`, owner.Principal.TenantID, prodUUID); err != nil {
		t.Fatalf("update wholesale_price: %v", err)
	}
	etag1, err := catSvc.ProductsETag(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ProductsETag after wholesale_price: %v", err)
	}
	if etag1 == etag0 {
		t.Fatalf("expected ProductsETag to change when only wholesale_price changed, still %q", etag1)
	}

	// (d.2) Ubah HANYA wholesale_min_qty langsung di product_units (tanpa menyentuh products.updated_at).
	if _, err := pool.Exec(ctx, `
		UPDATE product_units SET wholesale_min_qty = 12
		WHERE tenant_id = $1 AND product_id = $2 AND unit_name = 'PCS'
	`, owner.Principal.TenantID, prodUUID); err != nil {
		t.Fatalf("update wholesale_min_qty: %v", err)
	}
	etag2, err := catSvc.ProductsETag(ctx, owner.Principal.TenantID, "OWNER")
	if err != nil {
		t.Fatalf("ProductsETag after wholesale_min_qty: %v", err)
	}
	if etag2 == etag1 {
		t.Fatalf("expected ProductsETag to change when only wholesale_min_qty changed, still %q", etag2)
	}
}

func TestQuickEditB3ReceiptPhotoFallbackTenantIsolationAndLegacyPayload(t *testing.T) {
	pool, authSvc, catSvc := openCatalogTestEnv(t)
	ctx := context.Background()
	ownerA := registerQuickEditB3Tenant(t, authSvc, "receiptA")
	ownerB := registerQuickEditB3Tenant(t, authSvc, "receiptB")

	prod, err := catSvc.CreateProduct(ctx, ownerA.Principal.TenantID, ownerA.Principal.UserID, catalog.SaveProductInput{
		SKU:       "B3-RCP-001",
		Name:      "Gelas Plastik 16oz",
		CostPrice: 500,
		Stock:     100,
		Units:     []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 700}},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)

	// Buat purchase COMPLETED dengan receipt_photo_url KOSONG, tetapi memiliki 2 foto di purchase_photos.
	var supplierID, purchaseID pgtype.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO suppliers (tenant_id, name) VALUES ($1, 'CV Sumber Gelas') RETURNING id`, ownerA.Principal.TenantID).Scan(&supplierID); err != nil {
		t.Fatalf("insert supplier: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO purchases (
			tenant_id, supplier_id, invoice_no, purchase_date, status,
			expense_category, affect_stock, total_amount, receipt_photo_url
		) VALUES (
			$1, $2, 'INV-PHOTO-01', '2026-12-22', 'COMPLETED',
			'BARANG', TRUE, 50000, ''
		) RETURNING id
	`, ownerA.Principal.TenantID, supplierID).Scan(&purchaseID); err != nil {
		t.Fatalf("insert purchase: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO purchase_items (tenant_id, purchase_id, product_id, raw_item_name, unit_name, qty, unit_cost, subtotal)
		VALUES ($1, $2, $3, 'Gelas Plastik 16oz', 'PCS', 100, 500, 50000)
	`, ownerA.Principal.TenantID, purchaseID, prodUUID); err != nil {
		t.Fatalf("insert purchase_item: %v", err)
	}
	// Sisipkan page_order=2 dulu lalu page_order=1 untuk memverifikasi ORDER BY page_order ASC LIMIT 1.
	if _, err := pool.Exec(ctx, `
		INSERT INTO purchase_photos (tenant_id, purchase_id, photo_key, photo_url, page_order)
		VALUES
			($1, $2, 'receipts/page2.webp', '/media/receipts/page2.webp', 2),
			($1, $2, 'receipts/page1.webp', '/media/receipts/page1.webp', 1)
	`, ownerA.Principal.TenantID, purchaseID); err != nil {
		t.Fatalf("insert purchase_photos: %v", err)
	}

	// (e.1) Isolasi tenant_id: Tenant B tidak boleh bisa QuickEdit produk milik Tenant A.
	_, err = catSvc.QuickEditProduct(ctx, ownerB.Principal.TenantID, ownerB.Principal.UserID, prodUUID, catalog.QuickEditInput{
		UnitName:    "PCS",
		CostPrice:   600,
		RetailPrice: 800,
		Stock:       100,
	}, "pos_quick_edit")
	if !errors.Is(err, catalog.ErrProductNotFound) {
		t.Fatalf("expected ErrProductNotFound for cross-tenant quick edit, got %v", err)
	}

	// (e.2) Payload lama (unit_name, cost_price, retail_price, stock) tetap kompatibel mundur,
	// source beranda_tidy tidak tertimpa, dan response mengembalikan meta bukti nota dari fallback purchase_photos.
	updated, err := catSvc.QuickEditProduct(ctx, ownerA.Principal.TenantID, ownerA.Principal.UserID, prodUUID, catalog.QuickEditInput{
		UnitName:    "PCS",
		CostPrice:   525.5,
		RetailPrice: 750,
		Stock:       110,
	}, "beranda_tidy")
	if err != nil {
		t.Fatalf("QuickEditProduct legacy payload: %v", err)
	}
	if !updated.HasReceipt || updated.LastPurchaseID != purchaseID.String() ||
		updated.LastSupplierName != "CV Sumber Gelas" || updated.LastPurchaseDate != "2026-12-22" ||
		updated.LastReceiptPhotoURL != "/media/receipts/page1.webp" {
		t.Fatalf("unexpected receipt fallback meta on QuickEditProduct response: %+v", updated)
	}
	if math.Abs(updated.CostPrice-525.5) > 0.0001 || math.Abs(updated.Stock-110) > 0.0001 || updated.Units[0].RetailPrice != 750 {
		t.Fatalf("legacy payload fields not applied properly: %+v", updated)
	}

	changes, err := catSvc.ListProductFieldChanges(ctx, ownerA.Principal.TenantID, prodUUID)
	if err != nil {
		t.Fatalf("ListProductFieldChanges: %v", err)
	}
	if len(changes) == 0 || changes[0].SourceContext != "beranda_tidy" {
		t.Fatalf("expected source_context beranda_tidy preserved, got %+v", changes)
	}
}

package purchases_test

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
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/purchases"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestCommitPurchaseB2Integration(t *testing.T) {
	pool, authSvc, catSvc, svc, _, _ := openPurchasesTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	ownerA, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko B2 A",
		FullName:  "Owner B2 A",
		Email:     fmt.Sprintf("b2-a-%d@serambi.test", suffix),
		Password:  "secret1234",
	})
	if err != nil {
		t.Fatalf("register A: %v", err)
	}
	ownerB, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko B2 B",
		FullName:  "Owner B2 B",
		Email:     fmt.Sprintf("b2-b-%d@serambi.test", suffix),
		Password:  "secret1234",
	})
	if err != nil {
		t.Fatalf("register B: %v", err)
	}
	tenantA, actorA := ownerA.Principal.TenantID, ownerA.Principal.UserID
	tenantB, actorB := ownerB.Principal.TenantID, ownerB.Principal.UserID

	supA, err := svc.CreateSupplier(ctx, tenantA, purchases.CreateSupplierInput{Name: "PT Grosir B2"})
	if err != nil {
		t.Fatalf("create supplier A: %v", err)
	}

	// Seed a storage_area + storage_location for Tenant A (and one for Tenant B for isolation check)
	var areaAID, locAID, areaBID, locBID pgtype.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO storage_areas (tenant_id, name) VALUES ($1, 'Gudang Utama') RETURNING id`, tenantA).Scan(&areaAID); err != nil {
		t.Fatalf("seed area A: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO storage_locations (tenant_id, area_id, code, name) VALUES ($1, $2, 'A-01', 'Rak A-01') RETURNING id`, tenantA, areaAID).Scan(&locAID); err != nil {
		t.Fatalf("seed location A: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO storage_areas (tenant_id, name) VALUES ($1, 'Gudang B') RETURNING id`, tenantB).Scan(&areaBID); err != nil {
		t.Fatalf("seed area B: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO storage_locations (tenant_id, area_id, code, name) VALUES ($1, $2, 'B-99', 'Rak B-99') RETURNING id`, tenantB, areaBID).Scan(&locBID); err != nil {
		t.Fatalf("seed location B: %v", err)
	}

	t.Run("(a) inline new product + multi-unit 1 PAK->8 PCS + retail_price>0 -> is_audited=true, location_id inherited, 4-dec HPP from line total", func(t *testing.T) {
		draft, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			SupplierID:      supA.ID,
			InvoiceNo:       "INV-B2-NEW-1",
			PurchaseDate:    "2026-12-27",
			PaymentStatus:   purchases.PaymentUnpaid,
			ExpenseCategory: purchases.ExpenseBarang,
		})
		if err != nil {
			t.Fatalf("create draft: %v", err)
		}
		draftID := mustUUID(t, draft.ID)

		locStr := locAID.String()
		whPrice := int64(1500)
		whMin := 10.0
		sub := int64(10000) // 1 PAK = 300 PCS -> 10000 / 300 = 33.3333 / PCS (tests 4-decimal RoundCost4!)
		saveAlias := true
		res, err := svc.CommitPurchase(ctx, tenantA, draftID, actorA, purchases.CommitPurchaseInput{
			IdempotencyKey: "idem-b2-a",
			Items: []purchases.CommitPurchaseItemInput{
				{
					ProductName:        "Plastik Klip 5x8",
					RawItemName:        "KLIP 5X8 1PAK",
					UnitName:           "PAK",
					BaseUnit:           "PCS",
					LocationID:         &locStr,
					Qty:                1,
					UnitCost:           10000,
					Subtotal:           &sub,
					UseLineTotalForHPP: true,
					SaveAlias:          &saveAlias,
					Units: []purchases.CommitProductUnitInput{
						{Unit: "PCS", Conversion: 1, RetailPrice: 100, IsBase: true},
						{Unit: "PAK", Conversion: 300, RetailPrice: 15000, WholesalePrice: &whPrice, WholesaleMinQty: &whMin},
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("CommitPurchase inline new product: %v", err)
		}
		if res.ProductsCreated != 1 || res.BatchesCreated != 1 || res.AliasesSaved != 1 {
			t.Fatalf("unexpected stats: products=%d batches=%d aliases=%d", res.ProductsCreated, res.BatchesCreated, res.AliasesSaved)
		}
		if len(res.Purchase.Items) != 1 || res.Purchase.Items[0].ProductID == "" {
			t.Fatalf("expected committed item linked to new product, got %+v", res.Purchase.Items)
		}
		newProdID := mustUUID(t, res.Purchase.Items[0].ProductID)

		var (
			isAudited    bool
			costNum      pgtype.Numeric
			stockNum     pgtype.Numeric
			prodLocID    pgtype.UUID
			batchLocID   pgtype.UUID
			batchCostNum pgtype.Numeric
		)
		if err := pool.QueryRow(ctx, `
			SELECT is_audited, cost_price, current_stock, location_id
			FROM products WHERE id = $1 AND tenant_id = $2
		`, newProdID, tenantA).Scan(&isAudited, &costNum, &stockNum, &prodLocID); err != nil {
			t.Fatalf("query new product: %v", err)
		}
		if !isAudited {
			t.Fatalf("expected is_audited=true when retail_price > 0")
		}
		if prodLocID != locAID {
			t.Fatalf("expected product location_id=%s, got %s", locAID.String(), prodLocID.String())
		}
		if math.Abs(db.FloatFromNumeric(costNum)-33.3333) > 0.0001 {
			t.Fatalf("expected 4-dec cost_price 33.3333, got %v", db.FloatFromNumeric(costNum))
		}
		if math.Abs(db.FloatFromNumeric(stockNum)-300) > 0.001 {
			t.Fatalf("expected stock 300 PCS, got %v", db.FloatFromNumeric(stockNum))
		}

		if err := pool.QueryRow(ctx, `
			SELECT location_id, unit_cost FROM product_batches
			WHERE product_id = $1 AND tenant_id = $2
		`, newProdID, tenantA).Scan(&batchLocID, &batchCostNum); err != nil {
			t.Fatalf("query new batch: %v", err)
		}
		if batchLocID != locAID {
			t.Fatalf("expected batch to inherit location_id=%s, got %s", locAID.String(), batchLocID.String())
		}
		if math.Abs(db.FloatFromNumeric(batchCostNum)-33.3333) > 0.0001 {
			t.Fatalf("expected batch unit_cost 33.3333, got %v", db.FloatFromNumeric(batchCostNum))
		}
	})

	t.Run("(b) inline new product with retail_price=0 succeeds with stock/batch and is_audited=false (Gacha queue)", func(t *testing.T) {
		draft, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			SupplierID:      supA.ID,
			InvoiceNo:       "INV-B2-GACHA-1",
			PurchaseDate:    "2026-12-27",
			PaymentStatus:   purchases.PaymentUnpaid,
			ExpenseCategory: purchases.ExpenseBarang,
		})
		if err != nil {
			t.Fatalf("create draft: %v", err)
		}
		draftID := mustUUID(t, draft.ID)

		sub := int64(618000) // Nota 2 kolom: 1 BAL = 15 KG, total 618.000 -> 41200 / KG
		res, err := svc.CommitPurchase(ctx, tenantA, draftID, actorA, purchases.CommitPurchaseInput{
			Items: []purchases.CommitPurchaseItemInput{
				{
					RawItemName:        "Gula Curah 15KG",
					UnitName:           "BAL",
					BaseUnit:           "KG",
					Qty:                1,
					UnitCost:           618000,
					Subtotal:           &sub,
					UseLineTotalForHPP: true,
					Units: []purchases.CommitProductUnitInput{
						{Unit: "KG", Conversion: 1, RetailPrice: 0, IsBase: true},
						{Unit: "BAL", Conversion: 15, RetailPrice: 0},
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("CommitPurchase retail_price=0: %v", err)
		}
		if res.ProductsCreated != 1 || res.BatchesCreated != 1 {
			t.Fatalf("expected 1 product & 1 batch created, got %+v", res)
		}
		prodID := mustUUID(t, res.Purchase.Items[0].ProductID)
		var isAudited bool
		var stockNum pgtype.Numeric
		if err := pool.QueryRow(ctx, `SELECT is_audited, current_stock FROM products WHERE id = $1 AND tenant_id = $2`, prodID, tenantA).Scan(&isAudited, &stockNum); err != nil {
			t.Fatalf("query gacha product: %v", err)
		}
		if isAudited {
			t.Fatalf("expected is_audited=false when retail_price == 0")
		}
		if math.Abs(db.FloatFromNumeric(stockNum)-15) > 0.001 {
			t.Fatalf("expected stock 15 KG, got %v", db.FloatFromNumeric(stockNum))
		}
	})

	t.Run("(c) rejects deleting product_unit referenced by customer_prices with ErrUnitHasCustomerPrices (409)", func(t *testing.T) {
		prod, err := catSvc.CreateProduct(ctx, tenantA, actorA, catalog.SaveProductInput{
			Name:      "Minyak Goreng SPPG",
			CostPrice: 16000,
			Stock:     10,
			Units: []catalog.UnitPayload{
				{Unit: "PCS", Conversion: 1, RetailPrice: 18000},
				{Unit: "PAK", Conversion: 12, RetailPrice: 210000},
			},
		})
		if err != nil {
			t.Fatalf("create product: %v", err)
		}
		prodID := mustUUID(t, prod.ID)

		// Seed customer + customer_prices referencing PAK unit
		var custID, pakUnitID pgtype.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO customers (tenant_id, code, name) VALUES ($1, 'SPPG-01', 'SPPG Dapur 1') RETURNING id`, tenantA).Scan(&custID); err != nil {
			t.Fatalf("seed customer: %v", err)
		}
		if err := pool.QueryRow(ctx, `SELECT id FROM product_units WHERE tenant_id = $1 AND product_id = $2 AND unit_name = 'PAK'`, tenantA, prodID).Scan(&pakUnitID); err != nil {
			t.Fatalf("find PAK unit: %v", err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO customer_prices (tenant_id, customer_id, product_unit_id, custom_price) VALUES ($1, $2, $3, 205000)`, tenantA, custID, pakUnitID); err != nil {
			t.Fatalf("seed customer_prices: %v", err)
		}

		draft, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			SupplierID:      supA.ID,
			InvoiceNo:       "INV-B2-409",
			PurchaseDate:    "2026-12-27",
			PaymentStatus:   purchases.PaymentUnpaid,
			ExpenseCategory: purchases.ExpenseBarang,
		})
		if err != nil {
			t.Fatalf("create draft: %v", err)
		}

		// Try replacing units omitting PAK -> must fail with ErrUnitHasCustomerPrices!
		_, err = svc.CommitPurchase(ctx, tenantA, mustUUID(t, draft.ID), actorA, purchases.CommitPurchaseInput{
			Items: []purchases.CommitPurchaseItemInput{
				{
					ProductID:    prod.ID,
					RawItemName:  "Minyak Goreng SPPG",
					UnitName:     "PCS",
					Qty:          2,
					UnitCost:     16000,
					ReplaceUnits: true,
					Units: []purchases.CommitProductUnitInput{
						{Unit: "PCS", Conversion: 1, RetailPrice: 18500, IsBase: true},
					},
				},
			},
		})
		if !errors.Is(err, purchases.ErrUnitHasCustomerPrices) {
			t.Fatalf("expected ErrUnitHasCustomerPrices, got %v", err)
		}
	})

	t.Run("(d) archive mode (!affect_stock) does not mutate stock, batches, or master product units/rack", func(t *testing.T) {
		prod, err := catSvc.CreateProduct(ctx, tenantA, actorA, catalog.SaveProductInput{
			Name:      "Garam Arsip",
			CostPrice: 5000,
			Stock:     7,
			Rack:      "RAK-LAMA",
			Units:     []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 7000}},
		})
		if err != nil {
			t.Fatalf("create product: %v", err)
		}
		affectFalse := false
		draft, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			SupplierID:      supA.ID,
			InvoiceNo:       "INV-B2-ARCHIVE",
			PurchaseDate:    "2026-11-01",
			PaymentStatus:   purchases.PaymentPaid,
			ExpenseCategory: purchases.ExpenseBarang,
			AffectStock:     &affectFalse,
		})
		if err != nil {
			t.Fatalf("create archive draft: %v", err)
		}

		badRack := "RAK-ARSIP-PALSU"
		res, err := svc.CommitPurchase(ctx, tenantA, mustUUID(t, draft.ID), actorA, purchases.CommitPurchaseInput{
			AffectStock: &affectFalse,
			Items: []purchases.CommitPurchaseItemInput{
				{
					ProductID:    prod.ID,
					RawItemName:  "Garam Arsip",
					UnitName:     "PCS",
					Qty:          50,
					UnitCost:     4800,
					RackLocation: &badRack,
					Units: []purchases.CommitProductUnitInput{
						{Unit: "PCS", Conversion: 1, RetailPrice: 99999, IsBase: true},
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("CommitPurchase archive: %v", err)
		}
		if res.BatchesCreated != 0 {
			t.Fatalf("expected 0 batches in archive mode, got %d", res.BatchesCreated)
		}
		var (
			stockNum   pgtype.Numeric
			costNum    pgtype.Numeric
			rackLoc    string
			retailPrc  int64
		)
		if err := pool.QueryRow(ctx, `SELECT current_stock, cost_price, rack_location FROM products WHERE id = $1`, mustUUID(t, prod.ID)).Scan(&stockNum, &costNum, &rackLoc); err != nil {
			t.Fatalf("query stock: %v", err)
		}
		if math.Abs(db.FloatFromNumeric(stockNum)-7) > 0.001 {
			t.Fatalf("expected archive mode stock unchanged (7), got %v", db.FloatFromNumeric(stockNum))
		}
		if math.Abs(db.FloatFromNumeric(costNum)-5000) > 0.001 {
			t.Fatalf("expected archive mode cost_price unchanged (5000), got %v", db.FloatFromNumeric(costNum))
		}
		if rackLoc != "RAK-LAMA" {
			t.Fatalf("expected archive mode rack_location unchanged (RAK-LAMA), got %q", rackLoc)
		}
		if err := pool.QueryRow(ctx, `SELECT retail_price FROM product_units WHERE product_id = $1 AND unit_name = 'PCS'`, mustUUID(t, prod.ID)).Scan(&retailPrc); err != nil {
			t.Fatalf("query retail_price: %v", err)
		}
		if retailPrc != 7000 {
			t.Fatalf("expected archive mode retail_price unchanged (7000), got %d", retailPrc)
		}
	})

	t.Run("(e) tenant isolation rejects cross-tenant location_id and legacy payload stays compatible", func(t *testing.T) {
		draft, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			SupplierID:      supA.ID,
			InvoiceNo:       "INV-B2-ISO",
			PurchaseDate:    "2026-12-27",
			PaymentStatus:   purchases.PaymentUnpaid,
			ExpenseCategory: purchases.ExpenseBarang,
		})
		if err != nil {
			t.Fatalf("create draft: %v", err)
		}
		// Cross-tenant location_id (Tenant B's location) must be rejected
		badLoc := locBID.String()
		if _, err := svc.CommitPurchase(ctx, tenantA, mustUUID(t, draft.ID), actorA, purchases.CommitPurchaseInput{
			Items: []purchases.CommitPurchaseItemInput{
				{RawItemName: "Barang Cross Tenant", UnitName: "PCS", Qty: 1, UnitCost: 5000, LocationID: &badLoc},
			},
		}); !errors.Is(err, purchases.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for cross-tenant location_id, got %v", err)
		}

		// Cross-tenant commit attempt must fail with ErrPurchaseNotFound
		if _, err := svc.CommitPurchase(ctx, tenantB, mustUUID(t, draft.ID), actorB, purchases.CommitPurchaseInput{}); !errors.Is(err, purchases.ErrPurchaseNotFound) {
			t.Fatalf("expected ErrPurchaseNotFound for cross-tenant commit, got %v", err)
		}

		// Legacy payload (product_id + unit_conversion only, no units[]) still works cleanly
		legacyProd, err := catSvc.CreateProduct(ctx, tenantA, actorA, catalog.SaveProductInput{
			Name:      "Teh Celup Legacy",
			CostPrice: 1000,
			Stock:     5,
			Units:     []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 1500}},
		})
		if err != nil {
			t.Fatalf("create legacy product: %v", err)
		}
		conv := 10.0
		res, err := svc.CommitPurchase(ctx, tenantA, mustUUID(t, draft.ID), actorA, purchases.CommitPurchaseInput{
			Items: []purchases.CommitPurchaseItemInput{
				{ProductID: legacyProd.ID, RawItemName: "Teh Celup Legacy", UnitName: "BOX", UnitConversion: &conv, Qty: 2, UnitCost: 11000},
			},
		})
		if err != nil {
			t.Fatalf("legacy CommitPurchase failed: %v", err)
		}
		if res.BatchesCreated != 1 {
			t.Fatalf("expected 1 batch for legacy payload, got %d", res.BatchesCreated)
		}
	})

	t.Run("(f) retroactive purchase_date sets batch received_at & free bonus item keeps unit_cost=0 without wiping master HPP", func(t *testing.T) {
		prod, err := catSvc.CreateProduct(ctx, tenantA, actorA, catalog.SaveProductInput{
			Name:      "Gula Bonus Retro",
			CostPrice: 14000,
			Stock:     10,
			Units:     []catalog.UnitPayload{{Unit: "KG", Conversion: 1, RetailPrice: 17000}},
		})
		if err != nil {
			t.Fatalf("create product: %v", err)
		}
		draft, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			SupplierID:      supA.ID,
			InvoiceNo:       "INV-RETRO-BONUS",
			PurchaseDate:    "2026-01-15",
			PaymentStatus:   purchases.PaymentPaid,
			ExpenseCategory: purchases.ExpenseBarang,
		})
		if err != nil {
			t.Fatalf("create draft: %v", err)
		}
		zeroSub := int64(0)
		res, err := svc.CommitPurchase(ctx, tenantA, mustUUID(t, draft.ID), actorA, purchases.CommitPurchaseInput{
			Items: []purchases.CommitPurchaseItemInput{
				{
					ProductID:   prod.ID,
					RawItemName: "GULA BONUS 2KG",
					UnitName:    "KG",
					Qty:         2,
					UnitCost:    0,
					Subtotal:    &zeroSub,
				},
			},
		})
		if err != nil {
			t.Fatalf("CommitPurchase retro bonus: %v", err)
		}
		if res.BatchesCreated != 1 {
			t.Fatalf("expected 1 bonus batch created, got %d", res.BatchesCreated)
		}
		var (
			batchCostNum pgtype.Numeric
			receivedAt   time.Time
			masterCost   pgtype.Numeric
		)
		if err := pool.QueryRow(ctx, `
			SELECT unit_cost, received_at
			FROM product_batches
			WHERE purchase_id = $1 AND tenant_id = $2
		`, mustUUID(t, draft.ID), tenantA).Scan(&batchCostNum, &receivedAt); err != nil {
			t.Fatalf("query bonus batch: %v", err)
		}
		if db.FloatFromNumeric(batchCostNum) != 0 {
			t.Fatalf("expected bonus batch unit_cost=0, got %v", db.FloatFromNumeric(batchCostNum))
		}
		if receivedAt.UTC().Format("2006-01-02") != "2026-01-15" {
			t.Fatalf("expected batch received_at date 2026-01-15, got %s", receivedAt.UTC().Format("2006-01-02"))
		}
		if err := pool.QueryRow(ctx, `SELECT cost_price FROM products WHERE id = $1`, mustUUID(t, prod.ID)).Scan(&masterCost); err != nil {
			t.Fatalf("query master cost_price: %v", err)
		}
		if math.Abs(db.FloatFromNumeric(masterCost)-14000) > 0.001 {
			t.Fatalf("expected master cost_price preserved at 14000, got %v", db.FloatFromNumeric(masterCost))
		}
	})

	t.Run("(g) two inline new product rows with same name in one commit create only 1 product and 2 batches", func(t *testing.T) {
		draft, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			SupplierID:      supA.ID,
			InvoiceNo:       "INV-DEDUP-INLINE",
			PurchaseDate:    "2026-12-28",
			PaymentStatus:   purchases.PaymentPaid,
			ExpenseCategory: purchases.ExpenseBarang,
		})
		if err != nil {
			t.Fatalf("create draft: %v", err)
		}
		zeroSub := int64(0)
		res, err := svc.CommitPurchase(ctx, tenantA, mustUUID(t, draft.ID), actorA, purchases.CommitPurchaseInput{
			Items: []purchases.CommitPurchaseItemInput{
				{
					ProductName: "Mika Dedup Baru",
					RawItemName: "MIKA DEDUP BARU",
					UnitName:    "PCS",
					BaseUnit:    "PCS",
					Qty:         10,
					UnitCost:    2000,
					Units:       []purchases.CommitProductUnitInput{{Unit: "PCS", Conversion: 1, RetailPrice: 3000, IsBase: true}},
				},
				{
					ProductName: "  mika dedup baru  ",
					RawItemName: "MIKA DEDUP BONUS",
					UnitName:    "PCS",
					BaseUnit:    "PCS",
					Qty:         2,
					UnitCost:    0,
					Subtotal:    &zeroSub,
				},
			},
		})
		if err != nil {
			t.Fatalf("CommitPurchase inline dedup: %v", err)
		}
		if res.ProductsCreated != 1 || res.BatchesCreated != 2 {
			t.Fatalf("expected 1 product & 2 batches, got products=%d batches=%d", res.ProductsCreated, res.BatchesCreated)
		}
		if res.Purchase.Items[0].ProductID != res.Purchase.Items[1].ProductID {
			t.Fatalf("expected both lines linked to same product ID, got %s vs %s", res.Purchase.Items[0].ProductID, res.Purchase.Items[1].ProductID)
		}
		var (
			stockNum   pgtype.Numeric
			masterCost pgtype.Numeric
		)
		if err := pool.QueryRow(ctx, `SELECT current_stock, cost_price FROM products WHERE id = $1`, mustUUID(t, res.Purchase.Items[0].ProductID)).Scan(&stockNum, &masterCost); err != nil {
			t.Fatalf("query dedup product: %v", err)
		}
		if math.Abs(db.FloatFromNumeric(stockNum)-12) > 0.001 {
			t.Fatalf("expected combined stock 12, got %v", db.FloatFromNumeric(stockNum))
		}
		if math.Abs(db.FloatFromNumeric(masterCost)-2000) > 0.001 {
			t.Fatalf("expected master cost_price preserved at 2000 (not wiped by bonus row), got %v", db.FloatFromNumeric(masterCost))
		}
	})

	t.Run("(i) archive mode (!affect_stock) registers brand-new catalog product with 0 stock, units, HPP & alias, dedups across commits, and blocks OPERASIONAL", func(t *testing.T) {
		affectFalse := false
		saveAliasTrue := true

		archDraft1, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			SupplierID:      supA.ID,
			InvoiceNo:       "INV-101/11/26",
			PurchaseDate:    "2026-11-11",
			PaymentStatus:   purchases.PaymentPaid,
			ExpenseCategory: purchases.ExpenseBarang,
			AffectStock:     &affectFalse,
		})
		if err != nil {
			t.Fatalf("create archive draft 1: %v", err)
		}

		rackMinyak := "RAK MINYAK"
		res1, err := svc.CommitPurchase(ctx, tenantA, mustUUID(t, archDraft1.ID), actorA, purchases.CommitPurchaseInput{
			AffectStock: &affectFalse,
			Items: []purchases.CommitPurchaseItemInput{
				{
					ProductName:  "FRYBEST MINYAK PADAT",
					RawItemName:  "Frybest Frying Fat 15 Kg",
					UnitName:     "PCS",
					BaseUnit:     "KG",
					Qty:          2,
					UnitCost:     345000,
					RackLocation: &rackMinyak,
					SaveAlias:    &saveAliasTrue,
					Units: []purchases.CommitProductUnitInput{
						{Unit: "KG", Conversion: 1, RetailPrice: 0, IsBase: true},
						{Unit: "PCS", Conversion: 15, RetailPrice: 0},
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("CommitPurchase archive new product: %v", err)
		}
		if res1.ProductsCreated != 1 || res1.BatchesCreated != 0 || res1.AliasesSaved != 1 {
			t.Fatalf("expected products=1 batches=0 aliases=1, got products=%d batches=%d aliases=%d", res1.ProductsCreated, res1.BatchesCreated, res1.AliasesSaved)
		}
		createdProdID := res1.Purchase.Items[0].ProductID
		if createdProdID == "" {
			t.Fatalf("expected purchase_items.product_id to be populated on archive commit")
		}

		var (
			archStock pgtype.Numeric
			archCost  pgtype.Numeric
			archRack  string
			pcsConv   pgtype.Numeric
		)
		if err := pool.QueryRow(ctx, `SELECT current_stock, cost_price, rack_location FROM products WHERE id = $1`, mustUUID(t, createdProdID)).Scan(&archStock, &archCost, &archRack); err != nil {
			t.Fatalf("query created archive product: %v", err)
		}
		if math.Abs(db.FloatFromNumeric(archStock)) > 0.001 {
			t.Fatalf("expected 0 stock on archive-created product, got %v", db.FloatFromNumeric(archStock))
		}
		if math.Abs(db.FloatFromNumeric(archCost)-23000) > 0.5 {
			t.Fatalf("expected initial HPP 23000/KG, got %v", db.FloatFromNumeric(archCost))
		}
		if archRack != "RAK MINYAK" {
			t.Fatalf("expected rack RAK MINYAK, got %q", archRack)
		}
		if err := pool.QueryRow(ctx, `SELECT conversion_qty FROM product_units WHERE product_id = $1 AND unit_name = 'PCS'`, mustUUID(t, createdProdID)).Scan(&pcsConv); err != nil {
			t.Fatalf("query PCS unit conversion: %v", err)
		}
		if math.Abs(db.FloatFromNumeric(pcsConv)-15) > 0.001 {
			t.Fatalf("expected PCS conversion 15, got %v", db.FloatFromNumeric(pcsConv))
		}

		archDraft2, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			SupplierID:      supA.ID,
			InvoiceNo:       "INV-088/10/26",
			PurchaseDate:    "2026-10-10",
			PaymentStatus:   purchases.PaymentPaid,
			ExpenseCategory: purchases.ExpenseBarang,
			AffectStock:     &affectFalse,
		})
		if err != nil {
			t.Fatalf("create archive draft 2: %v", err)
		}
		res2, err := svc.CommitPurchase(ctx, tenantA, mustUUID(t, archDraft2.ID), actorA, purchases.CommitPurchaseInput{
			AffectStock: &affectFalse,
			Items: []purchases.CommitPurchaseItemInput{
				{
					ProductName: "  frybest minyak padat ",
					RawItemName: "FRYBEST FAT 15KG LAMA",
					UnitName:    "PCS",
					Qty:         3,
					UnitCost:    315000,
					SaveAlias:   &saveAliasTrue,
				},
			},
		})
		if err != nil {
			t.Fatalf("CommitPurchase second archive dedup: %v", err)
		}
		if res2.ProductsCreated != 0 || res2.BatchesCreated != 0 || res2.Purchase.Items[0].ProductID != createdProdID {
			t.Fatalf("expected dedup to existing product %s with 0 created, got created=%d pid=%s", createdProdID, res2.ProductsCreated, res2.Purchase.Items[0].ProductID)
		}
		if err := pool.QueryRow(ctx, `SELECT cost_price FROM products WHERE id = $1`, mustUUID(t, createdProdID)).Scan(&archCost); err != nil {
			t.Fatalf("re-query cost_price: %v", err)
		}
		if math.Abs(db.FloatFromNumeric(archCost)-23000) > 0.5 {
			t.Fatalf("expected newer HPP 23000 preserved against older archive receipt, got %v", db.FloatFromNumeric(archCost))
		}

		opDraft, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			SupplierID:      supA.ID,
			InvoiceNo:       "OP-LISTRIK-11",
			PurchaseDate:    "2026-11-15",
			PaymentStatus:   purchases.PaymentPaid,
			ExpenseCategory: purchases.ExpenseOperasional,
			AffectStock:     &affectFalse,
		})
		if err != nil {
			t.Fatalf("create operasional draft: %v", err)
		}
		resOp, err := svc.CommitPurchase(ctx, tenantA, mustUUID(t, opDraft.ID), actorA, purchases.CommitPurchaseInput{
			AffectStock: &affectFalse,
			Items: []purchases.CommitPurchaseItemInput{
				{ProductName: "TOKEN LISTRIK PLN", RawItemName: "TOKEN LISTRIK", UnitName: "PCS", Qty: 1, UnitCost: 500000},
			},
		})
		if err != nil {
			t.Fatalf("commit operasional: %v", err)
		}
		if resOp.ProductsCreated != 0 || resOp.Purchase.Items[0].ProductID != "" {
			t.Fatalf("expected 0 catalog products for OPERASIONAL, got created=%d pid=%q", resOp.ProductsCreated, resOp.Purchase.Items[0].ProductID)
		}
	})
}

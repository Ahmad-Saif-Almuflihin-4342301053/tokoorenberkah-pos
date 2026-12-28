package purchases_test

import (
	"context"
	"encoding/json"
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

func strPtr(s string) *string { return &s }
func int64Ptr(v int64) *int64 { return &v }
func boolPtr(b bool) *bool    { return &b }

func TestReopenPurchaseIntegration(t *testing.T) {
	pool, authSvc, catSvc, svc, _, _ := openPurchasesTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	ownerA, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Reopen A",
		FullName:  "Owner Reopen A",
		Email:     fmt.Sprintf("reopen-a-%d@serambi.test", suffix),
		Password:  "secret1234",
	})
	if err != nil {
		t.Fatalf("register A: %v", err)
	}
	ownerB, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Reopen B",
		FullName:  "Owner Reopen B",
		Email:     fmt.Sprintf("reopen-b-%d@serambi.test", suffix),
		Password:  "secret1234",
	})
	if err != nil {
		t.Fatalf("register B: %v", err)
	}
	tenantA, actorA := ownerA.Principal.TenantID, ownerA.Principal.UserID
	tenantB, actorB := ownerB.Principal.TenantID, ownerB.Principal.UserID

	supA, err := svc.CreateSupplier(ctx, tenantA, purchases.CreateSupplierInput{Name: "PT Sumber Reopen"})
	if err != nil {
		t.Fatalf("create supplier A: %v", err)
	}
	supAID := supA.ID

	// (a) Nota tanpa batch (affect_stock=false, payment_status=PAID, mirip 202612-SOK0165)
	//     + alur reopen -> re-commit dengan tax_mode=EXCLUDED & ppn_amount=148676
	//     + verifikasi purchase_items tidak dobel & payment_status tetap PAID.
	t.Run("no_batch_reopen_and_recommit_with_tax", func(t *testing.T) {
		pArchive, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			SupplierID:    supAID,
			InvoiceNo:     "202612-SOK0165",
			PurchaseDate:  "2026-12-20",
			TotalAmount:   int64Ptr(1351600),
			PaymentStatus: "PAID",
			Status:        "COMPLETED",
			AffectStock:   boolPtr(false),
			Items: []purchases.CreatePurchaseItemInput{
				{RawItemName: "PLASTIK HD 24", UnitName: "PAK", Qty: 10, UnitCost: 135160},
			},
		})
		if err != nil {
			t.Fatalf("create archive purchase: %v", err)
		}
		pUUID, _ := db.ParseUUID(pArchive.ID)

		// Validasi reason kosong/pendek -> ErrInvalidInput
		if _, err := svc.ReopenPurchase(ctx, tenantA, pUUID, actorA, purchases.ReopenPurchaseInput{Reason: "ab"}); !errors.Is(err, purchases.ErrInvalidInput) {
			t.Fatalf("expected ErrInvalidInput for short reason, got %v", err)
		}
		// Isolasi lintas tenant -> ErrPurchaseNotFound
		if _, err := svc.ReopenPurchase(ctx, tenantB, pUUID, actorB, purchases.ReopenPurchaseInput{Reason: "Coba lintas tenant"}); !errors.Is(err, purchases.ErrPurchaseNotFound) {
			t.Fatalf("expected ErrPurchaseNotFound cross-tenant, got %v", err)
		}

		// Reopen sukses
		reopenRes, err := svc.ReopenPurchase(ctx, tenantA, pUUID, actorA, purchases.ReopenPurchaseInput{
			Reason: "Koreksi PPN Rp 148.676 belum masuk",
		})
		if err != nil {
			t.Fatalf("reopen archive purchase: %v", err)
		}
		if reopenRes.Purchase.Status != purchases.StatusDraft {
			t.Fatalf("expected status DRAFT, got %q", reopenRes.Purchase.Status)
		}
		if reopenRes.Purchase.PaymentStatus != "PAID" {
			t.Fatalf("expected payment_status PAID preserved, got %q", reopenRes.Purchase.PaymentStatus)
		}
		if reopenRes.RolledBackBatches != 0 || reopenRes.RolledBackQty != 0 {
			t.Fatalf("expected 0 rollback, got batches=%d qty=%v", reopenRes.RolledBackBatches, reopenRes.RolledBackQty)
		}
		if len(reopenRes.Purchase.Items) != 1 {
			t.Fatalf("expected 1 purchase_item preserved for editing, got %d", len(reopenRes.Purchase.Items))
		}

		// Reopen lagi saat sudah DRAFT -> ErrPurchaseNotCompleted
		if _, err := svc.ReopenPurchase(ctx, tenantA, pUUID, actorA, purchases.ReopenPurchaseInput{Reason: "Coba reopen dua kali"}); !errors.Is(err, purchases.ErrPurchaseNotCompleted) {
			t.Fatalf("expected ErrPurchaseNotCompleted on DRAFT, got %v", err)
		}

		// Re-commit dengan pajak baru (tanpa mengirim payment_status -> tetap PAID)
		recommitRes, err := svc.CommitPurchase(ctx, tenantA, pUUID, actorA, purchases.CommitPurchaseInput{
			AffectStock: boolPtr(false),
			TaxMode:     strPtr("EXCLUDED"),
			PPNAmount:   int64Ptr(148676),
			TotalAmount: int64Ptr(1500276),
			Items: []purchases.CommitPurchaseItemInput{
				{RawItemName: "PLASTIK HD 24", UnitName: "PAK", Qty: 10, UnitCost: 150027.6},
			},
		})
		if err != nil {
			t.Fatalf("recommit with tax: %v", err)
		}
		if recommitRes.Purchase.Status != purchases.StatusCompleted {
			t.Fatalf("expected COMPLETED after recommit, got %q", recommitRes.Purchase.Status)
		}
		if recommitRes.Purchase.PaymentStatus != "PAID" {
			t.Fatalf("expected payment_status PAID after recommit, got %q", recommitRes.Purchase.PaymentStatus)
		}
		if len(recommitRes.Purchase.Items) != 1 {
			t.Fatalf("expected 1 purchase_item (no duplicate), got %d", len(recommitRes.Purchase.Items))
		}
		var meta map[string]any
		if err := json.Unmarshal(recommitRes.Purchase.ExtraMetadata, &meta); err != nil {
			t.Fatalf("unmarshal extra_metadata: %v", err)
		}
		if meta["tax_mode"] != "EXCLUDED" || int64(meta["ppn_amount"].(float64)) != 148676 {
			t.Fatalf("expected tax_mode=EXCLUDED & ppn_amount=148676 in extra_metadata, got %+v", meta)
		}
		hist, ok := meta["reopen_history"].([]any)
		if !ok || len(hist) != 1 {
			t.Fatalf("expected 1 reopen_history entry preserved, got %+v", meta["reopen_history"])
		}
	})

	// (b) Rollback batch belum terpakai + invarian current_stock == SUM(remaining_qty)
	//     + compensating stock_movements + re-commit tanpa duplikat stok/items.
	t.Run("unused_batch_rollback_and_recommit_no_dup_stock", func(t *testing.T) {
		prod, err := catSvc.CreateProduct(ctx, tenantA, actorA, catalog.SaveProductInput{
			Name:      "Gula Pasir 1kg",
			CostPrice: 12000,
			Units:     []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 15000}},
		})
		if err != nil {
			t.Fatalf("create product: %v", err)
		}
		prodUUID, _ := db.ParseUUID(prod.ID)

		draft, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			SupplierID:    supAID,
			InvoiceNo:     "INV-ROLLBACK-01",
			PurchaseDate:  "2026-12-25",
			PaymentStatus: "UNPAID",
			Status:        "DRAFT",
			AffectStock:   boolPtr(true),
		})
		if err != nil {
			t.Fatalf("create draft: %v", err)
		}
		pUUID, _ := db.ParseUUID(draft.ID)

		if _, err := svc.CommitPurchase(ctx, tenantA, pUUID, actorA, purchases.CommitPurchaseInput{
			AffectStock: boolPtr(true),
			Items: []purchases.CommitPurchaseItemInput{
				{ProductID: prod.ID, RawItemName: "GULA 1KG", UnitName: "PCS", Qty: 20, UnitCost: 13000},
			},
		}); err != nil {
			t.Fatalf("initial commit: %v", err)
		}

		reopenRes, err := svc.ReopenPurchase(ctx, tenantA, pUUID, actorA, purchases.ReopenPurchaseInput{
			Reason: "Salah baca harga beli PPN",
		})
		if err != nil {
			t.Fatalf("reopen unused batch: %v", err)
		}
		if reopenRes.RolledBackBatches != 1 || math.Abs(reopenRes.RolledBackQty-20) > 0.0001 {
			t.Fatalf("expected 1 batch / 20 qty rolled back, got %d / %v", reopenRes.RolledBackBatches, reopenRes.RolledBackQty)
		}

		// Cek invarian current_stock == SUM(remaining_qty) == 0
		var curStockNum, sumRemNum pgtype.Numeric
		if err := pool.QueryRow(ctx, `SELECT current_stock FROM products WHERE id = $1`, prodUUID).Scan(&curStockNum); err != nil {
			t.Fatalf("query current_stock: %v", err)
		}
		if err := pool.QueryRow(ctx, `SELECT COALESCE(SUM(remaining_qty), 0) FROM product_batches WHERE product_id = $1`, prodUUID).Scan(&sumRemNum); err != nil {
			t.Fatalf("query sum remaining_qty: %v", err)
		}
		if db.FloatFromNumeric(curStockNum) != 0 || db.FloatFromNumeric(sumRemNum) != 0 {
			t.Fatalf("expected stock=0 & sum(remaining_qty)=0, got stock=%v sum=%v", db.FloatFromNumeric(curStockNum), db.FloatFromNumeric(sumRemNum))
		}

		// Cek compensating stock_movements ADJUSTMENT tercatat
		var adjCount int
		if err := pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM stock_movements
			WHERE tenant_id = $1 AND product_id = $2 AND reference_id = $3 AND movement_type = 'ADJUSTMENT' AND qty_delta = -20
		`, tenantA, prodUUID, pUUID).Scan(&adjCount); err != nil {
			t.Fatalf("query stock_movements: %v", err)
		}
		if adjCount != 1 {
			t.Fatalf("expected 1 compensating ADJUSTMENT movement, got %d", adjCount)
		}

		// Re-commit dengan HPP baru 14430 (sudah termasuk PPN 11%) -> stok harus 20 (bukan 40), purchase_items = 1
		recommit, err := svc.CommitPurchase(ctx, tenantA, pUUID, actorA, purchases.CommitPurchaseInput{
			AffectStock: boolPtr(true),
			TaxMode:     strPtr("EXCLUDED"),
			PPNAmount:   int64Ptr(28600),
			Items: []purchases.CommitPurchaseItemInput{
				{ProductID: prod.ID, RawItemName: "GULA 1KG", UnitName: "PCS", Qty: 20, UnitCost: 14430},
			},
		})
		if err != nil {
			t.Fatalf("recommit after rollback: %v", err)
		}
		if len(recommit.Purchase.Items) != 1 {
			t.Fatalf("expected 1 purchase_item after recommit, got %d", len(recommit.Purchase.Items))
		}
		if err := pool.QueryRow(ctx, `SELECT current_stock FROM products WHERE id = $1`, prodUUID).Scan(&curStockNum); err != nil {
			t.Fatalf("query current_stock after recommit: %v", err)
		}
		if math.Abs(db.FloatFromNumeric(curStockNum)-20) > 0.0001 {
			t.Fatalf("expected current_stock=20 (no duplicate stock), got %v", db.FloatFromNumeric(curStockNum))
		}
	})

	// (c) Penolakan 409 saat batch berkurang (remaining_qty < initial_qty) atau current_stock < rollbackQty
	t.Run("reject_used_batch_and_insufficient_stock", func(t *testing.T) {
		prod, err := catSvc.CreateProduct(ctx, tenantA, actorA, catalog.SaveProductInput{
			Name:      "Minyak Goreng 1L",
			CostPrice: 15000,
			Units:     []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 18000}},
		})
		if err != nil {
			t.Fatalf("create product: %v", err)
		}
		prodUUID, _ := db.ParseUUID(prod.ID)

		draft, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			SupplierID:   supAID,
			InvoiceNo:    "INV-USED-01",
			PurchaseDate: "2026-12-25",
			Status:       "DRAFT",
			AffectStock:  boolPtr(true),
		})
		if err != nil {
			t.Fatalf("create draft: %v", err)
		}
		pUUID, _ := db.ParseUUID(draft.ID)

		if _, err := svc.CommitPurchase(ctx, tenantA, pUUID, actorA, purchases.CommitPurchaseInput{
			AffectStock: boolPtr(true),
			Items: []purchases.CommitPurchaseItemInput{
				{ProductID: prod.ID, RawItemName: "MINYAK 1L", UnitName: "PCS", Qty: 10, UnitCost: 15000},
			},
		}); err != nil {
			t.Fatalf("commit: %v", err)
		}

		// Simulasikan current_stock < rollbackQty (anomali stok kurang) -> harus 409 tanpa silent clamp
		if _, err := pool.Exec(ctx, `UPDATE products SET current_stock = 5 WHERE id = $1`, prodUUID); err != nil {
			t.Fatalf("lower current_stock: %v", err)
		}
		var usedErr *purchases.BatchAlreadyUsedError
		_, err = svc.ReopenPurchase(ctx, tenantA, pUUID, actorA, purchases.ReopenPurchaseInput{Reason: "Coba reopen saat stok kurang"})
		if !errors.Is(err, purchases.ErrPurchaseBatchAlreadyUsed) || !errors.As(err, &usedErr) {
			t.Fatalf("expected BatchAlreadyUsedError for insufficient current_stock, got %v", err)
		}

		// Kembalikan current_stock=10, lalu kurangi remaining_qty batch -> harus ditolak 409
		if _, err := pool.Exec(ctx, `UPDATE products SET current_stock = 10 WHERE id = $1`, prodUUID); err != nil {
			t.Fatalf("restore current_stock: %v", err)
		}
		if _, err := pool.Exec(ctx, `UPDATE product_batches SET remaining_qty = 8 WHERE purchase_id = $1`, pUUID); err != nil {
			t.Fatalf("reduce remaining_qty: %v", err)
		}
		_, err = svc.ReopenPurchase(ctx, tenantA, pUUID, actorA, purchases.ReopenPurchaseInput{Reason: "Coba reopen batch terpakai"})
		if !errors.Is(err, purchases.ErrPurchaseBatchAlreadyUsed) {
			t.Fatalf("expected ErrPurchaseBatchAlreadyUsed when remaining_qty reduced, got %v", err)
		}
	})

	// (d) DeleteDraftPurchase: izinkan hapus DRAFT/NEEDS_SUPPLIER & pasca-reopen, tolak COMPLETED (409), & isolasi tenant
	t.Run("delete_draft_purchase_guards_and_tenant_isolation", func(t *testing.T) {
		prod, err := catSvc.CreateProduct(ctx, tenantA, actorA, catalog.SaveProductInput{
			Name:      "Gula Hapus Draft",
			CostPrice: 12000,
			Units:     []catalog.UnitPayload{{Unit: "KG", Conversion: 1, RetailPrice: 15000}},
		})
		if err != nil {
			t.Fatalf("create product: %v", err)
		}
		draft, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			SupplierID:   supAID,
			InvoiceNo:    "INV-DEL-01",
			PurchaseDate: "2026-12-28",
			Status:       "DRAFT",
			AffectStock:  boolPtr(true),
		})
		if err != nil {
			t.Fatalf("create draft: %v", err)
		}
		pUUID, _ := db.ParseUUID(draft.ID)

		// Cross-tenant delete must fail with ErrPurchaseNotFound
		if err := svc.DeleteDraftPurchase(ctx, tenantB, pUUID); !errors.Is(err, purchases.ErrPurchaseNotFound) {
			t.Fatalf("expected ErrPurchaseNotFound for cross-tenant delete, got %v", err)
		}

		// Commit -> COMPLETED must be rejected with ErrPurchaseAlreadyCommitted
		if _, err := svc.CommitPurchase(ctx, tenantA, pUUID, actorA, purchases.CommitPurchaseInput{
			AffectStock: boolPtr(true),
			Items: []purchases.CommitPurchaseItemInput{
				{ProductID: prod.ID, RawItemName: "GULA 1KG", UnitName: "KG", Qty: 5, UnitCost: 12000},
			},
		}); err != nil {
			t.Fatalf("commit before delete test: %v", err)
		}
		if err := svc.DeleteDraftPurchase(ctx, tenantA, pUUID); !errors.Is(err, purchases.ErrPurchaseAlreadyCommitted) {
			t.Fatalf("expected ErrPurchaseAlreadyCommitted for COMPLETED delete, got %v", err)
		}

		// Reopen -> back to DRAFT -> now delete succeeds cleanly
		if _, err := svc.ReopenPurchase(ctx, tenantA, pUUID, actorA, purchases.ReopenPurchaseInput{Reason: "Salah foto nota"}); err != nil {
			t.Fatalf("reopen before delete: %v", err)
		}
		if err := svc.DeleteDraftPurchase(ctx, tenantA, pUUID); err != nil {
			t.Fatalf("DeleteDraftPurchase after reopen failed: %v", err)
		}
		if _, err := svc.GetPurchase(ctx, tenantA, pUUID); !errors.Is(err, purchases.ErrPurchaseNotFound) {
			t.Fatalf("expected ErrPurchaseNotFound after delete, got %v", err)
		}
	})
}

package purchases_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/catalog"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/purchases"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

func seedExtractionForSplitTest(
	t *testing.T,
	ctx context.Context,
	pool *pgxpool.Pool,
	tenantID, purchaseID, actorID pgtype.UUID,
	docs []purchases.ExtractedReceipt,
) {
	t.Helper()
	primary := docs[0]
	primary.MultiReceiptDetected = true
	primary.Documents = docs
	extractedBytes, err := json.Marshal(primary)
	if err != nil {
		t.Fatalf("marshal primary doc: %v", err)
	}
	docsBytes, err := json.Marshal(docs)
	if err != nil {
		t.Fatalf("marshal docs: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO purchase_extractions (
			tenant_id, purchase_id, status, model_used, prompt_version,
			extracted_json, documents_json, hard_flags, match_suggestions, ai_notes,
			tax_mode, created_by
		) VALUES (
			$1, $2, 'READY_REVIEW', 'gemini-test', 'v-test',
			$3, $4, '[]'::jsonb, '[]'::jsonb, '[]'::jsonb,
			'NONE', $5
		)
	`, tenantID, purchaseID, extractedBytes, docsBytes, actorID); err != nil {
		t.Fatalf("seed purchase_extraction: %v", err)
	}
}

func countFilesRecursive(t *testing.T, root string) int {
	t.Helper()
	count := 0
	if err := filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			count++
		}
		return nil
	}); err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return count
}

func TestSplitPurchaseDocumentsIntegration(t *testing.T) {
	pool, authSvc, catSvc, svc, _, mediaDir := openPurchasesTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	ownerA, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Split A",
		FullName:  "Owner Split A",
		Email:     fmt.Sprintf("split-a-%d@serambi.test", suffix),
		Password:  "secret1234",
	})
	if err != nil {
		t.Fatalf("register A: %v", err)
	}
	ownerB, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Split B",
		FullName:  "Owner Split B",
		Email:     fmt.Sprintf("split-b-%d@serambi.test", suffix),
		Password:  "secret1234",
	})
	if err != nil {
		t.Fatalf("register B: %v", err)
	}
	tenantA, actorA := ownerA.Principal.TenantID, ownerA.Principal.UserID
	tenantB, actorB := ownerB.Principal.TenantID, ownerB.Principal.UserID

	// Seed suppliers & products for Tenant A so match_suggestions and supplier_id resolution run for real.
	sup1, err := svc.CreateSupplier(ctx, tenantA, purchases.CreateSupplierInput{Name: "PT Sumber Makmur"})
	if err != nil {
		t.Fatalf("create supplier 1: %v", err)
	}
	sup2, err := svc.CreateSupplier(ctx, tenantA, purchases.CreateSupplierInput{Name: "CV Berkah Abadi"})
	if err != nil {
		t.Fatalf("create supplier 2: %v", err)
	}
	prodGula, err := catSvc.CreateProduct(ctx, tenantA, actorA, catalog.SaveProductInput{
		Name:      "Gula Pasir Gulaku 1kg",
		CostPrice: 15000,
		Stock:     10,
		Units:     []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 18000}},
	})
	if err != nil {
		t.Fatalf("create product gula: %v", err)
	}
	prodTepung, err := catSvc.CreateProduct(ctx, tenantA, actorA, catalog.SaveProductInput{
		Name:      "Tepung Terigu Segitiga Biru 1kg",
		CostPrice: 12000,
		Stock:     20,
		Units:     []catalog.UnitPayload{{Unit: "PCS", Conversion: 1, RetailPrice: 15000}},
	})
	if err != nil {
		t.Fatalf("create product tepung: %v", err)
	}

	// Seed a supplier alias for CV Berkah Abadi -> Tepung Terigu
	sup2UUID, _ := db.ParseUUID(sup2.ID)
	prodTepungUUID, _ := db.ParseUUID(prodTepung.ID)
	if _, err := pool.Exec(ctx, `
		INSERT INTO supplier_product_aliases (
			tenant_id, supplier_id, normalized_raw_name, raw_name_sample, product_id, default_unit, confirmed_by
		) VALUES ($1, $2, $3, 'TPG SGT 1KG', $4, 'PCS', $5)
	`, tenantA, sup2UUID, purchases.NormalizeAliasKey("TPG SGT 1KG"), prodTepungUUID, actorA); err != nil {
		t.Fatalf("seed alias: %v", err)
	}

	t.Run("multi-page split maps photos by page_numbers, sets READY_REVIEW, populates match_suggestions and siblings", func(t *testing.T) {
		created, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			PurchaseDate:    "2026-12-20",
			PaymentStatus:   purchases.PaymentUnknown,
			ExpenseCategory: purchases.ExpenseBarang,
		})
		if err != nil {
			t.Fatalf("create purchase: %v", err)
		}
		purchaseID := mustUUID(t, created.ID)

		ph1, err := svc.AddPurchasePhoto(ctx, tenantA, purchaseID, actorA, "hal1.webp", "image/webp", minimalWebP, purchases.AddPurchasePhotoInput{DocType: purchases.DocTypeFaktur})
		if err != nil {
			t.Fatalf("add photo 1: %v", err)
		}
		ph2, err := svc.AddPurchasePhoto(ctx, tenantA, purchaseID, actorA, "hal2.webp", "image/webp", minimalWebP, purchases.AddPurchasePhotoInput{DocType: purchases.DocTypeLanjutan})
		if err != nil {
			t.Fatalf("add photo 2: %v", err)
		}
		ph3, err := svc.AddPurchasePhoto(ctx, tenantA, purchaseID, actorA, "hal3.webp", "image/webp", minimalWebP, purchases.AddPurchasePhotoInput{DocType: purchases.DocTypeFaktur})
		if err != nil {
			t.Fatalf("add photo 3: %v", err)
		}
		filesBeforeSplit := countFilesRecursive(t, mediaDir)

		seedExtractionForSplitTest(t, ctx, pool, tenantA, purchaseID, actorA, []purchases.ExtractedReceipt{
			{
				DocType:       "NOTA_BELI",
				SupplierName:  "PT Sumber Makmur",
				InvoiceNumber: "SM-001",
				PurchaseDate:  "2026-12-21",
				PaymentStatus: "UNPAID",
				GrandTotal:    json.RawMessage(`150000`),
				PageNumbers:   []int{1, 2},
				Items: []purchases.ExtractedLineItem{
					{RawName: "Gula Pasir Gulaku 1kg", Qty: json.RawMessage(`10`), Unit: "PCS", UnitPrice: json.RawMessage(`15000`), LineSubtotal: json.RawMessage(`150000`)},
				},
			},
			{
				DocType:       "NOTA_BELI",
				SupplierName:  "CV Berkah Abadi",
				InvoiceNumber: "BA-002",
				PurchaseDate:  "2026-12-22",
				PaymentStatus: "PAID",
				GrandTotal:    json.RawMessage(`60000`),
				PageNumbers:   []int{3},
				Items: []purchases.ExtractedLineItem{
					{RawName: "TPG SGT 1KG", Qty: json.RawMessage(`5`), Unit: "PCS", UnitPrice: json.RawMessage(`12000`), LineSubtotal: json.RawMessage(`60000`)},
				},
			},
		})

		// Tenant B isolation check: cannot split Tenant A's purchase
		if _, err := svc.SplitPurchaseDocuments(ctx, tenantB, purchaseID, actorB); !errors.Is(err, purchases.ErrPurchaseNotFound) {
			t.Fatalf("expected ErrPurchaseNotFound for cross-tenant split, got %v", err)
		}

		res, err := svc.SplitPurchaseDocuments(ctx, tenantA, purchaseID, actorA)
		if err != nil {
			t.Fatalf("SplitPurchaseDocuments failed: %v", err)
		}

		// Zero S3/local re-upload during split
		if gotFiles := countFilesRecursive(t, mediaDir); gotFiles != filesBeforeSplit {
			t.Fatalf("expected no re-uploaded files (%d), got %d", filesBeforeSplit, gotFiles)
		}

		if res.SourcePurchaseID != created.ID || res.SourcePurchase.ID != created.ID {
			t.Fatalf("unexpected source purchase ID: %+v", res)
		}
		if len(res.CreatedPurchases) != 1 || len(res.Children) != 1 {
			t.Fatalf("expected 1 child purchase, got created=%d children=%d", len(res.CreatedPurchases), len(res.Children))
		}
		child := res.Children[0]
		childID := mustUUID(t, child.ID)

		// Verify source & child headers and photo partitioning
		if res.SourcePurchase.SupplierID != sup1.ID || res.SourcePurchase.InvoiceNo != "SM-001" {
			t.Fatalf("unexpected source header: supplier=%s inv=%s", res.SourcePurchase.SupplierID, res.SourcePurchase.InvoiceNo)
		}
		if child.SupplierID != sup2.ID || child.InvoiceNo != "BA-002" || child.PurchaseDate != "2026-12-22" || child.TotalAmount != 60000 || child.PaymentStatus != purchases.PaymentPaid {
			t.Fatalf("unexpected child header: %+v", child)
		}
		if child.ExpenseCategory != purchases.ExpenseBarang || child.Status != purchases.StatusDraft {
			t.Fatalf("unexpected child category/status: %s / %s", child.ExpenseCategory, child.Status)
		}

		if len(res.SourcePurchase.Photos) != 2 || res.SourcePurchase.Photos[0].PhotoKey != ph1.PhotoKey || res.SourcePurchase.Photos[1].PhotoKey != ph2.PhotoKey {
			t.Fatalf("expected source to keep pages 1 & 2, got %+v", res.SourcePurchase.Photos)
		}
		if len(child.Photos) != 1 || child.Photos[0].PhotoKey != ph3.PhotoKey {
			t.Fatalf("expected child to link page 3 (%s), got %+v", ph3.PhotoKey, child.Photos)
		}
		if child.ReceiptPhotoURL == "" {
			t.Fatalf("expected child receipt_photo_url synced")
		}

		// Verify READY_REVIEW extraction status & non-empty match_suggestions on BOTH source and child
		childExt, err := svc.GetLatestPurchaseExtraction(ctx, tenantA, childID, false)
		if err != nil {
			t.Fatalf("GetLatestPurchaseExtraction child: %v", err)
		}
		if childExt.Status != "READY_REVIEW" {
			t.Fatalf("expected child extraction READY_REVIEW, got %q", childExt.Status)
		}
		childSuggs := childExt.MatchSuggestions
		if len(childSuggs) != 1 || !childSuggs[0].MatchedByAlias || len(childSuggs[0].Candidates) == 0 || childSuggs[0].Candidates[0].ProductID != prodTepung.ID {
			t.Fatalf("expected child alias match for Tepung (%s), got %+v", prodTepung.ID, childSuggs)
		}

		srcExt, err := svc.GetLatestPurchaseExtraction(ctx, tenantA, purchaseID, false)
		if err != nil {
			t.Fatalf("GetLatestPurchaseExtraction source: %v", err)
		}
		if srcExt.Status != "READY_REVIEW" {
			t.Fatalf("expected source extraction READY_REVIEW, got %q", srcExt.Status)
		}
		srcSuggs := srcExt.MatchSuggestions
		if len(srcSuggs) != 1 || len(srcSuggs[0].Candidates) == 0 || srcSuggs[0].Candidates[0].ProductID != prodGula.ID {
			t.Fatalf("expected source fuzzy match for Gula (%s), got %+v", prodGula.ID, srcSuggs)
		}

		// Verify siblings relay group (1/2, 2/2) on response AND on fresh GetPurchase calls
		for _, sibList := range [][]purchases.PurchaseSiblingDTO{res.Siblings, res.SourcePurchase.Siblings, child.Siblings} {
			if len(sibList) != 2 || sibList[0].ID != created.ID || sibList[0].Index != 1 || sibList[0].Total != 2 || sibList[1].ID != child.ID || sibList[1].Index != 2 || sibList[1].Total != 2 {
				t.Fatalf("unexpected siblings list: %+v", sibList)
			}
		}
		reloadedChild, err := svc.GetPurchase(ctx, tenantA, childID)
		if err != nil {
			t.Fatalf("GetPurchase child: %v", err)
		}
		if len(reloadedChild.Siblings) != 2 || reloadedChild.Siblings[0].ID != created.ID || reloadedChild.Siblings[1].ID != child.ID {
			t.Fatalf("reloaded child missing siblings: %+v", reloadedChild.Siblings)
		}
		if _, err := svc.GetPurchase(ctx, tenantB, childID); !errors.Is(err, purchases.ErrPurchaseNotFound) {
			t.Fatalf("expected cross-tenant GetPurchase child ErrPurchaseNotFound, got %v", err)
		}
	})

	t.Run("single photo split into two receipts shares photo_key safely without S3 deletion on row delete", func(t *testing.T) {
		created, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			PurchaseDate:    "2026-12-23",
			PaymentStatus:   purchases.PaymentUnknown,
			ExpenseCategory: purchases.ExpenseBarang,
		})
		if err != nil {
			t.Fatalf("create single-photo purchase: %v", err)
		}
		purchaseID := mustUUID(t, created.ID)
		ph, err := svc.AddPurchasePhoto(ctx, tenantA, purchaseID, actorA, "dua_struk.webp", "image/webp", minimalWebP, purchases.AddPurchasePhotoInput{})
		if err != nil {
			t.Fatalf("add single photo: %v", err)
		}

		// Also tests legacy fallback when PageNumbers is omitted on doc 2
		seedExtractionForSplitTest(t, ctx, pool, tenantA, purchaseID, actorA, []purchases.ExtractedReceipt{
			{
				DocType:       "NOTA_BELI",
				SupplierName:  "Warung Satu",
				InvoiceNumber: "WS-1",
				PageNumbers:   []int{1},
				Items:         []purchases.ExtractedLineItem{{RawName: "Gula Pasir Gulaku 1kg", Qty: json.RawMessage(`1`), LineSubtotal: json.RawMessage(`15000`)}},
			},
			{
				DocType:       "NOTA_BELI",
				SupplierName:  "Warung Dua",
				InvoiceNumber: "WD-2",
				Items:         []purchases.ExtractedLineItem{{RawName: "Tepung Terigu Segitiga Biru 1kg", Qty: json.RawMessage(`1`), LineSubtotal: json.RawMessage(`12000`)}},
			},
		})

		res, err := svc.SplitPurchaseDocuments(ctx, tenantA, purchaseID, actorA)
		if err != nil {
			t.Fatalf("SplitPurchaseDocuments single photo failed: %v", err)
		}
		if len(res.SourcePurchase.Photos) != 1 || len(res.Children) != 1 || len(res.Children[0].Photos) != 1 {
			t.Fatalf("expected both source and child to have 1 shared photo: src=%d child=%d", len(res.SourcePurchase.Photos), len(res.Children[0].Photos))
		}
		if res.SourcePurchase.Photos[0].PhotoKey != ph.PhotoKey || res.Children[0].Photos[0].PhotoKey != ph.PhotoKey {
			t.Fatalf("expected shared photo_key %s, got src=%s child=%s", ph.PhotoKey, res.SourcePurchase.Photos[0].PhotoKey, res.Children[0].Photos[0].PhotoKey)
		}

		// Deleting child's DB photo row MUST NOT delete underlying storage object or source's photo row.
		childID := mustUUID(t, res.Children[0].ID)
		childPhotoID := mustUUID(t, res.Children[0].Photos[0].ID)
		if err := svc.DeletePurchasePhoto(ctx, tenantA, childID, childPhotoID); err != nil {
			t.Fatalf("DeletePurchasePhoto child: %v", err)
		}
		if _, err := os.Stat(filepath.Join(mediaDir, ph.PhotoKey)); err != nil {
			t.Fatalf("expected shared storage file %s to remain intact after child photo row delete: %v", ph.PhotoKey, err)
		}
		reloadedSrc, err := svc.GetPurchase(ctx, tenantA, purchaseID)
		if err != nil {
			t.Fatalf("GetPurchase source after child photo delete: %v", err)
		}
		if len(reloadedSrc.Photos) != 1 || reloadedSrc.Photos[0].PhotoKey != ph.PhotoKey {
			t.Fatalf("expected source photo intact after child photo delete, got %+v", reloadedSrc.Photos)
		}
	})

	t.Run("rejects splitting COMPLETED purchase with ErrPurchaseAlreadyCommitted", func(t *testing.T) {
		completed, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
			SupplierID:    sup1.ID,
			InvoiceNo:     "DONE-001",
			PurchaseDate:  "2026-12-24",
			PaymentStatus: purchases.PaymentPaid,
			Status:        purchases.StatusCompleted,
			Items: []purchases.CreatePurchaseItemInput{
				{ProductID: prodGula.ID, RawItemName: "Gula Pasir Gulaku 1kg", UnitName: "PCS", Qty: 1, UnitCost: 15000},
			},
		})
		if err != nil {
			t.Fatalf("create completed purchase: %v", err)
		}
		completedID := mustUUID(t, completed.ID)
		seedExtractionForSplitTest(t, ctx, pool, tenantA, completedID, actorA, []purchases.ExtractedReceipt{
			{InvoiceNumber: "D1", Items: []purchases.ExtractedLineItem{{RawName: "A"}}},
			{InvoiceNumber: "D2", Items: []purchases.ExtractedLineItem{{RawName: "B"}}},
		})

		_, err = svc.SplitPurchaseDocuments(ctx, tenantA, completedID, actorA)
		if !errors.Is(err, purchases.ErrPurchaseAlreadyCommitted) {
			t.Fatalf("expected ErrPurchaseAlreadyCommitted for COMPLETED purchase split, got %v", err)
		}
	})
}

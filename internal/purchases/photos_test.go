package purchases_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/purchases"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestPurchasePhotosLifecycleAndFilters(t *testing.T) {
	_, authSvc, _, svc, _, mediaDir := openPurchasesTestEnv(t)
	ctx := context.Background()

	ownerA, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Foto A",
		FullName:  "Owner Foto A",
		Email:     fmt.Sprintf("owner-foto-a-%d@example.com", time.Now().UnixNano()),
		Password:  "secret1234",
	})
	if err != nil {
		t.Fatalf("RegisterTenantOwner A: %v", err)
	}
	ownerB, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Foto B",
		FullName:  "Owner Foto B",
		Email:     fmt.Sprintf("owner-foto-b-%d@example.com", time.Now().UnixNano()),
		Password:  "secret1234",
	})
	if err != nil {
		t.Fatalf("RegisterTenantOwner B: %v", err)
	}

	tenantA := ownerA.Principal.TenantID
	actorA := ownerA.Principal.UserID
	tenantB := ownerB.Principal.TenantID
	actorB := ownerB.Principal.UserID

	// 1. Create 0-item purchase with payment_status=UNKNOWN, affect_stock=false, expense_category=OPERASIONAL
	affectFalse := false
	created, err := svc.CreatePurchase(ctx, tenantA, actorA, purchases.CreatePurchaseInput{
		PurchaseDate:    "2026-12-20",
		PaymentStatus:   purchases.PaymentUnknown,
		ExpenseCategory: purchases.ExpenseOperasional,
		AffectStock:     &affectFalse,
		Notes:           "Nota listrik & air",
	})
	if err != nil {
		t.Fatalf("CreatePurchase 0-item UNKNOWN: %v", err)
	}
	if created.PaymentStatus != purchases.PaymentUnknown || created.Status != purchases.StatusNeedsSupplier || created.AffectStock {
		t.Fatalf("unexpected created purchase: %+v", created)
	}
	purchaseID := mustUUID(t, created.ID)

	// 2. Cross-tenant upload must fail BEFORE store.Put (no orphaned file in mediaDir)
	if _, err := svc.AddPurchasePhoto(ctx, tenantB, purchaseID, actorB, "x.webp", "image/webp", minimalWebP, purchases.AddPurchasePhotoInput{}); !errors.Is(err, purchases.ErrPurchaseNotFound) {
		t.Fatalf("expected ErrPurchaseNotFound for cross-tenant upload, got: %v", err)
	}
	entries, _ := os.ReadDir(mediaDir)
	if len(entries) != 0 {
		t.Fatalf("expected 0 files in mediaDir after rejected cross-tenant upload, got %d", len(entries))
	}

	// 3. Multi-foto append + page_order + receipt_photo_url sync
	p1, err := svc.AddPurchasePhoto(ctx, tenantA, purchaseID, actorA, "nota1.webp", "image/webp", minimalWebP, purchases.AddPurchasePhotoInput{
		DocType: purchases.DocTypeFaktur,
		Note:    "halaman depan token listrik",
	})
	if err != nil {
		t.Fatalf("AddPurchasePhoto 1: %v", err)
	}
	p2, err := svc.AddPurchasePhoto(ctx, tenantA, purchaseID, actorA, "nota2.webp", "image/webp", minimalWebP, purchases.AddPurchasePhotoInput{
		DocType: purchases.DocTypeFaktur,
		Note:    "halaman belakang token listrik",
	})
	if err != nil {
		t.Fatalf("AddPurchasePhoto 2: %v", err)
	}
	if p1.PageOrder != 1 || p2.PageOrder != 2 {
		t.Fatalf("unexpected page orders: %d, %d", p1.PageOrder, p2.PageOrder)
	}

	got, err := svc.GetPurchase(ctx, tenantA, purchaseID)
	if err != nil {
		t.Fatalf("GetPurchase: %v", err)
	}
	if len(got.Photos) != 2 || got.ReceiptPhotoURL != p1.PhotoURL {
		t.Fatalf("expected 2 photos and ReceiptPhotoURL=%s, got %d photos, url=%s", p1.PhotoURL, len(got.Photos), got.ReceiptPhotoURL)
	}

	// 4. PATCH partial (rotation_deg only) must not wipe note/doc_type; invalid rotation rejected
	rot90 := 90
	updatedP1, err := svc.UpdatePurchasePhoto(ctx, tenantA, purchaseID, mustUUID(t, p1.ID), purchases.UpdatePurchasePhotoInput{
		RotationDeg: &rot90,
	})
	if err != nil {
		t.Fatalf("UpdatePurchasePhoto partial: %v", err)
	}
	if updatedP1.RotationDeg != 90 || updatedP1.Note != "halaman depan token listrik" || updatedP1.DocType != purchases.DocTypeFaktur {
		t.Fatalf("partial PATCH clobbered fields: %+v", updatedP1)
	}
	rot45 := 45
	if _, err := svc.UpdatePurchasePhoto(ctx, tenantA, purchaseID, mustUUID(t, p1.ID), purchases.UpdatePurchasePhotoInput{
		RotationDeg: &rot45,
	}); !errors.Is(err, purchases.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for rotation 45, got: %v", err)
	}

	// 5. Filter q & doc_type must not duplicate rows when 2 photos match
	filtered, err := svc.ListPurchases(ctx, tenantA, purchases.ListPurchasesFilter{
		Q:               "token listrik",
		DocType:         purchases.DocTypeFaktur,
		ExpenseCategory: purchases.ExpenseOperasional,
		PaymentStatus:   purchases.PaymentUnknown,
		DateFrom:        "2026-12-01",
		DateTo:          "2026-12-31",
	})
	if err != nil {
		t.Fatalf("ListPurchases filtered: %v", err)
	}
	if len(filtered) != 1 || len(filtered[0].Photos) != 2 {
		t.Fatalf("expected 1 deduplicated purchase with 2 photos, got %d purchases", len(filtered))
	}

	// 6. Split photo 2 into a new NEEDS_SUPPLIER purchase
	splitRes, err := svc.SplitPurchasePhoto(ctx, tenantA, purchaseID, mustUUID(t, p2.ID), actorA)
	if err != nil {
		t.Fatalf("SplitPurchasePhoto: %v", err)
	}
	if len(splitRes.SourcePurchase.Photos) != 1 || len(splitRes.NewPurchase.Photos) != 1 {
		t.Fatalf("unexpected photo counts after split: src=%d new=%d", len(splitRes.SourcePurchase.Photos), len(splitRes.NewPurchase.Photos))
	}
	if splitRes.NewPurchase.Status != purchases.StatusNeedsSupplier || splitRes.NewPurchase.PaymentStatus != purchases.PaymentUnknown || splitRes.NewPurchase.AffectStock {
		t.Fatalf("unexpected new purchase after split: %+v", splitRes.NewPurchase)
	}

	// 7. Split on 1-photo purchase must be rejected with ErrInvalidInput
	if _, err := svc.SplitPurchasePhoto(ctx, tenantA, purchaseID, mustUUID(t, p1.ID), actorA); !errors.Is(err, purchases.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput when splitting 1-photo purchase, got: %v", err)
	}

	// 8. Delete remaining photo on source purchase -> receipt_photo_url becomes ""
	if err := svc.DeletePurchasePhoto(ctx, tenantA, purchaseID, mustUUID(t, p1.ID)); err != nil {
		t.Fatalf("DeletePurchasePhoto: %v", err)
	}
	afterDel, err := svc.GetPurchase(ctx, tenantA, purchaseID)
	if err != nil {
		t.Fatalf("GetPurchase after delete: %v", err)
	}
	if afterDel.ReceiptPhotoURL != "" || len(afterDel.Photos) != 0 {
		t.Fatalf("expected empty ReceiptPhotoURL and 0 photos after delete, got %+v", afterDel)
	}
	_ = filepath.Clean(mediaDir)
}

func mustUUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	var u pgtype.UUID
	if err := u.Scan(s); err != nil {
		t.Fatalf("invalid UUID %q: %v", s, err)
	}
	return u
}

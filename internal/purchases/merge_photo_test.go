package purchases_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/purchases"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestMergeCandidatesAndPhotoMove(t *testing.T) {
	pool, authSvc, _, svc, _, _ := openPurchasesTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	ownerA, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Merge A",
		FullName:  "Owner Merge A",
		Email:     fmt.Sprintf("merge-a-%d@serambi.test", suffix),
		Password:  "secret1234",
	})
	if err != nil {
		t.Fatalf("register A: %v", err)
	}
	ownerB, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Merge B",
		FullName:  "Owner Merge B",
		Email:     fmt.Sprintf("merge-b-%d@serambi.test", suffix),
		Password:  "secret1234",
	})
	if err != nil {
		t.Fatalf("register B: %v", err)
	}
	tenantA, actorA := ownerA.Principal.TenantID, ownerA.Principal.UserID
	tenantB := ownerB.Principal.TenantID

	supA, err := svc.CreateSupplier(ctx, tenantA, purchases.CreateSupplierInput{Name: "Golden Tribuana Food"})
	if err != nil {
		t.Fatalf("create supplier: %v", err)
	}

	insertPurchase := func(inv, status, docType, photoURL string, total int64, dateStr string, supID, parentID string, extJSON, flagsJSON string) pgtype.UUID {
		t.Helper()
		var id pgtype.UUID
		var supArg any
		if supID != "" {
			supArg = supID
		}
		var parentArg any
		if parentID != "" {
			parentArg = parentID
		}
		if err := pool.QueryRow(ctx, `
			INSERT INTO purchases (tenant_id, supplier_id, parent_purchase_id, invoice_no, purchase_date, status, total_amount, receipt_photo_url, created_by)
			VALUES ($1, $2, $3, $4, $5::date, $6, $7, $8, $9)
			RETURNING id
		`, tenantA, supArg, parentArg, inv, dateStr, status, total, photoURL, actorA).Scan(&id); err != nil {
			t.Fatalf("insert purchase %s: %v", inv, err)
		}
		if photoURL != "" {
			if _, err := pool.Exec(ctx, `
				INSERT INTO purchase_photos (tenant_id, purchase_id, photo_key, photo_url, page_order, doc_type)
				VALUES ($1, $2, $3, $4, 1, $5)
			`, tenantA, id, photoURL, photoURL, docType); err != nil {
				t.Fatalf("insert photo %s: %v", inv, err)
			}
		}
		if extJSON != "" || flagsJSON != "" {
			if extJSON == "" {
				extJSON = `{}`
			}
			if flagsJSON == "" {
				flagsJSON = `[]`
			}
			if _, err := pool.Exec(ctx, `
				INSERT INTO purchase_extractions (tenant_id, purchase_id, status, extracted_json, hard_flags)
				VALUES ($1, $2, 'READY_REVIEW', $3::jsonb, $4::jsonb)
			`, tenantA, id, extJSON, flagsJSON); err != nil {
				t.Fatalf("insert extraction %s: %v", inv, err)
			}
		}
		return id
	}

	// 1. Golden Tribuana Food: SJ-26.09.330 -> GTF-26.09.330 (code overlap + supplier + item name)
	gtfID := insertPurchase(
		"GTF-26.09.330", "DRAFT", "FAKTUR", "/media/gtf.webp", 690000, "2026-09-28", supA.ID, "",
		`{"items":[{"raw_name":"Frybest Frying Fat 15 Kg"}]}`, `[]`,
	)
	sjID := insertPurchase(
		"SJ-26.09.330", "DRAFT", "SURAT_JALAN", "/media/sj.webp", 0, "2026-12-28", supA.ID, "",
		`{"items":[{"raw_name":"Frybest Frying Fat 15 Kg"}]}`, `["dokumen_non_standar:SURAT_JALAN"]`,
	)

	// 2. DO-101/11/28 -> INV-101/11/26 (adjacent slash pair "101/11")
	inv101ID := insertPurchase(
		"INV-101/11/26", "COMPLETED", "FAKTUR", "/media/inv101.webp", 690000, "2026-12-24", supA.ID, "",
		`{"items":[{"raw_name":"Gula Halus"}]}`, `[]`,
	)
	do101ID := insertPurchase(
		"DO-101/11/28", "DRAFT", "AUTO", "/media/do101.webp", 0, "2026-11-11", supA.ID, "",
		`{"items":[{"raw_name":"Gula Halus"}]}`, `["dokumen_non_standar:SURAT_JALAN"]`,
	)

	// 3. 0-item tail (LANJUTAN) -> Rp 0 invoice with items from same session
	kantjaMainID := insertPurchase(
		"SI.2026.11.02449", "DRAFT", "AUTO", "/media/kantja1.webp", 0, "2026-11-30", "", "",
		`{"items":[{"raw_name":"Barang A"}]}`, `["grand_total_kosong"]`,
	)
	kantjaTailID := insertPurchase(
		"", "NEEDS_SUPPLIER", "AUTO", "/media/kantja2.webp", 4507500, "2026-12-23", "", kantjaMainID.String(),
		`{"items":[]}`, `["item_kosong"]`,
	)

	t.Run("rejects false positives: attached SJ on invoice, MM/YY token, 0-photo ghost & normalizes /media/ thumbnail", func(t *testing.T) {
		supB, err := svc.CreateSupplier(ctx, tenantA, purchases.CreateSupplierInput{Name: "BJ PLASTIK"})
		if err != nil {
			t.Fatalf("create supplier B: %v", err)
		}
		// Invoice with AUTO + attached SURAT_JALAN photo MUST NOT be treated as non-standalone!
		mixedID := insertPurchase(
			"INV-101/11/26", "DRAFT", "AUTO", "/media/mix1.webp", 690000, "2026-11-11", supA.ID, "",
			`{"items":[{"raw_name":"Frybest Frying Fat 15 Kg"}]}`, `[]`,
		)
		if _, err := pool.Exec(ctx, `
			INSERT INTO purchase_photos (tenant_id, purchase_id, photo_key, photo_url, page_order, doc_type)
			VALUES ($1, $2, '/media/mix2.webp', '/media/mix2.webp', 2, 'SURAT_JALAN')
		`, tenantA, mixedID); err != nil {
			t.Fatalf("insert attached SJ photo: %v", err)
		}
		mixedRes, err := svc.ListMergeCandidates(ctx, tenantA, mixedID, "")
		if err != nil {
			t.Fatalf("list candidates for mixed invoice: %v", err)
		}
		if mixedRes.IsNonStandalone {
			t.Fatalf("expected invoice with attached SURAT_JALAN to remain standalone, got %+v", mixedRes)
		}

		// BJ PLASTIK invoice sharing only "11/26" MUST NOT match DO-101/11/28 (Golden Tribuana Food).
		bjID := insertPurchase(
			"0024/PJ/11/26", "DRAFT", "FAKTUR", "/media/bj.webp", 720000, "2026-11-02", supB.ID, "",
			`{"items":[{"raw_name":"Plastik"}]}`, `[]`,
		)
		// 0-photo ghost row with same supplier & date MUST NOT be suggested automatically.
		ghostID := insertPurchase(
			"", "DRAFT", "AUTO", "", 0, "2026-12-28", supA.ID, "",
			`{}`, `[]`,
		)
		// Relative receipt_photo_url without /media/ prefix MUST still normalize to /media/...
		var noPrefixID pgtype.UUID
		if err := pool.QueryRow(ctx, `
			INSERT INTO purchases (tenant_id, supplier_id, invoice_no, purchase_date, status, total_amount, receipt_photo_url, created_by)
			VALUES ($1, $2, 'GTF-26.09.330-NP', '2026-09-28', 'DRAFT', 690000, 'tenants/demo/noprefix.webp', $3)
			RETURNING id
		`, tenantA, supA.ID, actorA).Scan(&noPrefixID); err != nil {
			t.Fatalf("insert no-prefix purchase: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO purchase_photos (tenant_id, purchase_id, photo_key, photo_url, page_order, doc_type)
			VALUES ($1, $2, 'tenants/demo/noprefix.webp', '/media/tenants/demo/noprefix.webp', 1, 'FAKTUR')
		`, tenantA, noPrefixID); err != nil {
			t.Fatalf("insert no-prefix photo: %v", err)
		}

		resDO, err := svc.ListMergeCandidates(ctx, tenantA, do101ID, "")
		if err != nil {
			t.Fatalf("list candidates for DO-101: %v", err)
		}
		for _, c := range resDO.Candidates {
			if c.ID == bjID.String() {
				t.Fatalf("MM/YY token 11/26 must NOT match BJ PLASTIK: %+v", c)
			}
			if c.ID == ghostID.String() {
				t.Fatalf("0-photo ghost row must NOT be suggested: %+v", c)
			}
			if c.PhotoURL != "" && c.PhotoURL[0] != '/' {
				t.Fatalf("expected normalized /media/ URL, got %q", c.PhotoURL)
			}
		}
	})

	t.Run("suggests matching candidates with human-readable reasons", func(t *testing.T) {
		res, err := svc.ListMergeCandidates(ctx, tenantA, sjID, "")
		if err != nil {
			t.Fatalf("list merge candidates for SJ: %v", err)
		}
		if !res.IsNonStandalone || res.DocKind != purchases.DocTypeSuratJalan {
			t.Fatalf("expected SURAT_JALAN non-standalone, got %+v", res)
		}
		if len(res.Candidates) == 0 || res.Candidates[0].ID != gtfID.String() {
			t.Fatalf("expected top candidate GTF-26.09.330 (%s), got %+v", gtfID.String(), res.Candidates)
		}
		if res.Candidates[0].DocTypeToSet != purchases.DocTypeSuratJalan {
			t.Fatalf("expected DocTypeToSet SURAT_JALAN, got %s", res.Candidates[0].DocTypeToSet)
		}
		if len(res.Candidates[0].Reasons) < 2 {
			t.Fatalf("expected multiple reasons, got %+v", res.Candidates[0].Reasons)
		}

		resDO, err := svc.ListMergeCandidates(ctx, tenantA, do101ID, "")
		if err != nil {
			t.Fatalf("list merge candidates for DO: %v", err)
		}
		if len(resDO.Candidates) == 0 || resDO.Candidates[0].ID != inv101ID.String() {
			t.Fatalf("expected top candidate INV-101/11/26 (%s), got %+v", inv101ID.String(), resDO.Candidates)
		}

		resTail, err := svc.ListMergeCandidates(ctx, tenantA, kantjaTailID, "")
		if err != nil {
			t.Fatalf("list merge candidates for tail: %v", err)
		}
		if !resTail.IsNonStandalone || resTail.DocKind != purchases.DocTypeLanjutan {
			t.Fatalf("expected LANJUTAN non-standalone, got %+v", resTail)
		}
		if len(resTail.Candidates) == 0 || resTail.Candidates[0].ID != kantjaMainID.String() {
			t.Fatalf("expected top candidate SI.2026.11.02449 (%s), got %+v", kantjaMainID.String(), resTail.Candidates)
		}
	})

	t.Run("rejects cross-tenant, completed source, and LANJUTAN into completed target", func(t *testing.T) {
		if _, err := svc.MergePurchasePhotosInto(ctx, tenantB, sjID, purchases.MergePhotoInput{
			TargetPurchaseID: gtfID.String(),
			DocType:          purchases.DocTypeSuratJalan,
		}); !errors.Is(err, purchases.ErrPurchaseNotFound) {
			t.Fatalf("expected ErrPurchaseNotFound cross-tenant, got %v", err)
		}

		if _, err := svc.MergePurchasePhotosInto(ctx, tenantA, inv101ID, purchases.MergePhotoInput{
			TargetPurchaseID: gtfID.String(),
			DocType:          purchases.DocTypeSuratJalan,
		}); !errors.Is(err, purchases.ErrPurchaseAlreadyCommitted) {
			t.Fatalf("expected ErrPurchaseAlreadyCommitted for completed source, got %v", err)
		}

		if _, err := svc.MergePurchasePhotosInto(ctx, tenantA, kantjaTailID, purchases.MergePhotoInput{
			TargetPurchaseID: inv101ID.String(),
			DocType:          purchases.DocTypeLanjutan,
		}); !errors.Is(err, purchases.ErrPurchaseAlreadyCommitted) {
			t.Fatalf("expected ErrPurchaseAlreadyCommitted for LANJUTAN into completed target, got %v", err)
		}
	})

	t.Run("moves SURAT_JALAN photo into DRAFT and COMPLETED targets and deletes source draft", func(t *testing.T) {
		res, err := svc.MergePurchasePhotosInto(ctx, tenantA, sjID, purchases.MergePhotoInput{
			TargetPurchaseID: gtfID.String(),
			DocType:          purchases.DocTypeSuratJalan,
		})
		if err != nil {
			t.Fatalf("merge SJ into GTF: %v", err)
		}
		if res.MovedPhotoCount != 1 || res.ShouldReextract {
			t.Fatalf("unexpected merge result: %+v", res)
		}

		// Target now has 2 photos (page 1 FAKTUR, page 2 SURAT_JALAN)
		var cnt int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM purchase_photos WHERE purchase_id = $1`, gtfID).Scan(&cnt); err != nil || cnt != 2 {
			t.Fatalf("expected 2 photos on target, got %d (err=%v)", cnt, err)
		}
		// Source deleted
		if _, err := db.ParseUUID(sjID.String()); err == nil {
			var srcCnt int
			if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM purchases WHERE id = $1`, sjID).Scan(&srcCnt); err != nil || srcCnt != 0 {
				t.Fatalf("expected source purchase deleted, got %d (err=%v)", srcCnt, err)
			}
		}

		// COMPLETED target accepts SURAT_JALAN archive attachment without re-extract
		resArchive, err := svc.MergePurchasePhotosInto(ctx, tenantA, do101ID, purchases.MergePhotoInput{
			TargetPurchaseID: inv101ID.String(),
			DocType:          purchases.DocTypeSuratJalan,
		})
		if err != nil {
			t.Fatalf("merge DO archive into COMPLETED invoice: %v", err)
		}
		if resArchive.ShouldReextract || resArchive.MovedPhotoCount != 1 {
			t.Fatalf("unexpected archive merge result: %+v", resArchive)
		}
	})

	t.Run("moves LANJUTAN tail photo into Rp 0 draft and requests re-extract", func(t *testing.T) {
		res, err := svc.MergePurchasePhotosInto(ctx, tenantA, kantjaTailID, purchases.MergePhotoInput{
			TargetPurchaseID: kantjaMainID.String(),
			DocType:          purchases.DocTypeLanjutan,
		})
		if err != nil {
			t.Fatalf("merge tail into main: %v", err)
		}
		if !res.ShouldReextract || res.MovedPhotoCount != 1 {
			t.Fatalf("expected ShouldReextract=true for LANJUTAN, got %+v", res)
		}
	})
}

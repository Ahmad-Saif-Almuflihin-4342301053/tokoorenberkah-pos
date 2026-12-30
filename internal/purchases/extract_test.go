package purchases

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/storage"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestDahonoClient_SuccessFallbackAndHints(t *testing.T) {
	var calls atomic.Int32
	var sawNoteHint atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		rawBody, _ := json.Marshal(body)
		if strings.Contains(string(rawBody), "catatan-khusus-halaman-2") && strings.Contains(string(rawBody), "catatan-pembelian-utama") {
			sawNoteHint.Store(true)
		}
		if n == 1 {
			// Primary hits finish_reason=length -> trigger fallback.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"finish_reason": "length",
					"message":       map[string]any{"content": `{"doc_type":"NOTA_BELI"`},
				}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"finish_reason": "stop",
				"message": map[string]any{
					"content": "```json\n{\"doc_type\":\"NOTA_BELI\",\"supplier_name\":\"TB Sukses\",\"tax_mode\":\"NONE\",\"grand_total\":50000,\"items\":[{\"raw_name\":\"Paku 5cm\",\"qty\":2,\"unit\":\"kg\",\"unit_price\":25000,\"line_subtotal\":50000}]}\n```",
				},
			}},
			"usage": map[string]any{"prompt_tokens": 120, "completion_tokens": 45},
		})
	}))
	defer srv.Close()

	client, err := NewDahonoClient(DahonoClientConfig{
		APIURL:        srv.URL,
		APIKey:        "secret-test-key",
		PrimaryModel:  "dahono/mimo-v2.6-pro",
		FallbackModel: "dahono/kimi-k2.8",
		Timeout:       5 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewDahonoClient: %v", err)
	}

	res, err := client.Extract(context.Background(), ExtractRequest{
		PurchaseNotes: "catatan-pembelian-utama",
		Photos: []ExtractPhotoInput{
			{PageOrder: 1, DocType: "FAKTUR", ContentType: "image/jpeg", Data: []byte("img1")},
			{PageOrder: 2, DocType: "LANJUTAN", Note: "catatan-khusus-halaman-2", ContentType: "image/jpeg", Data: []byte("img2")},
		},
	})
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if res.AttemptCount != 2 || res.ModelUsed != "dahono/kimi-k2.8" {
		t.Fatalf("expected fallback model with 2 attempts, got model=%s attempts=%d", res.ModelUsed, res.AttemptCount)
	}
	if !sawNoteHint.Load() {
		t.Fatalf("expected purchase notes and photo note hints in vision payload")
	}
	if res.Receipt.SupplierName != "TB Sukses" || len(res.Receipt.Items) != 1 {
		t.Fatalf("unexpected parsed receipt: %+v", res.Receipt)
	}
}

func TestDahonoClient_InvalidURLScheme(t *testing.T) {
	if _, err := NewDahonoClient(DahonoClientConfig{
		APIURL:       "file:///etc/passwd",
		APIKey:       "k",
		PrimaryModel: "m",
	}); err == nil {
		t.Fatalf("expected error for non-http(s) URL scheme")
	}
}

type fakeExtractClient struct {
	calls atomic.Int32
	res   ExtractResponse
	err   error
}

func (f *fakeExtractClient) Extract(_ context.Context, _ ExtractRequest) (ExtractResponse, error) {
	f.calls.Add(1)
	return f.res, f.err
}

func TestPurchaseExtraction_IntegrationPG(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping Postgres integration test")
	}
	ctx := context.Background()
	pool, err := db.NewPool(ctx, dsn)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer pool.Close()

	store, err := storage.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	svc := NewService(pool, store)

	// Create two isolated tenants to test strict tenant isolation.
	var tenantA, tenantB, userA, prodID, purchaseID, purchaseNoPhotoID pgtype.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO tenants (slug, store_name, owner_email, trial_ends_at) VALUES ('tenant-extract-a-' || substr(gen_random_uuid()::text,1,8), 'Tenant Extract A', 'a@test.local', NOW() + INTERVAL '14 days') RETURNING id`).Scan(&tenantA); err != nil {
		t.Fatalf("insert tenant A: %v", err)
	}
	defer pool.Exec(ctx, `DELETE FROM tenants WHERE id = $1`, tenantA)

	if err := pool.QueryRow(ctx, `INSERT INTO tenants (slug, store_name, owner_email, trial_ends_at) VALUES ('tenant-extract-b-' || substr(gen_random_uuid()::text,1,8), 'Tenant Extract B', 'b@test.local', NOW() + INTERVAL '14 days') RETURNING id`).Scan(&tenantB); err != nil {
		t.Fatalf("insert tenant B: %v", err)
	}
	defer pool.Exec(ctx, `DELETE FROM tenants WHERE id = $1`, tenantB)

	if err := pool.QueryRow(ctx, `INSERT INTO users (tenant_id, full_name, email, password_hash, role) VALUES ($1, 'Owner A', 'owner-extract-' || substr(gen_random_uuid()::text,1,8) || '@test.local', 'x', 'OWNER') RETURNING id`, tenantA).Scan(&userA); err != nil {
		t.Fatalf("insert user A: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO products (tenant_id, sku, name, base_unit, cost_price, current_stock, is_active) VALUES ($1, 'SKU-EXT-1', 'Semen Tiga Roda 50kg', 'zak', 60000, 10, true) RETURNING id`, tenantA).Scan(&prodID); err != nil {
		t.Fatalf("insert product: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO purchases (tenant_id, invoice_no, status, payment_status, created_by) VALUES ($1, 'INV-EXT-1', 'DRAFT', 'UNPAID', $2) RETURNING id`, tenantA, userA).Scan(&purchaseID); err != nil {
		t.Fatalf("insert purchase: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO purchases (tenant_id, invoice_no, status, payment_status, created_by) VALUES ($1, 'INV-EXT-NOPHOTO', 'DRAFT', 'UNPAID', $2) RETURNING id`, tenantA, userA).Scan(&purchaseNoPhotoID); err != nil {
		t.Fatalf("insert purchase no photo: %v", err)
	}

	fake := &fakeExtractClient{
		res: ExtractResponse{
			RawResponse:   `{"doc_type":"NOTA_BELI","grand_total":600000}`,
			ModelUsed:     "dahono/mimo-v2.6-pro",
			PromptVersion: ExtractPromptVersion,
			FinishReason:  "stop",
			AttemptCount:  1,
			Receipt: ExtractedReceipt{
				DocType:      "NOTA_BELI",
				SupplierName: "TB Utama",
				TaxMode:      "NONE",
				GrandTotal:   600000.0,
				Items: []ExtractedLineItem{
					{RawName: "Semen Tiga Roda 50 kg", Qty: 10, Unit: "zak", UnitPrice: 60000.0, LineSubtotal: 600000.0},
				},
			},
		},
	}
	svc.SetExtractor(NewExtractorRuntime(ctx, fake, true))

	// 1. Reject 0-photo purchase.
	if _, err := svc.TriggerPurchaseExtraction(ctx, tenantA, purchaseNoPhotoID, userA); !errors.Is(err, ErrNoPurchasePhotos) {
		t.Fatalf("expected ErrNoPurchasePhotos, got %v", err)
	}
	// 2. Reject cross-tenant trigger with 0 API calls.
	if _, err := svc.TriggerPurchaseExtraction(ctx, tenantB, purchaseID, userA); !errors.Is(err, ErrPurchaseNotFound) {
		t.Fatalf("expected ErrPurchaseNotFound for cross-tenant, got %v", err)
	}
	if fake.calls.Load() != 0 {
		t.Fatalf("expected 0 API calls on rejected triggers, got %d", fake.calls.Load())
	}

	// 3. Upload valid JPEG photo and trigger extraction.
	minJPEG := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xFF, 0xD9}
	if _, err := svc.AddPurchasePhoto(ctx, tenantA, purchaseID, userA, "nota.jpg", "image/jpeg", minJPEG, AddPurchasePhotoInput{DocType: "FAKTUR"}); err != nil {
		t.Fatalf("AddPurchasePhoto: %v", err)
	}

	// Empty list before trigger should return non-nil slice ([] in JSON).
	beforeList, err := svc.ListPurchaseExtractions(ctx, tenantA, purchaseID)
	if err != nil || beforeList == nil || len(beforeList) != 0 {
		t.Fatalf("expected empty non-nil list, got %v err=%v", beforeList, err)
	}

	queued, err := svc.TriggerPurchaseExtraction(ctx, tenantA, purchaseID, userA)
	if err != nil {
		t.Fatalf("TriggerPurchaseExtraction: %v", err)
	}
	if queued.Status != "QUEUED" {
		t.Fatalf("expected QUEUED, got %s", queued.Status)
	}

	deadline := time.Now().Add(5 * time.Second)
	var latest PurchaseExtractionDTO
	for {
		latest, err = svc.GetLatestPurchaseExtraction(ctx, tenantA, purchaseID, true)
		if err != nil {
			t.Fatalf("GetLatestPurchaseExtraction: %v", err)
		}
		if latest.Status != "QUEUED" && latest.Status != "PROCESSING" {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	svc.WaitExtractions(waitCtx)
	if latest.Status != "READY_REVIEW" {
		t.Fatalf("expected READY_REVIEW, got %s (err=%s)", latest.Status, latest.ErrorMessage)
	}
	if latest.RawResponse == "" {
		t.Fatalf("expected raw_response in latest endpoint")
	}

	hist, err := svc.ListPurchaseExtractions(ctx, tenantA, purchaseID)
	if err != nil || len(hist) != 1 {
		t.Fatalf("expected 1 history item, got %d err=%v", len(hist), err)
	}
	if hist[0].RawResponse != "" {
		t.Fatalf("expected raw_response omitted from list endpoint")
	}

	// Verify products & product_batches are completely untouched (draft-only).
	var stock float64
	if err := pool.QueryRow(ctx, `SELECT current_stock FROM products WHERE id = $1`, prodID).Scan(&stock); err != nil {
		t.Fatalf("check product stock: %v", err)
	}
	if stock != 10 {
		t.Fatalf("expected product stock unchanged (10), got %v", stock)
	}
	var batchCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM product_batches WHERE tenant_id = $1`, tenantA).Scan(&batchCount); err != nil {
		t.Fatalf("check product_batches: %v", err)
	}
	if batchCount != 0 {
		t.Fatalf("expected 0 product_batches created, got %d", batchCount)
	}
}

func TestDahonoClient_ArrayContentAndRetryAfter(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{
				"finish_reason": "stop",
				"message": map[string]any{
					"content": []map[string]any{
						{"type": "text", "text": `{"doc_type":"NOTA_BELI","supplier":"PT Bukit Inti","invoice_no":"INV-99","date":"2026-12-20","tax_mode":"NONE","grand_total":12500,"needs_review_reasons":["cek"],"items":[{"raw_name":"OPP 18x30","qty":1.250,"unit":"pak","unit_price":10000,"line_subtotal":12500}]}`},
					},
				},
			}},
		})
	}))
	defer srv.Close()

	client, err := NewDahonoClient(DahonoClientConfig{
		APIURL:         srv.URL,
		APIKey:         "k",
		PrimaryModel:   "dahono/mimo-v2.6-pro",
		RetryBaseDelay: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewDahonoClient: %v", err)
	}
	res, err := client.Extract(context.Background(), ExtractRequest{
		Photos: []ExtractPhotoInput{{PageOrder: 1, DocType: "FAKTUR", ContentType: "image/jpeg", Data: []byte("x")}},
	})
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if res.Receipt.SupplierName != "PT Bukit Inti" || res.Receipt.InvoiceNumber != "INV-99" {
		t.Fatalf("expected nota-eval alias fields decoded, got %+v", res.Receipt)
	}
	qty, ok := ParseAmount(res.Receipt.Items[0].Qty)
	if !ok || qty != 1.25 {
		t.Fatalf("expected qty 1.25 (no 1000x inflation), got %v ok=%v", qty, ok)
	}
}

func TestNormalizePhotoForVision_Rotates90And270(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	for _, deg := range []int{90, 270} {
		outBytes, ct := normalizePhotoForVision(buf.Bytes(), "image/jpeg", deg)
		if ct != "image/jpeg" {
			t.Fatalf("deg=%d expected image/jpeg, got %s", deg, ct)
		}
		decoded, _, err := image.Decode(bytes.NewReader(outBytes))
		if err != nil {
			t.Fatalf("deg=%d decode rotated: %v", deg, err)
		}
		if decoded.Bounds().Dx() != 40 || decoded.Bounds().Dy() != 80 {
			t.Fatalf("deg=%d expected swapped 40x80, got %dx%d", deg, decoded.Bounds().Dx(), decoded.Bounds().Dy())
		}
	}
}

func TestStitchExtractedPages_20PagesAndNotaKembar(t *testing.T) {
	// 10 chunks = 20 pages of same invoice, with running subtotal line & boundary overlap
	chunks := make([]PageExtractionChunk, 0, 10)
	for i := 0; i < 10; i++ {
		chunks = append(chunks, PageExtractionChunk{
			StartPage: i*2 + 1,
			EndPage:   i*2 + 2,
			ModelUsed: "dahono/mimo-v2.6-pro",
			Receipt: ExtractedReceipt{
				DocType:       "NOTA_BELI",
				SupplierName:  "PT Bukit Inti",
				InvoiceNumber: "INV-20P",
				GrandTotal:    100000.0,
				Items: []ExtractedLineItem{
					{RawName: "Subtotal Halaman", LineSubtotal: 50000.0},
					{RawName: "Item " + string(rune('A'+i)), Qty: 1, UnitPrice: 10000.0, LineSubtotal: 10000.0},
				},
			},
		})
	}
	stitched, docs, _ := stitchExtractedPages(chunks)
	if len(docs) != 1 || len(stitched.Items) != 10 {
		t.Fatalf("expected 1 doc & 10 items (subtotals dropped), got docs=%d items=%d", len(docs), len(stitched.Items))
	}

	// Nota kembar: 2 distinct invoices in same session
	twinChunks := []PageExtractionChunk{
		{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{DocType: "NOTA_BELI", SupplierName: "PT Pabrik", InvoiceNumber: "PAB-1", Items: []ExtractedLineItem{{RawName: "A", Qty: 1, LineSubtotal: 100000.0}}}},
		{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{DocType: "NOTA_BELI", SupplierName: "Sales Budi", InvoiceNumber: "SLS-1", Items: []ExtractedLineItem{{RawName: "A", Qty: 1, LineSubtotal: 105000.0}}}},
	}
	twin, twinDocs, _ := stitchExtractedPages(twinChunks)
	if !twin.MultiReceiptDetected || len(twinDocs) != 2 {
		t.Fatalf("expected multi_receipt_detected=true & 2 docs, got multi=%v docs=%d", twin.MultiReceiptDetected, len(twinDocs))
	}
}

func TestTruncateUTF8_NeverSplitsMultiByteRune(t *testing.T) {
	s := "Nota 💰 Rp 50.000 — terima kasih"
	for maxB := 1; maxB <= len(s); maxB++ {
		got := truncateUTF8(s, maxB)
		if !utf8.ValidString(got) {
			t.Fatalf("truncateUTF8(%d) produced invalid UTF-8: %q", maxB, got)
		}
		if len(got) > maxB {
			t.Fatalf("truncateUTF8(%d) exceeded maxBytes: len=%d", maxB, len(got))
		}
	}
}

func TestIssue172_ZeroItemTailWithSupplierAndSignatureDateMerges(t *testing.T) {
	chunks := []PageExtractionChunk{
		{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
			DocType:       "NOTA_BELI",
			SupplierName:  "CV. Kantja Nusantara",
			InvoiceNumber: "SI.2026.11.02449",
			PurchaseDate:  "2026-11-30",
			Items:         []ExtractedLineItem{{RawName: "CUP VICTORY", Qty: 1, LineSubtotal: 4507500.0}},
		}},
		{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
			DocType:       "NOTA_BELI",
			SupplierName:  "CV Kantja Nusantara",
			InvoiceNumber: "SI.2026.11.02449",
			PurchaseDate:  "2026-12-23",
			GrandTotal:    4507500.0,
		}},
	}
	primary, docs, _ := stitchExtractedPages(chunks)
	if len(docs) != 1 {
		t.Fatalf("expected tail page with matching supplier and stamp date to merge, got %d docs", len(docs))
	}
	gt, ok := ParseAmount(primary.GrandTotal)
	if !ok || gt != 4507500 {
		t.Fatalf("expected merged grand_total 4507500, got %v", primary.GrandTotal)
	}
}


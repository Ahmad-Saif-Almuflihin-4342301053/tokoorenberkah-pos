package purchases

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestB1_StitchExtractedPagesPreservesPageNumbers(t *testing.T) {
	t.Run("single photo with two side-by-side receipts keeps page [1] on both", func(t *testing.T) {
		ch := PageExtractionChunk{
			StartPage: 1,
			EndPage:   1,
			Receipt: ExtractedReceipt{
				Documents: []ExtractedReceipt{
					{
						InvoiceNumber: "S1-A",
						SupplierName:  "Toko A",
						Items:         []ExtractedLineItem{{RawName: "Gula", Qty: json.RawMessage(`1`), LineSubtotal: json.RawMessage(`15000`)}},
					},
					{
						InvoiceNumber: "S1-B",
						SupplierName:  "Toko B",
						Items:         []ExtractedLineItem{{RawName: "Tepung", Qty: json.RawMessage(`2`), LineSubtotal: json.RawMessage(`24000`)}},
					},
				},
			},
		}
		primary, docs, _ := stitchExtractedPages([]PageExtractionChunk{ch})
		if len(docs) != 2 {
			t.Fatalf("expected 2 docs, got %d", len(docs))
		}
		want := []int{1}
		if !reflect.DeepEqual(docs[0].PageNumbers, want) || !reflect.DeepEqual(docs[1].PageNumbers, want) {
			t.Fatalf("unexpected page_numbers: doc0=%v doc1=%v", docs[0].PageNumbers, docs[1].PageNumbers)
		}
		if !reflect.DeepEqual(primary.PageNumbers, want) {
			t.Fatalf("unexpected primary page_numbers: %v", primary.PageNumbers)
		}
	})

	t.Run("multi-chunk merges page_numbers for continued doc and isolates next doc", func(t *testing.T) {
		chunks := []PageExtractionChunk{
			{
				StartPage: 1,
				EndPage:   1,
				Receipt: ExtractedReceipt{
					InvoiceNumber: "INV-001",
					SupplierName:  "PT Maju",
					Items:         []ExtractedLineItem{{RawName: "Item 1", Qty: json.RawMessage(`1`), LineSubtotal: json.RawMessage(`10000`)}},
				},
			},
			{
				StartPage: 2,
				EndPage:   2,
				Receipt: ExtractedReceipt{
					InvoiceNumber: "INV-001",
					SupplierName:  "PT Maju",
					Items:         []ExtractedLineItem{{RawName: "Item 2", Qty: json.RawMessage(`2`), LineSubtotal: json.RawMessage(`20000`)}},
				},
			},
			{
				StartPage: 3,
				EndPage:   3,
				Receipt: ExtractedReceipt{
					InvoiceNumber: "INV-002",
					SupplierName:  "CV Jaya",
					Items:         []ExtractedLineItem{{RawName: "Item 3", Qty: json.RawMessage(`1`), LineSubtotal: json.RawMessage(`50000`)}},
				},
			},
		}
		_, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 2 {
			t.Fatalf("expected 2 merged docs, got %d", len(docs))
		}
		if !reflect.DeepEqual(docs[0].PageNumbers, []int{1, 2}) {
			t.Fatalf("expected doc0 page_numbers [1 2], got %v", docs[0].PageNumbers)
		}
		if !reflect.DeepEqual(docs[1].PageNumbers, []int{3}) {
			t.Fatalf("expected doc1 page_numbers [3], got %v", docs[1].PageNumbers)
		}
	})

	t.Run("multi-page chunk uses explicit item source_page when present", func(t *testing.T) {
		ch := PageExtractionChunk{
			StartPage: 1,
			EndPage:   2,
			Receipt: ExtractedReceipt{
				Documents: []ExtractedReceipt{
					{
						InvoiceNumber: "A",
						Items:         []ExtractedLineItem{{RawName: "Barang 1", SourcePage: 1}},
					},
					{
						InvoiceNumber: "B",
						Items:         []ExtractedLineItem{{RawName: "Barang 2", SourcePage: 2}},
					},
				},
			},
		}
		_, docs, _ := stitchExtractedPages([]PageExtractionChunk{ch})
		if len(docs) != 2 {
			t.Fatalf("expected 2 docs, got %d", len(docs))
		}
		if !reflect.DeepEqual(docs[0].PageNumbers, []int{1}) || !reflect.DeepEqual(docs[1].PageNumbers, []int{2}) {
			t.Fatalf("unexpected doc page_numbers: doc0=%v doc1=%v", docs[0].PageNumbers, docs[1].PageNumbers)
		}
	})
}

func TestB1_SelectPhotosForDocumentFallbacks(t *testing.T) {
	p1 := splitPhotoRow{id: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, photoKey: "t/p1.webp", pageOrder: 1}
	p2 := splitPhotoRow{id: pgtype.UUID{Bytes: [16]byte{2}, Valid: true}, photoKey: "t/p2.webp", pageOrder: 2}
	p3 := splitPhotoRow{id: pgtype.UUID{Bytes: [16]byte{3}, Valid: true}, photoKey: "t/p3.webp", pageOrder: 3}
	all := []splitPhotoRow{p1, p2, p3}

	// Explicit page_numbers
	got := selectPhotosForDocument(all, ExtractedReceipt{PageNumbers: []int{2, 3}})
	if len(got) != 2 || got[0].photoKey != "t/p2.webp" || got[1].photoKey != "t/p3.webp" {
		t.Fatalf("expected pages 2 and 3, got %+v", got)
	}

	// Legacy extraction with no page_numbers -> fallback to all source photos
	legacy := selectPhotosForDocument(all, ExtractedReceipt{InvoiceNumber: "OLD-1"})
	if len(legacy) != 3 {
		t.Fatalf("expected legacy fallback to all 3 photos, got %d", len(legacy))
	}

	// Single photo shared across 2 docs
	single := []splitPhotoRow{p1}
	shared := selectPhotosForDocument(single, ExtractedReceipt{PageNumbers: []int{1}})
	if len(shared) != 1 || shared[0].photoKey != "t/p1.webp" {
		t.Fatalf("expected single shared photo, got %+v", shared)
	}
}

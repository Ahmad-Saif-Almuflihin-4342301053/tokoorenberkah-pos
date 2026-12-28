package purchases

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestAutoSplit_SeparateDrafts(t *testing.T) {
	tests := []struct {
		name string
		a    ExtractedReceipt
		b    ExtractedReceipt
	}{
		{
			name: "different invoice_number",
			a:    ExtractedReceipt{SupplierName: "PT Maju", InvoiceNumber: "INV-001", PurchaseDate: "2026-12-01", GrandTotal: 100000.0},
			b:    ExtractedReceipt{SupplierName: "PT Maju", InvoiceNumber: "INV-002", PurchaseDate: "2026-12-01", GrandTotal: 150000.0},
		},
		{
			name: "different purchase_date",
			a:    ExtractedReceipt{SupplierName: "PT Maju", PurchaseDate: "2026-12-01", Items: []ExtractedLineItem{{RawName: "Gula"}}},
			b:    ExtractedReceipt{SupplierName: "PT Maju", PurchaseDate: "2026-12-02", GrandTotal: 50000.0},
		},
		{
			name: "different supplier_name",
			a:    ExtractedReceipt{SupplierName: "PT. Maju Jaya", PurchaseDate: "2026-12-01", Items: []ExtractedLineItem{{RawName: "Gula"}}},
			b:    ExtractedReceipt{SupplierName: "CV Berkah Abadi", PurchaseDate: "2026-12-01", GrandTotal: 50000.0},
		},
		{
			name: "both have finished grand_total without date or invoice",
			a:    ExtractedReceipt{GrandTotal: 50000.0, Items: []ExtractedLineItem{{RawName: "Item A", Qty: json.RawMessage(`1`), LineSubtotal: json.RawMessage(`50000`)}}},
			b:    ExtractedReceipt{GrandTotal: 75000.0, Items: []ExtractedLineItem{{RawName: "Item B", Qty: json.RawMessage(`1`), LineSubtotal: json.RawMessage(`75000`)}}},
		},
		{
			name: "same supplier both have finished grand_total without invoice_number",
			a:    ExtractedReceipt{SupplierName: "PT. Sumber", GrandTotal: 120000.0},
			b:    ExtractedReceipt{SupplierName: "PT Sumber", GrandTotal: 80000.0},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			chunks := []PageExtractionChunk{
				{StartPage: 1, EndPage: 1, Receipt: tc.a},
				{StartPage: 2, EndPage: 2, Receipt: tc.b},
			}
			primary, docs, _ := stitchExtractedPages(chunks)
			if len(docs) != 2 {
				t.Fatalf("expected 2 separate docs, got %d (%+v)", len(docs), docs)
			}
			if !primary.MultiReceiptDetected {
				t.Fatalf("expected multi_receipt_detected=true")
			}
		})
	}
}

func TestAutoSplit_MergeRulesAndReversedPageOrder(t *testing.T) {
	t.Run("same invoice_number merges even when both have grand_total", func(t *testing.T) {
		chunks := []PageExtractionChunk{
			{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
				SupplierName:  "PT. Mitra Sejahtera",
				InvoiceNumber: "SI-MSP-2611-00150",
				PurchaseDate:  "2026-11-20",
				GrandTotal:    500000.0,
				Items:         []ExtractedLineItem{{RawName: "Mika 18", Qty: json.RawMessage(`5`), LineSubtotal: json.RawMessage(`250000`)}},
			}},
			{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
				SupplierName:  "PT Mitra Sejahtera",
				InvoiceNumber: "si-msp-2611-00150",
				PurchaseDate:  "2026-11-20",
				GrandTotal:    500000.0,
				Items:         []ExtractedLineItem{{RawName: "OPP 15x30", Qty: json.RawMessage(`10`), LineSubtotal: json.RawMessage(`250000`)}},
			}},
		}
		primary, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 1 {
			t.Fatalf("expected 1 merged doc, got %d", len(docs))
		}
		if primary.MultiReceiptDetected {
			t.Fatalf("expected multi_receipt_detected=false")
		}
		if len(primary.Items) != 2 || !reflect.DeepEqual(primary.PageNumbers, []int{1, 2}) {
			t.Fatalf("unexpected merged doc: items=%d pages=%v", len(primary.Items), primary.PageNumbers)
		}
	})

	t.Run("continuation page merges with same supplier normalized PT. vs PT", func(t *testing.T) {
		chunks := []PageExtractionChunk{
			{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
				SupplierName: "PT. Bukit Inti",
				Items:        []ExtractedLineItem{{RawName: "Tepung", Qty: json.RawMessage(`1`), LineSubtotal: json.RawMessage(`100000`)}},
			}},
			{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
				SupplierName: "PT Bukit Inti",
				GrandTotal:   250000.0,
				Items:        []ExtractedLineItem{{RawName: "Gula", Qty: json.RawMessage(`1`), LineSubtotal: json.RawMessage(`150000`)}},
			}},
		}
		primary, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 1 || len(primary.Items) != 2 {
			t.Fatalf("expected 1 merged doc with 2 items, got docs=%d items=%d", len(docs), len(primary.Items))
		}
		gt, ok := ParseAmount(primary.GrandTotal)
		if !ok || gt != 250000 {
			t.Fatalf("expected grand_total 250000, got %v", primary.GrandTotal)
		}
	})

	t.Run("reversed page_order with interleaved stacked receipts merges non-adjacent continuation", func(t *testing.T) {
		// Simulates 5 stacked photos like 9cea26f4 where Hal 1 (no grand_total) lands at the back.
		chunks := []PageExtractionChunk{
			// Page 1: Hal 2 of PT A (has grand_total)
			{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
				SupplierName: "PT A",
				PurchaseDate: "2026-12-01",
				GrandTotal:   300000.0,
				Items:        []ExtractedLineItem{{RawName: "A-2", Qty: json.RawMessage(`1`), LineSubtotal: json.RawMessage(`100000`)}},
			}},
			// Page 2: Standalone nota PT B
			{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
				SupplierName: "CV B",
				PurchaseDate: "2026-12-01",
				GrandTotal:   90000.0,
				Items:        []ExtractedLineItem{{RawName: "B-1", Qty: json.RawMessage(`1`), LineSubtotal: json.RawMessage(`90000`)}},
			}},
			// Page 3: Standalone nota polos
			{StartPage: 3, EndPage: 3, Receipt: ExtractedReceipt{
				GrandTotal: 45000.0,
				Items:      []ExtractedLineItem{{RawName: "Polos-1", Qty: json.RawMessage(`1`), LineSubtotal: json.RawMessage(`45000`)}},
			}},
			// Page 4: Another standalone nota polos
			{StartPage: 4, EndPage: 4, Receipt: ExtractedReceipt{
				GrandTotal: 60000.0,
				Items:      []ExtractedLineItem{{RawName: "Polos-2", Qty: json.RawMessage(`1`), LineSubtotal: json.RawMessage(`60000`)}},
			}},
			// Page 5: Hal 1 of PT A (no grand_total, reversed order!)
			{StartPage: 5, EndPage: 5, Receipt: ExtractedReceipt{
				SupplierName: "PT. A",
				PurchaseDate: "2026-12-01",
				Items:        []ExtractedLineItem{{RawName: "A-1", Qty: json.RawMessage(`2`), LineSubtotal: json.RawMessage(`200000`)}},
			}},
		}
		_, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 4 {
			t.Fatalf("expected 4 grouped docs (PT A merged across pages 1 & 5), got %d", len(docs))
		}
		if !reflect.DeepEqual(docs[0].PageNumbers, []int{1, 5}) || len(docs[0].Items) != 2 {
			t.Fatalf("expected docs[0] to be PT A merged pages [1 5] with 2 items, got pages=%v items=%d", docs[0].PageNumbers, len(docs[0].Items))
		}
		gt, ok := ParseAmount(docs[0].GrandTotal)
		if !ok || gt != 300000 {
			t.Fatalf("expected PT A grand_total preserved at 300000, got %v", docs[0].GrandTotal)
		}
	})
}

func TestAutoSplit_TwinReceiptsPrimaryAndReferenceOnly(t *testing.T) {
	items := []ExtractedLineItem{
		{RawName: "Minyak Goreng 1L", Qty: json.RawMessage(`10`), LineSubtotal: json.RawMessage(`180000`)},
		{RawName: "Gula Pasir 1kg", Qty: json.RawMessage(`5`), LineSubtotal: json.RawMessage(`85000`)},
	}
	docs := []ExtractedReceipt{
		{
			SupplierName:  "PT Distribusi",
			InvoiceNumber: "NOTA-UNPAID",
			PurchaseDate:  "2026-12-10",
			PaymentStatus: PaymentUnpaid,
			GrandTotal:    265000.0,
			Items:         items,
		},
		{
			SupplierName:  "PT Distribusi",
			InvoiceNumber: "NOTA-PAID",
			PurchaseDate:  "2026-12-10",
			PaymentStatus: PaymentPaid,
			GrandTotal:    265000.0,
			Items:         items,
		},
		{
			SupplierName:  "CV Lain",
			InvoiceNumber: "NOTA-OTHER",
			PurchaseDate:  "2026-12-10",
			PaymentStatus: PaymentUnpaid,
			GrandTotal:    50000.0,
			Items:         []ExtractedLineItem{{RawName: "Garam", Qty: json.RawMessage(`2`), LineSubtotal: json.RawMessage(`50000`)}},
		},
	}
	roles := resolveAutoSplitAccountingRoles(docs)
	want := []string{AccountingRoleReferenceOnly, AccountingRolePrimary, AccountingRolePrimary}
	if !reflect.DeepEqual(roles, want) {
		t.Fatalf("unexpected twin roles: got %v want %v", roles, want)
	}
}

func TestAutoSplit_NotaPolosAliasSuggestionFormatting(t *testing.T) {
	ranked := rankSupplierAliasSuggestions(map[string]int{
		"CV Jaya":     2,
		"PT Maju":     5,
		"Toko Makmur": 2,
		"UD Sejati":   1,
	}, 3)
	want := []string{"PT Maju", "CV Jaya", "Toko Makmur"}
	if !reflect.DeepEqual(ranked, want) {
		t.Fatalf("unexpected ranked supplier suggestions: got %v want %v", ranked, want)
	}
	notes := appendSupplierAliasSuggestionNote(nil, ranked)
	if len(notes) != 1 || notes[0] != "Saran supplier (dari alias barang): PT Maju, CV Jaya, Toko Makmur" {
		t.Fatalf("unexpected suggestion note: %v", notes)
	}
}

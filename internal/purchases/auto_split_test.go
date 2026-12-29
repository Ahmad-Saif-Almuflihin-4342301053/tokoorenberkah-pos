package purchases

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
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
		{RawName: "Minyak Goreng 1L", Qty: 10, LineSubtotal: 180000.0},
		{RawName: "Gula Pasir 1kg", Qty: 5, LineSubtotal: 85000.0},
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

func TestAutoSplit_HardeningEdgeCases(t *testing.T) {
	t.Run("duplicate photo upload with same invoice does not double items", func(t *testing.T) {
		items := []ExtractedLineItem{
			{RawName: "Gula 1kg", Qty: 2, LineSubtotal: 30000.0},
			{RawName: "Tepung 1kg", Qty: 3, LineSubtotal: 36000.0},
		}
		chunks := []PageExtractionChunk{
			{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{SupplierName: "PT A", InvoiceNumber: "INV-1", GrandTotal: 66000.0, Items: items}},
			{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{SupplierName: "PT A", InvoiceNumber: "INV-1", GrandTotal: 66000.0, Items: items}},
		}
		primary, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 1 || len(primary.Items) != 2 {
			t.Fatalf("expected 1 doc with 2 items (no duplication), got docs=%d items=%d", len(docs), len(primary.Items))
		}
	})

	t.Run("long receipt with 3-line overlap deduplicates all overlapping lines", func(t *testing.T) {
		chunks := []PageExtractionChunk{
			{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
				SupplierName: "Agen Grosir",
				Items: []ExtractedLineItem{
					{RawName: "Item 1", Qty: 1, LineSubtotal: 10000.0},
					{RawName: "Item 2", Qty: 1, LineSubtotal: 20000.0},
					{RawName: "Item 3", Qty: 1, LineSubtotal: 30000.0},
					{RawName: "Item 4", Qty: 1, LineSubtotal: 40000.0},
				},
			}},
			{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
				// No supplier name on middle/bottom photo of long thermal receipt.
				GrandTotal: 150000.0,
				Items: []ExtractedLineItem{
					{RawName: "Item 2", Qty: 1, LineSubtotal: 20000.0},
					{RawName: "Item 3", Qty: 1, LineSubtotal: 30000.0},
					{RawName: "Item 4", Qty: 1, LineSubtotal: 40000.0},
					{RawName: "Item 5", Qty: 1, LineSubtotal: 50000.0},
				},
			}},
		}
		primary, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 1 || len(primary.Items) != 5 {
			t.Fatalf("expected 1 merged doc with 5 unique items, got docs=%d items=%d", len(docs), len(primary.Items))
		}
	})

	t.Run("blurry blank receipt without supplier/total does NOT merge into closed PT receipt", func(t *testing.T) {
		chunks := []PageExtractionChunk{
			{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
				SupplierName: "PT A",
				PurchaseDate: "2026-12-01",
				GrandTotal:   500000.0,
				Items:        []ExtractedLineItem{{RawName: "Barang A", Qty: json.RawMessage(`1`), LineSubtotal: json.RawMessage(`500000`)}},
			}},
			{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
				// Blurry / unrelated receipt with no supplier, no date, no grand_total, no overlap.
				Items: []ExtractedLineItem{{RawName: "Barang Buram", Unreadable: true}},
			}},
		}
		_, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 2 {
			t.Fatalf("expected 2 separate docs (blank receipt must not merge into closed PT A), got %d", len(docs))
		}
	})

	t.Run("fuzzy supplier typo on continuation page still merges", func(t *testing.T) {
		chunks := []PageExtractionChunk{
			{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
				SupplierName: "PT. MITRA SEJAHTERA PLASINDO",
				Items:        []ExtractedLineItem{{RawName: "Mika", Qty: json.RawMessage(`1`), LineSubtotal: json.RawMessage(`100000`)}},
			}},
			{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
				SupplierName: "PT MITRA SEJAHTRA PLASINDO",
				GrandTotal:   200000.0,
				Items:        []ExtractedLineItem{{RawName: "OPP", Qty: json.RawMessage(`1`), LineSubtotal: json.RawMessage(`100000`)}},
			}},
		}
		primary, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 1 || len(primary.Items) != 2 {
			t.Fatalf("expected fuzzy supplier continuation merge into 1 doc with 2 items, got docs=%d items=%d", len(docs), len(primary.Items))
		}
	})

	t.Run("PELUNASAN and SURAT_JALAN become REFERENCE_ONLY alongside NOTA_BELI", func(t *testing.T) {
		docs := []ExtractedReceipt{
			{DocType: "NOTA_BELI", SupplierName: "PT A", GrandTotal: 2000000.0, Items: []ExtractedLineItem{{RawName: "Minyak"}}},
			{DocType: "PELUNASAN", SupplierName: "BCA Transfer", GrandTotal: 2000000.0},
			{DocType: "SURAT_JALAN", SupplierName: "PT A", Items: []ExtractedLineItem{{RawName: "Minyak"}}},
		}
		roles := resolveAutoSplitAccountingRoles(docs)
		want := []string{AccountingRolePrimary, AccountingRoleReferenceOnly, AccountingRoleReferenceOnly}
		if !reflect.DeepEqual(roles, want) {
			t.Fatalf("unexpected roles: got %v want %v", roles, want)
		}
	})

	t.Run("two PAID invoices with different invoice_number stay PRIMARY (not false-positive twin)", func(t *testing.T) {
		items := []ExtractedLineItem{{RawName: "Minyak 1L", Qty: 10, LineSubtotal: 180000.0}}
		docs := []ExtractedReceipt{
			{DocType: "NOTA_BELI", InvoiceNumber: "STRUK-012", PurchaseDate: "2026-12-10", PaymentStatus: PaymentPaid, GrandTotal: 180000.0, Items: items},
			{DocType: "NOTA_BELI", InvoiceNumber: "STRUK-089", PurchaseDate: "2026-12-10", PaymentStatus: PaymentPaid, GrandTotal: 180000.0, Items: items},
		}
		roles := resolveAutoSplitAccountingRoles(docs)
		want := []string{AccountingRolePrimary, AccountingRolePrimary}
		if !reflect.DeepEqual(roles, want) {
			t.Fatalf("expected both PAID different invoices to stay PRIMARY, got %v", roles)
		}
		if !hasAnyPossibleSameDayRepeat(docs) {
			t.Fatalf("expected hasAnyPossibleSameDayRepeat=true")
		}
	})

	t.Run("same date and items with different grand_total triggers diff-total check", func(t *testing.T) {
		docs := []ExtractedReceipt{
			{DocType: "NOTA_BELI", PurchaseDate: "2026-12-10", GrandTotal: 1000000.0, Items: []ExtractedLineItem{{RawName: "Gula", Qty: 10}}},
			{DocType: "NOTA_BELI", PurchaseDate: "2026-12-10", GrandTotal: 950000.0, Items: []ExtractedLineItem{{RawName: "Gula", Qty: 10}}},
		}
		if !hasAnySameItemsDiffTotal(docs) {
			t.Fatalf("expected hasAnySameItemsDiffTotal=true")
		}
	})

	t.Run("carry-over subtotal on page 1 merges into page 2 and keeps final grand_total", func(t *testing.T) {
		chunks := []PageExtractionChunk{
			{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
				SupplierName: "PT Sumber",
				PurchaseDate: "2026-11-16",
				GrandTotal:   1250000.0, // Running "Total Hal 1"
				Items:        []ExtractedLineItem{{RawName: "Saus DM", Qty: 10, LineSubtotal: 1250000.0}},
			}},
			{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
				SupplierName: "PT Sumber",
				PurchaseDate: "2026-11-16",
				GrandTotal:   2800000.0, // Final Grand Total = 1.250.000 + 1.550.000
				Items:        []ExtractedLineItem{{RawName: "Mayo", Qty: 5, LineSubtotal: 1550000.0}},
			}},
		}
		primary, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 1 || len(primary.Items) != 2 {
			t.Fatalf("expected carry-over pages to merge into 1 doc with 2 items, got docs=%d items=%d", len(docs), len(primary.Items))
		}
		gt, ok := ParseAmount(primary.GrandTotal)
		if !ok || gt != 2800000 {
			t.Fatalf("expected final grand_total 2800000, got %v", primary.GrandTotal)
		}
	})

	t.Run("two closed sales receipts on same day (Siwa 17/11 260k & 520k) stay 2 PRIMARY drafts", func(t *testing.T) {
		chunks := []PageExtractionChunk{
			{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
				DocType:      "NOTA_BELI",
				DocRole:      "PRIMARY_INVOICE",
				SupplierName: "Siwa Collection",
				PurchaseDate: "2026-11-17",
				GrandTotal:   260000.0,
				Items:        []ExtractedLineItem{{RawName: "Mj. Cocopandan", Qty: 1, LineSubtotal: 260000.0}},
			}},
			{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
				DocType:      "NOTA_BELI",
				DocRole:      "PRIMARY_INVOICE",
				SupplierName: "Siwa Collection",
				PurchaseDate: "2026-11-17",
				GrandTotal:   520000.0,
				Items:        []ExtractedLineItem{{RawName: "Marjan Melon Lechy", Qty: 2, LineSubtotal: 520000.0}},
			}},
		}
		_, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 2 {
			t.Fatalf("expected 2 separate closed sales receipts, got %d", len(docs))
		}
		roles := resolveAutoSplitAccountingRoles(docs)
		want := []string{AccountingRolePrimary, AccountingRolePrimary}
		if !reflect.DeepEqual(roles, want) {
			t.Fatalf("expected both closed receipts to be PRIMARY, got %v", roles)
		}
	})

	t.Run("BIAYA and OPERASIONAL child drafts force OPERASIONAL category and affect_stock=false", func(t *testing.T) {
		cat, stock := resolveSplitExpenseAndStock("BIAYA", ExpenseBarang, true)
		if cat != ExpenseOperasional || stock {
			t.Fatalf("BIAYA expected OPERASIONAL/false, got %s/%v", cat, stock)
		}
		cat2, stock2 := resolveSplitExpenseAndStock("OPERASIONAL", ExpenseBarang, true)
		if cat2 != ExpenseOperasional || stock2 {
			t.Fatalf("OPERASIONAL expected OPERASIONAL/false, got %s/%v", cat2, stock2)
		}
		cat3, stock3 := resolveSplitExpenseAndStock("NOTA_BELI", ExpenseBarang, true)
		if cat3 != ExpenseBarang || !stock3 {
			t.Fatalf("NOTA_BELI expected BARANG/true, got %s/%v", cat3, stock3)
		}
	})
}

func TestAutoSplit_ExplicitParentSupplierInheritance(t *testing.T) {
	parentSupID := pgtype.UUID{Bytes: [16]byte{0xAA, 0xBB}, Valid: true}

	t.Run("explicit parent supplier inherited when child OCR supplier_name is empty", func(t *testing.T) {
		got := resolveSplitChildFallbackSupplier(parentSupID, "")
		if !got.Valid || got != parentSupID {
			t.Fatalf("expected parent supplier %v to be inherited, got %v", parentSupID, got)
		}
		gotWS := resolveSplitChildFallbackSupplier(parentSupID, "   \t\n ")
		if !gotWS.Valid || gotWS != parentSupID {
			t.Fatalf("expected parent supplier %v to be inherited for whitespace OCR name, got %v", parentSupID, gotWS)
		}
	})

	t.Run("no parent supplier keeps empty OCR supplier as NULL (NEEDS_SUPPLIER)", func(t *testing.T) {
		got := resolveSplitChildFallbackSupplier(pgtype.UUID{}, "")
		if got.Valid {
			t.Fatalf("expected invalid/NULL UUID when parent has no supplier, got %v", got)
		}
	})

	t.Run("non-empty child OCR supplier does not blindly inherit parent supplier", func(t *testing.T) {
		got := resolveSplitChildFallbackSupplier(parentSupID, "CV BERKAH LAIN")
		if got.Valid {
			t.Fatalf("expected invalid/NULL fallback so OCR name resolves independently, got %v", got)
		}
		if shouldInheritParentSupplierByName("PT. SRIKANDI KENCANA UNGGUL", "CV BERKAH LAIN") {
			t.Fatalf("expected different supplier name not to inherit parent supplier")
		}
	})

	t.Run("non-empty child OCR supplier matching parent normalized name still inherits", func(t *testing.T) {
		if !shouldInheritParentSupplierByName("PT. SRIKANDI KENCANA UNGGUL", "PT SRIKANDI KENCANA UNGGUL") {
			t.Fatalf("expected normalized matching supplier name to inherit parent supplier")
		}
	})

	t.Run("left-truncated PT header inherits parent supplier without false positives", func(t *testing.T) {
		if !shouldInheritParentSupplierByName("PT. SRIKANDI KENCANA UNGGUL", "KANDI KENCANA UNGGUL") {
			t.Fatalf("expected left-truncated 'KANDI KENCANA UNGGUL' to match parent")
		}
		if !shouldInheritParentSupplierByName("PT. SRIKANDI KENCANA UNGGUL", "PT. KENCANA UNGGUL") {
			t.Fatalf("expected left-truncated 'PT. KENCANA UNGGUL' to match parent")
		}
		if shouldInheritParentSupplierByName("PT. SRIKANDI KENCANA UNGGUL", "UNGGUL") {
			t.Fatalf("single generic word must not match parent")
		}
		if shouldInheritParentSupplierByName("PT. SINAR MAJU JAYA", "TOKO MAJU JAYA") {
			t.Fatalf("short generic suffix (<10 chars) must not match parent")
		}
	})
}

func TestAutoSplit_Tier2SuratJalanAndAdjacentContinuation(t *testing.T) {
	t.Run("Opsi 1: Faktur + SURAT_JALAN attaches photo page WITHOUT merging SJ items", func(t *testing.T) {
		chunks := []PageExtractionChunk{
			{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
				DocType:       "NOTA_BELI",
				SupplierName:  "PT. MITRA SEJAHTERA",
				InvoiceNumber: "SI-001",
				PurchaseDate:  "2026-12-20",
				GrandTotal:    250000.0,
				Items:         []ExtractedLineItem{{RawName: "Mika 18", Qty: 5, LineSubtotal: 250000.0}},
			}},
			{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
				DocType:       "SURAT_JALAN",
				SupplierName:  "PT MITRA SEJAHTERA",
				InvoiceNumber: "SJ-001",
				PurchaseDate:  "2026-12-20",
				Items:         []ExtractedLineItem{{RawName: "Mika 18", Qty: 5, LineSubtotal: 0.0}},
			}},
		}
		primary, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 1 {
			t.Fatalf("expected 1 invoice doc with attached SJ photo, got %d (%+v)", len(docs), docs)
		}
		if !reflect.DeepEqual(primary.PageNumbers, []int{1, 2}) {
			t.Fatalf("expected merged page numbers [1 2], got %v", primary.PageNumbers)
		}
		if len(primary.Items) != 1 {
			t.Fatalf("expected zero SJ items merged into invoice (want 1 item), got %d", len(primary.Items))
		}
		gt, ok := ParseAmount(primary.GrandTotal)
		if !ok || gt != 250000 {
			t.Fatalf("expected invoice grand_total preserved at 250000, got %v", primary.GrandTotal)
		}
	})

	t.Run("standalone SURAT_JALAN without matching invoice stays separate", func(t *testing.T) {
		chunks := []PageExtractionChunk{
			{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
				DocType:      "NOTA_BELI",
				SupplierName: "PT A",
				PurchaseDate: "2026-12-20",
				GrandTotal:   100000.0,
				Items:        []ExtractedLineItem{{RawName: "Gula", Qty: 5, LineSubtotal: 100000.0}},
			}},
			{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
				DocType:      "NOTA_BELI",
				SupplierName: "PT B",
				PurchaseDate: "2026-12-21",
				GrandTotal:   200000.0,
				Items:        []ExtractedLineItem{{RawName: "Tepung", Qty: 10, LineSubtotal: 200000.0}},
			}},
			{StartPage: 3, EndPage: 3, Receipt: ExtractedReceipt{
				DocType:      "SURAT_JALAN",
				SupplierName: "CV C",
				PurchaseDate: "2026-12-22",
				Items:        []ExtractedLineItem{{RawName: "Susu", Qty: 2}},
			}},
		}
		_, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 3 {
			t.Fatalf("expected unrelated SURAT_JALAN to remain separate (3 docs), got %d", len(docs))
		}
	})

	t.Run("consecutive continuation page without PT header and without item overlap still merges", func(t *testing.T) {
		chunks := []PageExtractionChunk{
			{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
				DocType:      "NOTA_BELI",
				SupplierName: "PT. Panjang Sekali",
				PurchaseDate: "2026-12-20",
				Items:        []ExtractedLineItem{{RawName: "Item Hal 1", Qty: 1, LineSubtotal: 100000.0}},
			}},
			{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
				DocType:    "NOTA_BELI",
				GrandTotal: 250000.0,
				Items:      []ExtractedLineItem{{RawName: "Item Hal 2", Qty: 1, LineSubtotal: 150000.0}},
			}},
		}
		primary, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 1 || len(primary.Items) != 2 || !reflect.DeepEqual(primary.PageNumbers, []int{1, 2}) {
			t.Fatalf("expected adjacent continuation merge into 1 doc with 2 items & pages [1 2], got docs=%d items=%d pages=%v", len(docs), len(primary.Items), primary.PageNumbers)
		}
	})

	t.Run("continuation page with left-truncated PT header merges into page 1", func(t *testing.T) {
		chunks := []PageExtractionChunk{
			{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
				SupplierName: "PT. SRIKANDI KENCANA UNGGUL",
				PurchaseDate: "2026-12-20",
				Items:        []ExtractedLineItem{{RawName: "Barang 1", Qty: 1, LineSubtotal: 50000.0}},
			}},
			{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
				SupplierName: "KANDI KENCANA UNGGUL",
				PurchaseDate: "2026-12-20",
				GrandTotal:   120000.0,
				Items:        []ExtractedLineItem{{RawName: "Barang 2", Qty: 1, LineSubtotal: 70000.0}},
			}},
		}
		primary, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 1 || len(primary.Items) != 2 {
			t.Fatalf("expected left-truncated PT continuation to merge into 1 doc with 2 items, got docs=%d items=%d", len(docs), len(primary.Items))
		}
	})
}

func TestAutoSplit_Issue144ZeroItemTailAndFuzzySupplier(t *testing.T) {
	t.Run("reversed order 0-item signature tail merges into adjacent open body (c55b0f41 + 2e15e87a)", func(t *testing.T) {
		chunks := []PageExtractionChunk{
			{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
				DocType:      "NOTA_BELI",
				PurchaseDate: "2026-11-30",
				GrandTotal:   4507500.0,
				Items:        nil,
			}},
			{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
				DocType:       "NOTA_BELI",
				SupplierName:  "CV. Kantja Nusantara",
				InvoiceNumber: "SI.2026.11.02449",
				PurchaseDate:  "2026-11-30",
				Items: []ExtractedLineItem{
					{RawName: "Item 1", Qty: 5, LineSubtotal: 1000000.0},
					{RawName: "Item 2", Qty: 3, LineSubtotal: 3507500.0},
				},
			}},
		}
		primary, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 1 {
			t.Fatalf("expected 1 merged doc, got %d (%+v)", len(docs), docs)
		}
		if primary.InvoiceNumber != "SI.2026.11.02449" || primary.PurchaseDate != "2026-11-30" {
			t.Fatalf("expected invoice/date preserved, got inv=%q date=%q", primary.InvoiceNumber, primary.PurchaseDate)
		}
		if !reflect.DeepEqual(primary.PageNumbers, []int{1, 2}) || len(primary.Items) != 2 {
			t.Fatalf("expected pages [1 2] and 2 items, got pages=%v items=%d", primary.PageNumbers, len(primary.Items))
		}
		gt, ok := ParseAmount(primary.GrandTotal)
		if !ok || gt != 4507500 {
			t.Fatalf("expected grand_total 4507500, got %v", primary.GrandTotal)
		}
	})

	t.Run("normal order open body + 0-item tail merges into 1 doc", func(t *testing.T) {
		chunks := []PageExtractionChunk{
			{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
				DocType:       "NOTA_BELI",
				SupplierName:  "CV. Kantja Nusantara",
				InvoiceNumber: "SI.2026.11.02450",
				PurchaseDate:  "2026-11-30",
				Items:         []ExtractedLineItem{{RawName: "Item 1", Qty: 2, LineSubtotal: 250000.0}},
			}},
			{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
				DocType:    "NOTA_BELI",
				GrandTotal: 250000.0,
			}},
		}
		primary, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 1 || !reflect.DeepEqual(primary.PageNumbers, []int{1, 2}) || len(primary.Items) != 1 {
			t.Fatalf("expected 1 merged doc pages [1 2], got docs=%d pages=%v items=%d", len(docs), primary.PageNumbers, len(primary.Items))
		}
		gt, ok := ParseAmount(primary.GrandTotal)
		if !ok || gt != 250000 {
			t.Fatalf("expected grand_total 250000, got %v", primary.GrandTotal)
		}
	})

	t.Run("standalone BIAYA or PELUNASAN 0-item page does NOT merge into open invoice", func(t *testing.T) {
		for _, dt := range []string{"BIAYA", "PELUNASAN"} {
			chunks := []PageExtractionChunk{
				{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
					DocType:      "NOTA_BELI",
					SupplierName: "PT Sumber",
					PurchaseDate: "2026-11-30",
					Items:        []ExtractedLineItem{{RawName: "Gula", Qty: 5, LineSubtotal: 100000.0}},
				}},
				{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
					DocType:    dt,
					GrandTotal: 50000.0,
				}},
			}
			_, docs, _ := stitchExtractedPages(chunks)
			if len(docs) != 2 {
				t.Fatalf("%s 0-item page must stay separate, got %d docs", dt, len(docs))
			}
		}
	})

	t.Run("0-item tail with conflicting date does NOT merge into open body", func(t *testing.T) {
		chunks := []PageExtractionChunk{
			{StartPage: 1, EndPage: 1, Receipt: ExtractedReceipt{
				DocType:      "NOTA_BELI",
				SupplierName: "CV. Kantja Nusantara",
				PurchaseDate: "2026-11-28",
				Items:        []ExtractedLineItem{{RawName: "Item 1", Qty: 1, LineSubtotal: 100000.0}},
			}},
			{StartPage: 2, EndPage: 2, Receipt: ExtractedReceipt{
				DocType:      "NOTA_BELI",
				PurchaseDate: "2026-11-30",
				GrandTotal:   100000.0,
			}},
		}
		_, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 2 {
			t.Fatalf("conflicting date tail must not merge, got %d docs", len(docs))
		}
	})

	t.Run("matchUniqueFuzzySupplierKey resolves unique 1-2 char OCR typo and rejects ambiguity or short names", func(t *testing.T) {
		idKantja := pgtype.UUID{Bytes: [16]byte{0x01}, Valid: true}
		idOther := pgtype.UUID{Bytes: [16]byte{0x02}, Valid: true}
		idAmbig2 := pgtype.UUID{Bytes: [16]byte{0x03}, Valid: true}

		candidates := []supplierLookupCandidate{
			{id: idKantja, key: normalizeSupplierLookupKey("CV. Kantja Nusantara")},
			{id: idOther, key: normalizeSupplierLookupKey("PT. Srikandi Kencana Unggul")},
		}
		for _, typo := range []string{"CV. Kantia Nusantara", "CV. Kantija Nusantara"} {
			got, ok := matchUniqueFuzzySupplierKey(normalizeSupplierLookupKey(typo), candidates)
			if !ok || got != idKantja {
				t.Fatalf("expected %q to fuzzy-match Kantja (%v), got ok=%v id=%v", typo, idKantja, ok, got)
			}
		}

		// Ambiguous: two active suppliers both >= 0.85 similarity -> must return false
		ambigCandidates := []supplierLookupCandidate{
			{id: idKantja, key: normalizeSupplierLookupKey("CV. Kantja Nusantara")},
			{id: idAmbig2, key: normalizeSupplierLookupKey("CV. Kantia Nusantara")},
		}
		if _, ok := matchUniqueFuzzySupplierKey(normalizeSupplierLookupKey("CV. Kantija Nusantara"), ambigCandidates); ok {
			t.Fatalf("expected ambiguous fuzzy supplier lookup to return false")
		}

		// Short name (< 8 chars after normalization) -> must return false
		shortCandidates := []supplierLookupCandidate{
			{id: idKantja, key: normalizeSupplierLookupKey("CV. Jaya")},
		}
		if _, ok := matchUniqueFuzzySupplierKey(normalizeSupplierLookupKey("CV. Jayo"), shortCandidates); ok {
			t.Fatalf("expected short supplier name (< 8 chars) to reject fuzzy match")
		}
	})
}

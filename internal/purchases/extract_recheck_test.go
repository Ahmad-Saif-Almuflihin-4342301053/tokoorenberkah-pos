package purchases

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestRecheckExtractionRow(t *testing.T) {
	t.Run("NONE to EXCLUDED clears unclear tax flag and preserves foreign item flag", func(t *testing.T) {
		receipt := ExtractedReceipt{
			DocType:      "NOTA_BELI",
			SupplierName: "PT Puji Surya Indah",
			PurchaseDate: "2026-12-20",
			TaxMode:      "NONE",
			SubtotalDPP:  "1.000.000",
			PPNAmount:    "110.000",
			GrandTotal:   "1.110.000",
			Items: []ExtractedLineItem{
				{RawName: "Tepung", Qty: 10, UnitPrice: "100.000", LineSubtotal: "1.000.000"},
			},
		}
		raw, _ := json.Marshal(receipt)
		oldFlags, _ := json.Marshal([]string{"ppn_terdeteksi_tax_mode_belum_jelas", "item_asing_perlu_cek"})

		checks, diff, err := RecheckExtractionRow(raw, "NONE", oldFlags)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !diff.Changed {
			t.Fatalf("expected diff.Changed=true")
		}
		if checks.TaxMode != "EXCLUDED" || diff.NewTaxMode != "EXCLUDED" {
			t.Fatalf("expected EXCLUDED, got %q", checks.TaxMode)
		}
		if slices.Contains(checks.HardFlags, "ppn_terdeteksi_tax_mode_belum_jelas") {
			t.Fatalf("expected unclear tax flag to be removed, got %v", checks.HardFlags)
		}
		if !slices.Contains(checks.HardFlags, "item_asing_perlu_cek") {
			t.Fatalf("expected item_asing_perlu_cek to be preserved, got %v", checks.HardFlags)
		}
		diff.ID = "row-1"
		line := FormatRecheckDiff(diff)
		if !strings.Contains(line, "row-1 | NONE -> EXCLUDED |") {
			t.Fatalf("unexpected diff format: %q", line)
		}
	})

	t.Run("unchanged row reports Changed=false", func(t *testing.T) {
		receipt := ExtractedReceipt{
			DocType:      "NOTA_BELI",
			SupplierName: "TB Maju",
			PurchaseDate: "2026-12-20",
			TaxMode:      "EXCLUDED",
			SubtotalDPP:  "100.000",
			PPNAmount:    "11.000",
			GrandTotal:   "111.000",
			Items: []ExtractedLineItem{
				{RawName: "Cat", Qty: 2, UnitPrice: "50.000", LineSubtotal: "100.000"},
			},
		}
		raw, _ := json.Marshal(receipt)
		_, diff, err := RecheckExtractionRow(raw, "EXCLUDED", []byte(`[]`))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if diff.Changed {
			t.Fatalf("expected diff.Changed=false, got %+v", diff)
		}
	})
}

package purchases

import (
	"encoding/json"
	"math"
	"slices"
	"testing"
)

func TestParseAmount(t *testing.T) {
	cases := []struct {
		in   any
		want float64
		ok   bool
	}{
		{"60.000", 60000, true},
		{"60,000", 60000, true},
		{"Rp 1.250.000,50", 1250000.50, true},
		{"(50.000)", -50000, true},
		{json.Number("4003000"), 4003000, true},
		{12500.5, 12500.5, true},
		{"", 0, false},
		{nil, 0, false},
	}
	for _, tc := range cases {
		got, ok := ParseAmount(tc.in)
		if ok != tc.ok {
			t.Fatalf("ParseAmount(%v) ok=%v, want %v", tc.in, ok, tc.ok)
		}
		if ok && math.Abs(got-tc.want) > 0.001 {
			t.Fatalf("ParseAmount(%v)=%v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestValidateExtraction_ExcludedWithDiscount(t *testing.T) {
	r := ExtractedReceipt{
		DocType:       "NOTA_BELI",
		SupplierName:  "TB Maju Jaya",
		PurchaseDate:  "2026-12-20",
		TaxMode:       "EXCLUDED",
		SubtotalDPP:   "90.000",
		DiscountTotal: "10.000",
		PPNAmount:     "9.900",
		GrandTotal:    "99.900",
		Items: []ExtractedLineItem{
			{RawName: "Cat Avian 1 kg", Qty: 2, UnitPrice: "50.000", LineSubtotal: "100.000"},
		},
	}
	res := ValidateExtraction(r)
	if len(res.HardFlags) != 0 {
		t.Fatalf("expected no hard flags, got %v", res.HardFlags)
	}
	hpp := ComputeEffectiveHPP(50000, r)
	if hpp <= 50000 {
		t.Fatalf("expected HPP to include PPN for true EXCLUDED receipt, got %v", hpp)
	}
}

func TestValidateExtraction_IncludedWithDPPFooterAndAntiDoublePPN(t *testing.T) {
	// Pola 16.46.41: harga baris sudah termasuk PPN, footer mencantumkan DPP+PPN.
	r := ExtractedReceipt{
		DocType:      "NOTA_BELI",
		SupplierName: "PT Sumber Makmur",
		PurchaseDate: "2026-12-20",
		TaxMode:      "INCLUDED",
		SubtotalDPP:  "900.901",
		PPNAmount:    "99.099",
		GrandTotal:   "1.000.000",
		Items: []ExtractedLineItem{
			{RawName: "Semen Tiga Roda", Qty: 10, UnitPrice: "100.000", LineSubtotal: "1.000.000"},
		},
	}
	res := ValidateExtraction(r)
	if len(res.HardFlags) != 0 {
		t.Fatalf("expected no hard flags for INCLUDED with DPP+PPN footer, got %v", res.HardFlags)
	}

	// Guard anti-dobel PPN: bahkan jika AI salah melabeli EXCLUDED padahal sum(lines)==grand_total.
	rWrongTax := r
	rWrongTax.TaxMode = "EXCLUDED"
	resWrong := ValidateExtraction(rWrongTax)
	if !slices.Contains(resWrong.HardFlags, "konflik_pajak_excluded_vs_included") {
		t.Fatalf("expected konflik_pajak_excluded_vs_included, got %v", resWrong.HardFlags)
	}
	if hpp := ComputeEffectiveHPP(100000, rWrongTax); hpp != 100000 {
		t.Fatalf("anti-double-PPN guard failed: got %v, want 100000", hpp)
	}
}

func TestValidateExtraction_StrictRp5ToleranceOn4MReceipt(t *testing.T) {
	r := ExtractedReceipt{
		DocType:      "NOTA_BELI",
		SupplierName: "UD Sentosa",
		PurchaseDate: "2026-12-20",
		TaxMode:      "NONE",
		GrandTotal:   "4.003.000",
		Items: []ExtractedLineItem{
			{RawName: "Besi Beton 10mm", Qty: 40, UnitPrice: "100.000", LineSubtotal: "4.000.000"},
		},
	}
	res := ValidateExtraction(r)
	if !slices.Contains(res.HardFlags, "aritmatika_total_tidak_cocok") {
		t.Fatalf("expected Rp 3.000 diff on 4M receipt to be flagged, got %v", res.HardFlags)
	}
}

func TestValidateExtraction_SupplierLeakAndMissingGrandTotal(t *testing.T) {
	for _, leak := range []string{"Aren", "Onen", "Oren Berkah"} {
		res := ValidateExtraction(ExtractedReceipt{
			DocType:      "NOTA_BELI",
			SupplierName: leak,
			PurchaseDate: "20/12/26",
		})
		if !slices.Contains(res.HardFlags, "supplier_mirip_nama_pembeli") {
			t.Fatalf("expected supplier_mirip_nama_pembeli for %q, got %v", leak, res.HardFlags)
		}
		if !slices.Contains(res.HardFlags, "grand_total_kosong") {
			t.Fatalf("expected grand_total_kosong, got %v", res.HardFlags)
		}
		if !slices.Contains(res.HardFlags, "tahun_2_digit") {
			t.Fatalf("expected tahun_2_digit, got %v", res.HardFlags)
		}
	}
}

func TestValidateExtraction_SuratJalanWithPricesStillChecked(t *testing.T) {
	r := ExtractedReceipt{
		DocType:      "SURAT_JALAN",
		SupplierName: "CV Karya",
		GrandTotal:   "500.000",
		Items: []ExtractedLineItem{
			{RawName: "Paku 5cm", Qty: 10, UnitPrice: "20.000", LineSubtotal: "250.000"},
		},
	}
	res := ValidateExtraction(r)
	if !slices.Contains(res.HardFlags, "aritmatika_baris_tidak_cocok") {
		t.Fatalf("expected line math check on SURAT_JALAN with prices, got %v", res.HardFlags)
	}
}

func TestNormalizeAliasKey_PreservesWeights(t *testing.T) {
	if got := NormalizeAliasKey("Boto 1 kg"); got != "boto 1kg" {
		t.Fatalf("got %q, want %q", got, "boto 1kg")
	}
	if got := NormalizeAliasKey("BOYO 1,5KG"); got != "boyo 1.5kg" {
		t.Fatalf("got %q, want %q", got, "boyo 1.5kg")
	}
	sim := tokenSimilarity(tokenizeForMatch("boto 1 kg"), tokenizeForMatch("BOYO 1,5KG"))
	if sim >= 0.40 {
		t.Fatalf("expected boto 1 kg vs BOYO 1,5KG to have low similarity, got %v", sim)
	}
}

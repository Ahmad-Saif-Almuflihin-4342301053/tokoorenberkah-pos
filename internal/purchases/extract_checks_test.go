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
		{json.Number("1.250"), 1.25, true},
		{json.Number("0.500"), 0.5, true},
		{json.Number("24.485"), 24.485, true},
		{"0.500", 0.5, true},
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
	// net=100000, disc=10000, ppn=9900 -> eff=99900 -> per unit=49950
	if math.Abs(hpp-49950) > 0.01 {
		t.Fatalf("expected HPP=49950 (proportional disc+PPN), got %v", hpp)
	}
	effItems := ComputeReceiptEffectiveHPP(r)
	if len(effItems) != 1 || effItems[0].EffectiveUnitHPP == nil || math.Abs(*effItems[0].EffectiveUnitHPP-49950) > 0.01 {
		t.Fatalf("ComputeReceiptEffectiveHPP unexpected: %+v", effItems)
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
	sim := HybridScore("boto 1 kg", "BOYO 1,5KG", "", "")
	if sim >= 0.65 {
		t.Fatalf("expected boto 1 kg vs BOYO 1,5KG not to auto-match (<0.65), got %v", sim)
	}
}

func TestValidateExtraction_UnreadableEmptyAndExtraCharges(t *testing.T) {
	// Empty items must not silently pass.
	emptyRes := ValidateExtraction(ExtractedReceipt{DocType: "NOTA_BELI", TaxMode: "NONE", GrandTotal: 10000})
	if !slices.Contains(emptyRes.HardFlags, "item_kosong") {
		t.Fatalf("expected item_kosong, got %v", emptyRes.HardFlags)
	}

	// Unreadable item must emit baris_tidak_terbaca.
	unrRes := ValidateExtraction(ExtractedReceipt{
		DocType:    "NOTA_BELI",
		TaxMode:    "NONE",
		GrandTotal: 10000,
		Items:      []ExtractedLineItem{{RawName: "Buram", Unreadable: true}},
	})
	if !slices.Contains(unrRes.HardFlags, "baris_tidak_terbaca") {
		t.Fatalf("expected baris_tidak_terbaca, got %v", unrRes.HardFlags)
	}

	// Negative line_discount must use math.Abs and extra_charges (ongkir/materai) must be accepted.
	okRes := ValidateExtraction(ExtractedReceipt{
		DocType:      "NOTA_BELI",
		SupplierName: "PT Bukit Inti",
		TaxMode:      "NONE",
		GrandTotal:   105000,
		ExtraCharges: []ExtractedExtraCharge{{Label: "Materai", Amount: 10000}},
		Items: []ExtractedLineItem{
			{RawName: "Margarine", Qty: 2, UnitPrice: 50000, LineDiscount: -5000, LineSubtotal: 95000},
		},
	})
	if len(okRes.HardFlags) != 0 {
		t.Fatalf("expected 0 flags with abs(discount) and extra_charges, got %v", okRes.HardFlags)
	}
}

func TestHybridScore_TypoShapeCodeAndPackagingCats(t *testing.T) {
	// Typo tolerance: margarin vs margarine
	if sc := HybridScore("margarin dus", "Margarine Blueband", "SKU-1", ""); sc < 0.40 {
		t.Fatalf("expected typo tolerance for margarin vs margarine, got %v", sc)
	}
	// Alias match
	if sc := HybridScore("opp 18x30", "Plastik Bening", "SKU-2", "OPP 18x30"); sc < 0.65 {
		t.Fatalf("expected high score via alias + SHAPE_CODE 18x30, got %v", sc)
	}
	// SHAPE_CODE mismatch R5 vs R6
	r5Match := HybridScore("dus r5", "Dus Kue R5", "", "")
	r6Match := HybridScore("dus r5", "Dus Kue R6", "", "")
	if r5Match <= r6Match {
		t.Fatalf("expected R5 (%v) > R6 (%v)", r5Match, r6Match)
	}
	// PACKAGING_CATS penalty: mika vs kresek
	sameCat := HybridScore("mika 18x18", "Mika Kue 18x18", "", "")
	diffCat := HybridScore("mika 18x18", "Kresek 18x18", "", "")
	if sameCat <= diffCat {
		t.Fatalf("expected same packaging cat (%v) > different cat (%v)", sameCat, diffCat)
	}
}

func TestValidateExtraction_AutoCorrectTaxMode(t *testing.T) {
	t.Run("Tipe A salah label NONE dikoreksi ke EXCLUDED", func(t *testing.T) {
		r := ExtractedReceipt{
			DocType:      "NOTA_BELI",
			SupplierName: "PT Puji Surya Indah",
			PurchaseDate: "2026-12-20",
			TaxMode:      "NONE",
			SubtotalDPP:  "1.000.000",
			PPNAmount:    "110.000",
			GrandTotal:   "1.110.000",
			Items: []ExtractedLineItem{
				{RawName: "Tepung Terigu", Qty: 10, UnitPrice: "100.000", LineSubtotal: "1.000.000"},
			},
		}
		res := ValidateExtraction(r)
		if res.TaxMode != "EXCLUDED" {
			t.Fatalf("expected TaxMode=EXCLUDED, got %q", res.TaxMode)
		}
		if slices.Contains(res.HardFlags, "ppn_terdeteksi_tax_mode_belum_jelas") {
			t.Fatalf("expected no ppn_terdeteksi_tax_mode_belum_jelas flag, got %v", res.HardFlags)
		}
	})

	t.Run("Tipe C salah label EXCLUDED dikoreksi ke INCLUDED", func(t *testing.T) {
		r := ExtractedReceipt{
			DocType:      "NOTA_BELI",
			SupplierName: "CV Jafas",
			PurchaseDate: "2026-12-20",
			TaxMode:      "EXCLUDED",
			SubtotalDPP:  "900.901",
			PPNAmount:    "99.099",
			GrandTotal:   "1.000.000",
			Items: []ExtractedLineItem{
				{RawName: "Gula Pasir", Qty: 10, UnitPrice: "100.000", LineSubtotal: "1.000.000"},
			},
		}
		res := ValidateExtraction(r)
		if res.TaxMode != "INCLUDED" {
			t.Fatalf("expected TaxMode=INCLUDED, got %q", res.TaxMode)
		}
		if !slices.Contains(res.HardFlags, "konflik_pajak_excluded_vs_included") {
			t.Fatalf("expected konflik_pajak_excluded_vs_included flag, got %v", res.HardFlags)
		}
	})

	t.Run("Tipe B PPN 12% DPP 11/12 tetap EXCLUDED dan HPP proporsional", func(t *testing.T) {
		// Subtotal=1.200.000, DPP 11/12=1.100.000, PPN 12% dari DPP=132.000, GrandTotal=1.332.000
		r := ExtractedReceipt{
			DocType:      "NOTA_BELI",
			SupplierName: "PT Bahan Kue Nusantara",
			PurchaseDate: "2026-12-20",
			TaxMode:      "EXCLUDED",
			SubtotalDPP:  "1.200.000",
			PPNAmount:    "132.000",
			GrandTotal:   "1.332.000",
			Items: []ExtractedLineItem{
				{RawName: "Mentega", Qty: 10, UnitPrice: "80.000", LineSubtotal: "800.000"},
				{RawName: "Cokelat", Qty: 4, UnitPrice: "100.000", LineSubtotal: "400.000"},
			},
		}
		res := ValidateExtraction(r)
		if res.TaxMode != "EXCLUDED" {
			t.Fatalf("expected TaxMode=EXCLUDED, got %q", res.TaxMode)
		}
		if len(res.HardFlags) != 0 {
			t.Fatalf("expected no hard flags, got %v", res.HardFlags)
		}
		eff := ComputeReceiptEffectiveHPP(r)
		if len(eff) != 2 {
			t.Fatalf("expected 2 effective items, got %d", len(eff))
		}
		// Item 1: 800.000 + (800/1200)*132.000 = 888.000 -> per unit 88.800
		if math.Abs(eff[0].EffectiveLineTotal-888000) > 0.01 || eff[0].EffectiveUnitHPP == nil || math.Abs(*eff[0].EffectiveUnitHPP-88800) > 0.01 {
			t.Fatalf("item 1 HPP mismatch: %+v", eff[0])
		}
		// Item 2: 400.000 + (400/1200)*132.000 = 444.000 -> per unit 111.000
		if math.Abs(eff[1].EffectiveLineTotal-444000) > 0.01 || eff[1].EffectiveUnitHPP == nil || math.Abs(*eff[1].EffectiveUnitHPP-111000) > 0.01 {
			t.Fatalf("item 2 HPP mismatch: %+v", eff[1])
		}
	})
}

func TestValidateExtraction_PackQtyWithPerUnitPrice(t *testing.T) {
	t.Run("1 ZAK x 46000 per kg = 1150000 dan 2 DUS x 147 per pcs = 294000 lolos tanpa false positive", func(t *testing.T) {
		r := ExtractedReceipt{
			DocType:      "NOTA_BELI",
			SupplierName: "Toko Sumber Jaya",
			PurchaseDate: "2026-12-05",
			TaxMode:      "NONE",
			GrandTotal:   "1.444.000",
			Items: []ExtractedLineItem{
				{RawName: "WIJEN KLAPA 25 KG", Qty: 1, Unit: "ZAK", UnitPrice: "46.000", LineSubtotal: "1.150.000"},
				{RawName: "CUP 1000 PCS", Qty: 2, Unit: "DUS", UnitPrice: "147", LineSubtotal: "294.000"},
			},
		}
		res := ValidateExtraction(r)
		if slices.Contains(res.HardFlags, "aritmatika_baris_tidak_cocok") {
			t.Fatalf("expected pack multiple to pass without aritmatika_baris_tidak_cocok, got %v", res.HardFlags)
		}
		if len(res.HardFlags) != 0 {
			t.Fatalf("expected no hard flags, got %v", res.HardFlags)
		}
	})

	t.Run("selisih OCR nyata bukan kelipatan bulat tetap kena aritmatika_baris_tidak_cocok", func(t *testing.T) {
		r := ExtractedReceipt{
			DocType:      "NOTA_BELI",
			SupplierName: "Toko Sumber Jaya",
			PurchaseDate: "2026-12-05",
			TaxMode:      "NONE",
			GrandTotal:   "854.050",
			Items: []ExtractedLineItem{
				// 34.250 * 25 = 856.250, bukan 854.050 (selisih 2.200) -> wajib tetap kena flag
				{RawName: "IJO KPS CMR SE 25 KG", Qty: 1, Unit: "ZAK", UnitPrice: "34.250", LineSubtotal: "854.050"},
			},
		}
		res := ValidateExtraction(r)
		if !slices.Contains(res.HardFlags, "aritmatika_baris_tidak_cocok") {
			t.Fatalf("expected aritmatika_baris_tidak_cocok for non-multiple OCR error, got %v", res.HardFlags)
		}
	})
}

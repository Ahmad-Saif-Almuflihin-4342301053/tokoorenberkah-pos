package purchases

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// AmountTolerance is the strict IDR arithmetic tolerance (Rp 5).
const AmountTolerance = 5.0

// ExtractedReceipt represents the structured JSON returned by the Vision AI model.
type ExtractedReceipt struct {
	DocType              string              `json:"doc_type"`
	MultiReceiptDetected bool                `json:"multi_receipt_detected"`
	SupplierName         string              `json:"supplier_name"`
	InvoiceNumber        string              `json:"invoice_number"`
	PurchaseDate         string              `json:"purchase_date"`
	PaymentStatus        string              `json:"payment_status"`
	TaxMode              string              `json:"tax_mode"`
	SubtotalDPP          any                 `json:"subtotal_dpp"`
	DiscountTotal        any                 `json:"discount_total"`
	PPNAmount            any                 `json:"ppn_amount"`
	Rounding             any                 `json:"rounding"`
	GrandTotal           any                 `json:"grand_total"`
	Items                []ExtractedLineItem `json:"items"`
	Notes                []string            `json:"notes"`
}

// ExtractedLineItem represents a single line item extracted from a receipt.
type ExtractedLineItem struct {
	RawName      string `json:"raw_name"`
	Qty          any    `json:"qty"`
	Unit         string `json:"unit"`
	UnitPrice    any    `json:"unit_price"`
	LineDiscount any    `json:"line_discount"`
	LineSubtotal any    `json:"line_subtotal"`
	Unreadable   bool   `json:"unreadable"`
}

// CheckResult holds deterministic validation flags and parsed summary amounts.
type CheckResult struct {
	HardFlags     []string
	TaxMode       string
	SubtotalDPP   *float64
	DiscountTotal *float64
	PPNAmount     *float64
	Rounding      *float64
	GrandTotal    *float64
}

var (
	reTwoDigitYear = regexp.MustCompile(`^\d{1,2}[/\-.]\d{1,2}[/\-.]\d{2}$`)
	buyerLeakNames = []string{"oren", "orent", "onen", "aren", "oren berkah", "gren berkah"}
)

// ParseAmount parses IDR formatted numbers, json.Number, or floats without silent repair.
func ParseAmount(v any) (float64, bool) {
	if v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	case float32:
		f := float64(n)
		return f, !math.IsNaN(f) && !math.IsInf(f, 0)
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		return parseAmountString(n.String())
	case string:
		return parseAmountString(n)
	default:
		return 0, false
	}
}

func parseAmountString(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	neg := false
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		neg = true
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	s = stripCurrencyPrefix(s)
	if strings.HasPrefix(s, "-") {
		neg = !neg
		s = strings.TrimSpace(s[1:])
	}
	normalized := normalizeNumericSeparators(s)
	val, err := strconv.ParseFloat(normalized, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, false
	}
	if neg {
		val = -val
	}
	return val, true
}

func stripCurrencyPrefix(s string) string {
	s = strings.TrimSpace(s)
	lower := strings.ToLower(s)
	for _, prefix := range []string{"rp.", "rp", "idr"} {
		if strings.HasPrefix(lower, prefix) {
			s = strings.TrimSpace(s[len(prefix):])
			break
		}
	}
	return strings.ReplaceAll(s, " ", "")
}

func normalizeNumericSeparators(s string) string {
	dots := strings.Count(s, ".")
	commas := strings.Count(s, ",")
	if dots > 0 && commas > 0 {
		if strings.LastIndex(s, ",") > strings.LastIndex(s, ".") {
			return strings.ReplaceAll(strings.ReplaceAll(s, ".", ""), ",", ".")
		}
		return strings.ReplaceAll(s, ",", "")
	}
	if dots > 1 {
		return strings.ReplaceAll(s, ".", "")
	}
	if commas > 1 {
		return strings.ReplaceAll(s, ",", "")
	}
	if dots == 1 {
		if parts := strings.Split(s, "."); len(parts[1]) == 3 {
			return parts[0] + parts[1]
		}
		return s
	}
	if commas == 1 {
		if parts := strings.Split(s, ","); len(parts[1]) == 3 {
			return parts[0] + parts[1]
		}
		return strings.ReplaceAll(s, ",", ".")
	}
	return s
}

func parseOptAmount(v any) *float64 {
	val, ok := ParseAmount(v)
	if !ok {
		return nil
	}
	return &val
}

// NormalizeTaxMode clamps tax_mode to the allowed DB CHECK values.
func NormalizeTaxMode(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "NONE", "INCLUDED", "EXCLUDED", "UNKNOWN":
		return strings.ToUpper(strings.TrimSpace(raw))
	default:
		return "UNKNOWN"
	}
}

// ValidateExtraction runs deterministic arithmetic, tax, and anomaly checks on AI output.
func ValidateExtraction(r ExtractedReceipt) CheckResult {
	res := CheckResult{
		HardFlags:     make([]string, 0),
		TaxMode:       NormalizeTaxMode(r.TaxMode),
		SubtotalDPP:   parseOptAmount(r.SubtotalDPP),
		DiscountTotal: parseOptAmount(r.DiscountTotal),
		PPNAmount:     parseOptAmount(r.PPNAmount),
		Rounding:      parseOptAmount(r.Rounding),
		GrandTotal:    parseOptAmount(r.GrandTotal),
	}

	if r.MultiReceiptDetected {
		res.HardFlags = appendUniqueFlag(res.HardFlags, "multi_receipt_detected")
	}
	if isBuyerLeakSupplier(r.SupplierName) {
		res.HardFlags = appendUniqueFlag(res.HardFlags, "supplier_mirip_nama_pembeli")
	}
	if isTwoDigitYear(r.PurchaseDate) {
		res.HardFlags = appendUniqueFlag(res.HardFlags, "tahun_2_digit")
	}
	docType := strings.ToUpper(strings.TrimSpace(r.DocType))
	if (docType == "" || docType == "NOTA_BELI") && res.GrandTotal == nil {
		res.HardFlags = appendUniqueFlag(res.HardFlags, "grand_total_kosong")
	}

	sumLines, hasLines, lineErr := validateLineItems(r.Items)
	if lineErr {
		res.HardFlags = appendUniqueFlag(res.HardFlags, "aritmatika_baris_tidak_cocok")
	}
	for _, f := range validateSummaryMath(res, sumLines, hasLines) {
		res.HardFlags = appendUniqueFlag(res.HardFlags, f)
	}
	return res
}

func validateLineItems(items []ExtractedLineItem) (float64, bool, bool) {
	var sum float64
	hasSubtotals := false
	mismatch := false

	for _, it := range items {
		if it.Unreadable {
			continue
		}
		sub, hasSub := ParseAmount(it.LineSubtotal)
		if hasSub {
			sum += sub
			hasSubtotals = true
		}
		qty, hasQty := ParseAmount(it.Qty)
		price, hasPrice := ParseAmount(it.UnitPrice)
		if hasQty && hasPrice && hasSub {
			disc, _ := ParseAmount(it.LineDiscount)
			expected := qty*price - disc
			if math.Abs(expected-sub) > AmountTolerance {
				mismatch = true
			}
		}
	}
	return sum, hasSubtotals, mismatch
}

func validateSummaryMath(res CheckResult, sumLines float64, hasLines bool) []string {
	if res.GrandTotal == nil || !hasLines {
		return nil
	}
	base := sumLines - floatOrZero(res.DiscountTotal) + floatOrZero(res.Rounding)
	ppn := floatOrZero(res.PPNAmount)
	matchesBase := math.Abs(base-*res.GrandTotal) <= AmountTolerance
	matchesWithPPN := ppn > 0 && math.Abs((base+ppn)-*res.GrandTotal) <= AmountTolerance

	var flags []string
	if flag := detectTaxConflict(res.TaxMode, ppn, matchesBase, matchesWithPPN); flag != "" {
		flags = append(flags, flag)
	}
	if !matchesBase && !matchesWithPPN {
		flags = append(flags, "aritmatika_total_tidak_cocok")
	}
	return flags
}

func detectTaxConflict(taxMode string, ppn float64, matchesBase, matchesWithPPN bool) string {
	if ppn <= 0 || matchesBase == matchesWithPPN {
		return ""
	}
	if taxMode == "EXCLUDED" && matchesBase {
		return "konflik_pajak_excluded_vs_included"
	}
	if taxMode == "INCLUDED" && matchesWithPPN {
		return "konflik_pajak_included_vs_excluded"
	}
	return ""
}

// ComputeEffectiveHPP computes unit HPP with an anti-double-PPN guard.
// It refuses to add PPN when sum(line_subtotal) - discount + rounding already equals grand_total.
func ComputeEffectiveHPP(unitPrice float64, r ExtractedReceipt) float64 {
	if NormalizeTaxMode(r.TaxMode) != "EXCLUDED" {
		return unitPrice
	}
	ppn, hasPPN := ParseAmount(r.PPNAmount)
	if !hasPPN || ppn <= 0 {
		return unitPrice
	}
	sumLines, hasLines, _ := validateLineItems(r.Items)
	if !hasLines || sumLines <= 0 {
		return unitPrice
	}
	disc, _ := ParseAmount(r.DiscountTotal)
	rounding, _ := ParseAmount(r.Rounding)
	if gt, hasGT := ParseAmount(r.GrandTotal); hasGT {
		if math.Abs((sumLines-disc+rounding)-gt) <= AmountTolerance {
			return unitPrice
		}
	}
	return unitPrice * (1.0 + ppn/sumLines)
}

func isBuyerLeakSupplier(name string) bool {
	norm := strings.ToLower(strings.TrimSpace(name))
	if norm == "" {
		return false
	}
	for _, candidate := range buyerLeakNames {
		if norm == candidate || strings.Contains(norm, candidate) {
			return true
		}
	}
	return false
}

func isTwoDigitYear(dateStr string) bool {
	return reTwoDigitYear.MatchString(strings.TrimSpace(dateStr))
}

func floatOrZero(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func appendUniqueFlag(flags []string, flag string) []string {
	for _, f := range flags {
		if f == flag {
			return flags
		}
	}
	return append(flags, flag)
}

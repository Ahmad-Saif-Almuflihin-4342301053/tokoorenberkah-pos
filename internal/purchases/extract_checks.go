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

// ExtractedExtraCharge represents non-item charges/deductions (ongkir, materai, retur, DP).
type ExtractedExtraCharge struct {
	Label  string `json:"label"`
	Amount any    `json:"amount"`
}

// ExtractedReceipt represents the structured JSON returned by the Vision AI model.
type ExtractedReceipt struct {
	DocType              string                 `json:"doc_type"`
	DocRole              string                 `json:"doc_role,omitempty"`
	MultiReceiptDetected bool                   `json:"multi_receipt_detected"`
	SupplierName         string                 `json:"supplier_name"`
	InvoiceNumber        string                 `json:"invoice_number"`
	PurchaseDate         string                 `json:"purchase_date"`
	PaymentStatus        string                 `json:"payment_status"`
	TaxMode              string                 `json:"tax_mode"`
	PPNRate              any                    `json:"ppn_rate,omitempty"`
	SubtotalDPP          any                    `json:"subtotal_dpp"`
	DiscountTotal        any                    `json:"discount_total"`
	PPNAmount            any                    `json:"ppn_amount"`
	Rounding             any                    `json:"rounding"`
	GrandTotal           any                    `json:"grand_total"`
	ExtraCharges         []ExtractedExtraCharge `json:"extra_charges,omitempty"`
	ExtraMetadata        map[string]any         `json:"extra_metadata,omitempty"`
	PageNumbers          []int                  `json:"page_numbers,omitempty"`
	Items                []ExtractedLineItem    `json:"items"`
	Documents            []ExtractedReceipt     `json:"documents,omitempty"`
	Notes                []string               `json:"notes"`
}

// UnmarshalJSON accepts both canonical Go field names and nota-eval field names
// (supplier, invoice_no, date, needs_review_reasons).
func (r *ExtractedReceipt) UnmarshalJSON(data []byte) error {
	type alias ExtractedReceipt
	type wire struct {
		alias
		Supplier           string   `json:"supplier"`
		InvoiceNo          string   `json:"invoice_no"`
		Date               string   `json:"date"`
		NeedsReviewReasons []string `json:"needs_review_reasons"`
	}
	var w wire
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	if err := dec.Decode(&w); err != nil {
		return err
	}
	*r = ExtractedReceipt(w.alias)
	if strings.TrimSpace(r.SupplierName) == "" && strings.TrimSpace(w.Supplier) != "" {
		r.SupplierName = w.Supplier
	}
	if strings.TrimSpace(r.InvoiceNumber) == "" && strings.TrimSpace(w.InvoiceNo) != "" {
		r.InvoiceNumber = w.InvoiceNo
	}
	if strings.TrimSpace(r.PurchaseDate) == "" && strings.TrimSpace(w.Date) != "" {
		r.PurchaseDate = w.Date
	}
	if len(r.Notes) == 0 && len(w.NeedsReviewReasons) > 0 {
		r.Notes = w.NeedsReviewReasons
	}
	return nil
}

// ExtractedLineItem represents a single line item extracted from a receipt.
type ExtractedLineItem struct {
	RawName         string `json:"raw_name"`
	Qty             any    `json:"qty"`
	Unit            string `json:"unit"`
	UnitPrice       any    `json:"unit_price"`
	LineDiscount    any    `json:"line_discount"`
	DiscountPercent any    `json:"discount_percent,omitempty"`
	LineSubtotal    any    `json:"line_subtotal"`
	IsBonus         bool   `json:"is_bonus,omitempty"`
	Unreadable      bool   `json:"unreadable"`
	Note            string `json:"note,omitempty"`
	SourcePage      int    `json:"source_page,omitempty"`
}

// EffectiveItemHPP holds proportional post-discount & post-PPN HPP for one line item.
type EffectiveItemHPP struct {
	RawName            string   `json:"raw_name"`
	Qty                *float64 `json:"qty"`
	Unit               string   `json:"unit"`
	EffectiveLineTotal float64  `json:"effective_line_total"`
	EffectiveUnitHPP   *float64 `json:"effective_unit_hpp"`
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
	reBuyerLeak    = regexp.MustCompile(`(?i)\b(oren|orent|onen|aren|oren\s*berkah|gren\s*berkah)\b`)
)

func isFinite(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

// ParseAmount parses IDR formatted strings, json.Number, or floats without silent repair.
// For json.Number (native JSON numbers), dots are always decimal points per RFC 8259.
func ParseAmount(v any) (float64, bool) {
	if v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return n, isFinite(n)
	case float32:
		f := float64(n)
		return f, isFinite(f)
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := strconv.ParseFloat(strings.TrimSpace(n.String()), 64)
		return f, err == nil && isFinite(f)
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
		return normalizeSingleSeparator(s, ".", false)
	}
	if commas == 1 {
		return normalizeSingleSeparator(s, ",", true)
	}
	return s
}

func normalizeSingleSeparator(s, sep string, replaceWithDot bool) string {
	parts := strings.Split(s, sep)
	// Never treat "0.500" as thousands separator; only treat non-zero integer part + 3 digits as IDR thousands.
	if len(parts[1]) == 3 && parts[0] != "" && parts[0] != "0" {
		return parts[0] + parts[1]
	}
	if replaceWithDot {
		return strings.ReplaceAll(s, sep, ".")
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

	docType, stopEarly := validateHeaderFlags(r, &res)
	if stopEarly {
		return res
	}

	sumLines, hasLines, lineFlags := validateLineItems(r.Items, docType)
	res.HardFlags = appendUniqueFlags(res.HardFlags, lineFlags)

	extraSum := sumExtraCharges(r.ExtraCharges)
	res.HardFlags = appendUniqueFlags(res.HardFlags, reconcileTaxMode(&res, sumLines, hasLines, extraSum))
	res.HardFlags = appendUniqueFlags(res.HardFlags, validateSummaryMath(res, sumLines, hasLines, extraSum))
	return res
}

func validateHeaderFlags(r ExtractedReceipt, res *CheckResult) (string, bool) {
	validateMetadataFlags(r, res)

	docType := strings.ToUpper(strings.TrimSpace(r.DocType))
	if isNonStandardDocType(docType) {
		res.HardFlags = appendUniqueFlag(res.HardFlags, "dokumen_non_standar:"+docType)
		hasPrices := floatOrZero(res.GrandTotal) > 0 || anyItemHasPrice(r.Items)
		if docType != "UNKNOWN" && !hasPrices {
			return docType, true
		}
	}

	if len(r.Items) == 0 {
		res.HardFlags = appendUniqueFlag(res.HardFlags, "item_kosong")
	}
	if isNotaBeli(docType) && res.GrandTotal == nil {
		res.HardFlags = appendUniqueFlag(res.HardFlags, "grand_total_kosong")
	}
	return docType, false
}

func validateMetadataFlags(r ExtractedReceipt, res *CheckResult) {
	if r.MultiReceiptDetected || len(r.Documents) > 1 {
		res.HardFlags = appendUniqueFlag(res.HardFlags, "multi_receipt_detected")
	}
	if isBuyerLeakSupplier(r.SupplierName) {
		res.HardFlags = appendUniqueFlag(res.HardFlags, "supplier_mirip_nama_pembeli")
	}
	if isTwoDigitYear(r.PurchaseDate) {
		res.HardFlags = appendUniqueFlag(res.HardFlags, "tahun_2_digit")
	}
}

func isNonStandardDocType(docType string) bool {
	switch docType {
	case "SURAT_JALAN", "KONSINYASI", "PELUNASAN", "RETUR", "BIAYA", "OPERASIONAL", "LAINNYA", "UNKNOWN":
		return true
	default:
		return false
	}
}

func isNotaBeli(docType string) bool {
	return docType == "" || docType == "NOTA_BELI"
}

func appendUniqueFlags(dst, src []string) []string {
	for _, f := range src {
		dst = appendUniqueFlag(dst, f)
	}
	return dst
}

func anyItemHasPrice(items []ExtractedLineItem) bool {
	for _, it := range items {
		if sub, ok := ParseAmount(it.LineSubtotal); ok && sub > 0 {
			return true
		}
	}
	return false
}

func sumExtraCharges(charges []ExtractedExtraCharge) float64 {
	var total float64
	for _, c := range charges {
		if amt, ok := ParseAmount(c.Amount); ok {
			total += amt
		}
	}
	return total
}

func validateLineItems(items []ExtractedLineItem, docType string) (float64, bool, []string) {
	var sum float64
	hasSubtotals := false
	allHaveSubtotals := len(items) > 0
	var flags []string

	for _, it := range items {
		if it.Unreadable {
			flags = appendUniqueFlag(flags, "baris_tidak_terbaca")
			allHaveSubtotals = false
			continue
		}
		sub, hasSub := ParseAmount(it.LineSubtotal)
		if hasSub {
			sum += sub
			hasSubtotals = true
			if !lineArithmeticMatches(it, sub) {
				flags = appendUniqueFlag(flags, "aritmatika_baris_tidak_cocok")
			}
			continue
		}
		allHaveSubtotals = false
		if isNotaBeli(docType) {
			flags = appendUniqueFlag(flags, "baris_subtotal_kosong")
		}
	}
	return sum, hasSubtotals && allHaveSubtotals, flags
}

func lineArithmeticMatches(it ExtractedLineItem, sub float64) bool {
	qty, hasQty := ParseAmount(it.Qty)
	price, hasPrice := ParseAmount(it.UnitPrice)
	if !hasQty || !hasPrice {
		return true
	}
	disc, _ := ParseAmount(it.LineDiscount)
	expected := qty*price - math.Abs(disc)
	if math.Abs(expected-sub) <= AmountTolerance {
		return true
	}
	// Kasus 1 kolom qty kemasan besar (mis. 1 ZAK / 2 DUS) × harga per eceran (kg/pcs):
	// izinkan bila line_subtotal merupakan kelipatan bulat (isi kemasan 2..10000) dari expected.
	if expected > 0 && sub > expected {
		rounded := math.Round(sub / expected)
		if rounded >= 2 && rounded <= 10000 && math.Abs(expected*rounded-sub) <= AmountTolerance {
			return true
		}
	}
	return false
}

func reconcileTaxMode(res *CheckResult, sumLines float64, hasLines bool, extraSum float64) []string {
	ppn := floatOrZero(res.PPNAmount)
	if ppn <= 0 || res.GrandTotal == nil {
		return nil
	}
	disc := math.Abs(floatOrZero(res.DiscountTotal))
	netAdj := sumLines - disc + floatOrZero(res.Rounding) + extraSum
	gt := *res.GrandTotal

	switch res.TaxMode {
	case "EXCLUDED":
		if hasLines && closeAmount(netAdj, gt) {
			res.TaxMode = "INCLUDED"
			return []string{"konflik_pajak_excluded_vs_included"}
		}
	case "NONE", "UNKNOWN":
		if matchesExcludedMath(res, sumLines, disc, netAdj, ppn, hasLines) {
			res.TaxMode = "EXCLUDED"
		} else if hasLines && closeAmount(netAdj, gt) {
			res.TaxMode = "INCLUDED"
		}
	case "INCLUDED":
		if isIncludedActuallyExcluded(hasLines, netAdj, ppn, gt) {
			res.TaxMode = "EXCLUDED"
			return []string{"konflik_pajak_included_vs_excluded"}
		}
	}
	return nil
}

func isIncludedActuallyExcluded(hasLines bool, netAdj, ppn, gt float64) bool {
	return hasLines && closeAmount(netAdj+ppn, gt) && !closeAmount(netAdj, gt)
}

func matchesExcludedMath(res *CheckResult, sumLines, disc, netAdj, ppn float64, hasLines bool) bool {
	if hasLines && closeAmount(netAdj+ppn, *res.GrandTotal) {
		return true
	}
	if res.SubtotalDPP == nil || !closeAmount(*res.SubtotalDPP+ppn, *res.GrandTotal) {
		return false
	}
	return !hasLines || closeAmount(sumLines, *res.SubtotalDPP) || closeAmount(sumLines-disc, *res.SubtotalDPP)
}

func validateSummaryMath(res CheckResult, sumLines float64, hasLines bool, extraSum float64) []string {
	var flags []string
	disc := math.Abs(floatOrZero(res.DiscountTotal))
	rnd := floatOrZero(res.Rounding)
	ppn := floatOrZero(res.PPNAmount)

	if ppn > 0 && res.TaxMode != "INCLUDED" && res.TaxMode != "EXCLUDED" {
		flags = appendUniqueFlag(flags, "ppn_terdeteksi_tax_mode_belum_jelas")
	}
	if res.TaxMode == "EXCLUDED" && res.PPNAmount == nil {
		flags = appendUniqueFlag(flags, "tax_excluded_ppn_amount_kosong")
	}
	if !subtotalMatchesLines(res, sumLines, hasLines, disc, ppn) {
		flags = appendUniqueFlag(flags, "items_beda_subtotal")
	}
	if !grandTotalMatchesSummary(res, sumLines, hasLines, disc, rnd, extraSum, ppn) {
		flags = appendUniqueFlag(flags, "aritmatika_total_tidak_cocok")
	}
	return flags
}

func subtotalMatchesLines(res CheckResult, sumLines float64, hasLines bool, disc, ppn float64) bool {
	if !hasLines || res.SubtotalDPP == nil {
		return true
	}
	dpp := *res.SubtotalDPP
	if closeAmount(sumLines, dpp) || closeAmount(sumLines-disc, dpp) {
		return true
	}
	return res.TaxMode == "INCLUDED" && closeAmount(sumLines, dpp+ppn)
}

func grandTotalMatchesSummary(res CheckResult, sumLines float64, hasLines bool, disc, rnd, extraSum, ppn float64) bool {
	if res.GrandTotal == nil {
		return true
	}
	gt := *res.GrandTotal
	if res.SubtotalDPP != nil {
		base := *res.SubtotalDPP - disc + rnd + extraSum
		baseNoDisc := *res.SubtotalDPP + rnd + extraSum
		return matchesTotalWithDPP(res.TaxMode, base, baseNoDisc, ppn, gt)
	}
	if !hasLines {
		return true
	}
	base := sumLines - disc + rnd + extraSum
	return matchesTotalWithoutDPP(res.TaxMode, base, ppn, gt)
}

func matchesTotalWithDPP(taxMode string, base, baseNoDisc, ppn, gt float64) bool {
	matchBase := closeAmount(base, gt) || closeAmount(baseNoDisc, gt)
	matchPlusPPN := closeAmount(base+ppn, gt) || closeAmount(baseNoDisc+ppn, gt)
	switch taxMode {
	case "EXCLUDED":
		return matchPlusPPN
	case "INCLUDED":
		return matchBase || (ppn > 0 && matchPlusPPN)
	default:
		return matchBase || matchPlusPPN
	}
}

func matchesTotalWithoutDPP(taxMode string, base, ppn, gt float64) bool {
	if taxMode == "EXCLUDED" {
		return closeAmount(base+ppn, gt)
	}
	return closeAmount(base, gt) || (taxMode == "UNKNOWN" && closeAmount(base+ppn, gt))
}

func closeAmount(a, b float64) bool {
	return math.Abs(a-b) <= AmountTolerance
}

// ComputeReceiptEffectiveHPP distributes header discount and EXCLUDED PPN proportionally across all items.
// It refuses to add PPN when sum(line_subtotal) - abs(discount) + rounding already equals grand_total.
func ComputeReceiptEffectiveHPP(r ExtractedReceipt) []EffectiveItemHPP {
	sumLines, hasLines, _ := validateLineItems(r.Items, strings.ToUpper(strings.TrimSpace(r.DocType)))
	if !hasLines || sumLines <= 0 {
		return nil
	}
	disc := math.Abs(floatOrZero(parseOptAmount(r.DiscountTotal)))
	rnd := floatOrZero(parseOptAmount(r.Rounding))
	extraSum := sumExtraCharges(r.ExtraCharges)
	gt := parseOptAmount(r.GrandTotal)
	itemsAlreadyGross := gt != nil && closeAmount(sumLines-disc+rnd+extraSum, *gt)

	var addPPN float64
	if NormalizeTaxMode(r.TaxMode) == "EXCLUDED" && !itemsAlreadyGross {
		addPPN = floatOrZero(parseOptAmount(r.PPNAmount))
	}

	out := make([]EffectiveItemHPP, 0, len(r.Items))
	for _, it := range r.Items {
		sub, _ := ParseAmount(it.LineSubtotal)
		qty := parseOptAmount(it.Qty)
		share := sub / sumLines
		effLine := sub - share*disc + share*addPPN
		var effUnit *float64
		if qty != nil && *qty > 0 {
			u := math.Round((effLine/(*qty))*100) / 100
			effUnit = &u
		}
		out = append(out, EffectiveItemHPP{
			RawName:            it.RawName,
			Qty:                qty,
			Unit:               it.Unit,
			EffectiveLineTotal: math.Round(effLine*100) / 100,
			EffectiveUnitHPP:   effUnit,
		})
	}
	return out
}

// ComputeEffectiveHPP computes unit HPP for a single unit price with proportional header discount
// and anti-double-PPN guard.
func ComputeEffectiveHPP(unitPrice float64, r ExtractedReceipt) float64 {
	sumLines, hasLines, _ := validateLineItems(r.Items, strings.ToUpper(strings.TrimSpace(r.DocType)))
	if !hasLines || sumLines <= 0 {
		return unitPrice
	}
	disc := math.Abs(floatOrZero(parseOptAmount(r.DiscountTotal)))
	rnd := floatOrZero(parseOptAmount(r.Rounding))
	extraSum := sumExtraCharges(r.ExtraCharges)
	gt := parseOptAmount(r.GrandTotal)
	itemsAlreadyGross := gt != nil && closeAmount(sumLines-disc+rnd+extraSum, *gt)

	var addPPN float64
	if NormalizeTaxMode(r.TaxMode) == "EXCLUDED" && !itemsAlreadyGross {
		addPPN = floatOrZero(parseOptAmount(r.PPNAmount))
	}
	factor := (sumLines - disc + addPPN) / sumLines
	if factor <= 0 {
		return unitPrice
	}
	return math.Round(unitPrice*factor*100) / 100
}

func isBuyerLeakSupplier(name string) bool {
	return reBuyerLeak.MatchString(strings.TrimSpace(name))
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

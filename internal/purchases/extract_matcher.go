package purchases

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
)

// ForeignItemScoreThreshold triggers item_asing_perlu_cek when average top score is below this value.
const ForeignItemScoreThreshold = 0.40

// MatchCandidate represents one read-only product match suggestion.
type MatchCandidate struct {
	ProductID   string  `json:"product_id"`
	ProductName string  `json:"product_name"`
	SKU         string  `json:"sku,omitempty"`
	Unit        string  `json:"unit,omitempty"`
	Score       float64 `json:"score"`
	Source      string  `json:"source"`
}

// ItemMatchSuggestion holds Top-3 read-only match candidates for one extracted line item.
type ItemMatchSuggestion struct {
	ItemIndex      int              `json:"item_index"`
	RawName        string           `json:"raw_name"`
	NormalizedKey  string           `json:"normalized_key"`
	Candidates     []MatchCandidate `json:"candidates"`
	TopScore       float64          `json:"top_score"`
	MatchedByAlias bool             `json:"matched_by_alias"`
}

type activeProductRow struct {
	ID       string
	Name     string
	SKU      string
	Alias    string
	Unit     string
	NormName string
	NormSKU  string
	CandText string
	Tokens   []string
	Codes    map[string]struct{}
	Cats     map[string]struct{}
}

type aliasRow struct {
	NormalizedRawName string
	ProductID         string
	DefaultUnit       string
}

var (
	reDecimalComma = regexp.MustCompile(`(\d),(\d)`)
	reNumUnitSpace = regexp.MustCompile(`(\d+(?:\.\d+)?)\s+(kg|gr|g|mg|l|lt|ltr|ml|m|cm|mm|pcs|bj|bh|zak|sak|dus|box|pack|pak|btl|klg|gln|pail|roll|lbr|btg)\b`)
	reNonAlphaNum  = regexp.MustCompile(`[^a-z0-9.\s]+`)
	reNonWordSpace = regexp.MustCompile(`[^a-z0-9\s]+`)
	reMultiSpace   = regexp.MustCompile(`\s+`)
	reShapeCode    = regexp.MustCompile(`(?i)^(?:\d+x\d+|r\d+[a-z]?)$`)
	reHasDigit     = regexp.MustCompile(`\d`)

	matchStopwords = map[string]struct{}{
		"dan": {}, "isi": {}, "pak": {}, "pcs": {}, "lbr": {}, "dos": {},
		"dus": {}, "bal": {}, "sak": {}, "zak": {}, "crt": {}, "kg": {},
		"gr": {}, "g": {}, "ml": {}, "l": {}, "bks": {},
	}
	packagingCats = map[string]struct{}{
		"mika": {}, "dus": {}, "box": {}, "opp": {}, "klip": {},
		"kresek": {}, "cup": {}, "toples": {}, "botol": {}, "sedotan": {},
	}
)

// NormalizeAliasKey produces a canonical key shared across Sesi 1 matching and Sesi 2 alias confirmation.
func NormalizeAliasKey(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	s = reDecimalComma.ReplaceAllString(s, "$1.$2")
	s = reNonAlphaNum.ReplaceAllString(s, " ")
	s = reNumUnitSpace.ReplaceAllString(s, "$1$2")
	s = reMultiSpace.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

func normMatchText(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	s = reNonWordSpace.ReplaceAllString(s, " ")
	return strings.TrimSpace(reMultiSpace.ReplaceAllString(s, " "))
}

func tokenizeForMatch(raw string) []string {
	norm := NormalizeAliasKey(raw)
	if norm == "" {
		return nil
	}
	parts := strings.Fields(norm)
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.Trim(p, ".")
		if len(p) < 2 {
			continue
		}
		if _, isStop := matchStopwords[p]; isStop {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func extractShapeCodes(tokens []string) map[string]struct{} {
	out := make(map[string]struct{})
	for _, t := range tokens {
		if reShapeCode.MatchString(t) {
			out[t] = struct{}{}
		}
	}
	return out
}

func extractPackagingCats(norm string) map[string]struct{} {
	out := make(map[string]struct{})
	for _, t := range strings.Fields(norm) {
		if _, ok := packagingCats[t]; ok {
			out[t] = struct{}{}
		}
	}
	return out
}

// MatchReceiptItems performs read-only Top-3 hybrid product lookup and exact supplier alias lookup.
// When supplierID is NULL, it falls back to looking up the supplier by OCR supplier name.
func MatchReceiptItems(
	ctx context.Context,
	rq rowQuerier,
	tenantID pgtype.UUID,
	supplierID pgtype.UUID,
	ocrSupplierName string,
	items []ExtractedLineItem,
) ([]ItemMatchSuggestion, float64, bool, error) {
	products, err := loadActiveProductsForMatch(ctx, rq, tenantID)
	if err != nil {
		return nil, 0, false, err
	}
	effectiveSupplierID := supplierID
	if !effectiveSupplierID.Valid && strings.TrimSpace(ocrSupplierName) != "" {
		if resolved, ok := lookupSupplierByOCRName(ctx, rq, tenantID, ocrSupplierName); ok {
			effectiveSupplierID = resolved
		}
	}
	aliases, err := loadSupplierAliases(ctx, rq, tenantID, effectiveSupplierID)
	if err != nil {
		return nil, 0, false, err
	}
	prodByID := make(map[string]activeProductRow, len(products))
	for _, p := range products {
		prodByID[p.ID] = p
	}

	suggestions := make([]ItemMatchSuggestion, 0, len(items))
	var scoreSum float64
	scoredCount := 0

	for idx, it := range items {
		normKey := NormalizeAliasKey(it.RawName)
		sugg := matchSingleItem(idx, it.RawName, normKey, products, prodByID, aliases)
		suggestions = append(suggestions, sugg)
		if !it.Unreadable && normKey != "" {
			scoreSum += sugg.TopScore
			scoredCount++
		}
	}

	avgScore := 0.0
	foreignFlag := false
	if scoredCount > 0 {
		avgScore = scoreSum / float64(scoredCount)
		foreignFlag = avgScore < ForeignItemScoreThreshold
	}
	return suggestions, avgScore, foreignFlag, nil
}

func matchSingleItem(
	idx int,
	rawName, normKey string,
	products []activeProductRow,
	prodByID map[string]activeProductRow,
	aliases map[string]aliasRow,
) ItemMatchSuggestion {
	sugg := ItemMatchSuggestion{
		ItemIndex:     idx,
		RawName:       rawName,
		NormalizedKey: normKey,
		Candidates:    make([]MatchCandidate, 0, 3),
	}
	if normKey == "" {
		return sugg
	}
	aliasProdID := ""
	if al, ok := aliases[normKey]; ok {
		if prod, exists := prodByID[al.ProductID]; exists {
			unit := al.DefaultUnit
			if unit == "" {
				unit = prod.Unit
			}
			sugg.Candidates = append(sugg.Candidates, MatchCandidate{
				ProductID:   prod.ID,
				ProductName: prod.Name,
				SKU:         prod.SKU,
				Unit:        unit,
				Score:       1.0,
				Source:      "alias",
			})
			sugg.MatchedByAlias = true
			sugg.TopScore = 1.0
			aliasProdID = prod.ID
		}
	}

	fuzzy := rankFuzzyCandidates(rawName, products, aliasProdID, 3-len(sugg.Candidates))
	sugg.Candidates = append(sugg.Candidates, fuzzy...)
	if !sugg.MatchedByAlias && len(sugg.Candidates) > 0 {
		sugg.TopScore = sugg.Candidates[0].Score
	}
	return sugg
}

func rankFuzzyCandidates(rawQuery string, products []activeProductRow, skipID string, limit int) []MatchCandidate {
	qt := tokenizeForMatch(rawQuery)
	if len(qt) == 0 || limit <= 0 {
		return nil
	}
	qNorm := normMatchText(rawQuery)
	qCodes := extractShapeCodes(qt)
	qCats := extractPackagingCats(qNorm)

	scored := make([]MatchCandidate, 0, len(products))
	for _, p := range products {
		if p.ID == skipID {
			continue
		}
		sc := hybridScorePrecomputed(qNorm, qt, qCodes, qCats, p)
		if sc <= 0 {
			continue
		}
		scored = append(scored, MatchCandidate{
			ProductID:   p.ID,
			ProductName: p.Name,
			SKU:         p.SKU,
			Unit:        p.Unit,
			Score:       math.Round(sc*1000) / 1000,
			Source:      "fuzzy",
		})
	}
	sort.Slice(scored, func(i, j int) bool {
		if scored[i].Score == scored[j].Score {
			return scored[i].ProductName < scored[j].ProductName
		}
		return scored[i].Score > scored[j].Score
	})
	if len(scored) > limit {
		scored = scored[:limit]
	}
	return scored
}

// HybridScore computes the v2 hybrid similarity score between an OCR query and a product.
func HybridScore(query, name, sku, alias string) float64 {
	qNorm := normMatchText(query)
	qt := tokenizeForMatch(query)
	if len(qt) == 0 {
		return 0
	}
	candText := strings.TrimSpace(name + " " + sku + " " + alias)
	ct := tokenizeForMatch(candText)
	if len(ct) == 0 {
		return 0
	}
	p := activeProductRow{
		Name:     name,
		SKU:      sku,
		Alias:    alias,
		NormName: normMatchText(name),
		NormSKU:  normMatchText(sku),
		CandText: normMatchText(candText),
		Tokens:   ct,
		Codes:    extractShapeCodes(ct),
		Cats:     extractPackagingCats(normMatchText(candText)),
	}
	return hybridScorePrecomputed(qNorm, qt, extractShapeCodes(qt), extractPackagingCats(qNorm), p)
}

func hybridScorePrecomputed(
	qNorm string,
	qt []string,
	qCodes map[string]struct{},
	qCats map[string]struct{},
	p activeProductRow,
) float64 {
	if len(qt) == 0 || len(p.Tokens) == 0 {
		return 0
	}
	var matchedQ float64
	for _, q := range qt {
		var best float64
		for _, c := range p.Tokens {
			if sim := tokenSim(q, c); sim > best {
				best = sim
			}
		}
		matchedQ += best
	}
	var matchedC float64
	for _, c := range p.Tokens {
		var best float64
		for _, q := range qt {
			if sim := tokenSim(c, q); sim > best {
				best = sim
			}
		}
		matchedC += best
	}
	qCov := math.Min(1.0, matchedQ/float64(len(qt)))
	cCov := math.Min(1.0, matchedC/float64(len(p.Tokens)))

	codeBonus := 0.0
	if len(qCodes) > 0 {
		if hasSetIntersection(qCodes, p.Codes) {
			codeBonus = 0.20
		} else {
			codeBonus = -0.15
		}
	}

	catPenalty := 0.0
	if len(qCats) > 0 && len(p.Cats) > 0 && !hasSetIntersection(qCats, p.Cats) {
		catPenalty = -0.15
	}

	seq := math.Max(sequenceRatio(qNorm, p.NormName), sequenceRatio(qNorm, p.NormSKU))
	score := 0.40*qCov + 0.30*cCov + 0.30*seq + codeBonus + catPenalty
	if score < 0 {
		return 0
	}
	if score > 1 {
		return 1
	}
	return score
}

func tokenSim(q, c string) float64 {
	if q == c {
		return 1.0
	}
	// Tokens containing digits (R5 vs R6, 110ml vs 220ml, 25kg vs 2.5kg) must match exactly.
	if reHasDigit.MatchString(q) || reHasDigit.MatchString(c) {
		return 0.0
	}
	minLen := len(q)
	if len(c) < minLen {
		minLen = len(c)
	}
	if minLen < 4 {
		return 0.0
	}
	if minLen >= 5 && (strings.Contains(c, q) || strings.Contains(q, c)) {
		return 0.85
	}
	r := sequenceRatio(q, c)
	if r >= 0.74 {
		return r
	}
	return 0.0
}

// sequenceRatio computes 2*LCS / (len(a)+len(b)) over runes (close equivalent of Python difflib.SequenceMatcher.ratio).
func sequenceRatio(a, b string) float64 {
	ra := []rune(a)
	rb := []rune(b)
	n, m := len(ra), len(rb)
	if n == 0 && m == 0 {
		return 1.0
	}
	if n == 0 || m == 0 {
		return 0.0
	}
	prev := make([]int, m+1)
	curr := make([]int, m+1)
	for i := 1; i <= n; i++ {
		for j := 1; j <= m; j++ {
			if ra[i-1] == rb[j-1] {
				curr[j] = prev[j-1] + 1
			} else if prev[j] >= curr[j-1] {
				curr[j] = prev[j]
			} else {
				curr[j] = curr[j-1]
			}
		}
		prev, curr = curr, prev
		for j := range curr {
			curr[j] = 0
		}
	}
	return 2.0 * float64(prev[m]) / float64(n+m)
}

func hasSetIntersection(a, b map[string]struct{}) bool {
	for k := range a {
		if _, ok := b[k]; ok {
			return true
		}
	}
	return false
}

func normalizeSupplierLookupKey(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	replacer := strings.NewReplacer(".", " ", ",", " ", "-", " ", "/", " ", "(", " ", ")", " ")
	s = replacer.Replace(s)
	parts := strings.Fields(s)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(out) == 0 && (p == "pt" || p == "cv" || p == "ud" || p == "tb" || p == "toko" || p == "tk" || p == "pd" || p == "fa") {
			continue
		}
		out = append(out, p)
	}
	return strings.Join(out, " ")
}

type supplierLookupCandidate struct {
	id  pgtype.UUID
	key string
}

// matchUniqueFuzzySupplierKey tolerates 1-2 character OCR typos (e.g. "kantja" vs "kantia"/"kantija")
// for supplier names >= 8 chars ONLY when exactly one active supplier matches >= 0.85 similarity.
func matchUniqueFuzzySupplierKey(targetKey string, candidates []supplierLookupCandidate) (pgtype.UUID, bool) {
	if len(targetKey) < 8 {
		return pgtype.UUID{}, false
	}
	var matchedID pgtype.UUID
	matchCount := 0
	for _, c := range candidates {
		if !c.id.Valid || len(c.key) < 8 {
			continue
		}
		if sequenceRatio(targetKey, c.key) >= 0.85 {
			matchedID = c.id
			matchCount++
			if matchCount > 1 {
				return pgtype.UUID{}, false
			}
		}
	}
	if matchCount == 1 {
		return matchedID, true
	}
	return pgtype.UUID{}, false
}

func lookupSupplierByOCRName(ctx context.Context, rq rowQuerier, tenantID pgtype.UUID, ocrName string) (pgtype.UUID, bool) {
	cleaned := strings.TrimSpace(ocrName)
	if cleaned == "" {
		return pgtype.UUID{}, false
	}
	var id pgtype.UUID
	err := rq.QueryRow(ctx, `
		SELECT id
		FROM suppliers
		WHERE tenant_id = $1 AND is_active = true AND LOWER(TRIM(name)) = LOWER(TRIM($2))
		LIMIT 1
	`, tenantID, cleaned).Scan(&id)
	if err == nil && id.Valid {
		return id, true
	}

	targetKey := normalizeSupplierLookupKey(cleaned)
	if targetKey == "" {
		return pgtype.UUID{}, false
	}
	rows, err := rq.Query(ctx, `
		SELECT id, name
		FROM suppliers
		WHERE tenant_id = $1 AND is_active = true
	`, tenantID)
	if err != nil {
		return pgtype.UUID{}, false
	}
	defer rows.Close()

	candidates := make([]supplierLookupCandidate, 0, 16)
	for rows.Next() {
		var candID pgtype.UUID
		var candName string
		if scanErr := rows.Scan(&candID, &candName); scanErr != nil {
			continue
		}
		if !candID.Valid {
			continue
		}
		candKey := normalizeSupplierLookupKey(candName)
		if candKey == targetKey {
			return candID, true
		}
		if candKey != "" {
			candidates = append(candidates, supplierLookupCandidate{id: candID, key: candKey})
		}
	}
	return matchUniqueFuzzySupplierKey(targetKey, candidates)
}

func loadActiveProductsForMatch(ctx context.Context, rq rowQuerier, tenantID pgtype.UUID) ([]activeProductRow, error) {
	rows, err := rq.Query(ctx, `
		SELECT id, name, sku, base_unit, COALESCE(alias, '')
		FROM products
		WHERE tenant_id = $1 AND is_active = true
		ORDER BY name ASC
	`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list active products for match: %w", err)
	}
	defer rows.Close()

	var list []activeProductRow
	for rows.Next() {
		var id pgtype.UUID
		var name, sku, unit, alias string
		if err := rows.Scan(&id, &name, &sku, &unit, &alias); err != nil {
			return nil, fmt.Errorf("scan active product: %w", err)
		}
		candText := strings.TrimSpace(name + " " + sku + " " + alias)
		normCand := normMatchText(candText)
		tokens := tokenizeForMatch(candText)
		list = append(list, activeProductRow{
			ID:       id.String(),
			Name:     name,
			SKU:      sku,
			Alias:    alias,
			Unit:     unit,
			NormName: normMatchText(name),
			NormSKU:  normMatchText(sku),
			CandText: normCand,
			Tokens:   tokens,
			Codes:    extractShapeCodes(tokens),
			Cats:     extractPackagingCats(normCand),
		})
	}
	return list, rows.Err()
}

func loadSupplierAliases(
	ctx context.Context,
	rq rowQuerier,
	tenantID pgtype.UUID,
	supplierID pgtype.UUID,
) (map[string]aliasRow, error) {
	res := make(map[string]aliasRow)
	if !supplierID.Valid {
		return res, nil
	}
	rows, err := rq.Query(ctx, `
		SELECT normalized_raw_name, product_id, default_unit
		FROM supplier_product_aliases
		WHERE tenant_id = $1 AND supplier_id = $2
	`, tenantID, supplierID)
	if err != nil {
		return nil, fmt.Errorf("list supplier aliases: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var norm, unit string
		var prodID pgtype.UUID
		if err := rows.Scan(&norm, &prodID, &unit); err != nil {
			return nil, fmt.Errorf("scan supplier alias: %w", err)
		}
		if key := NormalizeAliasKey(norm); key != "" {
			res[key] = aliasRow{
				NormalizedRawName: key,
				ProductID:         prodID.String(),
				DefaultUnit:       unit,
			}
		}
	}
	return res, rows.Err()
}

// SuggestSuppliersFromAliases returns up to 3 active supplier names inferred read-only
// from supplier_product_aliases matching normalized item names on a nota polos.
func SuggestSuppliersFromAliases(
	ctx context.Context,
	rq rowQuerier,
	tenantID pgtype.UUID,
	items []ExtractedLineItem,
) ([]string, error) {
	keySet := make(map[string]struct{}, len(items))
	keys := make([]string, 0, len(items))
	for _, it := range items {
		k := NormalizeAliasKey(it.RawName)
		if k == "" {
			continue
		}
		if _, dup := keySet[k]; dup {
			continue
		}
		keySet[k] = struct{}{}
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return nil, nil
	}
	rows, err := rq.Query(ctx, `
		SELECT s.name, COUNT(*)::int AS hits
		FROM supplier_product_aliases spa
		JOIN suppliers s
		  ON s.id = spa.supplier_id AND s.tenant_id = spa.tenant_id
		WHERE spa.tenant_id = $1
		  AND s.is_active = true
		  AND spa.normalized_raw_name = ANY($2)
		GROUP BY s.id, s.name
		ORDER BY hits DESC, s.name ASC
		LIMIT 3
	`, tenantID, keys)
	if err != nil {
		return nil, fmt.Errorf("suggest suppliers from aliases: %w", err)
	}
	defer rows.Close()

	hits := make(map[string]int)
	for rows.Next() {
		var name string
		var cnt int
		if err := rows.Scan(&name, &cnt); err != nil {
			continue
		}
		name = strings.TrimSpace(name)
		if name != "" {
			hits[name] += cnt
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return rankSupplierAliasSuggestions(hits, 3), nil
}

func rankSupplierAliasSuggestions(aliasSupplierHits map[string]int, limit int) []string {
	if len(aliasSupplierHits) == 0 || limit <= 0 {
		return nil
	}
	type cand struct {
		name string
		hits int
	}
	list := make([]cand, 0, len(aliasSupplierHits))
	for name, hits := range aliasSupplierHits {
		if strings.TrimSpace(name) == "" || hits <= 0 {
			continue
		}
		list = append(list, cand{name: name, hits: hits})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].hits != list[j].hits {
			return list[i].hits > list[j].hits
		}
		return list[i].name < list[j].name
	})
	if len(list) > limit {
		list = list[:limit]
	}
	out := make([]string, len(list))
	for i, c := range list {
		out[i] = c.name
	}
	return out
}

func appendSupplierAliasSuggestionNote(notes []string, suggested []string) []string {
	if len(suggested) == 0 {
		return notes
	}
	return appendUniqueFlag(notes, "Saran supplier (dari alias barang): "+strings.Join(suggested, ", "))
}

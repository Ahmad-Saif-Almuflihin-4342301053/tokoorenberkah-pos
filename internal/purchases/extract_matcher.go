package purchases

import (
	"context"
	"fmt"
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
	ID     string
	Name   string
	SKU    string
	Unit   string
	Tokens []string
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
	reMultiSpace   = regexp.MustCompile(`\s+`)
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

func tokenizeForMatch(raw string) []string {
	norm := NormalizeAliasKey(raw)
	if norm == "" {
		return nil
	}
	parts := strings.Fields(norm)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) == 1 && (p[0] < '0' || p[0] > '9') {
			continue
		}
		out = append(out, p)
	}
	return out
}

// MatchReceiptItems performs read-only Top-3 product lookup and exact supplier alias lookup.
func MatchReceiptItems(
	ctx context.Context,
	rq rowQuerier,
	tenantID pgtype.UUID,
	supplierID pgtype.UUID,
	items []ExtractedLineItem,
) ([]ItemMatchSuggestion, float64, bool, error) {
	products, err := loadActiveProductsForMatch(ctx, rq, tenantID)
	if err != nil {
		return nil, 0, false, err
	}
	aliases, err := loadSupplierAliases(ctx, rq, tenantID, supplierID)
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

	fuzzy := rankFuzzyCandidates(tokenizeForMatch(rawName), products, aliasProdID, 3-len(sugg.Candidates))
	sugg.Candidates = append(sugg.Candidates, fuzzy...)
	if !sugg.MatchedByAlias && len(sugg.Candidates) > 0 {
		sugg.TopScore = sugg.Candidates[0].Score
	}
	return sugg
}

func rankFuzzyCandidates(tokens []string, products []activeProductRow, skipID string, limit int) []MatchCandidate {
	if len(tokens) == 0 || limit <= 0 {
		return nil
	}
	scored := make([]MatchCandidate, 0, len(products))
	for _, p := range products {
		if p.ID == skipID {
			continue
		}
		sc := tokenSimilarity(tokens, p.Tokens)
		if sc <= 0 {
			continue
		}
		scored = append(scored, MatchCandidate{
			ProductID:   p.ID,
			ProductName: p.Name,
			SKU:         p.SKU,
			Unit:        p.Unit,
			Score:       sc,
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

func tokenSimilarity(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	setA := make(map[string]struct{}, len(a))
	for _, t := range a {
		setA[t] = struct{}{}
	}
	setB := make(map[string]struct{}, len(b))
	for _, t := range b {
		setB[t] = struct{}{}
	}
	inter := 0
	for t := range setA {
		if _, ok := setB[t]; ok {
			inter++
		}
	}
	union := len(setA) + len(setB) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func loadActiveProductsForMatch(ctx context.Context, rq rowQuerier, tenantID pgtype.UUID) ([]activeProductRow, error) {
	rows, err := rq.Query(ctx, `
		SELECT id, name, sku, base_unit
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
		var name, sku, unit string
		if err := rows.Scan(&id, &name, &sku, &unit); err != nil {
			return nil, fmt.Errorf("scan active product: %w", err)
		}
		list = append(list, activeProductRow{
			ID:     id.String(),
			Name:   name,
			SKU:    sku,
			Unit:   unit,
			Tokens: tokenizeForMatch(name),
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
		res[norm] = aliasRow{
			NormalizedRawName: norm,
			ProductID:         prodID.String(),
			DefaultUnit:       unit,
		}
	}
	return res, rows.Err()
}

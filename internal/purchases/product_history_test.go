package purchases

import (
	"encoding/json"
	"testing"
)

func TestHistoricalSellPriceHelpers(t *testing.T) {
	meta := map[string]any{}
	itemID := "item-123"

	if got := readHistoricalSellPrice(nil, itemID); got != nil {
		t.Fatalf("expected nil for empty metadata, got %v", *got)
	}

	p := int64(11500)
	setHistoricalSellPrice(meta, itemID, &p)
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal meta: %v", err)
	}
	got := readHistoricalSellPrice(raw, itemID)
	if got == nil || *got != 11500 {
		t.Fatalf("expected 11500, got %v", got)
	}

	// Clearing with 0 removes entry and cleans empty map
	zero := int64(0)
	setHistoricalSellPrice(meta, itemID, &zero)
	if _, exists := meta[extraMetaHistoricalSellPricesKey]; exists {
		t.Fatalf("expected empty historical_sell_prices map to be removed, got %+v", meta)
	}
}

func TestComputeEffectiveHistoryConv(t *testing.T) {
	if got := computeEffectiveHistoryConv("PCS", "KG", 15); got != 15 {
		t.Fatalf("expected 15, got %v", got)
	}
	if got := computeEffectiveHistoryConv("KG", "KG", 0); got != 1 {
		t.Fatalf("expected 1, got %v", got)
	}
	if got := computeEffectiveHistoryConv("DOS", "PCS", 0); got != 1 {
		t.Fatalf("expected fallback 1, got %v", got)
	}
}

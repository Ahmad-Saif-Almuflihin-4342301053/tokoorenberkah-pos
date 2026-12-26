package purchases

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestP01_PurchaseDTOExtractionStatusAndExtraMetadata(t *testing.T) {
	if got := normalizeExtraMetadata(nil); got != nil {
		t.Fatalf("expected nil for nil metadata, got %s", string(got))
	}
	if got := normalizeExtraMetadata([]byte("{}")); got != nil {
		t.Fatalf("expected nil for empty object metadata, got %s", string(got))
	}
	if got := normalizeExtraMetadata([]byte("null")); got != nil {
		t.Fatalf("expected nil for null metadata, got %s", string(got))
	}

	raw := normalizeExtraMetadata([]byte(`{"sales":"Budi","top":"30 hari"}`))
	dto := PurchaseDTO{
		ID:               "p-1",
		Status:           StatusDraft,
		ExtractionStatus: "SUCCEEDED",
		ExtraMetadata:    raw,
	}
	b, err := json.Marshal(dto)
	if err != nil {
		t.Fatalf("marshal PurchaseDTO: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal PurchaseDTO: %v", err)
	}
	if m["extraction_status"] != "SUCCEEDED" {
		t.Fatalf("expected extraction_status=SUCCEEDED, got %v", m["extraction_status"])
	}
	meta, ok := m["extra_metadata"].(map[string]any)
	if !ok || meta["sales"] != "Budi" {
		t.Fatalf("expected extra_metadata.sales=Budi, got %v", m["extra_metadata"])
	}
}

func TestP03_PopulateExtractionEffectiveHPP(t *testing.T) {
	t.Run("EXCLUDED distributes PPN proportionally", func(t *testing.T) {
		receipt := ExtractedReceipt{
			TaxMode:       "EXCLUDED",
			PPNAmount:     json.RawMessage(`11000`),
			GrandTotal:    json.RawMessage(`111000`),
			DiscountTotal: json.RawMessage(`0`),
			Items: []ExtractedLineItem{
				{RawName: "ITEM A", Qty: json.RawMessage(`10`), Unit: "PCS", LineSubtotal: json.RawMessage(`100000`)},
			},
		}
		raw, _ := json.Marshal(receipt)
		dto := PurchaseExtractionDTO{
			ExtractedJSON: raw,
			TaxMode:       "EXCLUDED",
		}
		populateExtractionEffectiveHPP(&dto)
		if dto.TaxMode != "EXCLUDED" {
			t.Fatalf("expected tax_mode=EXCLUDED, got %q", dto.TaxMode)
		}
		if len(dto.EffectiveItems) != 1 || dto.EffectiveItems[0].EffectiveUnitHPP == nil {
			t.Fatalf("expected 1 effective item with unit HPP, got %+v", dto.EffectiveItems)
		}
		if math.Abs(*dto.EffectiveItems[0].EffectiveUnitHPP-11100) > 0.01 {
			t.Fatalf("expected effective unit HPP 11100, got %v", *dto.EffectiveItems[0].EffectiveUnitHPP)
		}
	})

	t.Run("INCLUDED does not double-count PPN", func(t *testing.T) {
		receipt := ExtractedReceipt{
			TaxMode:       "INCLUDED",
			PPNAmount:     json.RawMessage(`11000`),
			GrandTotal:    json.RawMessage(`100000`),
			DiscountTotal: json.RawMessage(`0`),
			Items: []ExtractedLineItem{
				{RawName: "ITEM B", Qty: json.RawMessage(`10`), Unit: "PCS", LineSubtotal: json.RawMessage(`100000`)},
			},
		}
		raw, _ := json.Marshal(receipt)
		dto := PurchaseExtractionDTO{
			ExtractedJSON: raw,
			TaxMode:       "", // empty forces ValidateExtraction reconciliation
		}
		populateExtractionEffectiveHPP(&dto)
		if dto.TaxMode != "INCLUDED" {
			t.Fatalf("expected reconciled tax_mode=INCLUDED, got %q", dto.TaxMode)
		}
		if len(dto.EffectiveItems) != 1 || dto.EffectiveItems[0].EffectiveUnitHPP == nil {
			t.Fatalf("expected 1 effective item, got %+v", dto.EffectiveItems)
		}
		if math.Abs(*dto.EffectiveItems[0].EffectiveUnitHPP-10000) > 0.01 {
			t.Fatalf("expected effective unit HPP 10000 (no double PPN), got %v", *dto.EffectiveItems[0].EffectiveUnitHPP)
		}
	})
}

func TestP05_NormalizeAliasKeySymbols(t *testing.T) {
	a := NormalizeAliasKey("INDOMIE GORENG (4PAK X 8)")
	b := NormalizeAliasKey("indomie goreng 4pak x 8")
	if a == "" || a != b {
		t.Fatalf("expected identical normalized alias key, got %q vs %q", a, b)
	}
}

func TestGuard_IsLatestPurchaseDateInvalidAllowsUpdate(t *testing.T) {
	ok, err := isLatestCompletedPurchaseForProduct(
		context.Background(), nil, pgtype.UUID{}, pgtype.UUID{}, pgtype.UUID{}, pgtype.Date{},
	)
	if err != nil || !ok {
		t.Fatalf("expected invalid purchase_date to return (true, nil), got (%v, %v)", ok, err)
	}
}

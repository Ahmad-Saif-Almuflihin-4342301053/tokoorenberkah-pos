package httpx

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/purchases"
)

func TestWritePurchaseExtractErrorCommittedSplitReturns4xx(t *testing.T) {
	rec := httptest.NewRecorder()
	err := fmt.Errorf("%w dan tidak dapat dipisah", purchases.ErrPurchaseAlreadyCommitted)
	writePurchaseExtractError(rec, "split_purchase_documents_failed", err)

	if rec.Code != http.StatusConflict {
		t.Fatalf("expected HTTP 409 Conflict, got %d", rec.Code)
	}
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error JSON: %v", err)
	}
	if payload["error"] != "purchase_already_committed" {
		t.Fatalf("expected error purchase_already_committed, got %q", payload["error"])
	}
	if !strings.Contains(payload["message"], "di-commit") {
		t.Fatalf("expected clear commit validation message, got %q", payload["message"])
	}
}

func TestWritePurchaseExtractErrorUnitHasCustomerPricesReturns409(t *testing.T) {
	rec := httptest.NewRecorder()
	err := fmt.Errorf("%w: satuan PAK masih digunakan", purchases.ErrUnitHasCustomerPrices)
	writePurchaseExtractError(rec, "commit_purchase_failed", err)

	if rec.Code != http.StatusConflict {
		t.Fatalf("expected HTTP 409 Conflict, got %d", rec.Code)
	}
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode error JSON: %v", err)
	}
	if payload["error"] != "unit_has_customer_prices" {
		t.Fatalf("expected error unit_has_customer_prices, got %q", payload["error"])
	}
}

func TestWritePurchaseReopenErrorMappings(t *testing.T) {
	t.Run("not_completed_409", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writePurchaseReopenError(rec, "reopen_purchase_failed", purchases.ErrPurchaseNotCompleted)
		if rec.Code != http.StatusConflict {
			t.Fatalf("expected 409, got %d", rec.Code)
		}
		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if payload["error"] != "purchase_not_completed" {
			t.Fatalf("expected purchase_not_completed, got %v", payload["error"])
		}
	})

	t.Run("batch_already_used_409_with_details", func(t *testing.T) {
		rec := httptest.NewRecorder()
		err := &purchases.BatchAlreadyUsedError{
			Details: []purchases.UsedBatchDetail{
				{BatchCode: "B-01", ProductName: "Gula 1kg", Reason: "sudah terjual di transaksi POS", InitialQty: 10, Remaining: 8},
			},
		}
		writePurchaseReopenError(rec, "reopen_purchase_failed", err)
		if rec.Code != http.StatusConflict {
			t.Fatalf("expected 409, got %d", rec.Code)
		}
		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if payload["error"] != "purchase_batch_already_used" {
			t.Fatalf("expected purchase_batch_already_used, got %v", payload["error"])
		}
		details, ok := payload["details"].([]any)
		if !ok || len(details) != 1 {
			t.Fatalf("expected 1 detail item, got %v", payload["details"])
		}
	})
}

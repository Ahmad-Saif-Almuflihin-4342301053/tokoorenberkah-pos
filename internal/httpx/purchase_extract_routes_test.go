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

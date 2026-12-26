package purchases

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestA2_PrepareCommitItemsUnitConversion(t *testing.T) {
	zero := 0.0
	_, _, err := prepareCommitItems([]CommitPurchaseItemInput{
		{RawItemName: "TEH", UnitName: "PAK", UnitConversion: &zero, Qty: 2, UnitCost: 10000},
	}, true)
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for unit_conversion <= 0, got %v", err)
	}

	conv := 8.0
	items, _, err := prepareCommitItems([]CommitPurchaseItemInput{
		{RawItemName: "TEH", UnitName: "PAK", UnitConversion: &conv, Qty: 2, UnitCost: 16000},
	}, true)
	if err != nil {
		t.Fatalf("prepareCommitItems unexpected error: %v", err)
	}
	if len(items) != 1 || items[0].unitConversion == nil || *items[0].unitConversion != 8.0 {
		t.Fatalf("expected unitConversion=8.0, got %+v", items)
	}
}

func TestA2_StitchExtractedPagesMultiDocuments(t *testing.T) {
	t.Run("single chunk with empty root items and 2 documents", func(t *testing.T) {
		ch := PageExtractionChunk{
			StartPage: 1,
			Receipt: ExtractedReceipt{
				Documents: []ExtractedReceipt{
					{
						InvoiceNumber: "INV-01",
						SupplierName:  "PT A",
						Items: []ExtractedLineItem{
							{RawName: "ITEM 1", Qty: json.RawMessage(`2`), LineSubtotal: json.RawMessage(`20000`)},
						},
					},
					{
						InvoiceNumber: "INV-02",
						SupplierName:  "PT B",
						Items: []ExtractedLineItem{
							{RawName: "ITEM 2", Qty: json.RawMessage(`3`), LineSubtotal: json.RawMessage(`30000`)},
						},
					},
				},
			},
		}
		primary, docs, _ := stitchExtractedPages([]PageExtractionChunk{ch})
		if len(docs) != 2 {
			t.Fatalf("expected 2 docs, got %d", len(docs))
		}
		if !primary.MultiReceiptDetected || len(primary.Documents) != 2 {
			t.Fatalf("expected MultiReceiptDetected=true with 2 documents, got %+v", primary)
		}
		if primary.InvoiceNumber != "INV-01" || len(primary.Items) != 1 {
			t.Fatalf("expected primary to inherit docs[0], got invoice=%q items=%d", primary.InvoiceNumber, len(primary.Items))
		}
	})

	t.Run("multi chunk preserves documents[]", func(t *testing.T) {
		chunks := []PageExtractionChunk{
			{
				StartPage: 1,
				Receipt: ExtractedReceipt{
					Documents: []ExtractedReceipt{
						{InvoiceNumber: "INV-A", SupplierName: "SUP A", Items: []ExtractedLineItem{{RawName: "A1"}}},
					},
				},
			},
			{
				StartPage: 2,
				Receipt: ExtractedReceipt{
					Documents: []ExtractedReceipt{
						{InvoiceNumber: "INV-B", SupplierName: "SUP B", Items: []ExtractedLineItem{{RawName: "B1"}}},
						{InvoiceNumber: "INV-C", SupplierName: "SUP C", Items: []ExtractedLineItem{{RawName: "C1"}}},
					},
				},
			},
		}
		primary, docs, _ := stitchExtractedPages(chunks)
		if len(docs) != 3 {
			t.Fatalf("expected 3 docs, got %d", len(docs))
		}
		if !primary.MultiReceiptDetected || primary.InvoiceNumber != "INV-A" {
			t.Fatalf("unexpected primary: %+v", primary)
		}
	})
}

func TestA2_SupplierSalesContacts(t *testing.T) {
	def, err := normalizeSalesContacts(nil)
	if err != nil || string(def) != "[]" {
		t.Fatalf("expected default [], got %q err=%v", string(def), err)
	}
	if _, err := normalizeSalesContacts(json.RawMessage(`{bad json`)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for invalid JSON, got %v", err)
	}

	raw := json.RawMessage(`[{"name":"Andi","phone":"08123456"}]`)
	var rec supplierRecord
	if err := applySupplierUpdate(&rec, UpdateSupplierInput{SalesContacts: &raw}); err != nil {
		t.Fatalf("applySupplierUpdate unexpected error: %v", err)
	}
	dto := SupplierDTO{
		ID:            "sup-1",
		Name:          "PT Maju",
		SalesContacts: json.RawMessage(rec.salesContacts),
	}
	b, err := json.Marshal(dto)
	if err != nil {
		t.Fatalf("marshal SupplierDTO: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal SupplierDTO: %v", err)
	}
	contacts, ok := m["sales_contacts"].([]any)
	if !ok || len(contacts) != 1 {
		t.Fatalf("expected 1 sales_contact in JSON, got %v", m["sales_contacts"])
	}
}

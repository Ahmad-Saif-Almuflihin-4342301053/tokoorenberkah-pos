package purchases

import (
	"errors"
	"testing"
	"time"
)

func TestPrepareCreatePurchaseEnforcesAffectStockFalse(t *testing.T) {
	affectStockFalse := false
	createBatchTrue := true

	prep, err := prepareCreatePurchase(CreatePurchaseInput{
		InvoiceNo:   "INV-ARSIP-01",
		AffectStock: &affectStockFalse,
		ApplyStock:  true,
		Items: []CreatePurchaseItemInput{
			{
				RawItemName: "OPP 18x30",
				UnitName:    "PCS",
				Qty:         9000,
				UnitCost:    24.48,
				CreateBatch: &createBatchTrue,
			},
		},
	}, time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("prepareCreatePurchase unexpected error: %v", err)
	}
	if prep.affectStock {
		t.Fatalf("expected affectStock=false")
	}
	if len(prep.items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(prep.items))
	}
	if prep.items[0].createBatch {
		t.Fatalf("expected createBatch=false when affect_stock=false, even if apply_stock=true and item.create_batch=true")
	}
	if prep.items[0].unitCost != 24.48 {
		t.Fatalf("expected unitCost=24.48, got %v", prep.items[0].unitCost)
	}
	if prep.items[0].subtotal != 220320 {
		t.Fatalf("expected subtotal=220320 (9000 * 24.48), got %d", prep.items[0].subtotal)
	}
}

func TestNormalizeAccountingRole(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr error
	}{
		{"", AccountingRolePrimary, nil},
		{"primary", AccountingRolePrimary, nil},
		{"REFERENCE_ONLY", AccountingRoleReferenceOnly, nil},
		{"reference_only", AccountingRoleReferenceOnly, nil},
		{"SECONDARY", "", ErrInvalidAccountingRole},
	}
	for _, tc := range cases {
		got, err := NormalizeAccountingRole(tc.in)
		if !errors.Is(err, tc.wantErr) {
			t.Fatalf("NormalizeAccountingRole(%q) err=%v, want %v", tc.in, err, tc.wantErr)
		}
		if got != tc.want {
			t.Fatalf("NormalizeAccountingRole(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPrepareCommitItemsPrecisionAndValidation(t *testing.T) {
	items, subtotals, err := prepareCommitItems([]CommitPurchaseItemInput{
		{
			RawItemName: "Plastik OPP 9x9",
			UnitName:    "pcs",
			Qty:         9000,
			UnitCost:    24.48,
		},
	}, true)
	if err != nil {
		t.Fatalf("prepareCommitItems unexpected error: %v", err)
	}
	if len(items) != 1 || len(subtotals) != 1 {
		t.Fatalf("unexpected item count: %d", len(items))
	}
	if items[0].unitCost != 24.48 {
		t.Fatalf("expected unitCost 24.48, got %v", items[0].unitCost)
	}
	if subtotals[0] != 220320 {
		t.Fatalf("expected subtotal 220320, got %d", subtotals[0])
	}
	if !items[0].updateHPP {
		t.Fatalf("expected updateHPP to inherit default true")
	}
}


func TestShouldAllowInlineCatalogCreate(t *testing.T) {
	cases := []struct {
		name string
		cur  lockedPurchaseCommitRow
		want bool
	}{
		{
			name: "PRIMARY + BARANG + affectStock=true allows inline catalog create",
			cur:  lockedPurchaseCommitRow{accountingRole: AccountingRolePrimary, expenseCategory: ExpenseBarang, affectStock: true},
			want: true,
		},
		{
			name: "PRIMARY + BARANG + affectStock=false (Arsip Lama) allows inline catalog create with 0 stock",
			cur:  lockedPurchaseCommitRow{accountingRole: AccountingRolePrimary, expenseCategory: ExpenseBarang, affectStock: false},
			want: true,
		},
		{
			name: "PRIMARY + OPERASIONAL blocks inline catalog create",
			cur:  lockedPurchaseCommitRow{accountingRole: AccountingRolePrimary, expenseCategory: ExpenseOperasional, affectStock: false},
			want: false,
		},
		{
			name: "REFERENCE_ONLY blocks inline catalog create",
			cur:  lockedPurchaseCommitRow{accountingRole: AccountingRoleReferenceOnly, expenseCategory: ExpenseBarang, affectStock: false},
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldAllowInlineCatalogCreate(tc.cur); got != tc.want {
				t.Fatalf("shouldAllowInlineCatalogCreate(%+v) = %v, want %v", tc.cur, got, tc.want)
			}
		})
	}
}

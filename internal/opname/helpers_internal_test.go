package opname

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestLayerLabelAndMovementReason(t *testing.T) {
	if got := layerLetter(0); got != "A" {
		t.Fatalf("layer letter 0 = %q, want A", got)
	}
	if got := layerLetter(27); got != "L28" {
		t.Fatalf("layer letter 27 = %q, want L28", got)
	}
	var d pgtype.Date
	if err := d.Scan("2026-08-31"); err != nil {
		t.Fatalf("scan date: %v", err)
	}
	if got := buildLayerLabel(0, d); got != "Lapis A · Exp 08/26" {
		t.Fatalf("layer label = %q", got)
	}
	if got := buildLayerLabel(1, pgtype.Date{}); got != "Lapis B" {
		t.Fatalf("layer label tanpa expiry = %q", got)
	}
	if got := movementReason("  "); got != "OPNAME" {
		t.Fatalf("movement reason kosong = %q", got)
	}
	if got := movementReason(" Hilang "); got != "OPNAME: Hilang" {
		t.Fatalf("movement reason = %q", got)
	}
	if got := roundQty3(1.23456); got != 1.235 {
		t.Fatalf("roundQty3 = %v", got)
	}
}

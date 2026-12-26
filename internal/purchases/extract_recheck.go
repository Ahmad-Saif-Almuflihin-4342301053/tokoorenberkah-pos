package purchases

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"
)

// RecheckDiff summarizes tax_mode or hard_flags changes for a single READY_REVIEW row.
type RecheckDiff struct {
	ID         string
	OldTaxMode string
	NewTaxMode string
	OldFlags   []string
	NewFlags   []string
	Changed    bool
}

// FormatRecheckDiff renders a compact diff line: id | old_tax -> new_tax | old_flags -> new_flags.
func FormatRecheckDiff(d RecheckDiff) string {
	return fmt.Sprintf("%s | %s -> %s | %v -> %v", d.ID, d.OldTaxMode, d.NewTaxMode, d.OldFlags, d.NewFlags)
}

// RecheckExtractionRow re-runs deterministic ValidateExtraction on stored extracted_json
// without calling Vision AI, preserving non-arithmetic flags such as item_asing_perlu_cek.
func RecheckExtractionRow(rawExtractedJSON []byte, oldTaxMode string, oldFlagsJSON []byte) (CheckResult, RecheckDiff, error) {
	var receipt ExtractedReceipt
	if err := json.Unmarshal(rawExtractedJSON, &receipt); err != nil {
		return CheckResult{}, RecheckDiff{}, fmt.Errorf("unmarshal extracted_json: %w", err)
	}

	var oldFlags []string
	if len(oldFlagsJSON) > 0 {
		if err := json.Unmarshal(oldFlagsJSON, &oldFlags); err != nil {
			return CheckResult{}, RecheckDiff{}, fmt.Errorf("unmarshal hard_flags: %w", err)
		}
	}
	if oldFlags == nil {
		oldFlags = []string{}
	}

	checks := ValidateExtraction(receipt)
	if slices.Contains(oldFlags, "item_asing_perlu_cek") {
		checks.HardFlags = appendUniqueFlag(checks.HardFlags, "item_asing_perlu_cek")
	}

	changed := oldTaxMode != checks.TaxMode || !slices.Equal(oldFlags, checks.HardFlags)
	diff := RecheckDiff{
		OldTaxMode: oldTaxMode,
		NewTaxMode: checks.TaxMode,
		OldFlags:   oldFlags,
		NewFlags:   checks.HardFlags,
		Changed:    changed,
	}
	return checks, diff, nil
}

type readyReviewRow struct {
	ID            pgtype.UUID
	ExtractedJSON []byte
	TaxMode       string
	HardFlagsJSON []byte
}

// RecheckReadyReviewExtractions re-validates all purchase_extractions in READY_REVIEW status.
// When apply is false (dry-run), no rows are modified.
func (s *Service) RecheckReadyReviewExtractions(ctx context.Context, apply bool) ([]RecheckDiff, int, error) {
	rows, err := s.listReadyReviewExtractions(ctx)
	if err != nil {
		return nil, 0, err
	}

	var diffs []RecheckDiff
	for _, row := range rows {
		checks, diff, err := RecheckExtractionRow(row.ExtractedJSON, row.TaxMode, row.HardFlagsJSON)
		if err != nil {
			return nil, len(rows), fmt.Errorf("recheck %s: %w", row.ID.String(), err)
		}
		if !diff.Changed {
			continue
		}
		diff.ID = row.ID.String()
		if apply {
			if err := s.applyRecheckUpdate(ctx, row.ID, checks); err != nil {
				return nil, len(rows), fmt.Errorf("update %s: %w", row.ID.String(), err)
			}
		}
		diffs = append(diffs, diff)
	}
	return diffs, len(rows), nil
}

func (s *Service) listReadyReviewExtractions(ctx context.Context) ([]readyReviewRow, error) {
	pgRows, err := s.pool.Query(ctx, `
		SELECT id, extracted_json, COALESCE(tax_mode, ''), COALESCE(hard_flags, '[]'::jsonb)
		FROM purchase_extractions
		WHERE status = 'READY_REVIEW'
		ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer pgRows.Close()

	var out []readyReviewRow
	for pgRows.Next() {
		var r readyReviewRow
		if err := pgRows.Scan(&r.ID, &r.ExtractedJSON, &r.TaxMode, &r.HardFlagsJSON); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, pgRows.Err()
}

func (s *Service) applyRecheckUpdate(ctx context.Context, id pgtype.UUID, checks CheckResult) error {
	flagsBytes, err := json.Marshal(checks.HardFlags)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE purchase_extractions
		SET tax_mode = $2,
		    hard_flags = $3,
		    subtotal_dpp = $4,
		    discount_total = $5,
		    ppn_amount = $6,
		    rounding = $7,
		    grand_total = $8,
		    updated_at = NOW()
		WHERE id = $1
	`, id, checks.TaxMode, flagsBytes, checks.SubtotalDPP, checks.DiscountTotal, checks.PPNAmount, checks.Rounding, checks.GrandTotal)
	return err
}

package purchases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// SplitPurchaseDocumentsResult is returned by POST /api/v1/purchases/{id}/split-documents.
type SplitPurchaseDocumentsResult struct {
	SourcePurchaseID string        `json:"source_purchase_id"`
	CreatedPurchases []PurchaseDTO `json:"created_purchases"`
}

// SplitPurchaseDocuments splits a multi-document extraction on a DRAFT purchase into
// separate child draft purchases (documents[1..n-1]), keeping documents[0] on the source purchase.
// Runs atomically under SELECT ... FOR UPDATE strictly scoped to tenantID.
func (s *Service) SplitPurchaseDocuments(
	ctx context.Context,
	tenantID, purchaseID, actorID pgtype.UUID,
) (SplitPurchaseDocumentsResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SplitPurchaseDocumentsResult{}, fmt.Errorf("begin split documents: %w", err)
	}
	defer tx.Rollback(ctx)

	if err := lockDraftPurchaseForSplit(ctx, tx, tenantID, purchaseID); err != nil {
		return SplitPurchaseDocumentsResult{}, err
	}

	extID, docs, modelUsed, promptVersion, err := loadSplitExtractionDocs(ctx, tx, tenantID, purchaseID)
	if err != nil {
		return SplitPurchaseDocumentsResult{}, err
	}
	if len(docs) <= 1 {
		return SplitPurchaseDocumentsResult{}, fmt.Errorf("%w: ekstraksi tidak memiliki lebih dari 1 dokumen untuk dipisah", ErrInvalidInput)
	}

	created := make([]PurchaseDTO, 0, len(docs)-1)
	for i := 1; i < len(docs); i++ {
		childDTO, err := createSplitChildDraft(ctx, tx, s, tenantID, purchaseID, actorID, docs[i], modelUsed, promptVersion)
		if err != nil {
			return SplitPurchaseDocumentsResult{}, err
		}
		created = append(created, childDTO)
	}

	if err := updateSourceExtractionToFirstDoc(ctx, tx, tenantID, extID, docs[0]); err != nil {
		return SplitPurchaseDocumentsResult{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return SplitPurchaseDocumentsResult{}, fmt.Errorf("commit split documents: %w", err)
	}
	return SplitPurchaseDocumentsResult{
		SourcePurchaseID: purchaseID.String(),
		CreatedPurchases: created,
	}, nil
}

func lockDraftPurchaseForSplit(ctx context.Context, tx pgx.Tx, tenantID, purchaseID pgtype.UUID) error {
	var status string
	err := tx.QueryRow(ctx, `
		SELECT status
		FROM purchases
		WHERE id = $1 AND tenant_id = $2
		FOR UPDATE
	`, purchaseID, tenantID).Scan(&status)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPurchaseNotFound
		}
		return fmt.Errorf("lock purchase for split: %w", err)
	}
	if status == StatusCompleted {
		return fmt.Errorf("%w: pembelian sudah di-commit dan tidak dapat dipisah", ErrInvalidInput)
	}
	return nil
}

func loadSplitExtractionDocs(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID pgtype.UUID,
) (pgtype.UUID, []ExtractedReceipt, string, string, error) {
	var (
		extID         pgtype.UUID
		docsRaw       []byte
		extractedRaw  []byte
		modelUsed     string
		promptVersion string
	)
	err := tx.QueryRow(ctx, `
		SELECT id, documents_json, extracted_json, model_used, prompt_version
		FROM purchase_extractions
		WHERE tenant_id = $1 AND purchase_id = $2
		ORDER BY created_at DESC, id DESC
		LIMIT 1
		FOR UPDATE
	`, tenantID, purchaseID).Scan(&extID, &docsRaw, &extractedRaw, &modelUsed, &promptVersion)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, nil, "", "", ErrExtractionNotFound
		}
		return pgtype.UUID{}, nil, "", "", fmt.Errorf("load latest extraction for split: %w", err)
	}

	var docs []ExtractedReceipt
	if len(docsRaw) > 0 {
		_ = json.Unmarshal(docsRaw, &docs)
	}
	if len(docs) <= 1 && len(extractedRaw) > 0 {
		var root ExtractedReceipt
		if err := json.Unmarshal(extractedRaw, &root); err == nil && len(root.Documents) > 1 {
			docs = root.Documents
		}
	}
	return extID, docs, modelUsed, promptVersion, nil
}

func createSplitChildDraft(
	ctx context.Context,
	tx pgx.Tx,
	s *Service,
	tenantID, parentPurchaseID, actorID pgtype.UUID,
	doc ExtractedReceipt,
	modelUsed, promptVersion string,
) (PurchaseDTO, error) {
	doc.MultiReceiptDetected = false
	doc.Documents = nil
	checks := ValidateExtraction(doc)
	doc.TaxMode = checks.TaxMode

	var childID pgtype.UUID
	invoiceNo := strings.TrimSpace(doc.InvoiceNumber)
	if err := tx.QueryRow(ctx, `
		INSERT INTO purchases (
			tenant_id, parent_purchase_id, accounting_role, invoice_no,
			purchase_date, total_amount, payment_status, status,
			expense_category, affect_stock, notes, created_by
		) VALUES (
			$1, $2, $3, $4,
			CURRENT_DATE, 0, 'UNPAID', 'DRAFT',
			'STOK_DAGANG', true, $5, $6
		)
		RETURNING id
	`,
		tenantID,
		parentPurchaseID,
		AccountingRolePrimary,
		invoiceNo,
		strings.TrimSpace(doc.SupplierName),
		actorID,
	).Scan(&childID); err != nil {
		return PurchaseDTO{}, fmt.Errorf("insert split child purchase: %w", err)
	}

	docBytes, err := json.Marshal(doc)
	if err != nil {
		return PurchaseDTO{}, fmt.Errorf("marshal split doc: %w", err)
	}
	docsArrBytes, _ := json.Marshal([]ExtractedReceipt{doc})
	flagsBytes, _ := json.Marshal(checks.HardFlags)

	if _, err := tx.Exec(ctx, `
		INSERT INTO purchase_extractions (
			tenant_id, purchase_id, status, model_used, prompt_version,
			extracted_json, documents_json, hard_flags, match_suggestions, ai_notes,
			tax_mode, created_by
		) VALUES (
			$1, $2, 'SUCCEEDED', $3, $4,
			$5, $6, $7, '[]'::jsonb, '[]'::jsonb,
			$8, $9
		)
	`,
		tenantID,
		childID,
		modelUsed,
		promptVersion,
		docBytes,
		docsArrBytes,
		flagsBytes,
		checks.TaxMode,
		actorID,
	); err != nil {
		return PurchaseDTO{}, fmt.Errorf("insert split child extraction: %w", err)
	}

	return s.getPurchaseTx(ctx, tx, tenantID, childID)
}

func updateSourceExtractionToFirstDoc(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, extID pgtype.UUID,
	firstDoc ExtractedReceipt,
) error {
	firstDoc.MultiReceiptDetected = false
	firstDoc.Documents = nil
	checks := ValidateExtraction(firstDoc)
	firstDoc.TaxMode = checks.TaxMode

	docBytes, err := json.Marshal(firstDoc)
	if err != nil {
		return fmt.Errorf("marshal first doc: %w", err)
	}
	docsArrBytes, _ := json.Marshal([]ExtractedReceipt{firstDoc})
	if _, err := tx.Exec(ctx, `
		UPDATE purchase_extractions
		SET extracted_json = $3,
		    documents_json = $4,
		    tax_mode = $5,
		    updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`, extID, tenantID, docBytes, docsArrBytes, checks.TaxMode); err != nil {
		return fmt.Errorf("update source extraction after split: %w", err)
	}
	return nil
}

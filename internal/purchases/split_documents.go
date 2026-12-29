package purchases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// SplitPurchaseDocumentsResult is returned by POST /api/v1/purchases/{id}/split-documents.
type SplitPurchaseDocumentsResult struct {
	SourcePurchaseID string               `json:"source_purchase_id"`
	SourcePurchase   PurchaseDTO          `json:"source_purchase"`
	CreatedPurchases []PurchaseDTO        `json:"created_purchases"`
	Children         []PurchaseDTO        `json:"children"`
	Siblings         []PurchaseSiblingDTO `json:"siblings"`
}

type sourcePurchaseForSplit struct {
	id               pgtype.UUID
	parentPurchaseID pgtype.UUID
	supplierID       pgtype.UUID
	invoiceNo        string
	purchaseDate     pgtype.Date
	totalAmount      int64
	paymentStatus    string
	status           string
	expenseCategory  string
	affectStock      bool
	extraMetadata    []byte
}

type splitPhotoRow struct {
	id            pgtype.UUID
	photoKey      string
	photoURL      string
	pageOrder     int
	docType       string
	docTypeCustom string
	note          string
	rotationDeg   int
	createdBy     pgtype.UUID
}

type preparedSplitDoc struct {
	doc          ExtractedReceipt
	checks       CheckResult
	supplierID   pgtype.UUID
	docBytes     []byte
	docsArrBytes []byte
	flagsBytes   []byte
	suggBytes    []byte
	notesBytes   []byte
}

type splitContext struct {
	src           sourcePurchaseForSplit
	extID         pgtype.UUID
	docs          []ExtractedReceipt
	modelUsed     string
	promptVersion string
	sourcePhotos  []splitPhotoRow
	groupRootID   pgtype.UUID
	nextSplitIdx  int
}

// SplitPurchaseDocuments splits a multi-document extraction on a DRAFT/NEEDS_SUPPLIER purchase
// into separate child draft purchases (documents[1..n-1]), keeping documents[0] on the source.
// Runs atomically under SELECT ... FOR UPDATE strictly scoped to tenantID.
func (s *Service) SplitPurchaseDocuments(
	ctx context.Context,
	tenantID, purchaseID, actorID pgtype.UUID,
) (SplitPurchaseDocumentsResult, error) {
	return s.splitPurchaseDocumentsWithRoles(ctx, tenantID, purchaseID, actorID, nil)
}

func (s *Service) splitPurchaseDocumentsWithRoles(
	ctx context.Context,
	tenantID, purchaseID, actorID pgtype.UUID,
	roles []string,
) (SplitPurchaseDocumentsResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SplitPurchaseDocumentsResult{}, fmt.Errorf("begin split documents: %w", err)
	}
	defer tx.Rollback(ctx)

	sc, err := loadSplitContextTx(ctx, tx, tenantID, purchaseID)
	if err != nil {
		return SplitPurchaseDocumentsResult{}, err
	}

	var sourceRole string
	var childRoles []string
	if len(roles) == len(sc.docs) {
		sourceRole = roles[0]
		childRoles = roles[1:]
	}

	childIDs, copiedPhotoIDs, err := createAllSplitChildrenTx(
		ctx, tx, tenantID, sc.groupRootID, actorID, sc.src, sc.docs[1:],
		sc.sourcePhotos, sc.modelUsed, sc.promptVersion, sc.nextSplitIdx, childRoles,
	)
	if err != nil {
		return SplitPurchaseDocumentsResult{}, err
	}
	if err := updateSourceAfterSplitTx(ctx, tx, tenantID, sc.extID, sc.src, sc.docs[0], sc.sourcePhotos, copiedPhotoIDs, sourceRole); err != nil {
		return SplitPurchaseDocumentsResult{}, err
	}

	sourceDTO, children, err := s.loadSplitResultDTOsTx(ctx, tx, tenantID, purchaseID, childIDs)
	if err != nil {
		return SplitPurchaseDocumentsResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SplitPurchaseDocumentsResult{}, fmt.Errorf("commit split documents: %w", err)
	}

	return SplitPurchaseDocumentsResult{
		SourcePurchaseID: purchaseID.String(),
		SourcePurchase:   sourceDTO,
		CreatedPurchases: children,
		Children:         children,
		Siblings:         sourceDTO.Siblings,
	}, nil
}

func loadSplitContextTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID pgtype.UUID,
) (splitContext, error) {
	src, err := lockDraftPurchaseForSplit(ctx, tx, tenantID, purchaseID)
	if err != nil {
		return splitContext{}, err
	}
	extID, docs, modelUsed, promptVersion, err := loadSplitExtractionDocs(ctx, tx, tenantID, purchaseID)
	if err != nil {
		return splitContext{}, err
	}
	if len(docs) <= 1 {
		return splitContext{}, fmt.Errorf("%w: ekstraksi tidak memiliki lebih dari 1 dokumen untuk dipisah", ErrInvalidInput)
	}
	sourcePhotos, err := loadSplitSourcePhotosTx(ctx, tx, tenantID, purchaseID)
	if err != nil {
		return splitContext{}, err
	}
	groupRootID := resolveSplitGroupRoot(purchaseID, src.parentPurchaseID)
	nextSplitIdx, err := nextSplitIndexTx(ctx, tx, tenantID, groupRootID)
	if err != nil {
		return splitContext{}, err
	}
	return splitContext{
		src:           src,
		extID:         extID,
		docs:          docs,
		modelUsed:     modelUsed,
		promptVersion: promptVersion,
		sourcePhotos:  sourcePhotos,
		groupRootID:   groupRootID,
		nextSplitIdx:  nextSplitIdx,
	}, nil
}

func (s *Service) loadSplitResultDTOsTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID pgtype.UUID,
	childIDs []pgtype.UUID,
) (PurchaseDTO, []PurchaseDTO, error) {
	sourceDTO, err := s.getPurchaseTx(ctx, tx, tenantID, purchaseID)
	if err != nil {
		return PurchaseDTO{}, nil, err
	}
	children := make([]PurchaseDTO, 0, len(childIDs))
	for _, cid := range childIDs {
		dto, err := s.getPurchaseTx(ctx, tx, tenantID, cid)
		if err != nil {
			return PurchaseDTO{}, nil, err
		}
		children = append(children, dto)
	}
	return sourceDTO, children, nil
}

func resolveSplitGroupRoot(purchaseID, parentPurchaseID pgtype.UUID) pgtype.UUID {
	if parentPurchaseID.Valid {
		return parentPurchaseID
	}
	return purchaseID
}

func nextSplitIndexTx(ctx context.Context, tx pgx.Tx, tenantID, groupRootID pgtype.UUID) (int, error) {
	var maxIdx int
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(COALESCE((extra_metadata->>'split_index')::int, 1)), 1)
		FROM purchases
		WHERE tenant_id = $1 AND (id = $2 OR parent_purchase_id = $2)
	`, tenantID, groupRootID).Scan(&maxIdx)
	if err != nil {
		return 0, fmt.Errorf("compute next split index: %w", err)
	}
	return maxIdx + 1, nil
}

func lockDraftPurchaseForSplit(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID pgtype.UUID,
) (sourcePurchaseForSplit, error) {
	var src sourcePurchaseForSplit
	err := tx.QueryRow(ctx, `
		SELECT
		    id, parent_purchase_id, supplier_id, invoice_no, purchase_date,
		    total_amount, payment_status, status, expense_category, affect_stock, extra_metadata
		FROM purchases
		WHERE id = $1 AND tenant_id = $2
		FOR UPDATE
	`, purchaseID, tenantID).Scan(
		&src.id, &src.parentPurchaseID, &src.supplierID, &src.invoiceNo, &src.purchaseDate,
		&src.totalAmount, &src.paymentStatus, &src.status, &src.expenseCategory, &src.affectStock, &src.extraMetadata,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return sourcePurchaseForSplit{}, ErrPurchaseNotFound
		}
		return sourcePurchaseForSplit{}, fmt.Errorf("lock purchase for split: %w", err)
	}
	if src.status == StatusCompleted {
		return sourcePurchaseForSplit{}, fmt.Errorf("%w dan tidak dapat dipisah", ErrPurchaseAlreadyCommitted)
	}
	return src, nil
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

func loadSplitSourcePhotosTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID pgtype.UUID,
) ([]splitPhotoRow, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, photo_key, photo_url, page_order, doc_type, doc_type_custom, note, rotation_deg, created_by
		FROM purchase_photos
		WHERE tenant_id = $1 AND purchase_id = $2
		ORDER BY page_order ASC, created_at ASC, id ASC
	`, tenantID, purchaseID)
	if err != nil {
		return nil, fmt.Errorf("load source purchase photos for split: %w", err)
	}
	defer rows.Close()

	var photos []splitPhotoRow
	for rows.Next() {
		var p splitPhotoRow
		if err := rows.Scan(
			&p.id, &p.photoKey, &p.photoURL, &p.pageOrder,
			&p.docType, &p.docTypeCustom, &p.note, &p.rotationDeg, &p.createdBy,
		); err != nil {
			return nil, fmt.Errorf("scan source purchase photo: %w", err)
		}
		photos = append(photos, p)
	}
	return photos, rows.Err()
}

func createAllSplitChildrenTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, groupRootID, actorID pgtype.UUID,
	src sourcePurchaseForSplit,
	childDocs []ExtractedReceipt,
	sourcePhotos []splitPhotoRow,
	modelUsed, promptVersion string,
	startSplitIdx int,
	childRoles []string,
) ([]pgtype.UUID, map[string]struct{}, error) {
	childIDs := make([]pgtype.UUID, 0, len(childDocs))
	copiedPhotoIDs := make(map[string]struct{})
	for i, doc := range childDocs {
		childPhotos := selectPhotosForDocument(sourcePhotos, doc)
		role := AccountingRolePrimary
		if i < len(childRoles) && childRoles[i] != "" {
			role = childRoles[i]
		}
		childID, err := createSplitChildDraft(
			ctx, tx, tenantID, groupRootID, actorID, src, doc, childPhotos,
			modelUsed, promptVersion, startSplitIdx+i, role,
		)
		if err != nil {
			return nil, nil, err
		}
		childIDs = append(childIDs, childID)
		for _, p := range childPhotos {
			copiedPhotoIDs[p.id.String()] = struct{}{}
		}
	}
	return childIDs, copiedPhotoIDs, nil
}

func prepareSplitDocExtraction(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, fallbackSupplierID pgtype.UUID,
	doc ExtractedReceipt,
) (preparedSplitDoc, error) {
	doc.MultiReceiptDetected = false
	doc.Documents = nil
	doc.PageNumbers = resolveDocPageNumbers(doc)
	checks := ValidateExtraction(doc)
	doc.TaxMode = checks.TaxMode

	supplierID := fallbackSupplierID
	if !supplierID.Valid {
		if matched, ok := lookupSupplierByOCRName(ctx, tx, tenantID, doc.SupplierName); ok {
			supplierID = matched
		}
	}

	suggestions, _, foreignFlag, err := MatchReceiptItems(ctx, tx, tenantID, supplierID, doc.SupplierName, doc.Items)
	if err != nil {
		return preparedSplitDoc{}, fmt.Errorf("match split doc items: %w", err)
	}
	if foreignFlag {
		checks.HardFlags = appendUniqueFlag(checks.HardFlags, "item_asing_perlu_cek")
	}

	docBytes, err := json.Marshal(doc)
	if err != nil {
		return preparedSplitDoc{}, fmt.Errorf("marshal split doc: %w", err)
	}
	docsArrBytes, _ := json.Marshal([]ExtractedReceipt{doc})
	flagsBytes, _ := json.Marshal(checks.HardFlags)
	suggBytes, _ := json.Marshal(suggestions)
	notes := doc.Notes
	if notes == nil {
		notes = []string{}
	}
	if !supplierID.Valid && strings.TrimSpace(doc.SupplierName) == "" {
		if suggested, serr := SuggestSuppliersFromAliases(ctx, tx, tenantID, doc.Items); serr == nil {
			notes = appendSupplierAliasSuggestionNote(notes, suggested)
		}
	}
	notesBytes, _ := json.Marshal(notes)

	return preparedSplitDoc{
		doc:          doc,
		checks:       checks,
		supplierID:   supplierID,
		docBytes:     docBytes,
		docsArrBytes: docsArrBytes,
		flagsBytes:   flagsBytes,
		suggBytes:    suggBytes,
		notesBytes:   notesBytes,
	}, nil
}

func createSplitChildDraft(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, groupRootID, actorID pgtype.UUID,
	src sourcePurchaseForSplit,
	doc ExtractedReceipt,
	photos []splitPhotoRow,
	modelUsed, promptVersion string,
	splitIdx int,
	accountingRole string,
) (pgtype.UUID, error) {
	fallbackSupplierID := resolveSplitChildFallbackSupplier(src.supplierID, doc.SupplierName)
	prep, err := prepareSplitDocExtraction(ctx, tx, tenantID, fallbackSupplierID, doc)
	if err != nil {
		return pgtype.UUID{}, err
	}
	// When parent already has an explicit supplier:
	// - empty OCR supplier inherits via resolveSplitChildFallbackSupplier above (stays DRAFT)
	// - non-empty OCR supplier matching parent's supplier name (normalized) also inherits
	// - non-empty OCR supplier for a different/unknown PT stays as resolved (or NULL -> NEEDS_SUPPLIER)
	if !prep.supplierID.Valid && src.supplierID.Valid {
		var srcSupName string
		_ = tx.QueryRow(ctx, `SELECT name FROM suppliers WHERE id = $1 AND tenant_id = $2`, src.supplierID, tenantID).Scan(&srcSupName)
		if shouldInheritParentSupplierByName(srcSupName, prep.doc.SupplierName) {
			prep.supplierID = src.supplierID
		}
	}
	childStatus := StatusDraft
	if !prep.supplierID.Valid {
		childStatus = StatusNeedsSupplier
	}
	if accountingRole != AccountingRoleReferenceOnly {
		accountingRole = AccountingRolePrimary
	}

	purchaseDate := resolveSplitPurchaseDate(prep.doc.PurchaseDate, src.purchaseDate)
	totalAmount := resolveSplitTotalAmount(prep.checks.GrandTotal)
	paymentStatus := resolveSplitPaymentStatus(prep.doc.PaymentStatus, src.paymentStatus)
	expenseCategory, affectStock := resolveSplitExpenseAndStock(prep.doc.DocType, src.expenseCategory, src.affectStock)
	metaBytes := mergeSplitIndexMetadata(nil, splitIdx)

	var childID pgtype.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO purchases (
			tenant_id, supplier_id, parent_purchase_id, accounting_role, invoice_no,
			purchase_date, total_amount, payment_status, status,
			expense_category, affect_stock, notes, extra_metadata, created_by
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7, $8, $9,
			$10, $11, $12, $13, $14
		)
		RETURNING id
	`,
		tenantID,
		prep.supplierID,
		groupRootID,
		accountingRole,
		strings.TrimSpace(prep.doc.InvoiceNumber),
		purchaseDate,
		totalAmount,
		paymentStatus,
		childStatus,
		expenseCategory,
		affectStock,
		strings.TrimSpace(prep.doc.SupplierName),
		metaBytes,
		actorID,
	).Scan(&childID); err != nil {
		return pgtype.UUID{}, fmt.Errorf("insert split child purchase: %w", err)
	}

	if err := copyPhotosToPurchaseTx(ctx, tx, tenantID, childID, actorID, photos); err != nil {
		return pgtype.UUID{}, err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO purchase_extractions (
			tenant_id, purchase_id, status, model_used, prompt_version,
			extracted_json, documents_json, hard_flags, match_suggestions, ai_notes,
			tax_mode, ppn_amount, subtotal_dpp, discount_total, rounding, grand_total, created_by
		) VALUES (
			$1, $2, 'READY_REVIEW', $3, $4,
			$5, $6, $7, $8, $9,
			$10, $11, $12, $13, $14, $15, $16
		)
	`,
		tenantID,
		childID,
		modelUsed,
		promptVersion,
		prep.docBytes,
		prep.docsArrBytes,
		prep.flagsBytes,
		prep.suggBytes,
		prep.notesBytes,
		prep.checks.TaxMode,
		prep.checks.PPNAmount,
		prep.checks.SubtotalDPP,
		prep.checks.DiscountTotal,
		prep.checks.Rounding,
		prep.checks.GrandTotal,
		actorID,
	); err != nil {
		return pgtype.UUID{}, fmt.Errorf("insert split child extraction: %w", err)
	}

	return childID, nil
}

func updateSourceAfterSplitTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, extID pgtype.UUID,
	src sourcePurchaseForSplit,
	firstDoc ExtractedReceipt,
	sourcePhotos []splitPhotoRow,
	copiedPhotoIDs map[string]struct{},
	accountingRole string,
) error {
	prep, err := prepareSplitDocExtraction(ctx, tx, tenantID, src.supplierID, firstDoc)
	if err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE purchase_extractions
		SET status = 'READY_REVIEW',
		    extracted_json = $3,
		    documents_json = $4,
		    hard_flags = $5,
		    match_suggestions = $6,
		    ai_notes = $7,
		    tax_mode = $8,
		    ppn_amount = $9,
		    subtotal_dpp = $10,
		    discount_total = $11,
		    rounding = $12,
		    grand_total = $13,
		    updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`,
		extID, tenantID,
		prep.docBytes, prep.docsArrBytes, prep.flagsBytes, prep.suggBytes, prep.notesBytes,
		prep.checks.TaxMode, prep.checks.PPNAmount, prep.checks.SubtotalDPP,
		prep.checks.DiscountTotal, prep.checks.Rounding, prep.checks.GrandTotal,
	); err != nil {
		return fmt.Errorf("update source extraction after split: %w", err)
	}

	if err := updateSourcePurchaseHeaderTx(ctx, tx, tenantID, src, prep, accountingRole); err != nil {
		return err
	}

	keepPhotos := selectPhotosForDocument(sourcePhotos, prep.doc)
	if err := pruneSourcePhotosAfterSplitTx(ctx, tx, tenantID, src.id, sourcePhotos, keepPhotos, copiedPhotoIDs); err != nil {
		return err
	}
	return refreshSplitExtractionFingerprintTx(ctx, tx, tenantID, src.id, extID)
}

func refreshSplitExtractionFingerprintTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID, extID pgtype.UUID,
) error {
	rows, err := tx.Query(ctx, `
		SELECT tenant_id, photo_key, page_order, doc_type, COALESCE(doc_type_custom, ''), COALESCE(rotation_deg, 0), note
		FROM purchase_photos
		WHERE tenant_id = $1 AND purchase_id = $2
		ORDER BY page_order ASC, created_at ASC, id ASC
	`, tenantID, purchaseID)
	if err != nil {
		return fmt.Errorf("reload source photos for fingerprint: %w", err)
	}
	defer rows.Close()

	var metas []photoMetaRow
	for rows.Next() {
		var m photoMetaRow
		if err := rows.Scan(&m.TenantID, &m.PhotoKey, &m.PageOrder, &m.DocType, &m.DocTypeCustom, &m.RotationDeg, &m.Note); err != nil {
			return fmt.Errorf("scan source photo for fingerprint: %w", err)
		}
		metas = append(metas, m)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate source photos for fingerprint: %w", err)
	}
	fp := computePhotosFingerprint(metas)
	if _, err := tx.Exec(ctx, `
		UPDATE purchase_extractions
		SET photos_fingerprint = $3,
		    updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`, extID, tenantID, fp); err != nil {
		return fmt.Errorf("update source extraction fingerprint after split: %w", err)
	}
	return nil
}

func updateSourcePurchaseHeaderTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID pgtype.UUID,
	src sourcePurchaseForSplit,
	prep preparedSplitDoc,
	accountingRole string,
) error {
	invoiceNo := strings.TrimSpace(prep.doc.InvoiceNumber)
	if invoiceNo == "" {
		invoiceNo = strings.TrimSpace(src.invoiceNo)
	}
	totalAmount := resolveSplitTotalAmount(prep.checks.GrandTotal)
	if totalAmount == 0 {
		totalAmount = src.totalAmount
	}
	metaBytes := mergeSplitIndexMetadata(src.extraMetadata, 1)

	if accountingRole != AccountingRoleReferenceOnly && accountingRole != AccountingRolePrimary {
		if _, err := tx.Exec(ctx, `
			UPDATE purchases
			SET supplier_id = COALESCE(supplier_id, $3),
			    invoice_no = $4,
			    total_amount = $5,
			    extra_metadata = $6,
			    updated_at = NOW()
			WHERE id = $1 AND tenant_id = $2
		`, src.id, tenantID, prep.supplierID, invoiceNo, totalAmount, metaBytes); err != nil {
			return fmt.Errorf("update source purchase header after split: %w", err)
		}
		return nil
	}

	if _, err := tx.Exec(ctx, `
		UPDATE purchases
		SET supplier_id = COALESCE(supplier_id, $3),
		    invoice_no = $4,
		    total_amount = $5,
		    extra_metadata = $6,
		    accounting_role = $7,
		    updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`, src.id, tenantID, prep.supplierID, invoiceNo, totalAmount, metaBytes, accountingRole); err != nil {
		return fmt.Errorf("update source purchase header after split: %w", err)
	}
	return nil
}

func copyPhotosToPurchaseTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, targetPurchaseID, actorID pgtype.UUID,
	photos []splitPhotoRow,
) error {
	for i, p := range photos {
		createdBy := p.createdBy
		if !createdBy.Valid {
			createdBy = actorID
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO purchase_photos (
				tenant_id, purchase_id, photo_key, photo_url, page_order,
				doc_type, doc_type_custom, note, rotation_deg, created_by
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		`,
			tenantID, targetPurchaseID, p.photoKey, p.photoURL, i+1,
			p.docType, p.docTypeCustom, p.note, p.rotationDeg, createdBy,
		); err != nil {
			return fmt.Errorf("copy split purchase photo: %w", err)
		}
	}
	if len(photos) > 0 {
		return syncPurchaseReceiptPhotoURL(ctx, tx, tenantID, targetPurchaseID)
	}
	return nil
}

func pruneSourcePhotosAfterSplitTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID pgtype.UUID,
	sourcePhotos, keepPhotos []splitPhotoRow,
	copiedPhotoIDs map[string]struct{},
) error {
	if len(keepPhotos) == 0 || len(keepPhotos) >= len(sourcePhotos) {
		return nil
	}
	keepSet := make(map[string]struct{}, len(keepPhotos))
	for _, p := range keepPhotos {
		keepSet[p.id.String()] = struct{}{}
	}

	deleted := false
	for _, p := range sourcePhotos {
		pid := p.id.String()
		if _, keep := keepSet[pid]; keep {
			continue
		}
		if _, copied := copiedPhotoIDs[pid]; !copied {
			continue
		}
		if _, err := tx.Exec(ctx, `
			DELETE FROM purchase_photos
			WHERE id = $1 AND purchase_id = $2 AND tenant_id = $3
		`, p.id, purchaseID, tenantID); err != nil {
			return fmt.Errorf("prune moved source photo after split: %w", err)
		}
		deleted = true
	}
	if deleted {
		return syncPurchaseReceiptPhotoURL(ctx, tx, tenantID, purchaseID)
	}
	return nil
}

func resolveDocPageNumbers(doc ExtractedReceipt) []int {
	if explicit := mergePageNumbers(doc.PageNumbers); len(explicit) > 0 {
		return explicit
	}
	return collectItemSourcePages(doc.Items)
}

func selectPhotosForDocument(sourcePhotos []splitPhotoRow, doc ExtractedReceipt) []splitPhotoRow {
	if len(sourcePhotos) == 0 {
		return nil
	}
	pages := resolveDocPageNumbers(doc)
	if len(pages) == 0 {
		return sourcePhotos
	}
	if matched := matchPhotosByPageOrder(sourcePhotos, pages); len(matched) > 0 {
		return matched
	}
	if matched := matchPhotosByPosition(sourcePhotos, pages); len(matched) > 0 {
		return matched
	}
	return sourcePhotos
}

func matchPhotosByPageOrder(sourcePhotos []splitPhotoRow, pages []int) []splitPhotoRow {
	pageSet := make(map[int]struct{}, len(pages))
	for _, p := range pages {
		pageSet[p] = struct{}{}
	}
	out := make([]splitPhotoRow, 0, len(pages))
	for _, ph := range sourcePhotos {
		if _, ok := pageSet[ph.pageOrder]; ok {
			out = append(out, ph)
		}
	}
	return out
}

func matchPhotosByPosition(sourcePhotos []splitPhotoRow, pages []int) []splitPhotoRow {
	seen := make(map[int]struct{}, len(pages))
	out := make([]splitPhotoRow, 0, len(pages))
	for _, p := range pages {
		if p < 1 || p > len(sourcePhotos) {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, sourcePhotos[p-1])
	}
	return out
}

func resolveSplitPurchaseDate(raw string, fallback pgtype.Date) pgtype.Date {
	if d, err := ParseOptionalDate(raw); err == nil && d.Valid {
		return d
	}
	if fallback.Valid {
		return fallback
	}
	now := time.Now().UTC()
	return pgtype.Date{
		Time:  time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC),
		Valid: true,
	}
}

func resolveSplitTotalAmount(grandTotal *float64) int64 {
	if grandTotal == nil || *grandTotal <= 0 {
		return 0
	}
	return int64(math.Round(*grandTotal))
}

func resolveSplitChildFallbackSupplier(srcSupplierID pgtype.UUID, docSupplierName string) pgtype.UUID {
	if srcSupplierID.Valid && strings.TrimSpace(docSupplierName) == "" {
		return srcSupplierID
	}
	return pgtype.UUID{}
}

func shouldInheritParentSupplierByName(srcSupplierName, docSupplierName string) bool {
	docKey := normalizeSupplierLookupKey(docSupplierName)
	srcKey := normalizeSupplierLookupKey(srcSupplierName)
	return suppliersMatchNormalized(srcKey, docKey)
}

// suppliersMatchNormalized returns true when keys match exactly or one is a
// significant left-truncated suffix (>= 2 words, >= 10 chars, >= 45% length)
// of the other, handling clipped PT headers on receipt photos.
func suppliersMatchNormalized(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	shorter, longer := a, b
	if len(shorter) > len(longer) {
		shorter, longer = longer, shorter
	}
	if len(strings.Fields(shorter)) < 2 || len(shorter) < 10 {
		return false
	}
	if !strings.HasSuffix(longer, shorter) {
		return false
	}
	return float64(len(shorter))/float64(len(longer)) >= 0.45
}

func resolveSplitPaymentStatus(raw, fallback string) string {
	if norm, err := NormalizePaymentStatus(raw); err == nil {
		return norm
	}
	if norm, err := NormalizePaymentStatus(fallback); err == nil {
		return norm
	}
	return PaymentUnpaid
}

func resolveSplitExpenseCategory(srcCategory string) string {
	if norm, err := NormalizeExpenseCategory(srcCategory); err == nil {
		return norm
	}
	return ExpenseBarang
}

func resolveSplitExpenseAndStock(docType, srcCategory string, srcAffectStock bool) (string, bool) {
	dt := strings.ToUpper(strings.TrimSpace(docType))
	if dt == DocTypeBiaya || dt == ExpenseOperasional {
		return ExpenseOperasional, false
	}
	return resolveSplitExpenseCategory(srcCategory), srcAffectStock
}

func mergeSplitIndexMetadata(existing []byte, splitIdx int) []byte {
	m := make(map[string]any)
	if len(existing) > 0 {
		_ = json.Unmarshal(existing, &m)
	}
	if _, has := m["split_index"]; !has {
		m["split_index"] = splitIdx
	}
	b, err := json.Marshal(m)
	if err != nil {
		return []byte(fmt.Sprintf(`{"split_index":%d}`, splitIdx))
	}
	return b
}

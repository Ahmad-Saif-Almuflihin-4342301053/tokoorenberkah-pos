package purchases

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/storage"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	PaymentUnknown = "UNKNOWN"

	ExpenseUnset       = "UNSET"
	ExpenseBarang      = "BARANG"
	ExpenseOperasional = "OPERASIONAL"

	DocTypeAuto       = "AUTO"
	DocTypeFaktur     = "FAKTUR"
	DocTypeSementara  = "SEMENTARA"
	DocTypeSuratJalan = "SURAT_JALAN"
	DocTypePelunasan  = "PELUNASAN"
	DocTypeKonsinyasi = "KONSINYASI"
	DocTypeRetur      = "RETUR"
	DocTypeBiaya      = "BIAYA"
	DocTypeLanjutan   = "LANJUTAN"
	DocTypeLainnya    = "LAINNYA"
)

var ErrPhotoNotFound = errors.New("foto nota tidak ditemukan")

// PurchasePhotoDTO represents a single photo attached to a purchase/expense receipt.
type PurchasePhotoDTO struct {
	ID            string `json:"id"`
	PurchaseID    string `json:"purchase_id"`
	PhotoKey      string `json:"photo_key"`
	PhotoURL      string `json:"photo_url"`
	PageOrder     int    `json:"page_order"`
	DocType       string `json:"doc_type"`
	DocTypeCustom string `json:"doc_type_custom"`
	Note          string `json:"note"`
	RotationDeg   int    `json:"rotation_deg"`
	CreatedBy     string `json:"created_by,omitempty"`
	CreatedAt     string `json:"created_at"`
}

// AddPurchasePhotoInput holds optional metadata when uploading a receipt photo.
type AddPurchasePhotoInput struct {
	DocType       string `json:"doc_type"`
	DocTypeCustom string `json:"doc_type_custom"`
	Note          string `json:"note"`
	RotationDeg   int    `json:"rotation_deg"`
}

// UpdatePurchasePhotoInput represents a partial update payload for PATCH /purchases/{id}/photos/{photoId}.
type UpdatePurchasePhotoInput struct {
	DocType       *string `json:"doc_type,omitempty"`
	DocTypeCustom *string `json:"doc_type_custom,omitempty"`
	Note          *string `json:"note,omitempty"`
	RotationDeg   *int    `json:"rotation_deg,omitempty"`
	PageOrder     *int    `json:"page_order,omitempty"`
}

// SplitPurchasePhotoResult returns both the updated source purchase and the newly created purchase.
type SplitPurchasePhotoResult struct {
	SourcePurchase PurchaseDTO `json:"source_purchase"`
	NewPurchase    PurchaseDTO `json:"new_purchase"`
}

// NormalizeExpenseCategory validates and normalizes purchase expense_category.
func NormalizeExpenseCategory(s string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "", ExpenseUnset:
		return ExpenseUnset, nil
	case ExpenseBarang:
		return ExpenseBarang, nil
	case ExpenseOperasional:
		return ExpenseOperasional, nil
	default:
		return "", fmt.Errorf("%w: expense_category harus UNSET, BARANG, atau OPERASIONAL", ErrInvalidInput)
	}
}

// NormalizeDocType validates and normalizes purchase_photos.doc_type.
func NormalizeDocType(s string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "", DocTypeAuto:
		return DocTypeAuto, nil
	case DocTypeFaktur, DocTypeSementara, DocTypeSuratJalan, DocTypePelunasan,
		DocTypeKonsinyasi, DocTypeRetur, DocTypeBiaya, DocTypeLanjutan, DocTypeLainnya:
		return strings.ToUpper(strings.TrimSpace(s)), nil
	default:
		return "", fmt.Errorf("%w: doc_type tidak valid", ErrInvalidInput)
	}
}

// ValidateRotationDeg ensures rotation_deg is one of 0, 90, 180, 270.
func ValidateRotationDeg(deg int) error {
	switch deg {
	case 0, 90, 180, 270:
		return nil
	default:
		return fmt.Errorf("%w: rotation_deg harus 0, 90, 180, atau 270", ErrInvalidInput)
	}
}

func formatUUID(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}
	return u.String()
}

func resolvePhotoPublicURL(store storage.Store, key string) string {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return ""
	}
	if store == nil {
		return trimmed
	}
	return store.PublicURL(trimmed)
}

func ensurePurchaseExists(ctx context.Context, rq rowQuerier, tenantID, purchaseID pgtype.UUID) error {
	var exists pgtype.UUID
	err := rq.QueryRow(ctx, `
		SELECT id FROM purchases
		WHERE id = $1 AND tenant_id = $2
		LIMIT 1
	`, purchaseID, tenantID).Scan(&exists)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPurchaseNotFound
		}
		return fmt.Errorf("verify purchase ownership: %w", err)
	}
	return nil
}

func syncPurchaseReceiptPhotoURL(ctx context.Context, tx pgx.Tx, tenantID, purchaseID pgtype.UUID) error {
	var firstKey string
	err := tx.QueryRow(ctx, `
		SELECT photo_key
		FROM purchase_photos
		WHERE tenant_id = $1 AND purchase_id = $2
		ORDER BY page_order ASC, created_at ASC
		LIMIT 1
	`, tenantID, purchaseID).Scan(&firstKey)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("query first purchase photo: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE purchases
		SET receipt_photo_url = $3,
		    updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`, purchaseID, tenantID, firstKey); err != nil {
		return fmt.Errorf("sync purchase receipt_photo_url: %w", err)
	}
	return nil
}

// AddPurchasePhoto validates tenant ownership before storing the image, then inserts a purchase_photos row.
func (s *Service) AddPurchasePhoto(
	ctx context.Context,
	tenantID, purchaseID, actorID pgtype.UUID,
	filename, contentType string,
	data []byte,
	in AddPurchasePhotoInput,
) (PurchasePhotoDTO, error) {
	if s.store == nil {
		return PurchasePhotoDTO{}, ErrStorageUnavailable
	}
	docType, err := NormalizeDocType(in.DocType)
	if err != nil {
		return PurchasePhotoDTO{}, err
	}
	if err := ValidateRotationDeg(in.RotationDeg); err != nil {
		return PurchasePhotoDTO{}, err
	}
	if err := ensurePurchaseExists(ctx, s.pool, tenantID, purchaseID); err != nil {
		return PurchasePhotoDTO{}, err
	}

	key, err := s.store.Put(ctx, tenantID.String(), filename, contentType, data)
	if err != nil {
		return PurchasePhotoDTO{}, fmt.Errorf("%w: %s", ErrInvalidInput, err.Error())
	}

	return s.insertPurchasePhotoTx(ctx, tenantID, purchaseID, actorID, key, docType, in)
}

func (s *Service) insertPurchasePhotoTx(
	ctx context.Context,
	tenantID, purchaseID, actorID pgtype.UUID,
	key, docType string,
	in AddPurchasePhotoInput,
) (PurchasePhotoDTO, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PurchasePhotoDTO{}, fmt.Errorf("begin add purchase photo: %w", err)
	}
	defer tx.Rollback(ctx)

	var nextOrder int
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(page_order), 0) + 1
		FROM purchase_photos
		WHERE tenant_id = $1 AND purchase_id = $2
	`, tenantID, purchaseID).Scan(&nextOrder); err != nil {
		return PurchasePhotoDTO{}, fmt.Errorf("compute next page_order: %w", err)
	}

	publicURL := s.store.PublicURL(key)
	var (
		photoID   pgtype.UUID
		createdAt pgtype.Timestamptz
	)
	if err := tx.QueryRow(ctx, `
		INSERT INTO purchase_photos (
			tenant_id, purchase_id, photo_key, photo_url, page_order,
			doc_type, doc_type_custom, note, rotation_deg, created_by
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id, created_at
	`, tenantID, purchaseID, key, publicURL, nextOrder,
		docType, strings.TrimSpace(in.DocTypeCustom), strings.TrimSpace(in.Note), in.RotationDeg, actorID,
	).Scan(&photoID, &createdAt); err != nil {
		return PurchasePhotoDTO{}, fmt.Errorf("insert purchase photo: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE purchases
		SET receipt_photo_url = CASE WHEN receipt_photo_url = '' THEN $3 ELSE receipt_photo_url END,
		    updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`, purchaseID, tenantID, key); err != nil {
		return PurchasePhotoDTO{}, fmt.Errorf("update purchase receipt_photo_url: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return PurchasePhotoDTO{}, fmt.Errorf("commit add purchase photo: %w", err)
	}

	return PurchasePhotoDTO{
		ID:            photoID.String(),
		PurchaseID:    purchaseID.String(),
		PhotoKey:      key,
		PhotoURL:      publicURL,
		PageOrder:     nextOrder,
		DocType:       docType,
		DocTypeCustom: strings.TrimSpace(in.DocTypeCustom),
		Note:          strings.TrimSpace(in.Note),
		RotationDeg:   in.RotationDeg,
		CreatedBy:     formatUUID(actorID),
		CreatedAt:     formatTimestamptz(createdAt),
	}, nil
}

// UpdatePurchasePhoto partially updates metadata on a single purchase_photos row.
func (s *Service) UpdatePurchasePhoto(
	ctx context.Context,
	tenantID, purchaseID, photoID pgtype.UUID,
	in UpdatePurchasePhotoInput,
) (PurchasePhotoDTO, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PurchasePhotoDTO{}, fmt.Errorf("begin update purchase photo: %w", err)
	}
	defer tx.Rollback(ctx)

	cur, err := loadPurchasePhotoForUpdate(ctx, tx, tenantID, purchaseID, photoID)
	if err != nil {
		return PurchasePhotoDTO{}, err
	}
	if err := applyPurchasePhotoUpdates(&cur, in); err != nil {
		return PurchasePhotoDTO{}, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE purchase_photos
		SET doc_type = $4,
		    doc_type_custom = $5,
		    note = $6,
		    rotation_deg = $7,
		    page_order = $8
		WHERE id = $1 AND purchase_id = $2 AND tenant_id = $3
	`, photoID, purchaseID, tenantID, cur.DocType, cur.DocTypeCustom, cur.Note, cur.RotationDeg, cur.PageOrder); err != nil {
		return PurchasePhotoDTO{}, fmt.Errorf("update purchase photo: %w", err)
	}

	if in.PageOrder != nil {
		if err := syncPurchaseReceiptPhotoURL(ctx, tx, tenantID, purchaseID); err != nil {
			return PurchasePhotoDTO{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return PurchasePhotoDTO{}, fmt.Errorf("commit update purchase photo: %w", err)
	}

	cur.PhotoURL = resolvePhotoPublicURL(s.store, cur.PhotoKey)
	return cur, nil
}

func loadPurchasePhotoForUpdate(ctx context.Context, tx pgx.Tx, tenantID, purchaseID, photoID pgtype.UUID) (PurchasePhotoDTO, error) {
	var (
		dto       PurchasePhotoDTO
		createdBy pgtype.UUID
		createdAt pgtype.Timestamptz
	)
	err := tx.QueryRow(ctx, `
		SELECT id, purchase_id, photo_key, photo_url, page_order,
		       doc_type, doc_type_custom, note, rotation_deg, created_by, created_at
		FROM purchase_photos
		WHERE id = $1 AND purchase_id = $2 AND tenant_id = $3
		FOR UPDATE
	`, photoID, purchaseID, tenantID).Scan(
		&photoID, &purchaseID, &dto.PhotoKey, &dto.PhotoURL, &dto.PageOrder,
		&dto.DocType, &dto.DocTypeCustom, &dto.Note, &dto.RotationDeg, &createdBy, &createdAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PurchasePhotoDTO{}, ErrPhotoNotFound
		}
		return PurchasePhotoDTO{}, fmt.Errorf("load purchase photo: %w", err)
	}
	dto.ID = photoID.String()
	dto.PurchaseID = purchaseID.String()
	dto.CreatedBy = formatUUID(createdBy)
	dto.CreatedAt = formatTimestamptz(createdAt)
	return dto, nil
}

func applyPurchasePhotoUpdates(cur *PurchasePhotoDTO, in UpdatePurchasePhotoInput) error {
	if in.DocType != nil {
		norm, err := NormalizeDocType(*in.DocType)
		if err != nil {
			return err
		}
		cur.DocType = norm
	}
	if in.DocTypeCustom != nil {
		cur.DocTypeCustom = strings.TrimSpace(*in.DocTypeCustom)
	}
	if in.Note != nil {
		cur.Note = strings.TrimSpace(*in.Note)
	}
	if in.RotationDeg != nil {
		if err := ValidateRotationDeg(*in.RotationDeg); err != nil {
			return err
		}
		cur.RotationDeg = *in.RotationDeg
	}
	if in.PageOrder != nil {
		if *in.PageOrder < 1 {
			return fmt.Errorf("%w: page_order minimal 1", ErrInvalidInput)
		}
		cur.PageOrder = *in.PageOrder
	}
	return nil
}

// DeletePurchasePhoto removes a photo row and resynchronizes purchases.receipt_photo_url.
func (s *Service) DeletePurchasePhoto(ctx context.Context, tenantID, purchaseID, photoID pgtype.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete purchase photo: %w", err)
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `
		DELETE FROM purchase_photos
		WHERE id = $1 AND purchase_id = $2 AND tenant_id = $3
	`, photoID, purchaseID, tenantID)
	if err != nil {
		return fmt.Errorf("delete purchase photo: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrPhotoNotFound
	}

	if err := syncPurchaseReceiptPhotoURL(ctx, tx, tenantID, purchaseID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete purchase photo: %w", err)
	}
	return nil
}

// SplitPurchasePhoto atomically moves one photo to a new NEEDS_SUPPLIER purchase.
func (s *Service) SplitPurchasePhoto(
	ctx context.Context,
	tenantID, purchaseID, photoID, actorID pgtype.UUID,
) (SplitPurchasePhotoResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SplitPurchasePhotoResult{}, fmt.Errorf("begin split purchase photo: %w", err)
	}
	defer tx.Rollback(ctx)

	purchaseDate, expenseCategory, affectStock, photoKey, err := loadSplitSource(ctx, tx, tenantID, purchaseID, photoID)
	if err != nil {
		return SplitPurchasePhotoResult{}, err
	}

	newPurchaseID, err := createSplitTargetPurchase(ctx, tx, tenantID, purchaseID, photoID, actorID, purchaseDate, expenseCategory, affectStock, photoKey)
	if err != nil {
		return SplitPurchasePhotoResult{}, err
	}

	sourceDTO, err := s.getPurchaseTx(ctx, tx, tenantID, purchaseID)
	if err != nil {
		return SplitPurchasePhotoResult{}, err
	}
	newDTO, err := s.getPurchaseTx(ctx, tx, tenantID, newPurchaseID)
	if err != nil {
		return SplitPurchasePhotoResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SplitPurchasePhotoResult{}, fmt.Errorf("commit split purchase photo: %w", err)
	}

	return SplitPurchasePhotoResult{
		SourcePurchase: sourceDTO,
		NewPurchase:    newDTO,
	}, nil
}

func loadSplitSource(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID, photoID pgtype.UUID,
) (pgtype.Date, string, bool, string, error) {
	var photoCount int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM purchase_photos
		WHERE tenant_id = $1 AND purchase_id = $2
	`, tenantID, purchaseID).Scan(&photoCount); err != nil {
		return pgtype.Date{}, "", false, "", fmt.Errorf("count purchase photos: %w", err)
	}
	if photoCount <= 1 {
		return pgtype.Date{}, "", false, "", fmt.Errorf("%w: tidak dapat memisah nota yang hanya memiliki 1 foto", ErrInvalidInput)
	}

	var (
		purchaseDate    pgtype.Date
		expenseCategory string
		affectStock     bool
	)
	if err := tx.QueryRow(ctx, `
		SELECT purchase_date, expense_category, affect_stock
		FROM purchases
		WHERE id = $1 AND tenant_id = $2
		FOR UPDATE
	`, purchaseID, tenantID).Scan(&purchaseDate, &expenseCategory, &affectStock); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.Date{}, "", false, "", ErrPurchaseNotFound
		}
		return pgtype.Date{}, "", false, "", fmt.Errorf("load source purchase: %w", err)
	}

	var photoKey string
	if err := tx.QueryRow(ctx, `
		SELECT photo_key FROM purchase_photos
		WHERE id = $1 AND purchase_id = $2 AND tenant_id = $3
		FOR UPDATE
	`, photoID, purchaseID, tenantID).Scan(&photoKey); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.Date{}, "", false, "", ErrPhotoNotFound
		}
		return pgtype.Date{}, "", false, "", fmt.Errorf("load photo for split: %w", err)
	}
	return purchaseDate, expenseCategory, affectStock, photoKey, nil
}

func createSplitTargetPurchase(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID, photoID, actorID pgtype.UUID,
	purchaseDate pgtype.Date,
	expenseCategory string,
	affectStock bool,
	photoKey string,
) (pgtype.UUID, error) {
	var newPurchaseID pgtype.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO purchases (
			tenant_id, supplier_id, invoice_no, purchase_date, total_amount,
			payment_status, status, receipt_photo_url, expense_category, affect_stock, created_by
		)
		VALUES ($1, NULL, '', $2, 0, $3, $4, $5, $6, $7, $8)
		RETURNING id
	`, tenantID, purchaseDate, PaymentUnknown, StatusNeedsSupplier, photoKey, expenseCategory, affectStock, actorID,
	).Scan(&newPurchaseID); err != nil {
		return pgtype.UUID{}, fmt.Errorf("insert split purchase: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE purchase_photos
		SET purchase_id = $4, page_order = 1
		WHERE id = $1 AND purchase_id = $2 AND tenant_id = $3
	`, photoID, purchaseID, tenantID, newPurchaseID); err != nil {
		return pgtype.UUID{}, fmt.Errorf("move photo to split purchase: %w", err)
	}

	if err := syncPurchaseReceiptPhotoURL(ctx, tx, tenantID, purchaseID); err != nil {
		return pgtype.UUID{}, err
	}
	return newPurchaseID, nil
}

func loadPhotosForPurchases(
	ctx context.Context,
	rq rowQuerier,
	tenantID pgtype.UUID,
	purchaseIDs []pgtype.UUID,
	store storage.Store,
) (map[string][]PurchasePhotoDTO, error) {
	result := make(map[string][]PurchasePhotoDTO, len(purchaseIDs))
	if len(purchaseIDs) == 0 {
		return result, nil
	}

	rows, err := rq.Query(ctx, `
		SELECT id, purchase_id, photo_key, photo_url, page_order,
		       doc_type, doc_type_custom, note, rotation_deg, created_by, created_at
		FROM purchase_photos
		WHERE tenant_id = $1 AND purchase_id = ANY($2)
		ORDER BY page_order ASC, created_at ASC
	`, tenantID, purchaseIDs)
	if err != nil {
		return nil, fmt.Errorf("batch list purchase photos: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		photo, err := scanPurchasePhotoRow(rows, store)
		if err != nil {
			return nil, fmt.Errorf("scan purchase photo: %w", err)
		}
		result[photo.PurchaseID] = append(result[photo.PurchaseID], photo)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate purchase photos: %w", err)
	}
	return result, nil
}

func scanPurchasePhotoRow(row scanner, store storage.Store) (PurchasePhotoDTO, error) {
	var (
		id, purchaseID pgtype.UUID
		photoKey       string
		photoURL       string
		pageOrder      int
		docType        string
		docTypeCustom  string
		note           string
		rotationDeg    int
		createdBy      pgtype.UUID
		createdAt      pgtype.Timestamptz
	)
	if err := row.Scan(
		&id, &purchaseID, &photoKey, &photoURL, &pageOrder,
		&docType, &docTypeCustom, &note, &rotationDeg, &createdBy, &createdAt,
	); err != nil {
		return PurchasePhotoDTO{}, err
	}
	return PurchasePhotoDTO{
		ID:            id.String(),
		PurchaseID:    purchaseID.String(),
		PhotoKey:      photoKey,
		PhotoURL:      resolvePhotoPublicURL(store, photoKey),
		PageOrder:     pageOrder,
		DocType:       docType,
		DocTypeCustom: docTypeCustom,
		Note:          note,
		RotationDeg:   rotationDeg,
		CreatedBy:     formatUUID(createdBy),
		CreatedAt:     formatTimestamptz(createdAt),
	}, nil
}

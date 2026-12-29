package purchases

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/storage"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	StatusDraft         = "DRAFT"
	StatusNeedsSupplier = "NEEDS_SUPPLIER"
	StatusCompleted     = "COMPLETED"

	PaymentUnpaid  = "UNPAID"
	PaymentPartial = "PARTIAL"
	PaymentPaid    = "PAID"

	AccountingRolePrimary       = "PRIMARY"
	AccountingRoleReferenceOnly = "REFERENCE_ONLY"

	DefaultListLimit int32 = 100
	MaxListLimit     int32 = 500
)

var (
	ErrSupplierNotFound         = errors.New("supplier tidak ditemukan")
	ErrPurchaseNotFound         = errors.New("faktur pembelian tidak ditemukan")
	ErrProductNotFound          = errors.New("barang tidak ditemukan")
	ErrInvalidInput             = errors.New("input tidak valid")
	ErrInvalidStatus            = errors.New("status pembelian harus DRAFT, NEEDS_SUPPLIER, atau COMPLETED")
	ErrInvalidPaymentStatus     = errors.New("status pembayaran harus UNPAID, PARTIAL, PAID, atau UNKNOWN")
	ErrInvalidAccountingRole    = errors.New("accounting_role harus PRIMARY atau REFERENCE_ONLY")
	ErrStorageUnavailable       = errors.New("penyimpanan file bukti tidak tersedia")
	ErrUnknownUnitConversion    = errors.New("satuan barang belum terdaftar di konversi produk")
	ErrPurchaseAlreadyCommitted = errors.New("faktur pembelian sudah pernah di-commit")
	ErrUnitHasCustomerPrices    = errors.New("satuan masih memiliki harga khusus pelanggan aktif dan tidak dapat dihapus")
)

// SupplierDTO represents a tenant-scoped supplier record.
type SupplierDTO struct {
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	Phone         string          `json:"phone"`
	Address       string          `json:"address"`
	Notes         string          `json:"notes"`
	SalesContacts json.RawMessage `json:"sales_contacts"`
	IsActive      bool            `json:"is_active"`
	CreatedAt     string          `json:"created_at"`
	UpdatedAt     string          `json:"updated_at"`
}

// CreateSupplierInput represents the payload for creating a supplier.
type CreateSupplierInput struct {
	Name          string          `json:"name"`
	Phone         string          `json:"phone"`
	Address       string          `json:"address"`
	Notes         string          `json:"notes"`
	SalesContacts json.RawMessage `json:"sales_contacts,omitempty"`
	IsActive      *bool           `json:"is_active,omitempty"`
}

// UpdateSupplierInput represents a partial update payload for a supplier.
type UpdateSupplierInput struct {
	Name          *string          `json:"name,omitempty"`
	Phone         *string          `json:"phone,omitempty"`
	Address       *string          `json:"address,omitempty"`
	Notes         *string          `json:"notes,omitempty"`
	SalesContacts *json.RawMessage `json:"sales_contacts,omitempty"`
	IsActive      *bool            `json:"is_active,omitempty"`
}

// PurchaseItemDTO represents a single line item on a purchase invoice.
type PurchaseItemDTO struct {
	ID          string  `json:"id"`
	PurchaseID  string  `json:"purchase_id"`
	ProductID   string  `json:"product_id,omitempty"`
	RawItemName string  `json:"raw_item_name"`
	UnitName    string  `json:"unit_name"`
	Qty         float64 `json:"qty"`
	UnitCost    float64 `json:"unit_cost"`
	Subtotal    int64   `json:"subtotal"`
	ExpiryDate  string  `json:"expiry_date,omitempty"`
	BatchID     string  `json:"batch_id,omitempty"`
}

// PurchaseSiblingDTO summarizes one member of a split purchase relay group (Nota 1/N .. N/N).
type PurchaseSiblingDTO struct {
	ID           string `json:"id"`
	Index        int    `json:"index"`
	Total        int    `json:"total"`
	InvoiceNo    string `json:"invoice_no"`
	SupplierName string `json:"supplier_name,omitempty"`
	Status       string `json:"status"`
	TotalAmount  int64  `json:"total_amount"`
	PhotoCount   int    `json:"photo_count"`
}

// PurchaseDTO represents a purchase invoice with its supplier info and items.
type PurchaseDTO struct {
	ID                  string               `json:"id"`
	SupplierID          string               `json:"supplier_id,omitempty"`
	SupplierName        string               `json:"supplier_name,omitempty"`
	ParentPurchaseID    string               `json:"parent_purchase_id,omitempty"`
	AccountingRole      string               `json:"accounting_role"`
	AppliedExtractionID string               `json:"applied_extraction_id,omitempty"`
	CommittedAt         string               `json:"committed_at,omitempty"`
	SalesName           string               `json:"sales_name,omitempty"`
	DueDate             string               `json:"due_date,omitempty"`
	InvoiceNo           string               `json:"invoice_no"`
	PurchaseDate        string               `json:"purchase_date"`
	TotalAmount         int64                `json:"total_amount"`
	PaymentStatus       string               `json:"payment_status"`
	Status              string               `json:"status"`
	ReceiptPhotoURL     string               `json:"receipt_photo_url"`
	ExpenseCategory     string               `json:"expense_category"`
	AffectStock         bool                 `json:"affect_stock"`
	Notes               string               `json:"notes"`
	ExtraMetadata       json.RawMessage      `json:"extra_metadata,omitempty"`
	ExtractionStatus    string               `json:"extraction_status,omitempty"`
	ExtractionHasIssue  bool                 `json:"extraction_has_issue,omitempty"`
	CreatedBy           string               `json:"created_by,omitempty"`
	CreatedAt           string               `json:"created_at"`
	UpdatedAt           string               `json:"updated_at"`
	Items               []PurchaseItemDTO    `json:"items"`
	Photos              []PurchasePhotoDTO   `json:"photos"`
	Siblings            []PurchaseSiblingDTO `json:"siblings,omitempty"`
}

// ListPurchasesFilter filters GET /api/v1/purchases strictly within a tenant.
type ListPurchasesFilter struct {
	Status          string
	SupplierID      pgtype.UUID
	Q               string
	ExpenseCategory string
	DocType         string
	PaymentStatus   string
	DateFrom        string
	DateTo          string
	Limit           int32
}

// CreatePurchaseItemInput represents one line item in a create purchase request.
type CreatePurchaseItemInput struct {
	ProductID   string  `json:"product_id,omitempty"`
	RawItemName string  `json:"raw_item_name"`
	UnitName    string  `json:"unit_name"`
	Qty         float64 `json:"qty"`
	UnitCost    float64 `json:"unit_cost"`
	Subtotal    *int64  `json:"subtotal,omitempty"`
	ExpiryDate  string  `json:"expiry_date,omitempty"`
	CreateBatch *bool   `json:"create_batch,omitempty"`
}

// CreatePurchaseInput represents the payload for POST /api/v1/purchases.
type CreatePurchaseInput struct {
	SupplierID      string                    `json:"supplier_id,omitempty"`
	InvoiceNo       string                    `json:"invoice_no"`
	PurchaseDate    string                    `json:"purchase_date,omitempty"`
	TotalAmount     *int64                    `json:"total_amount,omitempty"`
	PaymentStatus   string                    `json:"payment_status,omitempty"`
	Status          string                    `json:"status,omitempty"`
	ReceiptPhotoURL string                    `json:"receipt_photo_url,omitempty"`
	ExpenseCategory string                    `json:"expense_category,omitempty"`
	AffectStock     *bool                     `json:"affect_stock,omitempty"`
	Notes           string                    `json:"notes,omitempty"`
	ApplyStock      bool                      `json:"apply_stock,omitempty"`
	Items           []CreatePurchaseItemInput `json:"items"`
}

// UpdatePurchaseInput represents a partial update payload for PATCH /api/v1/purchases/{id}.
type UpdatePurchaseInput struct {
	SupplierID      *string `json:"supplier_id,omitempty"`
	InvoiceNo       *string `json:"invoice_no,omitempty"`
	PurchaseDate    *string `json:"purchase_date,omitempty"`
	TotalAmount     *int64  `json:"total_amount,omitempty"`
	PaymentStatus   *string `json:"payment_status,omitempty"`
	Status          *string `json:"status,omitempty"`
	ReceiptPhotoURL *string `json:"receipt_photo_url,omitempty"`
	ExpenseCategory *string `json:"expense_category,omitempty"`
	AffectStock     *bool   `json:"affect_stock,omitempty"`
	Notes           *string `json:"notes,omitempty"`
}

// Service manages tenant-isolated suppliers, purchase invoices, and batch links.
// Queries mirror internal/db/queries/purchases.sql 1-to-1 and use pgx directly
// so this package compiles cleanly before sqlc code generation runs centrally.
type Service struct {
	pool      *pgxpool.Pool
	store     storage.Store
	extractor *ExtractorRuntime
}

// NewService creates a purchases Service.
func NewService(pool *pgxpool.Pool, store storage.Store) *Service {
	return &Service{
		pool:  pool,
		store: store,
	}
}

// ListSuppliers returns all suppliers belonging to tenantID.
func (s *Service) ListSuppliers(ctx context.Context, tenantID pgtype.UUID) ([]SupplierDTO, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, phone, address, notes, sales_contacts, is_active, created_at, updated_at
		FROM suppliers
		WHERE tenant_id = $1
		ORDER BY is_active DESC, name ASC
	`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list suppliers: %w", err)
	}
	defer rows.Close()

	out := make([]SupplierDTO, 0)
	for rows.Next() {
		dto, err := scanSupplierRow(rows)
		if err != nil {
			return nil, fmt.Errorf("scan supplier: %w", err)
		}
		out = append(out, dto)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate suppliers: %w", err)
	}
	return out, nil
}

// CreateSupplier creates a new supplier strictly under tenantID.
func (s *Service) CreateSupplier(ctx context.Context, tenantID pgtype.UUID, in CreateSupplierInput) (SupplierDTO, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return SupplierDTO{}, fmt.Errorf("%w: nama supplier wajib diisi", ErrInvalidInput)
	}
	isActive := true
	if in.IsActive != nil {
		isActive = *in.IsActive
	}

	salesContacts, err := normalizeSalesContacts(in.SalesContacts)
	if err != nil {
		return SupplierDTO{}, err
	}

	row := s.pool.QueryRow(ctx, `
		INSERT INTO suppliers (tenant_id, name, phone, address, notes, sales_contacts, is_active)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, name, phone, address, notes, sales_contacts, is_active, created_at, updated_at
	`, tenantID, name, strings.TrimSpace(in.Phone), strings.TrimSpace(in.Address), strings.TrimSpace(in.Notes), salesContacts, isActive)

	dto, err := scanSupplierRow(row)
	if err != nil {
		return SupplierDTO{}, fmt.Errorf("create supplier: %w", err)
	}
	return dto, nil
}

type supplierRecord struct {
	name          string
	phone         string
	address       string
	notes         string
	salesContacts []byte
	isActive      bool
}

func applySupplierUpdate(cur *supplierRecord, in UpdateSupplierInput) error {
	if in.Name != nil {
		cur.name = strings.TrimSpace(*in.Name)
		if cur.name == "" {
			return fmt.Errorf("%w: nama supplier tidak boleh kosong", ErrInvalidInput)
		}
	}
	if in.Phone != nil {
		cur.phone = strings.TrimSpace(*in.Phone)
	}
	if in.Address != nil {
		cur.address = strings.TrimSpace(*in.Address)
	}
	if in.Notes != nil {
		cur.notes = strings.TrimSpace(*in.Notes)
	}
	if in.SalesContacts != nil {
		sc, err := normalizeSalesContacts(*in.SalesContacts)
		if err != nil {
			return err
		}
		cur.salesContacts = sc
	}
	if in.IsActive != nil {
		cur.isActive = *in.IsActive
	}
	return nil
}

// UpdateSupplier updates an existing supplier strictly scoped by tenantID.
func (s *Service) UpdateSupplier(ctx context.Context, tenantID, supplierID pgtype.UUID, in UpdateSupplierInput) (SupplierDTO, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SupplierDTO{}, fmt.Errorf("begin update supplier: %w", err)
	}
	defer tx.Rollback(ctx)

	var cur supplierRecord
	if err := tx.QueryRow(ctx, `
		SELECT name, phone, address, notes, sales_contacts, is_active
		FROM suppliers
		WHERE id = $1 AND tenant_id = $2
		FOR UPDATE
	`, supplierID, tenantID).Scan(&cur.name, &cur.phone, &cur.address, &cur.notes, &cur.salesContacts, &cur.isActive); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SupplierDTO{}, ErrSupplierNotFound
		}
		return SupplierDTO{}, fmt.Errorf("lock supplier: %w", err)
	}

	if err := applySupplierUpdate(&cur, in); err != nil {
		return SupplierDTO{}, err
	}

	row := tx.QueryRow(ctx, `
		UPDATE suppliers
		SET name = $3,
		    phone = $4,
		    address = $5,
		    notes = $6,
		    sales_contacts = $7,
		    is_active = $8,
		    updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
		RETURNING id, name, phone, address, notes, sales_contacts, is_active, created_at, updated_at
	`, supplierID, tenantID, cur.name, cur.phone, cur.address, cur.notes, cur.salesContacts, cur.isActive)

	dto, err := scanSupplierRow(row)
	if err != nil {
		return SupplierDTO{}, fmt.Errorf("update supplier: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return SupplierDTO{}, fmt.Errorf("commit update supplier: %w", err)
	}
	return dto, nil
}

type preparedListFilter struct {
	status          string
	expenseCategory string
	docType         string
	paymentStatus   string
	dateFrom        pgtype.Date
	dateTo          pgtype.Date
	qPattern        string
	limit           int32
}

func normalizeOptionalFilter(raw string, fn func(string) (string, error)) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	return fn(raw)
}

func prepareListPurchasesFilter(f ListPurchasesFilter) (preparedListFilter, error) {
	statusFilter, err := normalizeOptionalStatus(f.Status)
	if err != nil {
		return preparedListFilter{}, err
	}
	expCat, err := normalizeOptionalFilter(f.ExpenseCategory, NormalizeExpenseCategory)
	if err != nil {
		return preparedListFilter{}, err
	}
	docType, err := normalizeOptionalFilter(f.DocType, NormalizeDocType)
	if err != nil {
		return preparedListFilter{}, err
	}
	payStatus, err := normalizeOptionalFilter(f.PaymentStatus, NormalizePaymentStatus)
	if err != nil {
		return preparedListFilter{}, err
	}
	dateFrom, err := ParseOptionalDate(f.DateFrom)
	if err != nil {
		return preparedListFilter{}, fmt.Errorf("%w: date_from tidak valid", ErrInvalidInput)
	}
	dateTo, err := ParseOptionalDate(f.DateTo)
	if err != nil {
		return preparedListFilter{}, fmt.Errorf("%w: date_to tidak valid", ErrInvalidInput)
	}
	qTrim := strings.TrimSpace(f.Q)
	var qPattern string
	if qTrim != "" {
		qPattern = "%" + qTrim + "%"
	}
	return preparedListFilter{
		status:          statusFilter,
		expenseCategory: expCat,
		docType:         docType,
		paymentStatus:   payStatus,
		dateFrom:        dateFrom,
		dateTo:          dateTo,
		qPattern:        qPattern,
		limit:           NormalizeListLimit(f.Limit),
	}, nil
}

// ListPurchases returns purchase invoices for tenantID filtered by optional criteria.
func (s *Service) ListPurchases(ctx context.Context, tenantID pgtype.UUID, filter ListPurchasesFilter) ([]PurchaseDTO, error) {
	pf, err := prepareListPurchasesFilter(filter)
	if err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
		SELECT
		    p.id,
		    p.supplier_id,
		    COALESCE(s.name, '') AS supplier_name,
		    p.parent_purchase_id,
		    p.accounting_role,
		    p.applied_extraction_id,
		    p.committed_at,
		    p.sales_name,
		    p.due_date,
		    p.invoice_no,
		    p.purchase_date,
		    p.total_amount,
		    p.payment_status,
		    p.status,
		    p.receipt_photo_url,
		    p.expense_category,
		    p.affect_stock,
		    p.notes,
		    p.extra_metadata,
		    COALESCE(pe.status, '') AS extraction_status,
		    COALESCE(pe.has_issue, false) AS extraction_has_issue,
		    p.created_by,
		    p.created_at,
		    p.updated_at
		FROM purchases p
		LEFT JOIN suppliers s ON s.id = p.supplier_id AND s.tenant_id = p.tenant_id
		LEFT JOIN LATERAL (
		    SELECT status,
		           (
		               status = 'FAILED'
		               OR (jsonb_typeof(hard_flags) = 'array' AND jsonb_array_length(hard_flags) > 0)
		               OR (
		                   jsonb_typeof(extracted_json->'items') = 'array'
		                   AND EXISTS (
		                       SELECT 1
		                       FROM jsonb_array_elements(extracted_json->'items') it
		                       WHERE COALESCE(it->>'unreadable', '') = 'true'
		                   )
		               )
		           ) AS has_issue
		    FROM purchase_extractions
		    WHERE tenant_id = p.tenant_id AND purchase_id = p.id
		    ORDER BY created_at DESC, id DESC
		    LIMIT 1
		) pe ON true
		WHERE p.tenant_id = $1
		  AND ($2::text = '' OR p.status = $2::text)
		  AND ($3::uuid IS NULL OR p.supplier_id = $3::uuid)
		  AND ($4::text = '' OR p.expense_category = $4::text)
		  AND ($5::text = '' OR p.payment_status = $5::text)
		  AND ($6::date IS NULL OR p.purchase_date >= $6::date)
		  AND ($7::date IS NULL OR p.purchase_date <= $7::date)
		  AND ($8::text = '' OR EXISTS (
		      SELECT 1 FROM purchase_photos pp
		      WHERE pp.tenant_id = p.tenant_id AND pp.purchase_id = p.id AND pp.doc_type = $8::text
		  ))
		  AND ($9::text = '' OR (
		      COALESCE(s.name, '') ILIKE $9::text
		      OR p.invoice_no ILIKE $9::text
		      OR p.notes ILIKE $9::text
		      OR EXISTS (
		          SELECT 1 FROM purchase_photos pp
		          WHERE pp.tenant_id = p.tenant_id AND pp.purchase_id = p.id AND pp.note ILIKE $9::text
		      )
		  ))
		ORDER BY p.purchase_date DESC, p.created_at DESC
		LIMIT $10
	`, tenantID, pf.status, filter.SupplierID, pf.expenseCategory, pf.paymentStatus, pf.dateFrom, pf.dateTo, pf.docType, pf.qPattern, pf.limit)
	if err != nil {
		return nil, fmt.Errorf("list purchases: %w", err)
	}
	defer rows.Close()

	out := make([]PurchaseDTO, 0)
	ids := make([]pgtype.UUID, 0)
	indexByID := make(map[string]int)

	for rows.Next() {
		dto, idUUID, err := scanPurchaseRow(rows, s.store)
		if err != nil {
			return nil, fmt.Errorf("scan purchase: %w", err)
		}
		indexByID[dto.ID] = len(out)
		ids = append(ids, idUUID)
		out = append(out, dto)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate purchases: %w", err)
	}

	if err := attachPurchaseItems(ctx, s.pool, tenantID, ids, indexByID, out); err != nil {
		return nil, err
	}
	photosByPurchase, err := loadPhotosForPurchases(ctx, s.pool, tenantID, ids, s.store)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if list := photosByPurchase[out[i].ID]; len(list) > 0 {
			out[i].Photos = list
		}
	}
	return out, nil
}

func normalizeOptionalStatus(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	return NormalizeStatus(trimmed)
}

func attachPurchaseItems(
	ctx context.Context,
	rq rowQuerier,
	tenantID pgtype.UUID,
	ids []pgtype.UUID,
	indexByID map[string]int,
	out []PurchaseDTO,
) error {
	if len(ids) == 0 {
		return nil
	}
	itemRows, err := rq.Query(ctx, `
		SELECT id, purchase_id, product_id, raw_item_name, unit_name, qty, unit_cost, subtotal, expiry_date, batch_id
		FROM purchase_items
		WHERE tenant_id = $1 AND purchase_id = ANY($2::uuid[])
		ORDER BY purchase_id ASC, id ASC
	`, tenantID, ids)
	if err != nil {
		return fmt.Errorf("list purchase items: %w", err)
	}
	defer itemRows.Close()

	for itemRows.Next() {
		item, err := scanPurchaseItemRow(itemRows)
		if err != nil {
			return fmt.Errorf("scan purchase item: %w", err)
		}
		if idx, ok := indexByID[item.PurchaseID]; ok {
			out[idx].Items = append(out[idx].Items, item)
		}
	}
	if err := itemRows.Err(); err != nil {
		return fmt.Errorf("iterate purchase items: %w", err)
	}
	return nil
}

// GetPurchase returns a single purchase invoice with items strictly scoped by tenantID.
func (s *Service) GetPurchase(ctx context.Context, tenantID, purchaseID pgtype.UUID) (PurchaseDTO, error) {
	return s.getPurchaseTx(ctx, s.pool, tenantID, purchaseID)
}

type rowQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *Service) getPurchaseTx(ctx context.Context, rq rowQuerier, tenantID, purchaseID pgtype.UUID) (PurchaseDTO, error) {
	row := rq.QueryRow(ctx, `
		SELECT
		    p.id,
		    p.supplier_id,
		    COALESCE(s.name, '') AS supplier_name,
		    p.parent_purchase_id,
		    p.accounting_role,
		    p.applied_extraction_id,
		    p.committed_at,
		    p.sales_name,
		    p.due_date,
		    p.invoice_no,
		    p.purchase_date,
		    p.total_amount,
		    p.payment_status,
		    p.status,
		    p.receipt_photo_url,
		    p.expense_category,
		    p.affect_stock,
		    p.notes,
		    p.extra_metadata,
		    COALESCE(pe.status, '') AS extraction_status,
		    COALESCE(pe.has_issue, false) AS extraction_has_issue,
		    p.created_by,
		    p.created_at,
		    p.updated_at
		FROM purchases p
		LEFT JOIN suppliers s ON s.id = p.supplier_id AND s.tenant_id = p.tenant_id
		LEFT JOIN LATERAL (
		    SELECT status,
		           (
		               status = 'FAILED'
		               OR (jsonb_typeof(hard_flags) = 'array' AND jsonb_array_length(hard_flags) > 0)
		               OR (
		                   jsonb_typeof(extracted_json->'items') = 'array'
		                   AND EXISTS (
		                       SELECT 1
		                       FROM jsonb_array_elements(extracted_json->'items') it
		                       WHERE COALESCE(it->>'unreadable', '') = 'true'
		                   )
		               )
		           ) AS has_issue
		    FROM purchase_extractions
		    WHERE tenant_id = p.tenant_id AND purchase_id = p.id
		    ORDER BY created_at DESC, id DESC
		    LIMIT 1
		) pe ON true
		WHERE p.id = $1 AND p.tenant_id = $2
		LIMIT 1
	`, purchaseID, tenantID)

	dto, _, err := scanPurchaseRow(row, s.store)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PurchaseDTO{}, ErrPurchaseNotFound
		}
		return PurchaseDTO{}, fmt.Errorf("get purchase: %w", err)
	}

	items, err := loadPurchaseItems(ctx, rq, tenantID, purchaseID)
	if err != nil {
		return PurchaseDTO{}, err
	}
	dto.Items = items
	photosByPurchase, err := loadPhotosForPurchases(ctx, rq, tenantID, []pgtype.UUID{purchaseID}, s.store)
	if err != nil {
		return PurchaseDTO{}, err
	}
	if list := photosByPurchase[dto.ID]; len(list) > 0 {
		dto.Photos = list
	}
	siblings, err := loadPurchaseSiblings(ctx, rq, tenantID, purchaseID, dto.ParentPurchaseID)
	if err != nil {
		return PurchaseDTO{}, err
	}
	if len(siblings) > 0 {
		dto.Siblings = siblings
	}
	return dto, nil
}

func loadPurchaseItems(ctx context.Context, rq rowQuerier, tenantID, purchaseID pgtype.UUID) ([]PurchaseItemDTO, error) {
	itemRows, err := rq.Query(ctx, `
		SELECT id, purchase_id, product_id, raw_item_name, unit_name, qty, unit_cost, subtotal, expiry_date, batch_id
		FROM purchase_items
		WHERE tenant_id = $1 AND purchase_id = $2
		ORDER BY id ASC
	`, tenantID, purchaseID)
	if err != nil {
		return nil, fmt.Errorf("list purchase items: %w", err)
	}
	defer itemRows.Close()

	items := []PurchaseItemDTO{}
	for itemRows.Next() {
		item, err := scanPurchaseItemRow(itemRows)
		if err != nil {
			return nil, fmt.Errorf("scan purchase item: %w", err)
		}
		items = append(items, item)
	}
	if err := itemRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate purchase items: %w", err)
	}
	return items, nil
}

func loadPurchaseSiblings(
	ctx context.Context,
	rq rowQuerier,
	tenantID, purchaseID pgtype.UUID,
	parentPurchaseIDStr string,
) ([]PurchaseSiblingDTO, error) {
	rootID := purchaseID
	if parentPurchaseIDStr != "" {
		if parsed, err := db.ParseUUID(parentPurchaseIDStr); err == nil {
			rootID = parsed
		}
	}

	rows, err := rq.Query(ctx, `
		SELECT
		    p.id,
		    p.invoice_no,
		    COALESCE(NULLIF(s.name, ''), NULLIF(p.notes, ''), '') AS supplier_name,
		    p.status,
		    p.total_amount,
		    (SELECT COUNT(*) FROM purchase_photos pp WHERE pp.tenant_id = p.tenant_id AND pp.purchase_id = p.id) AS photo_count
		FROM purchases p
		LEFT JOIN suppliers s ON s.id = p.supplier_id AND s.tenant_id = p.tenant_id
		WHERE p.tenant_id = $1
		  AND (p.id = $2 OR p.parent_purchase_id = $2)
		ORDER BY (p.id = $2) DESC,
		         COALESCE((p.extra_metadata->>'split_index')::int, 999999) ASC,
		         p.created_at ASC,
		         p.id ASC
	`, tenantID, rootID)
	if err != nil {
		return nil, fmt.Errorf("list purchase siblings: %w", err)
	}
	defer rows.Close()

	var siblings []PurchaseSiblingDTO
	for rows.Next() {
		var (
			id  pgtype.UUID
			dto PurchaseSiblingDTO
		)
		if err := rows.Scan(&id, &dto.InvoiceNo, &dto.SupplierName, &dto.Status, &dto.TotalAmount, &dto.PhotoCount); err != nil {
			return nil, fmt.Errorf("scan purchase sibling: %w", err)
		}
		dto.ID = id.String()
		siblings = append(siblings, dto)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate purchase siblings: %w", err)
	}
	if len(siblings) <= 1 {
		return nil, nil
	}
	total := len(siblings)
	for i := range siblings {
		siblings[i].Index = i + 1
		siblings[i].Total = total
	}
	return siblings, nil
}

type preparedPurchaseItem struct {
	productID   pgtype.UUID
	rawItemName string
	unitName    string
	qty         float64
	unitCost    float64
	subtotal    int64
	expiryDate  pgtype.Date
	createBatch bool
}

type preparedPurchaseInput struct {
	supplierID      pgtype.UUID
	purchaseDate    pgtype.Date
	paymentStatus   string
	status          string
	expenseCategory string
	affectStock     bool
	items           []preparedPurchaseItem
	totalAmount     int64
}

func parseOptionalUUID(raw string) (pgtype.UUID, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return pgtype.UUID{}, nil
	}
	return db.ParseUUID(trimmed)
}

func resolveInitialPurchaseStatuses(rawPayment, rawStatus string, hasSupplier bool) (string, string, error) {
	paymentStatus := PaymentUnpaid
	if strings.TrimSpace(rawPayment) != "" {
		norm, err := NormalizePaymentStatus(rawPayment)
		if err != nil {
			return "", "", err
		}
		paymentStatus = norm
	}

	if strings.TrimSpace(rawStatus) != "" {
		status, err := NormalizeStatus(rawStatus)
		if err != nil {
			return "", "", err
		}
		return paymentStatus, status, nil
	}
	if !hasSupplier {
		return paymentStatus, StatusNeedsSupplier, nil
	}
	return paymentStatus, StatusDraft, nil
}

func parseItemProductAndName(idx int, rawProdID, rawItemName string) (pgtype.UUID, string, error) {
	prodID, err := parseOptionalUUID(rawProdID)
	if err != nil {
		return pgtype.UUID{}, "", fmt.Errorf("%w: item #%d product_id tidak valid", ErrInvalidInput, idx+1)
	}
	rawName := strings.TrimSpace(rawItemName)
	if !prodID.Valid && rawName == "" {
		return pgtype.UUID{}, "", fmt.Errorf("%w: item #%d raw_item_name atau product_id wajib diisi", ErrInvalidInput, idx+1)
	}
	return prodID, rawName, nil
}

func parseItemExpiry(idx int, raw string) (pgtype.Date, error) {
	if strings.TrimSpace(raw) == "" {
		return pgtype.Date{}, nil
	}
	d, err := ParseOptionalDate(raw)
	if err != nil {
		return pgtype.Date{}, fmt.Errorf("%w: item #%d expiry_date tidak valid", ErrInvalidInput, idx+1)
	}
	return d, nil
}

func preparePurchaseItem(idx int, it CreatePurchaseItemInput, defaultCreateBatch bool) (preparedPurchaseItem, error) {
	qty := RoundQty3(it.Qty)
	if qty < 0 {
		return preparedPurchaseItem{}, fmt.Errorf("%w: item #%d qty tidak boleh negatif", ErrInvalidInput, idx+1)
	}
	if it.UnitCost < 0 {
		return preparedPurchaseItem{}, fmt.Errorf("%w: item #%d unit_cost tidak boleh negatif", ErrInvalidInput, idx+1)
	}
	prodID, rawName, err := parseItemProductAndName(idx, it.ProductID, it.RawItemName)
	if err != nil {
		return preparedPurchaseItem{}, err
	}
	unitName := normalizeUnitName(it.UnitName)
	if unitName == "" {
		unitName = "PCS"
	}
	expDate, err := parseItemExpiry(idx, it.ExpiryDate)
	if err != nil {
		return preparedPurchaseItem{}, err
	}
	unitCost := RoundCost4(it.UnitCost)
	sub := ComputeItemSubtotal(qty, unitCost, it.Subtotal)
	if sub < 0 {
		return preparedPurchaseItem{}, fmt.Errorf("%w: item #%d subtotal tidak boleh negatif", ErrInvalidInput, idx+1)
	}
	createBatch := defaultCreateBatch
	if it.CreateBatch != nil {
		createBatch = *it.CreateBatch
	}
	return preparedPurchaseItem{
		productID:   prodID,
		rawItemName: rawName,
		unitName:    unitName,
		qty:         qty,
		unitCost:    unitCost,
		subtotal:    sub,
		expiryDate:  expDate,
		createBatch: createBatch,
	}, nil
}

func prepareCreatePurchase(in CreatePurchaseInput, now time.Time) (preparedPurchaseInput, error) {
	supplierID, err := parseOptionalUUID(in.SupplierID)
	if err != nil {
		return preparedPurchaseInput{}, fmt.Errorf("%w: supplier_id tidak valid", ErrInvalidInput)
	}
	purchaseDate, err := ParsePurchaseDate(in.PurchaseDate, now)
	if err != nil {
		return preparedPurchaseInput{}, err
	}
	paymentStatus, status, err := resolveInitialPurchaseStatuses(in.PaymentStatus, in.Status, supplierID.Valid)
	if err != nil {
		return preparedPurchaseInput{}, err
	}
	expenseCategory, err := NormalizeExpenseCategory(in.ExpenseCategory)
	if err != nil {
		return preparedPurchaseInput{}, err
	}
	affectStock := true
	if in.AffectStock != nil {
		affectStock = *in.AffectStock
	}

	prepared := make([]preparedPurchaseItem, 0, len(in.Items))
	subtotals := make([]int64, 0, len(in.Items))
	for i, it := range in.Items {
		item, err := preparePurchaseItem(i, it, in.ApplyStock)
		if err != nil {
			return preparedPurchaseInput{}, err
		}
		if !affectStock {
			item.createBatch = false
		}
		prepared = append(prepared, item)
		subtotals = append(subtotals, item.subtotal)
	}

	totalAmount := ComputePurchaseTotal(in.TotalAmount, subtotals)
	if totalAmount < 0 {
		return preparedPurchaseInput{}, fmt.Errorf("%w: total_amount tidak boleh negatif", ErrInvalidInput)
	}

	return preparedPurchaseInput{
		supplierID:      supplierID,
		purchaseDate:    purchaseDate,
		paymentStatus:   paymentStatus,
		status:          status,
		expenseCategory: expenseCategory,
		affectStock:     affectStock,
		items:           prepared,
		totalAmount:     totalAmount,
	}, nil
}

func lookupUnitConversion(ctx context.Context, tx pgx.Tx, tenantID, productID pgtype.UUID, unitName string) (float64, error) {
	normUnit := normalizeUnitName(unitName)
	var convNum pgtype.Numeric
	err := tx.QueryRow(ctx, `
		SELECT conversion_qty
		FROM product_units
		WHERE tenant_id = $1 AND product_id = $2 AND UPPER(TRIM(unit_name)) = $3
		LIMIT 1
	`, tenantID, productID, normUnit).Scan(&convNum)
	if err == nil {
		if c := db.FloatFromNumeric(convNum); c > 0 {
			return c, nil
		}
		return 0, fmt.Errorf("%w: %s", ErrUnknownUnitConversion, normUnit)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("lookup product unit: %w", err)
	}

	// Allow base_unit match even if product_units does not have an explicit base_unit row.
	var baseUnit string
	if err := tx.QueryRow(ctx, `
		SELECT base_unit
		FROM products
		WHERE id = $1 AND tenant_id = $2
		LIMIT 1
	`, productID, tenantID).Scan(&baseUnit); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrProductNotFound
		}
		return 0, fmt.Errorf("lookup product base unit: %w", err)
	}
	if normalizeUnitName(baseUnit) == normUnit {
		return 1.0, nil
	}
	return 0, fmt.Errorf("%w: %s", ErrUnknownUnitConversion, normUnit)
}

func createBatchAndUpdateStock(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, actorID, purchaseID, supplierID pgtype.UUID,
	invoiceLabel string,
	it preparedPurchaseItem,
	currentStock, currentCost pgtype.Numeric,
) (pgtype.UUID, error) {
	conv, err := lookupUnitConversion(ctx, tx, tenantID, it.productID, it.unitName)
	if err != nil {
		return pgtype.UUID{}, err
	}

	addedBaseQty := RoundQty3(it.qty * conv)
	unitCostPerBase := db.FloatFromNumeric(currentCost)
	if it.unitCost > 0 {
		unitCostPerBase = RoundCost4(float64(it.unitCost) / conv)
	}

	now := time.Now().UTC()
	batchCode := newPurchaseBatchCode(now)
	note := fmt.Sprintf("Pembelian %s", invoiceLabel)

	var batchID pgtype.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO product_batches (
		    tenant_id, product_id, batch_code, expiry_date,
		    initial_qty, remaining_qty, unit_cost, notes,
		    received_at, supplier_id, purchase_id
		) VALUES (
		    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11
		)
		RETURNING id
	`,
		tenantID,
		it.productID,
		batchCode,
		it.expiryDate,
		db.NumericFromFloat(addedBaseQty, 3),
		db.NumericFromFloat(addedBaseQty, 3),
		db.NumericFromFloat(unitCostPerBase, 4),
		note,
		pgtype.Timestamptz{Time: now, Valid: true},
		supplierID,
		purchaseID,
	).Scan(&batchID); err != nil {
		return pgtype.UUID{}, fmt.Errorf("create batch from purchase: %w", err)
	}

	newStock := RoundQty3(db.FloatFromNumeric(currentStock) + addedBaseQty)
	if _, err := tx.Exec(ctx, `
		UPDATE products
		SET current_stock = $3,
		    cost_price = $4,
		    updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`,
		it.productID,
		tenantID,
		db.NumericFromFloat(newStock, 3),
		db.NumericFromFloat(unitCostPerBase, 4),
	); err != nil {
		return pgtype.UUID{}, fmt.Errorf("update product stock from purchase: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO stock_movements (
		    tenant_id, product_id, batch_id, movement_type,
		    qty_delta, unit_cost, loss_amount, reference_id,
		    reason, created_by
		) VALUES (
		    $1, $2, $3, 'STOCK_IN', $4, $5, 0, $6, $7, $8
		)
	`,
		tenantID,
		it.productID,
		batchID,
		db.NumericFromFloat(addedBaseQty, 3),
		db.NumericFromFloat(unitCostPerBase, 4),
		purchaseID,
		note,
		actorID,
	); err != nil {
		return pgtype.UUID{}, fmt.Errorf("insert stock movement from purchase: %w", err)
	}
	return batchID, nil
}

func insertPurchaseItemRow(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, actorID, purchaseID, supplierID pgtype.UUID,
	invoiceLabel string,
	it preparedPurchaseItem,
) error {
	var batchID pgtype.UUID
	rawName := it.rawItemName

	if it.productID.Valid {
		var (
			prodName     string
			currentStock pgtype.Numeric
			currentCost  pgtype.Numeric
		)
		err := tx.QueryRow(ctx, `
			SELECT name, current_stock, cost_price
			FROM products
			WHERE id = $1 AND tenant_id = $2
			FOR UPDATE
		`, it.productID, tenantID).Scan(&prodName, &currentStock, &currentCost)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrProductNotFound
			}
			return fmt.Errorf("lock product: %w", err)
		}
		if rawName == "" {
			rawName = prodName
		}

		if it.createBatch && it.qty > 0 {
			batchID, err = createBatchAndUpdateStock(ctx, tx, tenantID, actorID, purchaseID, supplierID, invoiceLabel, it, currentStock, currentCost)
			if err != nil {
				return err
			}
		}
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO purchase_items (
		    tenant_id, purchase_id, product_id, raw_item_name,
		    unit_name, qty, unit_cost, subtotal, expiry_date, batch_id
		) VALUES (
		    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
		)
	`,
		tenantID,
		purchaseID,
		it.productID,
		rawName,
		it.unitName,
		db.NumericFromFloat(it.qty, 3),
		db.NumericFromFloat(it.unitCost, 4),
		it.subtotal,
		it.expiryDate,
		batchID,
	); err != nil {
		return fmt.Errorf("insert purchase item: %w", err)
	}
	return nil
}

func insertPurchaseHeader(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, actorID pgtype.UUID,
	in CreatePurchaseInput,
	prep preparedPurchaseInput,
) (pgtype.UUID, string, error) {
	if prep.supplierID.Valid {
		if err := ensureSupplierExists(ctx, tx, tenantID, prep.supplierID); err != nil {
			return pgtype.UUID{}, "", err
		}
	}

	invoiceNo := strings.TrimSpace(in.InvoiceNo)
	var purchaseID pgtype.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO purchases (
		    tenant_id, supplier_id, invoice_no, purchase_date, total_amount,
		    payment_status, status, receipt_photo_url, expense_category, affect_stock, notes, created_by
		) VALUES (
		    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12
		)
		RETURNING id
	`,
		tenantID,
		prep.supplierID,
		invoiceNo,
		prep.purchaseDate,
		prep.totalAmount,
		prep.paymentStatus,
		prep.status,
		strings.TrimSpace(in.ReceiptPhotoURL),
		prep.expenseCategory,
		prep.affectStock,
		strings.TrimSpace(in.Notes),
		actorID,
	).Scan(&purchaseID); err != nil {
		return pgtype.UUID{}, "", fmt.Errorf("insert purchase: %w", err)
	}

	invoiceLabel := invoiceNo
	if invoiceLabel == "" {
		invoiceLabel = purchaseID.String()
	}
	return purchaseID, invoiceLabel, nil
}

// CreatePurchase creates a purchase invoice, its line items, and optionally creates
// product_batches / adds stock inside a single database transaction.
func (s *Service) CreatePurchase(ctx context.Context, tenantID, actorID pgtype.UUID, in CreatePurchaseInput) (PurchaseDTO, error) {
	prep, err := prepareCreatePurchase(in, time.Now().UTC())
	if err != nil {
		return PurchaseDTO{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PurchaseDTO{}, fmt.Errorf("begin create purchase: %w", err)
	}
	defer tx.Rollback(ctx)

	purchaseID, invoiceLabel, err := insertPurchaseHeader(ctx, tx, tenantID, actorID, in, prep)
	if err != nil {
		return PurchaseDTO{}, err
	}

	for _, it := range prep.items {
		if err := insertPurchaseItemRow(ctx, tx, tenantID, actorID, purchaseID, prep.supplierID, invoiceLabel, it); err != nil {
			return PurchaseDTO{}, err
		}
	}

	dto, err := s.getPurchaseTx(ctx, tx, tenantID, purchaseID)
	if err != nil {
		return PurchaseDTO{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return PurchaseDTO{}, fmt.Errorf("commit create purchase: %w", err)
	}
	return dto, nil
}

type purchaseRecord struct {
	supplierID      pgtype.UUID
	invoiceNo       string
	purchaseDate    pgtype.Date
	totalAmount     int64
	paymentStatus   string
	status          string
	receiptURL      string
	expenseCategory string
	affectStock     bool
	notes           string
}

func lockPurchaseForUpdate(ctx context.Context, tx pgx.Tx, tenantID, purchaseID pgtype.UUID) (purchaseRecord, error) {
	var cur purchaseRecord
	err := tx.QueryRow(ctx, `
		SELECT supplier_id, invoice_no, purchase_date, total_amount, payment_status, status, receipt_photo_url, expense_category, affect_stock, notes
		FROM purchases
		WHERE id = $1 AND tenant_id = $2
		FOR UPDATE
	`, purchaseID, tenantID).Scan(
		&cur.supplierID,
		&cur.invoiceNo,
		&cur.purchaseDate,
		&cur.totalAmount,
		&cur.paymentStatus,
		&cur.status,
		&cur.receiptURL,
		&cur.expenseCategory,
		&cur.affectStock,
		&cur.notes,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return purchaseRecord{}, ErrPurchaseNotFound
		}
		return purchaseRecord{}, fmt.Errorf("lock purchase: %w", err)
	}
	return cur, nil
}

func resolveUpdatedSupplier(ctx context.Context, tx pgx.Tx, tenantID pgtype.UUID, raw string) (pgtype.UUID, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return pgtype.UUID{}, nil
	}
	parsed, err := db.ParseUUID(trimmed)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("%w: supplier_id tidak valid", ErrInvalidInput)
	}
	if err := ensureSupplierExists(ctx, tx, tenantID, parsed); err != nil {
		return pgtype.UUID{}, err
	}
	return parsed, nil
}

func applyPurchaseMetaUpdates(cur *purchaseRecord, in UpdatePurchaseInput) error {
	if in.InvoiceNo != nil {
		cur.invoiceNo = strings.TrimSpace(*in.InvoiceNo)
	}
	if in.PurchaseDate != nil {
		parsedDate, err := ParsePurchaseDate(*in.PurchaseDate, time.Now().UTC())
		if err != nil {
			return err
		}
		cur.purchaseDate = parsedDate
	}
	if in.TotalAmount != nil {
		if *in.TotalAmount < 0 {
			return fmt.Errorf("%w: total_amount tidak boleh negatif", ErrInvalidInput)
		}
		cur.totalAmount = *in.TotalAmount
	}
	if in.ReceiptPhotoURL != nil {
		cur.receiptURL = strings.TrimSpace(*in.ReceiptPhotoURL)
	}
	if in.Notes != nil {
		cur.notes = strings.TrimSpace(*in.Notes)
	}
	return applyPurchaseExpenseUpdates(cur, in)
}

func applyPurchaseExpenseUpdates(cur *purchaseRecord, in UpdatePurchaseInput) error {
	if in.ExpenseCategory != nil {
		normCat, err := NormalizeExpenseCategory(*in.ExpenseCategory)
		if err != nil {
			return err
		}
		cur.expenseCategory = normCat
	}
	if in.AffectStock != nil {
		cur.affectStock = *in.AffectStock
	}
	return nil
}

func applyPurchaseStatusUpdates(cur *purchaseRecord, in UpdatePurchaseInput) error {
	if in.PaymentStatus != nil {
		norm, err := NormalizePaymentStatus(*in.PaymentStatus)
		if err != nil {
			return err
		}
		cur.paymentStatus = norm
	}
	if in.Status != nil {
		norm, err := NormalizeStatus(*in.Status)
		if err != nil {
			return err
		}
		cur.status = norm
	}
	return nil
}

func applyPurchaseUpdates(
	ctx context.Context,
	tx pgx.Tx,
	tenantID pgtype.UUID,
	cur *purchaseRecord,
	in UpdatePurchaseInput,
) (bool, error) {
	supplierChanged := false
	if in.SupplierID != nil {
		updatedSup, err := resolveUpdatedSupplier(ctx, tx, tenantID, *in.SupplierID)
		if err != nil {
			return false, err
		}
		cur.supplierID = updatedSup
		supplierChanged = true
	}
	if err := applyPurchaseMetaUpdates(cur, in); err != nil {
		return false, err
	}
	if err := applyPurchaseStatusUpdates(cur, in); err != nil {
		return false, err
	}
	return supplierChanged, nil
}

// UpdatePurchase updates supplier, status, payment status, invoice metadata, or receipt URL
// strictly scoped by tenantID. Updating supplier_id also propagates to linked product_batches.
func (s *Service) UpdatePurchase(ctx context.Context, tenantID, purchaseID pgtype.UUID, in UpdatePurchaseInput) (PurchaseDTO, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PurchaseDTO{}, fmt.Errorf("begin update purchase: %w", err)
	}
	defer tx.Rollback(ctx)

	cur, err := lockPurchaseForUpdate(ctx, tx, tenantID, purchaseID)
	if err != nil {
		return PurchaseDTO{}, err
	}

	supplierChanged, err := applyPurchaseUpdates(ctx, tx, tenantID, &cur, in)
	if err != nil {
		return PurchaseDTO{}, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE purchases
		SET supplier_id = $3,
		    invoice_no = $4,
		    purchase_date = $5,
		    total_amount = $6,
		    payment_status = $7,
		    status = $8,
		    receipt_photo_url = $9,
		    expense_category = $10,
		    affect_stock = $11,
		    notes = $12,
		    updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`,
		purchaseID,
		tenantID,
		cur.supplierID,
		cur.invoiceNo,
		cur.purchaseDate,
		cur.totalAmount,
		cur.paymentStatus,
		cur.status,
		cur.receiptURL,
		cur.expenseCategory,
		cur.affectStock,
		cur.notes,
	); err != nil {
		return PurchaseDTO{}, fmt.Errorf("update purchase: %w", err)
	}

	if supplierChanged {
		if _, err := tx.Exec(ctx, `
			UPDATE product_batches
			SET supplier_id = $3
			WHERE tenant_id = $1 AND purchase_id = $2
		`, tenantID, purchaseID, cur.supplierID); err != nil {
			return PurchaseDTO{}, fmt.Errorf("propagate supplier to batches: %w", err)
		}
	}

	dto, err := s.getPurchaseTx(ctx, tx, tenantID, purchaseID)
	if err != nil {
		return PurchaseDTO{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return PurchaseDTO{}, fmt.Errorf("commit update purchase: %w", err)
	}
	return dto, nil
}

// UploadReceiptPhoto validates tenant ownership of the purchase BEFORE storing the
// image via storage.Store, then records the relative storage key on the purchase row.
func (s *Service) UploadReceiptPhoto(
	ctx context.Context,
	tenantID, purchaseID pgtype.UUID,
	filename, contentType string,
	data []byte,
) (PurchaseDTO, string, error) {
	if s.store == nil {
		return PurchaseDTO{}, "", ErrStorageUnavailable
	}

	// Verify ownership first so unauthorized or nonexistent IDs never write orphaned files.
	var exists pgtype.UUID
	if err := s.pool.QueryRow(ctx, `
		SELECT id FROM purchases
		WHERE id = $1 AND tenant_id = $2
		LIMIT 1
	`, purchaseID, tenantID).Scan(&exists); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PurchaseDTO{}, "", ErrPurchaseNotFound
		}
		return PurchaseDTO{}, "", fmt.Errorf("verify purchase ownership: %w", err)
	}

	key, err := s.store.Put(ctx, tenantID.String(), filename, contentType, data)
	if err != nil {
		return PurchaseDTO{}, "", fmt.Errorf("%w: %s", ErrInvalidInput, err.Error())
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PurchaseDTO{}, "", fmt.Errorf("begin receipt photo update: %w", err)
	}
	defer tx.Rollback(ctx)

	var nextOrder int
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(page_order), 0) + 1
		FROM purchase_photos
		WHERE tenant_id = $1 AND purchase_id = $2
	`, tenantID, purchaseID).Scan(&nextOrder); err != nil {
		return PurchaseDTO{}, "", fmt.Errorf("compute next page_order: %w", err)
	}

	publicURL := s.store.PublicURL(key)
	if _, err := tx.Exec(ctx, `
		INSERT INTO purchase_photos (
			tenant_id, purchase_id, photo_key, photo_url, page_order,
			doc_type, doc_type_custom, note, rotation_deg
		) VALUES ($1, $2, $3, $4, $5, 'AUTO', '', '', 0)
	`, tenantID, purchaseID, key, publicURL, nextOrder); err != nil {
		return PurchaseDTO{}, "", fmt.Errorf("insert purchase photo from legacy upload: %w", err)
	}

	tag, err := tx.Exec(ctx, `
		UPDATE purchases
		SET receipt_photo_url = $3,
		    updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`, purchaseID, tenantID, key)
	if err != nil {
		return PurchaseDTO{}, "", fmt.Errorf("update receipt photo url: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return PurchaseDTO{}, "", ErrPurchaseNotFound
	}

	dto, err := s.getPurchaseTx(ctx, tx, tenantID, purchaseID)
	if err != nil {
		return PurchaseDTO{}, "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return PurchaseDTO{}, "", fmt.Errorf("commit receipt photo update: %w", err)
	}
	return dto, key, nil
}

func ensureSupplierExists(ctx context.Context, rq rowQuerier, tenantID, supplierID pgtype.UUID) error {
	var id pgtype.UUID
	err := rq.QueryRow(ctx, `
		SELECT id FROM suppliers
		WHERE id = $1 AND tenant_id = $2
		LIMIT 1
	`, supplierID, tenantID).Scan(&id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrSupplierNotFound
		}
		return fmt.Errorf("verify supplier: %w", err)
	}
	return nil
}

// NormalizeStatus validates and normalizes purchase status.
func NormalizeStatus(s string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case StatusDraft:
		return StatusDraft, nil
	case StatusNeedsSupplier:
		return StatusNeedsSupplier, nil
	case StatusCompleted:
		return StatusCompleted, nil
	default:
		return "", ErrInvalidStatus
	}
}

// NormalizePaymentStatus validates and normalizes purchase payment status.
func NormalizePaymentStatus(s string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case PaymentUnpaid:
		return PaymentUnpaid, nil
	case PaymentPartial:
		return PaymentPartial, nil
	case PaymentPaid:
		return PaymentPaid, nil
	case PaymentUnknown:
		return PaymentUnknown, nil
	default:
		return "", ErrInvalidPaymentStatus
	}
}

// NormalizeListLimit clamps list query limit into [1, MaxListLimit].
func NormalizeListLimit(limit int32) int32 {
	if limit <= 0 {
		return DefaultListLimit
	}
	if limit > MaxListLimit {
		return MaxListLimit
	}
	return limit
}

// ParsePurchaseDate parses YYYY-MM-DD or DD/MM/YYYY, defaulting to fallback when empty.
func ParsePurchaseDate(raw string, fallback time.Time) (pgtype.Date, error) {
	if strings.TrimSpace(raw) == "" {
		t := fallback.UTC()
		return pgtype.Date{
			Time:  time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC),
			Valid: true,
		}, nil
	}
	return ParseOptionalDate(raw)
}

// ParseOptionalDate parses YYYY-MM-DD or DD/MM/YYYY into pgtype.Date.
func ParseOptionalDate(raw string) (pgtype.Date, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return pgtype.Date{}, nil
	}
	for _, layout := range []string{"2006-01-02", "02/01/2006"} {
		if t, err := time.Parse(layout, s); err == nil {
			return pgtype.Date{
				Time:  time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC),
				Valid: true,
			}, nil
		}
	}
	return pgtype.Date{}, fmt.Errorf("%w: format tanggal harus YYYY-MM-DD atau DD/MM/YYYY", ErrInvalidInput)
}

// ComputeItemSubtotal uses explicit subtotal when provided, otherwise rounds qty * unitCost.
func ComputeItemSubtotal(qty float64, unitCost float64, explicit *int64) int64 {
	if explicit != nil {
		return *explicit
	}
	return int64(math.Round(qty * unitCost))
}

// ComputePurchaseTotal uses explicit total when provided (> 0), otherwise sums item subtotals.
func ComputePurchaseTotal(explicit *int64, itemSubtotals []int64) int64 {
	if explicit != nil {
		return *explicit
	}
	var sum int64
	for _, sub := range itemSubtotals {
		sum += sub
	}
	return sum
}

// ResolveReceiptPhotoURL converts a stored relative key to a public URL via storage.Store.
func ResolveReceiptPhotoURL(store storage.Store, raw string) string {
	val := strings.TrimSpace(raw)
	if val == "" {
		return ""
	}
	if store != nil {
		return store.PublicURL(val)
	}
	return val
}

// RoundQty3 rounds quantity values to 3 decimal places (NUMERIC(12,3)).
func RoundQty3(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*1000) / 1000
}

// RoundCost4 rounds unit cost values to 4 decimal places (NUMERIC(14,4)).
func RoundCost4(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*10000) / 10000
}

// ParseLimitParam parses a query string limit parameter safely.
func ParseLimitParam(raw string) int32 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultListLimit
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return DefaultListLimit
	}
	return NormalizeListLimit(int32(n))
}

func normalizeUnitName(s string) string {
	return strings.ToUpper(strings.Join(strings.Fields(s), " "))
}

func newPurchaseBatchCode(now time.Time) string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return fmt.Sprintf("PB-%s-%s", now.UTC().Format("060102"), strings.ToUpper(hex.EncodeToString(b)))
}

type scanner interface {
	Scan(dest ...any) error
}

func normalizeSalesContacts(raw json.RawMessage) ([]byte, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return []byte("[]"), nil
	}
	if !json.Valid([]byte(trimmed)) {
		return nil, fmt.Errorf("%w: sales_contacts harus berupa JSON valid", ErrInvalidInput)
	}
	return []byte(trimmed), nil
}

func scanSupplierRow(row scanner) (SupplierDTO, error) {
	var (
		id            pgtype.UUID
		name          string
		phone         string
		address       string
		notes         string
		salesContacts []byte
		isActive      bool
		createdAt     pgtype.Timestamptz
		updatedAt     pgtype.Timestamptz
	)
	if err := row.Scan(&id, &name, &phone, &address, &notes, &salesContacts, &isActive, &createdAt, &updatedAt); err != nil {
		return SupplierDTO{}, err
	}
	if len(salesContacts) == 0 {
		salesContacts = []byte("[]")
	}
	return SupplierDTO{
		ID:            id.String(),
		Name:          name,
		Phone:         phone,
		Address:       address,
		Notes:         notes,
		SalesContacts: json.RawMessage(salesContacts),
		IsActive:      isActive,
		CreatedAt:     formatTimestamptz(createdAt),
		UpdatedAt:     formatTimestamptz(updatedAt),
	}, nil
}

func normalizeExtraMetadata(raw []byte) json.RawMessage {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return nil
	}
	return json.RawMessage(trimmed)
}

func scanPurchaseRow(row scanner, store storage.Store) (PurchaseDTO, pgtype.UUID, error) {
	var (
		id                  pgtype.UUID
		supplierID          pgtype.UUID
		supplierName        string
		parentPurchaseID    pgtype.UUID
		accountingRole      string
		appliedExtractionID pgtype.UUID
		committedAt         pgtype.Timestamptz
		salesName           string
		dueDate             pgtype.Date
		invoiceNo           string
		purchaseDate        pgtype.Date
		totalAmount         int64
		paymentStatus       string
		status              string
		receiptURL          string
		expenseCategory     string
		affectStock         bool
		notes               string
		extraMetadata       []byte
		extractionStatus    string
		extractionHasIssue  bool
		createdBy           pgtype.UUID
		createdAt           pgtype.Timestamptz
		updatedAt           pgtype.Timestamptz
	)
	if err := row.Scan(
		&id,
		&supplierID,
		&supplierName,
		&parentPurchaseID,
		&accountingRole,
		&appliedExtractionID,
		&committedAt,
		&salesName,
		&dueDate,
		&invoiceNo,
		&purchaseDate,
		&totalAmount,
		&paymentStatus,
		&status,
		&receiptURL,
		&expenseCategory,
		&affectStock,
		&notes,
		&extraMetadata,
		&extractionStatus,
		&extractionHasIssue,
		&createdBy,
		&createdAt,
		&updatedAt,
	); err != nil {
		return PurchaseDTO{}, pgtype.UUID{}, err
	}

	dto := PurchaseDTO{
		ID:                 id.String(),
		SupplierName:       supplierName,
		AccountingRole:     accountingRole,
		CommittedAt:        formatTimestamptz(committedAt),
		SalesName:          salesName,
		DueDate:            formatDate(dueDate),
		InvoiceNo:          invoiceNo,
		PurchaseDate:       formatDate(purchaseDate),
		TotalAmount:        totalAmount,
		PaymentStatus:      paymentStatus,
		Status:             status,
		ReceiptPhotoURL:    resolvePhotoPublicURL(store, receiptURL),
		ExpenseCategory:    expenseCategory,
		AffectStock:        affectStock,
		Notes:              notes,
		ExtraMetadata:      normalizeExtraMetadata(extraMetadata),
		ExtractionStatus:   extractionStatus,
		ExtractionHasIssue: extractionHasIssue,
		CreatedAt:        formatTimestamptz(createdAt),
		UpdatedAt:       formatTimestamptz(updatedAt),
		Items:           []PurchaseItemDTO{},
		Photos:          []PurchasePhotoDTO{},
	}
	if supplierID.Valid {
		dto.SupplierID = supplierID.String()
	}
	if parentPurchaseID.Valid {
		dto.ParentPurchaseID = parentPurchaseID.String()
	}
	if appliedExtractionID.Valid {
		dto.AppliedExtractionID = appliedExtractionID.String()
	}
	if createdBy.Valid {
		dto.CreatedBy = createdBy.String()
	}
	return dto, id, nil
}

func scanPurchaseItemRow(row scanner) (PurchaseItemDTO, error) {
	var (
		id         pgtype.UUID
		purchaseID pgtype.UUID
		productID  pgtype.UUID
		rawName    string
		unitName   string
		qty        pgtype.Numeric
		unitCost   pgtype.Numeric
		subtotal   int64
		expiryDate pgtype.Date
		batchID    pgtype.UUID
	)
	if err := row.Scan(&id, &purchaseID, &productID, &rawName, &unitName, &qty, &unitCost, &subtotal, &expiryDate, &batchID); err != nil {
		return PurchaseItemDTO{}, err
	}
	dto := PurchaseItemDTO{
		ID:          id.String(),
		PurchaseID:  purchaseID.String(),
		RawItemName: rawName,
		UnitName:    unitName,
		Qty:         db.FloatFromNumeric(qty),
		UnitCost:    db.FloatFromNumeric(unitCost),
		Subtotal:    subtotal,
		ExpiryDate:  formatDate(expiryDate),
	}
	if productID.Valid {
		dto.ProductID = productID.String()
	}
	if batchID.Valid {
		dto.BatchID = batchID.String()
	}
	return dto, nil
}

func formatDate(d pgtype.Date) string {
	if !d.Valid {
		return ""
	}
	return d.Time.UTC().Format("2006-01-02")
}

func formatTimestamptz(t pgtype.Timestamptz) string {
	if !t.Valid {
		return ""
	}
	return t.Time.UTC().Format(time.RFC3339)
}

package catalog

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db/sqlc"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/storage"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrProductNotFound         = errors.New("barang tidak ditemukan")
	ErrBatchNotFound           = errors.New("batch tidak ditemukan")
	ErrDuplicateSKU            = errors.New("SKU atau barcode sudah digunakan")
	ErrBatchChangeReason       = errors.New("alasan perubahan batch wajib diisi")
	ErrBatchRemoveBlocked      = errors.New("batch yang masih bersisa, terhubung faktur, atau pernah terjual tidak boleh dihapus")
	ErrBatchCostZeroNeedsOwner = errors.New("HPP batch tidak boleh diubah menjadi nol tanpa izin owner")
)

// UnitPayload matches the frontend product unit JSON structure.
type UnitPayload struct {
	Unit            string   `json:"unit"`
	Conversion      float64  `json:"conversion"`
	Barcode         *string  `json:"barcode"`
	RetailPrice     int64    `json:"retail_price"`
	WholesaleMinQty *float64 `json:"wholesale_min_qty"`
	WholesalePrice  *int64   `json:"wholesale_price"`
}

// BatchInput is used when creating/editing product batches.
type BatchInput struct {
	Code         string  `json:"code"`
	ExpiryDate   string  `json:"expiry_date"`
	RemainingQty float64 `json:"remaining_qty"`
	UnitCost     float64 `json:"unit_cost"`
	SellPrice    *int64  `json:"sell_price,omitempty"`
	Notes        string  `json:"notes"`
	ReceivedAt   string  `json:"received_at,omitempty"`
}

// BatchPublicView omits unit_cost for STAFF.
type BatchPublicView struct {
	Code         string  `json:"code"`
	ExpiryDate   string  `json:"expiry_date"`
	RemainingQty float64 `json:"remaining_qty"`
	SellPrice    *int64  `json:"sell_price,omitempty"`
	Notes        string  `json:"notes"`
	ReceivedAt   string  `json:"received_at"`
}

// BatchOwnerView includes unit_cost and purchase traceability for OWNER/MANAGER.
type BatchOwnerView struct {
	BatchPublicView
	UnitCost        float64 `json:"unit_cost"`
	PurchaseID      string  `json:"purchase_id,omitempty"`
	SupplierName    string  `json:"supplier_name,omitempty"`
	PurchaseDate    string  `json:"purchase_date,omitempty"`
	ReceiptPhotoURL string  `json:"receipt_photo_url,omitempty"`
	HasSales        bool    `json:"has_sales"`
}

type batchOwnerMeta struct {
	SupplierName    string
	PurchaseDate    pgtype.Date
	ReceiptPhotoURL string
	HasSales        bool
}

type productReceiptMeta struct {
	HasReceipt          bool
	LastPurchaseID      string
	LastPurchaseDate    string
	LastSupplierID      string
	LastSupplierName    string
	LastReceiptUnit     string
	LastReceiptUnitCost float64
	LastReceiptPhotoURL string
}

// ProductPublicView omits cost_price and batch unit_cost for STAFF.
type ProductPublicView struct {
	ID          string            `json:"id"`
	SKU         string            `json:"sku"`
	Alias       string            `json:"alias"`
	Name        string            `json:"name"`
	Rack        string            `json:"rack"`
	BaseUnit    string            `json:"base_unit"`
	Stock       float64           `json:"stock"`
	MinStock    float64           `json:"min_stock"`
	TrackExpiry bool              `json:"track_expiry"`
	PhotoURL    string            `json:"photo_url"`
	IsActive    bool              `json:"is_active"`
	IsAudited   bool              `json:"is_audited"`
	Batches     []BatchPublicView `json:"batches"`
	Units       []UnitPayload     `json:"units"`
}

// ProductOwnerView includes cost_price, batch unit_cost, and receipt traceability for OWNER/MANAGER.
type ProductOwnerView struct {
	ID                  string           `json:"id"`
	SKU                 string           `json:"sku"`
	Alias               string           `json:"alias"`
	Name                string           `json:"name"`
	Rack                string           `json:"rack"`
	BaseUnit            string           `json:"base_unit"`
	Stock               float64          `json:"stock"`
	MinStock            float64          `json:"min_stock"`
	CostPrice           float64          `json:"cost_price"`
	TrackExpiry         bool             `json:"track_expiry"`
	PhotoURL            string           `json:"photo_url"`
	IsActive            bool             `json:"is_active"`
	IsAudited           bool             `json:"is_audited"`
	HasReceipt          bool             `json:"has_receipt"`
	LastPurchaseID      string           `json:"last_purchase_id,omitempty"`
	LastPurchaseDate    string           `json:"last_purchase_date,omitempty"`
	LastSupplierID      string           `json:"last_supplier_id,omitempty"`
	LastSupplierName    string           `json:"last_supplier_name,omitempty"`
	LastReceiptUnit     string           `json:"last_receipt_unit,omitempty"`
	LastReceiptUnitCost float64          `json:"last_receipt_unit_cost,omitempty"`
	LastReceiptPhotoURL string           `json:"last_receipt_photo_url,omitempty"`
	Batches             []BatchOwnerView `json:"batches"`
	Units               []UnitPayload    `json:"units"`
}

// ProductFieldChangeView is a single entry in a product's field-change history.
type ProductFieldChangeView struct {
	ID            string `json:"id"`
	FieldName     string `json:"field_name"`
	OldValue      string `json:"old_value"`
	NewValue      string `json:"new_value"`
	ActorID       string `json:"actor_id"`
	ActorName     string `json:"actor_name,omitempty"`
	SourceContext string `json:"source_context"`
	CreatedAt     string `json:"created_at"`
}

// QuickEditInput is the payload for the "Cek Cepat Barang" quick edit:
// perbaiki HPP/modal, harga jual (satuan terpilih), dan stok saat ini.
type QuickEditInput struct {
	UnitName    string  `json:"unit_name"`
	CostPrice   float64 `json:"cost_price"`
	RetailPrice int64   `json:"retail_price"`
	Stock       float64 `json:"stock"`
	Rack        string  `json:"rack"`
	IsActive    *bool   `json:"is_active"`
}

// SaveProductInput covers both CreateProduct and UpdateProduct payloads.
type SaveProductInput struct {
	SKU          string        `json:"sku"`
	Alias        string        `json:"alias"`
	Name         string        `json:"name"`
	Rack         string        `json:"rack"`
	CostPrice    float64       `json:"cost_price"`
	Stock        float64       `json:"stock"`
	MinStock     float64       `json:"min_stock"`
	TrackExpiry  bool          `json:"track_expiry"`
	PhotoURL     string        `json:"photo_url"`
	IsActive     *bool         `json:"is_active,omitempty"`
	Units                    []UnitPayload `json:"units"`
	Batches                  []BatchInput  `json:"batches"`
	ChangeReason             string        `json:"change_reason,omitempty"`
	BaseUnitConversionFactor float64       `json:"base_unit_conversion_factor,omitempty"`
}

// StockInInput handles multi-unit restock conversions.
type StockInInput struct {
	UnitName     string  `json:"unit_name"`
	Qty          float64 `json:"qty"`
	UnitBuyPrice int64   `json:"unit_buy_price"`
	SellPrice    int64   `json:"sell_price"`
	ExpiryDate   string  `json:"expiry_date"`
	Notes        string  `json:"notes"`
}

// WriteOffInput handles batch expiry/damage removal or supplier returns.
type WriteOffInput struct {
	BatchCode string  `json:"batch_code"`
	Qty       float64 `json:"qty"`
	Type      string  `json:"type"` // EXPIRED_DAMAGED | RETURN_SUPPLIER
	Reason    string  `json:"reason"`
}

// WriteOffResult summarizes a completed batch write-off.
type WriteOffResult struct {
	ProductID  string  `json:"product_id"`
	BatchCode  string  `json:"batch_code"`
	Type       string  `json:"type"`
	Qty        float64 `json:"qty"`
	LossAmount int64   `json:"loss_amount"`
	NewStock   float64 `json:"new_stock"`
}

// Service manages tenant-scoped products, units, FEFO batches, stock-in, and write-offs.
type Service struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
	store   storage.Store
}

// NewService constructs a catalog Service.
func NewService(pool *pgxpool.Pool, store storage.Store) *Service {
	return &Service{
		pool:    pool,
		queries: sqlc.New(pool),
		store:   store,
	}
}

// ListProducts loads tenant products with units and FEFO batches, redacting all HPP fields for STAFF.
func (s *Service) ListProducts(ctx context.Context, tenantID pgtype.UUID, role string) ([]any, string, error) {
	prods, err := s.queries.ListProductsByTenant(ctx, tenantID)
	if err != nil {
		return nil, "", fmt.Errorf("list products: %w", err)
	}
	units, err := s.queries.ListProductUnitsByTenant(ctx, tenantID)
	if err != nil {
		return nil, "", fmt.Errorf("list units: %w", err)
	}
	batches, err := s.queries.ListProductBatchesByTenant(ctx, tenantID)
	if err != nil {
		return nil, "", fmt.Errorf("list batches: %w", err)
	}

	isMgmt := isManagementRole(role)
	ownerMeta := map[string]batchOwnerMeta{}
	receiptMeta := map[string]productReceiptMeta{}
	if isMgmt {
		ownerMeta, err = s.batchOwnerMetaByTenant(ctx, tenantID)
		if err != nil {
			return nil, "", err
		}
		receiptMeta, err = s.productReceiptMetaByTenant(ctx, tenantID)
		if err != nil {
			return nil, "", err
		}
	}

	unitsByProd := make(map[string][]UnitPayload)
	for _, u := range units {
		pid := u.ProductID.String()
		unitsByProd[pid] = append(unitsByProd[pid], toUnitPayload(u))
	}

	batchesByProd := make(map[string][]sqlc.ProductBatch)
	for _, b := range batches {
		pid := b.ProductID.String()
		batchesByProd[pid] = append(batchesByProd[pid], b)
	}

	out := make([]any, 0, len(prods))

	for _, p := range prods {
		pid := p.ID.String()
		uList := unitsByProd[pid]
		if uList == nil {
			uList = []UnitPayload{}
		}

		rawBatches := batchesByProd[pid]
		sort.SliceStable(rawBatches, func(i, j int) bool {
			di := rawBatches[i].ExpiryDate
			dj := rawBatches[j].ExpiryDate
			if di.Valid != dj.Valid {
				return di.Valid
			}
			if di.Valid && !di.Time.Equal(dj.Time) {
				return di.Time.Before(dj.Time)
			}
			return rawBatches[i].ReceivedAt.Time.Before(rawBatches[j].ReceivedAt.Time)
		})

		photoURL := p.PhotoKey
		if s.store != nil && p.PhotoKey != "" {
			photoURL = s.store.PublicURL(p.PhotoKey)
		}

		if isMgmt {
			ownerBatches := make([]BatchOwnerView, 0, len(rawBatches))
			for _, b := range rawBatches {
				ownerBatches = append(ownerBatches, s.toBatchOwnerView(b, ownerMeta[b.ID.String()]))
			}
			rm := receiptMeta[pid]
			out = append(out, ProductOwnerView{
				ID:                  pid,
				SKU:                 p.Sku,
				Alias:               p.Alias,
				Name:                p.Name,
				Rack:                p.RackLocation,
				BaseUnit:            p.BaseUnit,
				Stock:               db.FloatFromNumeric(p.CurrentStock),
				MinStock:            db.FloatFromNumeric(p.MinStock),
				CostPrice:           db.FloatFromNumeric(p.CostPrice),
				TrackExpiry:         p.TrackExpiry,
				PhotoURL:            photoURL,
				IsActive:            p.IsActive,
				IsAudited:           p.IsAudited,
				HasReceipt:          rm.HasReceipt,
				LastPurchaseID:      rm.LastPurchaseID,
				LastPurchaseDate:    rm.LastPurchaseDate,
				LastSupplierID:      rm.LastSupplierID,
				LastSupplierName:    rm.LastSupplierName,
				LastReceiptUnit:     rm.LastReceiptUnit,
				LastReceiptUnitCost: rm.LastReceiptUnitCost,
				LastReceiptPhotoURL: rm.LastReceiptPhotoURL,
				Batches:             ownerBatches,
				Units:               uList,
			})
		} else {
			pubBatches := make([]BatchPublicView, 0, len(rawBatches))
			for _, b := range rawBatches {
				pubBatches = append(pubBatches, toPublicBatch(b))
			}
			out = append(out, ProductPublicView{
				ID:          pid,
				SKU:         p.Sku,
				Alias:       p.Alias,
				Name:        p.Name,
				Rack:        p.RackLocation,
				BaseUnit:    p.BaseUnit,
				Stock:       db.FloatFromNumeric(p.CurrentStock),
				MinStock:    db.FloatFromNumeric(p.MinStock),
				TrackExpiry: p.TrackExpiry,
				PhotoURL:    photoURL,
				IsActive:    p.IsActive,
				IsAudited:   p.IsAudited,
				Batches:     pubBatches,
				Units:       uList,
			})
		}
	}

	etag, err := s.ProductsETag(ctx, tenantID, role)
	if err != nil {
		return nil, "", err
	}
	return out, etag, nil
}

// ProductsETag computes a lightweight, role-aware ETag from a per-tenant catalog fingerprint.
func (s *Service) ProductsETag(ctx context.Context, tenantID pgtype.UUID, role string) (string, error) {
	fp, err := s.queries.GetCatalogFingerprintByTenant(ctx, tenantID)
	if err != nil {
		return "", fmt.Errorf("catalog fingerprint: %w", err)
	}
	prefix := "staff"
	if isManagementRole(role) {
		prefix = "mgmt"
	}
	raw := fmt.Sprintf("v4|%s|%d|%d|%s|%d|%s|%d|%s|%d|%d",
		prefix, fp.ProductCount, fingerprintUnixNano(fp.MaxUpdatedAt),
		formatNum(fp.StockSum, 3), fp.UnitCount, formatNum(fp.UnitPriceSum, 0),
		fp.BatchCount, formatNum(fp.BatchQtySum, 3),
		fp.ReceiptItemCount, fingerprintUnixNano(fp.ReceiptMaxUpdatedAt))
	sum := sha256.Sum256([]byte(raw))
	return `"` + hex.EncodeToString(sum[:12]) + `"`, nil
}

// CreateProduct inserts a new product, its multi-units, and optional expiry batches atomically.
func (s *Service) CreateProduct(ctx context.Context, tenantID, actorID pgtype.UUID, in SaveProductInput) (ProductOwnerView, error) {
	mode := catalogStrangleMode()
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return ProductOwnerView{}, errors.New("nama barang wajib diisi")
	}

	if mode.active() {
		s.reportShadowFindings("create product", s.productFindings(ctx, tenantID, pgtype.UUID{}, in, mode))
	}
	if mode.enforcing() {
		in = normalizeSaveProductInput(in)
		name = in.Name
	}

	baseUnit, cleanUnits, err := validateUnits(in.Units)
	if err != nil {
		return ProductOwnerView{}, err
	}

	stock := math.Max(0, roundQty3(in.Stock))
	if in.TrackExpiry && len(in.Batches) > 0 {
		stock = 0
		for _, b := range in.Batches {
			stock += math.Max(0, roundQty3(b.RemainingQty))
		}
		stock = roundQty3(stock)
	}

	sku := strings.ToUpper(strings.TrimSpace(in.SKU))
	if sku == "" {
		sku = generateSKU(name)
	}
	rack := strings.ToUpper(strings.TrimSpace(in.Rack))
	if rack == "" {
		rack = "RAK A1"
	}
	isActive := true
	if in.IsActive != nil {
		isActive = *in.IsActive
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ProductOwnerView{}, fmt.Errorf("begin create product: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	prod, err := q.CreateProduct(ctx, sqlc.CreateProductParams{
		TenantID:     tenantID,
		Sku:          sku,
		Alias:        strings.TrimSpace(in.Alias),
		Name:         name,
		RackLocation: rack,
		BaseUnit:     baseUnit,
		CostPrice:    db.NumericFromFloat(in.CostPrice, 4),
		CurrentStock: db.NumericFromFloat(stock, 3),
		MinStock:     db.NumericFromFloat(math.Max(0, roundQty3(in.MinStock)), 3),
		TrackExpiry:  in.TrackExpiry,
		PhotoKey:     strings.TrimSpace(in.PhotoURL),
		IsActive:     isActive,
	})
	if err != nil {
		if isUniqueErr(err) {
			return ProductOwnerView{}, ErrDuplicateSKU
		}
		return ProductOwnerView{}, fmt.Errorf("create product: %w", err)
	}

	if err := syncUnits(ctx, q, tenantID, prod.ID, cleanUnits); err != nil {
		if isUniqueErr(err) {
			return ProductOwnerView{}, ErrDuplicateSKU
		}
		return ProductOwnerView{}, err
	}

	if len(in.Batches) > 0 {
		if err := replaceBatches(ctx, q, tenantID, prod.ID, in.CostPrice, in.Batches, mode); err != nil {
			return ProductOwnerView{}, err
		}
	}

	if stock > 0 {
		_, _ = q.InsertStockMovement(ctx, sqlc.InsertStockMovementParams{
			TenantID:     tenantID,
			ProductID:    prod.ID,
			MovementType: "STOCK_IN",
			QtyDelta:     db.NumericFromFloat(stock, 3),
			UnitCost:     db.NumericFromFloat(in.CostPrice, 4),
			Reason:       "Stok awal barang baru",
			CreatedBy:    actorID,
		})
	}

	if err := tx.Commit(ctx); err != nil {
		return ProductOwnerView{}, fmt.Errorf("commit create product: %w", err)
	}
	return s.findOwnerProduct(ctx, tenantID, prod.ID)
}

// UpdateProduct updates product metadata, units (preserving unit IDs for FK integrity), and batches.
// Setiap perubahan field material dicatat ke product_field_changes dengan actor_id dan source_context,
// dan status audit barang direset agar diverifikasi ulang.
func (s *Service) UpdateProduct(ctx context.Context, tenantID, actorID, productID pgtype.UUID, actorRole string, in SaveProductInput) (ProductOwnerView, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return ProductOwnerView{}, errors.New("nama barang wajib diisi")
	}

	mode := catalogStrangleMode()
	if mode.active() {
		s.reportShadowFindings("update product", s.productFindings(ctx, tenantID, productID, in, mode))
	}
	if mode.enforcing() {
		in = normalizeSaveProductInput(in)
		name = in.Name
	}

	baseUnit, cleanUnits, err := validateUnits(in.Units)
	if err != nil {
		return ProductOwnerView{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ProductOwnerView{}, fmt.Errorf("begin update product: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	existing, err := q.LockProductByID(ctx, sqlc.LockProductByIDParams{
		ID:       productID,
		TenantID: tenantID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProductOwnerView{}, ErrProductNotFound
		}
		return ProductOwnerView{}, fmt.Errorf("lock product: %w", err)
	}

	stock := db.FloatFromNumeric(existing.CurrentStock)
	if in.TrackExpiry || len(in.Batches) > 0 {
		stock = 0
		for _, b := range in.Batches {
			stock += math.Max(0, roundQty3(b.RemainingQty))
		}
		stock = roundQty3(stock)
	}

	rack := strings.ToUpper(strings.TrimSpace(in.Rack))
	if rack == "" {
		rack = existing.RackLocation
	}
	isActive := existing.IsActive
	if in.IsActive != nil {
		isActive = *in.IsActive
	}

	existingUnits, err := q.ListProductUnitsByProduct(ctx, sqlc.ListProductUnitsByProductParams{
		TenantID:  tenantID,
		ProductID: productID,
	})
	if err != nil {
		return ProductOwnerView{}, fmt.Errorf("list existing units: %w", err)
	}

	convFactor, err := resolveBaseUnitConversionFactor(existing.BaseUnit, baseUnit, in.BaseUnitConversionFactor, existingUnits)
	if err != nil {
		return ProductOwnerView{}, err
	}
	isBaseConversion := math.Abs(convFactor-1.0) > 0.0001
	costPrice := in.CostPrice
	var convertedBatches []sqlc.ProductBatch
	if isBaseConversion {
		stock, costPrice = applyBaseUnitConversionToProduct(existing, convFactor)
		convertedBatches, stock, err = convertExistingBatches(ctx, q, tenantID, productID, convFactor, stock)
		if err != nil {
			return ProductOwnerView{}, err
		}
		if len(in.Batches) > 0 {
			stock = sumBatchRemaining(in.Batches)
		}
	}

	if _, err := q.UpdateProduct(ctx, sqlc.UpdateProductParams{
		ID:           productID,
		TenantID:     tenantID,
		Alias:        strings.TrimSpace(in.Alias),
		Name:         name,
		RackLocation: rack,
		BaseUnit:     baseUnit,
		CostPrice:    db.NumericFromFloat(costPrice, 4),
		CurrentStock: db.NumericFromFloat(stock, 3),
		MinStock:     db.NumericFromFloat(math.Max(0, roundQty3(in.MinStock)), 3),
		TrackExpiry:  in.TrackExpiry,
		PhotoKey:     strings.TrimSpace(in.PhotoURL),
		IsActive:     isActive,
	}); err != nil {
		return ProductOwnerView{}, fmt.Errorf("update product: %w", err)
	}

	inForLog := in
	inForLog.CostPrice = costPrice
	materialChanged := recordProductFieldChanges(ctx, q, tenantID, productID, actorID, existing, inForLog, stock, isActive, existingUnits)
	if logProductFieldChange(ctx, q, tenantID, productID, actorID, "base_unit", existing.BaseUnit, baseUnit, "product_update") {
		materialChanged = true
	}
	if materialChanged {
		if _, err := q.MarkProductAudited(ctx, sqlc.MarkProductAuditedParams{
			ID:        productID,
			TenantID:  tenantID,
			IsAudited: true,
			AuditedBy: actorID,
		}); err != nil {
			return ProductOwnerView{}, fmt.Errorf("mark product audited: %w", err)
		}
	}

	if err := syncUnits(ctx, q, tenantID, productID, cleanUnits); err != nil {
		if isUniqueErr(err) {
			return ProductOwnerView{}, ErrDuplicateSKU
		}
		return ProductOwnerView{}, err
	}

	if isBaseConversion {
		if len(in.Batches) > 0 {
			if err := syncUpdateBatches(ctx, q, tenantID, productID, actorID, actorRole, in.ChangeReason, costPrice, in.Batches, mode, convertedBatches); err != nil {
				return ProductOwnerView{}, err
			}
		}
	} else {
		if err := s.syncProductBatchesOnUpdate(ctx, q, tenantID, productID, actorID, actorRole, in, mode); err != nil {
			return ProductOwnerView{}, err
		}
	}

	if oldStock := db.FloatFromNumeric(existing.CurrentStock); !isBaseConversion && math.Abs(stock-oldStock) > 0.0001 {
		unitCost := in.CostPrice
		if unitCost <= 0 {
			unitCost = db.FloatFromNumeric(existing.CostPrice)
		}
		if _, err := q.InsertStockMovement(ctx, sqlc.InsertStockMovementParams{
			TenantID:     tenantID,
			ProductID:    productID,
			MovementType: "ADJUSTMENT",
			QtyDelta:     db.NumericFromFloat(roundQty3(stock-oldStock), 3),
			UnitCost:     db.NumericFromFloat(unitCost, 4),
			Reason:       adjustmentReason(in.ChangeReason),
			CreatedBy:    actorID,
		}); err != nil {
			return ProductOwnerView{}, fmt.Errorf("insert adjustment movement: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return ProductOwnerView{}, fmt.Errorf("commit update product: %w", err)
	}
	return s.findOwnerProduct(ctx, tenantID, productID)
}

// logProductFieldChange mencatat satu perubahan field barang ke product_field_changes.
// Mengembalikan true bila nilai benar-benar berubah.
func logProductFieldChange(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, productID, actorID pgtype.UUID,
	field, oldValue, newValue, sourceContext string,
) bool {
	if oldValue == newValue {
		return false
	}
	_, _ = q.InsertProductFieldChange(ctx, sqlc.InsertProductFieldChangeParams{
		TenantID:      tenantID,
		ProductID:     productID,
		FieldName:     field,
		OldValue:      oldValue,
		NewValue:      newValue,
		ActorID:       actorID,
		SourceContext: sourceContext,
	})
	return true
}

// recordProductFieldChanges membandingkan snapshot lama (row terkunci) dengan input
// baru dan menuliskan setiap field material yang berubah beserta actor_id.
func recordProductFieldChanges(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, productID, actorID pgtype.UUID,
	existing sqlc.Product,
	in SaveProductInput,
	newStock float64,
	newIsActive bool,
	existingUnits []sqlc.ProductUnit,
) bool {
	const source = "product_update"
	changed := false
	if logProductFieldChange(ctx, q, tenantID, productID, actorID, "cost_price",
		formatNum(existing.CostPrice, 4), formatNum(db.NumericFromFloat(in.CostPrice, 4), 4), source) {
		changed = true
	}
	if logProductFieldChange(ctx, q, tenantID, productID, actorID, "current_stock",
		formatNum(existing.CurrentStock, 3), formatNum(db.NumericFromFloat(newStock, 3), 3), source) {
		changed = true
	}
	if logProductFieldChange(ctx, q, tenantID, productID, actorID, "min_stock",
		formatNum(existing.MinStock, 3), formatNum(db.NumericFromFloat(math.Max(0, roundQty3(in.MinStock)), 3), 3), source) {
		changed = true
	}
	if logProductFieldChange(ctx, q, tenantID, productID, actorID, "is_active",
		strconv.FormatBool(existing.IsActive), strconv.FormatBool(newIsActive), source) {
		changed = true
	}
	for _, u := range in.Units {
		unitName := normalizeUnitName(u.Unit)
		oldRetail := ""
		for _, eu := range existingUnits {
			if normalizeUnitName(eu.UnitName) == unitName {
				oldRetail = strconv.FormatInt(eu.RetailPrice, 10)
				break
			}
		}
		if logProductFieldChange(ctx, q, tenantID, productID, actorID, "retail_price:"+unitName,
			oldRetail, strconv.FormatInt(u.RetailPrice, 10), source) {
			changed = true
		}
	}
	return changed
}

func formatNum(n pgtype.Numeric, prec int) string {
	return strconv.FormatFloat(db.FloatFromNumeric(n), 'f', prec, 64)
}

// quickEditSources maps the allowed source_context values of Cek Cepat Barang.
var quickEditSources = map[string]bool{
	"pos_quick_edit":          true,
	"qr_order_quick_edit":     true,
	"gacha_quick_edit":        true,
	"stock_in_quick_edit":     true,
	"product_edit_quick_edit": true,
	"pos_cart_quick_edit":     true,
}

// QuickEditProduct runs the "Cek Cepat Barang" flow in one atomic transaction:
// updates HPP/modal, harga jual (satuan terpilih), dan stok saat ini; logs the
// diff of each changed field to product_field_changes with actor_id and
// source_context; records an ADJUSTMENT stock movement when the stock changes;
// and marks the product is_audited=true, audited_at=NOW(), audited_by=actor.
func (s *Service) QuickEditProduct(
	ctx context.Context,
	tenantID, actorID, productID pgtype.UUID,
	in QuickEditInput,
	sourceContext string,
) (ProductOwnerView, error) {
	source := strings.TrimSpace(sourceContext)
	if !quickEditSources[source] {
		source = "pos_quick_edit"
	}
	if in.CostPrice < 0 {
		return ProductOwnerView{}, errors.New("HPP/modal tidak boleh negatif")
	}
	stock := math.Max(0, roundQty3(in.Stock))

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ProductOwnerView{}, fmt.Errorf("begin quick edit: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	existing, err := q.LockProductByID(ctx, sqlc.LockProductByIDParams{
		ID:       productID,
		TenantID: tenantID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProductOwnerView{}, ErrProductNotFound
		}
		return ProductOwnerView{}, fmt.Errorf("lock product: %w", err)
	}

	units, err := q.ListProductUnitsByProduct(ctx, sqlc.ListProductUnitsByProductParams{
		TenantID:  tenantID,
		ProductID: productID,
	})
	if err != nil {
		return ProductOwnerView{}, fmt.Errorf("list product units: %w", err)
	}

	// Harga jual diterapkan pada satuan yang diminta (default: satuan dasar).
	unitIdx, err := resolveQuickEditUnit(units, in.UnitName)
	if err != nil {
		return ProductOwnerView{}, err
	}

	newCost := roundCost4(in.CostPrice)
	if _, err := q.UpdateProductStockAndCost(ctx, sqlc.UpdateProductStockAndCostParams{
		ID:           productID,
		TenantID:     tenantID,
		CurrentStock: db.NumericFromFloat(stock, 3),
		CostPrice:    db.NumericFromFloat(newCost, 4),
	}); err != nil {
		return ProductOwnerView{}, fmt.Errorf("update stock & cost: %w", err)
	}

	logProductFieldChange(ctx, q, tenantID, productID, actorID, "cost_price",
		formatNum(existing.CostPrice, 4), formatNum(db.NumericFromFloat(newCost, 4), 4), source)
	logProductFieldChange(ctx, q, tenantID, productID, actorID, "current_stock",
		formatNum(existing.CurrentStock, 3), formatNum(db.NumericFromFloat(stock, 3), 3), source)

	if err := applyQuickEditRetailPrice(ctx, q, tenantID, actorID, productID, units, unitIdx, in.RetailPrice, source); err != nil {
		return ProductOwnerView{}, err
	}

	if oldStock := db.FloatFromNumeric(existing.CurrentStock); math.Abs(stock-oldStock) > 0.0001 {
		if _, err := q.InsertStockMovement(ctx, sqlc.InsertStockMovementParams{
			TenantID:     tenantID,
			ProductID:    productID,
			MovementType: "ADJUSTMENT",
			QtyDelta:     db.NumericFromFloat(roundQty3(stock-oldStock), 3),
			UnitCost:     db.NumericFromFloat(newCost, 4),
			Reason:       "Cek Cepat Barang (" + source + ")",
			CreatedBy:    actorID,
		}); err != nil {
			return ProductOwnerView{}, fmt.Errorf("insert stock movement: %w", err)
		}
	}

	batchRows, err := q.ListProductBatchesByProduct(ctx, sqlc.ListProductBatchesByProductParams{
		TenantID:  tenantID,
		ProductID: productID,
	})
	if err != nil {
		return ProductOwnerView{}, fmt.Errorf("list batches: %w", err)
	}
	if existing.TrackExpiry || len(batchRows) > 0 {
		if err := reconcileBatchesToStock(ctx, q, tenantID, productID, batchRows, stock, newCost); err != nil {
			return ProductOwnerView{}, err
		}
	}

	if err := applyQuickEditMeta(ctx, q, tenantID, actorID, productID, existing, in, source); err != nil {
		return ProductOwnerView{}, err
	}

	if _, err := q.MarkProductAudited(ctx, sqlc.MarkProductAuditedParams{
		ID:        productID,
		TenantID:  tenantID,
		IsAudited: true,
		AuditedBy: actorID,
	}); err != nil {
		return ProductOwnerView{}, fmt.Errorf("mark audited: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return ProductOwnerView{}, fmt.Errorf("commit quick edit: %w", err)
	}
	return s.findOwnerProduct(ctx, tenantID, productID)
}

// resolveQuickEditUnit returns the index of the selling unit targeted by Cek
// Cepat Barang; -1 means the product has no unit rows. A requested unit that is
// not registered is rejected so the retail price never lands on another unit.
func resolveQuickEditUnit(units []sqlc.ProductUnit, requestedRaw string) (int, error) {
	requested := normalizeUnitName(requestedRaw)
	if requested == "" {
		if len(units) > 0 {
			return 0, nil
		}
		return -1, nil
	}
	// Produk lama tanpa baris satuan: cek HPP/stok tetap jalan, harga jual dilewati.
	if len(units) == 0 {
		return -1, nil
	}
	for i := range units {
		if normalizeUnitName(units[i].UnitName) == requested {
			return i, nil
		}
	}
	return -1, fmt.Errorf("satuan %q belum terdaftar untuk barang ini", requestedRaw)
}

// applyQuickEditRetailPrice updates the retail price of the targeted unit and
// logs the change to product_field_changes.
func applyQuickEditRetailPrice(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, actorID, productID pgtype.UUID,
	units []sqlc.ProductUnit,
	unitIdx int,
	retailPrice int64,
	source string,
) error {
	if unitIdx < 0 || retailPrice <= 0 || retailPrice == units[unitIdx].RetailPrice {
		return nil
	}
	if err := q.UpdateProductUnitRetailPrice(ctx, sqlc.UpdateProductUnitRetailPriceParams{
		ID:          units[unitIdx].ID,
		TenantID:    tenantID,
		ProductID:   productID,
		RetailPrice: retailPrice,
	}); err != nil {
		return fmt.Errorf("update unit retail price: %w", err)
	}
	logProductFieldChange(ctx, q, tenantID, productID, actorID,
		"retail_price:"+normalizeUnitName(units[unitIdx].UnitName),
		strconv.FormatInt(units[unitIdx].RetailPrice, 10), strconv.FormatInt(retailPrice, 10), source)
	return nil
}

// applyQuickEditMeta persists the optional rak & status arsip from Cek Cepat
// Barang and logs each changed field to product_field_changes.
func applyQuickEditMeta(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, actorID, productID pgtype.UUID,
	existing sqlc.Product,
	in QuickEditInput,
	source string,
) error {
	if rack := strings.TrimSpace(in.Rack); rack != "" && rack != existing.RackLocation {
		if err := q.UpdateProductRack(ctx, sqlc.UpdateProductRackParams{
			ID:           productID,
			TenantID:     tenantID,
			RackLocation: rack,
		}); err != nil {
			return fmt.Errorf("update rack: %w", err)
		}
		logProductFieldChange(ctx, q, tenantID, productID, actorID,
			"rack_location", existing.RackLocation, rack, source)
	}

	if in.IsActive != nil && *in.IsActive != existing.IsActive {
		if err := q.SetProductActive(ctx, sqlc.SetProductActiveParams{
			ID:       productID,
			TenantID: tenantID,
			IsActive: *in.IsActive,
		}); err != nil {
			return fmt.Errorf("set product active: %w", err)
		}
		logProductFieldChange(ctx, q, tenantID, productID, actorID,
			"is_active", strconv.FormatBool(existing.IsActive), strconv.FormatBool(*in.IsActive), source)
	}
	return nil
}

// ListProductFieldChanges returns the field-change history of one product
// (newest first) for display on the product detail/edit page.
func (s *Service) ListProductFieldChanges(ctx context.Context, tenantID, productID pgtype.UUID) ([]ProductFieldChangeView, error) {
	rows, err := s.queries.ListProductFieldChangesWithActorByProduct(ctx, sqlc.ListProductFieldChangesWithActorByProductParams{
		TenantID:  tenantID,
		ProductID: productID,
	})
	if err != nil {
		return nil, fmt.Errorf("list product field changes: %w", err)
	}
	out := make([]ProductFieldChangeView, 0, len(rows))
	for _, r := range rows {
		view := ProductFieldChangeView{
			ID:            r.ID.String(),
			FieldName:     r.FieldName,
			OldValue:      r.OldValue,
			NewValue:      r.NewValue,
			ActorName:     r.ActorName,
			SourceContext: r.SourceContext,
		}
		if r.ActorID.Valid {
			view.ActorID = r.ActorID.String()
		}
		if r.CreatedAt.Valid {
			view.CreatedAt = r.CreatedAt.Time.Format(time.RFC3339)
		}
		out = append(out, view)
	}
	return out, nil
}

// StockIn adds converted base-unit stock, creates/updates FEFO batch, updates cost, and emits price alerts if cost increased.
func (s *Service) StockIn(ctx context.Context, tenantID, actorID, productID pgtype.UUID, in StockInInput) (ProductOwnerView, error) {
	if in.Qty <= 0 {
		return ProductOwnerView{}, errors.New("jumlah stok masuk harus > 0")
	}
	mode := catalogStrangleMode()
	if mode.active() {
		s.reportShadowFindings("stock in", stockInFindings(in, mode))
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ProductOwnerView{}, fmt.Errorf("begin stock in: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	prod, err := q.LockProductByID(ctx, sqlc.LockProductByIDParams{
		ID:       productID,
		TenantID: tenantID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProductOwnerView{}, ErrProductNotFound
		}
		return ProductOwnerView{}, fmt.Errorf("lock product: %w", err)
	}

	units, err := q.ListProductUnitsByProduct(ctx, sqlc.ListProductUnitsByProductParams{
		TenantID:  tenantID,
		ProductID: productID,
	})
	if err != nil {
		return ProductOwnerView{}, fmt.Errorf("list product units: %w", err)
	}

	// Nama satuan dibandingkan dalam bentuk kanonik (huruf besar, satu spasi)
	// supaya input kasir " pcs " / "PCS" / "Pcs" tidak jatuh ke konversi 1:1
	// yang keliru. Satuan tak dikenal ditolak pada mode enforce dan dilaporkan
	// sebagai warning pada mode shadow; mode off mempertahankan perilaku lama.
	requestedUnit := normalizeUnitName(in.UnitName)
	conv := 1.0
	matched := requestedUnit == ""
	for _, u := range units {
		if normalizeUnitName(u.UnitName) == requestedUnit {
			conv = db.FloatFromNumeric(u.ConversionQty)
			matched = true
			break
		}
	}
	if !matched {
		available := make([]string, 0, len(units))
		for _, u := range units {
			available = append(available, u.UnitName)
		}
		msg := fmt.Sprintf("satuan %q tidak dikenal untuk barang %q (satuan tersedia: %s)",
			in.UnitName, prod.Name, strings.Join(available, ", "))
		if mode.enforcing() {
			return ProductOwnerView{}, errors.New(msg)
		}
		s.reportShadowFindings("stock in", []string{msg})
	}
	if conv <= 0 {
		conv = 1
	}

	addedBaseQty := roundQty3(in.Qty * conv)
	oldCost := db.FloatFromNumeric(prod.CostPrice)
	newUnitCost := oldCost
	if in.UnitBuyPrice > 0 {
		perBase := float64(in.UnitBuyPrice) / conv
		if mode.enforcing() {
			// HPP satuan dasar disimpan NUMERIC(14,4); pembulatan rupiah bulat
			// hanya dipertahankan pada mode off/shadow agar perilaku lama sama.
			newUnitCost = roundCost4(perBase)
		} else {
			newUnitCost = math.Round(perBase)
		}
	}

	var batchID pgtype.UUID
	if prod.TrackExpiry || strings.TrimSpace(in.ExpiryDate) != "" {
		expDate, err := parseExpiryForMode(in.ExpiryDate, mode)
		if err != nil {
			return ProductOwnerView{}, err
		}
		if prod.TrackExpiry && !expDate.Valid {
			return ProductOwnerView{}, errors.New("barang berkadaluarsa wajib diisi tanggal EXP (YYYY-MM-DD atau DD/MM/YYYY)")
		}
		var customSell pgtype.Int8
		if in.SellPrice > 0 {
			customSell = pgtype.Int8{Int64: in.SellPrice, Valid: true}
		}
		code := newStockInBatchCode(time.Now())
		b, err := q.UpsertProductBatch(ctx, sqlc.UpsertProductBatchParams{
			TenantID:        tenantID,
			ProductID:       productID,
			BatchCode:       code,
			ExpiryDate:      expDate,
			InitialQty:      db.NumericFromFloat(addedBaseQty, 3),
			RemainingQty:    db.NumericFromFloat(addedBaseQty, 3),
			UnitCost:        db.NumericFromFloat(newUnitCost, 4),
			CustomSellPrice: customSell,
			Notes:           strings.TrimSpace(in.Notes),
			ReceivedAt:      pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true},
		})
		if err != nil {
			return ProductOwnerView{}, fmt.Errorf("create stock batch: %w", err)
		}
		batchID = b.ID
	}

	newStock := roundQty3(db.FloatFromNumeric(prod.CurrentStock) + addedBaseQty)
	if _, err := q.UpdateProductStockAndCost(ctx, sqlc.UpdateProductStockAndCostParams{
		ID:           productID,
		TenantID:     tenantID,
		CurrentStock: db.NumericFromFloat(newStock, 3),
		CostPrice:    db.NumericFromFloat(newUnitCost, 4),
	}); err != nil {
		return ProductOwnerView{}, fmt.Errorf("update stock & cost: %w", err)
	}

	auditDirty := logProductFieldChange(ctx, q, tenantID, productID, actorID, "cost_price",
		formatNum(prod.CostPrice, 4), formatNum(db.NumericFromFloat(newUnitCost, 4), 4), "stock_in")

	if in.SellPrice > 0 {
		for _, u := range units {
			uConv := db.FloatFromNumeric(u.ConversionQty)
			if uConv <= 0 {
				continue
			}
			nextRetail := int64(math.Round(float64(in.SellPrice) * uConv))
			if err := q.UpdateProductUnitRetailPrice(ctx, sqlc.UpdateProductUnitRetailPriceParams{
				ID:          u.ID,
				TenantID:    tenantID,
				ProductID:   productID,
				RetailPrice: nextRetail,
			}); err != nil {
				return ProductOwnerView{}, fmt.Errorf("update unit retail price: %w", err)
			}
			if logProductFieldChange(ctx, q, tenantID, productID, actorID, "retail_price:"+normalizeUnitName(u.UnitName),
				strconv.FormatInt(u.RetailPrice, 10), strconv.FormatInt(nextRetail, 10), "stock_in") {
				auditDirty = true
			}
		}
	}

	if auditDirty {
		if _, err := q.MarkProductAudited(ctx, sqlc.MarkProductAuditedParams{
			ID:        productID,
			TenantID:  tenantID,
			IsAudited: true,
			AuditedBy: actorID,
		}); err != nil {
			return ProductOwnerView{}, fmt.Errorf("mark product audited: %w", err)
		}
	}

	if _, err := q.InsertStockMovement(ctx, sqlc.InsertStockMovementParams{
		TenantID:     tenantID,
		ProductID:    productID,
		BatchID:      batchID,
		MovementType: "STOCK_IN",
		QtyDelta:     db.NumericFromFloat(addedBaseQty, 3),
		UnitCost:     db.NumericFromFloat(newUnitCost, 4),
		Reason:       strings.TrimSpace(in.Notes),
		CreatedBy:    actorID,
	}); err != nil {
		return ProductOwnerView{}, fmt.Errorf("insert stock movement: %w", err)
	}

	if newUnitCost > oldCost && oldCost > 0 {
		_, _ = q.InsertPriceAlert(ctx, sqlc.InsertPriceAlertParams{
			TenantID:  tenantID,
			ProductID: productID,
			Message:   fmt.Sprintf("HPP %s naik dari Rp %.0f menjadi Rp %.0f/%s", prod.Name, oldCost, newUnitCost, prod.BaseUnit),
			OldCost:   db.NumericFromFloat(oldCost, 4),
			NewCost:   db.NumericFromFloat(newUnitCost, 4),
		})
	}

	if err := tx.Commit(ctx); err != nil {
		return ProductOwnerView{}, fmt.Errorf("commit stock in: %w", err)
	}
	return s.findOwnerProduct(ctx, tenantID, productID)
}

// WriteOff atomically deducts a specific batch and logs EXPIRED_DAMAGED loss or RETURN_SUPPLIER (0 loss).
func (s *Service) WriteOff(ctx context.Context, tenantID, actorID, productID pgtype.UUID, in WriteOffInput) (WriteOffResult, error) {
	if in.Qty <= 0 {
		return WriteOffResult{}, errors.New("jumlah penarikan harus > 0")
	}
	wType := strings.ToUpper(strings.TrimSpace(in.Type))
	if wType != "EXPIRED_DAMAGED" && wType != "RETURN_SUPPLIER" {
		return WriteOffResult{}, errors.New("tipe penarikan harus EXPIRED_DAMAGED atau RETURN_SUPPLIER")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return WriteOffResult{}, fmt.Errorf("begin write-off: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	prod, err := q.LockProductByID(ctx, sqlc.LockProductByIDParams{
		ID:       productID,
		TenantID: tenantID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return WriteOffResult{}, ErrProductNotFound
		}
		return WriteOffResult{}, fmt.Errorf("lock product: %w", err)
	}

	batchCode := strings.TrimSpace(in.BatchCode)
	if batchCode == "" {
		if prod.TrackExpiry {
			return WriteOffResult{}, ErrBatchNotFound
		}
		res, err := writeOffWithoutBatch(ctx, q, tenantID, actorID, prod, productID, roundQty3(in.Qty), wType, in.Reason)
		if err != nil {
			return WriteOffResult{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return WriteOffResult{}, fmt.Errorf("commit write-off: %w", err)
		}
		return res, nil
	}

	batch, err := q.LockProductBatchByCode(ctx, sqlc.LockProductBatchByCodeParams{
		TenantID:  tenantID,
		ProductID: productID,
		BatchCode: batchCode,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return WriteOffResult{}, ErrBatchNotFound
		}
		return WriteOffResult{}, fmt.Errorf("lock batch: %w", err)
	}

	qty := roundQty3(in.Qty)
	rem := db.FloatFromNumeric(batch.RemainingQty)
	if qty > rem {
		return WriteOffResult{}, fmt.Errorf("stok batch tersisa %.3f, tidak cukup untuk ditarik %.3f", rem, qty)
	}

	nextRem := roundQty3(rem - qty)
	if _, err := q.UpdateProductBatchRemaining(ctx, sqlc.UpdateProductBatchRemainingParams{
		ID:           batch.ID,
		TenantID:     tenantID,
		ProductID:    productID,
		RemainingQty: db.NumericFromFloat(nextRem, 3),
	}); err != nil {
		return WriteOffResult{}, fmt.Errorf("update batch remaining: %w", err)
	}

	newStock := math.Max(0, roundQty3(db.FloatFromNumeric(prod.CurrentStock)-qty))
	if _, err := q.UpdateProductStockAndCost(ctx, sqlc.UpdateProductStockAndCostParams{
		ID:           productID,
		TenantID:     tenantID,
		CurrentStock: db.NumericFromFloat(newStock, 3),
		CostPrice:    prod.CostPrice,
	}); err != nil {
		return WriteOffResult{}, fmt.Errorf("update product stock: %w", err)
	}

	unitCost := db.FloatFromNumeric(batch.UnitCost)
	if unitCost <= 0 {
		unitCost = db.FloatFromNumeric(prod.CostPrice)
	}
	var lossAmount int64
	movType := "WRITE_OFF_RETURN"
	if wType == "EXPIRED_DAMAGED" {
		movType = "WRITE_OFF_DAMAGED"
		lossAmount = int64(math.Round(qty * unitCost))
	}

	if _, err := q.InsertStockMovement(ctx, sqlc.InsertStockMovementParams{
		TenantID:     tenantID,
		ProductID:    productID,
		BatchID:      batch.ID,
		MovementType: movType,
		QtyDelta:     db.NumericFromFloat(-qty, 3),
		UnitCost:     db.NumericFromFloat(unitCost, 4),
		LossAmount:   lossAmount,
		Reason:       strings.TrimSpace(in.Reason),
		CreatedBy:    actorID,
	}); err != nil {
		return WriteOffResult{}, fmt.Errorf("insert write-off movement: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return WriteOffResult{}, fmt.Errorf("commit write-off: %w", err)
	}

	return WriteOffResult{
		ProductID:  productID.String(),
		BatchCode:  batch.BatchCode,
		Type:       wType,
		Qty:        qty,
		LossAmount: lossAmount,
		NewStock:   newStock,
	}, nil
}

func (s *Service) findOwnerProduct(ctx context.Context, tenantID, productID pgtype.UUID) (ProductOwnerView, error) {
	p, err := s.queries.GetProductByID(ctx, sqlc.GetProductByIDParams{
		ID:       productID,
		TenantID: tenantID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProductOwnerView{}, ErrProductNotFound
		}
		return ProductOwnerView{}, fmt.Errorf("get product: %w", err)
	}

	units, err := s.queries.ListProductUnitsByProduct(ctx, sqlc.ListProductUnitsByProductParams{
		TenantID:  tenantID,
		ProductID: productID,
	})
	if err != nil {
		return ProductOwnerView{}, fmt.Errorf("list product units: %w", err)
	}

	batches, err := s.queries.ListProductBatchesByProduct(ctx, sqlc.ListProductBatchesByProductParams{
		TenantID:  tenantID,
		ProductID: productID,
	})
	if err != nil {
		return ProductOwnerView{}, fmt.Errorf("list product batches: %w", err)
	}
	ownerMeta, err := s.batchOwnerMetaByProduct(ctx, tenantID, productID)
	if err != nil {
		return ProductOwnerView{}, err
	}
	rm, err := s.productReceiptMetaByProduct(ctx, tenantID, productID)
	if err != nil {
		return ProductOwnerView{}, err
	}

	uList := make([]UnitPayload, 0, len(units))
	for _, u := range units {
		uList = append(uList, toUnitPayload(u))
	}

	sort.SliceStable(batches, func(i, j int) bool {
		di := batches[i].ExpiryDate
		dj := batches[j].ExpiryDate
		if di.Valid != dj.Valid {
			return di.Valid
		}
		if di.Valid && !di.Time.Equal(dj.Time) {
			return di.Time.Before(dj.Time)
		}
		return batches[i].ReceivedAt.Time.Before(batches[j].ReceivedAt.Time)
	})

	ownerBatches := make([]BatchOwnerView, 0, len(batches))
	for _, b := range batches {
		ownerBatches = append(ownerBatches, s.toBatchOwnerView(b, ownerMeta[b.ID.String()]))
	}

	photoURL := p.PhotoKey
	if s.store != nil && p.PhotoKey != "" {
		photoURL = s.store.PublicURL(p.PhotoKey)
	}

	return ProductOwnerView{
		ID:                  p.ID.String(),
		SKU:                 p.Sku,
		Alias:               p.Alias,
		Name:                p.Name,
		Rack:                p.RackLocation,
		BaseUnit:            p.BaseUnit,
		Stock:               db.FloatFromNumeric(p.CurrentStock),
		MinStock:            db.FloatFromNumeric(p.MinStock),
		CostPrice:           db.FloatFromNumeric(p.CostPrice),
		TrackExpiry:         p.TrackExpiry,
		PhotoURL:            photoURL,
		IsActive:            p.IsActive,
		IsAudited:           p.IsAudited,
		HasReceipt:          rm.HasReceipt,
		LastPurchaseID:      rm.LastPurchaseID,
		LastPurchaseDate:    rm.LastPurchaseDate,
		LastSupplierID:      rm.LastSupplierID,
		LastSupplierName:    rm.LastSupplierName,
		LastReceiptUnit:     rm.LastReceiptUnit,
		LastReceiptUnitCost: rm.LastReceiptUnitCost,
		LastReceiptPhotoURL: rm.LastReceiptPhotoURL,
		Batches:             ownerBatches,
		Units:               uList,
	}, nil
}

// toUnitPayload maps a generated sqlc unit row to the frontend JSON shape.
func toUnitPayload(u sqlc.ProductUnit) UnitPayload {
	var barcode *string
	if u.Barcode.Valid {
		v := u.Barcode.String
		barcode = &v
	}
	var wsMin *float64
	if u.WholesaleMinQty.Valid {
		v := db.FloatFromNumeric(u.WholesaleMinQty)
		wsMin = &v
	}
	var wsPrice *int64
	if u.WholesalePrice.Valid {
		v := u.WholesalePrice.Int64
		wsPrice = &v
	}
	return UnitPayload{
		Unit:            u.UnitName,
		Conversion:      db.FloatFromNumeric(u.ConversionQty),
		Barcode:         barcode,
		RetailPrice:     u.RetailPrice,
		WholesaleMinQty: wsMin,
		WholesalePrice:  wsPrice,
	}
}

// isManagementRole reports whether the role may see HPP/cost fields.
func isManagementRole(role string) bool {
	switch strings.ToUpper(strings.TrimSpace(role)) {
	case "OWNER", "MANAGER":
		return true
	}
	return false
}

// fingerprintUnixNano safely converts the catalog fingerprint timestamp column to Unix
// nanoseconds regardless of how sqlc typed it (pgtype.Timestamptz, time.Time, pointer,
// or textual timestamps).
func fingerprintUnixNano(v any) int64 {
	switch t := v.(type) {
	case nil:
		return 0
	case pgtype.Timestamptz:
		if t.Valid {
			return t.Time.UnixNano()
		}
	case *pgtype.Timestamptz:
		if t != nil && t.Valid {
			return t.Time.UnixNano()
		}
	case pgtype.Date:
		if t.Valid {
			return t.Time.UnixNano()
		}
	case time.Time:
		return t.UnixNano()
	case *time.Time:
		if t != nil {
			return t.UnixNano()
		}
	case string:
		if parsed, err := time.Parse(time.RFC3339, t); err == nil {
			return parsed.UnixNano()
		}
	case []byte:
		if parsed, err := time.Parse(time.RFC3339, string(t)); err == nil {
			return parsed.UnixNano()
		}
	}
	return 0
}

func toPublicBatch(b sqlc.ProductBatch) BatchPublicView {
	exp := ""
	if b.ExpiryDate.Valid {
		exp = b.ExpiryDate.Time.Format("2006-01-02")
	}
	var sell *int64
	if b.CustomSellPrice.Valid {
		v := b.CustomSellPrice.Int64
		sell = &v
	}
	return BatchPublicView{
		Code:         b.BatchCode,
		ExpiryDate:   exp,
		RemainingQty: db.FloatFromNumeric(b.RemainingQty),
		SellPrice:    sell,
		Notes:        b.Notes,
		ReceivedAt:   b.ReceivedAt.Time.UTC().Format(time.RFC3339),
	}
}

func (s *Service) batchOwnerMetaByTenant(ctx context.Context, tenantID pgtype.UUID) (map[string]batchOwnerMeta, error) {
	rows, err := s.queries.ListProductBatchOwnerMetaByTenant(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list batch owner meta: %w", err)
	}
	out := make(map[string]batchOwnerMeta, len(rows))
	for _, m := range rows {
		out[m.BatchID.String()] = batchOwnerMeta{
			SupplierName:    m.SupplierName,
			PurchaseDate:    m.PurchaseDate,
			ReceiptPhotoURL: m.ReceiptPhotoUrl,
			HasSales:        m.HasSales,
		}
	}
	return out, nil
}

func (s *Service) batchOwnerMetaByProduct(ctx context.Context, tenantID, productID pgtype.UUID) (map[string]batchOwnerMeta, error) {
	rows, err := s.queries.ListProductBatchOwnerMetaByProduct(ctx, sqlc.ListProductBatchOwnerMetaByProductParams{
		TenantID:  tenantID,
		ProductID: productID,
	})
	if err != nil {
		return nil, fmt.Errorf("list batch owner meta: %w", err)
	}
	out := make(map[string]batchOwnerMeta, len(rows))
	for _, m := range rows {
		out[m.BatchID.String()] = batchOwnerMeta{
			SupplierName:    m.SupplierName,
			PurchaseDate:    m.PurchaseDate,
			ReceiptPhotoURL: m.ReceiptPhotoUrl,
			HasSales:        m.HasSales,
		}
	}
	return out, nil
}

func (s *Service) toProductReceiptMeta(
	purchaseID pgtype.UUID,
	purchaseDate pgtype.Date,
	supplierID, supplierName, unitName string,
	unitCost pgtype.Numeric,
	photoURL string,
) productReceiptMeta {
	rm := productReceiptMeta{
		HasReceipt:          purchaseID.Valid,
		LastSupplierID:      supplierID,
		LastSupplierName:    supplierName,
		LastReceiptUnit:     unitName,
		LastReceiptUnitCost: db.FloatFromNumeric(unitCost),
	}
	if purchaseID.Valid {
		rm.LastPurchaseID = purchaseID.String()
	}
	if purchaseDate.Valid {
		rm.LastPurchaseDate = purchaseDate.Time.Format("2006-01-02")
	}
	if photoURL != "" {
		rm.LastReceiptPhotoURL = photoURL
		if s.store != nil {
			rm.LastReceiptPhotoURL = s.store.PublicURL(photoURL)
		}
	}
	return rm
}

func (s *Service) productReceiptMetaByTenant(ctx context.Context, tenantID pgtype.UUID) (map[string]productReceiptMeta, error) {
	rows, err := s.queries.ListProductReceiptMetaByTenant(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list product receipt meta: %w", err)
	}
	out := make(map[string]productReceiptMeta, len(rows))
	for _, r := range rows {
		if !r.ProductID.Valid {
			continue
		}
		out[r.ProductID.String()] = s.toProductReceiptMeta(
			r.LastPurchaseID,
			r.LastPurchaseDate,
			r.LastSupplierID,
			r.LastSupplierName,
			r.LastReceiptUnit,
			r.LastReceiptUnitCost,
			r.LastReceiptPhotoUrl,
		)
	}
	return out, nil
}

func (s *Service) productReceiptMetaByProduct(ctx context.Context, tenantID, productID pgtype.UUID) (productReceiptMeta, error) {
	r, err := s.queries.GetProductReceiptMetaByProduct(ctx, sqlc.GetProductReceiptMetaByProductParams{
		TenantID:  tenantID,
		ProductID: productID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return productReceiptMeta{}, nil
		}
		return productReceiptMeta{}, fmt.Errorf("get product receipt meta: %w", err)
	}
	return s.toProductReceiptMeta(
		r.LastPurchaseID,
		r.LastPurchaseDate,
		r.LastSupplierID,
		r.LastSupplierName,
		r.LastReceiptUnit,
		r.LastReceiptUnitCost,
		r.LastReceiptPhotoUrl,
	), nil
}

func (s *Service) toBatchOwnerView(b sqlc.ProductBatch, meta batchOwnerMeta) BatchOwnerView {
	view := BatchOwnerView{
		BatchPublicView: toPublicBatch(b),
		UnitCost:        db.FloatFromNumeric(b.UnitCost),
		SupplierName:    meta.SupplierName,
		HasSales:        meta.HasSales,
	}
	if b.PurchaseID.Valid {
		view.PurchaseID = b.PurchaseID.String()
	}
	if meta.PurchaseDate.Valid {
		view.PurchaseDate = meta.PurchaseDate.Time.Format("2006-01-02")
	}
	if meta.ReceiptPhotoURL != "" {
		view.ReceiptPhotoURL = meta.ReceiptPhotoURL
		if s.store != nil {
			view.ReceiptPhotoURL = s.store.PublicURL(meta.ReceiptPhotoURL)
		}
	}
	return view
}

func validateUnits(units []UnitPayload) (string, []UnitPayload, error) {
	if len(units) == 0 {
		return "", nil, errors.New("minimal harus ada 1 satuan jual")
	}
	seen := make(map[string]struct{}, len(units))
	cleaned := make([]UnitPayload, 0, len(units))
	baseUnit := ""
	for _, u := range units {
		name := strings.ToUpper(strings.TrimSpace(u.Unit))
		if name == "" || u.Conversion <= 0 || u.RetailPrice < 0 {
			return "", nil, errors.New("nama satuan, konversi > 0, dan harga jual valid wajib diisi")
		}
		if _, dup := seen[name]; dup {
			return "", nil, fmt.Errorf("satuan %s duplikat", name)
		}
		seen[name] = struct{}{}
		u.Unit = name
		cleaned = append(cleaned, u)
		if math.Abs(u.Conversion-1.0) < 0.0001 {
			if baseUnit != "" {
				return "", nil, errors.New("hanya boleh ada 1 satuan dengan konversi 1 (satuan dasar)")
			}
			baseUnit = name
		}
	}
	if baseUnit == "" {
		baseUnit = cleaned[0].Unit
	}
	return baseUnit, cleaned, nil
}

func syncUnits(ctx context.Context, q *sqlc.Queries, tenantID, productID pgtype.UUID, units []UnitPayload) error {
	names := make([]string, 0, len(units))
	for _, u := range units {
		names = append(names, u.Unit)
		var bar pgtype.Text
		if u.Barcode != nil && strings.TrimSpace(*u.Barcode) != "" {
			bar = pgtype.Text{String: strings.TrimSpace(*u.Barcode), Valid: true}
		}
		var wsMin pgtype.Numeric
		if u.WholesaleMinQty != nil && *u.WholesaleMinQty > 0 {
			wsMin = db.NumericFromFloat(*u.WholesaleMinQty, 3)
		}
		var wsPrice pgtype.Int8
		if u.WholesalePrice != nil && *u.WholesalePrice >= 0 {
			wsPrice = pgtype.Int8{Int64: *u.WholesalePrice, Valid: true}
		}
		if _, err := q.UpsertProductUnit(ctx, sqlc.UpsertProductUnitParams{
			TenantID:        tenantID,
			ProductID:       productID,
			UnitName:        u.Unit,
			ConversionQty:   db.NumericFromFloat(u.Conversion, 3),
			Barcode:         bar,
			RetailPrice:     u.RetailPrice,
			WholesaleMinQty: wsMin,
			WholesalePrice:  wsPrice,
		}); err != nil {
			return fmt.Errorf("upsert unit %s: %w", u.Unit, err)
		}
	}
	if err := q.DeleteRemovedProductUnits(ctx, sqlc.DeleteRemovedProductUnitsParams{
		TenantID:  tenantID,
		ProductID: productID,
		Column3:   names,
	}); err != nil {
		return fmt.Errorf("delete removed units: %w", err)
	}
	return nil
}

// upsertInputBatch menyimpan satu batch dari form barang dan mengembalikan
// kode batch final (dibuat otomatis bila form mengosongkannya).
func upsertInputBatch(ctx context.Context, q *sqlc.Queries, tenantID, productID pgtype.UUID, defaultCost float64, b BatchInput, idx int, mode strangleMode) (string, error) {
	expDate, err := parseExpiryForMode(b.ExpiryDate, mode)
	if err != nil {
		return "", err
	}
	code := strings.TrimSpace(b.Code)
	if code == "" {
		code = fmt.Sprintf("B-%04d-%d", time.Now().UnixMilli()%10000, idx+1)
	}
	uCost := b.UnitCost
	if uCost <= 0 {
		uCost = defaultCost
	}
	if mode.enforcing() {
		uCost = roundCost4(uCost)
	}
	var customSell pgtype.Int8
	if b.SellPrice != nil && *b.SellPrice > 0 {
		customSell = pgtype.Int8{Int64: *b.SellPrice, Valid: true}
	}
	recAt := time.Now().UTC()
	if b.ReceivedAt != "" {
		if parsed, err := time.Parse(time.RFC3339, b.ReceivedAt); err == nil {
			recAt = parsed
		}
	}
	qty := math.Max(0, roundQty3(b.RemainingQty))
	if _, err := q.UpsertProductBatch(ctx, sqlc.UpsertProductBatchParams{
		TenantID:        tenantID,
		ProductID:       productID,
		BatchCode:       code,
		ExpiryDate:      expDate,
		InitialQty:      db.NumericFromFloat(qty, 3),
		RemainingQty:    db.NumericFromFloat(qty, 3),
		UnitCost:        db.NumericFromFloat(uCost, 4),
		CustomSellPrice: customSell,
		Notes:           strings.TrimSpace(b.Notes),
		ReceivedAt:      pgtype.Timestamptz{Time: recAt, Valid: true},
	}); err != nil {
		return "", fmt.Errorf("upsert batch %s: %w", code, err)
	}
	return code, nil
}

func replaceBatches(ctx context.Context, q *sqlc.Queries, tenantID, productID pgtype.UUID, defaultCost float64, batches []BatchInput, mode strangleMode) error {
	for idx, b := range batches {
		if _, err := upsertInputBatch(ctx, q, tenantID, productID, defaultCost, b, idx, mode); err != nil {
			return err
		}
	}
	return nil
}

// syncProductBatchesOnUpdate memuat batch lama lalu menjalankan guard update.
// Produk yang sudah punya batch tetap dijaga walau payload mengirim batches kosong.
func resolveBaseUnitConversionFactor(oldBase, newBase string, explicit float64, existingUnits []sqlc.ProductUnit) (float64, error) {
	if explicit < 0 {
		return 0, errors.New("faktor konversi satuan dasar harus lebih dari 0")
	}
	if strings.EqualFold(strings.TrimSpace(oldBase), strings.TrimSpace(newBase)) {
		return 1, nil
	}
	if explicit > 0 {
		return explicit, nil
	}
	target := normalizeUnitName(newBase)
	for _, eu := range existingUnits {
		if normalizeUnitName(eu.UnitName) == target {
			k := db.FloatFromNumeric(eu.ConversionQty)
			if k > 0 {
				return k, nil
			}
		}
	}
	return 1, nil
}

func applyBaseUnitConversionToProduct(existing sqlc.Product, k float64) (float64, float64) {
	stock := roundQty3(db.FloatFromNumeric(existing.CurrentStock) / k)
	cost := roundCost4(db.FloatFromNumeric(existing.CostPrice) * k)
	return stock, cost
}

func sumBatchRemaining(batches []BatchInput) float64 {
	total := 0.0
	for _, b := range batches {
		total += math.Max(0, roundQty3(b.RemainingQty))
	}
	return roundQty3(total)
}

func convertExistingBatches(ctx context.Context, q *sqlc.Queries, tenantID, productID pgtype.UUID, k, fallbackStock float64) ([]sqlc.ProductBatch, float64, error) {
	existing, err := q.ListProductBatchesByProduct(ctx, sqlc.ListProductBatchesByProductParams{
		TenantID:  tenantID,
		ProductID: productID,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list existing batches for conversion: %w", err)
	}
	if len(existing) == 0 {
		return nil, fallbackStock, nil
	}
	out := make([]sqlc.ProductBatch, 0, len(existing))
	total := 0.0
	for _, eb := range existing {
		newQty := roundQty3(db.FloatFromNumeric(eb.RemainingQty) / k)
		newCost := roundCost4(db.FloatFromNumeric(eb.UnitCost) * k)
		updated, err := q.ConvertProductBatchBaseUnit(ctx, sqlc.ConvertProductBatchBaseUnitParams{
			ID:           eb.ID,
			TenantID:     tenantID,
			ProductID:    productID,
			RemainingQty: db.NumericFromFloat(newQty, 3),
			UnitCost:     db.NumericFromFloat(newCost, 4),
		})
		if err != nil {
			return nil, 0, fmt.Errorf("convert batch %s: %w", eb.BatchCode, err)
		}
		out = append(out, updated)
		total += math.Max(0, newQty)
	}
	return out, roundQty3(total), nil
}

func (s *Service) syncProductBatchesOnUpdate(ctx context.Context, q *sqlc.Queries, tenantID, productID, actorID pgtype.UUID, actorRole string, in SaveProductInput, mode strangleMode) error {
	existingBatches, err := q.ListProductBatchesByProduct(ctx, sqlc.ListProductBatchesByProductParams{
		TenantID:  tenantID,
		ProductID: productID,
	})
	if err != nil {
		return fmt.Errorf("list existing batches: %w", err)
	}
	if len(existingBatches) == 0 && !in.TrackExpiry && len(in.Batches) == 0 {
		return nil
	}
	return syncUpdateBatches(ctx, q, tenantID, productID, actorID, actorRole, in.ChangeReason, in.CostPrice, in.Batches, mode, existingBatches)
}

func adjustmentReason(changeReason string) string {
	if reason := strings.TrimSpace(changeReason); reason != "" {
		return "Edit Barang · " + reason
	}
	return "Edit Barang"
}

// batchQtyTolerance adalah ambang aman pembanding desimal NUMERIC(12,3) agar
// edit metadata biasa (nama/rak) tidak dianggap mengubah sisa stok atau HPP.
const batchQtyTolerance = 0.0001

// syncUpdateBatches memperbarui/menambah batch dari form Edit Barang. Batch lama
// yang hilang dari form hanya boleh dihapus bila sisanya nol, tidak terhubung
// faktur, dan belum pernah terjual. Perubahan sisa/HPP dicatat beserta aktor dan
// alasan agar audit stok tetap utuh.
func syncUpdateBatches(ctx context.Context, q *sqlc.Queries, tenantID, productID, actorID pgtype.UUID, actorRole, reason string, defaultCost float64, batches []BatchInput, mode strangleMode, existing []sqlc.ProductBatch) error {
	reason = strings.TrimSpace(reason)
	incoming := incomingBatchCodes(batches)
	if err := checkBatchOmissions(ctx, q, tenantID, productID, existing, incoming, reason); err != nil {
		return err
	}
	existingByCode := indexBatchesByCode(existing)
	if err := validateBatchChanges(existingByCode, batches, actorRole, reason, defaultCost); err != nil {
		return err
	}
	if err := deleteOmittedBatches(ctx, q, tenantID, productID, actorID, existing, incoming, reason); err != nil {
		return err
	}
	return upsertAndLogBatches(ctx, q, tenantID, productID, actorID, defaultCost, batches, mode, existingByCode, reason)
}

func incomingBatchCodes(batches []BatchInput) map[string]bool {
	out := make(map[string]bool, len(batches))
	for _, b := range batches {
		if code := strings.TrimSpace(b.Code); code != "" {
			out[code] = true
		}
	}
	return out
}

func indexBatchesByCode(existing []sqlc.ProductBatch) map[string]sqlc.ProductBatch {
	out := make(map[string]sqlc.ProductBatch, len(existing))
	for _, eb := range existing {
		out[eb.BatchCode] = eb
	}
	return out
}

func checkBatchOmissions(ctx context.Context, q *sqlc.Queries, tenantID, productID pgtype.UUID, existing []sqlc.ProductBatch, incoming map[string]bool, reason string) error {
	omitted := make([]sqlc.ProductBatch, 0, len(existing))
	for _, eb := range existing {
		if !incoming[eb.BatchCode] {
			omitted = append(omitted, eb)
		}
	}
	if len(omitted) == 0 {
		return nil
	}
	hasSales, err := batchSalesIndex(ctx, q, tenantID, productID)
	if err != nil {
		return err
	}
	for _, eb := range omitted {
		if err := validateBatchRemoval(eb, hasSales[eb.ID.String()], reason); err != nil {
			return err
		}
	}
	return nil
}

func batchSalesIndex(ctx context.Context, q *sqlc.Queries, tenantID, productID pgtype.UUID) (map[string]bool, error) {
	metaRows, err := q.ListProductBatchOwnerMetaByProduct(ctx, sqlc.ListProductBatchOwnerMetaByProductParams{
		TenantID:  tenantID,
		ProductID: productID,
	})
	if err != nil {
		return nil, fmt.Errorf("list batch owner meta: %w", err)
	}
	out := make(map[string]bool, len(metaRows))
	for _, m := range metaRows {
		out[m.BatchID.String()] = m.HasSales
	}
	return out, nil
}

func validateBatchRemoval(eb sqlc.ProductBatch, sold bool, reason string) error {
	if db.FloatFromNumeric(eb.RemainingQty) > batchQtyTolerance || eb.PurchaseID.Valid || sold {
		return fmt.Errorf("%w: %s", ErrBatchRemoveBlocked, eb.BatchCode)
	}
	if reason == "" {
		return fmt.Errorf("%w untuk menghapus batch %s", ErrBatchChangeReason, eb.BatchCode)
	}
	return nil
}

func deleteOmittedBatches(ctx context.Context, q *sqlc.Queries, tenantID, productID, actorID pgtype.UUID, existing []sqlc.ProductBatch, incoming map[string]bool, reason string) error {
	for _, eb := range existing {
		if incoming[eb.BatchCode] {
			continue
		}
		removed, err := q.DeleteUnusedProductBatchByCode(ctx, sqlc.DeleteUnusedProductBatchByCodeParams{
			TenantID:  tenantID,
			ProductID: productID,
			BatchCode: eb.BatchCode,
		})
		if err != nil {
			return fmt.Errorf("delete unused batch %s: %w", eb.BatchCode, err)
		}
		if removed == 0 {
			return fmt.Errorf("%w: %s", ErrBatchRemoveBlocked, eb.BatchCode)
		}
		logProductFieldChange(ctx, q, tenantID, productID, actorID,
			"batch_deleted:"+eb.BatchCode, eb.BatchCode, "dihapus", batchChangeSource(reason))
	}
	return nil
}

func upsertAndLogBatches(ctx context.Context, q *sqlc.Queries, tenantID, productID, actorID pgtype.UUID, defaultCost float64, batches []BatchInput, mode strangleMode, existing map[string]sqlc.ProductBatch, reason string) error {
	for idx, b := range batches {
		code, err := upsertInputBatch(ctx, q, tenantID, productID, defaultCost, b, idx, mode)
		if err != nil {
			return err
		}
		if eb, ok := existing[code]; ok {
			logBatchChanges(ctx, q, tenantID, productID, actorID, eb, b, defaultCost, reason)
		}
	}
	return nil
}

func validateBatchChanges(existing map[string]sqlc.ProductBatch, batches []BatchInput, actorRole, reason string, defaultCost float64) error {
	needsReason := false
	for _, b := range batches {
		eb, ok := existing[strings.TrimSpace(b.Code)]
		if !ok {
			continue
		}
		changed, err := validateBatchDelta(eb, b, actorRole, defaultCost)
		if err != nil {
			return err
		}
		if changed {
			needsReason = true
		}
	}
	if needsReason && reason == "" {
		return ErrBatchChangeReason
	}
	return nil
}

func validateBatchDelta(eb sqlc.ProductBatch, b BatchInput, actorRole string, defaultCost float64) (bool, error) {
	oldQty := db.FloatFromNumeric(eb.RemainingQty)
	newQty := roundQty3(math.Max(0, b.RemainingQty))
	oldCost := db.FloatFromNumeric(eb.UnitCost)
	newCost := effectiveBatchCost(b.UnitCost, defaultCost)
	if !isOwnerRole(actorRole) && isCostZeroed(oldCost, newCost) {
		return false, ErrBatchCostZeroNeedsOwner
	}
	return qtyDecreased(oldQty, newQty) || costChanged(oldCost, newCost), nil
}

func qtyDecreased(oldQty, newQty float64) bool {
	return oldQty-newQty > batchQtyTolerance
}

func costChanged(oldCost, newCost float64) bool {
	return oldCost > batchQtyTolerance && math.Abs(oldCost-newCost) > batchQtyTolerance
}

func isCostZeroed(oldCost, newCost float64) bool {
	return oldCost > batchQtyTolerance && newCost <= batchQtyTolerance
}

func isOwnerRole(role string) bool {
	return strings.ToUpper(strings.TrimSpace(role)) == "OWNER"
}

func logBatchChanges(ctx context.Context, q *sqlc.Queries, tenantID, productID, actorID pgtype.UUID, eb sqlc.ProductBatch, b BatchInput, defaultCost float64, reason string) {
	source := batchChangeSource(reason)
	oldQty := db.FloatFromNumeric(eb.RemainingQty)
	newQty := roundQty3(math.Max(0, b.RemainingQty))
	if math.Abs(oldQty-newQty) > batchQtyTolerance {
		logProductFieldChange(ctx, q, tenantID, productID, actorID,
			"batch_remaining:"+eb.BatchCode, formatPlainFloat(oldQty), formatPlainFloat(newQty), source)
	}
	oldCost := db.FloatFromNumeric(eb.UnitCost)
	newCost := effectiveBatchCost(b.UnitCost, defaultCost)
	if math.Abs(oldCost-newCost) > batchQtyTolerance {
		logProductFieldChange(ctx, q, tenantID, productID, actorID,
			"batch_unit_cost:"+eb.BatchCode, formatPlainFloat(oldCost), formatPlainFloat(newCost), source)
	}
}

func effectiveBatchCost(input, fallback float64) float64 {
	if input <= 0 {
		return fallback
	}
	return roundCost4(input)
}

func formatPlainFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func batchChangeSource(reason string) string {
	if reason == "" {
		return "edit_barang"
	}
	return "edit_barang: " + reason
}

// reconcileBatchesToStock menyesuaikan lapisan batch agar total remaining_qty
// sama dengan stok fisik hasil Cek Cepat. Kenaikan ditambahkan ke batch terakhir;
// penurunan dipotong FEFO (expiry terdekat lebih dulu).
func reconcileBatchesToStock(ctx context.Context, q *sqlc.Queries, tenantID, productID pgtype.UUID, batches []sqlc.ProductBatch, targetStock, unitCost float64) error {
	sum := 0.0
	for _, b := range batches {
		sum += math.Max(0, db.FloatFromNumeric(b.RemainingQty))
	}
	diff := roundQty3(targetStock - sum)
	if math.Abs(diff) < 0.0001 {
		return nil
	}

	if diff > 0 {
		if len(batches) == 0 {
			_, err := q.UpsertProductBatch(ctx, sqlc.UpsertProductBatchParams{
				TenantID:     tenantID,
				ProductID:    productID,
				BatchCode:    newStockInBatchCode(time.Now()),
				ExpiryDate:   pgtype.Date{Valid: false},
				InitialQty:   db.NumericFromFloat(diff, 3),
				RemainingQty: db.NumericFromFloat(diff, 3),
				UnitCost:     db.NumericFromFloat(unitCost, 4),
				Notes:        "Penyesuaian Cek Cepat",
				ReceivedAt:   pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true},
			})
			if err != nil {
				return fmt.Errorf("create adjustment batch: %w", err)
			}
			return nil
		}
		last := batches[len(batches)-1]
		next := roundQty3(db.FloatFromNumeric(last.RemainingQty) + diff)
		return updateBatchRemaining(ctx, q, tenantID, productID, last.ID, next)
	}

	need := -diff
	for _, b := range batches {
		if need < 0.0001 {
			break
		}
		rem := math.Max(0, db.FloatFromNumeric(b.RemainingQty))
		if rem < 0.0001 {
			continue
		}
		take := math.Min(rem, need)
		if err := updateBatchRemaining(ctx, q, tenantID, productID, b.ID, roundQty3(rem-take)); err != nil {
			return err
		}
		need = roundQty3(need - take)
	}
	return nil
}

func updateBatchRemaining(ctx context.Context, q *sqlc.Queries, tenantID, productID, batchID pgtype.UUID, remaining float64) error {
	if _, err := q.UpdateProductBatchRemaining(ctx, sqlc.UpdateProductBatchRemainingParams{
		ID:           batchID,
		TenantID:     tenantID,
		ProductID:    productID,
		RemainingQty: db.NumericFromFloat(math.Max(0, roundQty3(remaining)), 3),
	}); err != nil {
		return fmt.Errorf("update batch remaining: %w", err)
	}
	return nil
}

// writeOffWithoutBatch mencatat penarikan stok untuk produk tanpa batch
// (mis. barang tanpa masa kadaluarsa) langsung ke products.current_stock.
func writeOffWithoutBatch(ctx context.Context, q *sqlc.Queries, tenantID, actorID pgtype.UUID, prod sqlc.Product, productID pgtype.UUID, qty float64, wType, reason string) (WriteOffResult, error) {
	rem := math.Max(0, roundQty3(db.FloatFromNumeric(prod.CurrentStock)))
	if qty > rem {
		return WriteOffResult{}, fmt.Errorf("stok tersisa %.3f, tidak cukup untuk ditarik %.3f", rem, qty)
	}
	newStock := roundQty3(rem - qty)
	if _, err := q.UpdateProductStockAndCost(ctx, sqlc.UpdateProductStockAndCostParams{
		ID:           productID,
		TenantID:     tenantID,
		CurrentStock: db.NumericFromFloat(newStock, 3),
		CostPrice:    prod.CostPrice,
	}); err != nil {
		return WriteOffResult{}, fmt.Errorf("update product stock: %w", err)
	}

	unitCost := db.FloatFromNumeric(prod.CostPrice)
	var lossAmount int64
	movType := "WRITE_OFF_RETURN"
	if wType == "EXPIRED_DAMAGED" {
		movType = "WRITE_OFF_DAMAGED"
		lossAmount = int64(math.Round(qty * unitCost))
	}
	if _, err := q.InsertStockMovement(ctx, sqlc.InsertStockMovementParams{
		TenantID:     tenantID,
		ProductID:    productID,
		MovementType: movType,
		QtyDelta:     db.NumericFromFloat(-qty, 3),
		UnitCost:     db.NumericFromFloat(unitCost, 4),
		LossAmount:   lossAmount,
		Reason:       strings.TrimSpace(reason),
		CreatedBy:    actorID,
	}); err != nil {
		return WriteOffResult{}, fmt.Errorf("insert write-off movement: %w", err)
	}
	return WriteOffResult{
		ProductID:  productID.String(),
		Type:       wType,
		Qty:        qty,
		LossAmount: lossAmount,
		NewStock:   newStock,
	}, nil
}

// newStockInBatchCode menghasilkan kode batch unik agar StockIn beruntun tidak
// menimpa remaining_qty batch lama lewat ON CONFLICT.
func newStockInBatchCode(now time.Time) string {
	suf := make([]byte, 3)
	_, _ = rand.Read(suf)
	return fmt.Sprintf("IN-%s-%s", now.Format("20060102"), strings.ToUpper(hex.EncodeToString(suf)))
}

func parseNullableDate(s string) (pgtype.Date, error) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return pgtype.Date{Valid: false}, nil
	}
	t, err := time.Parse("2006-01-02", trimmed)
	if err != nil {
		return pgtype.Date{}, fmt.Errorf("format tanggal EXP harus YYYY-MM-DD (%q)", trimmed)
	}
	return pgtype.Date{Time: t, Valid: true}, nil
}

func generateSKU(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToUpper(name) {
		switch {
		case (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case !lastDash && b.Len() > 0:
			b.WriteByte('-')
			lastDash = true
		}
		if b.Len() >= 10 {
			break
		}
	}
	prefix := strings.Trim(b.String(), "-")
	if prefix == "" {
		prefix = "BRG"
	}
	suf := make([]byte, 2)
	_, _ = rand.Read(suf)
	return prefix + "-" + strings.ToUpper(hex.EncodeToString(suf))
}

func roundQty3(v float64) float64 {
	return math.Round(v*1000) / 1000
}

func isUniqueErr(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// --- Tahap 2 (#3): normalisasi & validasi katalog (shadow & enforce) ---
//
// CATALOG_STRANGLE_MODE=shadow membuat CreateProduct, UpdateProduct, dan StockIn
// memeriksa payload dengan helper normalize.go lalu mencatat temuan sebagai
// warning slog. Tidak ada nilai yang diubah dan tidak ada request yang ditolak,
// sehingga data iPOS yang masuk bertahap tetap diproses persis seperti
// sebelumnya (zero-domino) dan kontrak JSON tidak bertambah field.
//
// CATALOG_STRANGLE_MODE=enforce mencatat temuan yang sama, lalu merapikan
// payload ke bentuk kanonik kolom basis data (nama/alias, SKU & barcode, HPP 4
// desimal, tanggal EXP longgar iPOS) dan hanya menolak data yang tidak dapat
// dirapikan secara deterministik (satuan jual tak dikenal saat stok masuk).
// Nama barang kembar tetap dilaporkan sebagai warning, tidak diblokir, agar
// impor bertahap iPOS tidak terhenti sebelum owner meninjau katalognya.

// reportShadowFindings mencetak temuan shadow sebagai warning; tanpa temuan
// tidak ada log yang ditulis sama sekali.
func (s *Service) reportShadowFindings(action string, findings []string) {
	for _, f := range findings {
		slog.Warn("catalog shadow: " + action + ": " + f)
	}
}

// productFindings membandingkan payload produk dengan hasil normalisasi baku
// tanpa menyentuh payload. excludeID diabaikan saat memeriksa duplikat nama
// (dipakai UpdateProduct supaya produk tidak dianggap duplikat dirinya).
func (s *Service) productFindings(ctx context.Context, tenantID, excludeID pgtype.UUID, in SaveProductInput, mode strangleMode) []string {
	findings := make([]string, 0, 4)
	add := func(format string, args ...any) {
		findings = append(findings, fmt.Sprintf(format, args...))
	}

	if norm := normalizeName(in.Name); norm != strings.TrimSpace(in.Name) {
		add("name %q perlu normalisasi whitespace menjadi %q", in.Name, norm)
	}
	if skuNorm := strings.ToUpper(normalizeBarcode(in.SKU)); skuNorm != strings.TrimSpace(in.SKU) {
		add("sku %q akan disimpan dalam bentuk kanonik %q (spasi/tanda hubung dibuang, huruf besar)", in.SKU, skuNorm)
	}
	if norm := normalizeName(in.Alias); norm != strings.TrimSpace(in.Alias) {
		add("alias %q perlu normalisasi whitespace menjadi %q", in.Alias, norm)
	}
	if in.CostPrice < 0 {
		add("cost_price %v negatif akan di-clamp menjadi 0", in.CostPrice)
	} else if roundCost4(in.CostPrice) != in.CostPrice {
		add("cost_price %v perlu pembulatan 4 desimal menjadi %v", in.CostPrice, roundCost4(in.CostPrice))
	}
	if in.Stock < 0 || in.MinStock < 0 {
		add("stok/min_stok negatif akan di-clamp menjadi 0")
	}

	seenBarcode := make(map[string]string, len(in.Units))
	for _, u := range in.Units {
		unitLabel := strings.ToUpper(strings.TrimSpace(u.Unit))
		if u.WholesalePrice != nil {
			switch {
			case *u.WholesalePrice < 0:
				add("harga grosir satuan %s %d negatif akan diabaikan", unitLabel, *u.WholesalePrice)
			case u.RetailPrice > 0 && *u.WholesalePrice >= u.RetailPrice:
				add("harga grosir satuan %s (Rp %d) tidak lebih murah dari harga jual (Rp %d)",
					unitLabel, *u.WholesalePrice, u.RetailPrice)
			}
		}
		if u.Barcode == nil {
			continue
		}
		raw := strings.TrimSpace(*u.Barcode)
		if raw == "" {
			continue
		}
		key := normalizeBarcode(raw)
		if prev, dup := seenBarcode[key]; dup {
			add("barcode %q pada satuan %s sama dengan satuan %s; index unik per tenant akan menolaknya",
				raw, unitLabel, prev)
		} else {
			seenBarcode[key] = unitLabel
		}
		if key != raw {
			add("barcode satuan %s %q mengandung spasi/tanda hubung; index unik memakai %q",
				unitLabel, *u.Barcode, key)
		}
	}

	seenBatchCode := make(map[string]int, len(in.Batches))
	for i, b := range in.Batches {
		label := fmt.Sprintf("batch ke-%d", i+1)
		if code := strings.TrimSpace(b.Code); code != "" {
			if normalizeName(code) != code {
				add("%s code %q perlu normalisasi whitespace menjadi %q", label, b.Code, normalizeName(code))
			}
			if prev, dup := seenBatchCode[code]; dup {
				add("%s code %q duplikat dengan batch ke-%d pada payload yang sama", label, code, prev)
			} else {
				seenBatchCode[code] = i + 1
			}
		}
		if exp := strings.TrimSpace(b.ExpiryDate); exp != "" {
			if _, err := parseFlexibleDate(b.ExpiryDate); err != nil {
				add("%s %v", label, err)
			} else if _, err := parseNullableDate(b.ExpiryDate); err != nil {
				if mode.enforcing() {
					add("%s expiry_date %q format non-ISO (DD/MM/YYYY) akan dikonversi otomatis", label, b.ExpiryDate)
				} else {
					add("%s expiry_date %q memakai format non-ISO (DD/MM/YYYY); saat ini ditolak", label, b.ExpiryDate)
				}
			}
		}
		if roundCost4(b.UnitCost) != b.UnitCost {
			add("%s unit_cost %v perlu pembulatan 4 desimal menjadi %v", label, b.UnitCost, roundCost4(b.UnitCost))
		}
		if b.RemainingQty < 0 {
			add("%s remaining_qty negatif akan di-clamp menjadi 0", label)
		}
	}

	if key := productNameKey(in.Name); key != "" {
		prods, err := s.queries.ListProductsByTenant(ctx, tenantID)
		if err != nil {
			add("pemeriksaan duplikat nama gagal: %v", err)
		}
		for _, p := range prods {
			if excludeID.Valid && p.ID == excludeID {
				continue
			}
			if productNameKey(p.Name) == key {
				add("nama barang sama dengan produk %q (SKU %s)", p.Name, p.Sku)
				break
			}
		}
	}
	return findings
}

// stockInFindings memeriksa drift normalisasi pada payload stok masuk tanpa
// mengubah nilai yang diproses.
func stockInFindings(in StockInInput, mode strangleMode) []string {
	findings := make([]string, 0, 2)
	add := func(format string, args ...any) {
		findings = append(findings, fmt.Sprintf(format, args...))
	}

	if norm := normalizeName(in.UnitName); norm != strings.TrimSpace(in.UnitName) {
		add("unit_name %q perlu normalisasi whitespace menjadi %q", in.UnitName, norm)
	}
	if in.UnitBuyPrice < 0 {
		add("unit_buy_price %d negatif akan diabaikan (HPP lama dipertahankan)", in.UnitBuyPrice)
	}
	if in.SellPrice < 0 {
		add("sell_price %d negatif akan diabaikan", in.SellPrice)
	}
	if roundQty3(in.Qty) != in.Qty {
		add("qty %v akan dibulatkan menjadi %.3f", in.Qty, roundQty3(in.Qty))
	}
	if exp := strings.TrimSpace(in.ExpiryDate); exp != "" {
		if _, err := parseFlexibleDate(in.ExpiryDate); err != nil {
			add("%v", err)
		} else if _, err := parseNullableDate(in.ExpiryDate); err != nil {
			if mode.enforcing() {
				add("expiry_date %q format non-ISO (DD/MM/YYYY) akan dikonversi otomatis", in.ExpiryDate)
			} else {
				add("expiry_date %q memakai format non-ISO (DD/MM/YYYY); saat ini ditolak", in.ExpiryDate)
			}
		}
	}
	return findings
}

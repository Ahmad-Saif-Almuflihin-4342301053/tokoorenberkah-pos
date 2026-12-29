package purchases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const priceAlertThresholdPct = 0.05

// CommitPurchaseItemInput represents a single reviewed item to commit into purchase_items.
type CommitPurchaseItemInput struct {
	ProductID                string                   `json:"product_id,omitempty"`
	ProductName              string                   `json:"product_name,omitempty"`
	RawItemName              string                   `json:"raw_item_name"`
	UnitName                 string                   `json:"unit_name"`
	UnitConversion           *float64                 `json:"unit_conversion,omitempty"`
	BaseUnit                 string                   `json:"base_unit,omitempty"`
	BaseUnitConversionFactor *float64                 `json:"base_unit_conversion_factor,omitempty"`
	RackLocation             *string                  `json:"rack_location,omitempty"`
	LocationID               *string                  `json:"location_id,omitempty"`
	TrackExpiry              *bool                    `json:"track_expiry,omitempty"`
	Units                    []CommitProductUnitInput `json:"units,omitempty"`
	ReplaceUnits             bool                     `json:"replace_units,omitempty"`
	UseLineTotalForHPP       bool                     `json:"use_line_total_for_hpp,omitempty"`
	Qty                      float64                  `json:"qty"`
	UnitCost                 float64                  `json:"unit_cost"`
	Subtotal                 *int64                   `json:"subtotal,omitempty"`
	ExpiryDate               string                   `json:"expiry_date,omitempty"`
	UpdateHPP                *bool                    `json:"update_hpp,omitempty"`
	SaveAlias                *bool                    `json:"save_alias,omitempty"`
}

// CommitPurchaseInput represents the payload for POST /api/v1/purchases/{id}/commit.
type CommitPurchaseInput struct {
	SupplierID          *string                   `json:"supplier_id,omitempty"`
	InvoiceNo           *string                   `json:"invoice_no,omitempty"`
	PurchaseDate        *string                   `json:"purchase_date,omitempty"`
	TotalAmount         *int64                    `json:"total_amount,omitempty"`
	PaymentStatus       *string                   `json:"payment_status,omitempty"`
	ExpenseCategory     *string                   `json:"expense_category,omitempty"`
	AffectStock         *bool                     `json:"affect_stock,omitempty"`
	AccountingRole      *string                   `json:"accounting_role,omitempty"`
	ParentPurchaseID    *string                   `json:"parent_purchase_id,omitempty"`
	AppliedExtractionID *string                   `json:"applied_extraction_id,omitempty"`
	SalesName           *string                   `json:"sales_name,omitempty"`
	DueDate             *string                   `json:"due_date,omitempty"`
	Notes               *string                   `json:"notes,omitempty"`
	TaxMode             *string                   `json:"tax_mode,omitempty"`
	PPNAmount           *int64                    `json:"ppn_amount,omitempty"`
	ExtraMetadata       map[string]any            `json:"extra_metadata,omitempty"`
	UpdateHPP           *bool                     `json:"update_hpp,omitempty"`
	IdempotencyKey      string                    `json:"idempotency_key,omitempty"`
	Items               []CommitPurchaseItemInput `json:"items"`
}

// CommitPurchaseResult is returned by POST /api/v1/purchases/{id}/commit.
type CommitPurchaseResult struct {
	Purchase           PurchaseDTO `json:"purchase"`
	AlreadyCommitted   bool        `json:"already_committed"`
	DuplicateWarning   string      `json:"duplicate_warning,omitempty"`
	AliasesSaved       int         `json:"aliases_saved"`
	BatchesCreated     int         `json:"batches_created"`
	PriceAlertsCreated int         `json:"price_alerts_created"`
	ProductsCreated    int         `json:"products_created,omitempty"`
}

// NormalizeAccountingRole validates and normalizes purchases.accounting_role.
func NormalizeAccountingRole(raw string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "", AccountingRolePrimary:
		return AccountingRolePrimary, nil
	case AccountingRoleReferenceOnly:
		return AccountingRoleReferenceOnly, nil
	default:
		return "", ErrInvalidAccountingRole
	}
}

type lockedPurchaseCommitRow struct {
	supplierID          pgtype.UUID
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
	expenseCategory     string
	affectStock         bool
	notes               string
	extraMetadataRaw    []byte
}

type lockedProductRow struct {
	id           pgtype.UUID
	name         string
	baseUnit     string
	currentStock float64
	currentCost  float64
	locationID   pgtype.UUID
	rackLocation string
	isAudited    bool
}

type preparedCommitItem struct {
	productID           pgtype.UUID
	productName         string
	rawItemName         string
	unitName            string
	unitConversion      *float64
	baseUnit            string
	rackLocation        *string
	locationID          *string
	trackExpiry         *bool
	units               []normalizedCommitUnit
	replaceUnits        bool
	useLineTotalForHPP  bool
	hasExplicitSubtotal bool
	qty                 float64
	unitCost            float64
	subtotal            int64
	expiryDate          pgtype.Date
	updateHPP           bool
	saveAlias           bool
}

// CommitPurchase atomically commits reviewed items onto an existing purchase invoice.
// It enforces SELECT ... FOR UPDATE on the purchase and all referenced products (sorted by ID),
// prevents double-commit (with idempotent retry support), mutates stock ONLY when
// affect_stock=true AND accounting_role=='PRIMARY', upserts supplier_product_aliases,
// and logs product_field_changes + price_alerts when HPP changes.
func (s *Service) CommitPurchase(
	ctx context.Context,
	tenantID, purchaseID, actorID pgtype.UUID,
	in CommitPurchaseInput,
) (CommitPurchaseResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return CommitPurchaseResult{}, fmt.Errorf("begin commit purchase: %w", err)
	}
	defer tx.Rollback(ctx)

	cur, err := lockPurchaseForCommit(ctx, tx, tenantID, purchaseID)
	if err != nil {
		return CommitPurchaseResult{}, err
	}

	meta := decodeMetadataMap(cur.extraMetadataRaw)
	idemKey := strings.TrimSpace(in.IdempotencyKey)

	if cur.committedAt.Valid {
		if idemKey != "" && meta["commit_idempotency_key"] == idemKey {
			dto, err := s.getPurchaseTx(ctx, tx, tenantID, purchaseID)
			if err != nil {
				return CommitPurchaseResult{}, err
			}
			return CommitPurchaseResult{
				Purchase:         dto,
				AlreadyCommitted: true,
			}, nil
		}
		return CommitPurchaseResult{}, ErrPurchaseAlreadyCommitted
	}

	if err := applyCommitHeaderUpdates(ctx, tx, tenantID, &cur, in); err != nil {
		return CommitPurchaseResult{}, err
	}

	defaultUpdateHPP := cur.affectStock && cur.accountingRole == AccountingRolePrimary
	if in.UpdateHPP != nil {
		defaultUpdateHPP = *in.UpdateHPP
	}
	// Hard invariant: REFERENCE_ONLY never mutates stock or master HPP.
	if cur.accountingRole != AccountingRolePrimary {
		defaultUpdateHPP = false
	}

	items, subtotals, err := prepareCommitItems(in.Items, defaultUpdateHPP)
	if err != nil {
		return CommitPurchaseResult{}, err
	}

	if in.TotalAmount != nil {
		if *in.TotalAmount < 0 {
			return CommitPurchaseResult{}, fmt.Errorf("%w: total_amount tidak boleh negatif", ErrInvalidInput)
		}
		cur.totalAmount = *in.TotalAmount
	} else if len(subtotals) > 0 {
		cur.totalAmount = ComputePurchaseTotal(nil, subtotals)
	}

	shouldMutateStock := cur.affectStock && cur.accountingRole == AccountingRolePrimary
	shouldCreateInlineCatalog := shouldAllowInlineCatalogCreate(cur)
	if shouldCreateInlineCatalog {
		if err := resolveInlineExistingProductsTx(ctx, tx, tenantID, shouldMutateStock, items); err != nil {
			return CommitPurchaseResult{}, err
		}
	}

	// Lock all referenced products in deterministic ascending ID order to prevent deadlocks.
	lockedProducts, err := lockProductsForCommit(ctx, tx, tenantID, items)
	if err != nil {
		return CommitPurchaseResult{}, err
	}

	invoiceLabel := cur.invoiceNo
	if invoiceLabel == "" {
		invoiceLabel = purchaseID.String()
	}

	var (
		batchesCreated     int
		aliasesSaved       int
		priceAlertsCreated int
		productsCreated    int
	)

	if err := applyCommitTaxMetadata(meta, in.TaxMode, in.PPNAmount); err != nil {
		return CommitPurchaseResult{}, err
	}

	if _, err := tx.Exec(ctx, `
		DELETE FROM purchase_items
		WHERE purchase_id = $1 AND tenant_id = $2
	`, purchaseID, tenantID); err != nil {
		return CommitPurchaseResult{}, fmt.Errorf("replace purchase items on commit: %w", err)
	}

	createdByName := make(map[string]*lockedProductRow)
	for _, it := range items {
		stats, err := commitSingleItemTx(
			ctx, tx, tenantID, actorID, purchaseID, cur, invoiceLabel,
			shouldMutateStock, it, lockedProducts, createdByName,
		)
		if err != nil {
			return CommitPurchaseResult{}, err
		}
		batchesCreated += stats.batchesCreated
		aliasesSaved += stats.aliasesSaved
		priceAlertsCreated += stats.priceAlertsCreated
		productsCreated += stats.productsCreated
	}

	for k, v := range in.ExtraMetadata {
		meta[k] = v
	}
	if err := applyCommitTaxMetadata(meta, in.TaxMode, in.PPNAmount); err != nil {
		return CommitPurchaseResult{}, err
	}
	if idemKey != "" {
		meta["commit_idempotency_key"] = idemKey
	}
	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return CommitPurchaseResult{}, fmt.Errorf("marshal extra_metadata: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE purchases
		SET supplier_id = $3,
		    parent_purchase_id = $4,
		    accounting_role = $5,
		    applied_extraction_id = $6,
		    committed_at = NOW(),
		    sales_name = $7,
		    due_date = $8,
		    invoice_no = $9,
		    purchase_date = $10,
		    total_amount = $11,
		    payment_status = $12,
		    status = $13,
		    expense_category = $14,
		    affect_stock = $15,
		    notes = $16,
		    extra_metadata = $17,
		    updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`,
		purchaseID,
		tenantID,
		cur.supplierID,
		cur.parentPurchaseID,
		cur.accountingRole,
		cur.appliedExtractionID,
		cur.salesName,
		cur.dueDate,
		cur.invoiceNo,
		cur.purchaseDate,
		cur.totalAmount,
		cur.paymentStatus,
		StatusCompleted,
		cur.expenseCategory,
		cur.affectStock,
		cur.notes,
		metaJSON,
	); err != nil {
		return CommitPurchaseResult{}, fmt.Errorf("finalize committed purchase: %w", err)
	}

	dupWarning, err := detectDuplicatePurchaseWarning(ctx, tx, tenantID, purchaseID, cur.supplierID, cur.invoiceNo, cur.purchaseDate)
	if err != nil {
		return CommitPurchaseResult{}, err
	}

	dto, err := s.getPurchaseTx(ctx, tx, tenantID, purchaseID)
	if err != nil {
		return CommitPurchaseResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return CommitPurchaseResult{}, fmt.Errorf("commit purchase tx: %w", err)
	}

	return CommitPurchaseResult{
		Purchase:           dto,
		AlreadyCommitted:   false,
		DuplicateWarning:   dupWarning,
		AliasesSaved:       aliasesSaved,
		BatchesCreated:     batchesCreated,
		PriceAlertsCreated: priceAlertsCreated,
		ProductsCreated:    productsCreated,
	}, nil
}

func lockPurchaseForCommit(ctx context.Context, tx pgx.Tx, tenantID, purchaseID pgtype.UUID) (lockedPurchaseCommitRow, error) {
	var cur lockedPurchaseCommitRow
	err := tx.QueryRow(ctx, `
		SELECT
			supplier_id, parent_purchase_id, accounting_role, applied_extraction_id,
			committed_at, sales_name, due_date, invoice_no, purchase_date,
			total_amount, payment_status, expense_category, affect_stock, notes,
			extra_metadata
		FROM purchases
		WHERE id = $1 AND tenant_id = $2
		FOR UPDATE
	`, purchaseID, tenantID).Scan(
		&cur.supplierID,
		&cur.parentPurchaseID,
		&cur.accountingRole,
		&cur.appliedExtractionID,
		&cur.committedAt,
		&cur.salesName,
		&cur.dueDate,
		&cur.invoiceNo,
		&cur.purchaseDate,
		&cur.totalAmount,
		&cur.paymentStatus,
		&cur.expenseCategory,
		&cur.affectStock,
		&cur.notes,
		&cur.extraMetadataRaw,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return lockedPurchaseCommitRow{}, ErrPurchaseNotFound
		}
		return lockedPurchaseCommitRow{}, fmt.Errorf("lock purchase for commit: %w", err)
	}
	return cur, nil
}

func applyCommitHeaderUpdates(
	ctx context.Context,
	tx pgx.Tx,
	tenantID pgtype.UUID,
	cur *lockedPurchaseCommitRow,
	in CommitPurchaseInput,
) error {
	if in.SupplierID != nil {
		supID, err := resolveUpdatedSupplier(ctx, tx, tenantID, *in.SupplierID)
		if err != nil {
			return err
		}
		cur.supplierID = supID
	}
	if in.InvoiceNo != nil {
		cur.invoiceNo = strings.TrimSpace(*in.InvoiceNo)
	}
	if in.PurchaseDate != nil {
		d, err := ParsePurchaseDate(*in.PurchaseDate, time.Now().UTC())
		if err != nil {
			return err
		}
		cur.purchaseDate = d
	}
	if in.PaymentStatus != nil {
		norm, err := NormalizePaymentStatus(*in.PaymentStatus)
		if err != nil {
			return err
		}
		cur.paymentStatus = norm
	}
	if in.ExpenseCategory != nil {
		norm, err := NormalizeExpenseCategory(*in.ExpenseCategory)
		if err != nil {
			return err
		}
		cur.expenseCategory = norm
	}
	if in.AffectStock != nil {
		cur.affectStock = *in.AffectStock
	}
	if in.AccountingRole != nil {
		role, err := NormalizeAccountingRole(*in.AccountingRole)
		if err != nil {
			return err
		}
		cur.accountingRole = role
	}
	if in.ParentPurchaseID != nil {
		pid, err := parseOptionalUUID(*in.ParentPurchaseID)
		if err != nil {
			return fmt.Errorf("%w: parent_purchase_id tidak valid", ErrInvalidInput)
		}
		cur.parentPurchaseID = pid
	}
	if in.AppliedExtractionID != nil {
		eid, err := parseOptionalUUID(*in.AppliedExtractionID)
		if err != nil {
			return fmt.Errorf("%w: applied_extraction_id tidak valid", ErrInvalidInput)
		}
		cur.appliedExtractionID = eid
	}
	if in.SalesName != nil {
		cur.salesName = strings.TrimSpace(*in.SalesName)
	}
	if in.DueDate != nil {
		d, err := ParseOptionalDate(*in.DueDate)
		if err != nil {
			return fmt.Errorf("%w: due_date tidak valid", ErrInvalidInput)
		}
		cur.dueDate = d
	}
	if in.Notes != nil {
		cur.notes = strings.TrimSpace(*in.Notes)
	}
	return nil
}

func prepareCommitItems(in []CommitPurchaseItemInput, defaultUpdateHPP bool) ([]preparedCommitItem, []int64, error) {
	items := make([]preparedCommitItem, 0, len(in))
	subtotals := make([]int64, 0, len(in))
	for i, raw := range in {
		qty := RoundQty3(raw.Qty)
		if qty < 0 {
			return nil, nil, fmt.Errorf("%w: item #%d qty tidak boleh negatif", ErrInvalidInput, i+1)
		}
		unitCost := RoundCost4(raw.UnitCost)
		if unitCost < 0 {
			return nil, nil, fmt.Errorf("%w: item #%d unit_cost tidak boleh negatif", ErrInvalidInput, i+1)
		}
		prodID, rawName, err := parseItemProductAndName(i, raw.ProductID, raw.RawItemName)
		if err != nil {
			return nil, nil, err
		}
		unitName := normalizeUnitName(raw.UnitName)
		if unitName == "" {
			unitName = "PCS"
		}
		expDate, err := parseItemExpiry(i, raw.ExpiryDate)
		if err != nil {
			return nil, nil, err
		}
		sub := ComputeItemSubtotal(qty, unitCost, raw.Subtotal)
		if sub < 0 {
			return nil, nil, fmt.Errorf("%w: item #%d subtotal tidak boleh negatif", ErrInvalidInput, i+1)
		}
		updateHPP := boolOrDefault(raw.UpdateHPP, defaultUpdateHPP)
		saveAlias := boolOrDefault(raw.SaveAlias, false)
		if err := validateCommitUnitConversion(raw.UnitConversion); err != nil {
			return nil, nil, err
		}
		normUnits, err := normalizeCommitUnits(raw.Units, i)
		if err != nil {
			return nil, nil, err
		}
		items = append(items, preparedCommitItem{
			productID:           prodID,
			productName:         strings.TrimSpace(raw.ProductName),
			rawItemName:         rawName,
			unitName:            unitName,
			unitConversion:      raw.UnitConversion,
			baseUnit:            strings.TrimSpace(raw.BaseUnit),
			rackLocation:        raw.RackLocation,
			locationID:          raw.LocationID,
			trackExpiry:         raw.TrackExpiry,
			units:               normUnits,
			replaceUnits:        raw.ReplaceUnits,
			useLineTotalForHPP:  raw.UseLineTotalForHPP,
			hasExplicitSubtotal: raw.Subtotal != nil,
			qty:                 qty,
			unitCost:            unitCost,
			subtotal:            sub,
			expiryDate:          expDate,
			updateHPP:           updateHPP,
			saveAlias:           saveAlias,
		})
		subtotals = append(subtotals, sub)
	}
	return items, subtotals, nil
}

func lockProductsForCommit(
	ctx context.Context,
	tx pgx.Tx,
	tenantID pgtype.UUID,
	items []preparedCommitItem,
) (map[string]*lockedProductRow, error) {
	uniqueIDs := make(map[string]pgtype.UUID)
	keys := make([]string, 0)
	for _, it := range items {
		if !it.productID.Valid {
			continue
		}
		k := it.productID.String()
		if _, exists := uniqueIDs[k]; !exists {
			uniqueIDs[k] = it.productID
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	locked := make(map[string]*lockedProductRow, len(keys))
	for _, k := range keys {
		pid := uniqueIDs[k]
		var (
			name         string
			baseUnit     string
			stockNum     pgtype.Numeric
			costNum      pgtype.Numeric
			locationID   pgtype.UUID
			rackLocation string
			isAudited    bool
		)
		err := tx.QueryRow(ctx, `
			SELECT name, base_unit, current_stock, cost_price, location_id, rack_location, is_audited
			FROM products
			WHERE id = $1 AND tenant_id = $2
			FOR UPDATE
		`, pid, tenantID).Scan(&name, &baseUnit, &stockNum, &costNum, &locationID, &rackLocation, &isAudited)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, ErrProductNotFound
			}
			return nil, fmt.Errorf("lock product for commit: %w", err)
		}
		locked[k] = &lockedProductRow{
			id:           pid,
			name:         name,
			baseUnit:     baseUnit,
			currentStock: db.FloatFromNumeric(stockNum),
			currentCost:  db.FloatFromNumeric(costNum),
			locationID:   locationID,
			rackLocation: rackLocation,
			isAudited:    isAudited,
		}
	}
	return locked, nil
}

func resolveBatchReceivedAt(purchaseDate pgtype.Date, now time.Time) time.Time {
	if !purchaseDate.Valid {
		return now
	}
	todayUTC := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	pDayUTC := time.Date(purchaseDate.Time.Year(), purchaseDate.Time.Month(), purchaseDate.Time.Day(), 0, 0, 0, 0, time.UTC)
	if pDayUTC.Equal(todayUTC) {
		return now
	}
	return pDayUTC
}

func createBatchForCommit(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, actorID, purchaseID, supplierID, locationID pgtype.UUID,
	purchaseDate pgtype.Date,
	invoiceLabel string,
	it preparedCommitItem,
	conv, unitCostPerBase, currentStock float64,
) (pgtype.UUID, error) {
	addedBaseQty := RoundQty3(it.qty * conv)
	now := time.Now().UTC()
	receivedAt := resolveBatchReceivedAt(purchaseDate, now)
	batchCode := newPurchaseBatchCode(now)
	note := fmt.Sprintf("Pembelian %s", invoiceLabel)

	var batchID pgtype.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO product_batches (
			tenant_id, product_id, batch_code, expiry_date,
			initial_qty, remaining_qty, unit_cost, notes,
			received_at, supplier_id, purchase_id, location_id
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12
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
		pgtype.Timestamptz{Time: receivedAt, Valid: true},
		supplierID,
		purchaseID,
		locationID,
	).Scan(&batchID); err != nil {
		return pgtype.UUID{}, fmt.Errorf("create batch on commit: %w", err)
	}

	newStock := RoundQty3(currentStock + addedBaseQty)
	if _, err := tx.Exec(ctx, `
		UPDATE products
		SET current_stock = $3,
		    updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`, it.productID, tenantID, db.NumericFromFloat(newStock, 3)); err != nil {
		return pgtype.UUID{}, fmt.Errorf("update product stock on commit: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO stock_movements (
			tenant_id, product_id, batch_id, movement_type,
			qty_delta, unit_cost, loss_amount, reference_id,
			reason, created_by, location_id
		) VALUES (
			$1, $2, $3, 'STOCK_IN', $4, $5, 0, $6, $7, $8, $9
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
		locationID,
	); err != nil {
		return pgtype.UUID{}, fmt.Errorf("insert stock movement on commit: %w", err)
	}
	return batchID, nil
}

func applyProductHPPUpdate(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, actorID pgtype.UUID,
	prod *lockedProductRow,
	newCost float64,
	invoiceLabel string,
) (bool, error) {
	if _, err := tx.Exec(ctx, `
		UPDATE products
		SET cost_price = $3,
		    updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`, prod.id, tenantID, db.NumericFromFloat(newCost, 4)); err != nil {
		return false, fmt.Errorf("update product cost_price on commit: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO product_field_changes (
			tenant_id, product_id, field_name, old_value, new_value, actor_id, source_context
		) VALUES ($1, $2, 'cost_price', $3, $4, $5, $6)
	`,
		tenantID,
		prod.id,
		strconv.FormatFloat(prod.currentCost, 'f', -1, 64),
		strconv.FormatFloat(newCost, 'f', -1, 64),
		actorID,
		fmt.Sprintf("purchase_commit:%s", invoiceLabel),
	); err != nil {
		return false, fmt.Errorf("log product_field_changes on commit: %w", err)
	}

	if prod.currentCost > 0 && math.Abs(newCost-prod.currentCost)/prod.currentCost >= priceAlertThresholdPct {
		msg := fmt.Sprintf("HPP %s berubah dari %.2f menjadi %.2f (nota %s)", prod.name, prod.currentCost, newCost, invoiceLabel)
		if _, err := tx.Exec(ctx, `
			INSERT INTO price_alerts (tenant_id, product_id, message, old_cost, new_cost)
			VALUES ($1, $2, $3, $4, $5)
		`,
			tenantID,
			prod.id,
			msg,
			db.NumericFromFloat(prod.currentCost, 4),
			db.NumericFromFloat(newCost, 4),
		); err != nil {
			return false, fmt.Errorf("insert price_alerts on commit: %w", err)
		}
		return true, nil
	}
	return false, nil
}

func boolOrDefault(ptr *bool, fallback bool) bool {
	if ptr != nil {
		return *ptr
	}
	return fallback
}

func validateCommitUnitConversion(conv *float64) error {
	if conv != nil && *conv <= 0 {
		return fmt.Errorf("%w: unit_conversion harus lebih dari 0", ErrInvalidInput)
	}
	return nil
}

func resolveOrUpsertCommitUnitConversion(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, productID pgtype.UUID,
	unitName string,
	inlineConv *float64,
) (float64, error) {
	conv, err := lookupUnitConversion(ctx, tx, tenantID, productID, unitName)
	if err == nil {
		return conv, nil
	}
	if !errors.Is(err, ErrUnknownUnitConversion) || inlineConv == nil || *inlineConv <= 0 {
		return 0, err
	}
	normUnit := normalizeUnitName(unitName)
	if _, insErr := tx.Exec(ctx, `
		INSERT INTO product_units (tenant_id, product_id, unit_name, conversion_qty, retail_price)
		VALUES ($1, $2, $3, $4, 0)
	`, tenantID, productID, normUnit, db.NumericFromFloat(*inlineConv, 4)); insErr != nil {
		return 0, fmt.Errorf("insert inline product unit %s: %w", normUnit, insErr)
	}
	return *inlineConv, nil
}

func maybeUpdateProductHPPOnCommit(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, actorID, purchaseID pgtype.UUID,
	purchaseDate pgtype.Date,
	prod *lockedProductRow,
	newCost float64,
	invoiceLabel string,
) (bool, error) {
	isLatest, err := isLatestCompletedPurchaseForProduct(ctx, tx, tenantID, prod.id, purchaseID, purchaseDate)
	if err != nil || !isLatest {
		return false, err
	}
	alerted, err := applyProductHPPUpdate(ctx, tx, tenantID, actorID, prod, newCost, invoiceLabel)
	if err != nil {
		return false, err
	}
	prod.currentCost = newCost
	return alerted, nil
}

func isLatestCompletedPurchaseForProduct(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, productID, currentPurchaseID pgtype.UUID,
	purchaseDate pgtype.Date,
) (bool, error) {
	if !purchaseDate.Valid {
		return true, nil
	}
	var hasNewer bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM purchase_items pi
			JOIN purchases pu
			  ON pu.id = pi.purchase_id
			 AND pu.tenant_id = pi.tenant_id
			WHERE pi.tenant_id = $1
			  AND pi.product_id = $2
			  AND pu.id <> $3
			  AND pu.status = 'COMPLETED'
			  AND pu.accounting_role = 'PRIMARY'
			  AND pu.affect_stock = true
			  AND pu.purchase_date > $4
		)
	`, tenantID, productID, currentPurchaseID, purchaseDate).Scan(&hasNewer)
	if err != nil {
		return false, fmt.Errorf("check latest purchase chronology: %w", err)
	}
	return !hasNewer, nil
}

func upsertSupplierProductAlias(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, supplierID, productID, actorID pgtype.UUID,
	rawItemName, unitName string,
) error {
	norm := NormalizeAliasKey(rawItemName)
	if norm == "" {
		return nil
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO supplier_product_aliases (
			tenant_id, supplier_id, normalized_raw_name, raw_name_sample,
			product_id, default_unit, confirmed_by, confirmed_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
		ON CONFLICT (tenant_id, supplier_id, normalized_raw_name)
		DO UPDATE SET
			product_id = EXCLUDED.product_id,
			raw_name_sample = EXCLUDED.raw_name_sample,
			default_unit = EXCLUDED.default_unit,
			confirmed_by = EXCLUDED.confirmed_by,
			confirmed_at = NOW()
	`,
		tenantID,
		supplierID,
		norm,
		strings.TrimSpace(rawItemName),
		productID,
		unitName,
		actorID,
	)
	if err != nil {
		return fmt.Errorf("upsert supplier_product_aliases: %w", err)
	}
	return nil
}

func detectDuplicatePurchaseWarning(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, currentPurchaseID, supplierID pgtype.UUID,
	invoiceNo string,
	purchaseDate pgtype.Date,
) (string, error) {
	if !supplierID.Valid || strings.TrimSpace(invoiceNo) == "" || !purchaseDate.Valid {
		return "", nil
	}
	var otherID pgtype.UUID
	err := tx.QueryRow(ctx, `
		SELECT id
		FROM purchases
		WHERE tenant_id = $1
		  AND id <> $2
		  AND supplier_id = $3
		  AND LOWER(TRIM(invoice_no)) = LOWER(TRIM($4))
		  AND purchase_date = $5
		LIMIT 1
	`, tenantID, currentPurchaseID, supplierID, invoiceNo, purchaseDate).Scan(&otherID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("check duplicate purchase: %w", err)
	}
	return fmt.Sprintf("Peringatan: ditemukan nota lain (%s) dengan supplier, nomor faktur, dan tanggal yang sama.", otherID.String()), nil
}

func decodeMetadataMap(raw []byte) map[string]any {
	out := make(map[string]any)
	if len(raw) == 0 {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

package purchases

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// CommitProductUnitInput represents one sell/buy unit to create or update during CommitPurchase.
type CommitProductUnitInput struct {
	Unit            string   `json:"unit"`
	UnitName        string   `json:"unit_name,omitempty"`
	Conversion      float64  `json:"conversion"`
	ConversionQty   float64  `json:"conversion_qty,omitempty"`
	RetailPrice     int64    `json:"retail_price"`
	WholesalePrice  *int64   `json:"wholesale_price,omitempty"`
	WholesaleMinQty *float64 `json:"wholesale_min_qty,omitempty"`
	Barcode         string   `json:"barcode,omitempty"`
	IsBase          bool     `json:"is_base,omitempty"`
}

type normalizedCommitUnit struct {
	unitName        string
	conversionQty   float64
	retailPrice     int64
	wholesalePrice  *int64
	wholesaleMinQty *float64
	barcode         string
	isBase          bool
}

func normalizeCommitUnits(in []CommitProductUnitInput, itemIdx int) ([]normalizedCommitUnit, error) {
	if len(in) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]normalizedCommitUnit, 0, len(in))
	for j, raw := range in {
		u, err := normalizeSingleCommitUnit(raw, itemIdx, j)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[u.unitName]; dup {
			return nil, fmt.Errorf("%w: item #%d duplikat satuan %s", ErrInvalidInput, itemIdx+1, u.unitName)
		}
		seen[u.unitName] = struct{}{}
		out = append(out, u)
	}
	return out, nil
}

func normalizeSingleCommitUnit(raw CommitProductUnitInput, itemIdx, unitIdx int) (normalizedCommitUnit, error) {
	name := normalizeUnitName(raw.Unit)
	if name == "" {
		name = normalizeUnitName(raw.UnitName)
	}
	if name == "" {
		return normalizedCommitUnit{}, fmt.Errorf("%w: item #%d satuan #%d wajib diisi", ErrInvalidInput, itemIdx+1, unitIdx+1)
	}
	conv := raw.Conversion
	if conv == 0 {
		conv = raw.ConversionQty
	}
	if conv <= 0 {
		return normalizedCommitUnit{}, fmt.Errorf("%w: item #%d satuan %s konversi harus > 0", ErrInvalidInput, itemIdx+1, name)
	}
	if raw.RetailPrice < 0 {
		return normalizedCommitUnit{}, fmt.Errorf("%w: item #%d satuan %s harga jual tidak boleh negatif", ErrInvalidInput, itemIdx+1, name)
	}
	if err := validateCommitUnitWholesale(raw.WholesalePrice, raw.WholesaleMinQty, itemIdx, name); err != nil {
		return normalizedCommitUnit{}, err
	}
	return normalizedCommitUnit{
		unitName:        name,
		conversionQty:   RoundQty3(conv),
		retailPrice:     raw.RetailPrice,
		wholesalePrice:  raw.WholesalePrice,
		wholesaleMinQty: raw.WholesaleMinQty,
		barcode:         strings.TrimSpace(raw.Barcode),
		isBase:          raw.IsBase,
	}, nil
}

func validateCommitUnitWholesale(price *int64, minQty *float64, itemIdx int, unitName string) error {
	if price == nil {
		return nil
	}
	if *price < 0 {
		return fmt.Errorf("%w: item #%d satuan %s harga grosir tidak boleh negatif", ErrInvalidInput, itemIdx+1, unitName)
	}
	if *price > 0 && (minQty == nil || *minQty <= 0) {
		return fmt.Errorf("%w: item #%d satuan %s wholesale_min_qty wajib > 0 saat harga grosir diisi", ErrInvalidInput, itemIdx+1, unitName)
	}
	return nil
}

func computeCommitUnitCostPerBase(it preparedCommitItem, conv, fallbackCost float64) float64 {
	totalBaseQty := RoundQty3(it.qty * conv)
	if totalBaseQty > 0 && it.subtotal > 0 && (it.useLineTotalForHPP || it.unitCost == 0) {
		return RoundCost4(float64(it.subtotal) / totalBaseQty)
	}
	if totalBaseQty > 0 && it.subtotal > 0 && it.hasExplicitSubtotal && it.subtotal != ComputeItemSubtotal(it.qty, it.unitCost, nil) {
		return RoundCost4(float64(it.subtotal) / totalBaseQty)
	}
	if it.unitCost > 0 {
		return RoundCost4(it.unitCost / conv)
	}
	// Explicit bonus/free line (qty > 0, unit_cost = 0, subtotal = 0) gets batch unit_cost = 0
	// without overwriting master products.cost_price (guarded by shouldUpdateExistingHPP).
	if it.qty > 0 && it.unitCost == 0 && it.subtotal == 0 {
		return 0
	}
	return fallbackCost
}

func resolveCommitLocationTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID pgtype.UUID,
	locationIDStr *string,
	rackLocation *string,
) (pgtype.UUID, string, bool, error) {
	if locationIDStr == nil && rackLocation == nil {
		return pgtype.UUID{}, "", false, nil
	}
	var locID pgtype.UUID
	rack := ""
	if rackLocation != nil {
		rack = strings.TrimSpace(*rackLocation)
	}
	if locationIDStr != nil && strings.TrimSpace(*locationIDStr) != "" {
		parsed, err := db.ParseUUID(strings.TrimSpace(*locationIDStr))
		if err != nil {
			return pgtype.UUID{}, "", false, fmt.Errorf("%w: location_id tidak valid", ErrInvalidInput)
		}
		var locName string
		if err := tx.QueryRow(ctx, `
			SELECT name FROM storage_locations WHERE id = $1 AND tenant_id = $2
		`, parsed, tenantID).Scan(&locName); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return pgtype.UUID{}, "", false, fmt.Errorf("%w: lokasi rak tidak ditemukan", ErrInvalidInput)
			}
			return pgtype.UUID{}, "", false, fmt.Errorf("lookup storage location: %w", err)
		}
		locID = parsed
		if rack == "" {
			rack = locName
		}
	}
	return locID, rack, true, nil
}

func buildNewProductUnits(it preparedCommitItem) (string, []normalizedCommitUnit) {
	units := append([]normalizedCommitUnit(nil), it.units...)
	baseUnit := pickNewProductBaseUnit(it.baseUnit, it.unitName, units)
	units = ensureBaseUnitPresent(units, baseUnit)
	units = ensureBuyUnitPresent(units, baseUnit, it.unitName, it.unitConversion)
	return baseUnit, units
}

func pickNewProductBaseUnit(explicitBase, buyUnit string, units []normalizedCommitUnit) string {
	if base := normalizeUnitName(explicitBase); base != "" {
		return base
	}
	for _, u := range units {
		if u.isBase || u.conversionQty == 1 {
			return u.unitName
		}
	}
	if buyUnit != "" {
		return buyUnit
	}
	return "PCS"
}

func ensureBaseUnitPresent(units []normalizedCommitUnit, baseUnit string) []normalizedCommitUnit {
	for i := range units {
		if units[i].unitName == baseUnit {
			units[i].conversionQty = 1
			return units
		}
	}
	return append([]normalizedCommitUnit{{unitName: baseUnit, conversionQty: 1, retailPrice: 0, isBase: true}}, units...)
}

func ensureBuyUnitPresent(units []normalizedCommitUnit, baseUnit, buyUnit string, conv *float64) []normalizedCommitUnit {
	if buyUnit == "" || buyUnit == baseUnit || conv == nil || *conv <= 0 {
		return units
	}
	for _, u := range units {
		if u.unitName == buyUnit {
			return units
		}
	}
	return append(units, normalizedCommitUnit{
		unitName:      buyUnit,
		conversionQty: RoundQty3(*conv),
		retailPrice:   0,
	})
}

func isUnitsReadyForAudit(baseUnit string, units []normalizedCommitUnit) bool {
	if len(units) == 0 {
		return false
	}
	for _, u := range units {
		if u.unitName == baseUnit {
			return u.retailPrice > 0
		}
	}
	return false
}

func newInlineProductSKU() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "PRD-" + strings.ToUpper(hex.EncodeToString(b[:]))
}

func createInlineProductForCommitTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, actorID pgtype.UUID,
	it preparedCommitItem,
	invoiceLabel string,
) (*lockedProductRow, error) {
	name := strings.TrimSpace(it.productName)
	if name == "" {
		name = strings.TrimSpace(it.rawItemName)
	}
	if name == "" {
		return nil, fmt.Errorf("%w: nama barang baru wajib diisi", ErrInvalidInput)
	}

	baseUnit, units := buildNewProductUnits(it)
	conv := findUnitConvInSlice(units, it.unitName, it.unitConversion)
	unitCostPerBase := computeCommitUnitCostPerBase(it, conv, 0)

	locID, rackLoc, _, err := resolveCommitLocationTx(ctx, tx, tenantID, it.locationID, it.rackLocation)
	if err != nil {
		return nil, err
	}
	trackExpiry := it.expiryDate.Valid
	if it.trackExpiry != nil {
		trackExpiry = *it.trackExpiry
	}
	isAudited := isUnitsReadyForAudit(baseUnit, units)

	var (
		prodID    pgtype.UUID
		auditedBy pgtype.UUID
	)
	if isAudited {
		auditedBy = actorID
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO products (
			tenant_id, sku, name, rack_location, location_id,
			base_unit, cost_price, current_stock, track_expiry,
			is_active, is_audited, audited_at, audited_by
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7, 0, $8,
			true, $9, CASE WHEN $9 THEN NOW() ELSE NULL END, $10
		)
		RETURNING id
	`,
		tenantID, newInlineProductSKU(), name, rackLoc, locID,
		baseUnit, db.NumericFromFloat(unitCostPerBase, 4), trackExpiry,
		isAudited, auditedBy,
	).Scan(&prodID); err != nil {
		return nil, fmt.Errorf("insert inline product on commit: %w", err)
	}

	if err := upsertCommitProductUnitsTx(ctx, tx, tenantID, prodID, units); err != nil {
		return nil, err
	}
	if err := logProductFieldChangeTx(ctx, tx, tenantID, prodID, "is_audited", "", fmt.Sprintf("%t", isAudited), actorID, invoiceLabel); err != nil {
		return nil, err
	}

	return &lockedProductRow{
		id:           prodID,
		name:         name,
		baseUnit:     baseUnit,
		currentStock: 0,
		currentCost:  unitCostPerBase,
		locationID:   locID,
		rackLocation: rackLoc,
		isAudited:    isAudited,
	}, nil
}

func findUnitConvInSlice(units []normalizedCommitUnit, unitName string, inlineConv *float64) float64 {
	for _, u := range units {
		if u.unitName == unitName && u.conversionQty > 0 {
			return u.conversionQty
		}
	}
	if inlineConv != nil && *inlineConv > 0 {
		return *inlineConv
	}
	return 1
}

func upsertCommitProductUnitsTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, productID pgtype.UUID,
	units []normalizedCommitUnit,
) error {
	for _, u := range units {
		var (
			barcode   pgtype.Text
			whPrice   pgtype.Int8
			whMinQty  pgtype.Numeric
		)
		if u.barcode != "" {
			barcode = pgtype.Text{String: u.barcode, Valid: true}
		}
		if u.wholesalePrice != nil {
			whPrice = pgtype.Int8{Int64: *u.wholesalePrice, Valid: true}
		}
		if u.wholesaleMinQty != nil {
			whMinQty = db.NumericFromFloat(*u.wholesaleMinQty, 3)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO product_units (
				tenant_id, product_id, unit_name, conversion_qty,
				barcode, retail_price, wholesale_min_qty, wholesale_price
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (product_id, unit_name) DO UPDATE
			SET conversion_qty = EXCLUDED.conversion_qty,
			    barcode = COALESCE(NULLIF(EXCLUDED.barcode, ''), product_units.barcode),
			    retail_price = EXCLUDED.retail_price,
			    wholesale_min_qty = EXCLUDED.wholesale_min_qty,
			    wholesale_price = EXCLUDED.wholesale_price
		`,
			tenantID, productID, u.unitName, db.NumericFromFloat(u.conversionQty, 3),
			barcode, u.retailPrice, whMinQty, whPrice,
		); err != nil {
			return fmt.Errorf("upsert commit product unit %s: %w", u.unitName, err)
		}
	}
	return nil
}

func deleteRemovedCommitUnitsSafeTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, productID pgtype.UUID,
	keptUnits []normalizedCommitUnit,
) error {
	keptNames := make([]string, 0, len(keptUnits))
	for _, u := range keptUnits {
		keptNames = append(keptNames, u.unitName)
	}
	var blockedUnit string
	err := tx.QueryRow(ctx, `
		SELECT pu.unit_name
		FROM product_units pu
		JOIN customer_prices cp
		  ON cp.product_unit_id = pu.id AND cp.tenant_id = pu.tenant_id
		WHERE pu.tenant_id = $1
		  AND pu.product_id = $2
		  AND NOT (pu.unit_name = ANY($3::text[]))
		LIMIT 1
	`, tenantID, productID, keptNames).Scan(&blockedUnit)
	if err == nil {
		return fmt.Errorf("%w: satuan %s masih digunakan pada harga kontrak pelanggan", ErrUnitHasCustomerPrices, blockedUnit)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("check customer_prices before unit delete: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		DELETE FROM product_units
		WHERE tenant_id = $1
		  AND product_id = $2
		  AND NOT (unit_name = ANY($3::text[]))
	`, tenantID, productID, keptNames); err != nil {
		return fmt.Errorf("delete removed commit product units: %w", err)
	}
	return nil
}

func enrichExistingProductOnCommitTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, actorID pgtype.UUID,
	prod *lockedProductRow,
	it preparedCommitItem,
	invoiceLabel string,
) error {
	locTouched, err := applyExistingProductLocationTx(ctx, tx, tenantID, actorID, prod, it, invoiceLabel)
	if err != nil {
		return err
	}
	unitsTouched, err := applyExistingProductUnitsTx(ctx, tx, tenantID, actorID, prod, it, invoiceLabel)
	if err != nil {
		return err
	}
	if locTouched || unitsTouched {
		if _, err := tx.Exec(ctx, `
			UPDATE products SET updated_at = NOW() WHERE id = $1 AND tenant_id = $2
		`, prod.id, tenantID); err != nil {
			return fmt.Errorf("touch product updated_at on commit: %w", err)
		}
	}
	return nil
}

func applyExistingProductLocationTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, actorID pgtype.UUID,
	prod *lockedProductRow,
	it preparedCommitItem,
	invoiceLabel string,
) (bool, error) {
	locID, rackLoc, hasLocUpdate, err := resolveCommitLocationTx(ctx, tx, tenantID, it.locationID, it.rackLocation)
	if err != nil || !hasLocUpdate {
		return false, err
	}
	return true, updateProductLocationOnCommitTx(ctx, tx, tenantID, actorID, prod, locID, rackLoc, invoiceLabel)
}

func applyExistingProductUnitsTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, actorID pgtype.UUID,
	prod *lockedProductRow,
	it preparedCommitItem,
	invoiceLabel string,
) (bool, error) {
	if len(it.units) == 0 {
		return false, nil
	}
	if it.replaceUnits {
		if err := deleteRemovedCommitUnitsSafeTx(ctx, tx, tenantID, prod.id, it.units); err != nil {
			return false, err
		}
	}
	if err := upsertCommitProductUnitsTx(ctx, tx, tenantID, prod.id, it.units); err != nil {
		return false, err
	}
	if !prod.isAudited && isUnitsReadyForAudit(prod.baseUnit, it.units) {
		if err := markProductAuditedOnCommitTx(ctx, tx, tenantID, actorID, prod, invoiceLabel); err != nil {
			return false, err
		}
	}
	return true, nil
}

func updateProductLocationOnCommitTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, actorID pgtype.UUID,
	prod *lockedProductRow,
	locID pgtype.UUID,
	rackLoc, invoiceLabel string,
) error {
	newLocID := prod.locationID
	if locID.Valid {
		newLocID = locID
	}
	newRack := prod.rackLocation
	if rackLoc != "" {
		newRack = rackLoc
	}
	if _, err := tx.Exec(ctx, `
		UPDATE products
		SET location_id = $3, rack_location = $4, updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`, prod.id, tenantID, newLocID, newRack); err != nil {
		return fmt.Errorf("update product location on commit: %w", err)
	}
	if newRack != prod.rackLocation {
		if err := logProductFieldChangeTx(ctx, tx, tenantID, prod.id, "rack_location", prod.rackLocation, newRack, actorID, invoiceLabel); err != nil {
			return err
		}
	}
	prod.locationID = newLocID
	prod.rackLocation = newRack
	return nil
}

func markProductAuditedOnCommitTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, actorID pgtype.UUID,
	prod *lockedProductRow,
	invoiceLabel string,
) error {
	if _, err := tx.Exec(ctx, `
		UPDATE products
		SET is_audited = true, audited_at = NOW(), audited_by = $3, updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`, prod.id, tenantID, actorID); err != nil {
		return fmt.Errorf("mark product audited on commit: %w", err)
	}
	prod.isAudited = true
	return logProductFieldChangeTx(ctx, tx, tenantID, prod.id, "is_audited", "false", "true", actorID, invoiceLabel)
}

func logProductFieldChangeTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, productID pgtype.UUID,
	fieldName, oldVal, newVal string,
	actorID pgtype.UUID,
	invoiceLabel string,
) error {
	if _, err := tx.Exec(ctx, `
		INSERT INTO product_field_changes (
			tenant_id, product_id, field_name, old_value, new_value, actor_id, source_context
		) VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, tenantID, productID, fieldName, oldVal, newVal, actorID, fmt.Sprintf("purchase_commit:%s", invoiceLabel)); err != nil {
		return fmt.Errorf("log product_field_changes (%s): %w", fieldName, err)
	}
	return nil
}

type commitItemStats struct {
	batchesCreated     int
	aliasesSaved       int
	priceAlertsCreated int
	productsCreated    int
}

func inlineProductDedupKey(it preparedCommitItem) string {
	name := strings.TrimSpace(it.productName)
	if name == "" {
		name = strings.TrimSpace(it.rawItemName)
	}
	return strings.ToLower(name)
}

func shouldAllowInlineCatalogCreate(cur lockedPurchaseCommitRow) bool {
	if cur.accountingRole != AccountingRolePrimary {
		return false
	}
	return strings.ToUpper(strings.TrimSpace(cur.expenseCategory)) != ExpenseOperasional
}

// resolveInlineExistingProductsTx serializes concurrent inline product creations per (tenant, normalized name)
// in sorted key order and links items to an already-existing active product of the exact same name when compatible.
func resolveInlineExistingProductsTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID pgtype.UUID,
	shouldMutateStock bool,
	items []preparedCommitItem,
) error {
	uniqueKeys := make(map[string]struct{})
	sortedKeys := make([]string, 0)
	for _, it := range items {
		if it.productID.Valid {
			continue
		}
		dk := inlineProductDedupKey(it)
		if dk == "" {
			continue
		}
		if _, seen := uniqueKeys[dk]; !seen {
			uniqueKeys[dk] = struct{}{}
			sortedKeys = append(sortedKeys, dk)
		}
	}
	if len(sortedKeys) == 0 {
		return nil
	}
	sort.Strings(sortedKeys)

	tenantKey := tenantID.String()
	for _, dk := range sortedKeys {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), hashtext($2))`, tenantKey, dk); err != nil {
			return fmt.Errorf("advisory lock inline product name: %w", err)
		}
	}

	for i := range items {
		if items[i].productID.Valid {
			continue
		}
		dk := inlineProductDedupKey(items[i])
		if dk == "" {
			continue
		}
		hasInlineConv := !shouldMutateStock || len(items[i].units) > 0 || (items[i].unitConversion != nil && *items[i].unitConversion > 0)
		var matchedID pgtype.UUID
		err := tx.QueryRow(ctx, `
			SELECT p.id
			FROM products p
			WHERE p.tenant_id = $1
			  AND p.is_active = true
			  AND LOWER(BTRIM(p.name)) = $2
			  AND (
			      $4::boolean
			      OR p.base_unit = $3
			      OR EXISTS (
			          SELECT 1
			          FROM product_units pu
			          WHERE pu.tenant_id = p.tenant_id
			            AND pu.product_id = p.id
			            AND pu.unit_name = $3
			      )
			  )
			ORDER BY p.created_at DESC
			LIMIT 1
		`, tenantID, dk, items[i].unitName, hasInlineConv).Scan(&matchedID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			return fmt.Errorf("lookup existing inline product by name: %w", err)
		}
		items[i].productID = matchedID
	}
	return nil
}

func commitSingleItemTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, actorID, purchaseID pgtype.UUID,
	cur lockedPurchaseCommitRow,
	invoiceLabel string,
	shouldMutateStock bool,
	it preparedCommitItem,
	lockedProducts map[string]*lockedProductRow,
	createdByName map[string]*lockedProductRow,
) (commitItemStats, error) {
	var (
		stats          commitItemStats
		batchID        pgtype.UUID
		isNewlyCreated bool
	)
	rawName := it.rawItemName

	if !it.productID.Valid && shouldAllowInlineCatalogCreate(cur) {
		dedupKey := inlineProductDedupKey(it)
		if existing, dup := createdByName[dedupKey]; dedupKey != "" && dup {
			it.productID = existing.id
		} else {
			prod, err := createInlineProductForCommitTx(ctx, tx, tenantID, actorID, it, invoiceLabel)
			if err != nil {
				return stats, err
			}
			it.productID = prod.id
			lockedProducts[prod.id.String()] = prod
			if dedupKey != "" {
				createdByName[dedupKey] = prod
			}
			isNewlyCreated = true
			stats.productsCreated++
		}
	}

	if it.productID.Valid {
		prod := lockedProducts[it.productID.String()]
		if rawName == "" {
			rawName = prod.name
		}
		var err error
		batchID, err = applyCommittedProductEffectsTx(
			ctx, tx, tenantID, actorID, purchaseID, cur, invoiceLabel,
			shouldMutateStock, isNewlyCreated, prod, it, &stats,
		)
		if err != nil {
			return stats, err
		}
	}

	if err := insertCommittedPurchaseItemTx(ctx, tx, tenantID, purchaseID, it, rawName, batchID); err != nil {
		return stats, err
	}
	return stats, nil
}

func applyCommittedProductEffectsTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, actorID, purchaseID pgtype.UUID,
	cur lockedPurchaseCommitRow,
	invoiceLabel string,
	shouldMutateStock, isNewlyCreated bool,
	prod *lockedProductRow,
	it preparedCommitItem,
	stats *commitItemStats,
) (pgtype.UUID, error) {
	if !shouldMutateStock {
		if err := applyCommittedAliasTx(ctx, tx, tenantID, cur.supplierID, actorID, it, stats); err != nil {
			return pgtype.UUID{}, err
		}
		return pgtype.UUID{}, nil
	}
	if !isNewlyCreated {
		if err := enrichExistingProductOnCommitTx(ctx, tx, tenantID, actorID, prod, it, invoiceLabel); err != nil {
			return pgtype.UUID{}, err
		}
	}
	conv, err := resolveOrUpsertCommitUnitConversion(ctx, tx, tenantID, it.productID, it.unitName, it.unitConversion)
	if err != nil {
		return pgtype.UUID{}, err
	}
	unitCostPerBase := computeCommitUnitCostPerBase(it, conv, prod.currentCost)

	batchID, err := applyCommittedStockAndHPPTx(
		ctx, tx, tenantID, actorID, purchaseID, cur, invoiceLabel,
		shouldMutateStock, isNewlyCreated, prod, it, conv, unitCostPerBase, stats,
	)
	if err != nil {
		return pgtype.UUID{}, err
	}
	if err := applyCommittedAliasTx(ctx, tx, tenantID, cur.supplierID, actorID, it, stats); err != nil {
		return pgtype.UUID{}, err
	}
	return batchID, nil
}

func applyCommittedStockAndHPPTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, actorID, purchaseID pgtype.UUID,
	cur lockedPurchaseCommitRow,
	invoiceLabel string,
	shouldMutateStock, isNewlyCreated bool,
	prod *lockedProductRow,
	it preparedCommitItem,
	conv, unitCostPerBase float64,
	stats *commitItemStats,
) (pgtype.UUID, error) {
	var (
		batchID pgtype.UUID
		err     error
	)
	if shouldMutateStock && it.qty > 0 {
		batchID, err = createBatchForCommit(
			ctx, tx, tenantID, actorID, purchaseID, cur.supplierID, prod.locationID,
			cur.purchaseDate, invoiceLabel, it, conv, unitCostPerBase, prod.currentStock,
		)
		if err != nil {
			return pgtype.UUID{}, err
		}
		prod.currentStock = RoundQty3(prod.currentStock + RoundQty3(it.qty*conv))
		stats.batchesCreated++
	}
	if shouldUpdateExistingHPP(isNewlyCreated, shouldMutateStock, it.updateHPP, unitCostPerBase, prod.currentCost) {
		alerted, err := maybeUpdateProductHPPOnCommit(
			ctx, tx, tenantID, actorID, purchaseID, cur.purchaseDate, prod, unitCostPerBase, invoiceLabel,
		)
		if err != nil {
			return pgtype.UUID{}, err
		}
		if alerted {
			stats.priceAlertsCreated++
		}
	}
	return batchID, nil
}

func shouldUpdateExistingHPP(isNewlyCreated, shouldMutateStock, updateHPP bool, unitCostPerBase, currentCost float64) bool {
	return !isNewlyCreated && shouldMutateStock && updateHPP && unitCostPerBase > 0 &&
		math.Abs(unitCostPerBase-currentCost) >= 0.0001
}

func applyCommittedAliasTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, supplierID, actorID pgtype.UUID,
	it preparedCommitItem,
	stats *commitItemStats,
) error {
	if !it.saveAlias || !supplierID.Valid || strings.TrimSpace(it.rawItemName) == "" {
		return nil
	}
	if err := upsertSupplierProductAlias(ctx, tx, tenantID, supplierID, it.productID, actorID, it.rawItemName, it.unitName); err != nil {
		return err
	}
	stats.aliasesSaved++
	return nil
}

func insertCommittedPurchaseItemTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID pgtype.UUID,
	it preparedCommitItem,
	rawName string,
	batchID pgtype.UUID,
) error {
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
		return fmt.Errorf("insert committed purchase item: %w", err)
	}
	return nil
}

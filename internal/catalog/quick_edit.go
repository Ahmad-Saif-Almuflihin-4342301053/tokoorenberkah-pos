package catalog

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db/sqlc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// quickEditSources maps the allowed source_context values of Cek Cepat Barang.
var quickEditSources = map[string]bool{
	"pos_quick_edit":          true,
	"qr_order_quick_edit":     true,
	"gacha_quick_edit":        true,
	"stock_in_quick_edit":     true,
	"product_edit_quick_edit": true,
	"pos_cart_quick_edit":     true,
	"beranda_tidy":            true,
	"barang_quick_edit":       true,
	"nota_quick_edit":         true,
}

type quickEditPlan struct {
	source   string
	hasUnits bool
	baseUnit string
	units    []UnitPayload
}

type quickEditResolved struct {
	baseUnit         string
	stock            float64
	baselineStock    float64
	costPrice        float64
	isBaseConversion bool
	convertedBatches []sqlc.ProductBatch
	unitIdx          int
}

func normalizeQuickEditSource(raw string) string {
	source := strings.TrimSpace(raw)
	if !quickEditSources[source] {
		return "pos_quick_edit"
	}
	return source
}

func validateQuickEditUnits(in QuickEditInput) (string, []UnitPayload, error) {
	baseUnit, cleanUnits, err := validateUnits(in.Units)
	if err != nil {
		return "", nil, err
	}
	hasBase := false
	for _, u := range cleanUnits {
		if math.Abs(u.Conversion-1.0) < 0.0001 {
			hasBase = true
			break
		}
	}
	if !hasBase {
		return "", nil, errors.New("harus ada tepat 1 satuan dasar dengan konversi 1")
	}
	if reqBase := normalizeUnitName(in.BaseUnit); reqBase != "" && reqBase != baseUnit {
		return "", nil, fmt.Errorf("base_unit %s harus cocok dengan satuan berkonversi 1 (%s)", reqBase, baseUnit)
	}
	return baseUnit, cleanUnits, nil
}

func prepareQuickEditPlan(in QuickEditInput, sourceContext string) (quickEditPlan, error) {
	plan := quickEditPlan{source: normalizeQuickEditSource(sourceContext)}
	if in.CostPrice < 0 {
		return quickEditPlan{}, errors.New("HPP/modal tidak boleh negatif")
	}
	if in.Stock < 0 {
		return quickEditPlan{}, errors.New("stok tidak boleh negatif")
	}
	if in.BaseUnitConversionFactor < 0 {
		return quickEditPlan{}, errors.New("faktor konversi satuan dasar harus lebih dari 0")
	}
	if len(in.Units) > 0 {
		baseUnit, cleanUnits, err := validateQuickEditUnits(in)
		if err != nil {
			return quickEditPlan{}, err
		}
		plan.hasUnits = true
		plan.baseUnit = baseUnit
		plan.units = cleanUnits
		return plan, nil
	}
	if in.RetailPrice < 0 {
		return quickEditPlan{}, errors.New("harga jual tidak boleh negatif")
	}
	return plan, nil
}

// QuickEditProduct runs the "Cek Cepat Barang" flow in one atomic transaction:
// supports both legacy single-unit quick edit and full multi-unit + safe
// base_unit conversion, logs field diffs to product_field_changes with actor_id
// and source_context, avoids spurious ADJUSTMENT movements on pure base_unit
// conversions, and marks the product is_audited=true.
func (s *Service) QuickEditProduct(
	ctx context.Context,
	tenantID, actorID, productID pgtype.UUID,
	in QuickEditInput,
	sourceContext string,
) (ProductOwnerView, error) {
	plan, err := prepareQuickEditPlan(in, sourceContext)
	if err != nil {
		return ProductOwnerView{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ProductOwnerView{}, fmt.Errorf("begin quick edit: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	if err := executeQuickEditTx(ctx, q, tenantID, actorID, productID, in, plan); err != nil {
		return ProductOwnerView{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ProductOwnerView{}, fmt.Errorf("commit quick edit: %w", err)
	}
	return s.findOwnerProduct(ctx, tenantID, productID)
}

func executeQuickEditTx(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, actorID, productID pgtype.UUID,
	in QuickEditInput,
	plan quickEditPlan,
) error {
	existing, existingUnits, err := lockProductAndUnitsTx(ctx, q, tenantID, productID)
	if err != nil {
		return err
	}

	resolved, err := resolveQuickEditStateTx(ctx, q, tenantID, productID, existing, existingUnits, in, plan)
	if err != nil {
		return err
	}

	if err := persistQuickEditHeaderTx(ctx, q, tenantID, actorID, productID, existing, in, resolved, plan.source); err != nil {
		return err
	}
	if err := applyQuickEditUnitsTx(ctx, q, tenantID, actorID, productID, existingUnits, in, plan, resolved.unitIdx); err != nil {
		return err
	}
	if err := applyQuickEditStockAndBatchesTx(ctx, q, tenantID, actorID, productID, existing, resolved, plan.source); err != nil {
		return err
	}

	if _, err := q.MarkProductAudited(ctx, sqlc.MarkProductAuditedParams{
		ID:        productID,
		TenantID:  tenantID,
		IsAudited: true,
		AuditedBy: actorID,
	}); err != nil {
		return fmt.Errorf("mark audited: %w", err)
	}
	return nil
}

func lockProductAndUnitsTx(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, productID pgtype.UUID,
) (sqlc.Product, []sqlc.ProductUnit, error) {
	existing, err := q.LockProductByID(ctx, sqlc.LockProductByIDParams{
		ID:       productID,
		TenantID: tenantID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return sqlc.Product{}, nil, ErrProductNotFound
		}
		return sqlc.Product{}, nil, fmt.Errorf("lock product: %w", err)
	}
	units, err := q.ListProductUnitsByProduct(ctx, sqlc.ListProductUnitsByProductParams{
		TenantID:  tenantID,
		ProductID: productID,
	})
	if err != nil {
		return sqlc.Product{}, nil, fmt.Errorf("list product units: %w", err)
	}
	return existing, units, nil
}

func resolveQuickEditConversionFactor(
	oldBase, newBase string,
	explicit float64,
	existingUnits []sqlc.ProductUnit,
	newUnits []UnitPayload,
) (float64, error) {
	k, err := resolveBaseUnitConversionFactor(oldBase, newBase, explicit, existingUnits)
	if err != nil || explicit > 0 || math.Abs(k-1.0) > 0.0001 {
		return k, err
	}
	if strings.EqualFold(strings.TrimSpace(oldBase), strings.TrimSpace(newBase)) {
		return 1, nil
	}
	oldTarget := normalizeUnitName(oldBase)
	for _, u := range newUnits {
		if normalizeUnitName(u.Unit) == oldTarget && u.Conversion > 0 && math.Abs(u.Conversion-1.0) > 0.0001 {
			return 1.0 / u.Conversion, nil
		}
	}
	return 1, nil
}

func resolveConvertedQuickEditStock(inStock, oldStock, convStock float64) float64 {
	roundedIn := roundQty3(inStock)
	if roundedIn == 0 && oldStock > 0 {
		return convStock
	}
	if math.Abs(roundedIn-roundQty3(oldStock)) < 0.0001 {
		return convStock
	}
	return roundedIn
}

func resolveConvertedQuickEditCost(inCost, oldCost, convCost float64) float64 {
	roundedIn := roundCost4(inCost)
	if roundedIn == 0 && oldCost > 0 {
		return convCost
	}
	if math.Abs(roundedIn-roundCost4(oldCost)) < 0.0001 {
		return convCost
	}
	return roundedIn
}

func resolveQuickEditStateTx(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, productID pgtype.UUID,
	existing sqlc.Product,
	existingUnits []sqlc.ProductUnit,
	in QuickEditInput,
	plan quickEditPlan,
) (quickEditResolved, error) {
	out := quickEditResolved{
		baseUnit:      existing.BaseUnit,
		stock:         roundQty3(in.Stock),
		baselineStock: db.FloatFromNumeric(existing.CurrentStock),
		costPrice:     roundCost4(in.CostPrice),
		unitIdx:       -1,
	}
	if !plan.hasUnits {
		if reqBase := normalizeUnitName(in.BaseUnit); reqBase != "" && reqBase != normalizeUnitName(existing.BaseUnit) {
			return quickEditResolved{}, errors.New("perubahan base_unit memerlukan daftar satuan (units)")
		}
		unitIdx, err := resolveQuickEditUnit(existingUnits, in.UnitName)
		if err != nil {
			return quickEditResolved{}, err
		}
		out.unitIdx = unitIdx
		return out, nil
	}

	out.baseUnit = plan.baseUnit
	convFactor, err := resolveQuickEditConversionFactor(existing.BaseUnit, out.baseUnit, in.BaseUnitConversionFactor, existingUnits, plan.units)
	if err != nil {
		return quickEditResolved{}, err
	}
	if math.Abs(convFactor-1.0) <= 0.0001 {
		return out, nil
	}

	convertedBatches, convStock, convCost, err := convertProductBaseUnitTx(ctx, q, tenantID, productID, existing, convFactor)
	if err != nil {
		return quickEditResolved{}, err
	}
	out.isBaseConversion = true
	out.convertedBatches = convertedBatches
	out.baselineStock = convStock
	out.stock = resolveConvertedQuickEditStock(in.Stock, db.FloatFromNumeric(existing.CurrentStock), convStock)
	out.costPrice = resolveConvertedQuickEditCost(in.CostPrice, db.FloatFromNumeric(existing.CostPrice), convCost)
	return out, nil
}

func persistQuickEditHeaderTx(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, actorID, productID pgtype.UUID,
	existing sqlc.Product,
	in QuickEditInput,
	resolved quickEditResolved,
	source string,
) error {
	newName := existing.Name
	if trimmed := strings.TrimSpace(in.Name); trimmed != "" {
		newName = trimmed
	}
	newRack := existing.RackLocation
	if trimmed := strings.TrimSpace(in.Rack); trimmed != "" {
		newRack = trimmed
	}
	newIsActive := existing.IsActive
	if in.IsActive != nil {
		newIsActive = *in.IsActive
	}

	if _, err := q.UpdateProduct(ctx, sqlc.UpdateProductParams{
		ID:           productID,
		TenantID:     tenantID,
		Alias:        existing.Alias,
		Name:         newName,
		RackLocation: newRack,
		BaseUnit:     resolved.baseUnit,
		CostPrice:    db.NumericFromFloat(resolved.costPrice, 4),
		CurrentStock: db.NumericFromFloat(resolved.stock, 3),
		MinStock:     existing.MinStock,
		TrackExpiry:  existing.TrackExpiry,
		PhotoKey:     existing.PhotoKey,
		IsActive:     newIsActive,
	}); err != nil {
		return fmt.Errorf("update product quick edit: %w", err)
	}

	logProductFieldChange(ctx, q, tenantID, productID, actorID, "cost_price",
		formatNum(existing.CostPrice, 4), formatNum(db.NumericFromFloat(resolved.costPrice, 4), 4), source)
	logProductFieldChange(ctx, q, tenantID, productID, actorID, "current_stock",
		formatNum(existing.CurrentStock, 3), formatNum(db.NumericFromFloat(resolved.stock, 3), 3), source)
	logProductFieldChange(ctx, q, tenantID, productID, actorID, "base_unit",
		existing.BaseUnit, resolved.baseUnit, source)
	logProductFieldChange(ctx, q, tenantID, productID, actorID, "name",
		existing.Name, newName, source)
	logProductFieldChange(ctx, q, tenantID, productID, actorID, "rack_location",
		existing.RackLocation, newRack, source)
	logProductFieldChange(ctx, q, tenantID, productID, actorID, "is_active",
		strconv.FormatBool(existing.IsActive), strconv.FormatBool(newIsActive), source)
	return nil
}

func applyQuickEditUnitsTx(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, actorID, productID pgtype.UUID,
	existingUnits []sqlc.ProductUnit,
	in QuickEditInput,
	plan quickEditPlan,
	unitIdx int,
) error {
	if !plan.hasUnits {
		return applyQuickEditRetailPrice(ctx, q, tenantID, actorID, productID, existingUnits, unitIdx, in.RetailPrice, plan.source)
	}
	if err := syncUnits(ctx, q, tenantID, productID, plan.units); err != nil {
		if isUniqueErr(err) {
			return ErrDuplicateSKU
		}
		return err
	}
	logQuickEditUnitChanges(ctx, q, tenantID, productID, actorID, existingUnits, plan.units, plan.source)
	return nil
}

func formatOptInt8(v pgtype.Int8) string {
	if !v.Valid {
		return ""
	}
	return strconv.FormatInt(v.Int64, 10)
}

func formatOptInt64Ptr(v *int64) string {
	if v == nil || *v < 0 {
		return ""
	}
	return strconv.FormatInt(*v, 10)
}

func formatOptNumeric3(v pgtype.Numeric) string {
	if !v.Valid {
		return ""
	}
	return formatNum(v, 3)
}

func formatOptFloat3Ptr(v *float64) string {
	if v == nil || *v <= 0 {
		return ""
	}
	return formatNum(db.NumericFromFloat(*v, 3), 3)
}

func logQuickEditUnitChanges(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, productID, actorID pgtype.UUID,
	existingUnits []sqlc.ProductUnit,
	newUnits []UnitPayload,
	source string,
) {
	byName := make(map[string]sqlc.ProductUnit, len(existingUnits))
	for _, eu := range existingUnits {
		byName[normalizeUnitName(eu.UnitName)] = eu
	}
	seen := make(map[string]bool, len(newUnits))
	for _, u := range newUnits {
		name := normalizeUnitName(u.Unit)
		seen[name] = true
		eu, existed := byName[name]
		oldRetail, oldConv, oldWSPrice, oldWSMin := "", "", "", ""
		if existed {
			oldRetail = strconv.FormatInt(eu.RetailPrice, 10)
			oldConv = formatNum(eu.ConversionQty, 3)
			oldWSPrice = formatOptInt8(eu.WholesalePrice)
			oldWSMin = formatOptNumeric3(eu.WholesaleMinQty)
		}
		logProductFieldChange(ctx, q, tenantID, productID, actorID, "unit_conversion:"+name,
			oldConv, formatNum(db.NumericFromFloat(u.Conversion, 3), 3), source)
		logProductFieldChange(ctx, q, tenantID, productID, actorID, "retail_price:"+name,
			oldRetail, strconv.FormatInt(u.RetailPrice, 10), source)
		logProductFieldChange(ctx, q, tenantID, productID, actorID, "wholesale_price:"+name,
			oldWSPrice, formatOptInt64Ptr(u.WholesalePrice), source)
		logProductFieldChange(ctx, q, tenantID, productID, actorID, "wholesale_min_qty:"+name,
			oldWSMin, formatOptFloat3Ptr(u.WholesaleMinQty), source)
	}
	for _, eu := range existingUnits {
		name := normalizeUnitName(eu.UnitName)
		if !seen[name] {
			logProductFieldChange(ctx, q, tenantID, productID, actorID, "unit_removed:"+name,
				formatNum(eu.ConversionQty, 3), "", source)
		}
	}
}

func applyQuickEditStockAndBatchesTx(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, actorID, productID pgtype.UUID,
	existing sqlc.Product,
	resolved quickEditResolved,
	source string,
) error {
	stockDelta := roundQty3(resolved.stock - resolved.baselineStock)
	hasStockDelta := math.Abs(stockDelta) > 0.0001
	if hasStockDelta {
		if _, err := q.InsertStockMovement(ctx, sqlc.InsertStockMovementParams{
			TenantID:     tenantID,
			ProductID:    productID,
			MovementType: "ADJUSTMENT",
			QtyDelta:     db.NumericFromFloat(stockDelta, 3),
			UnitCost:     db.NumericFromFloat(resolved.costPrice, 4),
			Reason:       "Cek Cepat Barang (" + source + ")",
			CreatedBy:    actorID,
		}); err != nil {
			return fmt.Errorf("insert stock movement: %w", err)
		}
	}

	batchRows := resolved.convertedBatches
	if !resolved.isBaseConversion {
		var err error
		batchRows, err = q.ListProductBatchesByProduct(ctx, sqlc.ListProductBatchesByProductParams{
			TenantID:  tenantID,
			ProductID: productID,
		})
		if err != nil {
			return fmt.Errorf("list batches: %w", err)
		}
	}
	if (existing.TrackExpiry || len(batchRows) > 0) && (!resolved.isBaseConversion || hasStockDelta) {
		if err := reconcileBatchesToStock(ctx, q, tenantID, productID, batchRows, resolved.stock, resolved.costPrice); err != nil {
			return err
		}
	}
	return nil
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

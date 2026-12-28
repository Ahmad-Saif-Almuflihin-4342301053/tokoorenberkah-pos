package purchases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const reopenQtyTolerance = 0.0001

var (
	ErrPurchaseNotCompleted     = errors.New("hanya nota berstatus COMPLETED yang dapat dibuka ulang")
	ErrPurchaseBatchAlreadyUsed = errors.New("batch stok dari nota ini sudah terpakai atau berkurang")
)

// UsedBatchDetail describes a batch that prevents reopening a completed purchase.
type UsedBatchDetail struct {
	BatchID     string  `json:"batch_id"`
	BatchCode   string  `json:"batch_code"`
	ProductID   string  `json:"product_id"`
	ProductName string  `json:"product_name"`
	Reason      string  `json:"reason"`
	InitialQty  float64 `json:"initial_qty"`
	Remaining   float64 `json:"remaining_qty"`
}

// BatchAlreadyUsedError wraps ErrPurchaseBatchAlreadyUsed with item/batch details.
type BatchAlreadyUsedError struct {
	Details []UsedBatchDetail
}

func (e *BatchAlreadyUsedError) Error() string {
	if len(e.Details) == 0 {
		return ErrPurchaseBatchAlreadyUsed.Error()
	}
	parts := make([]string, 0, len(e.Details))
	for _, d := range e.Details {
		label := d.ProductName
		if label == "" {
			label = d.BatchCode
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", label, d.Reason))
	}
	return fmt.Sprintf("%s: %s", ErrPurchaseBatchAlreadyUsed.Error(), strings.Join(parts, "; "))
}

func (e *BatchAlreadyUsedError) Unwrap() error {
	return ErrPurchaseBatchAlreadyUsed
}

// ReopenPurchaseInput is the payload for POST /api/v1/purchases/{id}/reopen.
type ReopenPurchaseInput struct {
	Reason string `json:"reason"`
}

// ReopenPurchaseResult is returned by POST /api/v1/purchases/{id}/reopen.
type ReopenPurchaseResult struct {
	Purchase          PurchaseDTO `json:"purchase"`
	RolledBackBatches int         `json:"rolled_back_batches"`
	RolledBackQty     float64     `json:"rolled_back_qty"`
}

type lockedPurchaseReopenRow struct {
	supplierID       pgtype.UUID
	status           string
	notes            string
	extraMetadataRaw []byte
}

type linkedBatchRow struct {
	id           pgtype.UUID
	productID    pgtype.UUID
	productName  string
	batchCode    string
	initialQty   float64
	remainingQty float64
	unitCost     float64
	locationID   pgtype.UUID
}

// ReopenPurchase atomically reverts a COMPLETED purchase back to draft status,
// rolling back unused stock batches or rejecting with 409 if any batch was used.
func (s *Service) ReopenPurchase(
	ctx context.Context,
	tenantID, purchaseID, actorID pgtype.UUID,
	in ReopenPurchaseInput,
) (ReopenPurchaseResult, error) {
	reason := strings.TrimSpace(in.Reason)
	if utf8.RuneCountInString(reason) < 3 {
		return ReopenPurchaseResult{}, fmt.Errorf("%w: alasan pembukaan ulang minimal 3 karakter", ErrInvalidInput)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ReopenPurchaseResult{}, fmt.Errorf("begin reopen purchase: %w", err)
	}
	defer tx.Rollback(ctx)

	res, err := s.reopenPurchaseTx(ctx, tx, tenantID, purchaseID, actorID, reason)
	if err != nil {
		return ReopenPurchaseResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ReopenPurchaseResult{}, fmt.Errorf("commit reopen purchase: %w", err)
	}
	return res, nil
}

func (s *Service) reopenPurchaseTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID, actorID pgtype.UUID,
	reason string,
) (ReopenPurchaseResult, error) {
	cur, err := lockPurchaseForReopen(ctx, tx, tenantID, purchaseID)
	if err != nil {
		return ReopenPurchaseResult{}, err
	}
	if cur.status != StatusCompleted {
		return ReopenPurchaseResult{}, ErrPurchaseNotCompleted
	}

	rolledBatches, rolledQty, err := rollbackLinkedBatchesIfAnyTx(ctx, tx, tenantID, purchaseID, actorID, reason)
	if err != nil {
		return ReopenPurchaseResult{}, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE purchase_items
		SET batch_id = NULL
		WHERE purchase_id = $1 AND tenant_id = $2 AND batch_id IS NOT NULL
	`, purchaseID, tenantID); err != nil {
		return ReopenPurchaseResult{}, fmt.Errorf("unlink purchase_items batches: %w", err)
	}

	if err := finalizeReopenPurchaseRowTx(ctx, tx, tenantID, purchaseID, actorID, reason, cur, rolledBatches); err != nil {
		return ReopenPurchaseResult{}, err
	}

	dto, err := s.getPurchaseTx(ctx, tx, tenantID, purchaseID)
	if err != nil {
		return ReopenPurchaseResult{}, err
	}
	return ReopenPurchaseResult{
		Purchase:          dto,
		RolledBackBatches: rolledBatches,
		RolledBackQty:     rolledQty,
	}, nil
}

func rollbackLinkedBatchesIfAnyTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID, actorID pgtype.UUID,
	reason string,
) (int, float64, error) {
	batches, err := lockLinkedBatchesForReopen(ctx, tx, tenantID, purchaseID)
	if err != nil || len(batches) == 0 {
		return 0, 0, err
	}
	if err := validateBatchesUnusedForReopen(ctx, tx, tenantID, purchaseID, batches); err != nil {
		return 0, 0, err
	}
	rolledQty, err := rollbackPurchaseBatchesTx(ctx, tx, tenantID, purchaseID, actorID, reason, batches)
	if err != nil {
		return 0, 0, err
	}
	return len(batches), rolledQty, nil
}

func lockPurchaseForReopen(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID pgtype.UUID,
) (lockedPurchaseReopenRow, error) {
	var cur lockedPurchaseReopenRow
	err := tx.QueryRow(ctx, `
		SELECT supplier_id, status, notes, extra_metadata
		FROM purchases
		WHERE id = $1 AND tenant_id = $2
		FOR UPDATE
	`, purchaseID, tenantID).Scan(
		&cur.supplierID,
		&cur.status,
		&cur.notes,
		&cur.extraMetadataRaw,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return lockedPurchaseReopenRow{}, ErrPurchaseNotFound
		}
		return lockedPurchaseReopenRow{}, fmt.Errorf("lock purchase for reopen: %w", err)
	}
	return cur, nil
}

func lockLinkedBatchesForReopen(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID pgtype.UUID,
) ([]linkedBatchRow, error) {
	rows, err := tx.Query(ctx, `
		SELECT
			b.id, b.product_id, COALESCE(p.name, ''), b.batch_code,
			b.initial_qty, b.remaining_qty, b.unit_cost, b.location_id
		FROM product_batches b
		LEFT JOIN products p ON p.id = b.product_id AND p.tenant_id = b.tenant_id
		WHERE b.tenant_id = $1
		  AND (
			b.purchase_id = $2
			OR b.id IN (
				SELECT pi.batch_id
				FROM purchase_items pi
				WHERE pi.tenant_id = $1 AND pi.purchase_id = $2 AND pi.batch_id IS NOT NULL
			)
		  )
		ORDER BY b.id ASC
		FOR UPDATE OF b
	`, tenantID, purchaseID)
	if err != nil {
		return nil, fmt.Errorf("lock linked batches for reopen: %w", err)
	}
	defer rows.Close()

	seen := make(map[string]struct{})
	var out []linkedBatchRow
	for rows.Next() {
		var (
			r                   linkedBatchRow
			initNum, remNum     pgtype.Numeric
			unitCostNum         pgtype.Numeric
		)
		if err := rows.Scan(
			&r.id, &r.productID, &r.productName, &r.batchCode,
			&initNum, &remNum, &unitCostNum, &r.locationID,
		); err != nil {
			return nil, fmt.Errorf("scan linked batch: %w", err)
		}
		key := r.id.String()
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		r.initialQty = db.FloatFromNumeric(initNum)
		r.remainingQty = db.FloatFromNumeric(remNum)
		r.unitCost = db.FloatFromNumeric(unitCostNum)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate linked batches: %w", err)
	}
	return out, nil
}

func validateBatchesUnusedForReopen(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID pgtype.UUID,
	batches []linkedBatchRow,
) error {
	var used []UsedBatchDetail
	for _, b := range batches {
		reason, err := checkSingleBatchUsageTx(ctx, tx, tenantID, purchaseID, b)
		if err != nil {
			return err
		}
		if reason != "" {
			used = append(used, UsedBatchDetail{
				BatchID:     b.id.String(),
				BatchCode:   b.batchCode,
				ProductID:   b.productID.String(),
				ProductName: b.productName,
				Reason:      reason,
				InitialQty:  b.initialQty,
				Remaining:   b.remainingQty,
			})
		}
	}
	if len(used) > 0 {
		return &BatchAlreadyUsedError{Details: used}
	}
	return nil
}

func checkSingleBatchUsageTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID pgtype.UUID,
	b linkedBatchRow,
) (string, error) {
	if math.Abs(b.remainingQty-b.initialQty) > reopenQtyTolerance {
		return fmt.Sprintf("sisa batch %.3f berbeda dari awal %.3f", b.remainingQty, b.initialQty), nil
	}

	var count int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM order_item_batches
		WHERE tenant_id = $1 AND batch_id = $2
	`, tenantID, b.id).Scan(&count); err != nil {
		return "", fmt.Errorf("check order_item_batches usage: %w", err)
	}
	if count > 0 {
		return "sudah terjual di transaksi POS", nil
	}

	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM opname_items
		WHERE tenant_id = $1 AND batch_id = $2
	`, tenant_idArg(tenantID), b.id).Scan(&count); err != nil {
		return "", fmt.Errorf("check opname_items usage: %w", err)
	}
	if count > 0 {
		return "sudah tercatat di stok opname", nil
	}

	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM stock_movements
		WHERE tenant_id = $1 AND batch_id = $2
		  AND (movement_type <> 'STOCK_IN' OR reference_id IS DISTINCT FROM $3)
	`, tenantID, b.id, purchaseID).Scan(&count); err != nil {
		return "", fmt.Errorf("check stock_movements usage: %w", err)
	}
	if count > 0 {
		return "sudah ada mutasi stok lain/write-off", nil
	}
	return "", nil
}

func tenant_idArg(id pgtype.UUID) pgtype.UUID { return id }

func rollbackPurchaseBatchesTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID, actorID pgtype.UUID,
	reason string,
	batches []linkedBatchRow,
) (float64, error) {
	rollbackByProd, prodIDs := groupRollbackQtyByProduct(batches)
	prodStocks, err := lockProductsForReopen(ctx, tx, tenantID, prodIDs)
	if err != nil {
		return 0, err
	}
	if err := validateProductStocksForRollback(batches, rollbackByProd, prodStocks); err != nil {
		return 0, err
	}

	var totalRolled float64
	for _, b := range batches {
		qty := RoundQty3(b.remainingQty)
		totalRolled = RoundQty3(totalRolled + qty)
		if err := rollbackSingleBatchTx(ctx, tx, tenantID, purchaseID, actorID, reason, b, qty); err != nil {
			return 0, err
		}
	}

	for _, pid := range prodIDs {
		key := pid.String()
		newStock := RoundQty3(prodStocks[key] - rollbackByProd[key])
		if err := updateProductAfterBatchRollbackTx(ctx, tx, tenantID, pid, newStock); err != nil {
			return 0, err
		}
	}
	return totalRolled, nil
}

func groupRollbackQtyByProduct(batches []linkedBatchRow) (map[string]float64, []pgtype.UUID) {
	byProd := make(map[string]float64)
	idMap := make(map[string]pgtype.UUID)
	for _, b := range batches {
		k := b.productID.String()
		byProd[k] = RoundQty3(byProd[k] + b.remainingQty)
		idMap[k] = b.productID
	}
	keys := make([]string, 0, len(idMap))
	for k := range idMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	ids := make([]pgtype.UUID, 0, len(keys))
	for _, k := range keys {
		ids = append(ids, idMap[k])
	}
	return byProd, ids
}

func lockProductsForReopen(
	ctx context.Context,
	tx pgx.Tx,
	tenantID pgtype.UUID,
	prodIDs []pgtype.UUID,
) (map[string]float64, error) {
	stocks := make(map[string]float64, len(prodIDs))
	for _, pid := range prodIDs {
		var stockNum pgtype.Numeric
		if err := tx.QueryRow(ctx, `
			SELECT current_stock
			FROM products
			WHERE id = $1 AND tenant_id = $2
			FOR UPDATE
		`, pid, tenantID).Scan(&stockNum); err != nil {
			return nil, fmt.Errorf("lock product %s for reopen: %w", pid.String(), err)
		}
		stocks[pid.String()] = db.FloatFromNumeric(stockNum)
	}
	return stocks, nil
}

func validateProductStocksForRollback(
	batches []linkedBatchRow,
	rollbackByProd map[string]float64,
	prodStocks map[string]float64,
) error {
	var used []UsedBatchDetail
	seenProd := make(map[string]struct{})
	for _, b := range batches {
		k := b.productID.String()
		if _, done := seenProd[k]; done {
			continue
		}
		if prodStocks[k]+reopenQtyTolerance < rollbackByProd[k] {
			seenProd[k] = struct{}{}
			used = append(used, UsedBatchDetail{
				BatchID:     b.id.String(),
				BatchCode:   b.batchCode,
				ProductID:   k,
				ProductName: b.productName,
				Reason:      fmt.Sprintf("stok produk %.3f lebih kecil dari qty rollback %.3f", prodStocks[k], rollbackByProd[k]),
				InitialQty:  rollbackByProd[k],
				Remaining:   prodStocks[k],
			})
		}
	}
	if len(used) > 0 {
		return &BatchAlreadyUsedError{Details: used}
	}
	return nil
}

func rollbackSingleBatchTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID, actorID pgtype.UUID,
	reason string,
	b linkedBatchRow,
	qty float64,
) error {
	if _, err := tx.Exec(ctx, `
		UPDATE product_batches
		SET remaining_qty = 0,
		    purchase_id = NULL
		WHERE id = $1 AND tenant_id = $2
	`, b.id, tenantID); err != nil {
		return fmt.Errorf("rollback product_batch %s: %w", b.id.String(), err)
	}

	if qty <= 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO stock_movements (
			tenant_id, product_id, batch_id, movement_type,
			qty_delta, unit_cost, loss_amount, reference_id,
			reason, created_by, location_id
		) VALUES ($1, $2, $3, 'ADJUSTMENT', $4, $5, 0, $6, $7, $8, $9)
	`,
		tenantID,
		b.productID,
		b.id,
		-qty,
		b.unitCost,
		purchaseID,
		"Reopen nota: "+reason,
		actorID,
		b.locationID,
	); err != nil {
		return fmt.Errorf("insert reopen compensating stock_movement: %w", err)
	}
	return nil
}

func updateProductAfterBatchRollbackTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, productID pgtype.UUID,
	newStock float64,
) error {
	if newStock < 0 && math.Abs(newStock) <= reopenQtyTolerance {
		newStock = 0
	}
	var latestCost pgtype.Numeric
	err := tx.QueryRow(ctx, `
		SELECT unit_cost
		FROM product_batches
		WHERE tenant_id = $1 AND product_id = $2 AND remaining_qty > 0
		ORDER BY received_at DESC, id DESC
		LIMIT 1
	`, tenantID, productID).Scan(&latestCost)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("query latest active batch cost: %w", err)
	}

	if err == nil && latestCost.Valid {
		if _, uerr := tx.Exec(ctx, `
			UPDATE products
			SET current_stock = $3,
			    cost_price = $4,
			    updated_at = NOW()
			WHERE id = $1 AND tenant_id = $2
		`, productID, tenantID, newStock, db.FloatFromNumeric(latestCost)); uerr != nil {
			return fmt.Errorf("update product stock & cost on reopen: %w", uerr)
		}
		return nil
	}

	if _, uerr := tx.Exec(ctx, `
		UPDATE products
		SET current_stock = $3,
		    updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`, productID, tenantID, newStock); uerr != nil {
		return fmt.Errorf("update product stock on reopen: %w", uerr)
	}
	return nil
}

func finalizeReopenPurchaseRowTx(
	ctx context.Context,
	tx pgx.Tx,
	tenantID, purchaseID, actorID pgtype.UUID,
	reason string,
	cur lockedPurchaseReopenRow,
	rolledBackBatches int,
) error {
	meta := decodeMetadataMap(cur.extraMetadataRaw)
	delete(meta, "commit_idempotency_key")

	nowStr := time.Now().UTC().Format(time.RFC3339)
	entry := map[string]any{
		"reopened_at":         nowStr,
		"reopened_by":         actorID.String(),
		"reason":              reason,
		"rolled_back_batches": rolledBackBatches,
	}
	meta["reopen_history"] = appendReopenHistory(meta["reopen_history"], entry)

	metaJSON, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("marshal reopen extra_metadata: %w", err)
	}

	nextStatus := StatusNeedsSupplier
	if cur.supplierID.Valid {
		nextStatus = StatusDraft
	}
	auditLine := fmt.Sprintf("[Reopen %s] %s", nowStr, reason)
	nextNotes := auditLine
	if trimmed := strings.TrimSpace(cur.notes); trimmed != "" {
		nextNotes = trimmed + "\n" + auditLine
	}

	if _, err := tx.Exec(ctx, `
		UPDATE purchases
		SET status = $3,
		    committed_at = NULL,
		    applied_extraction_id = NULL,
		    notes = $4,
		    extra_metadata = $5,
		    updated_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`, purchaseID, tenantID, nextStatus, nextNotes, metaJSON); err != nil {
		return fmt.Errorf("update purchase row on reopen: %w", err)
	}
	return nil
}

func appendReopenHistory(raw any, entry map[string]any) []any {
	if existing, ok := raw.([]any); ok {
		return append(existing, entry)
	}
	return []any{entry}
}

func applyCommitTaxMetadata(meta map[string]any, taxMode *string, ppnAmount *int64) error {
	if meta == nil {
		return nil
	}
	if taxMode != nil {
		norm := strings.ToUpper(strings.TrimSpace(*taxMode))
		if norm != "NONE" && norm != "INCLUDED" && norm != "EXCLUDED" {
			return fmt.Errorf("%w: tax_mode harus NONE, INCLUDED, atau EXCLUDED", ErrInvalidInput)
		}
		meta["tax_mode"] = norm
	}
	if ppnAmount != nil {
		if *ppnAmount < 0 {
			return fmt.Errorf("%w: ppn_amount tidak boleh negatif", ErrInvalidInput)
		}
		meta["ppn_amount"] = *ppnAmount
	}
	return nil
}

// DeleteDraftPurchase permanently deletes a non-committed (DRAFT / NEEDS_SUPPLIER) purchase
// and its cascaded items, photos, and extractions under SELECT ... FOR UPDATE.
// Completed purchases are rejected with ErrPurchaseAlreadyCommitted (must be reopened first).
func (s *Service) DeleteDraftPurchase(ctx context.Context, tenantID, purchaseID pgtype.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete draft purchase: %w", err)
	}
	defer tx.Rollback(ctx)

	var (
		status      string
		committedAt pgtype.Timestamptz
	)
	err = tx.QueryRow(ctx, `
		SELECT status, committed_at
		FROM purchases
		WHERE id = $1 AND tenant_id = $2
		FOR UPDATE
	`, purchaseID, tenantID).Scan(&status, &committedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPurchaseNotFound
		}
		return fmt.Errorf("lock purchase for delete: %w", err)
	}
	if status == StatusCompleted || committedAt.Valid {
		return fmt.Errorf("%w: gunakan Buka Ulang terlebih dahulu sebelum menghapus nota", ErrPurchaseAlreadyCommitted)
	}

	var activeBatches int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM product_batches
		WHERE tenant_id = $1 AND purchase_id = $2 AND remaining_qty > 0
	`, tenantID, purchaseID).Scan(&activeBatches); err != nil {
		return fmt.Errorf("check active batches before delete: %w", err)
	}
	if activeBatches > 0 {
		return fmt.Errorf("%w: nota masih memiliki batch stok aktif", ErrPurchaseAlreadyCommitted)
	}

	if _, err := tx.Exec(ctx, `
		DELETE FROM purchases
		WHERE id = $1 AND tenant_id = $2
	`, purchaseID, tenantID); err != nil {
		return fmt.Errorf("delete draft purchase: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete draft purchase: %w", err)
	}
	return nil
}

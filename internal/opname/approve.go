package opname

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db/sqlc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// ApproveSession applies every counted difference atomically: products.current_stock,
// product_batches.remaining_qty, stock_movements (ADJUSTMENT), session status, and
// storage_locations.last_opname_at are all committed in one transaction.
func (s *Service) ApproveSession(
	ctx context.Context,
	tenantID, actorID pgtype.UUID,
	role string,
	sessionID pgtype.UUID,
	in ApproveInput,
) (ApproveResult, error) {
	if !auth.HasPermission(role, auth.PermApproveOpname) {
		return ApproveResult{}, ErrForbidden
	}
	adjusted, locationID, err := s.approveInTx(ctx, tenantID, actorID, sessionID, strings.TrimSpace(in.Note))
	if err != nil {
		return ApproveResult{}, err
	}
	return s.buildApproveResult(ctx, tenantID, actorID, role, sessionID, locationID, adjusted)
}

func (s *Service) approveInTx(
	ctx context.Context,
	tenantID, actorID, sessionID pgtype.UUID,
	note string,
) (int, pgtype.UUID, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, pgtype.UUID{}, fmt.Errorf("begin approve session: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	sess, err := s.lockSession(ctx, q, tenantID, sessionID)
	if err != nil {
		return 0, pgtype.UUID{}, err
	}
	if sess.Status != StatusWaitingReview {
		return 0, pgtype.UUID{}, ErrInvalidState
	}
	if err := lockLocationForApprove(ctx, q, tenantID, sess.LocationID); err != nil {
		return 0, pgtype.UUID{}, err
	}
	items, err := q.ListOpnameItemsForUpdate(ctx, sqlc.ListOpnameItemsForUpdateParams{
		TenantID:  tenantID,
		SessionID: sessionID,
	})
	if err != nil {
		return 0, pgtype.UUID{}, fmt.Errorf("list opname items: %w", err)
	}
	adjusted, err := applyOpnameItems(ctx, q, tenantID, actorID, sess, items)
	if err != nil {
		return 0, pgtype.UUID{}, err
	}
	if _, err := q.ApproveOpnameSession(ctx, sqlc.ApproveOpnameSessionParams{
		ID:         sessionID,
		TenantID:   tenantID,
		ReviewedBy: actorID,
		ReviewNote: note,
	}); err != nil {
		return 0, pgtype.UUID{}, fmt.Errorf("approve opname session: %w", err)
	}
	if err := q.TouchStorageLocationOpname(ctx, sqlc.TouchStorageLocationOpnameParams{
		ID:       sess.LocationID,
		TenantID: tenantID,
	}); err != nil {
		return 0, pgtype.UUID{}, fmt.Errorf("touch location opname: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, pgtype.UUID{}, fmt.Errorf("commit approve session: %w", err)
	}
	return adjusted, sess.LocationID, nil
}

func lockLocationForApprove(ctx context.Context, q *sqlc.Queries, tenantID, locationID pgtype.UUID) error {
	if _, err := q.LockStorageLocationByID(ctx, sqlc.LockStorageLocationByIDParams{
		ID:       locationID,
		TenantID: tenantID,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLocationNotFound
		}
		return fmt.Errorf("lock storage location: %w", err)
	}
	return nil
}

func (s *Service) buildApproveResult(
	ctx context.Context,
	tenantID, actorID pgtype.UUID,
	role string,
	sessionID, locationID pgtype.UUID,
	adjusted int,
) (ApproveResult, error) {
	detail, err := s.GetSession(ctx, tenantID, actorID, role, sessionID)
	if err != nil {
		return ApproveResult{}, err
	}
	loc, err := s.queries.GetStorageLocationByID(ctx, sqlc.GetStorageLocationByIDParams{
		ID:       locationID,
		TenantID: tenantID,
	})
	if err != nil {
		return ApproveResult{}, fmt.Errorf("get location after approve: %w", err)
	}
	return ApproveResult{
		Session:       detail,
		AdjustedItems: adjusted,
		LastOpnameAt:  timeStr(loc.LastOpnameAt),
	}, nil
}

func applyOpnameItems(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, actorID pgtype.UUID,
	sess sqlc.OpnameSession,
	items []sqlc.OpnameItem,
) (int, error) {
	adjusted := 0
	for _, it := range items {
		delta, skip, err := itemDelta(it)
		if err != nil {
			return adjusted, err
		}
		if skip {
			continue
		}
		if err := applyItemAdjustment(ctx, q, tenantID, actorID, sess, it, delta); err != nil {
			return adjusted, err
		}
		adjusted++
	}
	return adjusted, nil
}

func itemDelta(it sqlc.OpnameItem) (float64, bool, error) {
	if !it.CountedQty.Valid {
		return 0, false, ErrIncompleteCount
	}
	system := roundQty3(db.FloatFromNumeric(it.SystemQty))
	counted := roundQty3(db.FloatFromNumeric(it.CountedQty))
	delta := roundQty3(counted - system)
	if delta == 0 {
		return 0, true, nil
	}
	return delta, false, nil
}

func applyItemAdjustment(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, actorID pgtype.UUID,
	sess sqlc.OpnameSession,
	it sqlc.OpnameItem,
	delta float64,
) error {
	prod, err := adjustProductStock(ctx, q, tenantID, it.ProductID, delta)
	if err != nil {
		return err
	}
	batchID, batchCost, foundBatch, err := adjustBatchIfPresent(ctx, q, tenantID, it, delta)
	if err != nil {
		return err
	}
	unitCost := db.FloatFromNumeric(prod.CostPrice)
	if foundBatch {
		unitCost = batchCost
	}
	if _, err := q.InsertOpnameStockMovement(ctx, sqlc.InsertOpnameStockMovementParams{
		TenantID:    tenantID,
		ProductID:   it.ProductID,
		BatchID:     batchID,
		LocationID:  sess.LocationID,
		QtyDelta:    db.NumericFromFloat(delta, 3),
		UnitCost:    db.NumericFromFloat(unitCost, 4),
		ReferenceID: sess.ID,
		Reason:      movementReason(it.Reason),
		CreatedBy:   actorID,
	}); err != nil {
		return fmt.Errorf("insert opname stock movement: %w", err)
	}
	return nil
}

func adjustProductStock(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, productID pgtype.UUID,
	delta float64,
) (sqlc.Product, error) {
	prod, err := q.LockProductByID(ctx, sqlc.LockProductByIDParams{ID: productID, TenantID: tenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return sqlc.Product{}, ErrProductNotFound
		}
		return sqlc.Product{}, fmt.Errorf("lock product: %w", err)
	}
	newStock := roundQty3(db.FloatFromNumeric(prod.CurrentStock) + delta)
	if newStock < 0 {
		return sqlc.Product{}, fmt.Errorf("%w: stok %s menjadi %.3f", ErrNegativeStock, prod.Name, newStock)
	}
	updated, err := q.UpdateProductStockByID(ctx, sqlc.UpdateProductStockByIDParams{
		ID:           productID,
		TenantID:     tenantID,
		CurrentStock: db.NumericFromFloat(newStock, 3),
	})
	if err != nil {
		return sqlc.Product{}, fmt.Errorf("update product stock: %w", err)
	}
	return updated, nil
}

func adjustBatchIfPresent(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID pgtype.UUID,
	it sqlc.OpnameItem,
	delta float64,
) (pgtype.UUID, float64, bool, error) {
	if !it.BatchID.Valid {
		return pgtype.UUID{}, 0, false, nil
	}
	batch, err := q.LockProductBatchByID(ctx, sqlc.LockProductBatchByIDParams{ID: it.BatchID, TenantID: tenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Batch sudah terhapus: penyesuaian tetap jalan di level produk tanpa error FK.
			return pgtype.UUID{}, 0, false, nil
		}
		return pgtype.UUID{}, 0, false, fmt.Errorf("lock batch: %w", err)
	}
	if batch.ProductID != it.ProductID {
		return pgtype.UUID{}, 0, false, nil
	}
	newRemaining := roundQty3(db.FloatFromNumeric(batch.RemainingQty) + delta)
	if newRemaining < 0 {
		return pgtype.UUID{}, 0, false, fmt.Errorf("%w: batch %s menjadi %.3f", ErrNegativeStock, batch.BatchCode, newRemaining)
	}
	if _, err := q.UpdateProductBatchRemainingByID(ctx, sqlc.UpdateProductBatchRemainingByIDParams{
		ID:           batch.ID,
		TenantID:     tenantID,
		RemainingQty: db.NumericFromFloat(newRemaining, 3),
	}); err != nil {
		return pgtype.UUID{}, 0, false, fmt.Errorf("update batch remaining: %w", err)
	}
	return batch.ID, db.FloatFromNumeric(batch.UnitCost), true, nil
}

func movementReason(raw string) string {
	reason := strings.TrimSpace(raw)
	if reason == "" {
		return "OPNAME"
	}
	return "OPNAME: " + reason
}

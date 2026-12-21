package opname

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db/sqlc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// CreateSession snapshots every stock layer at locationID into a DRAFT session.
func (s *Service) CreateSession(
	ctx context.Context,
	tenantID, actorID pgtype.UUID,
	role string,
	in CreateSessionInput,
) (SessionDetailDTO, error) {
	if !auth.HasPermission(role, auth.PermSubmitBlindOpname) {
		return SessionDetailDTO{}, ErrForbidden
	}
	locationID, err := db.ParseUUID(strings.TrimSpace(in.LocationID))
	if err != nil {
		return SessionDetailDTO{}, fmt.Errorf("%w: location_id tidak valid", ErrInvalidInput)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SessionDetailDTO{}, fmt.Errorf("begin opname session: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	if err := ensureLocationOpnameReady(ctx, q, tenantID, locationID); err != nil {
		return SessionDetailDTO{}, err
	}
	sess, err := q.CreateOpnameSession(ctx, sqlc.CreateOpnameSessionParams{
		TenantID:   tenantID,
		LocationID: locationID,
		Note:       strings.TrimSpace(in.Note),
		CreatedBy:  actorID,
	})
	if err != nil {
		if isUniqueViolation(err) {
			return SessionDetailDTO{}, ErrActiveSession
		}
		return SessionDetailDTO{}, fmt.Errorf("create opname session: %w", err)
	}
	if err := createSnapshotItems(ctx, q, tenantID, sess.ID, locationID); err != nil {
		return SessionDetailDTO{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SessionDetailDTO{}, fmt.Errorf("commit opname session: %w", err)
	}
	return s.GetSession(ctx, tenantID, actorID, role, sess.ID)
}

func ensureLocationOpnameReady(ctx context.Context, q *sqlc.Queries, tenantID, locationID pgtype.UUID) error {
	loc, err := q.LockStorageLocationByID(ctx, sqlc.LockStorageLocationByIDParams{ID: locationID, TenantID: tenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLocationNotFound
		}
		return fmt.Errorf("lock storage location: %w", err)
	}
	if !loc.IsActive {
		return fmt.Errorf("%w: lokasi tidak aktif", ErrInvalidInput)
	}
	_, err = q.GetActiveOpnameSessionByLocation(ctx, sqlc.GetActiveOpnameSessionByLocationParams{
		TenantID:   tenantID,
		LocationID: locationID,
	})
	if err == nil {
		return ErrActiveSession
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("check active opname session: %w", err)
	}
	return nil
}

func createSnapshotItems(ctx context.Context, q *sqlc.Queries, tenantID, sessionID, locationID pgtype.UUID) error {
	products, err := q.ListOpnameProductsAtLocation(ctx, sqlc.ListOpnameProductsAtLocationParams{
		TenantID:   tenantID,
		LocationID: locationID,
	})
	if err != nil {
		return fmt.Errorf("list opname products: %w", err)
	}
	batches, err := q.ListOpnameBatchesAtLocation(ctx, sqlc.ListOpnameBatchesAtLocationParams{
		TenantID:   tenantID,
		LocationID: locationID,
	})
	if err != nil {
		return fmt.Errorf("list opname batches: %w", err)
	}
	return insertSnapshotRows(ctx, q, tenantID, sessionID, products, batches)
}

func insertSnapshotRows(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, sessionID pgtype.UUID,
	products []sqlc.ListOpnameProductsAtLocationRow,
	batches []sqlc.ListOpnameBatchesAtLocationRow,
) error {
	layersByProduct := make(map[string][]sqlc.ListOpnameBatchesAtLocationRow)
	batchProductOrder := make([]string, 0)
	for _, b := range batches {
		key := uuidStr(b.ProductID)
		if _, seen := layersByProduct[key]; !seen {
			batchProductOrder = append(batchProductOrder, key)
		}
		layersByProduct[key] = append(layersByProduct[key], b)
	}
	for _, key := range batchProductOrder {
		if err := insertBatchLayerItems(ctx, q, tenantID, sessionID, layersByProduct[key]); err != nil {
			return err
		}
	}
	for _, p := range products {
		if _, hasLayers := layersByProduct[uuidStr(p.ProductID)]; hasLayers {
			continue
		}
		if _, err := q.CreateOpnameItem(ctx, sqlc.CreateOpnameItemParams{
			TenantID:  tenantID,
			SessionID: sessionID,
			ProductID: p.ProductID,
			SystemQty: db.NumericFromFloat(roundQty3(db.FloatFromNumeric(p.CurrentStock)), 3),
		}); err != nil {
			return fmt.Errorf("create opname product item: %w", err)
		}
	}
	return nil
}

func insertBatchLayerItems(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, sessionID pgtype.UUID,
	layers []sqlc.ListOpnameBatchesAtLocationRow,
) error {
	for idx, b := range layers {
		if _, err := q.CreateOpnameItem(ctx, sqlc.CreateOpnameItemParams{
			TenantID:   tenantID,
			SessionID:  sessionID,
			ProductID:  b.ProductID,
			BatchID:    b.BatchID,
			LayerLabel: buildLayerLabel(idx, b.ExpiryDate),
			SystemQty:  db.NumericFromFloat(roundQty3(db.FloatFromNumeric(b.RemainingQty)), 3),
		}); err != nil {
			return fmt.Errorf("create opname batch item: %w", err)
		}
	}
	return nil
}

func canViewSession(role string, viewerID, createdBy, submittedBy pgtype.UUID) bool {
	if auth.HasPermission(role, auth.PermApproveOpname) {
		return true
	}
	if createdBy.Valid && createdBy == viewerID {
		return true
	}
	return submittedBy.Valid && submittedBy == viewerID
}

// GetSession returns a session detail with blind-count redaction applied for
// actors without can_approve_opname.
func (s *Service) GetSession(
	ctx context.Context,
	tenantID, viewerID pgtype.UUID,
	role string,
	sessionID pgtype.UUID,
) (SessionDetailDTO, error) {
	row, err := s.queries.GetOpnameSessionByID(ctx, sqlc.GetOpnameSessionByIDParams{ID: sessionID, TenantID: tenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SessionDetailDTO{}, ErrSessionNotFound
		}
		return SessionDetailDTO{}, fmt.Errorf("get opname session: %w", err)
	}
	if !canViewSession(role, viewerID, row.CreatedBy, row.SubmittedBy) {
		return SessionDetailDTO{}, ErrSessionNotFound
	}
	items, err := s.queries.ListOpnameItemsBySession(ctx, sqlc.ListOpnameItemsBySessionParams{
		TenantID:  tenantID,
		SessionID: row.ID,
	})
	if err != nil {
		return SessionDetailDTO{}, fmt.Errorf("list opname items: %w", err)
	}
	return buildSessionDetail(row, items, role), nil
}

func buildSessionDetail(
	row sqlc.GetOpnameSessionByIDRow,
	items []sqlc.ListOpnameItemsBySessionRow,
	role string,
) SessionDetailDTO {
	itemDTOs := buildItemDTOs(items, role)
	var counted int64
	for _, it := range items {
		if it.CountedQty.Valid {
			counted++
		}
	}
	summary := SessionSummaryDTO{
		ID:            uuidStr(row.ID),
		LocationID:    uuidStr(row.LocationID),
		LocationCode:  row.LocationCode,
		LocationName:  row.LocationName,
		AreaName:      row.AreaName,
		Status:        row.Status,
		Note:          row.Note,
		CreatedByName: row.CreatedByName,
		SubmittedAt:   timePtr(row.SubmittedAt),
		ReviewedAt:    timePtr(row.ReviewedAt),
		ReviewNote:    row.ReviewNote,
		Progress:      ProgressDTO{Counted: counted, Total: int64(len(items))},
		CreatedAt:     timeStr(row.CreatedAt),
	}
	return SessionDetailDTO{SessionSummaryDTO: summary, Items: itemDTOs}
}

func buildItemDTOs(items []sqlc.ListOpnameItemsBySessionRow, role string) []ItemDTO {
	approver := auth.HasPermission(role, auth.PermApproveOpname)
	canCost := auth.HasPermission(role, auth.PermViewCostAndProfit)
	out := make([]ItemDTO, 0, len(items))
	for _, it := range items {
		dto := baseItemDTO(it)
		if approver {
			decorateApproverItem(&dto, it, canCost)
		}
		out = append(out, dto)
	}
	return out
}

func baseItemDTO(it sqlc.ListOpnameItemsBySessionRow) ItemDTO {
	dto := ItemDTO{
		ID:               uuidStr(it.ID),
		ProductID:        uuidStr(it.ProductID),
		ProductName:      it.ProductName,
		BaseUnit:         it.BaseUnit,
		BatchID:          uuidStr(it.BatchID),
		LayerLabel:       it.LayerLabel,
		Reason:           it.Reason,
		RecountRequested: it.RecountRequested,
		OwnerNote:        it.OwnerNote,
	}
	if it.CountedQty.Valid {
		dto.CountedQty = floatPtr(roundQty3(db.FloatFromNumeric(it.CountedQty)))
	}
	return dto
}

func decorateApproverItem(dto *ItemDTO, it sqlc.ListOpnameItemsBySessionRow, canCost bool) {
	system := roundQty3(db.FloatFromNumeric(it.SystemQty))
	dto.SystemQty = floatPtr(system)
	if !canCost {
		if dto.CountedQty != nil {
			dto.Delta = floatPtr(roundQty3(*dto.CountedQty - system))
		}
		return
	}
	unitCost := db.FloatFromNumeric(it.UnitCost)
	dto.UnitCost = floatPtr(unitCost)
	if dto.CountedQty != nil {
		delta := roundQty3(*dto.CountedQty - system)
		dto.Delta = floatPtr(delta)
		dto.ValueDelta = floatPtr(math.Round(delta*unitCost*100) / 100)
	}
}

func floatPtr(v float64) *float64 {
	return &v
}

func normalizeStatusFilter(raw string) (string, error) {
	status := strings.ToUpper(strings.TrimSpace(raw))
	switch status {
	case "", StatusDraft, StatusWaitingReview, StatusNeedsRecount, StatusApproved:
		return status, nil
	default:
		return "", fmt.Errorf("%w: status opname tidak dikenal", ErrInvalidInput)
	}
}

// ListSessions returns sessions for the tenant. Non-approvers only see sessions
// they created or submitted, and receive blind-count summaries.
func (s *Service) ListSessions(
	ctx context.Context,
	tenantID, viewerID pgtype.UUID,
	role string,
	filter ListSessionsFilter,
) ([]SessionSummaryDTO, error) {
	status, err := normalizeStatusFilter(filter.Status)
	if err != nil {
		return nil, err
	}
	var locationID pgtype.UUID
	if raw := strings.TrimSpace(filter.LocationID); raw != "" {
		locationID, err = db.ParseUUID(raw)
		if err != nil {
			return nil, fmt.Errorf("%w: location_id tidak valid", ErrInvalidInput)
		}
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	params := sqlc.ListOpnameSessionsByTenantParams{
		TenantID:   tenantID,
		Column2:    status,
		Limit:      limit,
		LocationID: locationID,
	}
	if !auth.HasPermission(role, auth.PermApproveOpname) {
		params.ViewerID = viewerID
	}
	rows, err := s.queries.ListOpnameSessionsByTenant(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list opname sessions: %w", err)
	}
	out := make([]SessionSummaryDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, summaryFromListRow(r))
	}
	return out, nil
}

func summaryFromListRow(r sqlc.ListOpnameSessionsByTenantRow) SessionSummaryDTO {
	return SessionSummaryDTO{
		ID:            uuidStr(r.ID),
		LocationID:    uuidStr(r.LocationID),
		LocationCode:  r.LocationCode,
		LocationName:  r.LocationName,
		AreaName:      r.AreaName,
		Status:        r.Status,
		Note:          r.Note,
		CreatedByName: r.CreatedByName,
		SubmittedAt:   timePtr(r.SubmittedAt),
		ReviewedAt:    timePtr(r.ReviewedAt),
		ReviewNote:    r.ReviewNote,
		Progress:      ProgressDTO{Counted: r.CountedCount, Total: r.ItemCount},
		CreatedAt:     timeStr(r.CreatedAt),
	}
}

func (s *Service) lockSession(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, sessionID pgtype.UUID,
) (sqlc.OpnameSession, error) {
	sess, err := q.LockOpnameSessionByID(ctx, sqlc.LockOpnameSessionByIDParams{ID: sessionID, TenantID: tenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return sqlc.OpnameSession{}, ErrSessionNotFound
		}
		return sqlc.OpnameSession{}, fmt.Errorf("lock opname session: %w", err)
	}
	return sess, nil
}

func isEditableStatus(status string) bool {
	return status == StatusDraft || status == StatusNeedsRecount
}

func ensureCanEditSession(role string, sess sqlc.OpnameSession, actorID pgtype.UUID) error {
	if !auth.HasPermission(role, auth.PermApproveOpname) && sess.CreatedBy != actorID {
		return ErrForbidden
	}
	return nil
}

func applyCountItem(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, sessionID, actorID pgtype.UUID,
	ci CountItemInput,
) error {
	itemID, err := db.ParseUUID(strings.TrimSpace(ci.ItemID))
	if err != nil {
		return fmt.Errorf("%w: item_id tidak valid", ErrInvalidInput)
	}
	if ci.CountedQty == nil {
		return fmt.Errorf("%w: counted_qty wajib diisi", ErrInvalidInput)
	}
	qty := roundQty3(*ci.CountedQty)
	if qty < 0 {
		return fmt.Errorf("%w: counted_qty tidak boleh negatif", ErrInvalidInput)
	}
	if _, err := q.UpdateOpnameItemCount(ctx, sqlc.UpdateOpnameItemCountParams{
		ID:         itemID,
		SessionID:  sessionID,
		TenantID:   tenantID,
		CountedQty: db.NumericFromFloat(qty, 3),
		Reason:     strings.TrimSpace(ci.Reason),
		CountedBy:  actorID,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrItemNotFound
		}
		return fmt.Errorf("update opname item count: %w", err)
	}
	return nil
}

// SaveCounts stores draft/partial physical counts on an editable session.
func (s *Service) SaveCounts(
	ctx context.Context,
	tenantID, actorID pgtype.UUID,
	role string,
	sessionID pgtype.UUID,
	in SaveCountsInput,
) (SessionDetailDTO, error) {
	if !auth.HasPermission(role, auth.PermSubmitBlindOpname) {
		return SessionDetailDTO{}, ErrForbidden
	}
	if len(in.Items) == 0 {
		return SessionDetailDTO{}, fmt.Errorf("%w: daftar hitungan kosong", ErrInvalidInput)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SessionDetailDTO{}, fmt.Errorf("begin save counts: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	sess, err := s.lockSession(ctx, q, tenantID, sessionID)
	if err != nil {
		return SessionDetailDTO{}, err
	}
	if !isEditableStatus(sess.Status) {
		return SessionDetailDTO{}, ErrInvalidState
	}
	if err := ensureCanEditSession(role, sess, actorID); err != nil {
		return SessionDetailDTO{}, err
	}
	for _, ci := range in.Items {
		if err := applyCountItem(ctx, q, tenantID, sessionID, actorID, ci); err != nil {
			return SessionDetailDTO{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return SessionDetailDTO{}, fmt.Errorf("commit save counts: %w", err)
	}
	return s.GetSession(ctx, tenantID, actorID, role, sessionID)
}

// SubmitSession moves a fully counted DRAFT/NEEDS_RECOUNT session to MENUNGGU_REVIEW.
func (s *Service) SubmitSession(
	ctx context.Context,
	tenantID, actorID pgtype.UUID,
	role string,
	sessionID pgtype.UUID,
) (SessionDetailDTO, error) {
	if !auth.HasPermission(role, auth.PermSubmitBlindOpname) {
		return SessionDetailDTO{}, ErrForbidden
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SessionDetailDTO{}, fmt.Errorf("begin submit session: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	sess, err := s.lockSession(ctx, q, tenantID, sessionID)
	if err != nil {
		return SessionDetailDTO{}, err
	}
	if !isEditableStatus(sess.Status) {
		return SessionDetailDTO{}, ErrInvalidState
	}
	if err := ensureCanEditSession(role, sess, actorID); err != nil {
		return SessionDetailDTO{}, err
	}
	items, err := q.ListOpnameItemsForUpdate(ctx, sqlc.ListOpnameItemsForUpdateParams{TenantID: tenantID, SessionID: sessionID})
	if err != nil {
		return SessionDetailDTO{}, fmt.Errorf("list opname items: %w", err)
	}
	if err := ensureAllItemsCounted(items); err != nil {
		return SessionDetailDTO{}, err
	}
	if _, err := q.SubmitOpnameSession(ctx, sqlc.SubmitOpnameSessionParams{
		ID:          sessionID,
		TenantID:    tenantID,
		SubmittedBy: actorID,
	}); err != nil {
		return SessionDetailDTO{}, fmt.Errorf("submit opname session: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return SessionDetailDTO{}, fmt.Errorf("commit submit session: %w", err)
	}
	return s.GetSession(ctx, tenantID, actorID, role, sessionID)
}

func ensureAllItemsCounted(items []sqlc.OpnameItem) error {
	for _, it := range items {
		if !it.CountedQty.Valid {
			return ErrIncompleteCount
		}
	}
	return nil
}

func parseItemIDList(raw []string) ([]pgtype.UUID, error) {
	out := make([]pgtype.UUID, 0, len(raw))
	for _, s := range raw {
		id, err := db.ParseUUID(strings.TrimSpace(s))
		if err != nil {
			return nil, fmt.Errorf("%w: item_id tidak valid", ErrInvalidInput)
		}
		out = append(out, id)
	}
	return out, nil
}

func markRecountItems(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, sessionID pgtype.UUID,
	items []sqlc.OpnameItem,
	itemIDs []pgtype.UUID,
	note string,
) error {
	known := make(map[string]struct{}, len(items))
	for _, it := range items {
		known[uuidStr(it.ID)] = struct{}{}
	}
	for _, id := range itemIDs {
		if _, ok := known[uuidStr(id)]; !ok {
			return ErrItemNotFound
		}
	}
	for _, id := range itemIDs {
		if err := q.MarkOpnameItemRecount(ctx, sqlc.MarkOpnameItemRecountParams{
			ID:        id,
			SessionID: sessionID,
			TenantID:  tenantID,
			OwnerNote: note,
		}); err != nil {
			return fmt.Errorf("mark opname item recount: %w", err)
		}
	}
	return nil
}

// RecountSession (Minta Hitung Ulang) sends suspicious items back to staff and
// leaves stock, batches, and last_opname_at untouched.
func (s *Service) RecountSession(
	ctx context.Context,
	tenantID, actorID pgtype.UUID,
	role string,
	sessionID pgtype.UUID,
	in RecountInput,
) (SessionDetailDTO, error) {
	if !auth.HasPermission(role, auth.PermApproveOpname) {
		return SessionDetailDTO{}, ErrForbidden
	}
	if len(in.ItemIDs) == 0 {
		return SessionDetailDTO{}, fmt.Errorf("%w: item_ids wajib dipilih", ErrInvalidInput)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SessionDetailDTO{}, fmt.Errorf("begin recount session: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	sess, err := s.lockSession(ctx, q, tenantID, sessionID)
	if err != nil {
		return SessionDetailDTO{}, err
	}
	if sess.Status != StatusWaitingReview {
		return SessionDetailDTO{}, ErrInvalidState
	}
	if err := applyRecount(ctx, q, tenantID, actorID, sessionID, in); err != nil {
		return SessionDetailDTO{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SessionDetailDTO{}, fmt.Errorf("commit recount session: %w", err)
	}
	return s.GetSession(ctx, tenantID, actorID, role, sessionID)
}

func applyRecount(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, actorID, sessionID pgtype.UUID,
	in RecountInput,
) error {
	items, err := q.ListOpnameItemsForUpdate(ctx, sqlc.ListOpnameItemsForUpdateParams{TenantID: tenantID, SessionID: sessionID})
	if err != nil {
		return fmt.Errorf("list opname items: %w", err)
	}
	itemIDs, err := parseItemIDList(in.ItemIDs)
	if err != nil {
		return err
	}
	note := strings.TrimSpace(in.Note)
	if err := markRecountItems(ctx, q, tenantID, sessionID, items, itemIDs, note); err != nil {
		return err
	}
	if _, err := q.RecountOpnameSession(ctx, sqlc.RecountOpnameSessionParams{
		ID:         sessionID,
		TenantID:   tenantID,
		ReviewedBy: actorID,
		ReviewNote: note,
	}); err != nil {
		return fmt.Errorf("recount opname session: %w", err)
	}
	return nil
}

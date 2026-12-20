package shifts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db/sqlc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrShiftAlreadyOpen = errors.New("masih ada shift laci kas yang terbuka")
	ErrShiftNotFound    = errors.New("shift laci kas tidak ditemukan")
	ErrShiftClosed      = errors.New("shift laci kas sudah ditutup")
	ErrInvalidInput     = errors.New("data shift atau kas keluar tidak valid")
	ErrForbidden        = errors.New("aksi ini khusus OWNER")
	ErrShiftNotEmpty    = errors.New("shift masih memiliki transaksi atau pergerakan kas")
)

type CashMovementView struct {
	ID           string  `json:"id"`
	ShiftID      string  `json:"shift_id"`
	Type         string  `json:"type"`
	Amount       int64   `json:"amount"`
	Notes        string  `json:"notes"`
	Actor        string  `json:"actor"`
	ProofKey     string  `json:"proof_key,omitempty"`
	ProofDataURL *string `json:"proof_data_url"`
	CreatedAt    string  `json:"created_at"`
}

type ShiftView struct {
	ID           string             `json:"id"`
	PICName      string             `json:"pic_name"`
	Status       string             `json:"status"`
	OpeningCash  int64              `json:"opening_cash"`
	CashInSales  int64              `json:"cash_in_sales"`
	QrisInSales  int64              `json:"qris_in_sales"`
	CashOutTotal int64              `json:"cash_out_total"`
	ExpectedCash *int64             `json:"expected_cash,omitempty"`
	ActualCash   *int64             `json:"actual_cash"`
	Variance     *int64             `json:"variance,omitempty"`
	OpenedAt     string             `json:"opened_at"`
	ClosedAt     *string            `json:"closed_at"`
	Movements    []CashMovementView `json:"movements"`
}

type ListShiftsResponse struct {
	ActiveShift *ShiftView  `json:"active_shift"`
	History     []ShiftView `json:"history"`
}

type OpenShiftInput struct {
	PICName     string `json:"pic_name"`
	OpeningCash int64  `json:"opening_cash"`
}

type RecordCashMovementInput struct {
	MovementType string `json:"type"`
	Amount       int64  `json:"amount"`
	Notes        string `json:"notes"`
	ProofKey     string `json:"proof_key"`
}

type CloseShiftInput struct {
	ActualCash *int64 `json:"actual_cash"`
}

type UpdateOpeningCashInput struct {
	OpeningCash int64 `json:"opening_cash"`
}

type Service struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, queries: sqlc.New(pool)}
}

func (s *Service) ListShifts(ctx context.Context, tenantID pgtype.UUID, role string) (ListShiftsResponse, error) {
	rows, err := s.queries.ListShiftsWithSales(ctx, sqlc.ListShiftsWithSalesParams{
		TenantID: tenantID,
		Limit:    50,
	})
	if err != nil {
		return ListShiftsResponse{}, fmt.Errorf("list shifts: %w", err)
	}

	resp := ListShiftsResponse{
		History: make([]ShiftView, 0),
	}
	if len(rows) == 0 {
		return resp, nil
	}

	shiftIDs := make([]pgtype.UUID, len(rows))
	for i, row := range rows {
		shiftIDs[i] = row.ID
	}

	allMovements, err := s.queries.ListCashMovementsByShifts(ctx, sqlc.ListCashMovementsByShiftsParams{
		TenantID: tenantID,
		Column2:  shiftIDs,
	})
	if err != nil {
		return ListShiftsResponse{}, fmt.Errorf("list cash movements: %w", err)
	}

	movementsByShift := make(map[pgtype.UUID][]sqlc.ListCashMovementsByShiftsRow, len(rows))
	for _, m := range allMovements {
		movementsByShift[m.ShiftID] = append(movementsByShift[m.ShiftID], m)
	}

	isMgmt := isManagementRole(role)
	for _, row := range rows {
		rawMovements := movementsByShift[row.ID]
		movements := make([]CashMovementView, 0, len(rawMovements))
		var cashOutTotal int64
		for _, m := range rawMovements {
			cashOutTotal += m.Amount
			movements = append(movements, formatCashMovementView(m.ID, m.ShiftID, m.MovementType, m.Amount, m.Notes, m.ActorName, row.PicName, m.ProofKey, m.CreatedAt))
		}
		sh := sqlc.CashShift{
			ID:           row.ID,
			TenantID:     row.TenantID,
			OpenedBy:     row.OpenedBy,
			PicName:      row.PicName,
			Status:       row.Status,
			OpeningCash:  row.OpeningCash,
			ExpectedCash: row.ExpectedCash,
			ActualCash:   row.ActualCash,
			Variance:     row.Variance,
			OpenedAt:     row.OpenedAt,
			ClosedAt:     row.ClosedAt,
		}
		view := formatShiftView(isMgmt, sh, row.CashInSales, row.QrisInSales, cashOutTotal, movements)
		if row.Status == "OPEN" && resp.ActiveShift == nil {
			v := view
			resp.ActiveShift = &v
		} else {
			resp.History = append(resp.History, view)
		}
	}
	return resp, nil
}

func (s *Service) OpenShift(ctx context.Context, p auth.Principal, in OpenShiftInput) (ShiftView, error) {
	if in.OpeningCash < 0 {
		return ShiftView{}, fmt.Errorf("%w: modal awal tidak boleh negatif", ErrInvalidInput)
	}
	pic := strings.TrimSpace(in.PICName)
	if pic == "" {
		pic = strings.TrimSpace(p.FullName)
	}
	if pic == "" {
		pic = "Kasir"
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ShiftView{}, fmt.Errorf("begin open shift: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	if _, err := q.LockOpenCashShiftByTenant(ctx, p.TenantID); err == nil {
		return ShiftView{}, ErrShiftAlreadyOpen
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return ShiftView{}, fmt.Errorf("check open shift: %w", err)
	}

	created, err := q.CreateShift(ctx, sqlc.CreateShiftParams{
		TenantID:    p.TenantID,
		OpenedBy:    p.UserID,
		PicName:     pic,
		OpeningCash: in.OpeningCash,
	})
	if err != nil {
		return ShiftView{}, fmt.Errorf("create shift: %w", err)
	}

	insertAuditLog(ctx, q, p.TenantID, p.UserID, "SHIFT_OPENED", "cash_shift", created.ID.String(), map[string]any{
		"pic_name":     pic,
		"opening_cash": in.OpeningCash,
	})

	view, err := s.buildShiftView(ctx, q, p.TenantID, isManagementRole(p.Role), created)
	if err != nil {
		return ShiftView{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ShiftView{}, fmt.Errorf("commit open shift: %w", err)
	}
	return view, nil
}

func (s *Service) RecordCashMovement(ctx context.Context, p auth.Principal, shiftID pgtype.UUID, in RecordCashMovementInput) (ShiftView, error) {
	notes := strings.TrimSpace(in.Notes)
	if in.Amount <= 0 || len(notes) < 3 {
		return ShiftView{}, fmt.Errorf("%w: nominal harus > 0 dan keterangan minimal 3 karakter", ErrInvalidInput)
	}
	mType := strings.ToUpper(strings.TrimSpace(in.MovementType))
	if mType == "" {
		mType = "CASH_OUT"
	}
	if mType != "CASH_OUT" && mType != "CASH_DROP" {
		return ShiftView{}, fmt.Errorf("%w: tipe mutasi kas tidak valid", ErrInvalidInput)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ShiftView{}, fmt.Errorf("begin record movement: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	sh, err := q.LockShiftByID(ctx, sqlc.LockShiftByIDParams{ID: shiftID, TenantID: p.TenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ShiftView{}, ErrShiftNotFound
		}
		return ShiftView{}, fmt.Errorf("lock shift: %w", err)
	}
	if sh.Status != "OPEN" {
		return ShiftView{}, ErrShiftClosed
	}

	proofKey := strings.TrimSpace(in.ProofKey)
	mv, err := q.CreateCashMovement(ctx, sqlc.CreateCashMovementParams{
		TenantID:     p.TenantID,
		ShiftID:      sh.ID,
		MovementType: mType,
		Amount:       in.Amount,
		Notes:        notes,
		ProofKey:     proofKey,
		CreatedBy:    p.UserID,
	})
	if err != nil {
		return ShiftView{}, fmt.Errorf("create cash movement: %w", err)
	}

	if err := q.AddCashShiftExpectedCash(ctx, sqlc.AddCashShiftExpectedCashParams{
		ID:           sh.ID,
		TenantID:     p.TenantID,
		ExpectedCash: -in.Amount,
	}); err != nil {
		return ShiftView{}, fmt.Errorf("update shift expected cash: %w", err)
	}

	insertAuditLog(ctx, q, p.TenantID, p.UserID, "CASH_MOVEMENT", "cash_shift", sh.ID.String(), map[string]any{
		"movement_id": mv.ID.String(),
		"type":        mType,
		"amount":      in.Amount,
		"notes":       notes,
	})

	refreshed, err := q.GetShiftByID(ctx, sqlc.GetShiftByIDParams{ID: sh.ID, TenantID: p.TenantID})
	if err != nil {
		return ShiftView{}, fmt.Errorf("reload shift: %w", err)
	}
	view, err := s.buildShiftView(ctx, q, p.TenantID, isManagementRole(p.Role), refreshed)
	if err != nil {
		return ShiftView{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ShiftView{}, fmt.Errorf("commit cash movement: %w", err)
	}
	return view, nil
}

func (s *Service) CloseShift(ctx context.Context, p auth.Principal, shiftID pgtype.UUID, in CloseShiftInput) (ShiftView, error) {
	if in.ActualCash == nil || *in.ActualCash < 0 {
		return ShiftView{}, fmt.Errorf("%w: actual_cash wajib diisi >= 0", ErrInvalidInput)
	}
	actualCash := *in.ActualCash

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ShiftView{}, fmt.Errorf("begin close shift: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	sh, err := q.LockShiftByID(ctx, sqlc.LockShiftByIDParams{ID: shiftID, TenantID: p.TenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ShiftView{}, ErrShiftNotFound
		}
		return ShiftView{}, fmt.Errorf("lock shift: %w", err)
	}
	if sh.Status != "OPEN" {
		return ShiftView{}, ErrShiftClosed
	}

	cashInSales, err := q.SumShiftCashSales(ctx, sqlc.SumShiftCashSalesParams{
		TenantID:    p.TenantID,
		CashShiftID: pgtype.UUID{Bytes: sh.ID.Bytes, Valid: true},
	})
	if err != nil {
		return ShiftView{}, fmt.Errorf("sum shift cash sales: %w", err)
	}
	movements, err := q.ListCashMovementsByShift(ctx, sqlc.ListCashMovementsByShiftParams{
		TenantID: p.TenantID,
		ShiftID:  sh.ID,
	})
	if err != nil {
		return ShiftView{}, fmt.Errorf("list shift movements: %w", err)
	}
	var cashOutTotal int64
	for _, m := range movements {
		cashOutTotal += m.Amount
	}

	expectedCash := sh.OpeningCash + cashInSales - cashOutTotal
	variance := actualCash - expectedCash

	closed, err := q.CloseShift(ctx, sqlc.CloseShiftParams{
		ID:           sh.ID,
		TenantID:     p.TenantID,
		ExpectedCash: expectedCash,
		ActualCash:   pgtype.Int8{Int64: actualCash, Valid: true},
		Variance:     pgtype.Int8{Int64: variance, Valid: true},
	})
	if err != nil {
		return ShiftView{}, fmt.Errorf("close shift: %w", err)
	}

	insertAuditLog(ctx, q, p.TenantID, p.UserID, "SHIFT_CLOSED", "cash_shift", sh.ID.String(), map[string]any{
		"opening_cash":  sh.OpeningCash,
		"cash_in_sales": cashInSales,
		"cash_out":      cashOutTotal,
		"expected_cash": expectedCash,
		"actual_cash":   actualCash,
		"variance":      variance,
	})

	view, err := s.buildShiftView(ctx, q, p.TenantID, isManagementRole(p.Role), closed)
	if err != nil {
		return ShiftView{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ShiftView{}, fmt.Errorf("commit close shift: %w", err)
	}
	return view, nil
}

func (s *Service) UpdateOpeningCash(ctx context.Context, p auth.Principal, shiftID pgtype.UUID, in UpdateOpeningCashInput) (ShiftView, error) {
	if !isOwnerRole(p.Role) {
		return ShiftView{}, ErrForbidden
	}
	if in.OpeningCash < 0 {
		return ShiftView{}, fmt.Errorf("%w: modal awal tidak boleh negatif", ErrInvalidInput)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ShiftView{}, fmt.Errorf("begin update opening cash: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	sh, err := q.LockShiftByID(ctx, sqlc.LockShiftByIDParams{ID: shiftID, TenantID: p.TenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ShiftView{}, ErrShiftNotFound
		}
		return ShiftView{}, fmt.Errorf("lock shift: %w", err)
	}
	if sh.Status != "OPEN" {
		return ShiftView{}, ErrShiftClosed
	}

	updated, err := q.UpdateShiftOpeningCash(ctx, sqlc.UpdateShiftOpeningCashParams{
		ID:          sh.ID,
		TenantID:    p.TenantID,
		OpeningCash: in.OpeningCash,
	})
	if err != nil {
		return ShiftView{}, fmt.Errorf("update shift opening cash: %w", err)
	}

	insertAuditLog(ctx, q, p.TenantID, p.UserID, "SHIFT_OPENING_CASH_UPDATED", "cash_shift", sh.ID.String(), map[string]any{
		"old_opening_cash": sh.OpeningCash,
		"new_opening_cash": in.OpeningCash,
		"old_expected":     sh.ExpectedCash,
		"new_expected":     updated.ExpectedCash,
	})

	view, err := s.buildShiftView(ctx, q, p.TenantID, isManagementRole(p.Role), updated)
	if err != nil {
		return ShiftView{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ShiftView{}, fmt.Errorf("commit update opening cash: %w", err)
	}
	return view, nil
}

func (s *Service) DeleteShift(ctx context.Context, p auth.Principal, shiftID pgtype.UUID) error {
	if !isOwnerRole(p.Role) {
		return ErrForbidden
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete shift: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	sh, err := q.LockShiftByID(ctx, sqlc.LockShiftByIDParams{ID: shiftID, TenantID: p.TenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrShiftNotFound
		}
		return fmt.Errorf("lock shift: %w", err)
	}
	if sh.Status != "OPEN" {
		return ErrShiftClosed
	}

	hasTransactions, err := shiftHasTransactions(ctx, q, p.TenantID, sh.ID)
	if err != nil {
		return err
	}
	if hasTransactions {
		return ErrShiftNotEmpty
	}

	if err := q.DeleteShiftByID(ctx, sqlc.DeleteShiftByIDParams{ID: sh.ID, TenantID: p.TenantID}); err != nil {
		return fmt.Errorf("delete shift: %w", err)
	}

	insertAuditLog(ctx, q, p.TenantID, p.UserID, "SHIFT_DELETED", "cash_shift", sh.ID.String(), map[string]any{
		"pic_name":     sh.PicName,
		"opening_cash": sh.OpeningCash,
		"opened_at":    sh.OpenedAt.Time.UTC().Format(time.RFC3339),
	})

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete shift: %w", err)
	}
	return nil
}

func shiftHasTransactions(ctx context.Context, q *sqlc.Queries, tenantID, shiftID pgtype.UUID) (bool, error) {
	payments, err := q.CountOrderPaymentsByCashShift(ctx, sqlc.CountOrderPaymentsByCashShiftParams{
		TenantID:    tenantID,
		CashShiftID: shiftID,
	})
	if err != nil {
		return false, fmt.Errorf("count shift payments: %w", err)
	}
	movements, err := q.CountCashMovementsByShift(ctx, sqlc.CountCashMovementsByShiftParams{
		TenantID: tenantID,
		ShiftID:  shiftID,
	})
	if err != nil {
		return false, fmt.Errorf("count shift movements: %w", err)
	}
	return payments > 0 || movements > 0, nil
}

func (s *Service) buildShiftView(ctx context.Context, q *sqlc.Queries, tenantID pgtype.UUID, isMgmt bool, sh sqlc.CashShift) (ShiftView, error) {
	shiftUUID := pgtype.UUID{Bytes: sh.ID.Bytes, Valid: true}
	cashInSales, err := q.SumShiftCashSales(ctx, sqlc.SumShiftCashSalesParams{
		TenantID:    tenantID,
		CashShiftID: shiftUUID,
	})
	if err != nil {
		return ShiftView{}, fmt.Errorf("sum shift cash sales: %w", err)
	}
	qrisInSales, err := q.SumShiftQrisSales(ctx, sqlc.SumShiftQrisSalesParams{
		TenantID:    tenantID,
		CashShiftID: shiftUUID,
	})
	if err != nil {
		return ShiftView{}, fmt.Errorf("sum shift qris sales: %w", err)
	}
	rawMovements, err := q.ListCashMovementsByShift(ctx, sqlc.ListCashMovementsByShiftParams{
		TenantID: tenantID,
		ShiftID:  sh.ID,
	})
	if err != nil {
		return ShiftView{}, fmt.Errorf("list cash movements: %w", err)
	}

	movements := make([]CashMovementView, 0, len(rawMovements))
	var cashOutTotal int64
	for _, m := range rawMovements {
		cashOutTotal += m.Amount
		movements = append(movements, formatCashMovementView(m.ID, m.ShiftID, m.MovementType, m.Amount, m.Notes, m.ActorName, sh.PicName, m.ProofKey, m.CreatedAt))
	}

	return formatShiftView(isMgmt, sh, cashInSales, qrisInSales, cashOutTotal, movements), nil
}

func formatCashMovementView(id, shiftID pgtype.UUID, movementType string, amount int64, notes, actorName, fallbackPIC, proofKey string, createdAt pgtype.Timestamptz) CashMovementView {
	var proofPtr *string
	if proofKey != "" {
		pk := proofKey
		proofPtr = &pk
	}
	actor := strings.TrimSpace(actorName)
	if actor == "" {
		actor = fallbackPIC
	}
	return CashMovementView{
		ID:           id.String(),
		ShiftID:      shiftID.String(),
		Type:         movementType,
		Amount:       amount,
		Notes:        notes,
		Actor:        actor,
		ProofKey:     proofKey,
		ProofDataURL: proofPtr,
		CreatedAt:    createdAt.Time.UTC().Format(time.RFC3339),
	}
}

func formatShiftView(isMgmt bool, sh sqlc.CashShift, cashInSales, qrisInSales, cashOutTotal int64, movements []CashMovementView) ShiftView {
	var closedAtPtr *string
	if sh.ClosedAt.Valid {
		formatted := sh.ClosedAt.Time.UTC().Format(time.RFC3339)
		closedAtPtr = &formatted
	}

	var actualPtr *int64
	if sh.ActualCash.Valid {
		v := sh.ActualCash.Int64
		actualPtr = &v
	}

	// Blind count: STAFF must not see expected_cash or variance.
	var expectedPtr *int64
	var variancePtr *int64
	if isMgmt {
		exp := sh.OpeningCash + cashInSales - cashOutTotal
		if sh.Status == "CLOSED" {
			exp = sh.ExpectedCash
		}
		expectedPtr = &exp
		if sh.Variance.Valid {
			v := sh.Variance.Int64
			variancePtr = &v
		}
	}

	return ShiftView{
		ID:           sh.ID.String(),
		PICName:      sh.PicName,
		Status:       sh.Status,
		OpeningCash:  sh.OpeningCash,
		CashInSales:  cashInSales,
		QrisInSales:  qrisInSales,
		CashOutTotal: cashOutTotal,
		ExpectedCash: expectedPtr,
		ActualCash:   actualPtr,
		Variance:     variancePtr,
		OpenedAt:     sh.OpenedAt.Time.UTC().Format(time.RFC3339),
		ClosedAt:     closedAtPtr,
		Movements:    movements,
	}
}

func isManagementRole(role string) bool {
	r := strings.ToUpper(strings.TrimSpace(role))
	return r == "OWNER" || r == "MANAGER"
}

func isOwnerRole(role string) bool {
	return strings.ToUpper(strings.TrimSpace(role)) == "OWNER"
}

func insertAuditLog(ctx context.Context, q *sqlc.Queries, tenantID, actorID pgtype.UUID, action, entityType, entityID string, meta map[string]any) {
	raw, _ := json.Marshal(meta)
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	_, _ = q.InsertActivityLog(ctx, sqlc.InsertActivityLogParams{
		TenantID:   tenantID,
		ActorID:    actorID,
		Action:     action,
		EntityType: entityType,
		EntityID:   entityID,
		Metadata:   raw,
	})
}

package orders

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/config"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db/sqlc"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/qris"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrOrderNotFound          = errors.New("nota transaksi tidak ditemukan")
	ErrInsufficientStock      = errors.New("stok barang tidak mencukupi")
	ErrForbiddenStaffOverride = errors.New("kasir tidak diizinkan mengubah harga manual atau memberi diskon")
	ErrInvalidOrderState      = errors.New("status nota tidak valid untuk aksi ini")
	ErrIdempotencyRequired    = errors.New("header Idempotency-Key wajib diisi")
	ErrShiftNotOpen           = errors.New("shift laci kasir belum dibuka")
	ErrInvalidInput           = errors.New("data transaksi tidak valid")
	ErrForbidden              = errors.New("aksi ini hanya diizinkan untuk Owner/Manager")
	ErrQrisNotConfigured      = errors.New("QRIS statis toko belum didaftarkan oleh Owner di Pengaturan")
	ErrProductNotAudited      = errors.New("barang belum dicek (Cek Cepat Barang) — transaksi ditahan sampai Owner/Kasir menyelesaikan cek")
	ErrProductArchived        = errors.New("barang sudah diarsipkan dan tidak dapat dijual")
	ErrCustomerIdentityNeeded = errors.New("transaksi hutang wajib memilih pelanggan bernama dengan nomor HP valid (min. 10 digit)")
)

// CreateOrderItemInput represents one cart line sent by the client.
type CreateOrderItemInput struct {
	ProductID           string  `json:"product_id"`
	Unit                string  `json:"unit"`
	Qty                 float64 `json:"qty"`
	PreferredBatchCode  string  `json:"selected_batch_code,omitempty"`
	ManualPriceOverride *int64  `json:"manual_price_override,omitempty"`
}

// CreateOrderInput represents a new POS checkout or pending queue submission.
type CreateOrderInput struct {
	CustomerID       string                 `json:"customer_id"`
	QueueLabel       string                 `json:"queue_label"`
	Channel          string                 `json:"channel"` // POS | WHATSAPP
	SaveAsPending    bool                   `json:"save_as_pending"`
	PayMethod        string                 `json:"pay_method"` // CASH | QRIS | TRANSFER | UNPAID | PENDING
	CashReceived     int64                  `json:"cash_received"`
	DPAmount         int64                  `json:"dp_amount"`
	DPMethod         string                 `json:"dp_method"` // CASH | QRIS | TRANSFER
	ForceVerify      bool                   `json:"force_verify"`
	RequireOpenShift bool                   `json:"require_open_shift"`
	DiscountTotal    int64                  `json:"discount_total"`
	Items            []CreateOrderItemInput `json:"items"`
}

// ItemBatchView describes per-batch FEFO allocation (exposed only to OWNER/MANAGER).
type ItemBatchView struct {
	BatchCode string  `json:"batch_code"`
	QtyBase   float64 `json:"qty_base"`
	UnitCost  float64 `json:"unit_cost"`
}

// OrderItemPublicView omits HPP & batch allocations for STAFF.
type OrderItemPublicView struct {
	ProductID   string  `json:"product_id"`
	SKU         string  `json:"sku"`
	Name        string  `json:"name"`
	Unit        string  `json:"unit"`
	Conversion  float64 `json:"conversion"`
	Qty         float64 `json:"qty"`
	UnitPrice   int64   `json:"unit_price"`
	PriceReason string  `json:"price_reason,omitempty"`
	LineTotal   int64   `json:"line_total"`
}

// OrderItemOwnerView includes unit HPP & FEFO batch allocations.
type OrderItemOwnerView struct {
	OrderItemPublicView
	UnitHPP          int64           `json:"unit_hpp"`
	BatchAllocations []ItemBatchView `json:"batch_allocations,omitempty"`
}

// OrderPublicView is safe for STAFF (zero HPP or profit fields).
type OrderPublicView struct {
	ID               string                `json:"id"`
	OrderNumber      string                `json:"order_number"`
	CustomerID       string                `json:"customer_id,omitempty"`
	CustomerName     string                `json:"customer_name"`
	QueueLabel       string                `json:"queue_label"`
	Status           string                `json:"status"`
	Channel          string                `json:"channel"`
	PaymentMethod    *string               `json:"payment_method"`
	GrandTotal       int64                 `json:"grand_total"`
	PaidTotal        int64                 `json:"paid_total"`
	CashReceived     int64                 `json:"cash_received"`
	ChangeAmount     int64                 `json:"change_amount"`
	CreatedBy        string                `json:"created_by"`
	OrderedAt        string                `json:"ordered_at"`
	VoidReason       string                `json:"void_reason"`
	VoidedAt         *string               `json:"voided_at"`
	ItemKindCount    int                   `json:"item_kind_count"`
	TotalPhysicalQty float64               `json:"total_physical_qty"`
	Items            []OrderItemPublicView `json:"items"`
}

// OrderOwnerView includes total_hpp and per-item HPP breakdown for OWNER/MANAGER.
type OrderOwnerView struct {
	ID               string               `json:"id"`
	OrderNumber      string               `json:"order_number"`
	CustomerID       string               `json:"customer_id,omitempty"`
	CustomerName     string               `json:"customer_name"`
	QueueLabel       string               `json:"queue_label"`
	Status           string               `json:"status"`
	Channel          string               `json:"channel"`
	PaymentMethod    *string              `json:"payment_method"`
	GrandTotal       int64                `json:"grand_total"`
	PaidTotal        int64                `json:"paid_total"`
	TotalHPP         int64                `json:"total_hpp"`
	CashReceived     int64                `json:"cash_received"`
	ChangeAmount     int64                `json:"change_amount"`
	CreatedBy        string               `json:"created_by"`
	OrderedAt        string               `json:"ordered_at"`
	VoidReason       string               `json:"void_reason"`
	VoidedAt         *string              `json:"voided_at"`
	ItemKindCount    int                  `json:"item_kind_count"`
	TotalPhysicalQty float64              `json:"total_physical_qty"`
	Items            []OrderItemOwnerView `json:"items"`
}

// CreateOrderResponse wraps the created/replayed order and whether idempotency triggered replay.
type CreateOrderResponse struct {
	Order    any  `json:"order"`
	Replayed bool `json:"replayed"`
}

// QRISResponse holds dynamic EMVCo payload and merchant metadata.
type QRISResponse struct {
	OrderID      string `json:"order_id"`
	OrderNumber  string `json:"order_number"`
	Amount       int64  `json:"amount"`
	Payload      string `json:"payload"`
	MerchantName string `json:"merchant_name"`
	NMID         string `json:"nmid"`
}

// Service manages atomic checkout, FEFO deduction, hybrid approvals, and order queries.
type Service struct {
	pool     *pgxpool.Pool
	queries  *sqlc.Queries
	features config.FeatureGates
}

// NewService constructs an orders Service. Optional feature gates default to off (fail-open).
func NewService(pool *pgxpool.Pool, gates ...config.FeatureGates) *Service {
	var fg config.FeatureGates
	if len(gates) > 0 {
		fg = gates[0]
	}
	return &Service{
		pool:     pool,
		queries:  sqlc.New(pool),
		features: fg,
	}
}

// CreateOrder executes atomic server-side pricing, FEFO locking/deduction, hybrid approval, and idempotency handling.
func (s *Service) CreateOrder(ctx context.Context, p auth.Principal, idempotencyKey string, in CreateOrderInput) (CreateOrderResponse, error) {
	idem := strings.TrimSpace(idempotencyKey)
	if idem == "" {
		return CreateOrderResponse{}, ErrIdempotencyRequired
	}
	if len(in.Items) == 0 {
		return CreateOrderResponse{}, fmt.Errorf("%w: keranjang kosong", ErrInvalidInput)
	}

	isMgmt := isManagementRole(p.Role)
	if err := rejectStaffOverrides(isMgmt, in); err != nil {
		return CreateOrderResponse{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return CreateOrderResponse{}, fmt.Errorf("begin create order tx: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	if existing, err := q.GetOrderByIdempotencyKey(ctx, sqlc.GetOrderByIdempotencyKeyParams{
		TenantID:       p.TenantID,
		IdempotencyKey: idem,
	}); err == nil {
		view, err := s.buildOrderView(ctx, q, p.TenantID, p.Role, existing)
		if err != nil {
			return CreateOrderResponse{}, err
		}
		return CreateOrderResponse{Order: view, Replayed: true}, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return CreateOrderResponse{}, fmt.Errorf("check idempotency key: %w", err)
	}

	settings, err := q.GetAppSettingsByTenantID(ctx, p.TenantID)
	if err != nil {
		return CreateOrderResponse{}, fmt.Errorf("load app settings: %w", err)
	}

	payState, err := resolvePaymentOutcome(p.Role, in, settings)
	if err != nil {
		return CreateOrderResponse{}, err
	}

	custID, custRow, customPrices, err := loadCustomerContext(ctx, q, p.TenantID, in.CustomerID)
	if err != nil {
		return CreateOrderResponse{}, err
	}
	if err := validateDebtCustomer(payState, custRow); err != nil {
		return CreateOrderResponse{}, err
	}

	lockedProds, unitsMap, err := lockAndLoadProducts(ctx, q, p.TenantID, in.Items, s.features.AuditGate, true)
	if err != nil {
		return CreateOrderResponse{}, err
	}

	computed, grandTotal, totalHPP, err := priceAndDeductItems(
		ctx, q, p, settings, in.Items, lockedProds, unitsMap, custRow, customPrices, payState.finalStatus != "PENDING",
	)
	if err != nil {
		return CreateOrderResponse{}, err
	}

	if in.DiscountTotal > 0 && isMgmt {
		grandTotal = maxInt64(0, grandTotal-in.DiscountTotal)
	}
	applyCashApprovalLimit(isMgmt, &payState, grandTotal, settings)

	paidTotal, cashReceived, changeAmount, payMethodText, paymentStatus, err := finalizeMoneyFields(payState, grandTotal, in)
	if err != nil {
		return CreateOrderResponse{}, err
	}

	cashShiftID, err := bindPaymentToOpenShift(ctx, q, p, payMethodText, paidTotal, paymentStatus, in.RequireOpenShift, settings, isMgmt)
	if err != nil {
		return CreateOrderResponse{}, err
	}

	seq, err := q.NextTenantCounter(ctx, sqlc.NextTenantCounterParams{
		TenantID:   p.TenantID,
		CounterKey: "order_number",
	})
	if err != nil {
		return CreateOrderResponse{}, fmt.Errorf("next order counter: %w", err)
	}
	orderNumber := fmt.Sprintf("SRB-%04d", seq)

	channel := "POS"
	if strings.EqualFold(strings.TrimSpace(in.Channel), "WHATSAPP") {
		channel = "WHATSAPP"
	}

	var approvedBy pgtype.UUID
	if payState.finalStatus == "PAID" && isMgmt {
		approvedBy = p.UserID
	}

	ord, err := q.CreateOrder(ctx, sqlc.CreateOrderParams{
		TenantID:       p.TenantID,
		OrderNumber:    orderNumber,
		IdempotencyKey: idem,
		CustomerID:     custID,
		CustomerName:   custRow.Name,
		QueueLabel:     strings.TrimSpace(in.QueueLabel),
		Status:         payState.finalStatus,
		Channel:        channel,
		PaymentMethod:  payMethodText,
		GrandTotal:     grandTotal,
		PaidTotal:      paidTotal,
		TotalHpp:       totalHPP,
		CashReceived:   cashReceived,
		ChangeAmount:   changeAmount,
		CashShiftID:    cashShiftID,
		CreatedBy:      p.UserID,
		ApprovedBy:     approvedBy,
		OrderedAt:      pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true},
	})
	if err != nil {
		return CreateOrderResponse{}, fmt.Errorf("insert order: %w", err)
	}

	if err := persistOrderItemsAndPayments(ctx, q, p, ord, computed, payMethodText, paidTotal, paymentStatus, cashShiftID, approvedBy); err != nil {
		return CreateOrderResponse{}, err
	}

	view, err := s.buildOrderView(ctx, q, p.TenantID, p.Role, ord)
	if err != nil {
		return CreateOrderResponse{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return CreateOrderResponse{}, fmt.Errorf("commit create order: %w", err)
	}

	return CreateOrderResponse{Order: view, Replayed: false}, nil
}

// ConfirmPendingOrder transitions an existing PENDING order to PAID/WAITING_APPROVAL/UNPAID and deducts FEFO stock.
func (s *Service) ConfirmPendingOrder(ctx context.Context, p auth.Principal, orderID pgtype.UUID, in CreateOrderInput) (any, error) {
	if len(in.Items) == 0 {
		return nil, fmt.Errorf("%w: keranjang kosong", ErrInvalidInput)
	}
	isMgmt := isManagementRole(p.Role)
	if err := rejectStaffOverrides(isMgmt, in); err != nil {
		return nil, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin confirm order: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	ord, err := q.LockOrderByID(ctx, sqlc.LockOrderByIDParams{ID: orderID, TenantID: p.TenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrOrderNotFound
		}
		return nil, fmt.Errorf("lock order: %w", err)
	}
	if ord.Status != "PENDING" {
		return nil, fmt.Errorf("%w: hanya antrean PENDING yang dapat dikonfirmasi", ErrInvalidOrderState)
	}

	settings, err := q.GetAppSettingsByTenantID(ctx, p.TenantID)
	if err != nil {
		return nil, fmt.Errorf("load settings: %w", err)
	}

	in.SaveAsPending = false
	payState, err := resolvePaymentOutcome(p.Role, in, settings)
	if err != nil {
		return nil, err
	}

	custID, custRow, customPrices, err := loadCustomerContext(ctx, q, p.TenantID, in.CustomerID)
	if err != nil {
		return nil, err
	}
	if err := validateDebtCustomer(payState, custRow); err != nil {
		return nil, err
	}
	// Nota PENDING yang dibuat sebelum barang diarsipkan tetap boleh dikonfirmasi.
	lockedProds, unitsMap, err := lockAndLoadProducts(ctx, q, p.TenantID, in.Items, s.features.AuditGate, false)
	if err != nil {
		return nil, err
	}
	computed, grandTotal, totalHPP, err := priceAndDeductItems(
		ctx, q, p, settings, in.Items, lockedProds, unitsMap, custRow, customPrices, true,
	)
	if err != nil {
		return nil, err
	}

	if in.DiscountTotal > 0 && isMgmt {
		grandTotal = maxInt64(0, grandTotal-in.DiscountTotal)
	}
	applyCashApprovalLimit(isMgmt, &payState, grandTotal, settings)

	paidTotal, cashReceived, changeAmount, payMethodText, paymentStatus, err := finalizeMoneyFields(payState, grandTotal, in)
	if err != nil {
		return nil, err
	}

	cashShiftID, err := bindPaymentToOpenShift(ctx, q, p, payMethodText, paidTotal, paymentStatus, true, settings, isMgmt)
	if err != nil {
		return nil, err
	}

	if err := q.DeleteOrderItemsByOrder(ctx, sqlc.DeleteOrderItemsByOrderParams{
		TenantID: p.TenantID,
		OrderID:  ord.ID,
	}); err != nil {
		return nil, fmt.Errorf("replace order items: %w", err)
	}

	var approvedBy pgtype.UUID
	if payState.finalStatus == "PAID" && isMgmt {
		approvedBy = p.UserID
	}

	updated, err := q.UpdateOrderOnConfirm(ctx, sqlc.UpdateOrderOnConfirmParams{
		ID:            ord.ID,
		TenantID:      p.TenantID,
		Status:        payState.finalStatus,
		PaymentMethod: payMethodText,
		GrandTotal:    grandTotal,
		PaidTotal:     paidTotal,
		TotalHpp:      totalHPP,
		CashReceived:  cashReceived,
		ChangeAmount:  changeAmount,
		CashShiftID:   cashShiftID,
		ApprovedBy:    approvedBy,
		CustomerID:    custID,
		CustomerName:  custRow.Name,
		QueueLabel:    strings.TrimSpace(in.QueueLabel),
	})
	if err != nil {
		return nil, fmt.Errorf("update order on confirm: %w", err)
	}

	if err := persistOrderItemsAndPayments(ctx, q, p, updated, computed, payMethodText, paidTotal, paymentStatus, cashShiftID, approvedBy); err != nil {
		return nil, err
	}

	view, err := s.buildOrderView(ctx, q, p.TenantID, p.Role, updated)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit confirm order: %w", err)
	}
	return view, nil
}

// ApproveOrder transitions a WAITING_APPROVAL order to PAID (OWNER/MANAGER only).
func (s *Service) ApproveOrder(ctx context.Context, p auth.Principal, orderID pgtype.UUID) (any, error) {
	if !isManagementRole(p.Role) {
		return nil, ErrForbiddenStaffOverride
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin approve order: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	ord, err := q.LockOrderByID(ctx, sqlc.LockOrderByIDParams{ID: orderID, TenantID: p.TenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrOrderNotFound
		}
		return nil, fmt.Errorf("lock order: %w", err)
	}
	if ord.Status != "WAITING_APPROVAL" {
		return nil, fmt.Errorf("%w: nota bukan status Cek Mutasi/Menunggu Approval", ErrInvalidOrderState)
	}

	var cashShiftID pgtype.UUID
	cashAmount := int64(0)
	if ord.PaymentMethod.Valid && ord.PaymentMethod.String == "CASH" {
		cashAmount = maxInt64(0, ord.GrandTotal-ord.PaidTotal)
	}
	shift, shiftErr := q.LockOpenCashShiftByTenant(ctx, p.TenantID)
	switch {
	case shiftErr == nil:
		cashShiftID = shift.ID
	case errors.Is(shiftErr, pgx.ErrNoRows):
		if cashAmount > 0 {
			return nil, ErrShiftNotOpen
		}
	default:
		return nil, fmt.Errorf("lock open shift: %w", shiftErr)
	}

	updated, err := q.ApproveOrderRecord(ctx, sqlc.ApproveOrderRecordParams{
		ID:          ord.ID,
		TenantID:    p.TenantID,
		ApprovedBy:  p.UserID,
		CashShiftID: cashShiftID,
	})
	if err != nil {
		return nil, fmt.Errorf("approve order: %w", err)
	}

	if err := q.ConfirmOrderPaymentsByOrder(ctx, sqlc.ConfirmOrderPaymentsByOrderParams{
		TenantID:    p.TenantID,
		OrderID:     ord.ID,
		ApprovedBy:  p.UserID,
		CashShiftID: cashShiftID,
	}); err != nil {
		return nil, fmt.Errorf("confirm order payments: %w", err)
	}

	if cashShiftID.Valid && cashAmount > 0 {
		if err := q.AddCashShiftExpectedCash(ctx, sqlc.AddCashShiftExpectedCashParams{
			ID:           cashShiftID,
			TenantID:     p.TenantID,
			ExpectedCash: cashAmount,
		}); err != nil {
			return nil, fmt.Errorf("update shift expected cash: %w", err)
		}
	}

	view, err := s.buildOrderView(ctx, q, p.TenantID, p.Role, updated)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit approve order: %w", err)
	}
	return view, nil
}

// AddInstallmentInput represents a receivable payment against an UNPAID order.
type AddInstallmentInput struct {
	Amount        int64  `json:"amount"`
	PaymentMethod string `json:"payment_method"`
}

// VoidOrderInput represents a void/cancellation request with mandatory reason.
type VoidOrderInput struct {
	Reason string `json:"reason"`
}

// AddInstallment records a partial or full payment on an UNPAID order.
func (s *Service) AddInstallment(ctx context.Context, p auth.Principal, orderID pgtype.UUID, in AddInstallmentInput) (any, error) {
	isMgmt := isManagementRole(p.Role)
	pm := strings.ToUpper(strings.TrimSpace(in.PaymentMethod))
	if pm == "" {
		pm = "CASH"
	}
	if pm != "CASH" && pm != "QRIS" && pm != "TRANSFER" {
		return nil, fmt.Errorf("%w: metode pembayaran cicilan tidak valid", ErrInvalidInput)
	}
	if in.Amount <= 0 {
		return nil, fmt.Errorf("%w: nominal cicilan harus lebih dari 0", ErrInvalidInput)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin installment: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	ord, err := q.LockOrderByID(ctx, sqlc.LockOrderByIDParams{ID: orderID, TenantID: p.TenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrOrderNotFound
		}
		return nil, fmt.Errorf("lock order: %w", err)
	}
	if ord.Status != "UNPAID" {
		return nil, fmt.Errorf("%w: hanya nota piutang (UNPAID) yang bisa dicicil", ErrInvalidOrderState)
	}

	remaining := ord.GrandTotal - ord.PaidTotal
	if in.Amount > remaining {
		return nil, fmt.Errorf("%w: nominal melebihi sisa piutang (%d)", ErrInvalidInput, remaining)
	}

	settings, err := q.GetAppSettingsByTenantID(ctx, p.TenantID)
	if err != nil {
		return nil, fmt.Errorf("load settings: %w", err)
	}

	cashShiftID, err := bindPaymentToOpenShift(ctx, q, p, pgtype.Text{String: pm, Valid: true}, in.Amount, "CONFIRMED", true, settings, isMgmt)
	if err != nil {
		return nil, err
	}

	if _, err := q.CreateOrderPayment(ctx, sqlc.CreateOrderPaymentParams{
		TenantID:      p.TenantID,
		OrderID:       ord.ID,
		PaymentMethod: pm,
		Amount:        in.Amount,
		Status:        "CONFIRMED",
		CashShiftID:   cashShiftID,
		RecordedBy:    p.UserID,
		ApprovedBy:    p.UserID,
	}); err != nil {
		return nil, fmt.Errorf("create installment payment: %w", err)
	}

	newPaid := ord.PaidTotal + in.Amount
	nextStatus := "UNPAID"
	if newPaid >= ord.GrandTotal {
		nextStatus = "PAID"
	}

	updated, err := q.UpdateOrderPaymentProgress(ctx, sqlc.UpdateOrderPaymentProgressParams{
		ID:            ord.ID,
		TenantID:      p.TenantID,
		PaidTotal:     newPaid,
		Status:        nextStatus,
		PaymentMethod: pgtype.Text{String: pm, Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("update order payment progress: %w", err)
	}

	meta, _ := json.Marshal(map[string]any{
		"order_number":   ord.OrderNumber,
		"amount":         in.Amount,
		"payment_method": pm,
		"paid_total":     newPaid,
		"status":         nextStatus,
	})
	_, _ = q.InsertActivityLog(ctx, sqlc.InsertActivityLogParams{
		TenantID:   p.TenantID,
		ActorID:    p.UserID,
		Action:     "ORDER_INSTALLMENT",
		EntityType: "order",
		EntityID:   ord.ID.String(),
		Metadata:   meta,
	})

	view, err := s.buildOrderView(ctx, q, p.TenantID, p.Role, updated)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit installment: %w", err)
	}
	return view, nil
}

// VoidOrder cancels an order (OWNER/MANAGER only), restores FEFO batch stock & current stock, and adjusts open cash shift.
func (s *Service) VoidOrder(ctx context.Context, p auth.Principal, orderID pgtype.UUID, reason string) (any, error) {
	if !isManagementRole(p.Role) {
		return nil, ErrForbidden
	}
	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		return nil, fmt.Errorf("%w: alasan pembatalan (void) wajib diisi", ErrInvalidInput)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin void order: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	ord, err := q.LockOrderByID(ctx, sqlc.LockOrderByIDParams{ID: orderID, TenantID: p.TenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrOrderNotFound
		}
		return nil, fmt.Errorf("lock order: %w", err)
	}
	if ord.Status == "VOIDED" {
		return nil, fmt.Errorf("%w: transaksi sudah berstatus VOIDED", ErrInvalidOrderState)
	}

	prevStatus := ord.Status
	if prevStatus != "PENDING" {
		if err := restoreOrderStockOnVoid(ctx, q, p, ord.ID, cleanReason); err != nil {
			return nil, err
		}
	}

	if prevStatus == "PAID" || prevStatus == "UNPAID" {
		if err := adjustShiftsOnVoid(ctx, q, p, ord.ID, ord.OrderNumber); err != nil {
			return nil, err
		}
	}

	voided, err := q.MarkOrderVoided(ctx, sqlc.MarkOrderVoidedParams{
		ID:         ord.ID,
		TenantID:   p.TenantID,
		VoidReason: cleanReason,
		VoidedBy:   p.UserID,
	})
	if err != nil {
		return nil, fmt.Errorf("mark order voided: %w", err)
	}

	meta, _ := json.Marshal(map[string]any{
		"order_number": ord.OrderNumber,
		"prev_status":  prevStatus,
		"reason":       cleanReason,
	})
	_, _ = q.InsertActivityLog(ctx, sqlc.InsertActivityLogParams{
		TenantID:   p.TenantID,
		ActorID:    p.UserID,
		Action:     "ORDER_VOIDED",
		EntityType: "order",
		EntityID:   ord.ID.String(),
		Metadata:   meta,
	})

	view, err := s.buildOrderView(ctx, q, p.TenantID, p.Role, voided)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit void order: %w", err)
	}
	return view, nil
}

func adjustShiftsOnVoid(ctx context.Context, q *sqlc.Queries, p auth.Principal, orderID pgtype.UUID, orderNumber string) error {
	cashByShift, err := q.SumOrderCashPaymentsByShift(ctx, sqlc.SumOrderCashPaymentsByShiftParams{
		TenantID: p.TenantID,
		OrderID:  orderID,
	})
	if err != nil {
		return fmt.Errorf("sum order cash payments for void: %w", err)
	}
	for _, row := range cashByShift {
		if !row.CashShiftID.Valid || row.Total <= 0 {
			continue
		}
		sh, err := q.LockShiftByID(ctx, sqlc.LockShiftByIDParams{ID: row.CashShiftID, TenantID: p.TenantID})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("shift %s untuk void tidak ditemukan", row.CashShiftID.String())
			}
			return fmt.Errorf("lock shift for void: %w", err)
		}
		if sh.Status == "OPEN" {
			if err := q.AddCashShiftExpectedCash(ctx, sqlc.AddCashShiftExpectedCashParams{
				ID:           sh.ID,
				TenantID:     p.TenantID,
				ExpectedCash: -row.Total,
			}); err != nil {
				return fmt.Errorf("adjust open shift expected cash: %w", err)
			}
			continue
		}
		adjusted, err := q.AdjustClosedShiftForVoid(ctx, sqlc.AdjustClosedShiftForVoidParams{
			ID:           sh.ID,
			TenantID:     p.TenantID,
			ExpectedCash: row.Total,
		})
		if err != nil {
			return fmt.Errorf("adjust closed shift after void: %w", err)
		}
		meta, _ := json.Marshal(map[string]any{
			"order_id":      orderID.String(),
			"order_number":  orderNumber,
			"amount":        row.Total,
			"expected_cash": adjusted.ExpectedCash,
			"variance":      adjusted.Variance.Int64,
		})
		_, _ = q.InsertActivityLog(ctx, sqlc.InsertActivityLogParams{
			TenantID:   p.TenantID,
			ActorID:    p.UserID,
			Action:     "SHIFT_CLOSED_VOID_ADJUSTMENT",
			EntityType: "cash_shift",
			EntityID:   sh.ID.String(),
			Metadata:   meta,
		})
	}
	return nil
}

func restoreOrderStockOnVoid(ctx context.Context, q *sqlc.Queries, p auth.Principal, orderID pgtype.UUID, reason string) error {
	items, err := q.ListOrderItemsByOrder(ctx, sqlc.ListOrderItemsByOrderParams{
		TenantID: p.TenantID,
		OrderID:  orderID,
	})
	if err != nil {
		return fmt.Errorf("list order items for void: %w", err)
	}
	batchAllocs, err := q.ListOrderItemBatchesForOrder(ctx, sqlc.ListOrderItemBatchesForOrderParams{
		TenantID: p.TenantID,
		OrderID:  orderID,
	})
	if err != nil {
		return fmt.Errorf("list order item batches for void: %w", err)
	}

	restoredByItem := make(map[string]bool)
	for _, b := range batchAllocs {
		restoredByItem[b.OrderItemID.String()] = true
		if err := q.RestoreProductBatchRemainingQty(ctx, sqlc.RestoreProductBatchRemainingQtyParams{
			TenantID:     p.TenantID,
			ID:           b.BatchID,
			RemainingQty: b.QtyBase,
		}); err != nil {
			return fmt.Errorf("restore batch qty: %w", err)
		}
		_, _ = q.InsertStockMovement(ctx, sqlc.InsertStockMovementParams{
			TenantID:     p.TenantID,
			ProductID:    b.ProductID,
			BatchID:      pgtype.UUID{Bytes: b.BatchID.Bytes, Valid: true},
			MovementType: "VOID_IN",
			QtyDelta:     b.QtyBase,
			UnitCost:     b.UnitCost,
			ReferenceID:  pgtype.UUID{Bytes: orderID.Bytes, Valid: true},
			Reason:       reason,
			CreatedBy:    p.UserID,
		})
	}

	deltaByProduct := make(map[string]float64)
	prodUUIDs := make(map[string]pgtype.UUID)
	for _, it := range items {
		baseQty := roundQty3(db.FloatFromNumeric(it.Qty) * db.FloatFromNumeric(it.ConversionQty))
		pidStr := it.ProductID.String()
		deltaByProduct[pidStr] = roundQty3(deltaByProduct[pidStr] + baseQty)
		prodUUIDs[pidStr] = it.ProductID

		if !restoredByItem[it.ID.String()] && baseQty > 0 {
			conv := db.FloatFromNumeric(it.ConversionQty)
			unitBaseCost := 0.0
			if conv > 0 && it.UnitHpp > 0 {
				unitBaseCost = float64(it.UnitHpp) / conv
			}
			_, _ = q.InsertStockMovement(ctx, sqlc.InsertStockMovementParams{
				TenantID:     p.TenantID,
				ProductID:    it.ProductID,
				MovementType: "VOID_IN",
				QtyDelta:     db.NumericFromFloat(baseQty, 3),
				UnitCost:     db.NumericFromFloat(unitBaseCost, 4),
				ReferenceID:  pgtype.UUID{Bytes: orderID.Bytes, Valid: true},
				Reason:       reason,
				CreatedBy:    p.UserID,
			})
		}
	}

	for pidStr, addQty := range deltaByProduct {
		if addQty <= 0 {
			continue
		}
		prod, err := q.LockProductByID(ctx, sqlc.LockProductByIDParams{
			ID:       prodUUIDs[pidStr],
			TenantID: p.TenantID,
		})
		if err != nil {
			return fmt.Errorf("lock product for void: %w", err)
		}
		nextStock := roundQty3(db.FloatFromNumeric(prod.CurrentStock) + addQty)
		if _, err := q.UpdateProductStockAndCost(ctx, sqlc.UpdateProductStockAndCostParams{
			ID:           prod.ID,
			TenantID:     p.TenantID,
			CurrentStock: db.NumericFromFloat(nextStock, 3),
			CostPrice:    prod.CostPrice,
		}); err != nil {
			return fmt.Errorf("restore product stock: %w", err)
		}
	}
	return nil
}

const (
	// DefaultOrdersLimit is the default maximum number of latest orders returned by ListOrders.
	DefaultOrdersLimit = 200
	// MaxOrdersLimit is the hard upper bound enforced for ListOrders.
	MaxOrdersLimit = 500
)

// NormalizeOrdersLimit clamps an orders query limit to [1, MaxOrdersLimit],
// falling back to DefaultOrdersLimit when limit <= 0.
func NormalizeOrdersLimit(limit int) int32 {
	if limit <= 0 {
		return DefaultOrdersLimit
	}
	if limit > MaxOrdersLimit {
		return MaxOrdersLimit
	}
	return int32(limit)
}

func resolveOrdersLimit(limit []int) int32 {
	if len(limit) == 0 {
		return DefaultOrdersLimit
	}
	return NormalizeOrdersLimit(limit[0])
}

// ListOrders returns tenant orders (with optional status filter and limit, defaulting to 200 latest and capped at 500),
// role-redacted HPP, and strong ETag.
func (s *Service) ListOrders(ctx context.Context, tenantID pgtype.UUID, role, statusFilter string, limit ...int) ([]any, string, error) {
	resolvedLimit := resolveOrdersLimit(limit)
	var rawOrders []sqlc.Order
	var err error
	if st := strings.ToUpper(strings.TrimSpace(statusFilter)); st != "" {
		rawOrders, err = s.queries.ListOrdersByTenantAndStatus(ctx, sqlc.ListOrdersByTenantAndStatusParams{
			TenantID: tenantID,
			Status:   st,
			Limit:    resolvedLimit,
		})
	} else {
		rawOrders, err = s.queries.ListOrdersByTenant(ctx, sqlc.ListOrdersByTenantParams{
			TenantID: tenantID,
			Limit:    resolvedLimit,
		})
	}
	if err != nil {
		return nil, "", fmt.Errorf("list orders: %w", err)
	}

	isMgmt := isManagementRole(role)
	out := make([]any, 0, len(rawOrders))
	if len(rawOrders) > 0 {
		orderIDs := make([]pgtype.UUID, len(rawOrders))
		for i, o := range rawOrders {
			orderIDs[i] = o.ID
		}

		allItems, err := s.queries.ListOrderItemsByOrderIDs(ctx, sqlc.ListOrderItemsByOrderIDsParams{
			TenantID: tenantID,
			Column2:  orderIDs,
		})
		if err != nil {
			return nil, "", fmt.Errorf("list order items: %w", err)
		}
		itemsByOrder := make(map[string][]sqlc.OrderItem, len(rawOrders))
		for _, it := range allItems {
			oid := it.OrderID.String()
			itemsByOrder[oid] = append(itemsByOrder[oid], it)
		}

		batchesByItem := make(map[string][]ItemBatchView)
		if isMgmt {
			allBatches, err := s.queries.ListOrderItemBatchesByOrderIDs(ctx, sqlc.ListOrderItemBatchesByOrderIDsParams{
				TenantID: tenantID,
				Column2:  orderIDs,
			})
			if err != nil {
				return nil, "", fmt.Errorf("list order item batches: %w", err)
			}
			for _, b := range allBatches {
				iid := b.OrderItemID.String()
				batchesByItem[iid] = append(batchesByItem[iid], ItemBatchView{
					BatchCode: b.BatchCode,
					QtyBase:   db.FloatFromNumeric(b.QtyBase),
					UnitCost:  db.FloatFromNumeric(b.UnitCost),
				})
			}
		}

		for _, o := range rawOrders {
			out = append(out, assembleOrderView(isMgmt, o, itemsByOrder[o.ID.String()], batchesByItem))
		}
	}

	etag, err := s.OrdersETag(ctx, tenantID, role, statusFilter, int(resolvedLimit))
	if err != nil {
		return nil, "", err
	}
	return out, etag, nil
}

// OrdersETag derives a stable ETag from tenant order aggregates (counts, money sums,
// status breakdown, latest ordered/voided timestamps) and resolved limit in one cheap query,
// instead of hashing the full response payload.
func (s *Service) OrdersETag(ctx context.Context, tenantID pgtype.UUID, role, statusFilter string, limit ...int) (string, error) {
	resolvedLimit := resolveOrdersLimit(limit)
	st := strings.ToUpper(strings.TrimSpace(statusFilter))
	fp, err := s.queries.GetOrdersFingerprintByTenant(ctx, sqlc.GetOrdersFingerprintByTenantParams{
		TenantID: tenantID,
		Column2:  st,
	})
	if err != nil {
		return "", fmt.Errorf("orders fingerprint: %w", err)
	}

	// MaxOrderedAt / MaxVoidedAt scan into interface{}; stringify defensively so any
	// underlying type (time.Time, nil, string, ...) is safe without a type assertion.
	maxOrdered := fmt.Sprintf("%v", fp.MaxOrderedAt)
	maxVoided := fmt.Sprintf("%v", fp.MaxVoidedAt)

	// Role is part of the fingerprint because the management view exposes HPP and
	// per-batch allocations that the staff view redacts.
	viewScope := "staff"
	if isManagementRole(role) {
		viewScope = "mgmt"
	}

	payload := fmt.Sprintf(
		"n=%d|oa=%s|va=%s|gt=%d|pt=%d|paid=%d|wa=%d|unpaid=%d|pending=%d|voided=%d|view=%s|filter=%s|limit=%d",
		fp.OrderCount, maxOrdered, maxVoided,
		fp.SumGrandTotal, fp.SumPaidTotal,
		fp.PaidCount, fp.WaitingApprovalCount, fp.UnpaidCount,
		fp.PendingCount, fp.VoidedCount, viewScope, st, resolvedLimit,
	)
	sum := sha256.Sum256([]byte(payload))
	return `"` + hex.EncodeToString(sum[:12]) + `"`, nil
}

// GetOrderQRIS computes the dynamic EMVCo QRIS payload for an order's remaining amount.
func (s *Service) GetOrderQRIS(ctx context.Context, tenantID, orderID pgtype.UUID) (QRISResponse, error) {
	ord, err := s.queries.GetOrderByID(ctx, sqlc.GetOrderByIDParams{ID: orderID, TenantID: tenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return QRISResponse{}, ErrOrderNotFound
		}
		return QRISResponse{}, fmt.Errorf("get order: %w", err)
	}
	amount := ord.GrandTotal - ord.PaidTotal
	if amount <= 0 {
		amount = ord.GrandTotal
	}
	if amount <= 0 {
		return QRISResponse{}, errors.New("nominal tagihan QRIS harus > 0")
	}

	settings, err := s.queries.GetAppSettingsByTenantID(ctx, tenantID)
	if err != nil {
		return QRISResponse{}, fmt.Errorf("load settings for qris: %w", err)
	}
	staticPayload := strings.TrimSpace(settings.QrisStaticPayload)
	if staticPayload == "" {
		return QRISResponse{}, ErrQrisNotConfigured
	}
	dynamicPayload, err := qris.GenerateDynamicQRIS(staticPayload, amount)
	if err != nil {
		return QRISResponse{}, err
	}
	meta := qris.ExtractMeta(dynamicPayload)
	return QRISResponse{
		OrderID:      ord.ID.String(),
		OrderNumber:  ord.OrderNumber,
		Amount:       amount,
		Payload:      dynamicPayload,
		MerchantName: meta.MerchantName,
		NMID:         meta.NMID,
	}, nil
}

type paymentOutcome struct {
	finalStatus   string
	paymentMethod string
	dpAmount      int64
}

func resolvePaymentOutcome(role string, in CreateOrderInput, settings sqlc.AppSetting) (paymentOutcome, error) {
	if in.SaveAsPending || strings.EqualFold(in.PayMethod, "PENDING") {
		return paymentOutcome{finalStatus: "PENDING"}, nil
	}

	pm := strings.ToUpper(strings.TrimSpace(in.PayMethod))
	if pm == "" {
		pm = "CASH"
	}
	if pm != "CASH" && pm != "QRIS" && pm != "TRANSFER" && pm != "UNPAID" {
		return paymentOutcome{}, fmt.Errorf("%w: metode bayar %q tidak dikenal", ErrInvalidInput, pm)
	}
	if pm == "UNPAID" {
		if in.DPAmount < 0 {
			return paymentOutcome{}, fmt.Errorf("%w: DP tidak boleh negatif", ErrInvalidInput)
		}
		dpMeth := strings.ToUpper(strings.TrimSpace(in.DPMethod))
		if dpMeth == "" {
			dpMeth = "CASH"
		}
		return paymentOutcome{finalStatus: "UNPAID", paymentMethod: dpMeth, dpAmount: in.DPAmount}, nil
	}

	if isManagementRole(role) {
		if in.ForceVerify {
			return paymentOutcome{finalStatus: "WAITING_APPROVAL", paymentMethod: pm}, nil
		}
		return paymentOutcome{finalStatus: "PAID", paymentMethod: pm}, nil
	}

	// STAFF payment mode rules
	switch settings.StaffPaymentMode {
	case "APPROVAL_ONLY":
		return paymentOutcome{finalStatus: "WAITING_APPROVAL", paymentMethod: pm}, nil
	case "DIRECT_PAY":
		if in.ForceVerify {
			return paymentOutcome{finalStatus: "WAITING_APPROVAL", paymentMethod: pm}, nil
		}
		return paymentOutcome{finalStatus: "PAID", paymentMethod: pm}, nil
	default: // HYBRID
		if pm == "TRANSFER" || (pm == "QRIS" && in.ForceVerify) {
			return paymentOutcome{finalStatus: "WAITING_APPROVAL", paymentMethod: pm}, nil
		}
		return paymentOutcome{finalStatus: "PAID", paymentMethod: pm}, nil
	}
}

func rejectStaffOverrides(isMgmt bool, in CreateOrderInput) error {
	if isMgmt {
		return nil
	}
	if in.DiscountTotal > 0 {
		return ErrForbiddenStaffOverride
	}
	for _, it := range in.Items {
		if it.ManualPriceOverride != nil {
			return ErrForbiddenStaffOverride
		}
	}
	return nil
}

func applyCashApprovalLimit(isMgmt bool, payState *paymentOutcome, grandTotal int64, settings sqlc.AppSetting) {
	if !isMgmt && payState.finalStatus == "PAID" && payState.paymentMethod == "CASH" &&
		settings.StaffPaymentMode == "HYBRID" && settings.StaffCashApprovalLimit > 0 &&
		grandTotal > settings.StaffCashApprovalLimit {
		payState.finalStatus = "WAITING_APPROVAL"
	}
}

// validateDebtCustomer menegakkan AUD-15: transaksi hutang (UNPAID/DP) hanya boleh
// untuk pelanggan bernama yang punya nomor HP valid (min. 10 digit).
func validateDebtCustomer(pay paymentOutcome, c sqlc.Customer) error {
	if pay.finalStatus != "UNPAID" {
		return nil
	}
	name := strings.TrimSpace(c.Name)
	phoneDigits := 0
	for _, r := range c.PhoneWa {
		if r >= '0' && r <= '9' {
			phoneDigits++
		}
	}
	if c.IsDefault || name == "" || name == "Pembeli Umum" || phoneDigits < 10 {
		return ErrCustomerIdentityNeeded
	}
	return nil
}

func loadCustomerContext(ctx context.Context, q *sqlc.Queries, tenantID pgtype.UUID, rawCustID string) (pgtype.UUID, sqlc.Customer, map[string]int64, error) {
	customPrices := make(map[string]int64)
	var custRow sqlc.Customer
	if strings.TrimSpace(rawCustID) != "" {
		cid, err := db.ParseUUID(strings.TrimSpace(rawCustID))
		if err != nil {
			return pgtype.UUID{}, sqlc.Customer{}, nil, fmt.Errorf("%w: customer_id tidak valid", ErrInvalidInput)
		}
		c, err := q.GetCustomerByID(ctx, sqlc.GetCustomerByIDParams{ID: cid, TenantID: tenantID})
		if err != nil {
			return pgtype.UUID{}, sqlc.Customer{}, nil, fmt.Errorf("%w: pelanggan tidak ditemukan", ErrInvalidInput)
		}
		custRow = c
	} else {
		list, err := q.ListCustomersByTenant(ctx, tenantID)
		if err == nil && len(list) > 0 {
			custRow = list[0]
		} else {
			custRow = sqlc.Customer{Name: "Pembeli Umum", DefaultTier: "RETAIL", IsDefault: true}
		}
	}

	if custRow.ID.Valid {
		rows, err := q.ListCustomerPricesByTenant(ctx, tenantID)
		if err == nil {
			for _, r := range rows {
				if r.CustomerID == custRow.ID {
					customPrices[r.ProductID.String()+":"+r.UnitName] = r.CustomPrice
				}
			}
		}
	}
	return custRow.ID, custRow, customPrices, nil
}

func lockAndLoadProducts(ctx context.Context, q *sqlc.Queries, tenantID pgtype.UUID, items []CreateOrderItemInput, enforceAudit, enforceActive bool) (map[string]sqlc.Product, map[string][]sqlc.ProductUnit, error) {
	uniqueIDs := make([]string, 0, len(items))
	seen := make(map[string]struct{})
	for _, it := range items {
		pid := strings.TrimSpace(it.ProductID)
		if _, err := db.ParseUUID(pid); err != nil {
			return nil, nil, fmt.Errorf("%w: product_id %q tidak valid", ErrInvalidInput, pid)
		}
		if _, ok := seen[pid]; !ok {
			seen[pid] = struct{}{}
			uniqueIDs = append(uniqueIDs, pid)
		}
	}
	// Ascending deterministic lock order eliminates multi-cashier deadlocks.
	sort.Strings(uniqueIDs)

	locked := make(map[string]sqlc.Product, len(uniqueIDs))
	unitsMap := make(map[string][]sqlc.ProductUnit, len(uniqueIDs))
	for _, pidStr := range uniqueIDs {
		prod, units, err := lockProductWithUnits(ctx, q, tenantID, pidStr, enforceAudit, enforceActive)
		if err != nil {
			return nil, nil, err
		}
		locked[pidStr] = prod
		unitsMap[pidStr] = units
	}
	return locked, unitsMap, nil
}

// lockProductWithUnits mengunci satu produk beserta unitnya lalu menegakkan
// invarian stok: AUD-14 (barang arsip) dan Cek Cepat (barang belum dicek).
func lockProductWithUnits(ctx context.Context, q *sqlc.Queries, tenantID pgtype.UUID, pidStr string, enforceAudit, enforceActive bool) (sqlc.Product, []sqlc.ProductUnit, error) {
	pid, _ := db.ParseUUID(pidStr)
	prod, err := q.LockProductByID(ctx, sqlc.LockProductByIDParams{ID: pid, TenantID: tenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return sqlc.Product{}, nil, fmt.Errorf("%w: barang tidak ditemukan", ErrInvalidInput)
		}
		return sqlc.Product{}, nil, fmt.Errorf("lock product %s: %w", pidStr, err)
	}
	// AUD-14: barang arsip tidak boleh masuk order penjualan baru.
	if enforceActive && !prod.IsActive {
		return sqlc.Product{}, nil, fmt.Errorf("%w: %s", ErrProductArchived, prod.Name)
	}
	units, err := q.ListProductUnitsByProduct(ctx, sqlc.ListProductUnitsByProductParams{
		TenantID:  tenantID,
		ProductID: pid,
	})
	if err != nil {
		return sqlc.Product{}, nil, fmt.Errorf("load product units: %w", err)
	}
	// Cegah checkout/konfirmasi QR & POS untuk barang yang belum dicek
	// (is_audited=false) supaya transaksi tertahan sampai Cek Cepat selesai.
	// Hanya aktif bila gate AuditGate dinyalakan (default off = fail-open).
	if enforceAudit && !prod.IsAudited {
		return sqlc.Product{}, nil, fmt.Errorf("%w: %s", ErrProductNotAudited, prod.Name)
	}
	return prod, units, nil
}

type computedOrderItem struct {
	productID   pgtype.UUID
	sku         string
	name        string
	unitName    string
	conversion  float64
	qty         float64
	unitPrice   int64
	priceReason string
	unitHPP     int64
	lineTotal   int64
	batches     []allocatedBatch
}

type allocatedBatch struct {
	batchID   pgtype.UUID
	batchCode string
	qtyBase   float64
	unitCost  float64
}

func priceAndDeductItems(
	ctx context.Context,
	q *sqlc.Queries,
	p auth.Principal,
	settings sqlc.AppSetting,
	items []CreateOrderItemInput,
	locked map[string]sqlc.Product,
	unitsMap map[string][]sqlc.ProductUnit,
	cust sqlc.Customer,
	customPrices map[string]int64,
	deductStock bool,
) ([]computedOrderItem, int64, int64, error) {
	computed := make([]computedOrderItem, 0, len(items))
	var grandTotal, totalHPP int64

	for _, it := range items {
		if it.Qty <= 0 {
			return nil, 0, 0, fmt.Errorf("%w: jumlah barang harus > 0", ErrInvalidInput)
		}
		qty := roundQty3(it.Qty)
		pidStr := strings.TrimSpace(it.ProductID)
		prod := locked[pidStr]
		units := unitsMap[pidStr]

		var unitObj *sqlc.ProductUnit
		reqUnit := strings.ToUpper(strings.TrimSpace(it.Unit))
		for i := range units {
			if strings.EqualFold(units[i].UnitName, reqUnit) {
				unitObj = &units[i]
				break
			}
		}
		if unitObj == nil && len(units) > 0 {
			unitObj = &units[0]
		}
		if unitObj == nil {
			return nil, 0, 0, fmt.Errorf("%w: barang %s tidak memiliki satuan jual", ErrInvalidInput, prod.Name)
		}

		conv := db.FloatFromNumeric(unitObj.ConversionQty)
		unitPrice, reason := resolveServerUnitPrice(*unitObj, prod.ID.String(), qty, cust, customPrices, it.ManualPriceOverride)
		lineTotal := int64(math.Round(qty * float64(unitPrice)))

		baseCost := db.FloatFromNumeric(prod.CostPrice)
		unitHPP := int64(math.Round(baseCost * conv))
		var allocs []allocatedBatch

		if deductStock {
			neededBase := roundQty3(qty * conv)
			if prod.TrackExpiry {
				batches, err := q.LockSellableBatchesFEFO(ctx, sqlc.LockSellableBatchesFEFOParams{
					TenantID:  p.TenantID,
					ProductID: prod.ID,
				})
				if err != nil {
					return nil, 0, 0, fmt.Errorf("lock fefo batches: %w", err)
				}
				if pref := strings.TrimSpace(it.PreferredBatchCode); pref != "" {
					sort.SliceStable(batches, func(i, j int) bool {
						return strings.EqualFold(batches[i].BatchCode, pref) && !strings.EqualFold(batches[j].BatchCode, pref)
					})
				}

				remNeed := neededBase
				var lineCostSum float64
				for _, b := range batches {
					if remNeed <= 0.0001 {
						break
					}
					remBatch := db.FloatFromNumeric(b.RemainingQty)
					if remBatch <= 0 {
						continue
					}
					take := remNeed
					if remBatch < take {
						take = remBatch
					}
					take = roundQty3(take)
					nextBatchRem := roundQty3(remBatch - take)
					if _, err := q.UpdateProductBatchRemaining(ctx, sqlc.UpdateProductBatchRemainingParams{
						ID:           b.ID,
						TenantID:     p.TenantID,
						ProductID:    prod.ID,
						RemainingQty: db.NumericFromFloat(nextBatchRem, 3),
					}); err != nil {
						return nil, 0, 0, fmt.Errorf("deduct batch %s: %w", b.BatchCode, err)
					}

					bCost := db.FloatFromNumeric(b.UnitCost)
					if bCost <= 0 {
						bCost = baseCost
					}
					_, _ = q.InsertStockMovement(ctx, sqlc.InsertStockMovementParams{
						TenantID:     p.TenantID,
						ProductID:    prod.ID,
						BatchID:      b.ID,
						MovementType: "SALE_OUT",
						QtyDelta:     db.NumericFromFloat(-take, 3),
						UnitCost:     db.NumericFromFloat(bCost, 4),
						Reason:       "Penjualan kasir",
						CreatedBy:    p.UserID,
					})
					allocs = append(allocs, allocatedBatch{
						batchID:   b.ID,
						batchCode: b.BatchCode,
						qtyBase:   take,
						unitCost:  bCost,
					})
					lineCostSum += take * bCost
					remNeed = roundQty3(remNeed - take)
				}

				if remNeed > 0.0001 && !settings.FeatureAllowNegativeStock {
					return nil, 0, 0, fmt.Errorf("%w: stok %s tersisa %.2f %s", ErrInsufficientStock, prod.Name, db.FloatFromNumeric(prod.CurrentStock), prod.BaseUnit)
				}
				if neededBase > 0 && lineCostSum > 0 {
					unitHPP = int64(math.Round((lineCostSum / neededBase) * conv))
				}
			} else {
				curStock := db.FloatFromNumeric(prod.CurrentStock)
				if curStock < neededBase && !settings.FeatureAllowNegativeStock {
					return nil, 0, 0, fmt.Errorf("%w: stok %s tersisa %.2f %s", ErrInsufficientStock, prod.Name, curStock, prod.BaseUnit)
				}
				_, _ = q.InsertStockMovement(ctx, sqlc.InsertStockMovementParams{
					TenantID:     p.TenantID,
					ProductID:    prod.ID,
					MovementType: "SALE_OUT",
					QtyDelta:     db.NumericFromFloat(-neededBase, 3),
					UnitCost:     db.NumericFromFloat(baseCost, 4),
					Reason:       "Penjualan kasir",
					CreatedBy:    p.UserID,
				})
			}

			nextStock := roundQty3(db.FloatFromNumeric(prod.CurrentStock) - neededBase)
			if !settings.FeatureAllowNegativeStock && nextStock < 0 {
				nextStock = 0
			}
			prod.CurrentStock = db.NumericFromFloat(nextStock, 3)
			locked[pidStr] = prod
			if _, err := q.UpdateProductStockAndCost(ctx, sqlc.UpdateProductStockAndCostParams{
				ID:           prod.ID,
				TenantID:     p.TenantID,
				CurrentStock: prod.CurrentStock,
				CostPrice:    prod.CostPrice,
			}); err != nil {
				return nil, 0, 0, fmt.Errorf("update product stock: %w", err)
			}
		}

		grandTotal += lineTotal
		totalHPP += int64(math.Round(qty * float64(unitHPP)))
		computed = append(computed, computedOrderItem{
			productID:   prod.ID,
			sku:         prod.Sku,
			name:        prod.Name,
			unitName:    unitObj.UnitName,
			conversion:  conv,
			qty:         qty,
			unitPrice:   unitPrice,
			priceReason: reason,
			unitHPP:     unitHPP,
			lineTotal:   lineTotal,
			batches:     allocs,
		})
	}

	return computed, grandTotal, totalHPP, nil
}

func resolveServerUnitPrice(unit sqlc.ProductUnit, prodID string, qty float64, cust sqlc.Customer, customPrices map[string]int64, manualOverride *int64) (int64, string) {
	if manualOverride != nil && *manualOverride > 0 {
		return *manualOverride, "Harga Manual Owner"
	}
	if cp, ok := customPrices[prodID+":"+unit.UnitName]; ok && cp > 0 {
		return cp, "Harga Khusus"
	}
	retail := unit.RetailPrice
	if cust.PriceMarkupPct != 0 && retail > 0 {
		raw := float64(retail) * (1.0 + float64(cust.PriceMarkupPct)/100.0)
		adjusted := int64(math.Round(raw))
		if retail >= 1000 {
			adjusted = int64(math.Round(raw/100.0)) * 100
		}
		if cust.PriceMarkupPct > 0 {
			return adjusted, fmt.Sprintf("+%d%% %s", cust.PriceMarkupPct, cust.Name)
		}
		return adjusted, fmt.Sprintf("%d%% %s", cust.PriceMarkupPct, cust.Name)
	}
	if unit.WholesalePrice.Valid && unit.WholesalePrice.Int64 > 0 && unit.WholesalePrice.Int64 < retail {
		if cust.DefaultTier == "WHOLESALE" {
			return unit.WholesalePrice.Int64, "Harga Langganan"
		}
		if unit.WholesaleMinQty.Valid && qty >= db.FloatFromNumeric(unit.WholesaleMinQty) {
			return unit.WholesalePrice.Int64, fmt.Sprintf("Grosir >= %g", db.FloatFromNumeric(unit.WholesaleMinQty))
		}
	}
	return retail, ""
}

func finalizeMoneyFields(payState paymentOutcome, grandTotal int64, in CreateOrderInput) (paidTotal, cashReceived, changeAmount int64, payMethod pgtype.Text, paymentStatus string, err error) {
	if payState.finalStatus == "PENDING" {
		return 0, 0, 0, pgtype.Text{Valid: false}, "", nil
	}

	payMethod = pgtype.Text{String: payState.paymentMethod, Valid: payState.paymentMethod != ""}
	if payState.finalStatus == "UNPAID" {
		if payState.dpAmount >= grandTotal && grandTotal > 0 {
			return 0, 0, 0, pgtype.Text{}, "", fmt.Errorf("%w: nominal DP sudah penuh, pilih metode lunas", ErrInvalidInput)
		}
		if payState.dpAmount > 0 {
			return payState.dpAmount, payState.dpAmount, 0, payMethod, "CONFIRMED", nil
		}
		return 0, 0, 0, pgtype.Text{Valid: false}, "", nil
	}

	if payState.finalStatus == "WAITING_APPROVAL" {
		return 0, in.CashReceived, 0, payMethod, "PENDING_APPROVAL", nil
	}

	// PAID
	if payState.paymentMethod == "CASH" {
		recv := in.CashReceived
		if recv <= 0 {
			recv = grandTotal
		}
		if recv < grandTotal {
			return 0, 0, 0, pgtype.Text{}, "", fmt.Errorf("%w: uang tunai kurang dari total belanja", ErrInvalidInput)
		}
		return grandTotal, recv, recv - grandTotal, payMethod, "CONFIRMED", nil
	}
	return grandTotal, 0, 0, payMethod, "CONFIRMED", nil
}

func bindPaymentToOpenShift(
	ctx context.Context,
	q *sqlc.Queries,
	p auth.Principal,
	payMethod pgtype.Text,
	paidTotal int64,
	paymentStatus string,
	requireStaffCash bool,
	settings sqlc.AppSetting,
	isMgmt bool,
) (pgtype.UUID, error) {
	var shiftID pgtype.UUID
	if !payMethod.Valid || paidTotal <= 0 || paymentStatus != "CONFIRMED" {
		return shiftID, nil
	}

	shift, err := q.LockOpenCashShiftByTenant(ctx, p.TenantID)
	if err == nil {
		if payMethod.String == "CASH" {
			return shift.ID, addExpectedCashOnShift(ctx, q, p.TenantID, shift.ID, paidTotal)
		}
		return shift.ID, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, fmt.Errorf("lock open shift: %w", err)
	}
	if shouldRequireStaffCashShift(payMethod.String, requireStaffCash, settings, isMgmt) {
		return pgtype.UUID{}, ErrShiftNotOpen
	}
	return shiftID, nil
}

func shouldRequireStaffCashShift(payMethod string, requireStaffCash bool, settings sqlc.AppSetting, isMgmt bool) bool {
	return payMethod == "CASH" && !isMgmt && requireStaffCash && settings.FeatureBlindCashShift
}

func addExpectedCashOnShift(ctx context.Context, q *sqlc.Queries, tenantID, shiftID pgtype.UUID, amount int64) error {
	if err := q.AddCashShiftExpectedCash(ctx, sqlc.AddCashShiftExpectedCashParams{
		ID:           shiftID,
		TenantID:     tenantID,
		ExpectedCash: amount,
	}); err != nil {
		return fmt.Errorf("update shift expected cash: %w", err)
	}
	return nil
}

func persistOrderItemsAndPayments(
	ctx context.Context,
	q *sqlc.Queries,
	p auth.Principal,
	ord sqlc.Order,
	computed []computedOrderItem,
	payMethod pgtype.Text,
	paidTotal int64,
	paymentStatus string,
	cashShiftID pgtype.UUID,
	approvedBy pgtype.UUID,
) error {
	for _, it := range computed {
		oi, err := q.CreateOrderItem(ctx, sqlc.CreateOrderItemParams{
			TenantID:      p.TenantID,
			OrderID:       ord.ID,
			ProductID:     it.productID,
			Sku:           it.sku,
			Name:          it.name,
			UnitName:      it.unitName,
			ConversionQty: db.NumericFromFloat(it.conversion, 3),
			Qty:           db.NumericFromFloat(it.qty, 3),
			UnitPrice:     it.unitPrice,
			PriceReason:   it.priceReason,
			UnitHpp:       it.unitHPP,
			LineTotal:     it.lineTotal,
		})
		if err != nil {
			return fmt.Errorf("insert order item: %w", err)
		}
		for _, ab := range it.batches {
			if _, err := q.CreateOrderItemBatch(ctx, sqlc.CreateOrderItemBatchParams{
				TenantID:    p.TenantID,
				OrderItemID: oi.ID,
				BatchID:     ab.batchID,
				BatchCode:   ab.batchCode,
				QtyBase:     db.NumericFromFloat(ab.qtyBase, 3),
				UnitCost:    db.NumericFromFloat(ab.unitCost, 4),
			}); err != nil {
				return fmt.Errorf("insert order item batch: %w", err)
			}
		}
	}

	if ord.Status != "PENDING" && payMethod.Valid && (paidTotal > 0 || paymentStatus == "PENDING_APPROVAL") {
		amt := paidTotal
		if amt <= 0 {
			amt = ord.GrandTotal
		}
		if _, err := q.CreateOrderPayment(ctx, sqlc.CreateOrderPaymentParams{
			TenantID:      p.TenantID,
			OrderID:       ord.ID,
			PaymentMethod: payMethod.String,
			Amount:        amt,
			Status:        paymentStatus,
			CashShiftID:   cashShiftID,
			RecordedBy:    p.UserID,
			ApprovedBy:    approvedBy,
		}); err != nil {
			return fmt.Errorf("insert order payment: %w", err)
		}
	}
	return nil
}

func (s *Service) buildOrderView(ctx context.Context, q *sqlc.Queries, tenantID pgtype.UUID, role string, ord sqlc.Order) (any, error) {
	items, err := q.ListOrderItemsByOrder(ctx, sqlc.ListOrderItemsByOrderParams{
		TenantID: tenantID,
		OrderID:  ord.ID,
	})
	if err != nil {
		return nil, fmt.Errorf("list order items: %w", err)
	}
	isMgmt := isManagementRole(role)
	batchesByItem := make(map[string][]ItemBatchView)
	if isMgmt {
		batchAllocs, err := q.ListOrderItemBatchesForOrder(ctx, sqlc.ListOrderItemBatchesForOrderParams{
			TenantID: tenantID,
			OrderID:  ord.ID,
		})
		if err != nil {
			return nil, fmt.Errorf("list order item batches: %w", err)
		}
		for _, b := range batchAllocs {
			iid := b.OrderItemID.String()
			batchesByItem[iid] = append(batchesByItem[iid], ItemBatchView{
				BatchCode: b.BatchCode,
				QtyBase:   db.FloatFromNumeric(b.QtyBase),
				UnitCost:  db.FloatFromNumeric(b.UnitCost),
			})
		}
	}
	return assembleOrderView(isMgmt, ord, items, batchesByItem), nil
}

func assembleOrderView(isMgmt bool, o sqlc.Order, items []sqlc.OrderItem, batchesByItem map[string][]ItemBatchView) any {
	var pm *string
	if o.PaymentMethod.Valid && o.PaymentMethod.String != "" {
		v := o.PaymentMethod.String
		pm = &v
	}
	var voidAt *string
	if o.VoidedAt.Valid {
		s := o.VoidedAt.Time.UTC().Format(time.RFC3339)
		voidAt = &s
	}
	custID := ""
	if o.CustomerID.Valid {
		custID = o.CustomerID.String()
	}
	createdBy := o.CreatedBy.String()

	var totalPhys float64
	if isMgmt {
		ownerItems := make([]OrderItemOwnerView, 0, len(items))
		for _, it := range items {
			qty := db.FloatFromNumeric(it.Qty)
			totalPhys += qty
			ownerItems = append(ownerItems, OrderItemOwnerView{
				OrderItemPublicView: OrderItemPublicView{
					ProductID:   it.ProductID.String(),
					SKU:         it.Sku,
					Name:        it.Name,
					Unit:        it.UnitName,
					Conversion:  db.FloatFromNumeric(it.ConversionQty),
					Qty:         qty,
					UnitPrice:   it.UnitPrice,
					PriceReason: it.PriceReason,
					LineTotal:   it.LineTotal,
				},
				UnitHPP:          it.UnitHpp,
				BatchAllocations: batchesByItem[it.ID.String()],
			})
		}
		return OrderOwnerView{
			ID:               o.ID.String(),
			OrderNumber:      o.OrderNumber,
			CustomerID:       custID,
			CustomerName:     o.CustomerName,
			QueueLabel:       o.QueueLabel,
			Status:           o.Status,
			Channel:          o.Channel,
			PaymentMethod:    pm,
			GrandTotal:       o.GrandTotal,
			PaidTotal:        o.PaidTotal,
			TotalHPP:         o.TotalHpp,
			CashReceived:     o.CashReceived,
			ChangeAmount:     o.ChangeAmount,
			CreatedBy:        createdBy,
			OrderedAt:        o.OrderedAt.Time.UTC().Format(time.RFC3339),
			VoidReason:       o.VoidReason,
			VoidedAt:         voidAt,
			ItemKindCount:    len(items),
			TotalPhysicalQty: roundQty3(totalPhys),
			Items:            ownerItems,
		}
	}

	pubItems := make([]OrderItemPublicView, 0, len(items))
	for _, it := range items {
		qty := db.FloatFromNumeric(it.Qty)
		totalPhys += qty
		pubItems = append(pubItems, OrderItemPublicView{
			ProductID:   it.ProductID.String(),
			SKU:         it.Sku,
			Name:        it.Name,
			Unit:        it.UnitName,
			Conversion:  db.FloatFromNumeric(it.ConversionQty),
			Qty:         qty,
			UnitPrice:   it.UnitPrice,
			PriceReason: it.PriceReason,
			LineTotal:   it.LineTotal,
		})
	}
	return OrderPublicView{
		ID:               o.ID.String(),
		OrderNumber:      o.OrderNumber,
		CustomerID:       custID,
		CustomerName:     o.CustomerName,
		QueueLabel:       o.QueueLabel,
		Status:           o.Status,
		Channel:          o.Channel,
		PaymentMethod:    pm,
		GrandTotal:       o.GrandTotal,
		PaidTotal:        o.PaidTotal,
		CashReceived:     o.CashReceived,
		ChangeAmount:     o.ChangeAmount,
		CreatedBy:        createdBy,
		OrderedAt:        o.OrderedAt.Time.UTC().Format(time.RFC3339),
		VoidReason:       o.VoidReason,
		VoidedAt:         voidAt,
		ItemKindCount:    len(items),
		TotalPhysicalQty: roundQty3(totalPhys),
		Items:            pubItems,
	}
}

// Re-export HYBRID payment limit awareness for STAFF checks in callers/tests.
func ShouldRequireOwnerApproval(role, paymentMethod string, grandTotal int64, forceVerify bool, settings sqlc.AppSetting) bool {
	if isManagementRole(role) {
		return forceVerify
	}
	pm := strings.ToUpper(strings.TrimSpace(paymentMethod))
	switch settings.StaffPaymentMode {
	case "APPROVAL_ONLY":
		return true
	case "DIRECT_PAY":
		return forceVerify
	default: // HYBRID
		if pm == "TRANSFER" || (pm == "QRIS" && forceVerify) {
			return true
		}
		return pm == "CASH" && settings.StaffCashApprovalLimit > 0 && grandTotal > settings.StaffCashApprovalLimit
	}
}

func isManagementRole(role string) bool {
	r := strings.ToUpper(strings.TrimSpace(role))
	return r == "OWNER" || r == "MANAGER"
}

func roundQty3(v float64) float64 {
	return math.Round(v*1000) / 1000
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

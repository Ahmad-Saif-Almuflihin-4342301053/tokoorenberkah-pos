-- name: NextTenantCounter :one
INSERT INTO tenant_counters (tenant_id, counter_key, last_value)
VALUES ($1, $2, 1)
ON CONFLICT (tenant_id, counter_key) DO UPDATE
SET last_value = tenant_counters.last_value + 1
RETURNING last_value;

-- name: GetOrderByIdempotencyKey :one
SELECT * FROM orders
WHERE tenant_id = $1 AND idempotency_key = $2
LIMIT 1;

-- name: GetOrderByID :one
SELECT * FROM orders
WHERE id = $1 AND tenant_id = $2
LIMIT 1;

-- name: LockOrderByID :one
SELECT * FROM orders
WHERE id = $1 AND tenant_id = $2
FOR UPDATE;

-- name: ListOrdersByTenant :many
SELECT * FROM orders
WHERE tenant_id = $1
ORDER BY ordered_at DESC
LIMIT $2;

-- name: ListOrdersByTenantAndStatus :many
SELECT * FROM orders
WHERE tenant_id = $1 AND status = $2
ORDER BY ordered_at DESC
LIMIT $3;

-- name: GetOrdersFingerprintByTenant :one
SELECT
    COUNT(*)::bigint AS order_count,
    COALESCE(MAX(ordered_at), TIMESTAMPTZ 'epoch') AS max_ordered_at,
    COALESCE(MAX(voided_at), TIMESTAMPTZ 'epoch') AS max_voided_at,
    COALESCE(SUM(grand_total), 0)::bigint AS sum_grand_total,
    COALESCE(SUM(paid_total), 0)::bigint AS sum_paid_total,
    COUNT(*) FILTER (WHERE status = 'PAID')::bigint AS paid_count,
    COUNT(*) FILTER (WHERE status = 'WAITING_APPROVAL')::bigint AS waiting_approval_count,
    COUNT(*) FILTER (WHERE status = 'UNPAID')::bigint AS unpaid_count,
    COUNT(*) FILTER (WHERE status = 'PENDING')::bigint AS pending_count,
    COUNT(*) FILTER (WHERE status = 'VOIDED')::bigint AS voided_count
FROM orders
WHERE tenant_id = $1
  AND ($2 = '' OR status = $2);

-- name: ListOrderItemsByOrderIDs :many
SELECT * FROM order_items
WHERE tenant_id = $1 AND order_id = ANY($2::uuid[]);

-- name: ListOrderItemsByTenant :many
SELECT * FROM order_items
WHERE tenant_id = $1;

-- name: ListOrderItemsByOrder :many
SELECT * FROM order_items
WHERE tenant_id = $1 AND order_id = $2;

-- name: ListOrderItemBatchesByOrderIDs :many
SELECT oib.order_item_id, oib.batch_code, oib.qty_base, oib.unit_cost
FROM order_item_batches oib
JOIN order_items oi ON oi.id = oib.order_item_id
WHERE oib.tenant_id = $1
  AND oi.tenant_id = $1
  AND oi.order_id = ANY($2::uuid[]);

-- name: ListOrderItemBatchesByTenant :many
SELECT * FROM order_item_batches
WHERE tenant_id = $1;

-- name: ListOrderItemBatchesByOrder :many
SELECT * FROM order_item_batches
WHERE tenant_id = $1 AND order_item_id = $2;

-- name: CreateOrder :one
INSERT INTO orders (
    tenant_id,
    order_number,
    idempotency_key,
    customer_id,
    customer_name,
    queue_label,
    status,
    channel,
    payment_method,
    grand_total,
    paid_total,
    total_hpp,
    cash_received,
    change_amount,
    cash_shift_id,
    created_by,
    approved_by,
    ordered_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18
)
RETURNING *;

-- name: UpdateOrderOnConfirm :one
UPDATE orders
SET status = $3,
    payment_method = $4,
    grand_total = $5,
    paid_total = $6,
    total_hpp = $7,
    cash_received = $8,
    change_amount = $9,
    cash_shift_id = $10,
    approved_by = $11,
    customer_id = $12,
    customer_name = $13,
    queue_label = $14,
    ordered_at = NOW()
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: ApproveOrderRecord :one
UPDATE orders
SET status = 'PAID',
    paid_total = grand_total,
    approved_by = $3,
    cash_shift_id = $4
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: CreateOrderItem :one
INSERT INTO order_items (
    tenant_id,
    order_id,
    product_id,
    sku,
    name,
    unit_name,
    conversion_qty,
    qty,
    unit_price,
    price_reason,
    unit_hpp,
    line_total
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12
)
RETURNING *;

-- name: DeleteOrderItemsByOrder :exec
DELETE FROM order_items
WHERE tenant_id = $1 AND order_id = $2;

-- name: CreateOrderItemBatch :one
INSERT INTO order_item_batches (
    tenant_id,
    order_item_id,
    batch_id,
    batch_code,
    qty_base,
    unit_cost
) VALUES (
    $1, $2, $3, $4, $5, $6
)
RETURNING *;

-- name: CreateOrderPayment :one
INSERT INTO order_payments (
    tenant_id,
    order_id,
    payment_method,
    amount,
    status,
    cash_shift_id,
    recorded_by,
    approved_by
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8
)
RETURNING *;

-- name: ConfirmOrderPaymentsByOrder :exec
UPDATE order_payments
SET status = 'CONFIRMED',
    approved_by = $3,
    cash_shift_id = COALESCE($4, cash_shift_id)
WHERE tenant_id = $1 AND order_id = $2 AND status = 'PENDING_APPROVAL';

-- name: LockSellableBatchesFEFO :many
SELECT * FROM product_batches
WHERE tenant_id = $1
  AND product_id = $2
  AND remaining_qty > 0
  AND (expiry_date IS NULL OR expiry_date >= (NOW() AT TIME ZONE 'Asia/Jakarta')::date)
ORDER BY expiry_date ASC NULLS LAST, received_at ASC
FOR UPDATE;

-- name: LockOpenCashShiftByTenant :one
SELECT * FROM cash_shifts
WHERE tenant_id = $1 AND status = 'OPEN'
ORDER BY opened_at DESC
LIMIT 1
FOR UPDATE;

-- name: AddCashShiftExpectedCash :exec
UPDATE cash_shifts
SET expected_cash = expected_cash + $3
WHERE id = $1 AND tenant_id = $2;

-- name: ListOrderItemBatchesForOrder :many
SELECT oib.id, oib.order_item_id, oi.product_id, oib.batch_id, oib.batch_code, oib.qty_base, oib.unit_cost
FROM order_item_batches oib
JOIN order_items oi ON oi.id = oib.order_item_id
WHERE oib.tenant_id = $1 AND oi.order_id = $2;

-- name: RestoreProductBatchRemainingQty :exec
UPDATE product_batches
SET remaining_qty = remaining_qty + $3
WHERE tenant_id = $1 AND id = $2;

-- name: UpdateOrderPaymentProgress :one
UPDATE orders
SET paid_total = $3,
    status = $4,
    payment_method = $5
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: MarkOrderVoided :one
UPDATE orders
SET status = 'VOIDED',
    void_reason = $3,
    voided_by = $4,
    voided_at = NOW()
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: SumOrderCashPaymentsByShift :many
SELECT cash_shift_id, COALESCE(SUM(amount), 0)::bigint AS total
FROM order_payments
WHERE tenant_id = $1
  AND order_id = $2
  AND payment_method = 'CASH'
  AND status = 'CONFIRMED'
  AND cash_shift_id IS NOT NULL
GROUP BY cash_shift_id;

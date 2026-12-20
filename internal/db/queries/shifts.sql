-- name: GetOpenShift :one
SELECT * FROM cash_shifts
WHERE tenant_id = $1 AND status = 'OPEN'
ORDER BY opened_at DESC
LIMIT 1;

-- name: ListShifts :many
SELECT * FROM cash_shifts
WHERE tenant_id = $1
ORDER BY opened_at DESC
LIMIT $2;

-- name: ListShiftsWithSales :many
WITH recent_shifts AS (
    SELECT
        id,
        tenant_id,
        opened_by,
        pic_name,
        status,
        opening_cash,
        expected_cash,
        actual_cash,
        variance,
        opened_at,
        closed_at
    FROM cash_shifts
    WHERE tenant_id = $1
    ORDER BY opened_at DESC
    LIMIT $2
)
SELECT
    cs.id,
    cs.tenant_id,
    cs.opened_by,
    cs.pic_name,
    cs.status,
    cs.opening_cash,
    cs.expected_cash,
    cs.actual_cash,
    cs.variance,
    cs.opened_at,
    cs.closed_at,
    COALESCE(sales.cash_in_sales, 0)::bigint AS cash_in_sales,
    COALESCE(sales.qris_in_sales, 0)::bigint AS qris_in_sales
FROM recent_shifts cs
LEFT JOIN (
    SELECT
        op.cash_shift_id,
        COALESCE(SUM(op.amount) FILTER (WHERE op.payment_method = 'CASH'), 0)::bigint AS cash_in_sales,
        COALESCE(SUM(op.amount) FILTER (WHERE op.payment_method = 'QRIS'), 0)::bigint AS qris_in_sales
    FROM order_payments op
    JOIN orders o ON o.id = op.order_id AND o.tenant_id = op.tenant_id
    WHERE op.tenant_id = $1
      AND op.cash_shift_id IN (SELECT id FROM recent_shifts)
      AND op.status = 'CONFIRMED'
      AND op.payment_method IN ('CASH', 'QRIS')
      AND o.status != 'VOIDED'
    GROUP BY op.cash_shift_id
) sales ON sales.cash_shift_id = cs.id
ORDER BY cs.opened_at DESC;

-- name: GetShiftByID :one
SELECT * FROM cash_shifts
WHERE id = $1 AND tenant_id = $2
LIMIT 1;

-- name: LockShiftByID :one
SELECT * FROM cash_shifts
WHERE id = $1 AND tenant_id = $2
FOR UPDATE;

-- name: CreateShift :one
INSERT INTO cash_shifts (
    tenant_id,
    opened_by,
    pic_name,
    status,
    opening_cash,
    expected_cash
) VALUES (
    $1, $2, $3, 'OPEN', $4, $4
)
RETURNING *;

-- name: CloseShift :one
UPDATE cash_shifts
SET status = 'CLOSED',
    expected_cash = $3,
    actual_cash = $4,
    variance = $5,
    closed_at = NOW()
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: ListCashMovementsByShift :many
SELECT cm.*, COALESCE(u.full_name, '') AS actor_name
FROM cash_movements cm
LEFT JOIN users u ON u.id = cm.created_by
WHERE cm.tenant_id = $1 AND cm.shift_id = $2
ORDER BY cm.created_at DESC;

-- name: ListCashMovementsByShifts :many
SELECT
    cm.id,
    cm.tenant_id,
    cm.shift_id,
    cm.movement_type,
    cm.amount,
    cm.notes,
    cm.proof_key,
    cm.created_by,
    cm.created_at,
    COALESCE(u.full_name, '') AS actor_name
FROM cash_movements cm
LEFT JOIN users u ON u.id = cm.created_by
WHERE cm.tenant_id = $1
  AND cm.shift_id = ANY($2::uuid[])
ORDER BY cm.created_at DESC;

-- name: ListCashMovementsByTenant :many
SELECT cm.*, COALESCE(u.full_name, '') AS actor_name
FROM cash_movements cm
LEFT JOIN users u ON u.id = cm.created_by
WHERE cm.tenant_id = $1
ORDER BY cm.created_at DESC
LIMIT $2;

-- name: CreateCashMovement :one
INSERT INTO cash_movements (
    tenant_id,
    shift_id,
    movement_type,
    amount,
    notes,
    proof_key,
    created_by
) VALUES (
    $1, $2, $3, $4, $5, $6, $7
)
RETURNING *;

-- name: SumShiftCashSales :one
SELECT COALESCE(SUM(op.amount), 0)::bigint AS total
FROM order_payments op
JOIN orders o ON o.id = op.order_id
WHERE op.tenant_id = $1
  AND op.cash_shift_id = $2
  AND op.payment_method = 'CASH'
  AND op.status = 'CONFIRMED'
  AND o.status != 'VOIDED';

-- name: SumShiftQrisSales :one
SELECT COALESCE(SUM(op.amount), 0)::bigint AS total
FROM order_payments op
JOIN orders o ON o.id = op.order_id
WHERE op.tenant_id = $1
  AND op.cash_shift_id = $2
  AND op.payment_method = 'QRIS'
  AND op.status = 'CONFIRMED'
  AND o.status != 'VOIDED';

-- name: UpdateShiftOpeningCash :one
UPDATE cash_shifts
SET opening_cash = $3,
    expected_cash = expected_cash + ($3 - opening_cash)
WHERE id = $1 AND tenant_id = $2 AND status = 'OPEN'
RETURNING *;

-- name: CountOrderPaymentsByCashShift :one
SELECT COUNT(*)::bigint AS total
FROM order_payments
WHERE tenant_id = $1 AND cash_shift_id = $2;

-- name: CountCashMovementsByShift :one
SELECT COUNT(*)::bigint AS total
FROM cash_movements
WHERE tenant_id = $1 AND shift_id = $2;

-- name: DeleteShiftByID :exec
DELETE FROM cash_shifts
WHERE id = $1 AND tenant_id = $2 AND status = 'OPEN';

-- name: AdjustClosedShiftForVoid :one
UPDATE cash_shifts
SET expected_cash = expected_cash - $3,
    variance = COALESCE(actual_cash, expected_cash - $3) - (expected_cash - $3)
WHERE id = $1 AND tenant_id = $2 AND status = 'CLOSED'
RETURNING *;

-- name: InsertActivityLog :one
INSERT INTO activity_logs (
    tenant_id,
    actor_id,
    action,
    entity_type,
    entity_id,
    metadata
) VALUES (
    $1, $2, $3, $4, $5, $6
)
RETURNING *;

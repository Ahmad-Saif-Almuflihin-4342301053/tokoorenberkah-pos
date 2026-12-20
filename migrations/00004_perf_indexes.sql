-- +goose Up
-- Performance composite indexes leading with tenant_id for hot POS/report paths.

-- orders: fast open/actionable queue + shift lookup + paid/unpaid reporting
CREATE INDEX IF NOT EXISTS idx_orders_tenant_open_status_time
    ON orders (tenant_id, status, ordered_at DESC)
    WHERE status IN ('PENDING', 'WAITING_APPROVAL', 'UNPAID');

CREATE INDEX IF NOT EXISTS idx_orders_tenant_shift_time
    ON orders (tenant_id, cash_shift_id, ordered_at DESC)
    WHERE cash_shift_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_orders_tenant_paid_unpaid_time
    ON orders (tenant_id, ordered_at DESC)
    WHERE status IN ('PAID', 'UNPAID');

-- cash_shifts: fast tenant history listing & active open shift lookup
CREATE INDEX IF NOT EXISTS idx_cash_shifts_tenant_opened_at
    ON cash_shifts (tenant_id, opened_at DESC);

CREATE INDEX IF NOT EXISTS idx_cash_shifts_tenant_open_opened_at
    ON cash_shifts (tenant_id, opened_at DESC)
    WHERE status = 'OPEN';

-- stock_movements: fast write-off/type filtering & tenant-wide chronological scans
CREATE INDEX IF NOT EXISTS idx_stock_movements_tenant_type_time
    ON stock_movements (tenant_id, movement_type, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_stock_movements_tenant_time
    ON stock_movements (tenant_id, created_at DESC);

-- order_payments: accelerate batched shift sales aggregation & payment breakdown reports
CREATE INDEX IF NOT EXISTS idx_order_payments_tenant_shift_status_method
    ON order_payments (tenant_id, cash_shift_id, status, payment_method)
    WHERE cash_shift_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_order_payments_tenant_status_paid_at
    ON order_payments (tenant_id, status, paid_at DESC);

-- +goose Down
DROP INDEX IF EXISTS idx_order_payments_tenant_status_paid_at;
DROP INDEX IF EXISTS idx_order_payments_tenant_shift_status_method;
DROP INDEX IF EXISTS idx_stock_movements_tenant_time;
DROP INDEX IF EXISTS idx_stock_movements_tenant_type_time;
DROP INDEX IF EXISTS idx_cash_shifts_tenant_open_opened_at;
DROP INDEX IF EXISTS idx_cash_shifts_tenant_opened_at;
DROP INDEX IF EXISTS idx_orders_tenant_paid_unpaid_time;
DROP INDEX IF EXISTS idx_orders_tenant_shift_time;
DROP INDEX IF EXISTS idx_orders_tenant_open_status_time;

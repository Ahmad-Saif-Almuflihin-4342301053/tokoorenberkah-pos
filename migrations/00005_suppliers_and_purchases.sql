-- +goose Up
-- Suppliers, purchase invoices, purchase items, and batch traceability links.

CREATE TABLE IF NOT EXISTS suppliers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    phone TEXT NOT NULL DEFAULT '',
    address TEXT NOT NULL DEFAULT '',
    notes TEXT NOT NULL DEFAULT '',
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS purchases (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    supplier_id UUID REFERENCES suppliers(id) ON DELETE SET NULL,
    invoice_no TEXT NOT NULL DEFAULT '',
    purchase_date DATE NOT NULL DEFAULT CURRENT_DATE,
    total_amount BIGINT NOT NULL DEFAULT 0 CHECK (total_amount >= 0),
    payment_status TEXT NOT NULL DEFAULT 'UNPAID'
        CHECK (payment_status IN ('UNPAID', 'PARTIAL', 'PAID')),
    status TEXT NOT NULL DEFAULT 'DRAFT'
        CHECK (status IN ('DRAFT', 'NEEDS_SUPPLIER', 'COMPLETED')),
    receipt_photo_url TEXT NOT NULL DEFAULT '',
    notes TEXT NOT NULL DEFAULT '',
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS purchase_items (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    purchase_id UUID NOT NULL REFERENCES purchases(id) ON DELETE CASCADE,
    product_id UUID REFERENCES products(id) ON DELETE SET NULL,
    raw_item_name TEXT NOT NULL DEFAULT '',
    unit_name TEXT NOT NULL DEFAULT 'PCS',
    qty NUMERIC(12, 3) NOT NULL DEFAULT 0 CHECK (qty >= 0),
    unit_cost BIGINT NOT NULL DEFAULT 0 CHECK (unit_cost >= 0),
    subtotal BIGINT NOT NULL DEFAULT 0 CHECK (subtotal >= 0),
    expiry_date DATE,
    batch_id UUID REFERENCES product_batches(id) ON DELETE SET NULL
);

ALTER TABLE product_batches
    ADD COLUMN IF NOT EXISTS supplier_id UUID REFERENCES suppliers(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS purchase_id UUID REFERENCES purchases(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_suppliers_tenant_active
    ON suppliers (tenant_id, is_active, name);

CREATE INDEX IF NOT EXISTS idx_purchases_tenant_status
    ON purchases (tenant_id, status, purchase_date DESC);

CREATE INDEX IF NOT EXISTS idx_purchases_tenant_supplier
    ON purchases (tenant_id, supplier_id, purchase_date DESC);

CREATE INDEX IF NOT EXISTS idx_purchases_tenant_date
    ON purchases (tenant_id, purchase_date DESC, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_purchase_items_tenant_purchase
    ON purchase_items (tenant_id, purchase_id);

CREATE INDEX IF NOT EXISTS idx_purchase_items_tenant_product
    ON purchase_items (tenant_id, product_id)
    WHERE product_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_product_batches_tenant_supplier
    ON product_batches (tenant_id, supplier_id)
    WHERE supplier_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_product_batches_tenant_purchase
    ON product_batches (tenant_id, purchase_id)
    WHERE purchase_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS idx_product_batches_tenant_purchase;
DROP INDEX IF EXISTS idx_product_batches_tenant_supplier;
DROP INDEX IF EXISTS idx_purchase_items_tenant_product;
DROP INDEX IF EXISTS idx_purchase_items_tenant_purchase;
DROP INDEX IF EXISTS idx_purchases_tenant_date;
DROP INDEX IF EXISTS idx_purchases_tenant_supplier;
DROP INDEX IF EXISTS idx_purchases_tenant_status;
DROP INDEX IF EXISTS idx_suppliers_tenant_active;

ALTER TABLE product_batches
    DROP COLUMN IF EXISTS purchase_id,
    DROP COLUMN IF EXISTS supplier_id;

DROP TABLE IF EXISTS purchase_items;
DROP TABLE IF EXISTS purchases;
DROP TABLE IF EXISTS suppliers;

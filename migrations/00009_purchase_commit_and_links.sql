-- +goose Up
-- Purchase commit support, high-precision unit_cost, twin-invoice links, and supplier deduplication/contacts.

ALTER TABLE purchase_items
    ALTER COLUMN unit_cost TYPE NUMERIC(14, 4) USING unit_cost::NUMERIC(14, 4);

ALTER TABLE purchases
    ADD COLUMN IF NOT EXISTS parent_purchase_id UUID REFERENCES purchases(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS accounting_role TEXT NOT NULL DEFAULT 'PRIMARY'
        CHECK (accounting_role IN ('PRIMARY', 'REFERENCE_ONLY')),
    ADD COLUMN IF NOT EXISTS applied_extraction_id UUID REFERENCES purchase_extractions(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS committed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS sales_name TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS due_date DATE,
    ADD COLUMN IF NOT EXISTS extra_metadata JSONB NOT NULL DEFAULT '{}'::jsonb;

CREATE INDEX IF NOT EXISTS idx_purchases_tenant_parent
    ON purchases (tenant_id, parent_purchase_id)
    WHERE parent_purchase_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_purchases_tenant_dup_check
    ON purchases (tenant_id, supplier_id, invoice_no, purchase_date)
    WHERE supplier_id IS NOT NULL AND invoice_no <> '';

ALTER TABLE suppliers
    ADD COLUMN IF NOT EXISTS sales_contacts JSONB NOT NULL DEFAULT '[]'::jsonb;

-- Safely deactivate newer duplicate active suppliers before creating the unique index
-- so existing production databases with duplicate names migrate cleanly without breaking FKs.
WITH ranked_suppliers AS (
    SELECT
        id,
        ROW_NUMBER() OVER (
            PARTITION BY tenant_id, LOWER(TRIM(name))
            ORDER BY created_at ASC, id ASC
        ) AS rn
    FROM suppliers
    WHERE is_active = TRUE
)
UPDATE suppliers s
SET is_active = FALSE,
    updated_at = NOW()
FROM ranked_suppliers r
WHERE s.id = r.id
  AND r.rn > 1;

CREATE UNIQUE INDEX IF NOT EXISTS uq_suppliers_tenant_active_name
    ON suppliers (tenant_id, LOWER(TRIM(name)))
    WHERE is_active = TRUE;

-- +goose Down
DROP INDEX IF EXISTS uq_suppliers_tenant_active_name;

ALTER TABLE suppliers
    DROP COLUMN IF EXISTS sales_contacts;

DROP INDEX IF EXISTS idx_purchases_tenant_dup_check;
DROP INDEX IF EXISTS idx_purchases_tenant_parent;

ALTER TABLE purchases
    DROP COLUMN IF EXISTS extra_metadata,
    DROP COLUMN IF EXISTS due_date,
    DROP COLUMN IF EXISTS sales_name,
    DROP COLUMN IF EXISTS committed_at,
    DROP COLUMN IF EXISTS applied_extraction_id,
    DROP COLUMN IF EXISTS accounting_role,
    DROP COLUMN IF EXISTS parent_purchase_id;

ALTER TABLE purchase_items
    ALTER COLUMN unit_cost TYPE BIGINT USING ROUND(unit_cost)::BIGINT;

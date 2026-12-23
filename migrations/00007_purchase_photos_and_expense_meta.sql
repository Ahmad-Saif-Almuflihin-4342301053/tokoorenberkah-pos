-- +goose Up
-- Multi-photo receipt inbox support, expense category, affect_stock, and UNKNOWN payment_status.

ALTER TABLE purchases
    ADD COLUMN IF NOT EXISTS expense_category TEXT NOT NULL DEFAULT 'UNSET'
        CHECK (expense_category IN ('UNSET', 'BARANG', 'OPERASIONAL')),
    ADD COLUMN IF NOT EXISTS affect_stock BOOLEAN NOT NULL DEFAULT true;

ALTER TABLE purchases
    DROP CONSTRAINT IF EXISTS purchases_payment_status_check;

ALTER TABLE purchases
    ADD CONSTRAINT purchases_payment_status_check
        CHECK (payment_status IN ('UNPAID', 'PARTIAL', 'PAID', 'UNKNOWN'));

CREATE TABLE IF NOT EXISTS purchase_photos (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    purchase_id UUID NOT NULL REFERENCES purchases(id) ON DELETE CASCADE,
    photo_key TEXT NOT NULL,
    photo_url TEXT NOT NULL,
    page_order INT NOT NULL DEFAULT 1,
    doc_type TEXT NOT NULL DEFAULT 'AUTO'
        CHECK (doc_type IN ('AUTO','FAKTUR','SEMENTARA','SURAT_JALAN','PELUNASAN','KONSINYASI','RETUR','BIAYA','LANJUTAN','LAINNYA')),
    doc_type_custom TEXT NOT NULL DEFAULT '',
    note TEXT NOT NULL DEFAULT '',
    rotation_deg INT NOT NULL DEFAULT 0
        CHECK (rotation_deg IN (0, 90, 180, 270)),
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_purchase_photos_tenant_purchase_order
    ON purchase_photos (tenant_id, purchase_id, page_order);

INSERT INTO purchase_photos (tenant_id, purchase_id, photo_key, photo_url, page_order, doc_type, created_by, created_at)
SELECT
    p.tenant_id,
    p.id,
    REGEXP_REPLACE(p.receipt_photo_url, '^/media/', ''),
    p.receipt_photo_url,
    1,
    'AUTO',
    p.created_by,
    p.created_at
FROM purchases p
WHERE p.receipt_photo_url <> ''
  AND NOT EXISTS (
      SELECT 1 FROM purchase_photos pp WHERE pp.purchase_id = p.id
  );

-- +goose Down
DROP INDEX IF EXISTS idx_purchase_photos_tenant_purchase_order;
DROP TABLE IF EXISTS purchase_photos;

UPDATE purchases
SET payment_status = 'UNPAID'
WHERE payment_status = 'UNKNOWN';

ALTER TABLE purchases
    DROP CONSTRAINT IF EXISTS purchases_payment_status_check;

ALTER TABLE purchases
    ADD CONSTRAINT purchases_payment_status_check
        CHECK (payment_status IN ('UNPAID', 'PARTIAL', 'PAID'));

ALTER TABLE purchases
    DROP COLUMN IF EXISTS affect_stock,
    DROP COLUMN IF EXISTS expense_category;

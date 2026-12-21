-- +goose Up
-- Lokasi 2 lapis (Area Utama -> Titik Simpan) + Stok Opname per Rak (Blind Count -> Review Owner).

CREATE TABLE IF NOT EXISTS storage_areas (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    sort_order INT NOT NULL DEFAULT 0,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_storage_areas_tenant_name
    ON storage_areas (tenant_id, lower(name));

CREATE TABLE IF NOT EXISTS storage_locations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    area_id UUID NOT NULL REFERENCES storage_areas(id) ON DELETE RESTRICT,
    code TEXT NOT NULL,
    name TEXT NOT NULL,
    sort_order INT NOT NULL DEFAULT 0,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    last_opname_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, code)
);

CREATE INDEX IF NOT EXISTS idx_storage_locations_tenant_area
    ON storage_locations (tenant_id, area_id, sort_order, name);

CREATE INDEX IF NOT EXISTS idx_storage_locations_tenant_opname
    ON storage_locations (tenant_id, is_active, last_opname_at ASC NULLS FIRST);

ALTER TABLE products
    ADD COLUMN IF NOT EXISTS location_id UUID REFERENCES storage_locations(id) ON DELETE SET NULL;

ALTER TABLE product_batches
    ADD COLUMN IF NOT EXISTS location_id UUID REFERENCES storage_locations(id) ON DELETE SET NULL;

ALTER TABLE stock_movements
    ADD COLUMN IF NOT EXISTS location_id UUID REFERENCES storage_locations(id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_products_tenant_location
    ON products (tenant_id, location_id) WHERE location_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_product_batches_tenant_location
    ON product_batches (tenant_id, location_id) WHERE location_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_stock_movements_tenant_location
    ON stock_movements (tenant_id, location_id, created_at DESC) WHERE location_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS opname_sessions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    location_id UUID NOT NULL REFERENCES storage_locations(id) ON DELETE RESTRICT,
    status TEXT NOT NULL DEFAULT 'DRAFT'
        CHECK (status IN ('DRAFT', 'MENUNGGU_REVIEW', 'NEEDS_RECOUNT', 'APPROVED')),
    note TEXT NOT NULL DEFAULT '',
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    submitted_by UUID REFERENCES users(id) ON DELETE SET NULL,
    submitted_at TIMESTAMPTZ,
    reviewed_by UUID REFERENCES users(id) ON DELETE SET NULL,
    reviewed_at TIMESTAMPTZ,
    review_note TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_opname_sessions_active_location
    ON opname_sessions (tenant_id, location_id) WHERE status <> 'APPROVED';

CREATE INDEX IF NOT EXISTS idx_opname_sessions_tenant_status
    ON opname_sessions (tenant_id, status, created_at DESC);

CREATE TABLE IF NOT EXISTS opname_items (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    session_id UUID NOT NULL REFERENCES opname_sessions(id) ON DELETE CASCADE,
    product_id UUID NOT NULL REFERENCES products(id) ON DELETE RESTRICT,
    batch_id UUID REFERENCES product_batches(id) ON DELETE SET NULL,
    layer_label TEXT NOT NULL DEFAULT '',
    system_qty NUMERIC(12, 3) NOT NULL DEFAULT 0,
    counted_qty NUMERIC(12, 3),
    reason TEXT NOT NULL DEFAULT '',
    recount_requested BOOLEAN NOT NULL DEFAULT FALSE,
    owner_note TEXT NOT NULL DEFAULT '',
    counted_by UUID REFERENCES users(id) ON DELETE SET NULL,
    counted_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_opname_items_session_product_nobatch
    ON opname_items (session_id, product_id) WHERE batch_id IS NULL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_opname_items_session_batch
    ON opname_items (session_id, batch_id) WHERE batch_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_opname_items_tenant_session
    ON opname_items (tenant_id, session_id);

-- Backfill lokasi lama: area "TOKO UTAMA" per tenant + titik simpan dari rack_location unik.
INSERT INTO storage_areas (tenant_id, name, sort_order)
SELECT t.id, 'TOKO UTAMA', 0
FROM tenants t
ON CONFLICT DO NOTHING;

INSERT INTO storage_locations (tenant_id, area_id, code, name)
SELECT DISTINCT p.tenant_id, a.id, btrim(p.rack_location), btrim(p.rack_location)
FROM products p
JOIN storage_areas a
  ON a.tenant_id = p.tenant_id
 AND lower(a.name) = lower('TOKO UTAMA')
WHERE btrim(p.rack_location) <> ''
ON CONFLICT (tenant_id, code) DO NOTHING;

UPDATE products p
SET location_id = l.id
FROM storage_locations l
WHERE p.location_id IS NULL
  AND l.tenant_id = p.tenant_id
  AND btrim(p.rack_location) <> ''
  AND l.code = btrim(p.rack_location);

UPDATE product_batches b
SET location_id = p.location_id
FROM products p
WHERE b.product_id = p.id
  AND b.tenant_id = p.tenant_id
  AND b.location_id IS NULL
  AND p.location_id IS NOT NULL;

-- +goose Down
DROP TABLE IF EXISTS opname_items;
DROP TABLE IF EXISTS opname_sessions;

DROP INDEX IF EXISTS idx_stock_movements_tenant_location;
DROP INDEX IF EXISTS idx_product_batches_tenant_location;
DROP INDEX IF EXISTS idx_products_tenant_location;

ALTER TABLE stock_movements DROP COLUMN IF EXISTS location_id;
ALTER TABLE product_batches DROP COLUMN IF EXISTS location_id;
ALTER TABLE products DROP COLUMN IF EXISTS location_id;

DROP INDEX IF EXISTS idx_storage_locations_tenant_opname;
DROP INDEX IF EXISTS idx_storage_locations_tenant_area;

DROP TABLE IF EXISTS storage_locations;
DROP TABLE IF EXISTS storage_areas;

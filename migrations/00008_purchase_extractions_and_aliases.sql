-- +goose Up
-- Draft-only AI receipt extraction jobs and per-supplier product alias memory.

CREATE TABLE IF NOT EXISTS purchase_extractions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    purchase_id UUID NOT NULL REFERENCES purchases(id) ON DELETE CASCADE,
    status TEXT NOT NULL DEFAULT 'QUEUED'
        CHECK (status IN ('QUEUED', 'PROCESSING', 'READY_REVIEW', 'FAILED')),
    model_used TEXT NOT NULL DEFAULT '',
    prompt_version TEXT NOT NULL DEFAULT '',
    raw_response TEXT NOT NULL DEFAULT '',
    extracted_json JSONB,
    pages_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    documents_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    photos_fingerprint TEXT NOT NULL DEFAULT '',
    lease_expires_at TIMESTAMPTZ,
    hard_flags JSONB NOT NULL DEFAULT '[]'::jsonb,
    match_suggestions JSONB NOT NULL DEFAULT '[]'::jsonb,
    ai_notes JSONB NOT NULL DEFAULT '[]'::jsonb,
    tax_mode TEXT NOT NULL DEFAULT 'UNKNOWN'
        CHECK (tax_mode IN ('NONE', 'INCLUDED', 'EXCLUDED', 'UNKNOWN')),
    ppn_amount NUMERIC(14,2),
    subtotal_dpp NUMERIC(14,2),
    discount_total NUMERIC(14,2),
    rounding NUMERIC(14,2),
    grand_total NUMERIC(14,2),
    latency_ms INT NOT NULL DEFAULT 0,
    prompt_tokens INT NOT NULL DEFAULT 0,
    completion_tokens INT NOT NULL DEFAULT 0,
    finish_reason TEXT NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    attempt_count INT NOT NULL DEFAULT 0,
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_purchase_extractions_tenant_purchase_created
    ON purchase_extractions (tenant_id, purchase_id, created_at DESC);

CREATE UNIQUE INDEX IF NOT EXISTS uq_purchase_extractions_active_job
    ON purchase_extractions (tenant_id, purchase_id)
    WHERE status IN ('QUEUED', 'PROCESSING');

CREATE INDEX IF NOT EXISTS idx_purchase_extractions_worker_queue
    ON purchase_extractions (status, lease_expires_at, created_at)
    WHERE status IN ('QUEUED', 'PROCESSING');

CREATE TABLE IF NOT EXISTS supplier_product_aliases (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    supplier_id UUID NOT NULL REFERENCES suppliers(id) ON DELETE CASCADE,
    normalized_raw_name TEXT NOT NULL,
    raw_name_sample TEXT NOT NULL DEFAULT '',
    product_id UUID NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    default_unit TEXT NOT NULL DEFAULT '',
    confirmed_by UUID REFERENCES users(id) ON DELETE SET NULL,
    confirmed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (tenant_id, supplier_id, normalized_raw_name)
);

-- +goose Down
DROP TABLE IF EXISTS supplier_product_aliases;
DROP INDEX IF EXISTS idx_purchase_extractions_worker_queue;
DROP INDEX IF EXISTS uq_purchase_extractions_active_job;
DROP INDEX IF EXISTS idx_purchase_extractions_tenant_purchase_created;
DROP TABLE IF EXISTS purchase_extractions;

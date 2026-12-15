-- name: ListProductsByTenant :many
SELECT * FROM products
WHERE tenant_id = $1
ORDER BY created_at DESC, name ASC;

-- name: GetCatalogFingerprintByTenant :one
SELECT
    COUNT(*)::bigint AS product_count,
    COALESCE(MAX(updated_at), TIMESTAMPTZ 'epoch') AS max_updated_at,
    COALESCE(SUM(current_stock), 0)::numeric AS stock_sum,
    (SELECT COUNT(*)::bigint FROM product_units pu WHERE pu.tenant_id = $1) AS unit_count,
    (SELECT COALESCE(SUM(pu.retail_price), 0)::numeric FROM product_units pu WHERE pu.tenant_id = $1) AS unit_price_sum,
    (SELECT COUNT(*)::bigint FROM product_batches pb WHERE pb.tenant_id = $1) AS batch_count,
    (SELECT COALESCE(SUM(pb.remaining_qty), 0)::numeric FROM product_batches pb WHERE pb.tenant_id = $1) AS batch_qty_sum
FROM products
WHERE tenant_id = $1;

-- name: GetProductByID :one
SELECT * FROM products
WHERE id = $1 AND tenant_id = $2
LIMIT 1;

-- name: LockProductByID :one
SELECT * FROM products
WHERE id = $1 AND tenant_id = $2
FOR UPDATE;

-- name: CreateProduct :one
INSERT INTO products (
    tenant_id,
    sku,
    alias,
    name,
    rack_location,
    base_unit,
    cost_price,
    current_stock,
    min_stock,
    track_expiry,
    photo_key,
    is_active
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12
)
RETURNING *;

-- name: UpdateProduct :one
UPDATE products
SET alias = $3,
    name = $4,
    rack_location = $5,
    base_unit = $6,
    cost_price = $7,
    current_stock = $8,
    min_stock = $9,
    track_expiry = $10,
    photo_key = $11,
    is_active = $12,
    updated_at = NOW()
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: UpdateProductStockAndCost :one
UPDATE products
SET current_stock = $3,
    cost_price = $4,
    updated_at = NOW()
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: UpdateProductRack :exec
UPDATE products
SET rack_location = $3,
    updated_at = NOW()
WHERE id = $1 AND tenant_id = $2;

-- name: SetProductActive :exec
UPDATE products
SET is_active = $3,
    updated_at = NOW()
WHERE id = $1 AND tenant_id = $2;

-- name: ListProductUnitsByTenant :many
SELECT * FROM product_units
WHERE tenant_id = $1
ORDER BY product_id ASC, conversion_qty ASC, unit_name ASC;

-- name: ListProductUnitsByProduct :many
SELECT * FROM product_units
WHERE tenant_id = $1 AND product_id = $2
ORDER BY conversion_qty ASC, unit_name ASC;

-- name: UpsertProductUnit :one
INSERT INTO product_units (
    tenant_id,
    product_id,
    unit_name,
    conversion_qty,
    barcode,
    retail_price,
    wholesale_min_qty,
    wholesale_price
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8
)
ON CONFLICT (product_id, unit_name) DO UPDATE
SET conversion_qty = EXCLUDED.conversion_qty,
    barcode = EXCLUDED.barcode,
    retail_price = EXCLUDED.retail_price,
    wholesale_min_qty = EXCLUDED.wholesale_min_qty,
    wholesale_price = EXCLUDED.wholesale_price
RETURNING *;

-- name: UpdateProductUnitRetailPrice :exec
UPDATE product_units
SET retail_price = $4
WHERE id = $1 AND tenant_id = $2 AND product_id = $3;

-- name: DeleteRemovedProductUnits :exec
DELETE FROM product_units
WHERE tenant_id = $1
  AND product_id = $2
  AND NOT (unit_name = ANY($3::text[]));

-- name: ListProductBatchesByTenant :many
SELECT * FROM product_batches
WHERE tenant_id = $1
ORDER BY product_id ASC, expiry_date ASC NULLS LAST, received_at ASC;

-- name: ListProductBatchesByProduct :many
SELECT * FROM product_batches
WHERE tenant_id = $1 AND product_id = $2
ORDER BY expiry_date ASC NULLS LAST, received_at ASC;

-- name: UpsertProductBatch :one
INSERT INTO product_batches (
    tenant_id,
    product_id,
    batch_code,
    expiry_date,
    initial_qty,
    remaining_qty,
    unit_cost,
    custom_sell_price,
    notes,
    received_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
)
ON CONFLICT (tenant_id, product_id, batch_code) DO UPDATE
SET expiry_date = EXCLUDED.expiry_date,
    remaining_qty = EXCLUDED.remaining_qty,
    unit_cost = EXCLUDED.unit_cost,
    custom_sell_price = EXCLUDED.custom_sell_price,
    notes = EXCLUDED.notes
RETURNING *;

-- name: LockProductBatchByCode :one
SELECT * FROM product_batches
WHERE tenant_id = $1 AND product_id = $2 AND batch_code = $3
FOR UPDATE;

-- name: UpdateProductBatchRemaining :one
UPDATE product_batches
SET remaining_qty = $4
WHERE id = $1 AND tenant_id = $2 AND product_id = $3
RETURNING *;

-- name: DeleteProductBatchesByProduct :exec
DELETE FROM product_batches
WHERE tenant_id = $1 AND product_id = $2;

-- name: InsertStockMovement :one
INSERT INTO stock_movements (
    tenant_id,
    product_id,
    batch_id,
    movement_type,
    qty_delta,
    unit_cost,
    loss_amount,
    reference_id,
    reason,
    created_by
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
)
RETURNING *;

-- name: InsertPriceAlert :one
INSERT INTO price_alerts (
    tenant_id,
    product_id,
    message,
    old_cost,
    new_cost
) VALUES (
    $1, $2, $3, $4, $5
)
RETURNING *;

-- name: ListOpenPriceAlertsByTenant :many
SELECT * FROM price_alerts
WHERE tenant_id = $1 AND resolved = FALSE
ORDER BY created_at DESC;

-- name: MarkProductAudited :one
UPDATE products
SET is_audited = $3,
    audited_at = CASE WHEN $3 THEN NOW() ELSE NULL END,
    audited_by = $4,
    updated_at = NOW()
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: InsertProductFieldChange :one
INSERT INTO product_field_changes (
    tenant_id,
    product_id,
    field_name,
    old_value,
    new_value,
    actor_id,
    source_context
) VALUES (
    $1, $2, $3, $4, $5, $6, $7
)
RETURNING *;

-- name: ListProductFieldChangesByProduct :many
SELECT * FROM product_field_changes
WHERE tenant_id = $1 AND product_id = $2
ORDER BY created_at DESC;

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
    (SELECT COALESCE(SUM(pu.wholesale_price), 0)::numeric FROM product_units pu WHERE pu.tenant_id = $1) AS unit_wholesale_price_sum,
    (SELECT COALESCE(SUM(pu.wholesale_min_qty), 0)::numeric FROM product_units pu WHERE pu.tenant_id = $1) AS unit_wholesale_min_qty_sum,
    (SELECT COALESCE(SUM(pu.conversion_qty), 0)::numeric FROM product_units pu WHERE pu.tenant_id = $1) AS unit_conversion_sum,
    (SELECT COUNT(*)::bigint FROM product_batches pb WHERE pb.tenant_id = $1) AS batch_count,
    (SELECT COALESCE(SUM(pb.remaining_qty), 0)::numeric FROM product_batches pb WHERE pb.tenant_id = $1) AS batch_qty_sum,
    (SELECT COUNT(*)::bigint
     FROM purchase_items pi
     JOIN purchases pu ON pu.id = pi.purchase_id AND pu.tenant_id = pi.tenant_id
     WHERE pi.tenant_id = $1
       AND pi.product_id IS NOT NULL
       AND pu.status = 'COMPLETED'
       AND pu.expense_category <> 'OPERASIONAL') AS receipt_item_count,
    (SELECT COALESCE(MAX(pu.updated_at), TIMESTAMPTZ 'epoch')
     FROM purchase_items pi
     JOIN purchases pu ON pu.id = pi.purchase_id AND pu.tenant_id = pi.tenant_id
     WHERE pi.tenant_id = $1
       AND pi.product_id IS NOT NULL
       AND pu.status = 'COMPLETED'
       AND pu.expense_category <> 'OPERASIONAL') AS receipt_max_updated_at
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

-- name: FindRemovedProductUnitWithCustomerPrices :one
SELECT pu.unit_name
FROM product_units pu
JOIN customer_prices cp
  ON cp.product_unit_id = pu.id
 AND cp.tenant_id = pu.tenant_id
WHERE pu.tenant_id = $1
  AND pu.product_id = $2
  AND NOT (pu.unit_name = ANY($3::text[]))
LIMIT 1;

-- name: DeleteRemovedProductUnits :exec
DELETE FROM product_units
WHERE tenant_id = $1
  AND product_id = $2
  AND NOT (unit_name = ANY($3::text[]));

-- name: HasActiveOpnameForProduct :one
SELECT EXISTS (
    SELECT 1
    FROM opname_items oi
    JOIN opname_sessions os
      ON os.id = oi.session_id
     AND os.tenant_id = oi.tenant_id
    WHERE oi.tenant_id = $1
      AND oi.product_id = $2
      AND os.status <> 'APPROVED'
) AS has_active_opname;

-- name: ListProductBatchesByTenant :many
SELECT * FROM product_batches
WHERE tenant_id = $1
ORDER BY product_id ASC, expiry_date ASC NULLS LAST, received_at ASC;

-- name: ListProductBatchesByProduct :many
SELECT * FROM product_batches
WHERE tenant_id = $1 AND product_id = $2
ORDER BY expiry_date ASC NULLS LAST, received_at ASC;

-- name: ListProductBatchOwnerMetaByTenant :many
SELECT
    pb.id AS batch_id,
    COALESCE(s.name, '')::text AS supplier_name,
    pu.purchase_date,
    COALESCE(pu.receipt_photo_url, '')::text AS receipt_photo_url,
    EXISTS (
        SELECT 1
        FROM order_item_batches oib
        WHERE oib.tenant_id = pb.tenant_id
          AND oib.batch_id = pb.id
    ) AS has_sales
FROM product_batches pb
LEFT JOIN purchases pu
    ON pu.id = pb.purchase_id
   AND pu.tenant_id = pb.tenant_id
LEFT JOIN suppliers s
    ON s.id = COALESCE(pb.supplier_id, pu.supplier_id)
   AND s.tenant_id = pb.tenant_id
WHERE pb.tenant_id = $1;

-- name: ListProductBatchOwnerMetaByProduct :many
SELECT
    pb.id AS batch_id,
    COALESCE(s.name, '')::text AS supplier_name,
    pu.purchase_date,
    COALESCE(pu.receipt_photo_url, '')::text AS receipt_photo_url,
    EXISTS (
        SELECT 1
        FROM order_item_batches oib
        WHERE oib.tenant_id = pb.tenant_id
          AND oib.batch_id = pb.id
    ) AS has_sales
FROM product_batches pb
LEFT JOIN purchases pu
    ON pu.id = pb.purchase_id
   AND pu.tenant_id = pb.tenant_id
LEFT JOIN suppliers s
    ON s.id = COALESCE(pb.supplier_id, pu.supplier_id)
   AND s.tenant_id = pb.tenant_id
WHERE pb.tenant_id = $1
  AND pb.product_id = $2;

-- name: ListProductReceiptMetaByTenant :many
SELECT DISTINCT ON (pi.product_id)
    pi.product_id,
    pu.id AS last_purchase_id,
    pu.purchase_date AS last_purchase_date,
    COALESCE(s.id::text, '')::text AS last_supplier_id,
    COALESCE(s.name, '')::text AS last_supplier_name,
    pi.unit_name AS last_receipt_unit,
    pi.unit_cost AS last_receipt_unit_cost,
    COALESCE(
        NULLIF(BTRIM(pu.receipt_photo_url), ''),
        (SELECT COALESCE(NULLIF(BTRIM(pp.photo_url), ''), NULLIF(BTRIM(pp.photo_key), ''))
         FROM purchase_photos pp
         WHERE pp.tenant_id = pu.tenant_id
           AND pp.purchase_id = pu.id
         ORDER BY pp.page_order ASC, pp.created_at ASC
         LIMIT 1),
        ''
    )::text AS last_receipt_photo_url
FROM purchase_items pi
JOIN purchases pu
    ON pu.id = pi.purchase_id
   AND pu.tenant_id = pi.tenant_id
LEFT JOIN suppliers s
    ON s.id = pu.supplier_id
   AND s.tenant_id = pu.tenant_id
WHERE pi.tenant_id = $1
  AND pi.product_id IS NOT NULL
  AND pu.status = 'COMPLETED'
  AND pu.accounting_role = 'PRIMARY'
  AND pu.expense_category <> 'OPERASIONAL'
ORDER BY pi.product_id, pu.purchase_date DESC, pu.created_at DESC, pi.id DESC;

-- name: GetProductReceiptMetaByProduct :one
SELECT
    pi.product_id,
    pu.id AS last_purchase_id,
    pu.purchase_date AS last_purchase_date,
    COALESCE(s.id::text, '')::text AS last_supplier_id,
    COALESCE(s.name, '')::text AS last_supplier_name,
    pi.unit_name AS last_receipt_unit,
    pi.unit_cost AS last_receipt_unit_cost,
    COALESCE(
        NULLIF(BTRIM(pu.receipt_photo_url), ''),
        (SELECT COALESCE(NULLIF(BTRIM(pp.photo_url), ''), NULLIF(BTRIM(pp.photo_key), ''))
         FROM purchase_photos pp
         WHERE pp.tenant_id = pu.tenant_id
           AND pp.purchase_id = pu.id
         ORDER BY pp.page_order ASC, pp.created_at ASC
         LIMIT 1),
        ''
    )::text AS last_receipt_photo_url
FROM purchase_items pi
JOIN purchases pu
    ON pu.id = pi.purchase_id
   AND pu.tenant_id = pi.tenant_id
LEFT JOIN suppliers s
    ON s.id = pu.supplier_id
   AND s.tenant_id = pu.tenant_id
WHERE pi.tenant_id = $1
  AND pi.product_id = $2
  AND pu.status = 'COMPLETED'
  AND pu.accounting_role = 'PRIMARY'
  AND pu.expense_category <> 'OPERASIONAL'
ORDER BY pu.purchase_date DESC, pu.created_at DESC, pi.id DESC
LIMIT 1;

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

-- name: ConvertProductBatchBaseUnit :one
UPDATE product_batches
SET remaining_qty = $4,
    unit_cost = $5
WHERE id = $1 AND tenant_id = $2 AND product_id = $3
RETURNING *;

-- name: DeleteProductBatchesByProduct :exec
DELETE FROM product_batches
WHERE tenant_id = $1 AND product_id = $2;

-- name: DeleteUnusedProductBatchByCode :execrows
DELETE FROM product_batches pb
WHERE pb.tenant_id = $1
  AND pb.product_id = $2
  AND pb.batch_code = $3
  AND pb.remaining_qty <= 0
  AND pb.purchase_id IS NULL
  AND NOT EXISTS (
      SELECT 1
      FROM order_item_batches oib
      WHERE oib.tenant_id = pb.tenant_id
        AND oib.batch_id = pb.id
  );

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

-- name: ListProductFieldChangesWithActorByProduct :many
SELECT
    pfc.id,
    pfc.tenant_id,
    pfc.product_id,
    pfc.field_name,
    pfc.old_value,
    pfc.new_value,
    pfc.actor_id,
    pfc.source_context,
    pfc.created_at,
    COALESCE(u.full_name, '')::text AS actor_name
FROM product_field_changes pfc
LEFT JOIN users u
    ON u.id = pfc.actor_id
   AND u.tenant_id = pfc.tenant_id
WHERE pfc.tenant_id = $1
  AND pfc.product_id = $2
ORDER BY pfc.created_at DESC;

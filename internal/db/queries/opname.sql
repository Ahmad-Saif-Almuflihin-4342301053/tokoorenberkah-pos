-- =========================================================
-- LOKASI 2 LAPIS (AREA UTAMA -> TITIK SIMPAN)
-- =========================================================

-- name: ListStorageAreasByTenant :many
SELECT * FROM storage_areas
WHERE tenant_id = $1
ORDER BY sort_order ASC, name ASC;

-- name: GetStorageAreaByID :one
SELECT * FROM storage_areas
WHERE id = $1 AND tenant_id = $2
LIMIT 1;

-- name: CreateStorageArea :one
INSERT INTO storage_areas (
    tenant_id,
    name,
    sort_order
) VALUES (
    $1, $2, $3
)
ON CONFLICT DO NOTHING
RETURNING *;

-- name: ListStorageLocationsByTenant :many
SELECT
    l.id,
    l.tenant_id,
    l.area_id,
    a.name AS area_name,
    a.sort_order AS area_sort_order,
    l.code,
    l.name,
    l.sort_order,
    l.is_active,
    l.last_opname_at,
    l.created_at,
    l.updated_at,
    (
        SELECT COUNT(DISTINCT p.id)::bigint
        FROM products p
        WHERE p.tenant_id = l.tenant_id
          AND p.is_active = TRUE
          AND (
              p.location_id = l.id
              OR EXISTS (
                  SELECT 1 FROM product_batches b
                  WHERE b.tenant_id = p.tenant_id
                    AND b.product_id = p.id
                    AND b.location_id = l.id
                    AND b.remaining_qty > 0
              )
          )
    ) AS sku_count,
    (
        SELECT s.id
        FROM opname_sessions s
        WHERE s.tenant_id = l.tenant_id
          AND s.location_id = l.id
          AND s.status <> 'APPROVED'
        ORDER BY s.created_at DESC
        LIMIT 1
    ) AS active_session_id
FROM storage_locations l
JOIN storage_areas a
  ON a.id = l.area_id
 AND a.tenant_id = l.tenant_id
WHERE l.tenant_id = $1
ORDER BY a.sort_order ASC, a.name ASC, l.last_opname_at ASC NULLS FIRST, l.sort_order ASC, l.name ASC;

-- name: GetStorageLocationByID :one
SELECT
    l.*,
    a.name AS area_name
FROM storage_locations l
JOIN storage_areas a
  ON a.id = l.area_id
 AND a.tenant_id = l.tenant_id
WHERE l.id = $1 AND l.tenant_id = $2
LIMIT 1;

-- name: LockStorageLocationByID :one
SELECT * FROM storage_locations
WHERE id = $1 AND tenant_id = $2
FOR UPDATE;

-- name: GetStorageLocationByCode :one
SELECT * FROM storage_locations
WHERE tenant_id = $1 AND code = $2
LIMIT 1;

-- name: CreateStorageLocation :one
INSERT INTO storage_locations (
    tenant_id,
    area_id,
    code,
    name,
    sort_order
) VALUES (
    $1, $2, $3, $4, $5
)
RETURNING *;

-- name: UpdateStorageLocation :one
UPDATE storage_locations
SET code = $3,
    name = $4,
    sort_order = $5,
    is_active = $6,
    updated_at = NOW()
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: TouchStorageLocationOpname :exec
UPDATE storage_locations
SET last_opname_at = NOW(),
    updated_at = NOW()
WHERE id = $1 AND tenant_id = $2;

-- name: UpdateProductLocation :one
UPDATE products
SET location_id = $3,
    updated_at = NOW()
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: GetProductBatchByID :one
SELECT * FROM product_batches
WHERE id = $1 AND tenant_id = $2
LIMIT 1;

-- name: LockProductBatchByID :one
SELECT * FROM product_batches
WHERE id = $1 AND tenant_id = $2
FOR UPDATE;

-- name: UpdateProductBatchLocation :one
UPDATE product_batches
SET location_id = $3
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: MoveUnassignedProductBatchesLocation :exec
UPDATE product_batches
SET location_id = $3
WHERE tenant_id = $1
  AND product_id = $2
  AND location_id IS NULL;

-- =========================================================
-- STOK OPNAME PER RAK
-- =========================================================

-- name: ListOpnameProductsAtLocation :many
SELECT
    p.id AS product_id,
    p.name AS product_name,
    p.base_unit,
    p.current_stock,
    p.cost_price
FROM products p
WHERE p.tenant_id = $1
  AND p.is_active = TRUE
  AND p.location_id = $2
ORDER BY p.name ASC, p.id ASC;

-- name: ListOpnameBatchesAtLocation :many
SELECT
    b.id AS batch_id,
    b.product_id,
    b.batch_code,
    b.expiry_date,
    b.remaining_qty,
    b.unit_cost,
    p.name AS product_name,
    p.base_unit
FROM product_batches b
JOIN products p
  ON p.id = b.product_id
 AND p.tenant_id = b.tenant_id
WHERE b.tenant_id = $1
  AND p.is_active = TRUE
  AND b.remaining_qty > 0
  AND (
      b.location_id = $2
      OR (b.location_id IS NULL AND p.location_id = $2)
  )
ORDER BY p.name ASC, p.id ASC, b.expiry_date ASC NULLS LAST, b.received_at ASC;

-- name: CreateOpnameSession :one
INSERT INTO opname_sessions (
    tenant_id,
    location_id,
    note,
    created_by
) VALUES (
    $1, $2, $3, $4
)
RETURNING *;

-- name: GetActiveOpnameSessionByLocation :one
SELECT * FROM opname_sessions
WHERE tenant_id = $1
  AND location_id = $2
  AND status <> 'APPROVED'
ORDER BY created_at DESC
LIMIT 1;

-- name: ListOpnameSessionsByTenant :many
SELECT
    s.id,
    s.tenant_id,
    s.location_id,
    s.status,
    s.note,
    s.created_by,
    s.submitted_by,
    s.submitted_at,
    s.reviewed_by,
    s.reviewed_at,
    s.review_note,
    s.created_at,
    s.updated_at,
    l.name AS location_name,
    l.code AS location_code,
    a.name AS area_name,
    COALESCE(cu.full_name, '') AS created_by_name,
    (
        SELECT COUNT(*)::bigint
        FROM opname_items i
        WHERE i.tenant_id = s.tenant_id AND i.session_id = s.id
    ) AS item_count,
    (
        SELECT COUNT(*)::bigint
        FROM opname_items i
        WHERE i.tenant_id = s.tenant_id AND i.session_id = s.id AND i.counted_qty IS NOT NULL
    ) AS counted_count
FROM opname_sessions s
JOIN storage_locations l
  ON l.id = s.location_id
 AND l.tenant_id = s.tenant_id
JOIN storage_areas a
  ON a.id = l.area_id
 AND a.tenant_id = s.tenant_id
LEFT JOIN users cu
  ON cu.id = s.created_by
 AND cu.tenant_id = s.tenant_id
WHERE s.tenant_id = $1
  AND ($2::text = '' OR s.status = $2::text)
  AND (sqlc.narg('location_id')::uuid IS NULL OR s.location_id = sqlc.narg('location_id')::uuid)
  AND (
      sqlc.narg('viewer_id')::uuid IS NULL
      OR s.created_by = sqlc.narg('viewer_id')::uuid
      OR s.submitted_by = sqlc.narg('viewer_id')::uuid
  )
ORDER BY s.created_at DESC
LIMIT $3;

-- name: GetOpnameSessionByID :one
SELECT
    s.*,
    l.name AS location_name,
    l.code AS location_code,
    a.name AS area_name,
    COALESCE(cu.full_name, '') AS created_by_name,
    COALESCE(su.full_name, '') AS submitted_by_name,
    COALESCE(ru.full_name, '') AS reviewed_by_name
FROM opname_sessions s
JOIN storage_locations l
  ON l.id = s.location_id
 AND l.tenant_id = s.tenant_id
JOIN storage_areas a
  ON a.id = l.area_id
 AND a.tenant_id = s.tenant_id
LEFT JOIN users cu
  ON cu.id = s.created_by
 AND cu.tenant_id = s.tenant_id
LEFT JOIN users su
  ON su.id = s.submitted_by
 AND su.tenant_id = s.tenant_id
LEFT JOIN users ru
  ON ru.id = s.reviewed_by
 AND ru.tenant_id = s.tenant_id
WHERE s.id = $1 AND s.tenant_id = $2;

-- name: LockOpnameSessionByID :one
SELECT * FROM opname_sessions
WHERE id = $1 AND tenant_id = $2
FOR UPDATE;

-- name: SubmitOpnameSession :one
UPDATE opname_sessions
SET status = 'MENUNGGU_REVIEW',
    submitted_by = $3,
    submitted_at = NOW(),
    updated_at = NOW()
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: RecountOpnameSession :one
UPDATE opname_sessions
SET status = 'NEEDS_RECOUNT',
    reviewed_by = $3,
    reviewed_at = NOW(),
    review_note = $4,
    updated_at = NOW()
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: ApproveOpnameSession :one
UPDATE opname_sessions
SET status = 'APPROVED',
    reviewed_by = $3,
    reviewed_at = NOW(),
    review_note = $4,
    updated_at = NOW()
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: CreateOpnameItem :one
INSERT INTO opname_items (
    tenant_id,
    session_id,
    product_id,
    batch_id,
    layer_label,
    system_qty
) VALUES (
    $1, $2, $3, $4, $5, $6
)
RETURNING *;

-- name: ListOpnameItemsBySession :many
SELECT
    i.id,
    i.tenant_id,
    i.session_id,
    i.product_id,
    i.batch_id,
    i.layer_label,
    i.system_qty,
    i.counted_qty,
    i.reason,
    i.recount_requested,
    i.owner_note,
    i.counted_by,
    i.counted_at,
    i.created_at,
    i.updated_at,
    p.name AS product_name,
    p.base_unit,
    COALESCE(b.unit_cost, p.cost_price) AS unit_cost,
    b.expiry_date
FROM opname_items i
JOIN products p
  ON p.id = i.product_id
 AND p.tenant_id = i.tenant_id
LEFT JOIN product_batches b
  ON b.id = i.batch_id
 AND b.tenant_id = i.tenant_id
WHERE i.tenant_id = $1 AND i.session_id = $2
ORDER BY p.name ASC, p.id ASC, b.expiry_date ASC NULLS LAST, i.created_at ASC;

-- name: ListOpnameItemsForUpdate :many
SELECT * FROM opname_items
WHERE tenant_id = $1 AND session_id = $2
ORDER BY product_id ASC, batch_id ASC NULLS FIRST
FOR UPDATE;

-- name: UpdateOpnameItemCount :one
UPDATE opname_items
SET counted_qty = $4,
    reason = $5,
    recount_requested = FALSE,
    counted_by = $6,
    counted_at = NOW(),
    updated_at = NOW()
WHERE id = $1 AND session_id = $2 AND tenant_id = $3
RETURNING *;

-- name: MarkOpnameItemRecount :exec
UPDATE opname_items
SET recount_requested = TRUE,
    owner_note = $4,
    updated_at = NOW()
WHERE id = $1 AND session_id = $2 AND tenant_id = $3;

-- name: UpdateProductStockByID :one
UPDATE products
SET current_stock = $3,
    updated_at = NOW()
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: UpdateProductBatchRemainingByID :one
UPDATE product_batches
SET remaining_qty = $3
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: InsertOpnameStockMovement :one
INSERT INTO stock_movements (
    tenant_id,
    product_id,
    batch_id,
    location_id,
    movement_type,
    qty_delta,
    unit_cost,
    loss_amount,
    reference_id,
    reason,
    created_by
) VALUES (
    $1, $2, $3, $4, 'ADJUSTMENT', $5, $6, 0, $7, $8, $9
)
RETURNING *;

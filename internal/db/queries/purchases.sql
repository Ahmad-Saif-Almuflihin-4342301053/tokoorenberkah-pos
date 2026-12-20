-- =========================================================
-- SUPPLIERS
-- =========================================================

-- name: ListSuppliersByTenant :many
SELECT * FROM suppliers
WHERE tenant_id = $1
ORDER BY is_active DESC, name ASC;

-- name: GetSupplierByID :one
SELECT * FROM suppliers
WHERE id = $1 AND tenant_id = $2
LIMIT 1;

-- name: CreateSupplier :one
INSERT INTO suppliers (
    tenant_id,
    name,
    phone,
    address,
    notes,
    is_active
) VALUES (
    $1, $2, $3, $4, $5, $6
)
RETURNING *;

-- name: UpdateSupplier :one
UPDATE suppliers
SET name = $3,
    phone = $4,
    address = $5,
    notes = $6,
    is_active = $7,
    updated_at = NOW()
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- =========================================================
-- PURCHASES
-- =========================================================

-- name: ListPurchasesByTenant :many
SELECT
    p.id,
    p.tenant_id,
    p.supplier_id,
    COALESCE(s.name, '') AS supplier_name,
    p.invoice_no,
    p.purchase_date,
    p.total_amount,
    p.payment_status,
    p.status,
    p.receipt_photo_url,
    p.notes,
    p.created_by,
    p.created_at,
    p.updated_at
FROM purchases p
LEFT JOIN suppliers s ON s.id = p.supplier_id AND s.tenant_id = p.tenant_id
WHERE p.tenant_id = $1
  AND ($2::text = '' OR p.status = $2::text)
  AND (sqlc.narg('supplier_id')::uuid IS NULL OR p.supplier_id = sqlc.narg('supplier_id')::uuid)
ORDER BY p.purchase_date DESC, p.created_at DESC
LIMIT $3;

-- name: GetPurchaseByID :one
SELECT
    p.id,
    p.tenant_id,
    p.supplier_id,
    COALESCE(s.name, '') AS supplier_name,
    p.invoice_no,
    p.purchase_date,
    p.total_amount,
    p.payment_status,
    p.status,
    p.receipt_photo_url,
    p.notes,
    p.created_by,
    p.created_at,
    p.updated_at
FROM purchases p
LEFT JOIN suppliers s ON s.id = p.supplier_id AND s.tenant_id = p.tenant_id
WHERE p.id = $1 AND p.tenant_id = $2
LIMIT 1;

-- name: LockPurchaseByID :one
SELECT * FROM purchases
WHERE id = $1 AND tenant_id = $2
FOR UPDATE;

-- name: CreatePurchase :one
INSERT INTO purchases (
    tenant_id,
    supplier_id,
    invoice_no,
    purchase_date,
    total_amount,
    payment_status,
    status,
    receipt_photo_url,
    notes,
    created_by
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
)
RETURNING *;

-- name: UpdatePurchase :one
UPDATE purchases
SET supplier_id = $3,
    invoice_no = $4,
    purchase_date = $5,
    total_amount = $6,
    payment_status = $7,
    status = $8,
    receipt_photo_url = $9,
    notes = $10,
    updated_at = NOW()
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- name: UpdatePurchaseReceiptPhoto :one
UPDATE purchases
SET receipt_photo_url = $3,
    updated_at = NOW()
WHERE id = $1 AND tenant_id = $2
RETURNING *;

-- =========================================================
-- PURCHASE ITEMS
-- =========================================================

-- name: ListPurchaseItemsByPurchase :many
SELECT * FROM purchase_items
WHERE tenant_id = $1 AND purchase_id = $2
ORDER BY id ASC;

-- name: ListPurchaseItemsByPurchases :many
SELECT * FROM purchase_items
WHERE tenant_id = $1 AND purchase_id = ANY($2::uuid[])
ORDER BY purchase_id ASC, id ASC;

-- name: CreatePurchaseItem :one
INSERT INTO purchase_items (
    tenant_id,
    purchase_id,
    product_id,
    raw_item_name,
    unit_name,
    qty,
    unit_cost,
    subtotal,
    expiry_date,
    batch_id
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
)
RETURNING *;

-- name: UpdatePurchaseItemBatch :exec
UPDATE purchase_items
SET batch_id = $4
WHERE id = $1 AND tenant_id = $2 AND purchase_id = $3;

-- =========================================================
-- BATCH TRACEABILITY LINKS
-- =========================================================

-- name: CreateProductBatchFromPurchase :one
INSERT INTO product_batches (
    tenant_id,
    product_id,
    batch_code,
    expiry_date,
    initial_qty,
    remaining_qty,
    unit_cost,
    notes,
    received_at,
    supplier_id,
    purchase_id
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11
)
RETURNING *;

-- name: UpdateProductBatchesSupplierByPurchase :exec
UPDATE product_batches
SET supplier_id = $3
WHERE tenant_id = $1 AND purchase_id = $2;

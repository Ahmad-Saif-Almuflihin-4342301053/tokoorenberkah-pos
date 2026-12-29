package purchases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const extraMetaHistoricalSellPricesKey = "historical_sell_prices"

// ProductPurchaseHistoryEntry summarizes one COMPLETED PRIMARY purchase line linked to a product.
type ProductPurchaseHistoryEntry struct {
	PurchaseID          string   `json:"purchase_id"`
	PurchaseItemID      string   `json:"purchase_item_id"`
	InvoiceNo           string   `json:"invoice_no"`
	PurchaseDate        string   `json:"purchase_date"`
	SupplierName        string   `json:"supplier_name"`
	PaymentStatus       string   `json:"payment_status"`
	AffectStock         bool     `json:"affect_stock"`
	PhotoURL            string   `json:"photo_url,omitempty"`
	RawItemName         string   `json:"raw_item_name"`
	UnitName            string   `json:"unit_name"`
	Qty                 float64  `json:"qty"`
	UnitCost            float64  `json:"unit_cost"`
	Subtotal            int64    `json:"subtotal"`
	UnitConversion      float64  `json:"unit_conversion"`
	BaseQty             float64  `json:"base_qty"`
	HPPPerBase          float64  `json:"hpp_per_base"`
	ExpiryDate          string   `json:"expiry_date,omitempty"`
	BatchID             string   `json:"batch_id,omitempty"`
	BatchCode           string   `json:"batch_code,omitempty"`
	BatchInitialQty     *float64 `json:"batch_initial_qty,omitempty"`
	BatchRemainingQty   *float64 `json:"batch_remaining_qty,omitempty"`
	HistoricalSellPrice *int64   `json:"historical_sell_price,omitempty"`
}

// ProductPurchaseHistoryResult holds product-level traceability across all linked purchases.
type ProductPurchaseHistoryResult struct {
	ProductID string                        `json:"product_id"`
	BaseUnit  string                        `json:"base_unit"`
	Entries   []ProductPurchaseHistoryEntry `json:"entries"`
}

// UpdatePurchaseItemMetaInput updates optional per-note expiry date and/or historical sell price
// without reopening the purchase or mutating active POS retail prices.
type UpdatePurchaseItemMetaInput struct {
	ExpiryDate          *string `json:"expiry_date,omitempty"`
	HistoricalSellPrice *int64  `json:"historical_sell_price,omitempty"`
}

// UpdatePurchaseItemMetaResult echoes the persisted item meta values.
type UpdatePurchaseItemMetaResult struct {
	PurchaseID          string `json:"purchase_id"`
	PurchaseItemID      string `json:"purchase_item_id"`
	ExpiryDate          string `json:"expiry_date,omitempty"`
	HistoricalSellPrice *int64 `json:"historical_sell_price,omitempty"`
	TrackExpiryEnabled  bool   `json:"track_expiry_enabled"`
}

// ListProductPurchaseHistory returns all COMPLETED PRIMARY purchase lines linked to productID, newest first.
func (s *Service) ListProductPurchaseHistory(
	ctx context.Context,
	tenantID, productID pgtype.UUID,
) (ProductPurchaseHistoryResult, error) {
	var baseUnit string
	if err := s.pool.QueryRow(ctx, `
		SELECT base_unit FROM products WHERE id = $1 AND tenant_id = $2
	`, productID, tenantID).Scan(&baseUnit); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ProductPurchaseHistoryResult{}, ErrProductNotFound
		}
		return ProductPurchaseHistoryResult{}, fmt.Errorf("lookup product for history: %w", err)
	}

	rows, err := s.pool.Query(ctx, `
		SELECT
			p.id,
			pi.id,
			COALESCE(p.invoice_no, ''),
			p.purchase_date,
			COALESCE(s.name, ''),
			COALESCE(p.payment_status, 'UNKNOWN'),
			COALESCE(p.affect_stock, true),
			COALESCE(
				(SELECT pp.photo_url FROM purchase_photos pp WHERE pp.tenant_id = p.tenant_id AND pp.purchase_id = p.id ORDER BY pp.page_order ASC, pp.created_at ASC LIMIT 1),
				NULLIF(p.receipt_photo_url, ''),
				''
			),
			COALESCE(pi.raw_item_name, ''),
			COALESCE(pi.unit_name, 'PCS'),
			pi.qty,
			pi.unit_cost,
			pi.subtotal,
			COALESCE(pu.conversion_qty, 0),
			pi.expiry_date,
			pi.batch_id,
			COALESCE(pb.batch_code, ''),
			pb.expiry_date,
			pb.initial_qty,
			pb.remaining_qty,
			p.extra_metadata
		FROM purchase_items pi
		JOIN purchases p
		  ON p.id = pi.purchase_id
		 AND p.tenant_id = pi.tenant_id
		LEFT JOIN suppliers s
		  ON s.id = p.supplier_id
		 AND s.tenant_id = p.tenant_id
		LEFT JOIN product_batches pb
		  ON pb.id = pi.batch_id
		 AND pb.tenant_id = pi.tenant_id
		LEFT JOIN product_units pu
		  ON pu.tenant_id = pi.tenant_id
		 AND pu.product_id = pi.product_id
		 AND UPPER(pu.unit_name) = UPPER(pi.unit_name)
		WHERE pi.tenant_id = $1
		  AND pi.product_id = $2
		  AND p.status = 'COMPLETED'
		  AND p.accounting_role = 'PRIMARY'
		ORDER BY p.purchase_date DESC, p.created_at DESC, pi.id ASC
		LIMIT 100
	`, tenantID, productID)
	if err != nil {
		return ProductPurchaseHistoryResult{}, fmt.Errorf("list product purchase history: %w", err)
	}
	defer rows.Close()

	entries := make([]ProductPurchaseHistoryEntry, 0)
	for rows.Next() {
		var (
			e           ProductPurchaseHistoryEntry
			purID       pgtype.UUID
			itemID      pgtype.UUID
			pDate       pgtype.Date
			rawPhoto    string
			qtyNum      pgtype.Numeric
			costNum     pgtype.Numeric
			convNum     pgtype.Numeric
			itemExp     pgtype.Date
			batchID     pgtype.UUID
			batchExp    pgtype.Date
			batchInit   pgtype.Numeric
			batchRemain pgtype.Numeric
			extraRaw    []byte
		)
		if err := rows.Scan(
			&purID, &itemID, &e.InvoiceNo, &pDate, &e.SupplierName, &e.PaymentStatus, &e.AffectStock,
			&rawPhoto, &e.RawItemName, &e.UnitName, &qtyNum, &costNum, &e.Subtotal, &convNum,
			&itemExp, &batchID, &e.BatchCode, &batchExp, &batchInit, &batchRemain, &extraRaw,
		); err != nil {
			return ProductPurchaseHistoryResult{}, fmt.Errorf("scan product purchase history: %w", err)
		}

		e.PurchaseID = purID.String()
		e.PurchaseItemID = itemID.String()
		if pDate.Valid {
			e.PurchaseDate = pDate.Time.Format("2006-01-02")
		}
		e.PhotoURL = normalizeMediaURL(rawPhoto)
		e.Qty = db.FloatFromNumeric(qtyNum)
		e.UnitCost = RoundCost4(db.FloatFromNumeric(costNum))
		e.UnitConversion = computeEffectiveHistoryConv(e.UnitName, baseUnit, db.FloatFromNumeric(convNum))
		e.BaseQty = RoundQty3(e.Qty * e.UnitConversion)
		if e.UnitConversion > 0 && e.UnitCost > 0 {
			e.HPPPerBase = RoundCost4(e.UnitCost / e.UnitConversion)
		}
		if batchExp.Valid {
			e.ExpiryDate = batchExp.Time.Format("2006-01-02")
		} else if itemExp.Valid {
			e.ExpiryDate = itemExp.Time.Format("2006-01-02")
		}
		if batchID.Valid {
			e.BatchID = batchID.String()
			if batchInit.Valid {
				v := db.FloatFromNumeric(batchInit)
				e.BatchInitialQty = &v
			}
			if batchRemain.Valid {
				v := db.FloatFromNumeric(batchRemain)
				e.BatchRemainingQty = &v
			}
		}
		e.HistoricalSellPrice = readHistoricalSellPrice(extraRaw, e.PurchaseItemID)
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return ProductPurchaseHistoryResult{}, fmt.Errorf("iterate product purchase history: %w", err)
	}

	return ProductPurchaseHistoryResult{
		ProductID: productID.String(),
		BaseUnit:  baseUnit,
		Entries:   entries,
	}, nil
}

func computeEffectiveHistoryConv(unitName, baseUnit string, rawConv float64) float64 {
	if rawConv > 0 {
		return rawConv
	}
	if strings.EqualFold(strings.TrimSpace(unitName), strings.TrimSpace(baseUnit)) {
		return 1
	}
	return 1
}

func readHistoricalSellPrice(extraRaw []byte, itemID string) *int64 {
	if len(extraRaw) == 0 || itemID == "" {
		return nil
	}
	var meta map[string]any
	if err := json.Unmarshal(extraRaw, &meta); err != nil {
		return nil
	}
	rawMap, ok := meta[extraMetaHistoricalSellPricesKey].(map[string]any)
	if !ok {
		return nil
	}
	val, exists := rawMap[itemID]
	if !exists || val == nil {
		return nil
	}
	switch v := val.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			return nil
		}
		n := int64(math.Round(v))
		return &n
	case int64:
		if v <= 0 {
			return nil
		}
		n := v
		return &n
	default:
		return nil
	}
}

func setHistoricalSellPrice(meta map[string]any, itemID string, price *int64) {
	if meta == nil {
		return
	}
	var prices map[string]any
	if existing, ok := meta[extraMetaHistoricalSellPricesKey].(map[string]any); ok {
		prices = existing
	} else {
		prices = make(map[string]any)
	}
	if price == nil || *price <= 0 {
		delete(prices, itemID)
	} else {
		prices[itemID] = *price
	}
	if len(prices) == 0 {
		delete(meta, extraMetaHistoricalSellPricesKey)
	} else {
		meta[extraMetaHistoricalSellPricesKey] = prices
	}
}

// UpdatePurchaseItemMeta atomically updates expiry_date (syncing product_batches & products.track_expiry)
// and/or historical_sell_price stored in purchases.extra_metadata, without touching active POS prices.
func (s *Service) UpdatePurchaseItemMeta(
	ctx context.Context,
	tenantID, purchaseID, itemID pgtype.UUID,
	in UpdatePurchaseItemMetaInput,
) (UpdatePurchaseItemMetaResult, error) {
	if in.ExpiryDate == nil && in.HistoricalSellPrice == nil {
		return UpdatePurchaseItemMetaResult{}, fmt.Errorf("%w: tidak ada field yang diperbarui", ErrInvalidInput)
	}
	if in.HistoricalSellPrice != nil && *in.HistoricalSellPrice < 0 {
		return UpdatePurchaseItemMetaResult{}, fmt.Errorf("%w: harga jual histori tidak boleh negatif", ErrInvalidInput)
	}

	var parsedExp pgtype.Date
	if in.ExpiryDate != nil && strings.TrimSpace(*in.ExpiryDate) != "" {
		d, err := parseItemExpiry(0, *in.ExpiryDate)
		if err != nil {
			return UpdatePurchaseItemMetaResult{}, err
		}
		parsedExp = d
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return UpdatePurchaseItemMetaResult{}, fmt.Errorf("begin update purchase item meta: %w", err)
	}
	defer tx.Rollback(ctx)

	var extraRaw []byte
	if err := tx.QueryRow(ctx, `
		SELECT extra_metadata
		FROM purchases
		WHERE id = $1 AND tenant_id = $2
		FOR UPDATE
	`, purchaseID, tenantID).Scan(&extraRaw); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return UpdatePurchaseItemMetaResult{}, ErrPurchaseNotFound
		}
		return UpdatePurchaseItemMetaResult{}, fmt.Errorf("lock purchase for item meta: %w", err)
	}

	var (
		productID pgtype.UUID
		batchID   pgtype.UUID
		curExp    pgtype.Date
	)
	if err := tx.QueryRow(ctx, `
		SELECT product_id, batch_id, expiry_date
		FROM purchase_items
		WHERE id = $1 AND purchase_id = $2 AND tenant_id = $3
		FOR UPDATE
	`, itemID, purchaseID, tenantID).Scan(&productID, &batchID, &curExp); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return UpdatePurchaseItemMetaResult{}, fmt.Errorf("%w: baris nota tidak ditemukan", ErrInvalidInput)
		}
		return UpdatePurchaseItemMetaResult{}, fmt.Errorf("lock purchase item for meta: %w", err)
	}

	res := UpdatePurchaseItemMetaResult{
		PurchaseID:     purchaseID.String(),
		PurchaseItemID: itemID.String(),
	}

	if in.ExpiryDate != nil {
		if _, err := tx.Exec(ctx, `
			UPDATE purchase_items SET expiry_date = $4
			WHERE id = $1 AND purchase_id = $2 AND tenant_id = $3
		`, itemID, purchaseID, tenantID, parsedExp); err != nil {
			return UpdatePurchaseItemMetaResult{}, fmt.Errorf("update purchase_items expiry_date: %w", err)
		}
		curExp = parsedExp
		if batchID.Valid {
			if _, err := tx.Exec(ctx, `
				UPDATE product_batches SET expiry_date = $3
				WHERE id = $1 AND tenant_id = $2
			`, batchID, tenantID, parsedExp); err != nil {
				return UpdatePurchaseItemMetaResult{}, fmt.Errorf("sync product_batches expiry_date: %w", err)
			}
		}
		if parsedExp.Valid && productID.Valid {
			if _, err := tx.Exec(ctx, `
				UPDATE products SET track_expiry = true, updated_at = NOW()
				WHERE id = $1 AND tenant_id = $2 AND track_expiry = false
			`, productID, tenantID); err != nil {
				return UpdatePurchaseItemMetaResult{}, fmt.Errorf("enable product track_expiry: %w", err)
			}
			res.TrackExpiryEnabled = true
		}
	}
	if curExp.Valid {
		res.ExpiryDate = curExp.Time.Format("2006-01-02")
	}

	meta := make(map[string]any)
	if len(extraRaw) > 0 {
		_ = json.Unmarshal(extraRaw, &meta)
	}
	if in.HistoricalSellPrice != nil {
		setHistoricalSellPrice(meta, itemID.String(), in.HistoricalSellPrice)
		metaJSON, err := json.Marshal(meta)
		if err != nil {
			return UpdatePurchaseItemMetaResult{}, fmt.Errorf("marshal extra_metadata: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE purchases SET extra_metadata = $3, updated_at = NOW()
			WHERE id = $1 AND tenant_id = $2
		`, purchaseID, tenantID, metaJSON); err != nil {
			return UpdatePurchaseItemMetaResult{}, fmt.Errorf("update purchase historical_sell_price: %w", err)
		}
	}
	res.HistoricalSellPrice = readHistoricalSellPrice(func() []byte {
		b, _ := json.Marshal(meta)
		return b
	}(), itemID.String())

	if err := tx.Commit(ctx); err != nil {
		return UpdatePurchaseItemMetaResult{}, fmt.Errorf("commit purchase item meta: %w", err)
	}
	return res, nil
}

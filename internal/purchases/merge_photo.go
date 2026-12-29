package purchases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// NonStandaloneDocTypes lists supporting document types that should be attached
// to a primary purchase invoice rather than recorded as standalone purchases.
var validMergeDocTypes = map[string]bool{
	DocTypeSuratJalan: true,
	DocTypePelunasan:  true,
	DocTypeSementara:  true,
	DocTypeRetur:      true,
	DocTypeKonsinyasi: true,
	DocTypeLanjutan:   true,
}

type MergeCandidateDTO struct {
	ID            string   `json:"id"`
	InvoiceNo     string   `json:"invoice_no"`
	SupplierName  string   `json:"supplier_name"`
	PurchaseDate  string   `json:"purchase_date"`
	Status        string   `json:"status"`
	PaymentStatus string   `json:"payment_status"`
	TotalAmount   int64    `json:"total_amount"`
	PhotoCount    int      `json:"photo_count"`
	PhotoURL      string   `json:"photo_url"`
	DocTypeToSet  string   `json:"doc_type_to_set"`
	Score         int      `json:"score"`
	Reasons       []string `json:"reasons"`
}

type MergeCandidatesResponse struct {
	PurchaseID      string              `json:"purchase_id"`
	DocKind         string              `json:"doc_kind"`
	IsNonStandalone bool                `json:"is_non_standalone"`
	Candidates      []MergeCandidateDTO `json:"candidates"`
}

type MergePhotoInput struct {
	TargetPurchaseID string `json:"target_purchase_id"`
	DocType          string `json:"doc_type"`
}

type MergePhotoResult struct {
	TargetPurchaseID string `json:"target_purchase_id"`
	MovedPhotoCount  int    `json:"moved_photo_count"`
	DocType          string `json:"doc_type"`
	ShouldReextract  bool   `json:"should_reextract"`
}

type mergeSourceInfo struct {
	id           pgtype.UUID
	parentID     pgtype.UUID
	supplierID   pgtype.UUID
	invoiceNo    string
	purchaseDate time.Time
	totalAmount  int64
	status       string
	docKind      string
	itemNames    []string
	hardFlags    []string
	photoCount   int
}

func isMergeDocType(dt string) bool {
	return validMergeDocTypes[strings.ToUpper(strings.TrimSpace(dt))]
}

func normalizeMergeDocType(raw, fallback string) string {
	dt := strings.ToUpper(strings.TrimSpace(raw))
	if validMergeDocTypes[dt] {
		return dt
	}
	fb := strings.ToUpper(strings.TrimSpace(fallback))
	if validMergeDocTypes[fb] {
		return fb
	}
	return DocTypeLanjutan
}

func normalizeMediaURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "data:") {
		return s
	}
	if strings.HasPrefix(s, "tenants/") || strings.HasPrefix(s, "receipts/") {
		return "/media/" + s
	}
	return "/" + s
}

func hasNonYearThreeDigitRun(tok string) bool {
	runs := strings.FieldsFunc(tok, func(r rune) bool { return !unicode.IsDigit(r) })
	for _, r := range runs {
		if len(r) >= 3 && r != "2024" && r != "2025" && r != "2026" && r != "2027" && r != "2028" {
			return true
		}
	}
	return false
}

func detectNonStandaloneDocKind(hardFlags, photoDocTypes []string, itemCount, totalAmount int64) string {
	for _, fl := range hardFlags {
		if strings.HasPrefix(fl, "dokumen_non_standar:") {
			k := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(fl, "dokumen_non_standar:")))
			if validMergeDocTypes[k] {
				if k == DocTypeSuratJalan && totalAmount > 0 && itemCount > 0 {
					continue
				}
				return k
			}
		}
	}
	// Only treat photo doc_types as non-standalone when ALL photos are supporting docs
	// (never when a supporting doc is already attached alongside an AUTO/FAKTUR page!).
	if len(photoDocTypes) > 0 && !(totalAmount > 0 && itemCount > 0) {
		allSupporting := true
		firstKind := ""
		for _, dt := range photoDocTypes {
			k := strings.ToUpper(strings.TrimSpace(dt))
			if !validMergeDocTypes[k] {
				allSupporting = false
				break
			}
			if firstKind == "" {
				firstKind = k
			}
		}
		if allSupporting && firstKind != "" {
			return firstKind
		}
	}
	hasEmptyItemsFlag := false
	for _, fl := range hardFlags {
		if fl == "item_kosong" {
			hasEmptyItemsFlag = true
			break
		}
	}
	if hasEmptyItemsFlag || (itemCount == 0 && totalAmount > 0) {
		return DocTypeLanjutan
	}
	return ""
}

func invoiceMatchTokens(invoiceNo string) []string {
	s := strings.ToUpper(strings.TrimSpace(invoiceNo))
	if s == "" {
		return nil
	}
	seen := make(map[string]struct{})
	add := func(tok string) {
		tok = strings.Trim(tok, " .-/_")
		if len(tok) < 4 {
			return
		}
		if tok == "2024" || tok == "2025" || tok == "2026" || tok == "2027" || tok == "2028" {
			return
		}
		// Reject pure MM/YY or YY/MM date-like pairs (e.g. "11/26", "09/26")
		// by requiring at least one non-year numeric run with >= 3 digits.
		if !hasNonYearThreeDigitRun(tok) {
			return
		}
		seen[tok] = struct{}{}
	}

	// Individual segments split by '-', '/', or whitespace (e.g. "SJ-26.09.330" -> "26.09.330")
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '-' || r == '/' || unicode.IsSpace(r)
	})
	for _, p := range parts {
		add(p)
	}
	// Adjacent slash/dash pairs (e.g. "DO-101/11/28" -> "101/11")
	slashParts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '/' || r == '-' || unicode.IsSpace(r)
	})
	for i := 0; i+1 < len(slashParts); i++ {
		if len(slashParts[i]) >= 2 && len(slashParts[i+1]) >= 2 {
			add(slashParts[i] + "/" + slashParts[i+1])
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func normalizeSimpleItemName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if len(s) < 4 {
		return ""
	}
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevSpace = false
		} else if !prevSpace && b.Len() > 0 {
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func extractItemNamesFromJSON(rawJSON []byte) []string {
	if len(rawJSON) == 0 {
		return nil
	}
	var doc struct {
		Items []struct {
			RawName     string `json:"raw_name"`
			RawItemName string `json:"raw_item_name"`
			Name        string `json:"name"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rawJSON, &doc); err != nil {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	for _, it := range doc.Items {
		name := strings.TrimSpace(it.RawName)
		if name == "" {
			name = strings.TrimSpace(it.RawItemName)
		}
		if name == "" {
			name = strings.TrimSpace(it.Name)
		}
		if norm := normalizeSimpleItemName(name); norm != "" {
			if _, ok := seen[norm]; !ok {
				seen[norm] = struct{}{}
				out = append(out, name)
			}
		}
	}
	return out
}

func extractStringSliceJSON(rawJSON []byte) []string {
	if len(rawJSON) == 0 {
		return nil
	}
	var arr []string
	if err := json.Unmarshal(rawJSON, &arr); err != nil {
		return nil
	}
	return arr
}

func scoreMergeCandidate(
	src mergeSourceInfo,
	candID pgtype.UUID,
	candParentID pgtype.UUID,
	candSupplierID pgtype.UUID,
	candSupplierName string,
	candInvoiceNo string,
	candDate time.Time,
	candTotalAmount int64,
	candItemNames []string,
	candItemCount int,
) (int, []string) {
	score := 0
	var reasons []string

	// 1. Overlapping core invoice code (+50)
	srcTokens := invoiceMatchTokens(src.invoiceNo)
	candTokens := invoiceMatchTokens(candInvoiceNo)
	matchedToken := ""
	candTokSet := make(map[string]struct{}, len(candTokens))
	for _, t := range candTokens {
		candTokSet[t] = struct{}{}
	}
	for _, st := range srcTokens {
		if _, ok := candTokSet[st]; ok {
			if len(st) > len(matchedToken) {
				matchedToken = st
			}
		}
	}
	if matchedToken != "" {
		score += 50
		reasons = append(reasons, fmt.Sprintf("kode \"%s\" sama", matchedToken))
	}

	// 2. Same supplier (+30)
	if src.supplierID.Valid && candSupplierID.Valid && src.supplierID == candSupplierID {
		score += 30
		if candSupplierName != "" {
			reasons = append(reasons, fmt.Sprintf("supplier sama (%s)", candSupplierName))
		} else {
			reasons = append(reasons, "supplier sama")
		}
	}

	// 3. Matching item name (+25)
	candNorms := make(map[string]string, len(candItemNames))
	for _, nm := range candItemNames {
		if n := normalizeSimpleItemName(nm); n != "" {
			candNorms[n] = nm
		}
	}
	matchedItem := ""
	for _, nm := range src.itemNames {
		n := normalizeSimpleItemName(nm)
		if n == "" {
			continue
		}
		if orig, ok := candNorms[n]; ok {
			matchedItem = orig
			break
		}
	}
	if matchedItem != "" {
		score += 25
		reasons = append(reasons, fmt.Sprintf("barang \"%s\" sama", matchedItem))
	}

	// 4. Tail continuation (0-item / LANJUTAN) pointing to Rp 0 invoice with items (+20)
	if src.docKind == DocTypeLanjutan && candTotalAmount == 0 && candItemCount > 0 {
		score += 20
		reasons = append(reasons, "nota tujuan belum ada total (Rp 0)")
	}

	// 5. Same photo session / parent_purchase_id (+15)
	sameSession := false
	if src.parentID.Valid && (candID == src.parentID || (candParentID.Valid && candParentID == src.parentID)) {
		sameSession = true
	} else if candParentID.Valid && candParentID == src.id {
		sameSession = true
	}
	if sameSession {
		score += 15
		reasons = append(reasons, "dari sesi foto yang sama")
	}

	// 6. Close purchase date (+10 <= 7d, +5 <= 35d)
	if !src.purchaseDate.IsZero() && !candDate.IsZero() {
		diffDays := int(math.Abs(src.purchaseDate.Sub(candDate).Hours()) / 24)
		if diffDays <= 7 {
			score += 10
			if diffDays == 0 {
				reasons = append(reasons, "tanggal nota sama")
			} else {
				reasons = append(reasons, fmt.Sprintf("tanggal berdekatan (%d hari)", diffDays))
			}
		} else if diffDays <= 35 {
			score += 5
		}
	}

	return score, reasons
}

// ListMergeCandidates suggests target purchase invoices to attach a non-standalone
// supporting document's photos onto (e.g. SURAT_JALAN, PELUNASAN, SEMENTARA, or 0-item LANJUTAN).
func (s *Service) ListMergeCandidates(
	ctx context.Context,
	tenantID, purchaseID pgtype.UUID,
	query string,
) (MergeCandidatesResponse, error) {
	var (
		src              mergeSourceInfo
		rawExtJSON       []byte
		rawFlagsJSON     []byte
		savedItemCount   int64
		photoDocTypes    []string
	)
	src.id = purchaseID
	err := s.pool.QueryRow(ctx, `
		SELECT
		    p.parent_purchase_id,
		    p.supplier_id,
		    p.invoice_no,
		    p.purchase_date,
		    p.total_amount,
		    p.status,
		    (SELECT COUNT(*) FROM purchase_photos ph WHERE ph.tenant_id = p.tenant_id AND ph.purchase_id = p.id),
		    (SELECT COUNT(*) FROM purchase_items pi WHERE pi.tenant_id = p.tenant_id AND pi.purchase_id = p.id),
		    COALESCE(pe.extracted_json, '{}'::jsonb),
		    COALESCE(pe.hard_flags, '[]'::jsonb),
		    COALESCE(
		      (SELECT ARRAY_AGG(ph.doc_type ORDER BY ph.page_order ASC)
		       FROM purchase_photos ph
		       WHERE ph.tenant_id = p.tenant_id AND ph.purchase_id = p.id),
		      ARRAY[]::text[]
		    )
		FROM purchases p
		LEFT JOIN LATERAL (
		    SELECT extracted_json, hard_flags
		    FROM purchase_extractions e
		    WHERE e.tenant_id = p.tenant_id AND e.purchase_id = p.id
		    ORDER BY e.updated_at DESC
		    LIMIT 1
		) pe ON TRUE
		WHERE p.tenant_id = $1 AND p.id = $2
	`, tenantID, purchaseID).Scan(
		&src.parentID,
		&src.supplierID,
		&src.invoiceNo,
		&src.purchaseDate,
		&src.totalAmount,
		&src.status,
		&src.photoCount,
		&savedItemCount,
		&rawExtJSON,
		&rawFlagsJSON,
		&photoDocTypes,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return MergeCandidatesResponse{}, ErrPurchaseNotFound
		}
		return MergeCandidatesResponse{}, fmt.Errorf("load source purchase for merge candidates: %w", err)
	}

	src.hardFlags = extractStringSliceJSON(rawFlagsJSON)
	src.itemNames = extractItemNamesFromJSON(rawExtJSON)
	// Also append saved purchase_items names if any
	piRows, err := s.pool.Query(ctx, `
		SELECT raw_item_name FROM purchase_items
		WHERE tenant_id = $1 AND purchase_id = $2 AND raw_item_name <> ''
	`, tenantID, purchaseID)
	if err == nil {
		for piRows.Next() {
			var nm string
			if scanErr := piRows.Scan(&nm); scanErr == nil && strings.TrimSpace(nm) != "" {
				src.itemNames = append(src.itemNames, strings.TrimSpace(nm))
			}
		}
		piRows.Close()
	}

	itemCount := int64(len(src.itemNames))
	if savedItemCount > itemCount {
		itemCount = savedItemCount
	}
	src.docKind = detectNonStandaloneDocKind(src.hardFlags, photoDocTypes, itemCount, src.totalAmount)
	docTypeToSet := normalizeMergeDocType(src.docKind, DocTypeLanjutan)

	qTrim := strings.TrimSpace(query)
	var rows pgx.Rows
	if qTrim != "" {
		pattern := "%" + qTrim + "%"
		rows, err = s.pool.Query(ctx, `
			SELECT
			    p.id, p.parent_purchase_id, p.supplier_id,
			    COALESCE(s.name, ''), p.invoice_no, p.purchase_date,
			    p.status, p.payment_status, p.total_amount,
			    (SELECT COUNT(*) FROM purchase_photos ph WHERE ph.tenant_id = p.tenant_id AND ph.purchase_id = p.id),
			    COALESCE((SELECT ph.photo_url FROM purchase_photos ph WHERE ph.tenant_id = p.tenant_id AND ph.purchase_id = p.id ORDER BY ph.page_order ASC LIMIT 1), NULLIF(p.receipt_photo_url, ''), ''),
			    (SELECT COUNT(*) FROM purchase_items pi WHERE pi.tenant_id = p.tenant_id AND pi.purchase_id = p.id),
			    COALESCE(pe.extracted_json, '{}'::jsonb),
			    COALESCE(pe.hard_flags, '[]'::jsonb),
			    COALESCE(
			      (SELECT ARRAY_AGG(pi.raw_item_name) FROM purchase_items pi WHERE pi.tenant_id = p.tenant_id AND pi.purchase_id = p.id AND pi.raw_item_name <> ''),
			      ARRAY[]::text[]
			    )
			FROM purchases p
			LEFT JOIN suppliers s ON s.id = p.supplier_id AND s.tenant_id = p.tenant_id
			LEFT JOIN LATERAL (
			    SELECT extracted_json, hard_flags
			    FROM purchase_extractions e
			    WHERE e.tenant_id = p.tenant_id AND e.purchase_id = p.id
			    ORDER BY e.updated_at DESC
			    LIMIT 1
			) pe ON TRUE
			WHERE p.tenant_id = $1
			  AND p.id <> $2
			  AND (
			      p.invoice_no ILIKE $3
			      OR COALESCE(s.name, '') ILIKE $3
			      OR p.notes ILIKE $3
			  )
			ORDER BY p.purchase_date DESC, p.updated_at DESC
			LIMIT 25
		`, tenantID, purchaseID, pattern)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT
			    p.id, p.parent_purchase_id, p.supplier_id,
			    COALESCE(s.name, ''), p.invoice_no, p.purchase_date,
			    p.status, p.payment_status, p.total_amount,
			    (SELECT COUNT(*) FROM purchase_photos ph WHERE ph.tenant_id = p.tenant_id AND ph.purchase_id = p.id),
			    COALESCE((SELECT ph.photo_url FROM purchase_photos ph WHERE ph.tenant_id = p.tenant_id AND ph.purchase_id = p.id ORDER BY ph.page_order ASC LIMIT 1), NULLIF(p.receipt_photo_url, ''), ''),
			    (SELECT COUNT(*) FROM purchase_items pi WHERE pi.tenant_id = p.tenant_id AND pi.purchase_id = p.id),
			    COALESCE(pe.extracted_json, '{}'::jsonb),
			    COALESCE(pe.hard_flags, '[]'::jsonb),
			    COALESCE(
			      (SELECT ARRAY_AGG(pi.raw_item_name) FROM purchase_items pi WHERE pi.tenant_id = p.tenant_id AND pi.purchase_id = p.id AND pi.raw_item_name <> ''),
			      ARRAY[]::text[]
			    )
			FROM purchases p
			LEFT JOIN suppliers s ON s.id = p.supplier_id AND s.tenant_id = p.tenant_id
			LEFT JOIN LATERAL (
			    SELECT extracted_json, hard_flags
			    FROM purchase_extractions e
			    WHERE e.tenant_id = p.tenant_id AND e.purchase_id = p.id
			    ORDER BY e.updated_at DESC
			    LIMIT 1
			) pe ON TRUE
			WHERE p.tenant_id = $1 AND p.id <> $2
			ORDER BY p.purchase_date DESC, p.updated_at DESC
			LIMIT 200
		`, tenantID, purchaseID)
	}
	if err != nil {
		return MergeCandidatesResponse{}, fmt.Errorf("list merge candidate purchases: %w", err)
	}
	defer rows.Close()

	var candidates []MergeCandidateDTO
	for rows.Next() {
		var (
			cID          pgtype.UUID
			cParentID    pgtype.UUID
			cSupplierID  pgtype.UUID
			cSupplier    string
			cInvoiceNo   string
			cDate        time.Time
			cStatus      string
			cPayStatus   string
			cTotal       int64
			cPhotoCount  int
			cPhotoURL    string
			cSavedItems  int
			cExtJSON     []byte
			cFlagsJSON   []byte
			cSavedNames  []string
		)
		if err := rows.Scan(
			&cID, &cParentID, &cSupplierID,
			&cSupplier, &cInvoiceNo, &cDate,
			&cStatus, &cPayStatus, &cTotal,
			&cPhotoCount, &cPhotoURL, &cSavedItems,
			&cExtJSON, &cFlagsJSON, &cSavedNames,
		); err != nil {
			return MergeCandidatesResponse{}, fmt.Errorf("scan merge candidate: %w", err)
		}

		// For LANJUTAN re-extraction we cannot merge into a COMPLETED purchase.
		if docTypeToSet == DocTypeLanjutan && cStatus == StatusCompleted {
			continue
		}

		cFlags := extractStringSliceJSON(cFlagsJSON)
		cItemNames := append(extractItemNamesFromJSON(cExtJSON), cSavedNames...)
		cItemCount := len(cItemNames)
		if cSavedItems > cItemCount {
			cItemCount = cSavedItems
		}

		// In automatic mode, never suggest 0-photo ghost rows or other non-standard/empty drafts.
		if qTrim == "" {
			if cPhotoCount <= 0 {
				continue
			}
			if cTotal <= 0 && !(docTypeToSet == DocTypeLanjutan && cItemCount > 0) {
				continue
			}
			otherKind := detectNonStandaloneDocKind(cFlags, nil, int64(cItemCount), cTotal)
			if otherKind == DocTypeSuratJalan || otherKind == DocTypePelunasan || otherKind == DocTypeRetur || otherKind == DocTypeLanjutan {
				continue
			}
		}

		score, reasons := scoreMergeCandidate(
			src, cID, cParentID, cSupplierID, cSupplier,
			cInvoiceNo, cDate, cTotal, cItemNames, cItemCount,
		)
		// Never suggest a different known supplier unless there is a real core code or item match.
		if qTrim == "" && src.supplierID.Valid && cSupplierID.Valid && src.supplierID != cSupplierID {
			hasStrongMatch := false
			for _, rs := range reasons {
				if strings.HasPrefix(rs, "kode ") || strings.HasPrefix(rs, "barang ") {
					hasStrongMatch = true
					break
				}
			}
			if !hasStrongMatch {
				continue
			}
		}
		if qTrim == "" && score < 25 {
			continue
		}
		if len(reasons) == 0 && qTrim != "" {
			reasons = []string{"cocok pencarian manual"}
		}

		candidates = append(candidates, MergeCandidateDTO{
			ID:            cID.String(),
			InvoiceNo:     cInvoiceNo,
			SupplierName:  cSupplier,
			PurchaseDate:  cDate.Format("2006-01-02"),
			Status:        cStatus,
			PaymentStatus: cPayStatus,
			TotalAmount:   cTotal,
			PhotoCount:    cPhotoCount,
			PhotoURL:      normalizeMediaURL(cPhotoURL),
			DocTypeToSet:  docTypeToSet,
			Score:         score,
			Reasons:       reasons,
		})
	}
	if err := rows.Err(); err != nil {
		return MergeCandidatesResponse{}, fmt.Errorf("iterate merge candidates: %w", err)
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score > candidates[j].Score
		}
		return candidates[i].PurchaseDate > candidates[j].PurchaseDate
	})
	limit := 3
	if qTrim != "" {
		limit = 10
	}
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}

	return MergeCandidatesResponse{
		PurchaseID:      purchaseID.String(),
		DocKind:         src.docKind,
		IsNonStandalone: src.docKind != "",
		Candidates:      candidates,
	}, nil
}

// MergePurchasePhotosInto atomically moves all purchase_photos from a non-committed
// source purchase onto targetID (appending page_order and updating doc_type), verifies
// zero photos remain on source, and deletes the empty source draft purchase.
func (s *Service) MergePurchasePhotosInto(
	ctx context.Context,
	tenantID, sourceID pgtype.UUID,
	in MergePhotoInput,
) (MergePhotoResult, error) {
	targetID, err := db.ParseUUID(strings.TrimSpace(in.TargetPurchaseID))
	if err != nil {
		return MergePhotoResult{}, fmt.Errorf("%w: target_purchase_id tidak valid", ErrInvalidInput)
	}
	if sourceID == targetID {
		return MergePhotoResult{}, fmt.Errorf("%w: tidak dapat menggabungkan nota ke dirinya sendiri", ErrInvalidInput)
	}
	docType := strings.ToUpper(strings.TrimSpace(in.DocType))
	if docType == "" {
		docType = DocTypeLanjutan
	}
	if !isMergeDocType(docType) {
		return MergePhotoResult{}, fmt.Errorf("%w: doc_type penggabungan tidak valid", ErrInvalidInput)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return MergePhotoResult{}, fmt.Errorf("begin merge purchase photos: %w", err)
	}
	defer tx.Rollback(ctx)

	// Lock both rows in deterministic UUID order to prevent deadlocks.
	type lockedPurchase struct {
		id              pgtype.UUID
		status          string
		committedAt     pgtype.Timestamptz
		receiptPhotoURL string
	}
	locked := make(map[string]lockedPurchase, 2)
	rows, err := tx.Query(ctx, `
		SELECT id, status, committed_at, receipt_photo_url
		FROM purchases
		WHERE tenant_id = $1 AND id IN ($2, $3)
		ORDER BY id ASC
		FOR UPDATE
	`, tenantID, sourceID, targetID)
	if err != nil {
		return MergePhotoResult{}, fmt.Errorf("lock purchases for merge: %w", err)
	}
	for rows.Next() {
		var lp lockedPurchase
		if err := rows.Scan(&lp.id, &lp.status, &lp.committedAt, &lp.receiptPhotoURL); err != nil {
			rows.Close()
			return MergePhotoResult{}, fmt.Errorf("scan locked purchase: %w", err)
		}
		locked[lp.id.String()] = lp
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return MergePhotoResult{}, fmt.Errorf("iterate locked purchases: %w", err)
	}
	rows.Close()

	src, ok := locked[sourceID.String()]
	if !ok {
		return MergePhotoResult{}, ErrPurchaseNotFound
	}
	tgt, ok := locked[targetID.String()]
	if !ok {
		return MergePhotoResult{}, ErrPurchaseNotFound
	}

	if src.status == StatusCompleted || src.committedAt.Valid {
		return MergePhotoResult{}, fmt.Errorf("%w: nota sumber sudah final, tidak bisa dipindahkan atau dihapus", ErrPurchaseAlreadyCommitted)
	}
	if docType == DocTypeLanjutan && (tgt.status == StatusCompleted || tgt.committedAt.Valid) {
		return MergePhotoResult{}, fmt.Errorf("%w: halaman lanjutan tidak bisa digabung ke nota yang sudah final", ErrPurchaseAlreadyCommitted)
	}

	var activeBatches int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM product_batches
		WHERE tenant_id = $1 AND purchase_id = $2 AND remaining_qty > 0
	`, tenantID, sourceID).Scan(&activeBatches); err != nil {
		return MergePhotoResult{}, fmt.Errorf("check source active batches: %w", err)
	}
	if activeBatches > 0 {
		return MergePhotoResult{}, fmt.Errorf("%w: nota sumber masih memiliki batch stok aktif", ErrPurchaseAlreadyCommitted)
	}

	// Load source photos in order (also grabs first URL if target lacks receipt_photo_url).
	pRows, err := tx.Query(ctx, `
		SELECT id, photo_url
		FROM purchase_photos
		WHERE tenant_id = $1 AND purchase_id = $2
		ORDER BY page_order ASC, created_at ASC, id ASC
	`, tenantID, sourceID)
	if err != nil {
		return MergePhotoResult{}, fmt.Errorf("list source photos for merge: %w", err)
	}
	type movedPhoto struct {
		id  pgtype.UUID
		url string
	}
	var srcPhotos []movedPhoto
	for pRows.Next() {
		var mp movedPhoto
		if err := pRows.Scan(&mp.id, &mp.url); err != nil {
			pRows.Close()
			return MergePhotoResult{}, fmt.Errorf("scan source photo: %w", err)
		}
		srcPhotos = append(srcPhotos, mp)
	}
	pRows.Close()
	if err := pRows.Err(); err != nil {
		return MergePhotoResult{}, fmt.Errorf("iterate source photos: %w", err)
	}
	if len(srcPhotos) == 0 {
		return MergePhotoResult{}, ErrNoPurchasePhotos
	}

	var maxOrder int
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(MAX(page_order), 0)
		FROM purchase_photos
		WHERE tenant_id = $1 AND purchase_id = $2
	`, tenantID, targetID).Scan(&maxOrder); err != nil {
		return MergePhotoResult{}, fmt.Errorf("read target max page_order: %w", err)
	}

	for i, mp := range srcPhotos {
		if _, err := tx.Exec(ctx, `
			UPDATE purchase_photos
			SET purchase_id = $1, page_order = $2, doc_type = $3
			WHERE tenant_id = $4 AND id = $5 AND purchase_id = $6
		`, targetID, maxOrder+i+1, docType, tenantID, mp.id, sourceID); err != nil {
			return MergePhotoResult{}, fmt.Errorf("move photo to target purchase: %w", err)
		}
	}

	if strings.TrimSpace(tgt.receiptPhotoURL) == "" && strings.TrimSpace(srcPhotos[0].url) != "" {
		if _, err := tx.Exec(ctx, `
			UPDATE purchases
			SET receipt_photo_url = $1, updated_at = NOW()
			WHERE tenant_id = $2 AND id = $3
		`, srcPhotos[0].url, tenantID, targetID); err != nil {
			return MergePhotoResult{}, fmt.Errorf("update target receipt_photo_url: %w", err)
		}
	} else {
		if _, err := tx.Exec(ctx, `
			UPDATE purchases SET updated_at = NOW()
			WHERE tenant_id = $1 AND id = $2
		`, tenantID, targetID); err != nil {
			return MergePhotoResult{}, fmt.Errorf("touch target purchase updated_at: %w", err)
		}
	}

	// Verify zero photos remain on source before deleting the empty draft row.
	var remaining int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM purchase_photos
		WHERE tenant_id = $1 AND purchase_id = $2
	`, tenantID, sourceID).Scan(&remaining); err != nil {
		return MergePhotoResult{}, fmt.Errorf("verify source photos moved: %w", err)
	}
	if remaining != 0 {
		return MergePhotoResult{}, fmt.Errorf("masih ada %d foto tertinggal di nota sumber", remaining)
	}

	if _, err := tx.Exec(ctx, `
		DELETE FROM purchases
		WHERE tenant_id = $1 AND id = $2
	`, tenantID, sourceID); err != nil {
		return MergePhotoResult{}, fmt.Errorf("delete empty source draft purchase: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return MergePhotoResult{}, fmt.Errorf("commit merge purchase photos: %w", err)
	}

	return MergePhotoResult{
		TargetPurchaseID: targetID.String(),
		MovedPhotoCount:  len(srcPhotos),
		DocType:          docType,
		ShouldReextract:  docType == DocTypeLanjutan,
	}, nil
}

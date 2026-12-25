package purchases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/storage"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	maxRawResponseBytes          = 64 * 1024
	maxTotalExtractionPhotoBytes = 12 * 1024 * 1024
	defaultMaxConcurrentExtracts = 4
	dbFinalWriteTimeout          = 5 * time.Second
)

var (
	ErrExtractionDisabled   = errors.New("fitur ekstraksi nota AI sedang nonaktif atau belum dikonfigurasi")
	ErrExtractionNotFound   = errors.New("hasil ekstraksi nota tidak ditemukan")
	ErrExtractionInProgress = errors.New("proses ekstraksi nota untuk pembelian ini sedang berjalan")
	ErrNoPurchasePhotos     = errors.New("pembelian belum memiliki foto nota untuk diekstrak")
)

// ExtractorRuntime holds the Vision client and bounded async worker pool.
type ExtractorRuntime struct {
	enabled bool
	client  ExtractClient
	baseCtx context.Context
	sem     chan struct{}
	wg      sync.WaitGroup
}

// NewExtractorRuntime creates a bounded async extraction runtime.
func NewExtractorRuntime(baseCtx context.Context, client ExtractClient, enabled bool) *ExtractorRuntime {
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	return &ExtractorRuntime{
		enabled: enabled,
		client:  client,
		baseCtx: baseCtx,
		sem:     make(chan struct{}, defaultMaxConcurrentExtracts),
	}
}

// Wait waits for in-flight extraction workers until ctx expires.
func (e *ExtractorRuntime) Wait(ctx context.Context) {
	if e == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		e.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// PurchaseExtractionDTO is the JSON representation of a purchase_extractions row.
type PurchaseExtractionDTO struct {
	ID               string                `json:"id"`
	PurchaseID       string                `json:"purchase_id"`
	Status           string                `json:"status"`
	ModelUsed        string                `json:"model_used"`
	PromptVersion    string                `json:"prompt_version"`
	RawResponse      string                `json:"raw_response,omitempty"`
	ExtractedJSON    json.RawMessage       `json:"extracted_json,omitempty"`
	HardFlags        []string              `json:"hard_flags"`
	MatchSuggestions []ItemMatchSuggestion `json:"match_suggestions"`
	AINotes          []string              `json:"ai_notes"`
	TaxMode          string                `json:"tax_mode"`
	PPNAmount        *float64              `json:"ppn_amount"`
	SubtotalDPP      *float64              `json:"subtotal_dpp"`
	DiscountTotal    *float64              `json:"discount_total"`
	Rounding         *float64              `json:"rounding"`
	GrandTotal       *float64              `json:"grand_total"`
	LatencyMs        int                   `json:"latency_ms"`
	PromptTokens     int                   `json:"prompt_tokens"`
	CompletionTokens int                   `json:"completion_tokens"`
	FinishReason     string                `json:"finish_reason"`
	ErrorMessage     string                `json:"error_message,omitempty"`
	AttemptCount     int                   `json:"attempt_count"`
	CreatedBy        string                `json:"created_by,omitempty"`
	CreatedAt        string                `json:"created_at"`
	UpdatedAt        string                `json:"updated_at"`
}

// SetExtractor attaches an ExtractorRuntime to the purchases Service.
func (s *Service) SetExtractor(rt *ExtractorRuntime) {
	s.extractor = rt
}

// WaitExtractions waits for active background extraction workers during graceful shutdown.
func (s *Service) WaitExtractions(ctx context.Context) {
	if s.extractor != nil {
		s.extractor.Wait(ctx)
	}
}

// RecoverStaleExtractions marks QUEUED/PROCESSING jobs older than 5 minutes as FAILED.
func (s *Service) RecoverStaleExtractions(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE purchase_extractions
		SET status = 'FAILED',
		    error_message = 'job kedaluwarsa atau server restart',
		    updated_at = NOW()
		WHERE status IN ('QUEUED', 'PROCESSING')
		  AND updated_at < NOW() - INTERVAL '5 minutes'
	`)
	return err
}

// TriggerPurchaseExtraction validates preconditions, queues an extraction job, and starts async processing.
func (s *Service) TriggerPurchaseExtraction(
	ctx context.Context,
	tenantID, purchaseID, userID pgtype.UUID,
) (PurchaseExtractionDTO, error) {
	if s.extractor == nil || !s.extractor.enabled || s.extractor.client == nil {
		return PurchaseExtractionDTO{}, ErrExtractionDisabled
	}
	reader, ok := s.store.(storage.Reader)
	if !ok || reader == nil {
		return PurchaseExtractionDTO{}, ErrStorageUnavailable
	}

	supplierID, purchaseNotes, err := s.loadPurchaseForExtract(ctx, tenantID, purchaseID)
	if err != nil {
		return PurchaseExtractionDTO{}, err
	}
	photoCount, err := s.countPurchasePhotos(ctx, tenantID, purchaseID)
	if err != nil {
		return PurchaseExtractionDTO{}, err
	}
	if photoCount == 0 {
		return PurchaseExtractionDTO{}, ErrNoPurchasePhotos
	}

	_ = s.expireStaleForPurchase(ctx, tenantID, purchaseID)

	job, jobUUID, err := s.insertQueuedExtraction(ctx, tenantID, purchaseID, userID)
	if err != nil {
		return PurchaseExtractionDTO{}, err
	}

	s.extractor.wg.Add(1)
	go s.runExtractionWorker(reader, jobUUID, tenantID, purchaseID, supplierID, purchaseNotes)

	return job, nil
}

// GetLatestPurchaseExtraction returns the newest extraction job for a purchase.
func (s *Service) GetLatestPurchaseExtraction(
	ctx context.Context,
	tenantID, purchaseID pgtype.UUID,
) (PurchaseExtractionDTO, error) {
	if _, _, err := s.loadPurchaseForExtract(ctx, tenantID, purchaseID); err != nil {
		return PurchaseExtractionDTO{}, err
	}
	row := s.pool.QueryRow(ctx, `
		SELECT id, purchase_id, status, model_used, prompt_version, raw_response,
		       extracted_json, hard_flags, match_suggestions, ai_notes, tax_mode,
		       ppn_amount, subtotal_dpp, discount_total, rounding, grand_total,
		       latency_ms, prompt_tokens, completion_tokens, finish_reason,
		       error_message, attempt_count, created_by, created_at, updated_at
		FROM purchase_extractions
		WHERE tenant_id = $1 AND purchase_id = $2
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, tenantID, purchaseID)
	dto, err := scanExtractionRow(row, true)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PurchaseExtractionDTO{}, ErrExtractionNotFound
		}
		return PurchaseExtractionDTO{}, fmt.Errorf("get latest extraction: %w", err)
	}
	return dto, nil
}

// ListPurchaseExtractions returns extraction history for a purchase (without raw_response).
func (s *Service) ListPurchaseExtractions(
	ctx context.Context,
	tenantID, purchaseID pgtype.UUID,
) ([]PurchaseExtractionDTO, error) {
	if _, _, err := s.loadPurchaseForExtract(ctx, tenantID, purchaseID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, purchase_id, status, model_used, prompt_version, '' AS raw_response,
		       extracted_json, hard_flags, match_suggestions, ai_notes, tax_mode,
		       ppn_amount, subtotal_dpp, discount_total, rounding, grand_total,
		       latency_ms, prompt_tokens, completion_tokens, finish_reason,
		       error_message, attempt_count, created_by, created_at, updated_at
		FROM purchase_extractions
		WHERE tenant_id = $1 AND purchase_id = $2
		ORDER BY created_at DESC, id DESC
		LIMIT 20
	`, tenantID, purchaseID)
	if err != nil {
		return nil, fmt.Errorf("list extractions: %w", err)
	}
	defer rows.Close()

	list := make([]PurchaseExtractionDTO, 0)
	for rows.Next() {
		dto, err := scanExtractionRow(rows, false)
		if err != nil {
			return nil, fmt.Errorf("scan extraction: %w", err)
		}
		list = append(list, dto)
	}
	return list, rows.Err()
}

func (s *Service) runExtractionWorker(
	reader storage.Reader,
	jobID, tenantID, purchaseID, supplierID pgtype.UUID,
	purchaseNotes string,
) {
	defer s.extractor.wg.Done()

	baseCtx := s.extractor.baseCtx
	select {
	case s.extractor.sem <- struct{}{}:
		defer func() { <-s.extractor.sem }()
	case <-baseCtx.Done():
		s.markExtractionFailed(jobID, ExtractResponse{}, "server shutdown sebelum job dimulai")
		return
	}

	s.markExtractionProcessing(jobID)

	photos, err := s.loadExtractionPhotos(baseCtx, reader, tenantID, purchaseID)
	if err != nil {
		s.markExtractionFailed(jobID, ExtractResponse{}, err.Error())
		return
	}

	res, err := s.extractor.client.Extract(baseCtx, ExtractRequest{
		PurchaseNotes: purchaseNotes,
		Photos:        photos,
	})
	if err != nil {
		s.markExtractionFailed(jobID, res, err.Error())
		return
	}

	s.finalizeExtractionSuccess(baseCtx, jobID, tenantID, supplierID, res)
}

func (s *Service) finalizeExtractionSuccess(
	ctx context.Context,
	jobID, tenantID, supplierID pgtype.UUID,
	res ExtractResponse,
) {
	checks := ValidateExtraction(res.Receipt)
	suggestions, _, foreignFlag, err := MatchReceiptItems(ctx, s.pool, tenantID, supplierID, res.Receipt.Items)
	if err != nil {
		s.markExtractionFailed(jobID, res, fmt.Sprintf("matching produk gagal: %v", err))
		return
	}
	if foreignFlag {
		checks.HardFlags = appendUniqueFlag(checks.HardFlags, "item_asing_perlu_cek")
	}

	extractedBytes, _ := json.Marshal(res.Receipt)
	flagsBytes, _ := json.Marshal(checks.HardFlags)
	suggBytes, _ := json.Marshal(suggestions)
	notes := res.Receipt.Notes
	if notes == nil {
		notes = []string{}
	}
	notesBytes, _ := json.Marshal(notes)

	writeCtx, cancel := context.WithTimeout(context.Background(), dbFinalWriteTimeout)
	defer cancel()

	_, _ = s.pool.Exec(writeCtx, `
		UPDATE purchase_extractions
		SET status = 'READY_REVIEW',
		    model_used = $2,
		    prompt_version = $3,
		    raw_response = $4,
		    extracted_json = $5,
		    hard_flags = $6,
		    match_suggestions = $7,
		    ai_notes = $8,
		    tax_mode = $9,
		    ppn_amount = $10,
		    subtotal_dpp = $11,
		    discount_total = $12,
		    rounding = $13,
		    grand_total = $14,
		    latency_ms = $15,
		    prompt_tokens = $16,
		    completion_tokens = $17,
		    finish_reason = $18,
		    attempt_count = $19,
		    error_message = '',
		    updated_at = NOW()
		WHERE id = $1
	`,
		jobID, res.ModelUsed, res.PromptVersion, truncateString(res.RawResponse, maxRawResponseBytes),
		extractedBytes, flagsBytes, suggBytes, notesBytes, checks.TaxMode,
		checks.PPNAmount, checks.SubtotalDPP, checks.DiscountTotal, checks.Rounding, checks.GrandTotal,
		res.LatencyMs, res.PromptTokens, res.CompletionTokens, res.FinishReason, res.AttemptCount,
	)
}

func (s *Service) markExtractionProcessing(jobID pgtype.UUID) {
	writeCtx, cancel := context.WithTimeout(context.Background(), dbFinalWriteTimeout)
	defer cancel()
	_, _ = s.pool.Exec(writeCtx, `
		UPDATE purchase_extractions
		SET status = 'PROCESSING', updated_at = NOW()
		WHERE id = $1
	`, jobID)
}

func (s *Service) markExtractionFailed(jobID pgtype.UUID, res ExtractResponse, errMsg string) {
	writeCtx, cancel := context.WithTimeout(context.Background(), dbFinalWriteTimeout)
	defer cancel()
	_, _ = s.pool.Exec(writeCtx, `
		UPDATE purchase_extractions
		SET status = 'FAILED',
		    model_used = $2,
		    raw_response = $3,
		    latency_ms = $4,
		    prompt_tokens = $5,
		    completion_tokens = $6,
		    finish_reason = $7,
		    attempt_count = $8,
		    error_message = $9,
		    updated_at = NOW()
		WHERE id = $1
	`,
		jobID, res.ModelUsed, truncateString(res.RawResponse, maxRawResponseBytes),
		res.LatencyMs, res.PromptTokens, res.CompletionTokens, res.FinishReason, res.AttemptCount,
		truncateString(errMsg, 1000),
	)
}

func (s *Service) loadPurchaseForExtract(ctx context.Context, tenantID, purchaseID pgtype.UUID) (pgtype.UUID, string, error) {
	var supplierID pgtype.UUID
	var notes string
	err := s.pool.QueryRow(ctx, `
		SELECT supplier_id, notes
		FROM purchases
		WHERE id = $1 AND tenant_id = $2
	`, purchaseID, tenantID).Scan(&supplierID, &notes)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, "", ErrPurchaseNotFound
		}
		return pgtype.UUID{}, "", fmt.Errorf("load purchase for extract: %w", err)
	}
	return supplierID, notes, nil
}

func (s *Service) countPurchasePhotos(ctx context.Context, tenantID, purchaseID pgtype.UUID) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM purchase_photos
		WHERE tenant_id = $1 AND purchase_id = $2
	`, tenantID, purchaseID).Scan(&count)
	return count, err
}

func (s *Service) expireStaleForPurchase(ctx context.Context, tenantID, purchaseID pgtype.UUID) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE purchase_extractions
		SET status = 'FAILED',
		    error_message = 'job kedaluwarsa atau server restart',
		    updated_at = NOW()
		WHERE tenant_id = $1 AND purchase_id = $2
		  AND status IN ('QUEUED', 'PROCESSING')
		  AND updated_at < NOW() - INTERVAL '5 minutes'
	`, tenantID, purchaseID)
	return err
}

func (s *Service) insertQueuedExtraction(
	ctx context.Context,
	tenantID, purchaseID, userID pgtype.UUID,
) (PurchaseExtractionDTO, pgtype.UUID, error) {
	row := s.pool.QueryRow(ctx, `
		INSERT INTO purchase_extractions (tenant_id, purchase_id, status, prompt_version, created_by)
		VALUES ($1, $2, 'QUEUED', $3, $4)
		RETURNING id, purchase_id, status, model_used, prompt_version, raw_response,
		          extracted_json, hard_flags, match_suggestions, ai_notes, tax_mode,
		          ppn_amount, subtotal_dpp, discount_total, rounding, grand_total,
		          latency_ms, prompt_tokens, completion_tokens, finish_reason,
		          error_message, attempt_count, created_by, created_at, updated_at
	`, tenantID, purchaseID, ExtractPromptVersion, userID)

	dto, err := scanExtractionRow(row, false)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return PurchaseExtractionDTO{}, pgtype.UUID{}, ErrExtractionInProgress
		}
		return PurchaseExtractionDTO{}, pgtype.UUID{}, fmt.Errorf("insert queued extraction: %w", err)
	}
	var jobUUID pgtype.UUID
	_ = jobUUID.Scan(dto.ID)
	return dto, jobUUID, nil
}

func (s *Service) loadExtractionPhotos(
	ctx context.Context,
	reader storage.Reader,
	tenantID, purchaseID pgtype.UUID,
) ([]ExtractPhotoInput, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT tenant_id, photo_key, page_order, doc_type, note
		FROM purchase_photos
		WHERE tenant_id = $1 AND purchase_id = $2
		ORDER BY page_order ASC, created_at ASC, id ASC
	`, tenantID, purchaseID)
	if err != nil {
		return nil, fmt.Errorf("load extraction photos: %w", err)
	}
	defer rows.Close()

	var photos []ExtractPhotoInput
	totalBytes := 0
	for rows.Next() {
		var rowTenant pgtype.UUID
		var key, docType, note string
		var pageOrder int
		if err := rows.Scan(&rowTenant, &key, &pageOrder, &docType, &note); err != nil {
			return nil, fmt.Errorf("scan extraction photo: %w", err)
		}
		if rowTenant != tenantID {
			return nil, errors.New("tenant mismatch pada foto nota")
		}
		cleanKey := strings.TrimPrefix(strings.TrimSpace(key), "/media/")
		data, ct, err := reader.Get(ctx, cleanKey)
		if err != nil {
			return nil, fmt.Errorf("baca foto halaman %d: %w", pageOrder, err)
		}
		totalBytes += len(data)
		if totalBytes > maxTotalExtractionPhotoBytes {
			return nil, errors.New("total ukuran seluruh foto melebihi batas 12 MB")
		}
		photos = append(photos, ExtractPhotoInput{
			PageOrder:   pageOrder,
			DocType:     docType,
			Note:        note,
			ContentType: ct,
			Data:        data,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(photos) == 0 {
		return nil, ErrNoPurchasePhotos
	}
	return photos, nil
}

func scanExtractionRow(row scanner, includeRaw bool) (PurchaseExtractionDTO, error) {
	var (
		id, purchaseID, createdBy pgtype.UUID
		createdAt, updatedAt      pgtype.Timestamptz
		dto                       PurchaseExtractionDTO
		extractedBytes            []byte
		flagsBytes, suggBytes     []byte
		notesBytes                []byte
		ppn, dpp, disc, rnd, gt   *float64
	)
	if err := row.Scan(
		&id, &purchaseID, &dto.Status, &dto.ModelUsed, &dto.PromptVersion, &dto.RawResponse,
		&extractedBytes, &flagsBytes, &suggBytes, &notesBytes, &dto.TaxMode,
		&ppn, &dpp, &disc, &rnd, &gt,
		&dto.LatencyMs, &dto.PromptTokens, &dto.CompletionTokens, &dto.FinishReason,
		&dto.ErrorMessage, &dto.AttemptCount, &createdBy, &createdAt, &updatedAt,
	); err != nil {
		return PurchaseExtractionDTO{}, err
	}
	dto.ID = id.String()
	dto.PurchaseID = purchaseID.String()
	dto.CreatedBy = formatUUID(createdBy)
	dto.CreatedAt = formatTimestamptz(createdAt)
	dto.UpdatedAt = formatTimestamptz(updatedAt)
	dto.PPNAmount = ppn
	dto.SubtotalDPP = dpp
	dto.DiscountTotal = disc
	dto.Rounding = rnd
	dto.GrandTotal = gt
	if !includeRaw {
		dto.RawResponse = ""
	}
	if len(extractedBytes) > 0 {
		dto.ExtractedJSON = json.RawMessage(extractedBytes)
	}
	dto.HardFlags = decodeStringSlice(flagsBytes)
	dto.MatchSuggestions = decodeSuggestions(suggBytes)
	dto.AINotes = decodeStringSlice(notesBytes)
	return dto, nil
}

func decodeStringSlice(raw []byte) []string {
	out := make([]string, 0)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func decodeSuggestions(raw []byte) []ItemMatchSuggestion {
	out := make([]ItemMatchSuggestion, 0)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

func truncateString(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes]
}

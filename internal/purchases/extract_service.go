package purchases

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/storage"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	maxRawResponseBytes          = 64 * 1024
	maxSinglePhotoBytes          = 4 * 1024 * 1024
	maxExtractionPages           = 30
	defaultPagesPerChunk         = 1
	defaultMaxConcurrentExtracts = 2
	defaultMaxImageDim           = 2000
	defaultWorkerPollInterval    = 3 * time.Second
	defaultLeaseDuration         = 5 * time.Minute
	dbFinalWriteTimeout          = 5 * time.Second
	maxTenantTriggersPerMin      = 20
)

var (
	ErrExtractionDisabled    = errors.New("fitur ekstraksi nota AI sedang nonaktif atau belum dikonfigurasi")
	ErrExtractionNotFound    = errors.New("hasil ekstraksi nota tidak ditemukan")
	ErrExtractionInProgress  = errors.New("proses ekstraksi nota untuk pembelian ini sedang berjalan")
	ErrNoPurchasePhotos      = errors.New("pembelian belum memiliki foto nota untuk diekstrak")
	ErrExtractionRateLimited = errors.New("terlalu banyak permintaan ekstraksi nota, coba lagi sebentar")
)

// PageExtractionChunk stores one checkpointed Vision API call covering [StartPage..EndPage].
type PageExtractionChunk struct {
	StartPage        int              `json:"start_page"`
	EndPage          int              `json:"end_page"`
	Receipt          ExtractedReceipt `json:"receipt"`
	RawResponse      string           `json:"raw_response,omitempty"`
	ModelUsed        string           `json:"model_used"`
	FinishReason     string           `json:"finish_reason"`
	LatencyMs        int              `json:"latency_ms"`
	PromptTokens     int              `json:"prompt_tokens"`
	CompletionTokens int              `json:"completion_tokens"`
	AttemptCount     int              `json:"attempt_count"`
}

// ExtractorRuntime holds the Vision client and DB-backed bounded worker pool.
type ExtractorRuntime struct {
	enabled       bool
	client        ExtractClient
	baseCtx       context.Context
	cancel        context.CancelFunc
	concurrency   int
	pagesPerChunk int
	pollInterval  time.Duration
	notifyCh      chan struct{}
	wg            sync.WaitGroup
	startedMu     sync.Mutex
	started       bool

	rateMu      sync.Mutex
	tenantHits  map[string][]time.Time
}

// NewExtractorRuntime creates a DB-backed extraction runtime with concurrency 1-2.
func NewExtractorRuntime(baseCtx context.Context, client ExtractClient, enabled bool) *ExtractorRuntime {
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	return &ExtractorRuntime{
		enabled:       enabled,
		client:        client,
		baseCtx:       ctx,
		cancel:        cancel,
		concurrency:   defaultMaxConcurrentExtracts,
		pagesPerChunk: defaultPagesPerChunk,
		pollInterval:  defaultWorkerPollInterval,
		notifyCh:      make(chan struct{}, 1),
		tenantHits:    make(map[string][]time.Time),
	}
}

func (e *ExtractorRuntime) allowTenantTrigger(tenantID string, now time.Time) bool {
	e.rateMu.Lock()
	defer e.rateMu.Unlock()
	cutoff := now.Add(-1 * time.Minute)
	hits := e.tenantHits[tenantID]
	kept := hits[:0]
	for _, ts := range hits {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= maxTenantTriggersPerMin {
		e.tenantHits[tenantID] = kept
		return false
	}
	e.tenantHits[tenantID] = append(kept, now)
	return true
}

func (e *ExtractorRuntime) notifyWorker() {
	if e == nil {
		return
	}
	select {
	case e.notifyCh <- struct{}{}:
	default:
	}
}

// Wait stops the worker loop and waits for in-flight extraction workers until ctx expires.
func (e *ExtractorRuntime) Wait(ctx context.Context) {
	if e == nil {
		return
	}
	e.cancel()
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
	ID                string                `json:"id"`
	PurchaseID        string                `json:"purchase_id"`
	Status            string                `json:"status"`
	ModelUsed         string                `json:"model_used"`
	PromptVersion     string                `json:"prompt_version"`
	RawResponse       string                `json:"raw_response,omitempty"`
	ExtractedJSON     json.RawMessage       `json:"extracted_json,omitempty"`
	PagesJSON         json.RawMessage       `json:"pages_json,omitempty"`
	DocumentsJSON     json.RawMessage       `json:"documents_json,omitempty"`
	PhotosFingerprint string                `json:"photos_fingerprint,omitempty"`
	IsStale           bool                  `json:"is_stale"`
	HardFlags         []string              `json:"hard_flags"`
	MatchSuggestions  []ItemMatchSuggestion `json:"match_suggestions"`
	EffectiveItems    []EffectiveItemHPP    `json:"effective_items,omitempty"`
	AINotes           []string              `json:"ai_notes"`
	TaxMode           string                `json:"tax_mode"`
	PPNAmount         *float64              `json:"ppn_amount"`
	SubtotalDPP       *float64              `json:"subtotal_dpp"`
	DiscountTotal     *float64              `json:"discount_total"`
	Rounding          *float64              `json:"rounding"`
	GrandTotal        *float64              `json:"grand_total"`
	LatencyMs         int                   `json:"latency_ms"`
	PromptTokens      int                   `json:"prompt_tokens"`
	CompletionTokens  int                   `json:"completion_tokens"`
	FinishReason      string                `json:"finish_reason"`
	ErrorMessage      string                `json:"error_message,omitempty"`
	AttemptCount      int                   `json:"attempt_count"`
	CreatedBy         string                `json:"created_by,omitempty"`
	CreatedAt         string                `json:"created_at"`
	UpdatedAt         string                `json:"updated_at"`
}

// SetExtractor attaches an ExtractorRuntime to the purchases Service.
func (s *Service) SetExtractor(rt *ExtractorRuntime) {
	s.extractor = rt
}

// StartExtractionWorker starts the DB-backed polling worker goroutines (idempotent).
func (s *Service) StartExtractionWorker() {
	if s.extractor == nil || !s.extractor.enabled || s.extractor.client == nil {
		return
	}
	reader, ok := s.store.(storage.Reader)
	if !ok || reader == nil {
		return
	}
	s.extractor.startedMu.Lock()
	if s.extractor.started {
		s.extractor.startedMu.Unlock()
		return
	}
	s.extractor.started = true
	s.extractor.startedMu.Unlock()

	workers := s.extractor.concurrency
	if workers < 1 {
		workers = 1
	}
	if workers > 2 {
		workers = 2
	}
	for i := 0; i < workers; i++ {
		s.extractor.wg.Add(1)
		go s.extractionWorkerLoop(reader)
	}
}

// WaitExtractions waits for active background extraction workers during graceful shutdown.
func (s *Service) WaitExtractions(ctx context.Context) {
	if s.extractor != nil {
		s.extractor.Wait(ctx)
	}
}

// RecoverStaleExtractions requeues expired-lease PROCESSING jobs (up to 3 attempts) or fails them.
func (s *Service) RecoverStaleExtractions(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE purchase_extractions
		SET status = CASE WHEN attempt_count < 3 THEN 'QUEUED' ELSE 'FAILED' END,
		    lease_expires_at = NULL,
		    error_message = CASE WHEN attempt_count < 3 THEN error_message ELSE 'job kedaluwarsa atau server restart' END,
		    updated_at = NOW()
		WHERE status = 'PROCESSING'
		  AND (
		      (lease_expires_at IS NOT NULL AND lease_expires_at < NOW())
		      OR (lease_expires_at IS NULL AND updated_at < NOW() - INTERVAL '5 minutes')
		  )
	`)
	return err
}

// TriggerPurchaseExtraction validates preconditions, queues an extraction job in DB, and wakes the worker.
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
	if !s.extractor.allowTenantTrigger(tenantID.String(), time.Now()) {
		return PurchaseExtractionDTO{}, ErrExtractionRateLimited
	}

	if _, err := s.loadPurchaseForExtract(ctx, tenantID, purchaseID); err != nil {
		return PurchaseExtractionDTO{}, err
	}
	photoMetas, err := s.loadPhotoMetas(ctx, tenantID, purchaseID)
	if err != nil {
		return PurchaseExtractionDTO{}, err
	}
	if len(photoMetas) == 0 {
		return PurchaseExtractionDTO{}, ErrNoPurchasePhotos
	}
	if len(photoMetas) > maxExtractionPages {
		return PurchaseExtractionDTO{}, fmt.Errorf("jumlah foto melebihi batas maksimal %d halaman", maxExtractionPages)
	}
	fingerprint := computePhotosFingerprint(photoMetas)

	if err := s.expireStaleForPurchase(ctx, tenantID, purchaseID); err != nil {
		slog.Warn("expire stale extraction failed", "purchase_id", purchaseID.String(), "err", err)
	}

	job, _, err := s.insertQueuedExtraction(ctx, tenantID, purchaseID, userID, fingerprint)
	if err != nil {
		return PurchaseExtractionDTO{}, err
	}

	s.StartExtractionWorker()
	s.extractor.notifyWorker()

	return job, nil
}

// BackfillCandidate describes a purchase with photos eligible for CLI backfill extraction.
type BackfillCandidate struct {
	TenantID        pgtype.UUID
	PurchaseID      pgtype.UUID
	PhotoCount      int
	LatestStatus    string
	PurchaseDate    string
	ExpenseCategory string
}

// ListBackfillCandidates lists purchases that have at least one uploaded photo.
// When onlyUnextracted is true, purchases with an active or completed extraction
// (QUEUED, PROCESSING, READY_REVIEW, APPLIED) are excluded.
func (s *Service) ListBackfillCandidates(
	ctx context.Context,
	limit int,
	onlyUnextracted bool,
) ([]BackfillCandidate, error) {
	query := `
		SELECT
			p.tenant_id,
			p.id,
			COUNT(pp.id)::int AS photo_count,
			COALESCE((
				SELECT pe.status
				FROM purchase_extractions pe
				WHERE pe.tenant_id = p.tenant_id AND pe.purchase_id = p.id
				ORDER BY pe.created_at DESC, pe.id DESC
				LIMIT 1
			), '') AS latest_status,
			TO_CHAR(p.purchase_date, 'YYYY-MM-DD') AS purchase_date,
			p.expense_category
		FROM purchases p
		JOIN purchase_photos pp
		  ON pp.purchase_id = p.id AND pp.tenant_id = p.tenant_id
		WHERE ($1::boolean = FALSE OR NOT EXISTS (
			SELECT 1
			FROM purchase_extractions pe
			WHERE pe.tenant_id = p.tenant_id
			  AND pe.purchase_id = p.id
			  AND pe.status IN ('QUEUED', 'PROCESSING', 'READY_REVIEW', 'APPLIED')
		))
		GROUP BY p.tenant_id, p.id, p.purchase_date, p.expense_category, p.created_at
		ORDER BY p.created_at ASC, p.id ASC
	`
	var (
		rows pgx.Rows
		err  error
	)
	if limit > 0 {
		rows, err = s.pool.Query(ctx, query+" LIMIT $2", onlyUnextracted, limit)
	} else {
		rows, err = s.pool.Query(ctx, query, onlyUnextracted)
	}
	if err != nil {
		return nil, fmt.Errorf("list backfill candidates: %w", err)
	}
	defer rows.Close()

	out := make([]BackfillCandidate, 0)
	for rows.Next() {
		var c BackfillCandidate
		if err := rows.Scan(
			&c.TenantID,
			&c.PurchaseID,
			&c.PhotoCount,
			&c.LatestStatus,
			&c.PurchaseDate,
			&c.ExpenseCategory,
		); err != nil {
			return nil, fmt.Errorf("scan backfill candidate: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate backfill candidates: %w", err)
	}
	return out, nil
}

// RunExtractionSync queues, claims, and executes a single purchase extraction synchronously.
// Intended for controlled CLI backfill without spawning background web worker goroutines.
func (s *Service) RunExtractionSync(
	ctx context.Context,
	tenantID, purchaseID pgtype.UUID,
) (PurchaseExtractionDTO, error) {
	if s.extractor == nil || s.extractor.client == nil {
		return PurchaseExtractionDTO{}, ErrExtractionDisabled
	}
	reader, ok := s.store.(storage.Reader)
	if !ok || reader == nil {
		return PurchaseExtractionDTO{}, ErrStorageUnavailable
	}
	if _, err := s.loadPurchaseForExtract(ctx, tenantID, purchaseID); err != nil {
		return PurchaseExtractionDTO{}, err
	}
	photoMetas, err := s.loadPhotoMetas(ctx, tenantID, purchaseID)
	if err != nil {
		return PurchaseExtractionDTO{}, err
	}
	if len(photoMetas) == 0 {
		return PurchaseExtractionDTO{}, ErrNoPurchasePhotos
	}
	if len(photoMetas) > maxExtractionPages {
		return PurchaseExtractionDTO{}, fmt.Errorf("jumlah foto melebihi batas maksimal %d halaman", maxExtractionPages)
	}
	fingerprint := computePhotosFingerprint(photoMetas)

	if err := s.expireStaleForPurchase(ctx, tenantID, purchaseID); err != nil {
		slog.Warn("expire stale extraction failed", "purchase_id", purchaseID.String(), "err", err)
	}

	queued, _, err := s.insertQueuedExtraction(ctx, tenantID, purchaseID, pgtype.UUID{}, fingerprint)
	if err != nil {
		return PurchaseExtractionDTO{}, err
	}

	var jobID pgtype.UUID
	if err := jobID.Scan(queued.ID); err != nil {
		return PurchaseExtractionDTO{}, fmt.Errorf("parse queued job id: %w", err)
	}
	var pagesJSON []byte
	err = s.pool.QueryRow(ctx, `
		UPDATE purchase_extractions
		SET status = 'PROCESSING',
		    lease_expires_at = NOW() + INTERVAL '5 minutes',
		    updated_at = NOW()
		WHERE id = $1 AND status = 'QUEUED'
		RETURNING pages_json
	`, jobID).Scan(&pagesJSON)
	if err != nil {
		return PurchaseExtractionDTO{}, fmt.Errorf("claim backfill job: %w", err)
	}

	s.processClaimedJob(ctx, reader, claimedExtractionJob{
		ID:         jobID,
		TenantID:   tenantID,
		PurchaseID: purchaseID,
		PagesJSON:  pagesJSON,
	})

	return s.GetLatestPurchaseExtraction(ctx, tenantID, purchaseID)
}

// GetLatestPurchaseExtraction returns the newest extraction job for a purchase.
// includeRaw defaults to false unless explicitly requested via ?include_raw=1.
func (s *Service) GetLatestPurchaseExtraction(
	ctx context.Context,
	tenantID, purchaseID pgtype.UUID,
	includeRaw ...bool,
) (PurchaseExtractionDTO, error) {
	if _, err := s.loadPurchaseForExtract(ctx, tenantID, purchaseID); err != nil {
		return PurchaseExtractionDTO{}, err
	}
	wantRaw := len(includeRaw) > 0 && includeRaw[0]
	row := s.pool.QueryRow(ctx, `
		SELECT id, purchase_id, status, model_used, prompt_version, raw_response,
		       extracted_json, pages_json, documents_json, photos_fingerprint,
		       hard_flags, match_suggestions, ai_notes, tax_mode,
		       ppn_amount, subtotal_dpp, discount_total, rounding, grand_total,
		       latency_ms, prompt_tokens, completion_tokens, finish_reason,
		       error_message, attempt_count, created_by, created_at, updated_at
		FROM purchase_extractions
		WHERE tenant_id = $1 AND purchase_id = $2
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, tenantID, purchaseID)
	dto, err := scanExtractionRow(row, wantRaw)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PurchaseExtractionDTO{}, ErrExtractionNotFound
		}
		return PurchaseExtractionDTO{}, fmt.Errorf("get latest extraction: %w", err)
	}
	if dto.PhotosFingerprint != "" {
		if metas, err := s.loadPhotoMetas(ctx, tenantID, purchaseID); err == nil {
			dto.IsStale = computePhotosFingerprint(metas) != dto.PhotosFingerprint
		}
	}
	populateExtractionEffectiveHPP(&dto)
	return dto, nil
}

func populateExtractionEffectiveHPP(dto *PurchaseExtractionDTO) {
	if dto == nil || len(dto.ExtractedJSON) == 0 {
		return
	}
	var receipt ExtractedReceipt
	if err := json.Unmarshal(dto.ExtractedJSON, &receipt); err != nil {
		return
	}
	checks := ValidateExtraction(receipt)
	if strings.TrimSpace(dto.TaxMode) == "" {
		dto.TaxMode = checks.TaxMode
	}
	receipt.TaxMode = dto.TaxMode
	dto.EffectiveItems = ComputeReceiptEffectiveHPP(receipt)
}

// ListPurchaseExtractions returns extraction history for a purchase (without raw_response).
func (s *Service) ListPurchaseExtractions(
	ctx context.Context,
	tenantID, purchaseID pgtype.UUID,
) ([]PurchaseExtractionDTO, error) {
	if _, err := s.loadPurchaseForExtract(ctx, tenantID, purchaseID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, purchase_id, status, model_used, prompt_version, '' AS raw_response,
		       extracted_json, pages_json, documents_json, photos_fingerprint,
		       hard_flags, match_suggestions, ai_notes, tax_mode,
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

type claimedExtractionJob struct {
	ID         pgtype.UUID
	TenantID   pgtype.UUID
	PurchaseID pgtype.UUID
	PagesJSON  []byte
}

func (s *Service) extractionWorkerLoop(reader storage.Reader) {
	defer s.extractor.wg.Done()
	ctx := s.extractor.baseCtx
	ticker := time.NewTicker(s.extractor.pollInterval)
	defer ticker.Stop()

	for {
		if ctx.Err() != nil {
			return
		}
		job, ok, err := s.claimNextExtractionJob(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Error("claim extraction job failed", "err", err)
		} else if ok {
			s.processClaimedJob(ctx, reader, job)
			continue
		}

		select {
		case <-ctx.Done():
			return
		case <-s.extractor.notifyCh:
		case <-ticker.C:
		}
	}
}

func (s *Service) claimNextExtractionJob(ctx context.Context) (claimedExtractionJob, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return claimedExtractionJob{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var job claimedExtractionJob
	err = tx.QueryRow(ctx, `
		SELECT id, tenant_id, purchase_id, pages_json
		FROM purchase_extractions
		WHERE status = 'QUEUED'
		   OR (status = 'PROCESSING' AND lease_expires_at IS NOT NULL AND lease_expires_at < NOW())
		ORDER BY created_at ASC, id ASC
		FOR UPDATE SKIP LOCKED
		LIMIT 1
	`).Scan(&job.ID, &job.TenantID, &job.PurchaseID, &job.PagesJSON)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return claimedExtractionJob{}, false, nil
		}
		return claimedExtractionJob{}, false, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE purchase_extractions
		SET status = 'PROCESSING',
		    lease_expires_at = NOW() + INTERVAL '5 minutes',
		    updated_at = NOW()
		WHERE id = $1
	`, job.ID); err != nil {
		return claimedExtractionJob{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return claimedExtractionJob{}, false, err
	}
	return job, true, nil
}

func (s *Service) processClaimedJob(ctx context.Context, reader storage.Reader, job claimedExtractionJob) {
	meta, err := s.loadPurchaseForExtract(ctx, job.TenantID, job.PurchaseID)
	if err != nil {
		s.markExtractionFailed(job.ID, ExtractResponse{}, err.Error())
		return
	}
	photos, err := s.loadExtractionPhotos(ctx, reader, job.TenantID, job.PurchaseID)
	if err != nil {
		s.markExtractionFailed(job.ID, ExtractResponse{}, err.Error())
		return
	}

	var existingChunks []PageExtractionChunk
	if len(job.PagesJSON) > 0 {
		_ = json.Unmarshal(job.PagesJSON, &existingChunks)
	}
	maxDonePage := 0
	for _, ch := range existingChunks {
		if ch.EndPage > maxDonePage {
			maxDonePage = ch.EndPage
		}
	}

	chunkSize := s.extractor.pagesPerChunk
	if chunkSize <= 0 {
		chunkSize = defaultPagesPerChunk
	}

	chunks := existingChunks
	for i := 0; i < len(photos); i += chunkSize {
		end := i + chunkSize
		if end > len(photos) {
			end = len(photos)
		}
		window := photos[i:end]
		startPage := window[0].PageOrder
		endPage := window[len(window)-1].PageOrder
		if endPage <= maxDonePage {
			continue
		}

		res, err := s.extractor.client.Extract(ctx, ExtractRequest{
			PurchaseNotes:   meta.Notes,
			ExpenseCategory: meta.ExpenseCategory,
			AffectStock:     &meta.AffectStock,
			Photos:          window,
		})
		if err != nil {
			s.markExtractionFailed(job.ID, res, fmt.Sprintf("halaman %d-%d: %v", startPage, endPage, err))
			return
		}
		chunks = append(chunks, PageExtractionChunk{
			StartPage:        startPage,
			EndPage:          endPage,
			Receipt:          res.Receipt,
			RawResponse:      truncateUTF8(res.RawResponse, maxRawResponseBytes/4),
			ModelUsed:        res.ModelUsed,
			FinishReason:     res.FinishReason,
			LatencyMs:        res.LatencyMs,
			PromptTokens:     res.PromptTokens,
			CompletionTokens: res.CompletionTokens,
			AttemptCount:     res.AttemptCount,
		})
		if err := s.checkpointExtractionPages(job.ID, chunks); err != nil {
			slog.Error("checkpoint extraction pages failed", "job_id", job.ID.String(), "err", err)
		}
	}

	stitched, docs, aggRes := stitchExtractedPages(chunks)
	s.finalizeExtractionSuccess(ctx, job.ID, job.TenantID, job.PurchaseID, meta.SupplierID, stitched, docs, chunks, aggRes)
}

func (s *Service) checkpointExtractionPages(jobID pgtype.UUID, chunks []PageExtractionChunk) error {
	pagesBytes, err := json.Marshal(chunks)
	if err != nil {
		return err
	}
	writeCtx, cancel := context.WithTimeout(context.Background(), dbFinalWriteTimeout)
	defer cancel()
	_, err = s.pool.Exec(writeCtx, `
		UPDATE purchase_extractions
		SET pages_json = $2,
		    lease_expires_at = NOW() + INTERVAL '5 minutes',
		    updated_at = NOW()
		WHERE id = $1
	`, jobID, pagesBytes)
	return err
}

func (s *Service) finalizeExtractionSuccess(
	ctx context.Context,
	jobID, tenantID, purchaseID, supplierID pgtype.UUID,
	receipt ExtractedReceipt,
	docs []ExtractedReceipt,
	chunks []PageExtractionChunk,
	res ExtractResponse,
) {
	checks := ValidateExtraction(receipt)
	suggestions, _, foreignFlag, err := MatchReceiptItems(ctx, s.pool, tenantID, supplierID, receipt.SupplierName, receipt.Items)
	if err != nil {
		s.markExtractionFailed(jobID, res, fmt.Sprintf("matching produk gagal: %v", err))
		return
	}
	if foreignFlag {
		checks.HardFlags = appendUniqueFlag(checks.HardFlags, "item_asing_perlu_cek")
	}

	notes := receipt.Notes
	if notes == nil {
		notes = []string{}
	}
	if len(docs) > 1 {
		if hasAnySameItemsDiffTotal(docs) {
			checks.HardFlags = appendUniqueFlag(checks.HardFlags, "duplikat_item_beda_harga")
		}
		if hasAnyPossibleSameDayRepeat(docs) {
			notes = appendUniqueFlag(notes, "Ada 2 nota PAID bernomor beda dengan tanggal/total/item mirip; pastikan bukan duplikat.")
		}
	}

	extractedBytes, _ := json.Marshal(receipt)
	pagesBytes, _ := json.Marshal(chunks)
	if docs == nil {
		docs = []ExtractedReceipt{}
	}
	docsBytes, _ := json.Marshal(docs)
	flagsBytes, _ := json.Marshal(checks.HardFlags)
	suggBytes, _ := json.Marshal(suggestions)
	if !supplierID.Valid && strings.TrimSpace(receipt.SupplierName) == "" {
		if suggested, serr := SuggestSuppliersFromAliases(ctx, s.pool, tenantID, receipt.Items); serr == nil {
			notes = appendSupplierAliasSuggestionNote(notes, suggested)
		}
	}
	notesBytes, _ := json.Marshal(notes)

	writeCtx, cancel := context.WithTimeout(context.Background(), dbFinalWriteTimeout)
	defer cancel()

	if _, err := s.pool.Exec(writeCtx, `
		UPDATE purchase_extractions
		SET status = 'READY_REVIEW',
		    lease_expires_at = NULL,
		    model_used = $2,
		    prompt_version = $3,
		    raw_response = $4,
		    extracted_json = $5,
		    pages_json = $6,
		    documents_json = $7,
		    hard_flags = $8,
		    match_suggestions = $9,
		    ai_notes = $10,
		    tax_mode = $11,
		    ppn_amount = $12,
		    subtotal_dpp = $13,
		    discount_total = $14,
		    rounding = $15,
		    grand_total = $16,
		    latency_ms = $17,
		    prompt_tokens = $18,
		    completion_tokens = $19,
		    finish_reason = $20,
		    attempt_count = $21,
		    error_message = '',
		    updated_at = NOW()
		WHERE id = $1
	`,
		jobID, res.ModelUsed, res.PromptVersion, truncateUTF8(res.RawResponse, maxRawResponseBytes),
		extractedBytes, pagesBytes, docsBytes, flagsBytes, suggBytes, notesBytes, checks.TaxMode,
		checks.PPNAmount, checks.SubtotalDPP, checks.DiscountTotal, checks.Rounding, checks.GrandTotal,
		res.LatencyMs, res.PromptTokens, res.CompletionTokens, res.FinishReason, res.AttemptCount,
	); err != nil {
		slog.Error("finalize extraction db write failed", "job_id", jobID.String(), "err", err)
		return
	}

	if len(docs) > 1 && purchaseID.Valid {
		hasLanjutan, lErr := s.hasPurchasePhotoDocType(ctx, tenantID, purchaseID, DocTypeLanjutan)
		if lErr != nil {
			slog.Warn("check LANJUTAN photo failed", "job_id", jobID.String(), "purchase_id", purchaseID.String(), "err", lErr)
		}
		if hasLanjutan {
			// User manually merged continuation photos onto this purchase; never auto-split them back apart.
			if gt, ok := ParseAmount(receipt.GrandTotal); !ok || gt <= 0 {
				for _, d := range docs[1:] {
					if gtNext, okNext := ParseAmount(d.GrandTotal); okNext && gtNext > 0 && len(d.Items) == 0 {
						receipt = mergeIntoDocument(receipt, d)
						mergedBytes, _ := json.Marshal(receipt)
						mergedChecks := ValidateExtraction(receipt)
						_, _ = s.pool.Exec(writeCtx, `
							UPDATE purchase_extractions
							SET extracted_json = $2,
							    grand_total = $3,
							    tax_mode = $4,
							    ppn_amount = $5,
							    subtotal_dpp = $6,
							    discount_total = $7,
							    rounding = $8
							WHERE id = $1
						`, jobID, mergedBytes, mergedChecks.GrandTotal, mergedChecks.TaxMode, mergedChecks.PPNAmount, mergedChecks.SubtotalDPP, mergedChecks.DiscountTotal, mergedChecks.Rounding)
						break
					}
				}
			}
		} else {
			roles := resolveAutoSplitAccountingRoles(docs)
			if _, err := s.splitPurchaseDocumentsWithRoles(ctx, tenantID, purchaseID, pgtype.UUID{}, roles); err != nil {
				slog.Warn("auto-split purchase documents failed", "job_id", jobID.String(), "purchase_id", purchaseID.String(), "err", err)
			}
		}
	}
}

func (s *Service) hasPurchasePhotoDocType(ctx context.Context, tenantID, purchaseID pgtype.UUID, docType string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM purchase_photos
			WHERE tenant_id = $1 AND purchase_id = $2 AND UPPER(doc_type) = UPPER($3)
		)
	`, tenantID, purchaseID, docType).Scan(&exists)
	return exists, err
}

func (s *Service) markExtractionFailed(jobID pgtype.UUID, res ExtractResponse, errMsg string) {
	writeCtx, cancel := context.WithTimeout(context.Background(), dbFinalWriteTimeout)
	defer cancel()
	if _, err := s.pool.Exec(writeCtx, `
		UPDATE purchase_extractions
		SET status = 'FAILED',
		    lease_expires_at = NULL,
		    model_used = $2,
		    raw_response = $3,
		    latency_ms = $4,
		    prompt_tokens = $5,
		    completion_tokens = $6,
		    finish_reason = $7,
		    attempt_count = GREATEST(attempt_count, $8),
		    error_message = $9,
		    updated_at = NOW()
		WHERE id = $1
	`,
		jobID, res.ModelUsed, truncateUTF8(res.RawResponse, maxRawResponseBytes),
		res.LatencyMs, res.PromptTokens, res.CompletionTokens, res.FinishReason, res.AttemptCount,
		truncateUTF8(errMsg, 1000),
	); err != nil {
		slog.Error("mark extraction failed db write error", "job_id", jobID.String(), "err", err)
	}
}

type purchaseExtractMeta struct {
	SupplierID      pgtype.UUID
	Notes           string
	ExpenseCategory string
	AffectStock     bool
}

func (s *Service) loadPurchaseForExtract(ctx context.Context, tenantID, purchaseID pgtype.UUID) (purchaseExtractMeta, error) {
	var meta purchaseExtractMeta
	err := s.pool.QueryRow(ctx, `
		SELECT supplier_id, notes, COALESCE(expense_category, 'DAGANG'), COALESCE(affect_stock, true)
		FROM purchases
		WHERE id = $1 AND tenant_id = $2
	`, purchaseID, tenantID).Scan(&meta.SupplierID, &meta.Notes, &meta.ExpenseCategory, &meta.AffectStock)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return purchaseExtractMeta{}, ErrPurchaseNotFound
		}
		return purchaseExtractMeta{}, fmt.Errorf("load purchase for extract: %w", err)
	}
	return meta, nil
}

type photoMetaRow struct {
	TenantID      pgtype.UUID
	PhotoKey      string
	PageOrder     int
	DocType       string
	DocTypeCustom string
	RotationDeg   int
	Note          string
}

func (s *Service) loadPhotoMetas(ctx context.Context, tenantID, purchaseID pgtype.UUID) ([]photoMetaRow, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT tenant_id, photo_key, page_order, doc_type, COALESCE(doc_type_custom, ''), COALESCE(rotation_deg, 0), note
		FROM purchase_photos
		WHERE tenant_id = $1 AND purchase_id = $2
		ORDER BY page_order ASC, created_at ASC, id ASC
	`, tenantID, purchaseID)
	if err != nil {
		return nil, fmt.Errorf("load photo metas: %w", err)
	}
	defer rows.Close()

	var metas []photoMetaRow
	for rows.Next() {
		var m photoMetaRow
		if err := rows.Scan(&m.TenantID, &m.PhotoKey, &m.PageOrder, &m.DocType, &m.DocTypeCustom, &m.RotationDeg, &m.Note); err != nil {
			return nil, fmt.Errorf("scan photo meta: %w", err)
		}
		if m.TenantID != tenantID {
			return nil, errors.New("tenant mismatch pada foto nota")
		}
		metas = append(metas, m)
	}
	return metas, rows.Err()
}

func computePhotosFingerprint(metas []photoMetaRow) string {
	h := sha256.New()
	for _, m := range metas {
		fmt.Fprintf(h, "%s|%d|%d|%s|%s|%s\n", m.PhotoKey, m.PageOrder, m.RotationDeg, m.DocType, m.DocTypeCustom, m.Note)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *Service) expireStaleForPurchase(ctx context.Context, tenantID, purchaseID pgtype.UUID) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE purchase_extractions
		SET status = 'FAILED',
		    lease_expires_at = NULL,
		    error_message = 'job kedaluwarsa atau server restart',
		    updated_at = NOW()
		WHERE tenant_id = $1 AND purchase_id = $2
		  AND status IN ('QUEUED', 'PROCESSING')
		  AND (
		      (lease_expires_at IS NOT NULL AND lease_expires_at < NOW())
		      OR (lease_expires_at IS NULL AND updated_at < NOW() - INTERVAL '5 minutes')
		  )
	`, tenantID, purchaseID)
	return err
}

func (s *Service) insertQueuedExtraction(
	ctx context.Context,
	tenantID, purchaseID, userID pgtype.UUID,
	photosFingerprint string,
) (PurchaseExtractionDTO, pgtype.UUID, error) {
	row := s.pool.QueryRow(ctx, `
		INSERT INTO purchase_extractions (tenant_id, purchase_id, status, prompt_version, photos_fingerprint, created_by)
		VALUES ($1, $2, 'QUEUED', $3, $4, $5)
		RETURNING id, purchase_id, status, model_used, prompt_version, raw_response,
		          extracted_json, pages_json, documents_json, photos_fingerprint,
		          hard_flags, match_suggestions, ai_notes, tax_mode,
		          ppn_amount, subtotal_dpp, discount_total, rounding, grand_total,
		          latency_ms, prompt_tokens, completion_tokens, finish_reason,
		          error_message, attempt_count, created_by, created_at, updated_at
	`, tenantID, purchaseID, ExtractPromptVersion, photosFingerprint, userID)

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
	metas, err := s.loadPhotoMetas(ctx, tenantID, purchaseID)
	if err != nil {
		return nil, err
	}
	if len(metas) == 0 {
		return nil, ErrNoPurchasePhotos
	}
	if len(metas) > maxExtractionPages {
		return nil, fmt.Errorf("jumlah foto melebihi batas maksimal %d halaman", maxExtractionPages)
	}

	photos := make([]ExtractPhotoInput, 0, len(metas))
	for _, m := range metas {
		cleanKey := strings.TrimPrefix(strings.TrimSpace(m.PhotoKey), "/media/")
		data, ct, err := reader.Get(ctx, cleanKey)
		if err != nil {
			return nil, fmt.Errorf("baca foto halaman %d: %w", m.PageOrder, err)
		}
		if len(data) > maxSinglePhotoBytes {
			return nil, fmt.Errorf("foto halaman %d melebihi batas 4 MB", m.PageOrder)
		}
		normData, normCT := normalizePhotoForVision(data, ct, m.RotationDeg)
		photos = append(photos, ExtractPhotoInput{
			PageOrder:     m.PageOrder,
			DocType:       m.DocType,
			DocTypeCustom: m.DocTypeCustom,
			RotationDeg:   m.RotationDeg,
			Note:          m.Note,
			ContentType:   normCT,
			Data:          normData,
		})
	}
	return photos, nil
}

// normalizePhotoForVision rotates JPEG/PNG images by rotationDeg (90/180/270) and downscales
// images exceeding defaultMaxImageDim to reduce Vision API payload and RAM usage.
func normalizePhotoForVision(data []byte, contentType string, rotationDeg int) ([]byte, string) {
	rot := ((rotationDeg % 360) + 360) % 360
	if rot != 90 && rot != 180 && rot != 270 {
		rot = 0
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return data, contentType
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if rot == 0 && w <= defaultMaxImageDim && h <= defaultMaxImageDim {
		return data, contentType
	}
	if rot != 0 {
		img = rotateImage(img, rot)
	}
	if img.Bounds().Dx() > defaultMaxImageDim || img.Bounds().Dy() > defaultMaxImageDim {
		img = downscaleImage(img, defaultMaxImageDim)
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 82}); err != nil {
		return data, contentType
	}
	return out.Bytes(), "image/jpeg"
}

func rotateImage(src image.Image, deg int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	switch deg {
	case 90:
		dst := image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(h-1-y, x, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
		return dst
	case 180:
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(w-1-x, h-1-y, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
		return dst
	case 270:
		dst := image.NewRGBA(image.Rect(0, 0, h, w))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				dst.Set(y, w-1-x, src.At(b.Min.X+x, b.Min.Y+y))
			}
		}
		return dst
	default:
		return src
	}
}

func downscaleImage(src image.Image, maxDim int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	scale := float64(maxDim) / float64(max(w, h))
	nw := max(1, int(math.Round(float64(w)*scale)))
	nh := max(1, int(math.Round(float64(h)*scale)))
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		sy := b.Min.Y + y*h/nh
		for x := 0; x < nw; x++ {
			sx := b.Min.X + x*w/nw
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}

// stitchExtractedPages deterministically merges page-by-page extraction chunks into a single
// primary ExtractedReceipt and a documents slice (when multi-document/nota kembar is detected).
func stitchExtractedPages(chunks []PageExtractionChunk) (ExtractedReceipt, []ExtractedReceipt, ExtractResponse) {
	if len(chunks) == 0 {
		return ExtractedReceipt{}, nil, ExtractResponse{PromptVersion: ExtractPromptVersion}
	}
	agg := ExtractResponse{
		PromptVersion: ExtractPromptVersion,
		ModelUsed:     chunks[len(chunks)-1].ModelUsed,
		FinishReason:  chunks[len(chunks)-1].FinishReason,
	}
	var rawParts []string
	for _, ch := range chunks {
		agg.LatencyMs += ch.LatencyMs
		agg.PromptTokens += ch.PromptTokens
		agg.CompletionTokens += ch.CompletionTokens
		agg.AttemptCount += ch.AttemptCount
		if ch.RawResponse != "" {
			rawParts = append(rawParts, ch.RawResponse)
		}
	}
	agg.RawResponse = strings.Join(rawParts, "\n---\n")

	if len(chunks) == 1 {
		docs := normalizeChunkDocuments(chunks[0])
		primary := docs[0]
		if len(docs) > 1 {
			primary.MultiReceiptDetected = true
			primary.Documents = docs
		}
		return primary, docs, agg
	}

	var docs []ExtractedReceipt
	for _, ch := range chunks {
		chunkDocs := normalizeChunkDocuments(ch)
		for _, r := range chunkDocs {
			if idx := findMergeableDocIndex(docs, r); idx >= 0 {
				docs[idx] = mergeIntoDocument(docs[idx], r)
			} else {
				docs = append(docs, r)
			}
		}
	}
	if len(docs) > 1 {
		docs = mergeZeroItemTailPages(docs)
		docs = attachDeliveryNotesToInvoices(docs)
		sortDocsByFirstPage(docs)
	}

	primary := docs[0]
	if len(docs) > 1 {
		primary.MultiReceiptDetected = true
		primary.Documents = docs
	}
	return primary, docs, agg
}

func normalizeChunkDocuments(ch PageExtractionChunk) []ExtractedReceipt {
	fallbackPages := chunkPageRange(ch)
	singlePage := ch.StartPage > 0 && ch.StartPage == ch.EndPage
	r := ch.Receipt
	if len(r.Documents) == 0 {
		if singlePage {
			r.PageNumbers = fallbackPages
		} else {
			r.PageNumbers = ensureDocPageNumbers(r, fallbackPages)
		}
		r.Items = filterSubtotalLines(r.Items, ch.StartPage)
		return []ExtractedReceipt{r}
	}
	docs := make([]ExtractedReceipt, 0, len(r.Documents))
	for _, d := range r.Documents {
		if singlePage {
			d.PageNumbers = fallbackPages
		} else {
			d.PageNumbers = ensureDocPageNumbers(d, fallbackPages)
		}
		d.Items = filterSubtotalLines(d.Items, ch.StartPage)
		docs = append(docs, d)
	}
	return docs
}

func chunkPageRange(ch PageExtractionChunk) []int {
	start := ch.StartPage
	end := ch.EndPage
	if start <= 0 {
		start = end
	}
	if start <= 0 {
		return nil
	}
	if end < start {
		end = start
	}
	pages := make([]int, 0, end-start+1)
	for p := start; p <= end; p++ {
		pages = append(pages, p)
	}
	return pages
}

func collectItemSourcePages(items []ExtractedLineItem) []int {
	raw := make([]int, 0, len(items))
	for _, it := range items {
		if it.SourcePage > 0 {
			raw = append(raw, it.SourcePage)
		}
	}
	return mergePageNumbers(raw)
}

func ensureDocPageNumbers(doc ExtractedReceipt, fallback []int) []int {
	if explicit := mergePageNumbers(doc.PageNumbers); len(explicit) > 0 {
		return explicit
	}
	if fromItems := collectItemSourcePages(doc.Items); len(fromItems) > 0 {
		return fromItems
	}
	return mergePageNumbers(fallback)
}

func mergePageNumbers(groups ...[]int) []int {
	seen := make(map[int]struct{})
	for _, g := range groups {
		for _, p := range g {
			if p > 0 {
				seen[p] = struct{}{}
			}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]int, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Ints(out)
	return out
}

func findMergeableDocIndex(docs []ExtractedReceipt, next ExtractedReceipt) int {
	for i := range docs {
		if shouldMergeDocuments(docs[i], next) {
			return i
		}
	}
	for i := len(docs) - 1; i >= 0; i-- {
		if isAdjacentContinuation(docs[i], next) {
			return i
		}
	}
	return -1
}

func docMaxPage(d ExtractedReceipt) int {
	maxP := 0
	for _, p := range d.PageNumbers {
		if p > maxP {
			maxP = p
		}
	}
	return maxP
}

func docMinPage(d ExtractedReceipt) int {
	minP := 0
	for _, p := range d.PageNumbers {
		if p > 0 && (minP == 0 || p < minP) {
			minP = p
		}
	}
	return minP
}

func isDeliveryNoteDoc(d ExtractedReceipt) bool {
	return strings.EqualFold(strings.TrimSpace(d.DocType), "SURAT_JALAN") ||
		strings.EqualFold(strings.TrimSpace(d.DocRole), "DELIVERY_NOTE")
}

func isNonContinuationDocType(d ExtractedReceipt) bool {
	dt := strings.ToUpper(strings.TrimSpace(d.DocType))
	switch dt {
	case "SURAT_JALAN", "PELUNASAN", "RETUR", "BIAYA", "OPERASIONAL":
		return true
	}
	return isDeliveryNoteDoc(d)
}

func isPurchaseInvoiceCandidate(d ExtractedReceipt) bool {
	dt := strings.ToUpper(strings.TrimSpace(d.DocType))
	switch dt {
	case "SURAT_JALAN", "PELUNASAN", "RETUR":
		return false
	}
	return !isDeliveryNoteDoc(d)
}

// isAdjacentContinuation merges a consecutive photo without PT header or item overlap
// into the immediately preceding open (no grand_total yet) invoice page.
func isAdjacentContinuation(prev, next ExtractedReceipt) bool {
	if hasFinishedGrandTotal(prev) {
		return false
	}
	if isNonContinuationDocType(prev) || isNonContinuationDocType(next) {
		return false
	}
	if normalizeSupplierLookupKey(next.SupplierName) != "" {
		return false
	}
	invA := normalizedInvoiceKey(prev.InvoiceNumber)
	invB := normalizedInvoiceKey(next.InvoiceNumber)
	if invA != "" && invB != "" && invA != invB {
		return false
	}
	dateA := normalizedDateKey(prev.PurchaseDate)
	dateB := normalizedDateKey(next.PurchaseDate)
	if dateA != "" && dateB != "" && dateA != dateB {
		return false
	}
	prevMax := docMaxPage(prev)
	nextMin := docMinPage(next)
	return prevMax > 0 && nextMin == prevMax+1
}

func itemNameOnlyOverlapRatio(invItems, sjItems []ExtractedLineItem) float64 {
	if len(invItems) == 0 || len(sjItems) == 0 {
		return 0
	}
	invNames := make(map[string]struct{}, len(invItems))
	for _, it := range invItems {
		if k := NormalizeAliasKey(it.RawName); k != "" {
			invNames[k] = struct{}{}
		}
	}
	if len(invNames) == 0 {
		return 0
	}
	matched := 0
	total := 0
	for _, it := range sjItems {
		k := NormalizeAliasKey(it.RawName)
		if k == "" {
			continue
		}
		total++
		if _, ok := invNames[k]; ok {
			matched++
		}
	}
	if total == 0 {
		return 0
	}
	return float64(matched) / float64(total)
}

func isZeroItemTailPage(d ExtractedReceipt) bool {
	if len(d.Items) > 0 || !hasFinishedGrandTotal(d) {
		return false
	}
	return !isNonContinuationDocType(d)
}

func tailSupplierCompatible(bodySup, tailSup string) bool {
	tKey := normalizeSupplierLookupKey(tailSup)
	if tKey == "" {
		return true
	}
	bKey := normalizeSupplierLookupKey(bodySup)
	if bKey == "" {
		return true
	}
	return bKey == tKey || strings.Contains(bKey, tKey) || strings.Contains(tKey, bKey)
}

func pagesAdjacent(a, b ExtractedReceipt) bool {
	maxA, minA := docMaxPage(a), docMinPage(a)
	maxB, minB := docMaxPage(b), docMinPage(b)
	if maxA <= 0 || maxB <= 0 {
		return false
	}
	return maxA+1 == minB || maxB+1 == minA
}

// mergeZeroItemTailPages merges an adjacent 0-item summary/signature tail page (with grand_total > 0)
// into its neighboring open invoice body page (items > 0, no grand_total yet), in normal or reversed order.
func mergeZeroItemTailPages(docs []ExtractedReceipt) []ExtractedReceipt {
	consumed := make([]bool, len(docs))
	for i := range docs {
		if consumed[i] || !isZeroItemTailPage(docs[i]) {
			continue
		}
		tail := docs[i]
		targetIdx := -1
		for j := range docs {
			if j == i || consumed[j] {
				continue
			}
			body := docs[j]
			if len(body.Items) == 0 || hasFinishedGrandTotal(body) || isNonContinuationDocType(body) {
				continue
			}
			if !tailSupplierCompatible(body.SupplierName, tail.SupplierName) {
				continue
			}
			bInv, tInv := strings.TrimSpace(body.InvoiceNumber), strings.TrimSpace(tail.InvoiceNumber)
			if bInv != "" && tInv != "" && !strings.EqualFold(bInv, tInv) {
				continue
			}
			// Keep strict date guard unless both pages explicitly share the same invoice number.
			if bInv == "" || tInv == "" {
				if bDate, tDate := strings.TrimSpace(body.PurchaseDate), strings.TrimSpace(tail.PurchaseDate); bDate != "" && tDate != "" && bDate != tDate {
					continue
				}
			}
			if pagesAdjacent(body, tail) {
				targetIdx = j
				break
			}
		}
		if targetIdx >= 0 {
			docs[targetIdx] = mergeIntoDocument(docs[targetIdx], tail)
			consumed[i] = true
		}
	}
	out := make([]ExtractedReceipt, 0, len(docs))
	for i, d := range docs {
		if !consumed[i] {
			out = append(out, d)
		}
	}
	return out
}

// attachDeliveryNotesToInvoices (Opsi 1) attaches compatible SURAT_JALAN photos as
// page attachments on their matching invoice WITHOUT merging SJ items or totals.
func attachDeliveryNotesToInvoices(docs []ExtractedReceipt) []ExtractedReceipt {
	invoiceIndices := make([]int, 0, len(docs))
	for i, d := range docs {
		if isPurchaseInvoiceCandidate(d) {
			invoiceIndices = append(invoiceIndices, i)
		}
	}
	if len(invoiceIndices) == 0 {
		return docs
	}
	attached := make([]bool, len(docs))
	for i, sj := range docs {
		if !isDeliveryNoteDoc(sj) {
			continue
		}
		targetIdx := findInvoiceForDeliveryNote(docs, invoiceIndices, sj)
		if targetIdx < 0 {
			continue
		}
		docs[targetIdx].PageNumbers = mergePageNumbers(docs[targetIdx].PageNumbers, sj.PageNumbers)
		if len(sj.PageNumbers) > 0 {
			note := fmt.Sprintf("Halaman %v dilampirkan sebagai Surat Jalan (tanpa menggandakan barang).", sj.PageNumbers)
			docs[targetIdx].Notes = appendUniqueFlag(docs[targetIdx].Notes, note)
		}
		attached[i] = true
	}
	out := make([]ExtractedReceipt, 0, len(docs))
	for i, d := range docs {
		if !attached[i] {
			out = append(out, d)
		}
	}
	return out
}

func findInvoiceForDeliveryNote(docs []ExtractedReceipt, invoiceIndices []int, sj ExtractedReceipt) int {
	supSJ := normalizeSupplierLookupKey(sj.SupplierName)
	dateSJ := normalizedDateKey(sj.PurchaseDate)
	invSJ := normalizedInvoiceKey(sj.InvoiceNumber)

	bestIdx := -1
	bestScore := 0
	compatibleCount := 0
	lastCompatibleIdx := -1

	for _, idx := range invoiceIndices {
		inv := docs[idx]
		supInv := normalizeSupplierLookupKey(inv.SupplierName)
		dateInv := normalizedDateKey(inv.PurchaseDate)
		supOK := (supInv == "" || supSJ == "") || suppliersMatchForContinuation(supInv, supSJ)
		dateOK := dateInv == "" || dateSJ == "" || dateInv == dateSJ
		if !supOK || !dateOK {
			continue
		}
		compatibleCount++
		lastCompatibleIdx = idx

		score := 0
		if invNo := normalizedInvoiceKey(inv.InvoiceNumber); invNo != "" && invSJ != "" && invNo == invSJ {
			score = 100
		} else if ratio := itemNameOnlyOverlapRatio(inv.Items, sj.Items); ratio >= 0.50 {
			score = 50 + int(math.Round(ratio*40))
		}
		if score > bestScore {
			bestScore = score
			bestIdx = idx
		}
	}
	if bestIdx >= 0 {
		return bestIdx
	}
	if compatibleCount == 1 && len(invoiceIndices) == 1 {
		return lastCompatibleIdx
	}
	return -1
}

func sortDocsByFirstPage(docs []ExtractedReceipt) {
	firstPage := func(d ExtractedReceipt) int {
		if len(d.PageNumbers) > 0 {
			return d.PageNumbers[0]
		}
		return math.MaxInt
	}
	sort.SliceStable(docs, func(i, j int) bool {
		return firstPage(docs[i]) < firstPage(docs[j])
	})
}

func hasFinishedGrandTotal(r ExtractedReceipt) bool {
	gt, ok := ParseAmount(r.GrandTotal)
	return ok && gt > 0
}

func normalizedInvoiceKey(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func normalizedDateKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if d, err := ParseOptionalDate(s); err == nil && d.Valid {
		return d.Time.Format("2006-01-02")
	}
	return strings.ToLower(s)
}

func isDistinctDocument(prev, next ExtractedReceipt) bool {
	return !shouldMergeDocuments(prev, next)
}

func isExplicitContinuation(r ExtractedReceipt) bool {
	return strings.EqualFold(strings.TrimSpace(r.DocRole), "CONTINUATION") ||
		strings.EqualFold(strings.TrimSpace(r.DocType), "LANJUTAN")
}

func suppliersMatchForContinuation(supA, supB string) bool {
	if supA == "" || supB == "" {
		return false
	}
	if suppliersMatchNormalized(supA, supB) {
		return true
	}
	minLen := len(supA)
	if len(supB) < minLen {
		minLen = len(supB)
	}
	return minLen >= 5 && sequenceRatio(supA, supB) >= 0.85
}

func hasBoundaryOverlap(base, next []ExtractedLineItem) bool {
	return findBoundaryOverlapLen(base, next) > 0
}

func findBoundaryOverlapLen(base, next []ExtractedLineItem) int {
	maxK := len(base)
	if len(next) < maxK {
		maxK = len(next)
	}
	for k := maxK; k >= 1; k-- {
		match := true
		for i := 0; i < k; i++ {
			if !isSameLineItem(base[len(base)-k+i], next[i]) {
				match = false
				break
			}
		}
		if match {
			return k
		}
	}
	return 0
}

func isDuplicatePageItems(base, next []ExtractedLineItem) bool {
	if len(base) == 0 || len(next) == 0 {
		return false
	}
	matched := 0
	used := make([]bool, len(base))
	for _, n := range next {
		for i, b := range base {
			if used[i] {
				continue
			}
			if isSameLineItem(b, n) {
				used[i] = true
				matched++
				break
			}
		}
	}
	return float64(matched)/float64(len(next)) >= 0.80
}

const carryOverTolerance = 50.0

func sumLineSubtotals(items []ExtractedLineItem) float64 {
	var sum float64
	for _, it := range items {
		if v, ok := ParseAmount(it.LineSubtotal); ok && v > 0 {
			sum += v
		}
	}
	return sum
}

// isCarryOverSubtotal detects multi-page invoices where page 1 printed a running
// "Total Hal 1" that Vision placed in grand_total, and page 2 adds the remaining
// items to reach the true final grand_total.
func isCarryOverSubtotal(a, b ExtractedReceipt) bool {
	gtA, okA := ParseAmount(a.GrandTotal)
	gtB, okB := ParseAmount(b.GrandTotal)
	if !okA || !okB || gtA <= 0 || gtB <= 0 || math.Abs(gtA-gtB) <= AmountTolerance {
		return false
	}
	smallerGT, largerGT, largerItems := gtA, gtB, b.Items
	if gtA > gtB {
		smallerGT, largerGT, largerItems = gtB, gtA, a.Items
	}
	added := sumLineSubtotals(largerItems)
	return added > 0 && math.Abs((smallerGT+added)-largerGT) <= carryOverTolerance
}

func shouldMergeDocuments(a, b ExtractedReceipt) bool {
	// Never merge a SURAT_JALAN's zero-priced items into a purchase invoice via normal merge;
	// attachDeliveryNotesToInvoices handles photo attachment without duplicating items.
	if isDeliveryNoteDoc(a) != isDeliveryNoteDoc(b) {
		return false
	}
	invA := normalizedInvoiceKey(a.InvoiceNumber)
	invB := normalizedInvoiceKey(b.InvoiceNumber)
	// Same non-empty invoice number always merges (handles page_order reversal too).
	if invA != "" && invB != "" {
		return invA == invB
	}

	dateA := normalizedDateKey(a.PurchaseDate)
	dateB := normalizedDateKey(b.PurchaseDate)
	if dateA != "" && dateB != "" && dateA != dateB {
		return false
	}

	supA := normalizeSupplierLookupKey(a.SupplierName)
	supB := normalizeSupplierLookupKey(b.SupplierName)
	suppliersCompatible := (supA == "" || supB == "") || suppliersMatchForContinuation(supA, supB)
	if !suppliersCompatible {
		return false
	}

	finishedA := hasFinishedGrandTotal(a)
	finishedB := hasFinishedGrandTotal(b)

	// Both pages have a finished grand_total (> 0) without matching invoice_number:
	// Separate drafts UNLESS one is clearly a carry-over running subtotal of the other.
	if finishedA && finishedB {
		return isCarryOverSubtotal(a, b)
	}

	if supA != "" && supB != "" {
		return true
	}

	// At least one supplier is empty and at least one lacks grand_total:
	// Only merge if explicit continuation, both receipts are still "open" (no grand_total),
	// or items clearly overlap/duplicate (prevents blurry unrelated receipt merging into closed PT receipt).
	if isExplicitContinuation(a) || isExplicitContinuation(b) {
		return true
	}
	if !finishedA && !finishedB {
		return true
	}
	return hasBoundaryOverlap(a.Items, b.Items) ||
		hasBoundaryOverlap(b.Items, a.Items) ||
		isDuplicatePageItems(a.Items, b.Items)
}

func resolveAutoSplitAccountingRoles(docs []ExtractedReceipt) []string {
	roles := make([]string, len(docs))
	hasPurchaseDoc := false
	for i, d := range docs {
		roles[i] = AccountingRolePrimary
		dt := strings.ToUpper(strings.TrimSpace(d.DocType))
		if dt != "PELUNASAN" && dt != "SURAT_JALAN" {
			hasPurchaseDoc = true
		}
	}
	// If batch contains a purchase invoice, mark transfer slips / delivery notes as REFERENCE_ONLY.
	if hasPurchaseDoc {
		for i, d := range docs {
			dt := strings.ToUpper(strings.TrimSpace(d.DocType))
			if dt == "PELUNASAN" || dt == "SURAT_JALAN" {
				roles[i] = AccountingRoleReferenceOnly
			}
		}
	}
	visited := make([]bool, len(docs))
	for i := 0; i < len(docs); i++ {
		if visited[i] || roles[i] == AccountingRoleReferenceOnly {
			continue
		}
		group := []int{i}
		visited[i] = true
		for j := i + 1; j < len(docs); j++ {
			if visited[j] || roles[j] == AccountingRoleReferenceOnly {
				continue
			}
			if areTwinReceipts(docs[i], docs[j]) {
				group = append(group, j)
				visited[j] = true
			}
		}
		if len(group) <= 1 {
			continue
		}
		primaryIdx := group[0]
		for _, idx := range group[1:] {
			if preferPrimaryTwin(docs[idx], docs[primaryIdx]) {
				primaryIdx = idx
			}
		}
		for _, idx := range group {
			if idx == primaryIdx {
				roles[idx] = AccountingRolePrimary
			} else {
				roles[idx] = AccountingRoleReferenceOnly
			}
		}
	}
	return roles
}

func preferPrimaryTwin(cand, cur ExtractedReceipt) bool {
	candPaid := strings.EqualFold(strings.TrimSpace(cand.PaymentStatus), PaymentPaid)
	curPaid := strings.EqualFold(strings.TrimSpace(cur.PaymentStatus), PaymentPaid)
	if candPaid != curPaid {
		return candPaid
	}
	return cand.DocRole == "PRIMARY_INVOICE" && cur.DocRole != "PRIMARY_INVOICE"
}

func isTwoPaidDifferentInvoices(a, b ExtractedReceipt) bool {
	paidA := strings.EqualFold(strings.TrimSpace(a.PaymentStatus), PaymentPaid)
	paidB := strings.EqualFold(strings.TrimSpace(b.PaymentStatus), PaymentPaid)
	invA := normalizedInvoiceKey(a.InvoiceNumber)
	invB := normalizedInvoiceKey(b.InvoiceNumber)
	return paidA && paidB && invA != "" && invB != "" && invA != invB
}

func areTwinReceipts(a, b ExtractedReceipt) bool {
	if isTwoPaidDifferentInvoices(a, b) {
		return false
	}
	dateA := normalizedDateKey(a.PurchaseDate)
	dateB := normalizedDateKey(b.PurchaseDate)
	if dateA == "" || dateA != dateB {
		return false
	}
	gtA, okA := ParseAmount(a.GrandTotal)
	gtB, okB := ParseAmount(b.GrandTotal)
	if !okA || !okB || gtA <= 0 || gtB <= 0 || math.Abs(gtA-gtB) > AmountTolerance {
		return false
	}
	return hasMatchingItems(a.Items, b.Items)
}

func hasAnyPossibleSameDayRepeat(docs []ExtractedReceipt) bool {
	for i := 0; i < len(docs); i++ {
		for j := i + 1; j < len(docs); j++ {
			if !isTwoPaidDifferentInvoices(docs[i], docs[j]) {
				continue
			}
			dateA := normalizedDateKey(docs[i].PurchaseDate)
			dateB := normalizedDateKey(docs[j].PurchaseDate)
			gtA, okA := ParseAmount(docs[i].GrandTotal)
			gtB, okB := ParseAmount(docs[j].GrandTotal)
			if dateA != "" && dateA == dateB && okA && okB && math.Abs(gtA-gtB) <= AmountTolerance && hasMatchingItems(docs[i].Items, docs[j].Items) {
				return true
			}
		}
	}
	return false
}

func hasAnySameItemsDiffTotal(docs []ExtractedReceipt) bool {
	for i := 0; i < len(docs); i++ {
		for j := i + 1; j < len(docs); j++ {
			a, b := docs[i], docs[j]
			dateA := normalizedDateKey(a.PurchaseDate)
			dateB := normalizedDateKey(b.PurchaseDate)
			if dateA == "" || dateA != dateB {
				continue
			}
			gtA, okA := ParseAmount(a.GrandTotal)
			gtB, okB := ParseAmount(b.GrandTotal)
			if !okA || !okB || gtA <= 0 || gtB <= 0 || math.Abs(gtA-gtB) <= AmountTolerance {
				continue
			}
			if itemNameQtyOverlapRatio(a.Items, b.Items) >= 0.80 {
				return true
			}
		}
	}
	return false
}

func itemNameQtyOverlapRatio(a, b []ExtractedLineItem) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	keyOf := func(it ExtractedLineItem) string {
		qty, okQ := ParseAmount(it.Qty)
		if !okQ {
			qty = 0
		}
		return fmt.Sprintf("%s|%.3f", NormalizeAliasKey(it.RawName), qty)
	}
	counts := make(map[string]int, len(a))
	for _, it := range a {
		counts[keyOf(it)]++
	}
	matched := 0
	for _, it := range b {
		k := keyOf(it)
		if counts[k] > 0 {
			counts[k]--
			matched++
		}
	}
	denom := len(a)
	if len(b) > denom {
		denom = len(b)
	}
	return float64(matched) / float64(denom)
}

func hasMatchingItems(a, b []ExtractedLineItem) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	keyOf := func(it ExtractedLineItem) string {
		name := NormalizeAliasKey(it.RawName)
		qty, okQ := ParseAmount(it.Qty)
		sub, okS := ParseAmount(it.LineSubtotal)
		if !okQ {
			qty = 0
		}
		if !okS {
			sub = 0
		}
		return fmt.Sprintf("%s|%.3f|%.0f", name, qty, math.Round(sub))
	}
	counts := make(map[string]int, len(a))
	for _, it := range a {
		counts[keyOf(it)]++
	}
	for _, it := range b {
		k := keyOf(it)
		if counts[k] == 0 {
			return false
		}
		counts[k]--
	}
	return true
}

func mergeIntoDocument(base, next ExtractedReceipt) ExtractedReceipt {
	if base.SupplierName == "" {
		base.SupplierName = next.SupplierName
	}
	if base.InvoiceNumber == "" {
		base.InvoiceNumber = next.InvoiceNumber
	}
	if base.PurchaseDate == "" {
		base.PurchaseDate = next.PurchaseDate
	}
	if base.PaymentStatus == "" || strings.EqualFold(base.PaymentStatus, PaymentUnknown) {
		base.PaymentStatus = next.PaymentStatus
	}
	if base.TaxMode == "" || base.TaxMode == "UNKNOWN" {
		base.TaxMode = next.TaxMode
	}
	if base.PPNRate == nil {
		base.PPNRate = next.PPNRate
	}
	if next.SubtotalDPP != nil {
		base.SubtotalDPP = next.SubtotalDPP
	}
	if next.DiscountTotal != nil {
		base.DiscountTotal = next.DiscountTotal
	}
	if next.PPNAmount != nil {
		base.PPNAmount = next.PPNAmount
	}
	if next.Rounding != nil {
		base.Rounding = next.Rounding
	}
	if gtNext, okNext := ParseAmount(next.GrandTotal); okNext && gtNext > 0 {
		if gtBase, okBase := ParseAmount(base.GrandTotal); !okBase || gtBase <= 0 || gtNext >= gtBase {
			base.GrandTotal = next.GrandTotal
		}
	} else if base.GrandTotal == nil && next.GrandTotal != nil {
		base.GrandTotal = next.GrandTotal
	}
	if next.MultiReceiptDetected {
		base.MultiReceiptDetected = true
	}
	base.PageNumbers = mergePageNumbers(base.PageNumbers, next.PageNumbers)
	base.ExtraCharges = append(base.ExtraCharges, next.ExtraCharges...)
	if len(next.ExtraMetadata) > 0 {
		if base.ExtraMetadata == nil {
			base.ExtraMetadata = make(map[string]any, len(next.ExtraMetadata))
		}
		for k, v := range next.ExtraMetadata {
			base.ExtraMetadata[k] = v
		}
	}
	for _, n := range next.Notes {
		base.Notes = appendUniqueFlag(base.Notes, n)
	}
	// Guard against duplicate photo upload & strip multi-line boundary overlap (long thermal receipts).
	if isDuplicatePageItems(base.Items, next.Items) {
		return base
	}
	startIdx := findBoundaryOverlapLen(base.Items, next.Items)
	base.Items = append(base.Items, next.Items[startIdx:]...)
	return base
}

func isSameLineItem(a, b ExtractedLineItem) bool {
	if NormalizeAliasKey(a.RawName) != NormalizeAliasKey(b.RawName) {
		return false
	}
	aq, okA := ParseAmount(a.Qty)
	bq, okB := ParseAmount(b.Qty)
	as, okAS := ParseAmount(a.LineSubtotal)
	bs, okBS := ParseAmount(b.LineSubtotal)
	return okA && okB && okAS && okBS && math.Abs(aq-bq) < 0.001 && math.Abs(as-bs) <= AmountTolerance
}

func filterSubtotalLines(items []ExtractedLineItem, defaultPage int) []ExtractedLineItem {
	out := make([]ExtractedLineItem, 0, len(items))
	for _, it := range items {
		lower := strings.ToLower(strings.TrimSpace(it.RawName))
		if strings.Contains(lower, "subtotal halaman") ||
			strings.Contains(lower, "jumlah dipindahkan") ||
			strings.Contains(lower, "saldo bawaan") ||
			strings.Contains(lower, "jumlah dibawa") {
			continue
		}
		if it.SourcePage == 0 {
			it.SourcePage = defaultPage
		}
		out = append(out, it)
	}
	return out
}

func scanExtractionRow(row scanner, includeRaw bool) (PurchaseExtractionDTO, error) {
	var (
		id, purchaseID, createdBy pgtype.UUID
		createdAt, updatedAt      pgtype.Timestamptz
		dto                       PurchaseExtractionDTO
		extractedBytes            []byte
		pagesBytes, docsBytes     []byte
		flagsBytes, suggBytes     []byte
		notesBytes                []byte
		ppn, dpp, disc, rnd, gt   *float64
	)
	if err := row.Scan(
		&id, &purchaseID, &dto.Status, &dto.ModelUsed, &dto.PromptVersion, &dto.RawResponse,
		&extractedBytes, &pagesBytes, &docsBytes, &dto.PhotosFingerprint,
		&flagsBytes, &suggBytes, &notesBytes, &dto.TaxMode,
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
	if len(pagesBytes) > 0 {
		dto.PagesJSON = json.RawMessage(pagesBytes)
	}
	if len(docsBytes) > 0 {
		dto.DocumentsJSON = json.RawMessage(docsBytes)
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

// truncateUTF8 truncates s to at most maxBytes without splitting a multi-byte UTF-8 rune.
func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

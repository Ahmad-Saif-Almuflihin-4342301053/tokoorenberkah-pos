package httpx

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/purchases"
	"github.com/go-chi/chi/v5"
)

func registerPurchaseExtractRoutes(pr chi.Router, svc *purchases.Service) {
	pr.Post("/{id}/extract", handleTriggerPurchaseExtraction(svc))
	pr.Get("/{id}/extraction", handleGetLatestPurchaseExtraction(svc))
	pr.Get("/{id}/extractions", handleListPurchaseExtractions(svc))
	pr.Post("/{id}/commit", handleCommitPurchase(svc))
	pr.Post("/{id}/reopen", handleReopenPurchase(svc))
	pr.Post("/{id}/split-documents", handleSplitPurchaseDocuments(svc))
	pr.Get("/{id}/merge-candidates", handleListMergeCandidates(svc))
	pr.Post("/{id}/merge-photo-into", handleMergePurchasePhotoInto(svc))
	pr.Get("/products/{productID}/history", handleListProductPurchaseHistory(svc))
	pr.Patch("/{id}/items/{itemID}/meta", handleUpdatePurchaseItemMeta(svc))
}

func handleListProductPurchaseHistory(svc *purchases.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		productID, err := db.ParseUUID(chi.URLParam(r, "productID"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_id", "ID barang tidak valid.")
			return
		}
		res, err := svc.ListProductPurchaseHistory(r.Context(), p.TenantID, productID)
		if err != nil {
			writePurchaseExtractError(w, "list_product_history_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

func handleUpdatePurchaseItemMeta(svc *purchases.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		purchaseID, err := db.ParseUUID(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_id", "ID pembelian tidak valid.")
			return
		}
		itemID, err := db.ParseUUID(chi.URLParam(r, "itemID"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_id", "ID baris nota tidak valid.")
			return
		}
		var body purchases.UpdatePurchaseItemMetaInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
			return
		}
		res, err := svc.UpdatePurchaseItemMeta(r.Context(), p.TenantID, purchaseID, itemID, body)
		if err != nil {
			writePurchaseExtractError(w, "update_purchase_item_meta_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

func handleListMergeCandidates(svc *purchases.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		purchaseID, err := db.ParseUUID(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_id", "ID pembelian tidak valid.")
			return
		}
		res, err := svc.ListMergeCandidates(r.Context(), p.TenantID, purchaseID, r.URL.Query().Get("q"))
		if err != nil {
			writePurchaseExtractError(w, "list_merge_candidates_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

func handleMergePurchasePhotoInto(svc *purchases.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		purchaseID, err := db.ParseUUID(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_id", "ID pembelian tidak valid.")
			return
		}
		var body purchases.MergePhotoInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
			return
		}
		res, err := svc.MergePurchasePhotosInto(r.Context(), p.TenantID, purchaseID, body)
		if err != nil {
			writePurchaseExtractError(w, "merge_purchase_photo_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

func handleReopenPurchase(svc *purchases.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		purchaseID, err := db.ParseUUID(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_id", "ID pembelian tidak valid.")
			return
		}
		var body purchases.ReopenPurchaseInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
			return
		}
		res, err := svc.ReopenPurchase(r.Context(), p.TenantID, purchaseID, p.UserID, body)
		if err != nil {
			writePurchaseReopenError(w, "reopen_purchase_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

func writePurchaseReopenError(w http.ResponseWriter, fallbackCode string, err error) {
	var usedErr *purchases.BatchAlreadyUsedError
	switch {
	case errors.As(err, &usedErr):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "purchase_batch_already_used",
			"message": usedErr.Error(),
			"details": usedErr.Details,
		})
	case errors.Is(err, purchases.ErrPurchaseBatchAlreadyUsed):
		writeError(w, http.StatusConflict, "purchase_batch_already_used", err.Error())
	case errors.Is(err, purchases.ErrPurchaseNotCompleted):
		writeError(w, http.StatusConflict, "purchase_not_completed", err.Error())
	default:
		writePurchaseError(w, fallbackCode, err)
	}
}

func handleCommitPurchase(svc *purchases.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		purchaseID, err := db.ParseUUID(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_id", "ID pembelian tidak valid.")
			return
		}
		var body purchases.CommitPurchaseInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512*1024)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
			return
		}
		res, err := svc.CommitPurchase(r.Context(), p.TenantID, purchaseID, p.UserID, body)
		if err != nil {
			writePurchaseExtractError(w, "commit_purchase_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

func handleSplitPurchaseDocuments(svc *purchases.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		purchaseID, err := db.ParseUUID(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_id", "ID pembelian tidak valid.")
			return
		}
		res, err := svc.SplitPurchaseDocuments(r.Context(), p.TenantID, purchaseID, p.UserID)
		if err != nil {
			writePurchaseExtractError(w, "split_purchase_documents_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

func handleTriggerPurchaseExtraction(svc *purchases.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		purchaseID, err := db.ParseUUID(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_id", "ID pembelian tidak valid.")
			return
		}
		job, err := svc.TriggerPurchaseExtraction(r.Context(), p.TenantID, purchaseID, p.UserID)
		if err != nil {
			writePurchaseExtractError(w, "trigger_extraction_failed", err)
			return
		}
		writeJSON(w, http.StatusAccepted, job)
	}
}

func handleGetLatestPurchaseExtraction(svc *purchases.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		purchaseID, err := db.ParseUUID(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_id", "ID pembelian tidak valid.")
			return
		}
		rawParam := r.URL.Query().Get("include_raw")
		includeRaw := rawParam == "1" || rawParam == "true"
		job, err := svc.GetLatestPurchaseExtraction(r.Context(), p.TenantID, purchaseID, includeRaw)
		if err != nil {
			writePurchaseExtractError(w, "get_extraction_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, job)
	}
}

func handleListPurchaseExtractions(svc *purchases.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		purchaseID, err := db.ParseUUID(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_id", "ID pembelian tidak valid.")
			return
		}
		items, err := svc.ListPurchaseExtractions(r.Context(), p.TenantID, purchaseID)
		if err != nil {
			writePurchaseExtractError(w, "list_extractions_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"extractions": items})
	}
}

func writePurchaseExtractError(w http.ResponseWriter, fallbackCode string, err error) {
	switch {
	case errors.Is(err, purchases.ErrExtractionDisabled):
		writeError(w, http.StatusServiceUnavailable, "extraction_disabled", err.Error())
	case errors.Is(err, purchases.ErrExtractionNotFound):
		writeError(w, http.StatusNotFound, "extraction_not_found", err.Error())
	case errors.Is(err, purchases.ErrExtractionInProgress):
		writeError(w, http.StatusConflict, "extraction_in_progress", err.Error())
	case errors.Is(err, purchases.ErrNoPurchasePhotos):
		writeError(w, http.StatusBadRequest, "no_purchase_photos", err.Error())
	case errors.Is(err, purchases.ErrExtractionRateLimited):
		writeError(w, http.StatusTooManyRequests, "extraction_rate_limited", err.Error())
	case errors.Is(err, purchases.ErrUnknownUnitConversion):
		writeError(w, http.StatusBadRequest, "unknown_unit_conversion", err.Error())
	case errors.Is(err, purchases.ErrPurchaseAlreadyCommitted):
		writeError(w, http.StatusConflict, "purchase_already_committed", err.Error())
	case errors.Is(err, purchases.ErrUnitHasCustomerPrices):
		writeError(w, http.StatusConflict, "unit_has_customer_prices", err.Error())
	case errors.Is(err, purchases.ErrInvalidAccountingRole):
		writeError(w, http.StatusBadRequest, "invalid_accounting_role", err.Error())
	default:
		writePurchaseError(w, fallbackCode, err)
	}
}

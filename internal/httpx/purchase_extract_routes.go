package httpx

import (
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
		job, err := svc.GetLatestPurchaseExtraction(r.Context(), p.TenantID, purchaseID)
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
	default:
		writePurchaseError(w, fallbackCode, err)
	}
}

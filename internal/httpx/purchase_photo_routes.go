package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/purchases"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/storage"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func registerPurchasePhotoRoutes(pr chi.Router, svc *purchases.Service) {
	pr.Post("/{id}/photos", handleAddPurchasePhoto(svc))
	pr.Patch("/{id}/photos/{photoId}", handleUpdatePurchasePhoto(svc))
	pr.Delete("/{id}/photos/{photoId}", handleDeletePurchasePhoto(svc))
	pr.Post("/{id}/photos/{photoId}/split", handleSplitPurchasePhoto(svc))
}

func parsePurchaseAndPhotoIDs(w http.ResponseWriter, r *http.Request) (pgtype.UUID, pgtype.UUID, bool) {
	purchaseID, err := db.ParseUUID(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_id", "ID pembelian tidak valid.")
		return pgtype.UUID{}, pgtype.UUID{}, false
	}
	photoID, err := db.ParseUUID(chi.URLParam(r, "photoId"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_photo_id", "ID foto nota tidak valid.")
		return pgtype.UUID{}, pgtype.UUID{}, false
	}
	return purchaseID, photoID, true
}

func writePurchasePhotoError(w http.ResponseWriter, code string, err error) {
	if errors.Is(err, purchases.ErrPhotoNotFound) {
		writeError(w, http.StatusNotFound, code, err.Error())
		return
	}
	writePurchaseError(w, code, err)
}

func handleAddPurchasePhoto(svc *purchases.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		purchaseID, err := db.ParseUUID(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_id", "ID pembelian tidak valid.")
			return
		}
		if err := r.ParseMultipartForm(storage.MaxMediaBytes + 4096); err != nil {
			writeError(w, http.StatusBadRequest, "bad_multipart", "Format upload foto nota tidak valid.")
			return
		}
		file, hdr, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "missing_file", "Field file wajib diisi.")
			return
		}
		defer file.Close()

		data, err := io.ReadAll(io.LimitReader(file, storage.MaxMediaBytes+1))
		if err != nil {
			writeError(w, http.StatusBadRequest, "read_failed", "Gagal membaca file foto nota.")
			return
		}

		rotDeg := 0
		if rawRot := strings.TrimSpace(r.FormValue("rotation_deg")); rawRot != "" {
			parsedRot, err := strconv.Atoi(rawRot)
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid_rotation", "rotation_deg harus berupa angka 0, 90, 180, atau 270.")
				return
			}
			rotDeg = parsedRot
		}

		photo, err := svc.AddPurchasePhoto(
			r.Context(), p.TenantID, purchaseID, p.UserID,
			hdr.Filename, hdr.Header.Get("Content-Type"), data,
			purchases.AddPurchasePhotoInput{
				DocType:       r.FormValue("doc_type"),
				DocTypeCustom: r.FormValue("doc_type_custom"),
				Note:          r.FormValue("note"),
				RotationDeg:   rotDeg,
			},
		)
		if err != nil {
			writePurchasePhotoError(w, "add_purchase_photo_failed", err)
			return
		}
		writeJSON(w, http.StatusCreated, photo)
	}
}

func handleUpdatePurchasePhoto(svc *purchases.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		purchaseID, photoID, ok := parsePurchaseAndPhotoIDs(w, r)
		if !ok {
			return
		}
		var body purchases.UpdatePurchasePhotoInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&body); err != nil {
			writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
			return
		}
		updated, err := svc.UpdatePurchasePhoto(r.Context(), p.TenantID, purchaseID, photoID, body)
		if err != nil {
			writePurchasePhotoError(w, "update_purchase_photo_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, updated)
	}
}

func handleDeletePurchasePhoto(svc *purchases.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		purchaseID, photoID, ok := parsePurchaseAndPhotoIDs(w, r)
		if !ok {
			return
		}
		if err := svc.DeletePurchasePhoto(r.Context(), p.TenantID, purchaseID, photoID); err != nil {
			writePurchasePhotoError(w, "delete_purchase_photo_failed", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func handleSplitPurchasePhoto(svc *purchases.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		purchaseID, photoID, ok := parsePurchaseAndPhotoIDs(w, r)
		if !ok {
			return
		}
		res, err := svc.SplitPurchasePhoto(r.Context(), p.TenantID, purchaseID, photoID, p.UserID)
		if err != nil {
			writePurchasePhotoError(w, "split_purchase_photo_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

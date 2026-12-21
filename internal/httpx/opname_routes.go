package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/opname"
	"github.com/go-chi/chi/v5"
)

type opnameErrorMapping struct {
	err    error
	status int
	code   string
}

var opnameErrorMappings = []opnameErrorMapping{
	{opname.ErrAreaNotFound, http.StatusNotFound, "area_not_found"},
	{opname.ErrLocationNotFound, http.StatusNotFound, "location_not_found"},
	{opname.ErrProductNotFound, http.StatusNotFound, "product_not_found"},
	{opname.ErrBatchNotFound, http.StatusNotFound, "batch_not_found"},
	{opname.ErrSessionNotFound, http.StatusNotFound, "opname_session_not_found"},
	{opname.ErrItemNotFound, http.StatusNotFound, "opname_item_not_found"},
	{opname.ErrDuplicateArea, http.StatusConflict, "duplicate_area"},
	{opname.ErrDuplicateLocation, http.StatusConflict, "duplicate_location"},
	{opname.ErrActiveSession, http.StatusConflict, "active_session_exists"},
	{opname.ErrInvalidState, http.StatusConflict, "invalid_state"},
	{opname.ErrNegativeStock, http.StatusConflict, "negative_stock"},
	{opname.ErrIncompleteCount, http.StatusBadRequest, "incomplete_count"},
	{opname.ErrForbidden, http.StatusForbidden, "forbidden"},
	{opname.ErrInvalidInput, http.StatusBadRequest, "invalid_input"},
}

func writeOpnameError(w http.ResponseWriter, fallbackCode string, err error) {
	for _, m := range opnameErrorMappings {
		if errors.Is(err, m.err) {
			writeError(w, m.status, m.code, err.Error())
			return
		}
	}
	writeError(w, http.StatusInternalServerError, fallbackCode, err.Error())
}

func registerOpnameRoutes(authed chi.Router, svc *opname.Service) {
	authed.Route("/locations", func(lr chi.Router) {
		lr.Get("/", handleListLocations(svc))
		lr.With(RequireRole("OWNER", "MANAGER")).Post("/areas", handleCreateArea(svc))
		lr.With(RequireRole("OWNER", "MANAGER")).Post("/", handleCreateLocation(svc))
		lr.With(RequireRole("OWNER", "MANAGER")).Patch("/{id}", handleUpdateLocation(svc))
		lr.With(RequireRole("OWNER", "MANAGER")).Post("/move-item", handleMoveItemLocation(svc))
	})
	authed.Route("/opname", func(orr chi.Router) {
		orr.Route("/sessions", func(sr chi.Router) {
			sr.Get("/", handleListOpnameSessions(svc))
			sr.Post("/", handleCreateOpnameSession(svc))
			sr.Get("/{id}", handleGetOpnameSession(svc))
			sr.Put("/{id}/counts", handleSaveOpnameCounts(svc))
			sr.Post("/{id}/submit", handleSubmitOpnameSession(svc))
			sr.With(RequireRole("OWNER", "MANAGER")).Post("/{id}/recount", handleRecountOpnameSession(svc))
			sr.With(RequireRole("OWNER", "MANAGER")).Post("/{id}/approve", handleApproveOpnameSession(svc))
		})
	})
}

func decodeOpnameBody(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes)).Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
		return false
	}
	return true
}

func parseSessionIDParam(w http.ResponseWriter, r *http.Request) (id string, ok bool) {
	if _, err := db.ParseUUID(chi.URLParam(r, "id")); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_id", "ID sesi opname tidak valid.")
		return "", false
	}
	return chi.URLParam(r, "id"), true
}

func handleListLocations(svc *opname.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		areas, err := svc.ListLocations(r.Context(), p.TenantID)
		if err != nil {
			writeOpnameError(w, "locations_list_error", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"areas": areas})
	}
}

func handleCreateArea(svc *opname.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		var body opname.CreateAreaInput
		if !decodeOpnameBody(w, r, &body, 16*1024) {
			return
		}
		area, err := svc.CreateArea(r.Context(), p.TenantID, body)
		if err != nil {
			writeOpnameError(w, "create_area_failed", err)
			return
		}
		writeJSON(w, http.StatusCreated, area)
	}
}

func handleCreateLocation(svc *opname.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		var body opname.CreateLocationInput
		if !decodeOpnameBody(w, r, &body, 16*1024) {
			return
		}
		loc, err := svc.CreateLocation(r.Context(), p.TenantID, body)
		if err != nil {
			writeOpnameError(w, "create_location_failed", err)
			return
		}
		writeJSON(w, http.StatusCreated, loc)
	}
}

func handleUpdateLocation(svc *opname.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		locationID, err := db.ParseUUID(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_id", "ID lokasi tidak valid.")
			return
		}
		var body opname.UpdateLocationInput
		if !decodeOpnameBody(w, r, &body, 16*1024) {
			return
		}
		loc, err := svc.UpdateLocation(r.Context(), p.TenantID, locationID, body)
		if err != nil {
			writeOpnameError(w, "update_location_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, loc)
	}
}

func handleMoveItemLocation(svc *opname.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		var body opname.MoveItemInput
		if !decodeOpnameBody(w, r, &body, 16*1024) {
			return
		}
		res, err := svc.MoveItemLocation(r.Context(), p.TenantID, body)
		if err != nil {
			writeOpnameError(w, "move_item_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

func parseLimitQuery(r *http.Request) int32 {
	raw := strings.TrimSpace(r.URL.Query().Get("limit"))
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0
	}
	return int32(n)
}

func handleListOpnameSessions(svc *opname.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		items, err := svc.ListSessions(r.Context(), p.TenantID, p.UserID, p.Role, opname.ListSessionsFilter{
			Status:     r.URL.Query().Get("status"),
			LocationID: r.URL.Query().Get("location_id"),
			Limit:      parseLimitQuery(r),
		})
		if err != nil {
			writeOpnameError(w, "opname_sessions_list_error", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"sessions": items})
	}
}

func handleCreateOpnameSession(svc *opname.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		var body opname.CreateSessionInput
		if !decodeOpnameBody(w, r, &body, 16*1024) {
			return
		}
		detail, err := svc.CreateSession(r.Context(), p.TenantID, p.UserID, p.Role, body)
		if err != nil {
			writeOpnameError(w, "create_opname_session_failed", err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"session": detail})
	}
}

func handleGetOpnameSession(svc *opname.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		raw, ok := parseSessionIDParam(w, r)
		if !ok {
			return
		}
		sessionID, _ := db.ParseUUID(raw)
		detail, err := svc.GetSession(r.Context(), p.TenantID, p.UserID, p.Role, sessionID)
		if err != nil {
			writeOpnameError(w, "get_opname_session_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"session": detail})
	}
}

func handleSaveOpnameCounts(svc *opname.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		raw, ok := parseSessionIDParam(w, r)
		if !ok {
			return
		}
		sessionID, _ := db.ParseUUID(raw)
		var body opname.SaveCountsInput
		if !decodeOpnameBody(w, r, &body, 256*1024) {
			return
		}
		detail, err := svc.SaveCounts(r.Context(), p.TenantID, p.UserID, p.Role, sessionID, body)
		if err != nil {
			writeOpnameError(w, "save_opname_counts_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"session": detail})
	}
}

func handleSubmitOpnameSession(svc *opname.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		raw, ok := parseSessionIDParam(w, r)
		if !ok {
			return
		}
		sessionID, _ := db.ParseUUID(raw)
		detail, err := svc.SubmitSession(r.Context(), p.TenantID, p.UserID, p.Role, sessionID)
		if err != nil {
			writeOpnameError(w, "submit_opname_session_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"session": detail})
	}
}

func handleRecountOpnameSession(svc *opname.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		raw, ok := parseSessionIDParam(w, r)
		if !ok {
			return
		}
		sessionID, _ := db.ParseUUID(raw)
		var body opname.RecountInput
		if !decodeOpnameBody(w, r, &body, 64*1024) {
			return
		}
		detail, err := svc.RecountSession(r.Context(), p.TenantID, p.UserID, p.Role, sessionID, body)
		if err != nil {
			writeOpnameError(w, "recount_opname_session_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"session": detail})
	}
}

func handleApproveOpnameSession(svc *opname.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := PrincipalFromContext(r.Context())
		raw, ok := parseSessionIDParam(w, r)
		if !ok {
			return
		}
		sessionID, _ := db.ParseUUID(raw)
		var body opname.ApproveInput
		if r.Body != nil {
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
				writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
				return
			}
		}
		res, err := svc.ApproveSession(r.Context(), p.TenantID, p.UserID, p.Role, sessionID, body)
		if err != nil {
			writeOpnameError(w, "approve_opname_session_failed", err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	}
}

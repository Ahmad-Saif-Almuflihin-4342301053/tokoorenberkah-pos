package httpx

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/storage"
)

func registerMediaRoute(r chi.Router, deps RouterDeps) {
	if deps.MediaPresigner == nil {
		r.Handle("/media/*", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			deps.MediaServer.ServeHTTP(w, r)
		}))
		return
	}

	r.Group(func(mr chi.Router) {
		mr.Use(TenantAuthMiddleware(deps.Auth))
		mr.HandleFunc("/media/*", func(w http.ResponseWriter, r *http.Request) {
			servePresignedMedia(w, r, deps.MediaPresigner, deps.MediaPresignTTL)
		})
	})
}

func servePresignedMedia(w http.ResponseWriter, r *http.Request, presigner storage.Presigner, ttl time.Duration) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p, ok := PrincipalFromContext(r.Context())
	if !ok || !p.TenantID.Valid {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	rawKey := strings.TrimPrefix(r.URL.Path, "/media/")
	key, valid := storage.CleanObjectKey(rawKey)
	if !valid {
		http.Error(w, "invalid media key", http.StatusBadRequest)
		return
	}

	tid := p.TenantID.String()
	if !strings.HasPrefix(key, tid+"/") && !strings.HasPrefix(key, "tenants/"+tid+"/") {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	signedURL, err := presigner.PresignGet(r.Context(), key, ttl)
	if err != nil || strings.TrimSpace(signedURL) == "" {
		http.Error(w, "failed to presign media", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Cache-Control", mediaCacheControl(ttl))
	w.Header().Set("Vary", "Cookie")
	http.Redirect(w, r, signedURL, http.StatusFound)
}

func mediaCacheControl(ttl time.Duration) string {
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	if ttl <= 60*time.Second {
		return "private, no-store"
	}
	maxAge := int(ttl.Seconds()) / 2
	if maxAge > 300 {
		maxAge = 300
	}
	return fmt.Sprintf("private, max-age=%d", maxAge)
}

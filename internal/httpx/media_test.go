package httpx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
)

type fakeAuth struct {
	principal auth.Principal
	err       error
}

func (f fakeAuth) Authenticate(_ context.Context, _ string) (auth.Principal, error) {
	return f.principal, f.err
}

type fakePresigner struct {
	url string
	err error
}

func (f fakePresigner) PresignGet(_ context.Context, key string, _ time.Duration) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return f.url + "/" + key, nil
}

func TestMediaPresignedRoute(t *testing.T) {
	tid := uuid.New()
	authSvc := fakeAuth{principal: auth.Principal{
		TenantID: pgtype.UUID{Bytes: tid, Valid: true},
	}}
	r := chi.NewRouter()
	r.Group(func(mr chi.Router) {
		mr.Use(TenantAuthMiddleware(authSvc))
		mr.HandleFunc("/media/*", func(w http.ResponseWriter, r *http.Request) {
			servePresignedMedia(w, r, fakePresigner{url: "https://s3.example.com"}, 15*time.Minute)
		})
	})

	req := func(method, path string, withCookie bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if withCookie {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "tok"})
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	if got := req(http.MethodGet, "/media/tenants/"+tid.String()+"/a.webp", false).Code; got != http.StatusUnauthorized {
		t.Errorf("unauth status = %d, want 401", got)
	}
	if got := req(http.MethodPost, "/media/tenants/"+tid.String()+"/a.webp", true).Code; got != http.StatusMethodNotAllowed {
		t.Errorf("POST status = %d, want 405", got)
	}
	if got := req(http.MethodHead, "/media/tenants/"+tid.String()+"/a.webp", true).Code; got != http.StatusMethodNotAllowed {
		t.Errorf("HEAD status = %d, want 405", got)
	}
	if got := req(http.MethodGet, "/media/../secret.txt", true).Code; got != http.StatusBadRequest {
		t.Errorf("traversal .. status = %d, want 400", got)
	}
	if got := req(http.MethodGet, "/media/tenants\\a.webp", true).Code; got != http.StatusBadRequest {
		t.Errorf("traversal backslash status = %d, want 400", got)
	}
	otherTID := uuid.New().String()
	if got := req(http.MethodGet, "/media/tenants/"+otherTID+"/a.webp", true).Code; got != http.StatusForbidden {
		t.Errorf("cross-tenant status = %d, want 403", got)
	}

	for _, p := range []string{
		"/media/tenants/" + tid.String() + "/a.webp",
		"/media/" + tid.String() + "/receipts/b.png",
	} {
		rec := req(http.MethodGet, p, true)
		if rec.Code != http.StatusFound {
			t.Errorf("%s status = %d, want 302", p, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "private, max-age=300" {
			t.Errorf("%s Cache-Control = %q, want private, max-age=300", p, cc)
		}
		if vary := rec.Header().Get("Vary"); vary != "Cookie" {
			t.Errorf("%s Vary = %q, want Cookie", p, vary)
		}
	}
}

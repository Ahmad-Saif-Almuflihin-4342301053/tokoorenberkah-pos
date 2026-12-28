package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/catalog"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/config"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/customers"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/opname"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/orders"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/purchases"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/reports"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/shifts"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/storage"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgtype"
)

const oauthStateCookieName = "serambi_oauth_state"

// DBPinger checks database connectivity for /healthz.
type DBPinger interface {
	Ping(ctx context.Context) error
}

// RouterDeps bundles services and static/media handlers for HTTP routing.
type RouterDeps struct {
	Pinger      DBPinger
	Auth        *auth.Service
	Catalog     *catalog.Service
	Customers   *customers.Service
	Orders      *orders.Service
	Opname      *opname.Service
	Purchases   *purchases.Service
	Shifts      *shifts.Service
	Reports     *reports.Service
	MediaStore      storage.Store
	MediaServer     http.Handler
	MediaPresigner  storage.Presigner
	MediaPresignTTL time.Duration
	StaticFS    fs.FS
	Google      *auth.GoogleOAuthClient
}

// NewRouter builds the HTTP router (kept compatible with existing unit tests).
func NewRouter(cfg config.Config, pinger DBPinger, authSvc *auth.Service, staticFS fs.FS, googleClient ...*auth.GoogleOAuthClient) http.Handler {
	var gc *auth.GoogleOAuthClient
	if len(googleClient) > 0 {
		gc = googleClient[0]
	}
	return NewRouterWithDeps(cfg, RouterDeps{
		Pinger:   pinger,
		Auth:     authSvc,
		StaticFS: staticFS,
		Google:   gc,
	})
}

// NewRouterWithDeps builds the main HTTP router with auth, catalog, customers, media, and embedded UI.
func NewRouterWithDeps(cfg config.Config, deps RouterDeps) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Compress(5))
	r.Use(CSRFOriginMiddleware(cfg.AllowedOrigins))

	loginLimiter := NewLoginRateLimiter(12, 5*time.Minute)

	oauthClient := deps.Google
	if oauthClient == nil {
		oauthClient = auth.NewGoogleOAuthClient(cfg.GoogleClientID, cfg.GoogleClientSecret, cfg.GoogleRedirectURL)
	}

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if deps.Pinger != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if err := deps.Pinger.Ping(ctx); err != nil {
				writeError(w, http.StatusServiceUnavailable, "db_unavailable", "Database tidak terjangkau.")
				return
			}
		}
		writeJSON(w, http.StatusOK, map[string]string{
			"status":  "ok",
			"service": "serambi-pos",
		})
	})

	if deps.MediaPresigner != nil || deps.MediaServer != nil {
		registerMediaRoute(r, deps)
	}

	r.Route("/api/v1", func(api chi.Router) {
		api.Get("/auth/providers", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]any{
				"saas_mode":      cfg.SaasMode,
				"google_enabled": oauthClient.Enabled(),
				"features":       cfg.FeatureGates,
			})
		})

		api.Get("/auth/google/start", func(w http.ResponseWriter, r *http.Request) {
			if !oauthClient.Enabled() {
				writeError(w, http.StatusNotImplemented, "google_not_configured", "Google OAuth belum dikonfigurasi di server.")
				return
			}
			state, _, err := auth.GenerateSessionToken()
			if err != nil {
				writeError(w, http.StatusInternalServerError, "oauth_state_error", "Gagal memulai login Google.")
				return
			}
			http.SetCookie(w, &http.Cookie{
				Name:     oauthStateCookieName,
				Value:    state,
				Path:     "/",
				MaxAge:   600,
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
				Secure:   cfg.IsProduction() || r.TLS != nil,
			})
			http.Redirect(w, r, oauthClient.BuildAuthURL(state), http.StatusFound)
		})

		api.Get("/auth/google/callback", func(w http.ResponseWriter, r *http.Request) {
			if !oauthClient.Enabled() {
				writeError(w, http.StatusNotImplemented, "google_not_configured", "Google OAuth belum dikonfigurasi.")
				return
			}
			stateCookie, err := r.Cookie(oauthStateCookieName)
			queryState := strings.TrimSpace(r.URL.Query().Get("state"))
			if err != nil || stateCookie.Value == "" || stateCookie.Value != queryState {
				writeError(w, http.StatusForbidden, "invalid_oauth_state", "State OAuth tidak valid atau kedaluwarsa.")
				return
			}
			http.SetCookie(w, &http.Cookie{
				Name:     oauthStateCookieName,
				Value:    "",
				Path:     "/",
				MaxAge:   -1,
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
				Secure:   cfg.IsProduction() || r.TLS != nil,
			})

			profile, err := oauthClient.ExchangeAndFetchProfile(r.Context(), r.URL.Query().Get("code"))
			if err != nil {
				writeError(w, http.StatusUnauthorized, "google_exchange_failed", err.Error())
				return
			}

			res, err := deps.Auth.LoginOrRegisterWithGoogle(r.Context(), profile, cfg.SaasMode, r.UserAgent(), ExtractClientIP(r))
			if err != nil {
				switch {
				case errors.Is(err, auth.ErrRegistrationClosed):
					writeError(w, http.StatusForbidden, "registration_disabled", err.Error())
				case errors.Is(err, auth.ErrUserInactive):
					writeError(w, http.StatusUnauthorized, "user_inactive", err.Error())
				default:
					writeError(w, http.StatusInternalServerError, "google_login_failed", "Gagal memproses akun Google.")
				}
				return
			}
			auth.SetSessionCookie(w, res.RawToken, res.ExpiresAt, cfg.IsProduction() || r.TLS != nil)
			http.Redirect(w, r, "/?mode=api", http.StatusFound)
		})

		api.Get("/auth/staff-roster", func(w http.ResponseWriter, r *http.Request) {
			slug := strings.TrimSpace(r.URL.Query().Get("tenant_slug"))
			storeName, roster, err := deps.Auth.ListPublicStaffRoster(r.Context(), slug)
			if err != nil {
				if errors.Is(err, auth.ErrStaffNotFound) {
					writeError(w, http.StatusNotFound, "tenant_not_found", "Kode toko tidak ditemukan.")
					return
				}
				writeError(w, http.StatusBadRequest, "roster_error", err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"store_name": storeName,
				"staff":      roster,
			})
		})

		api.Post("/auth/register", func(w http.ResponseWriter, r *http.Request) {
			if !cfg.SaasMode {
				writeError(w, http.StatusForbidden, "registration_disabled", "Registrasi mandiri hanya aktif pada SAAS_MODE=true.")
				return
			}
			var body auth.RegisterInput
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
				writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
				return
			}
			body.UserAgent = r.UserAgent()
			body.IPAddress = ExtractClientIP(r)

			res, err := deps.Auth.RegisterTenantOwner(r.Context(), body)
			if err != nil {
				switch {
				case errors.Is(err, auth.ErrEmailTaken):
					writeError(w, http.StatusConflict, "email_taken", err.Error())
				default:
					writeError(w, http.StatusBadRequest, "register_failed", err.Error())
				}
				return
			}
			auth.SetSessionCookie(w, res.RawToken, res.ExpiresAt, cfg.IsProduction() || r.TLS != nil)
			writeJSON(w, http.StatusCreated, res)
		})

		api.Post("/auth/login", func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Email    string `json:"email"`
				Password string `json:"password"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
				writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
				return
			}
			clientIP := ExtractClientIP(r)
			rateKey := clientIP + "|" + strings.ToLower(strings.TrimSpace(body.Email))
			if !loginLimiter.Allow(rateKey, time.Now()) {
				writeError(w, http.StatusTooManyRequests, "rate_limited", "Terlalu banyak percobaan login. Tunggu beberapa menit.")
				return
			}

			res, err := deps.Auth.Login(r.Context(), body.Email, body.Password, r.UserAgent(), clientIP)
			if err != nil {
				switch {
				case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrUserInactive):
					writeError(w, http.StatusUnauthorized, "invalid_credentials", err.Error())
				default:
					writeError(w, http.StatusInternalServerError, "login_failed", "Gagal memproses login.")
				}
				return
			}
			auth.SetSessionCookie(w, res.RawToken, res.ExpiresAt, cfg.IsProduction() || r.TLS != nil)
			writeJSON(w, http.StatusOK, res)
		})

		api.Post("/auth/login-pin", func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				TenantSlug string `json:"tenant_slug"`
				Username   string `json:"username"`
				PIN        string `json:"pin"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&body); err != nil {
				writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
				return
			}
			clientIP := ExtractClientIP(r)
			rateKey := clientIP + "|pin|" + strings.ToLower(strings.TrimSpace(body.TenantSlug+":"+body.Username))
			if !loginLimiter.Allow(rateKey, time.Now()) {
				writeError(w, http.StatusTooManyRequests, "rate_limited", "Terlalu banyak percobaan PIN. Tunggu beberapa menit.")
				return
			}

			res, err := deps.Auth.LoginStaffPIN(r.Context(), body.TenantSlug, body.Username, body.PIN, r.UserAgent(), clientIP)
			if err != nil {
				switch {
				case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrUserInactive):
					writeError(w, http.StatusUnauthorized, "invalid_pin", err.Error())
				default:
					writeError(w, http.StatusInternalServerError, "login_pin_failed", "Gagal memproses login PIN.")
				}
				return
			}
			auth.SetSessionCookie(w, res.RawToken, res.ExpiresAt, cfg.IsProduction() || r.TLS != nil)
			writeJSON(w, http.StatusOK, res)
		})

		api.Post("/auth/logout", func(w http.ResponseWriter, r *http.Request) {
			if c, err := r.Cookie(auth.SessionCookieName); err == nil && c.Value != "" && deps.Auth != nil {
				_ = deps.Auth.Logout(r.Context(), c.Value)
			}
			auth.ClearSessionCookie(w, cfg.IsProduction() || r.TLS != nil)
			writeJSON(w, http.StatusOK, map[string]string{"status": "logged_out"})
		})

		api.Group(func(authed chi.Router) {
			authed.Use(TenantAuthMiddleware(deps.Auth))

			authed.Get("/auth/me", func(w http.ResponseWriter, r *http.Request) {
				p, _ := PrincipalFromContext(r.Context())
				writeJSON(w, http.StatusOK, map[string]any{"user": p})
			})

			authed.Route("/settings", func(sr chi.Router) {
				sr.With(StaffAccessMiddleware(deps.Auth, cfg.FeatureGates)).Get("/", func(w http.ResponseWriter, r *http.Request) {
					p, _ := PrincipalFromContext(r.Context())
					settings, err := deps.Auth.GetTenantSettings(r.Context(), p.TenantID)
					if err != nil {
						writeError(w, http.StatusInternalServerError, "settings_error", "Gagal membaca pengaturan toko.")
						return
					}
					writeJSON(w, http.StatusOK, settings)
				})

				sr.With(RequireRole("OWNER", "MANAGER")).Patch("/", func(w http.ResponseWriter, r *http.Request) {
					p, _ := PrincipalFromContext(r.Context())
					var body auth.UpdateSettingsInput
					if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&body); err != nil {
						writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
						return
					}
					updated, err := deps.Auth.UpdateTenantSettings(r.Context(), p.TenantID, body)
					if err != nil {
						if errors.Is(err, auth.ErrInvalidSettings) {
							writeError(w, http.StatusBadRequest, "invalid_settings", err.Error())
							return
						}
						writeError(w, http.StatusInternalServerError, "update_settings_failed", "Gagal memperbarui pengaturan toko.")
						return
					}
					writeJSON(w, http.StatusOK, updated)
				})
			})

			// Media upload (local storage or R2 adapter)
			if deps.MediaStore != nil {
				authed.Post("/media/upload", func(w http.ResponseWriter, r *http.Request) {
					p, _ := PrincipalFromContext(r.Context())
					if err := r.ParseMultipartForm(storage.MaxMediaBytes + 4096); err != nil {
						writeError(w, http.StatusBadRequest, "bad_multipart", "Format upload gambar tidak valid.")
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
						writeError(w, http.StatusBadRequest, "read_failed", "Gagal membaca file.")
						return
					}
					key, err := deps.MediaStore.Put(r.Context(), p.TenantID.String(), hdr.Filename, hdr.Header.Get("Content-Type"), data)
					if err != nil {
						writeError(w, http.StatusBadRequest, "upload_rejected", err.Error())
						return
					}
					writeJSON(w, http.StatusCreated, map[string]string{
						"key": key,
						"url": deps.MediaStore.PublicURL(key),
					})
				})
			}

			// Staff management (Owner/Manager only)
			authed.With(RequireRole("OWNER", "MANAGER")).Route("/staff", func(sr chi.Router) {
				sr.Get("/", func(w http.ResponseWriter, r *http.Request) {
					p, _ := PrincipalFromContext(r.Context())
					items, err := deps.Auth.ListTenantStaff(r.Context(), p.TenantID)
					if err != nil {
						writeError(w, http.StatusInternalServerError, "staff_list_error", "Gagal memuat daftar kasir.")
						return
					}
					writeJSON(w, http.StatusOK, map[string]any{"staff": items})
				})

				sr.Post("/", func(w http.ResponseWriter, r *http.Request) {
					p, _ := PrincipalFromContext(r.Context())
					var body auth.CreateStaffInput
					if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&body); err != nil {
						writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
						return
					}
					created, err := deps.Auth.CreateStaff(r.Context(), p.TenantID, body)
					if err != nil {
						if errors.Is(err, auth.ErrUsernameTaken) {
							writeError(w, http.StatusConflict, "username_taken", err.Error())
							return
						}
						writeError(w, http.StatusBadRequest, "create_staff_failed", err.Error())
						return
					}
					writeJSON(w, http.StatusCreated, created)
				})

				sr.Patch("/{id}", func(w http.ResponseWriter, r *http.Request) {
					p, _ := PrincipalFromContext(r.Context())
					var staffID pgtype.UUID
					if err := staffID.Scan(chi.URLParam(r, "id")); err != nil {
						writeError(w, http.StatusBadRequest, "invalid_id", "ID kasir tidak valid.")
						return
					}
					var body auth.UpdateStaffInput
					if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&body); err != nil {
						writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
						return
					}
					updated, err := deps.Auth.UpdateStaff(r.Context(), p.TenantID, staffID, body)
					if err != nil {
						if errors.Is(err, auth.ErrStaffNotFound) {
							writeError(w, http.StatusNotFound, "staff_not_found", err.Error())
							return
						}
						writeError(w, http.StatusBadRequest, "update_staff_failed", err.Error())
						return
					}
					writeJSON(w, http.StatusOK, updated)
				})
			})

			// Catalog routes
			if deps.Catalog != nil {
				authed.Route("/products", func(pr chi.Router) {
					pr.With(StaffAccessMiddleware(deps.Auth, cfg.FeatureGates)).Get("/", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						etag, err := deps.Catalog.ProductsETag(r.Context(), p.TenantID, p.Role)
						if err != nil {
							writeError(w, http.StatusInternalServerError, "catalog_list_error", "Gagal memuat katalog barang.")
							return
						}
						if etagMatches(r.Header.Get("If-None-Match"), etag) {
							w.Header().Set("ETag", etag)
							w.WriteHeader(http.StatusNotModified)
							return
						}
						items, _, err := deps.Catalog.ListProducts(r.Context(), p.TenantID, p.Role)
						if err != nil {
							writeError(w, http.StatusInternalServerError, "catalog_list_error", "Gagal memuat katalog barang.")
							return
						}
						w.Header().Set("ETag", etag)
						writeJSON(w, http.StatusOK, map[string]any{"products": items})
					})

					pr.With(RequireRole("OWNER", "MANAGER")).Post("/", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						var body catalog.SaveProductInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						created, err := deps.Catalog.CreateProduct(r.Context(), p.TenantID, p.UserID, body)
						if err != nil {
							if errors.Is(err, catalog.ErrDuplicateSKU) {
								writeError(w, http.StatusConflict, "duplicate_sku", err.Error())
								return
							}
							writeError(w, http.StatusBadRequest, "create_product_failed", err.Error())
							return
						}
						writeJSON(w, http.StatusCreated, created)
					})

					pr.With(RequireRole("OWNER", "MANAGER")).Patch("/{id}", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						prodID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID barang tidak valid.")
							return
						}
						var body catalog.SaveProductInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						updated, err := deps.Catalog.UpdateProduct(r.Context(), p.TenantID, p.UserID, prodID, p.Role, body)
						if err != nil {
							writeCatalogError(w, "update_product_failed", err)
							return
						}
						writeJSON(w, http.StatusOK, updated)
					})

					pr.With(RequireRole("OWNER", "MANAGER")).Post("/{id}/stock-in", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						prodID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID barang tidak valid.")
							return
						}
						var body catalog.StockInInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						updated, err := deps.Catalog.StockIn(r.Context(), p.TenantID, p.UserID, prodID, body)
						if err != nil {
							if errors.Is(err, catalog.ErrProductNotFound) {
								writeError(w, http.StatusNotFound, "product_not_found", err.Error())
								return
							}
							writeError(w, http.StatusBadRequest, "stock_in_failed", err.Error())
							return
						}
						writeJSON(w, http.StatusOK, updated)
					})

					pr.With(RequireRole("OWNER", "MANAGER")).Post("/{id}/write-off", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						prodID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID barang tidak valid.")
							return
						}
						var body catalog.WriteOffInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						res, err := deps.Catalog.WriteOff(r.Context(), p.TenantID, p.UserID, prodID, body)
						if err != nil {
							if errors.Is(err, catalog.ErrProductNotFound) || errors.Is(err, catalog.ErrBatchNotFound) {
								writeError(w, http.StatusNotFound, "not_found", err.Error())
								return
							}
							writeError(w, http.StatusBadRequest, "write_off_failed", err.Error())
							return
						}
						writeJSON(w, http.StatusOK, res)
					})

					pr.With(RequireRole("OWNER", "MANAGER")).Post("/{id}/quick-edit", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						prodID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID barang tidak valid.")
							return
						}
						var body catalog.QuickEditInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						source := strings.TrimSpace(r.URL.Query().Get("source"))
						updated, err := deps.Catalog.QuickEditProduct(r.Context(), p.TenantID, p.UserID, prodID, body, source)
						if err != nil {
							writeCatalogError(w, "quick_edit_failed", err)
							return
						}
						writeJSON(w, http.StatusOK, updated)
					})

					pr.With(RequireRole("OWNER", "MANAGER")).Get("/{id}/field-changes", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						prodID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID barang tidak valid.")
							return
						}
						changes, err := deps.Catalog.ListProductFieldChanges(r.Context(), p.TenantID, prodID)
						if err != nil {
							writeError(w, http.StatusInternalServerError, "field_changes_error", "Gagal memuat riwayat perubahan barang.")
							return
						}
						writeJSON(w, http.StatusOK, map[string]any{"changes": changes})
					})
				})
			}

			// Customer routes
			if deps.Customers != nil {
				authed.Route("/customers", func(cr chi.Router) {
					cr.With(StaffAccessMiddleware(deps.Auth, cfg.FeatureGates)).Get("/", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						list, err := deps.Customers.ListCustomers(r.Context(), p.TenantID)
						if err != nil {
							writeError(w, http.StatusInternalServerError, "customers_list_error", "Gagal memuat daftar pelanggan.")
							return
						}
						writeJSON(w, http.StatusOK, map[string]any{"customers": list})
					})

					cr.With(StaffAccessMiddleware(deps.Auth, cfg.FeatureGates)).Post("/", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						var body customers.CreateCustomerInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						created, err := deps.Customers.CreateCustomer(r.Context(), p.TenantID, body)
						if err != nil {
							writeError(w, http.StatusBadRequest, "create_customer_failed", err.Error())
							return
						}
						writeJSON(w, http.StatusCreated, created)
					})

					cr.With(RequireRole("OWNER", "MANAGER")).Patch("/{id}", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						custID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID pelanggan tidak valid.")
							return
						}
						var body customers.UpdateCustomerInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						updated, err := deps.Customers.UpdateCustomer(r.Context(), p.TenantID, custID, body)
						if err != nil {
							if errors.Is(err, customers.ErrCustomerNotFound) {
								writeError(w, http.StatusNotFound, "customer_not_found", err.Error())
								return
							}
							writeError(w, http.StatusBadRequest, "update_customer_failed", err.Error())
							return
						}
						writeJSON(w, http.StatusOK, updated)
					})
				})
			}

			if deps.Orders != nil {
				authed.Route("/orders", func(or chi.Router) {
					or.With(StaffAccessMiddleware(deps.Auth, cfg.FeatureGates)).Get("/", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
						limit := orders.DefaultOrdersLimit
						if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
							if parsed, err := strconv.Atoi(rawLimit); err == nil {
								limit = int(orders.NormalizeOrdersLimit(parsed))
							}
						}
						etag, err := deps.Orders.OrdersETag(r.Context(), p.TenantID, p.Role, statusFilter, limit)
						if err != nil {
							writeError(w, http.StatusInternalServerError, "orders_list_error", "Gagal memuat daftar transaksi.")
							return
						}
						if etagMatches(r.Header.Get("If-None-Match"), etag) {
							w.Header().Set("ETag", etag)
							w.WriteHeader(http.StatusNotModified)
							return
						}
						list, _, err := deps.Orders.ListOrders(r.Context(), p.TenantID, p.Role, statusFilter, limit)
						if err != nil {
							writeError(w, http.StatusInternalServerError, "orders_list_error", "Gagal memuat daftar transaksi.")
							return
						}
						w.Header().Set("ETag", etag)
						writeJSON(w, http.StatusOK, map[string]any{"orders": list})
					})

					or.With(StaffAccessMiddleware(deps.Auth, cfg.FeatureGates)).Post("/", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
						var body orders.CreateOrderInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						res, err := deps.Orders.CreateOrder(r.Context(), p, idemKey, body)
						if err != nil {
							writeOrderError(w, "create_order_failed", err)
							return
						}
						statusCode := http.StatusCreated
						if res.Replayed {
							statusCode = http.StatusOK
						}
						writeJSON(w, statusCode, res)
					})

					or.With(StaffAccessMiddleware(deps.Auth, cfg.FeatureGates)).Patch("/{id}/confirm", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						orderID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID transaksi tidak valid.")
							return
						}
						var body orders.CreateOrderInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						updated, err := deps.Orders.ConfirmPendingOrder(r.Context(), p, orderID, body)
						if err != nil {
							writeOrderError(w, "confirm_order_failed", err)
							return
						}
						writeJSON(w, http.StatusOK, map[string]any{"order": updated})
					})

					or.With(RequireRole("OWNER", "MANAGER")).Post("/{id}/approve", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						orderID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID transaksi tidak valid.")
							return
						}
						approved, err := deps.Orders.ApproveOrder(r.Context(), p, orderID)
						if err != nil {
							writeOrderError(w, "approve_order_failed", err)
							return
						}
						writeJSON(w, http.StatusOK, map[string]any{"order": approved})
					})

					or.With(StaffAccessMiddleware(deps.Auth, cfg.FeatureGates)).Get("/{id}/qris", func(w http.ResponseWriter, r *http.Request) {
						if !cfg.FeatureGates.QRISDynamic {
							writeError(w, http.StatusForbidden, "feature_disabled", "QRIS dinamis belum diaktifkan di server ini.")
							return
						}
						p, _ := PrincipalFromContext(r.Context())
						orderID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID transaksi tidak valid.")
							return
						}
						res, err := deps.Orders.GetOrderQRIS(r.Context(), p.TenantID, orderID)
						if err != nil {
							writeOrderError(w, "qris_error", err)
							return
						}
						writeJSON(w, http.StatusOK, res)
					})

					or.With(StaffAccessMiddleware(deps.Auth, cfg.FeatureGates)).Post("/{id}/installments", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						orderID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID transaksi tidak valid.")
							return
						}
						var body orders.AddInstallmentInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						updated, err := deps.Orders.AddInstallment(r.Context(), p, orderID, body)
						if err != nil {
							writeOrderError(w, "installment_failed", err)
							return
						}
						writeJSON(w, http.StatusOK, map[string]any{"order": updated})
					})

					or.With(RequireRole("OWNER", "MANAGER")).Post("/{id}/void", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						orderID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID transaksi tidak valid.")
							return
						}
						var body orders.VoidOrderInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						voided, err := deps.Orders.VoidOrder(r.Context(), p, orderID, body.Reason)
						if err != nil {
							writeOrderError(w, "void_order_failed", err)
							return
						}
						writeJSON(w, http.StatusOK, map[string]any{"order": voided})
					})
				})
			}

			if deps.Shifts != nil {
				authed.Route("/shifts", func(sr chi.Router) {
					sr.With(StaffAccessMiddleware(deps.Auth, cfg.FeatureGates)).Get("/", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						res, err := deps.Shifts.ListShifts(r.Context(), p.TenantID, p.Role)
						if err != nil {
							writeError(w, http.StatusInternalServerError, "shifts_list_error", "Gagal memuat data laci kas.")
							return
						}
						writeJSON(w, http.StatusOK, res)
					})

					sr.With(StaffAccessMiddleware(deps.Auth, cfg.FeatureGates)).Post("/open", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						var body shifts.OpenShiftInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						created, err := deps.Shifts.OpenShift(r.Context(), p, body)
						if err != nil {
							writeShiftError(w, "open_shift_failed", err)
							return
						}
						writeJSON(w, http.StatusCreated, map[string]any{"shift": created})
					})

					sr.With(StaffAccessMiddleware(deps.Auth, cfg.FeatureGates)).Post("/{id}/cash-movements", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						shiftID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID shift tidak valid.")
							return
						}
						var body shifts.RecordCashMovementInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						updated, err := deps.Shifts.RecordCashMovement(r.Context(), p, shiftID, body)
						if err != nil {
							writeShiftError(w, "cash_movement_failed", err)
							return
						}
						writeJSON(w, http.StatusCreated, map[string]any{"shift": updated})
					})

					sr.With(StaffAccessMiddleware(deps.Auth, cfg.FeatureGates)).Post("/{id}/close", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						shiftID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID shift tidak valid.")
							return
						}
						var body shifts.CloseShiftInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						closed, err := deps.Shifts.CloseShift(r.Context(), p, shiftID, body)
						if err != nil {
							writeShiftError(w, "close_shift_failed", err)
							return
						}
						writeJSON(w, http.StatusOK, map[string]any{"shift": closed})
					})

					sr.With(RequireRole("OWNER")).Patch("/{id}/opening-cash", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						shiftID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID shift tidak valid.")
							return
						}
						var body shifts.UpdateOpeningCashInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						updated, err := deps.Shifts.UpdateOpeningCash(r.Context(), p, shiftID, body)
						if err != nil {
							writeShiftError(w, "update_opening_cash_failed", err)
							return
						}
						writeJSON(w, http.StatusOK, map[string]any{"shift": updated})
					})

					sr.With(RequireRole("OWNER")).Delete("/{id}", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						shiftID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID shift tidak valid.")
							return
						}
						if err := deps.Shifts.DeleteShift(r.Context(), p, shiftID); err != nil {
							writeShiftError(w, "delete_shift_failed", err)
							return
						}
						w.WriteHeader(http.StatusNoContent)
					})
				})
			}

			if deps.Purchases != nil {
				authed.With(RequireRole("OWNER", "MANAGER")).Route("/suppliers", func(sr chi.Router) {
					sr.Get("/", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						items, err := deps.Purchases.ListSuppliers(r.Context(), p.TenantID)
						if err != nil {
							writeError(w, http.StatusInternalServerError, "suppliers_list_error", "Gagal memuat daftar supplier.")
							return
						}
						writeJSON(w, http.StatusOK, map[string]any{"suppliers": items})
					})

					sr.Post("/", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						var body purchases.CreateSupplierInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						created, err := deps.Purchases.CreateSupplier(r.Context(), p.TenantID, body)
						if err != nil {
							writePurchaseError(w, "create_supplier_failed", err)
							return
						}
						writeJSON(w, http.StatusCreated, created)
					})

					sr.Patch("/{id}", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						supplierID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID supplier tidak valid.")
							return
						}
						var body purchases.UpdateSupplierInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						updated, err := deps.Purchases.UpdateSupplier(r.Context(), p.TenantID, supplierID, body)
						if err != nil {
							writePurchaseError(w, "update_supplier_failed", err)
							return
						}
						writeJSON(w, http.StatusOK, updated)
					})
				})

				authed.With(RequireRole("OWNER", "MANAGER")).Route("/purchases", func(pr chi.Router) {
					pr.Get("/", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						var supplierID pgtype.UUID
						if rawSup := strings.TrimSpace(r.URL.Query().Get("supplier_id")); rawSup != "" {
							parsed, err := db.ParseUUID(rawSup)
							if err != nil {
								writeError(w, http.StatusBadRequest, "invalid_supplier_id", "Parameter supplier_id tidak valid.")
								return
							}
							supplierID = parsed
						}
						items, err := deps.Purchases.ListPurchases(r.Context(), p.TenantID, purchases.ListPurchasesFilter{
							Status:          r.URL.Query().Get("status"),
							SupplierID:      supplierID,
							Q:               r.URL.Query().Get("q"),
							ExpenseCategory: r.URL.Query().Get("expense_category"),
							DocType:         r.URL.Query().Get("doc_type"),
							PaymentStatus:   r.URL.Query().Get("payment_status"),
							DateFrom:        r.URL.Query().Get("date_from"),
							DateTo:          r.URL.Query().Get("date_to"),
							Limit:           purchases.ParseLimitParam(r.URL.Query().Get("limit")),
						})
						if err != nil {
							writePurchaseError(w, "purchases_list_error", err)
							return
						}
						writeJSON(w, http.StatusOK, map[string]any{"purchases": items})
					})

					pr.Get("/{id}", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						purchaseID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID pembelian tidak valid.")
							return
						}
						item, err := deps.Purchases.GetPurchase(r.Context(), p.TenantID, purchaseID)
						if err != nil {
							writePurchaseError(w, "get_purchase_failed", err)
							return
						}
						writeJSON(w, http.StatusOK, item)
					})

					pr.Post("/", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						var body purchases.CreatePurchaseInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						created, err := deps.Purchases.CreatePurchase(r.Context(), p.TenantID, p.UserID, body)
						if err != nil {
							writePurchaseError(w, "create_purchase_failed", err)
							return
						}
						writeJSON(w, http.StatusCreated, created)
					})

					pr.Patch("/{id}", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						purchaseID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID pembelian tidak valid.")
							return
						}
						var body purchases.UpdatePurchaseInput
						if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&body); err != nil {
							writeError(w, http.StatusBadRequest, "bad_json", "Format JSON tidak valid.")
							return
						}
						updated, err := deps.Purchases.UpdatePurchase(r.Context(), p.TenantID, purchaseID, body)
						if err != nil {
							writePurchaseError(w, "update_purchase_failed", err)
							return
						}
						writeJSON(w, http.StatusOK, updated)
					})

					pr.Delete("/{id}", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						purchaseID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID pembelian tidak valid.")
							return
						}
						if err := deps.Purchases.DeleteDraftPurchase(r.Context(), p.TenantID, purchaseID); err != nil {
							writePurchaseError(w, "delete_purchase_failed", err)
							return
						}
						w.WriteHeader(http.StatusNoContent)
					})

					pr.Post("/{id}/receipt", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						purchaseID, err := db.ParseUUID(chi.URLParam(r, "id"))
						if err != nil {
							writeError(w, http.StatusBadRequest, "invalid_id", "ID pembelian tidak valid.")
							return
						}
						if err := r.ParseMultipartForm(storage.MaxMediaBytes + 4096); err != nil {
							writeError(w, http.StatusBadRequest, "bad_multipart", "Format upload bukti nota tidak valid.")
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
							writeError(w, http.StatusBadRequest, "read_failed", "Gagal membaca file bukti nota.")
							return
						}
						updated, key, err := deps.Purchases.UploadReceiptPhoto(r.Context(), p.TenantID, purchaseID, hdr.Filename, hdr.Header.Get("Content-Type"), data)
						if err != nil {
							writePurchaseError(w, "upload_receipt_failed", err)
							return
						}
						writeJSON(w, http.StatusOK, map[string]any{
							"key":      key,
							"url":      updated.ReceiptPhotoURL,
							"purchase": updated,
						})
					})

					registerPurchasePhotoRoutes(pr, deps.Purchases)
					registerPurchaseExtractRoutes(pr, deps.Purchases)
				})
			}

			if deps.Opname != nil {
				registerOpnameRoutes(authed, deps.Opname)
			}

			if deps.Reports != nil {
				authed.With(RequireRole("OWNER", "MANAGER")).Route("/reports", func(rr chi.Router) {
					rr.Get("/summary", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						period := r.URL.Query().Get("period")
						fromStr := r.URL.Query().Get("from")
						toStr := r.URL.Query().Get("to")
						summary, err := deps.Reports.GetSummary(r.Context(), p.TenantID, period, fromStr, toStr)
						if err != nil {
							if errors.Is(err, reports.ErrInvalidPeriod) {
								writeError(w, http.StatusBadRequest, "invalid_period", err.Error())
								return
							}
							writeError(w, http.StatusInternalServerError, "report_summary_error", "Gagal menghitung ringkasan laporan.")
							return
						}
						writeJSON(w, http.StatusOK, summary)
					})

					rr.Get("/export", func(w http.ResponseWriter, r *http.Request) {
						p, _ := PrincipalFromContext(r.Context())
						exportType := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("type")))
						period := r.URL.Query().Get("period")
						fromStr := r.URL.Query().Get("from")
						toStr := r.URL.Query().Get("to")

						var (
							csvBytes []byte
							filename string
							err      error
						)
						switch exportType {
						case "", "sales":
							csvBytes, filename, err = deps.Reports.ExportSalesCSV(r.Context(), p.TenantID, period, fromStr, toStr)
						case "shifts":
							csvBytes, filename, err = deps.Reports.ExportShiftsCSV(r.Context(), p.TenantID, period, fromStr, toStr)
						default:
							writeError(w, http.StatusBadRequest, "invalid_export_type", "Parameter type harus sales atau shifts.")
							return
						}
						if err != nil {
							if errors.Is(err, reports.ErrInvalidPeriod) {
								writeError(w, http.StatusBadRequest, "invalid_period", err.Error())
								return
							}
							writeError(w, http.StatusInternalServerError, "report_export_error", "Gagal mengekspor laporan CSV.")
							return
						}
						w.Header().Set("Content-Type", "text/csv; charset=utf-8")
						w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
						w.WriteHeader(http.StatusOK)
						_, _ = w.Write(csvBytes)
					})
				})
			}
		})
	})

	if deps.StaticFS != nil {
		fileServer := http.FileServerFS(deps.StaticFS)
		r.Handle("/*", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/":
				w.Header().Set("Cache-Control", "no-store, max-age=0")
				http.ServeFileFS(w, r, deps.StaticFS, "prototype.html")
			case r.URL.Path == "/prototype.html" || r.URL.Path == "/index.html":
				target := "/"
				if r.URL.RawQuery != "" {
					target += "?" + r.URL.RawQuery
				}
				http.Redirect(w, r, target, http.StatusFound)
			case strings.HasSuffix(r.URL.Path, ".html"):
				w.Header().Set("Cache-Control", "no-store, max-age=0")
				fileServer.ServeHTTP(w, r)
			case strings.HasPrefix(r.URL.Path, "/static/js/vendor/"):
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				serveStaticAsset(w, r, deps.StaticFS, fileServer)
			case strings.HasPrefix(r.URL.Path, "/static/"):
				w.Header().Set("Cache-Control", "public, max-age=600, stale-while-revalidate=86400")
				serveStaticAsset(w, r, deps.StaticFS, fileServer)
			default:
				fileServer.ServeHTTP(w, r)
			}
		}))
	}

	return r
}

func writeOrderError(w http.ResponseWriter, fallbackCode string, err error) {
	switch {
	case errors.Is(err, orders.ErrOrderNotFound):
		writeError(w, http.StatusNotFound, "order_not_found", err.Error())
	case errors.Is(err, orders.ErrForbiddenStaffOverride), errors.Is(err, orders.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, orders.ErrIdempotencyRequired):
		writeError(w, http.StatusBadRequest, "idempotency_required", err.Error())
	case errors.Is(err, orders.ErrInsufficientStock):
		writeError(w, http.StatusConflict, "insufficient_stock", err.Error())
	case errors.Is(err, orders.ErrInvalidOrderState):
		writeError(w, http.StatusConflict, "invalid_order_state", err.Error())
	case errors.Is(err, orders.ErrShiftNotOpen):
		writeError(w, http.StatusConflict, "shift_not_open", err.Error())
	case errors.Is(err, orders.ErrProductNotAudited):
		writeError(w, http.StatusConflict, "product_not_audited", err.Error())
	case errors.Is(err, orders.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	case errors.Is(err, orders.ErrQrisNotConfigured):
		writeError(w, http.StatusUnprocessableEntity, "qris_not_configured", err.Error())
	default:
		writeError(w, http.StatusBadRequest, fallbackCode, err.Error())
	}
}

func writePurchaseError(w http.ResponseWriter, fallbackCode string, err error) {
	switch {
	case errors.Is(err, purchases.ErrSupplierNotFound):
		writeError(w, http.StatusNotFound, "supplier_not_found", err.Error())
	case errors.Is(err, purchases.ErrPurchaseNotFound):
		writeError(w, http.StatusNotFound, "purchase_not_found", err.Error())
	case errors.Is(err, purchases.ErrProductNotFound):
		writeError(w, http.StatusNotFound, "product_not_found", err.Error())
	case errors.Is(err, purchases.ErrInvalidStatus):
		writeError(w, http.StatusBadRequest, "invalid_status", err.Error())
	case errors.Is(err, purchases.ErrInvalidPaymentStatus):
		writeError(w, http.StatusBadRequest, "invalid_payment_status", err.Error())
	case errors.Is(err, purchases.ErrStorageUnavailable):
		writeError(w, http.StatusServiceUnavailable, "storage_unavailable", err.Error())
	case errors.Is(err, purchases.ErrPurchaseAlreadyCommitted):
		writeError(w, http.StatusConflict, "purchase_already_committed", err.Error())
	case errors.Is(err, purchases.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, fallbackCode, err.Error())
	}
}

func writeShiftError(w http.ResponseWriter, fallbackCode string, err error) {
	switch {
	case errors.Is(err, shifts.ErrShiftNotFound):
		writeError(w, http.StatusNotFound, "shift_not_found", err.Error())
	case errors.Is(err, shifts.ErrShiftAlreadyOpen):
		writeError(w, http.StatusConflict, "shift_already_open", err.Error())
	case errors.Is(err, shifts.ErrShiftClosed):
		writeError(w, http.StatusConflict, "shift_closed", err.Error())
	case errors.Is(err, shifts.ErrShiftNotEmpty):
		writeError(w, http.StatusConflict, "shift_not_empty", err.Error())
	case errors.Is(err, shifts.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, shifts.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "invalid_input", err.Error())
	default:
		writeError(w, http.StatusBadRequest, fallbackCode, err.Error())
	}
}

// serveStaticAsset serves an embedded static file with a strong ETag so browsers and
// Cloudflare can revalidate cheaply and receive 304 while the asset is unchanged.
// Anything it cannot resolve is handed to the file server unchanged.
func serveStaticAsset(w http.ResponseWriter, r *http.Request, fsys fs.FS, fallback http.Handler) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		fallback.ServeHTTP(w, r)
		return
	}
	f, err := fsys.Open(name)
	if err != nil {
		fallback.ServeHTTP(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		fallback.ServeHTTP(w, r)
		return
	}
	etag := staticETag(info)
	w.Header().Set("ETag", etag)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	fallback.ServeHTTP(w, r)
}

// staticETag builds a stable validator from the asset size and modification time.
func staticETag(info fs.FileInfo) string {
	return fmt.Sprintf(`"%d-%d"`, info.ModTime().UnixNano(), info.Size())
}

// etagMatches performs weak ETag comparison (RFC 9110) so Cloudflare-weakened W/"..." headers still hit 304.
func etagMatches(ifNoneMatch, etag string) bool {
	target := strings.TrimPrefix(strings.TrimSpace(etag), "W/")
	if target == "" {
		return false
	}
	for _, part := range strings.Split(ifNoneMatch, ",") {
		cand := strings.TrimPrefix(strings.TrimSpace(part), "W/")
		if cand == "*" || (cand != "" && cand == target) {
			return true
		}
	}
	return false
}

func writeCatalogError(w http.ResponseWriter, defaultCode string, err error) {
	switch {
	case errors.Is(err, catalog.ErrProductNotFound):
		writeError(w, http.StatusNotFound, "product_not_found", err.Error())
	case errors.Is(err, catalog.ErrDuplicateSKU):
		writeError(w, http.StatusConflict, "duplicate_sku", err.Error())
	case errors.Is(err, catalog.ErrUnitHasCustomerPrices):
		writeError(w, http.StatusConflict, "unit_has_customer_prices", err.Error())
	case errors.Is(err, catalog.ErrProductInActiveOpname):
		writeError(w, http.StatusConflict, "product_in_active_opname", err.Error())
	default:
		writeError(w, http.StatusBadRequest, defaultCode, err.Error())
	}
}

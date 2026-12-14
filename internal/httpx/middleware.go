package httpx

import (
	"context"
	"encoding/json"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/config"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db/sqlc"
	"github.com/jackc/pgx/v5/pgtype"
)

type ctxKey int

const principalKey ctxKey = 1

// SessionAuthenticator authenticates an opaque session token into a Principal.
type SessionAuthenticator interface {
	Authenticate(ctx context.Context, rawToken string) (auth.Principal, error)
}

// SettingsFetcher retrieves tenant app_settings strictly scoped by tenantID.
type SettingsFetcher interface {
	GetTenantSettings(ctx context.Context, tenantID pgtype.UUID) (sqlc.AppSetting, error)
}

// PrincipalFromContext retrieves the authenticated Principal injected by TenantAuthMiddleware.
func PrincipalFromContext(ctx context.Context) (auth.Principal, bool) {
	p, ok := ctx.Value(principalKey).(auth.Principal)
	return p, ok
}

// WithPrincipal attaches a Principal to ctx (also convenient in unit tests).
func WithPrincipal(ctx context.Context, p auth.Principal) context.Context {
	return context.WithValue(ctx, principalKey, p)
}

// TenantAuthMiddleware requires a valid session cookie and binds tenant_id/user_id/role to request context.
func TenantAuthMiddleware(authenticator SessionAuthenticator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cookie, err := r.Cookie(auth.SessionCookieName)
			if err != nil || cookie.Value == "" {
				writeError(w, http.StatusUnauthorized, "unauthorized", "Silakan login terlebih dahulu.")
				return
			}
			principal, err := authenticator.Authenticate(r.Context(), cookie.Value)
			if err != nil {
				writeError(w, http.StatusUnauthorized, "session_invalid", "Sesi tidak valid atau sudah berakhir.")
				return
			}
			next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), principal)))
		})
	}
}

// RequireRole rejects requests whose Principal.Role is not in allowedRoles.
func RequireRole(allowedRoles ...string) func(http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(allowedRoles))
	for _, role := range allowedRoles {
		allowed[strings.ToUpper(strings.TrimSpace(role))] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := PrincipalFromContext(r.Context())
			if !ok {
				writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi diperlukan.")
				return
			}
			if _, ok := allowed[strings.ToUpper(p.Role)]; !ok {
				writeError(w, http.StatusForbidden, "forbidden", "Role Anda tidak memiliki izin untuk aksi ini.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// CSRFOriginMiddleware validates the Origin header on mutating browser requests.
func CSRFOriginMiddleware(allowedOrigins []string) func(http.Handler) http.Handler {
	allowSet := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		allowSet[strings.TrimRight(strings.ToLower(o), "/")] = struct{}{}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
				origin := strings.TrimSpace(r.Header.Get("Origin"))
				if origin == "" {
					next.ServeHTTP(w, r)
					return
				}
				u, err := url.Parse(origin)
				if err != nil || u.Host == "" {
					writeError(w, http.StatusForbidden, "csrf_invalid_origin", "Header Origin tidak valid.")
					return
				}
				cleanOrigin := strings.ToLower(u.Scheme + "://" + u.Host)
				if _, ok := allowSet[cleanOrigin]; ok || strings.EqualFold(u.Host, r.Host) {
					next.ServeHTTP(w, r)
					return
				}
				writeError(w, http.StatusForbidden, "csrf_origin_mismatch", "Permintaan lintas-origin ditolak.")
				return
			default:
				next.ServeHTTP(w, r)
			}
		})
	}
}

// StaffAccessMiddleware enforces store Wi-Fi IP and/or GPS radius rules for STAFF. OWNER and MANAGER always bypass.
// When the Geofencing feature gate is off (default), the middleware is a no-op (fail-open).
func StaffAccessMiddleware(settingsFetcher SettingsFetcher, gates ...config.FeatureGates) func(http.Handler) http.Handler {
	enabled := len(gates) > 0 && gates[0].Geofencing
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !enabled {
				next.ServeHTTP(w, r)
				return
			}
			p, ok := PrincipalFromContext(r.Context())
			if !ok {
				writeError(w, http.StatusUnauthorized, "unauthorized", "Autentikasi diperlukan.")
				return
			}
			role := strings.ToUpper(p.Role)
			if role == "OWNER" || role == "MANAGER" {
				next.ServeHTTP(w, r)
				return
			}

			settings, err := settingsFetcher.GetTenantSettings(r.Context(), p.TenantID)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "settings_error", "Gagal memuat kebijakan akses toko.")
				return
			}

			switch settings.StaffAccessPolicy {
			case "", "OFF":
				next.ServeHTTP(w, r)
				return
			case "WIFI_ONLY":
				if !clientMatchesWifi(r, settings.AllowedWifiIp) {
					writeError(w, http.StatusForbidden, "staff_wifi_denied", "Akses kasir hanya diizinkan dari jaringan Wi-Fi toko.")
					return
				}
			case "GPS_RADIUS":
				if !clientWithinRadius(r, settings.StoreLat, settings.StoreLng, float64(settings.StoreGpsRadiusMeters)) {
					writeError(w, http.StatusForbidden, "staff_gps_denied", "Lokasi di luar radius toko yang diizinkan.")
					return
				}
			case "WIFI_OR_GPS":
				if !clientMatchesWifi(r, settings.AllowedWifiIp) && !clientWithinRadius(r, settings.StoreLat, settings.StoreLng, float64(settings.StoreGpsRadiusMeters)) {
					writeError(w, http.StatusForbidden, "staff_location_denied", "Hubungkan ke Wi-Fi toko atau aktifkan GPS di area toko.")
					return
				}
			}

			next.ServeHTTP(w, r)
		})
	}
}

// ExtractClientIP resolves the rightmost trusted IP from X-Forwarded-For (Heroku router standard), falling back to RemoteAddr.
func ExtractClientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			candidate := strings.TrimSpace(parts[i])
			if ip := net.ParseIP(candidate); ip != nil {
				return ip.String()
			}
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func clientMatchesWifi(r *http.Request, allowed string) bool {
	if strings.TrimSpace(allowed) == "" {
		return false
	}
	clientIP := net.ParseIP(ExtractClientIP(r))
	if clientIP == nil {
		return false
	}
	for _, entry := range strings.Split(allowed, ",") {
		e := strings.TrimSpace(entry)
		if e == "" {
			continue
		}
		if strings.Contains(e, "/") {
			if _, cidr, err := net.ParseCIDR(e); err == nil && cidr.Contains(clientIP) {
				return true
			}
		} else if ip := net.ParseIP(e); ip != nil && ip.Equal(clientIP) {
			return true
		}
	}
	return false
}

func clientWithinRadius(r *http.Request, storeLat, storeLng, maxMeters float64) bool {
	if maxMeters <= 0 {
		return false
	}
	lat, err1 := strconv.ParseFloat(strings.TrimSpace(r.Header.Get("X-Client-Lat")), 64)
	lng, err2 := strconv.ParseFloat(strings.TrimSpace(r.Header.Get("X-Client-Lng")), 64)
	if err1 != nil || err2 != nil {
		return false
	}
	return haversineMeters(storeLat, storeLng, lat, lng) <= maxMeters
}

func haversineMeters(lat1, lng1, lat2, lng2 float64) float64 {
	const earthRadius = 6371000.0
	rad := math.Pi / 180.0
	dLat := (lat2 - lat1) * rad
	dLng := (lng2 - lng1) * rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLng/2)*math.Sin(dLng/2)
	return earthRadius * 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}

// LoginRateLimiter limits failed or repeated login bursts per IP + email.
type LoginRateLimiter struct {
	mu      sync.Mutex
	entries map[string][]time.Time
	limit   int
	window  time.Duration
}

// NewLoginRateLimiter creates a thread-safe in-memory rate limiter.
func NewLoginRateLimiter(limit int, window time.Duration) *LoginRateLimiter {
	return &LoginRateLimiter{
		entries: make(map[string][]time.Time),
		limit:   limit,
		window:  window,
	}
}

// Allow records an attempt and returns false if the bucket exceeded limit within window.
func (l *LoginRateLimiter) Allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	cutoff := now.Add(-l.window)
	if len(l.entries) > 2048 {
		for k, times := range l.entries {
			if len(times) == 0 || times[len(times)-1].Before(cutoff) {
				delete(l.entries, k)
			}
		}
	}

	prev := l.entries[key]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= l.limit {
		l.entries[key] = kept
		return false
	}
	l.entries[key] = append(kept, now)
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{
		"error":   code,
		"message": message,
	})
}

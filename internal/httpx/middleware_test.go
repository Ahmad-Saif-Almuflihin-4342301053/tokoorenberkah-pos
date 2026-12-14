package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/config"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db/sqlc"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/httpx"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/web"
	"github.com/jackc/pgx/v5/pgtype"
)

type stubSettingsFetcher struct {
	settings sqlc.AppSetting
}

func (s stubSettingsFetcher) GetTenantSettings(_ context.Context, _ pgtype.UUID) (sqlc.AppSetting, error) {
	return s.settings, nil
}

func TestRbacNoHppLeak(t *testing.T) {
	sample := httpx.ProductManagementDTO{
		ProductPublicDTO: httpx.ProductPublicDTO{
			ID:       "prod-1",
			SKU:      "CUP-120ML",
			Name:     "Cup Puding 120ml Kotak",
			Rack:     "RAK A1",
			BaseUnit: "PCS",
			Stock:    2400,
			IsActive: true,
		},
		CostPrice:   260,
		TotalHPP:    624000,
		GrossProfit: 180000,
	}

	staffBytes, err := json.Marshal(httpx.SerializeProductForRole("STAFF", sample))
	if err != nil {
		t.Fatalf("marshal STAFF DTO: %v", err)
	}
	var staffMap map[string]any
	if err := json.Unmarshal(staffBytes, &staffMap); err != nil {
		t.Fatalf("unmarshal STAFF DTO: %v", err)
	}
	for _, forbidden := range []string{"cost_price", "total_hpp", "gross_profit"} {
		if _, exists := staffMap[forbidden]; exists {
			t.Fatalf("STAFF DTO leaked forbidden field %q: %s", forbidden, string(staffBytes))
		}
	}

	ownerBytes, err := json.Marshal(httpx.SerializeProductForRole("OWNER", sample))
	if err != nil {
		t.Fatalf("marshal OWNER DTO: %v", err)
	}
	var ownerMap map[string]any
	if err := json.Unmarshal(ownerBytes, &ownerMap); err != nil {
		t.Fatalf("unmarshal OWNER DTO: %v", err)
	}
	for _, required := range []string{"cost_price", "total_hpp", "gross_profit"} {
		if _, exists := ownerMap[required]; !exists {
			t.Fatalf("OWNER DTO missing field %q", required)
		}
	}
}

func TestStaffAccessMiddlewareCloud(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// 1. WIFI_ONLY uses rightmost trusted X-Forwarded-For IP (anti-spoof)
	wifiMW := httpx.StaffAccessMiddleware(stubSettingsFetcher{
		settings: sqlc.AppSetting{
			StaffAccessPolicy: "WIFI_ONLY",
			AllowedWifiIp:     "203.0.113.10",
		},
	}, config.FeatureGates{Geofencing: true})(okHandler)

	// Spoofed left-hand IP must still be rejected when rightmost IP != AllowedWifiIp
	reqSpoof := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	reqSpoof.Header.Set("X-Forwarded-For", "203.0.113.10, 198.51.100.99")
	reqSpoof = reqSpoof.WithContext(httpx.WithPrincipal(reqSpoof.Context(), auth.Principal{Role: "STAFF"}))
	recSpoof := httptest.NewRecorder()
	wifiMW.ServeHTTP(recSpoof, reqSpoof)
	if recSpoof.Code != http.StatusForbidden {
		t.Fatalf("expected spoofed left XFF IP to fail with 403, got %d", recSpoof.Code)
	}

	// Valid rightmost trusted IP succeeds
	reqWifiOK := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	reqWifiOK.Header.Set("X-Forwarded-For", "10.0.0.2, 203.0.113.10")
	reqWifiOK = reqWifiOK.WithContext(httpx.WithPrincipal(reqWifiOK.Context(), auth.Principal{Role: "STAFF"}))
	recWifiOK := httptest.NewRecorder()
	wifiMW.ServeHTTP(recWifiOK, reqWifiOK)
	if recWifiOK.Code != http.StatusOK {
		t.Fatalf("expected trusted Wi-Fi IP to succeed with 200, got %d", recWifiOK.Code)
	}

	// OWNER always bypasses Wi-Fi policy
	reqOwner := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	reqOwner.Header.Set("X-Forwarded-For", "198.51.100.99")
	reqOwner = reqOwner.WithContext(httpx.WithPrincipal(reqOwner.Context(), auth.Principal{Role: "OWNER"}))
	recOwner := httptest.NewRecorder()
	wifiMW.ServeHTTP(recOwner, reqOwner)
	if recOwner.Code != http.StatusOK {
		t.Fatalf("expected OWNER bypass with 200, got %d", recOwner.Code)
	}

	// 2. GPS_RADIUS (Haversine)
	gpsMW := httpx.StaffAccessMiddleware(stubSettingsFetcher{
		settings: sqlc.AppSetting{
			StaffAccessPolicy:    "GPS_RADIUS",
			StoreLat:             -6.200000,
			StoreLng:             106.816666,
			StoreGpsRadiusMeters: 50,
		},
	}, config.FeatureGates{Geofencing: true})(okHandler)

	reqNear := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	reqNear.Header.Set("X-Client-Lat", "-6.200100")
	reqNear.Header.Set("X-Client-Lng", "106.816700")
	reqNear = reqNear.WithContext(httpx.WithPrincipal(reqNear.Context(), auth.Principal{Role: "STAFF"}))
	recNear := httptest.NewRecorder()
	gpsMW.ServeHTTP(recNear, reqNear)
	if recNear.Code != http.StatusOK {
		t.Fatalf("expected nearby GPS staff to pass 200, got %d", recNear.Code)
	}

	reqFar := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	reqFar.Header.Set("X-Client-Lat", "-6.210000")
	reqFar.Header.Set("X-Client-Lng", "106.826666")
	reqFar = reqFar.WithContext(httpx.WithPrincipal(reqFar.Context(), auth.Principal{Role: "STAFF"}))
	recFar := httptest.NewRecorder()
	gpsMW.ServeHTTP(recFar, reqFar)
	if recFar.Code != http.StatusForbidden {
		t.Fatalf("expected distant GPS staff to get 403, got %d", recFar.Code)
	}
}

func TestHealthzAndEmbeddedUI(t *testing.T) {
	router := httpx.NewRouter(config.Load(), nil, nil, web.StaticFS)

	// /healthz
	recHealth := httptest.NewRecorder()
	router.ServeHTTP(recHealth, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recHealth.Code != http.StatusOK || !strings.Contains(recHealth.Body.String(), `"status":"ok"`) {
		t.Fatalf("unexpected /healthz response: %d %s", recHealth.Code, recHealth.Body.String())
	}

	// Embedded prototype UI served at the clean root URL
	recUI := httptest.NewRecorder()
	router.ServeHTTP(recUI, httptest.NewRequest(http.MethodGet, "/", nil))
	if recUI.Code != http.StatusOK || !strings.Contains(recUI.Body.String(), "Toko Oren Berkah") {
		t.Fatalf("expected embedded UI 200 OK at /, got %d", recUI.Code)
	}

	// Raw prototype.html / index.html URLs redirect to the clean root, keeping the query string
	recRedirect := httptest.NewRecorder()
	router.ServeHTTP(recRedirect, httptest.NewRequest(http.MethodGet, "/prototype.html?mode=api", nil))
	if recRedirect.Code != http.StatusFound || recRedirect.Header().Get("Location") != "/?mode=api" {
		t.Fatalf("expected 302 /prototype.html?mode=api -> /?mode=api, got code=%d loc=%q", recRedirect.Code, recRedirect.Header().Get("Location"))
	}

	// Unauthenticated /api/v1/auth/me must return 401
	recMe := httptest.NewRecorder()
	router.ServeHTTP(recMe, httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil))
	if recMe.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated /auth/me, got %d", recMe.Code)
	}

	// Gzip compression works for embedded UI when Accept-Encoding: gzip is sent
	reqGz := httptest.NewRequest(http.MethodGet, "/", nil)
	reqGz.Header.Set("Accept-Encoding", "gzip")
	recGz := httptest.NewRecorder()
	router.ServeHTTP(recGz, reqGz)
	if recGz.Code != http.StatusOK || recGz.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip-encoded 200 for /, got code=%d enc=%q", recGz.Code, recGz.Header().Get("Content-Encoding"))
	}
}

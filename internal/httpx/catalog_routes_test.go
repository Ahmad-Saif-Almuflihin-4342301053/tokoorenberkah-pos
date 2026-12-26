package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/catalog"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/config"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/storage"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/web"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestWriteCatalogErrorConflictCodes(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "unit_has_customer_prices returns 409",
			err:        fmt.Errorf("%w: satuan PAK masih digunakan", catalog.ErrUnitHasCustomerPrices),
			wantStatus: http.StatusConflict,
			wantCode:   "unit_has_customer_prices",
		},
		{
			name:       "product_in_active_opname returns 409",
			err:        catalog.ErrProductInActiveOpname,
			wantStatus: http.StatusConflict,
			wantCode:   "product_in_active_opname",
		},
		{
			name:       "product_not_found returns 404",
			err:        catalog.ErrProductNotFound,
			wantStatus: http.StatusNotFound,
			wantCode:   "product_not_found",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeCatalogError(rec, "quick_edit_failed", tc.err)
			if rec.Code != tc.wantStatus {
				t.Fatalf("expected HTTP %d, got %d", tc.wantStatus, rec.Code)
			}
			var payload map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
				t.Fatalf("decode error JSON: %v", err)
			}
			if payload["error"] != tc.wantCode {
				t.Fatalf("expected error code %q, got %q", tc.wantCode, payload["error"])
			}
		})
	}
}

func TestQuickEditRouteStaffForbiddenAndConflicts(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping PostgreSQL httpx quick-edit route test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := db.RunMigrations(ctx, dsn); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	pool, err := db.NewPool(ctx, dsn)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer pool.Close()

	store, err := storage.NewLocalStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	authSvc := auth.NewService(pool, 14)
	catSvc := catalog.NewService(pool, store)
	router := NewRouterWithDeps(config.Load(), RouterDeps{
		Pinger:   pool,
		Auth:     authSvc,
		Catalog:  catSvc,
		StaticFS: web.StaticFS,
	})

	suffix := time.Now().UnixNano()
	owner, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "Toko Route B3",
		FullName:  "Owner Route B3",
		Email:     fmt.Sprintf("route-b3-%d@serambi.test", suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("RegisterTenantOwner: %v", err)
	}
	if _, err := authSvc.CreateStaff(ctx, owner.Principal.TenantID, auth.CreateStaffInput{
		FullName: "Kasir B3",
		Username: "kasirb3",
		PIN:      "123456",
		Role:     "STAFF",
	}); err != nil {
		t.Fatalf("CreateStaff: %v", err)
	}
	staffSess, err := authSvc.LoginStaffPIN(ctx, owner.Principal.TenantSlug, "kasirb3", "123456", "", "")
	if err != nil {
		t.Fatalf("LoginStaffPIN: %v", err)
	}

	prod, err := catSvc.CreateProduct(ctx, owner.Principal.TenantID, owner.Principal.UserID, catalog.SaveProductInput{
		SKU:       "ROUTE-B3-01",
		Name:      "Gula Route B3",
		CostPrice: 10000,
		Stock:     5,
		Units: []catalog.UnitPayload{
			{Unit: "PAK", Conversion: 1, RetailPrice: 15000},
			{Unit: "DUS", Conversion: 10, RetailPrice: 145000},
		},
	})
	if err != nil {
		t.Fatalf("CreateProduct: %v", err)
	}
	prodUUID, _ := db.ParseUUID(prod.ID)

	// 1) STAFF ditolak 403 Forbidden pada POST /api/v1/products/{id}/quick-edit.
	reqStaff := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/products/"+prod.ID+"/quick-edit?source=pos_quick_edit",
		bytes.NewBufferString(`{"unit_name":"PAK","cost_price":10000,"retail_price":16000,"stock":5}`),
	)
	reqStaff.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: staffSess.RawToken})
	recStaff := httptest.NewRecorder()
	router.ServeHTTP(recStaff, reqStaff)
	if recStaff.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for STAFF on quick-edit, got %d body=%s", recStaff.Code, recStaff.Body.String())
	}

	// 2) OWNER menghapus satuan DUS yang punya customer_prices -> 409 unit_has_customer_prices.
	var dusUnitID, custID pgtype.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM product_units WHERE tenant_id = $1 AND product_id = $2 AND unit_name = 'DUS'`, owner.Principal.TenantID, prodUUID).Scan(&dusUnitID); err != nil {
		t.Fatalf("find DUS unit: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO customers (tenant_id, code, name, customer_type, default_tier) VALUES ($1, 'SPPG-ROUTE', 'SPPG Route', 'B2B', 'CUSTOM') RETURNING id`, owner.Principal.TenantID).Scan(&custID); err != nil {
		t.Fatalf("insert customer: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO customer_prices (tenant_id, customer_id, product_unit_id, custom_price) VALUES ($1, $2, $3, 140000)`, owner.Principal.TenantID, custID, dusUnitID); err != nil {
		t.Fatalf("insert customer_price: %v", err)
	}

	reqCP := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/products/"+prod.ID+"/quick-edit?source=barang_quick_edit",
		bytes.NewBufferString(`{"cost_price":10000,"stock":5,"units":[{"unit":"PAK","conversion":1,"retail_price":15000}]}`),
	)
	reqCP.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: owner.RawToken})
	recCP := httptest.NewRecorder()
	router.ServeHTTP(recCP, reqCP)
	if recCP.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for unit_has_customer_prices, got %d body=%s", recCP.Code, recCP.Body.String())
	}
	var errPayload map[string]string
	if err := json.Unmarshal(recCP.Body.Bytes(), &errPayload); err != nil {
		t.Fatalf("decode 409 payload: %v", err)
	}
	if errPayload["error"] != "unit_has_customer_prices" {
		t.Fatalf("expected error code unit_has_customer_prices, got %q", errPayload["error"])
	}

	// 3) OWNER mengubah base_unit saat produk masuk sesi opname aktif -> 409 product_in_active_opname.
	var areaID, locID, sessID pgtype.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO storage_areas (tenant_id, name, sort_order) VALUES ($1, 'AREA-ROUTE', 1) RETURNING id`, owner.Principal.TenantID).Scan(&areaID); err != nil {
		t.Fatalf("insert area: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO storage_locations (tenant_id, area_id, code, name) VALUES ($1, $2, 'RAK-R1', 'Rak R1') RETURNING id`, owner.Principal.TenantID, areaID).Scan(&locID); err != nil {
		t.Fatalf("insert location: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO opname_sessions (tenant_id, location_id, status, created_by) VALUES ($1, $2, 'MENUNGGU_REVIEW', $3) RETURNING id`, owner.Principal.TenantID, locID, owner.Principal.UserID).Scan(&sessID); err != nil {
		t.Fatalf("insert opname session: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO opname_items (tenant_id, session_id, product_id, system_qty) VALUES ($1, $2, $3, 5)`, owner.Principal.TenantID, sessID, prodUUID); err != nil {
		t.Fatalf("insert opname item: %v", err)
	}

	reqOpn := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/products/"+prod.ID+"/quick-edit?source=barang_quick_edit",
		bytes.NewBufferString(`{"base_unit":"PCS","base_unit_conversion_factor":0.125,"units":[{"unit":"PCS","conversion":1,"retail_price":2000},{"unit":"PAK","conversion":8,"retail_price":15000},{"unit":"DUS","conversion":80,"retail_price":145000}]}`),
	)
	reqOpn.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: owner.RawToken})
	recOpn := httptest.NewRecorder()
	router.ServeHTTP(recOpn, reqOpn)
	if recOpn.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for product_in_active_opname, got %d body=%s", recOpn.Code, recOpn.Body.String())
	}
	errPayload = nil
	if err := json.Unmarshal(recOpn.Body.Bytes(), &errPayload); err != nil {
		t.Fatalf("decode opname 409 payload: %v", err)
	}
	if errPayload["error"] != "product_in_active_opname" {
		t.Fatalf("expected error code product_in_active_opname, got %q", errPayload["error"])
	}
}

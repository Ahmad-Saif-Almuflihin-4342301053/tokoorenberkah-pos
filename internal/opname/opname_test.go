package opname_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/opname"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

func openOpnameTestEnv(t *testing.T) (*pgxpool.Pool, *auth.Service, *opname.Service) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping PostgreSQL opname integration test")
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
	t.Cleanup(pool.Close)
	return pool, auth.NewService(pool, 14), opname.NewService(pool)
}

func registerOwner(t *testing.T, authSvc *auth.Service, label string, suffix int64) auth.AuthResult {
	t.Helper()
	res, err := authSvc.RegisterTenantOwner(context.Background(), auth.RegisterInput{
		StoreName: "Toko Opname " + label,
		FullName:  "Owner " + label,
		Email:     fmt.Sprintf("opname-%s-%d@serambi.test", strings.ToLower(label), suffix),
		Password:  "password-kuat-123",
	})
	if err != nil {
		t.Fatalf("register owner %s: %v", label, err)
	}
	return res
}

func createLocation(t *testing.T, svc *opname.Service, tenantID pgtype.UUID, areaID, code, name string) opname.LocationDTO {
	t.Helper()
	loc, err := svc.CreateLocation(context.Background(), tenantID, opname.CreateLocationInput{
		AreaID: areaID,
		Code:   code,
		Name:   name,
	})
	if err != nil {
		t.Fatalf("CreateLocation %s: %v", code, err)
	}
	return loc
}

func seedProduct(
	t *testing.T,
	pool *pgxpool.Pool,
	tenantID, locationID pgtype.UUID,
	sku, name, unit string,
	stock, cost float64,
	trackExpiry bool,
	rack string,
) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	err := pool.QueryRow(context.Background(), `
		INSERT INTO products (tenant_id, sku, name, rack_location, base_unit, cost_price, current_stock, track_expiry, location_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id`,
		tenantID, sku, name, rack, unit,
		db.NumericFromFloat(cost, 4), db.NumericFromFloat(stock, 3), trackExpiry, locationID,
	).Scan(&id)
	if err != nil {
		t.Fatalf("seed product %s: %v", sku, err)
	}
	return id
}

func seedBatch(
	t *testing.T,
	pool *pgxpool.Pool,
	tenantID, productID, locationID pgtype.UUID,
	code string,
	remaining, unitCost float64,
	expiry string,
) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	err := pool.QueryRow(context.Background(), `
		INSERT INTO product_batches (tenant_id, product_id, batch_code, expiry_date, initial_qty, remaining_qty, unit_cost, location_id)
		VALUES ($1, $2, $3, $4::date, $5, $6, $7, $8)
		RETURNING id`,
		tenantID, productID, code, expiry,
		db.NumericFromFloat(remaining, 3), db.NumericFromFloat(remaining, 3),
		db.NumericFromFloat(unitCost, 4), locationID,
	).Scan(&id)
	if err != nil {
		t.Fatalf("seed batch %s: %v", code, err)
	}
	return id
}

func mustUUID(t *testing.T, raw string) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(raw)
	if err != nil {
		t.Fatalf("ParseUUID(%q): %v", raw, err)
	}
	return id
}

func findItem(t *testing.T, items []opname.ItemDTO, productID, batchID string) opname.ItemDTO {
	t.Helper()
	for _, it := range items {
		if it.ProductID == productID && it.BatchID == batchID {
			return it
		}
	}
	t.Fatalf("item product=%s batch=%q tidak ditemukan di %d item", productID, batchID, len(items))
	return opname.ItemDTO{}
}

func qty3(v float64) *float64 {
	return &v
}

func queryNumeric(t *testing.T, pool *pgxpool.Pool, query string, args ...any) float64 {
	t.Helper()
	var n pgtype.Numeric
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("query numeric: %v", err)
	}
	return db.FloatFromNumeric(n)
}

func productStock(t *testing.T, pool *pgxpool.Pool, tenantID, productID pgtype.UUID) float64 {
	t.Helper()
	return queryNumeric(t, pool, `SELECT current_stock FROM products WHERE tenant_id = $1 AND id = $2`, tenantID, productID)
}

func batchRemaining(t *testing.T, pool *pgxpool.Pool, tenantID, batchID pgtype.UUID) float64 {
	t.Helper()
	return queryNumeric(t, pool, `SELECT remaining_qty FROM product_batches WHERE tenant_id = $1 AND id = $2`, tenantID, batchID)
}

func locationLastOpname(t *testing.T, pool *pgxpool.Pool, tenantID, locationID pgtype.UUID) pgtype.Timestamptz {
	t.Helper()
	var ts pgtype.Timestamptz
	if err := pool.QueryRow(context.Background(),
		`SELECT last_opname_at FROM storage_locations WHERE tenant_id = $1 AND id = $2`,
		tenantID, locationID).Scan(&ts); err != nil {
		t.Fatalf("query last_opname_at: %v", err)
	}
	return ts
}

func assertBlindRedacted(t *testing.T, items []opname.ItemDTO) {
	t.Helper()
	for _, it := range items {
		if it.SystemQty != nil || it.Delta != nil || it.UnitCost != nil || it.ValueDelta != nil {
			t.Fatalf("blind item bocor data sistem/HPP: %+v", it)
		}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		t.Fatalf("marshal items: %v", err)
	}
	for _, key := range []string{`"system_qty":`, `"delta":`, `"unit_cost":`, `"value_delta":`} {
		if strings.Contains(string(raw), key) {
			t.Fatalf("blind JSON tidak boleh memuat %s: %s", key, raw)
		}
	}
}

func TestMoveItemLocation(t *testing.T) {
	pool, authSvc, svc := openOpnameTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	owner := registerOwner(t, authSvc, "Move", suffix)
	tenantID := owner.Principal.TenantID

	area, err := svc.CreateArea(ctx, tenantID, opname.CreateAreaInput{Name: "GUDANG 1"})
	if err != nil {
		t.Fatalf("CreateArea: %v", err)
	}
	loc1 := createLocation(t, svc, tenantID, area.ID, "RAK-A1", "Rak A1")
	loc2 := createLocation(t, svc, tenantID, area.ID, "RAK-B2", "Rak B2")
	loc1ID, loc2ID := mustUUID(t, loc1.ID), mustUUID(t, loc2.ID)

	// Produk tanpa batch: pindah lokasi produk ikut memindahkan batch tanpa lokasi.
	pSimple := seedProduct(t, pool, tenantID, loc1ID, "SIMPLE-1", "Gula 1kg", "PCS", 10, 14000, false, "RAK-A1")
	pLayered := seedProduct(t, pool, tenantID, loc1ID, "LAYER-1", "Bimoli 2L", "PCS", 8, 14200, true, "RAK-A1")
	bUnassigned := seedBatch(t, pool, tenantID, pLayered, pgtype.UUID{}, "BIM-U", 8, 14200, "2026-11-30")
	bExplicit := seedBatch(t, pool, tenantID, pLayered, loc1ID, "BIM-E", 4, 14500, "2026-12-31")

	moved, err := svc.MoveItemLocation(ctx, tenantID, opname.MoveItemInput{
		ProductID:    pSimple.String(),
		ToLocationID: loc2.ID,
	})
	if err != nil {
		t.Fatalf("MoveItemLocation simple: %v", err)
	}
	if moved.LocationID != loc2.ID || moved.BatchID != "" {
		t.Fatalf("unexpected move result: %+v", moved)
	}
	gotLoc := int64(0)
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM products WHERE tenant_id = $1 AND id = $2 AND location_id = $3`,
		tenantID, pSimple, loc2ID).Scan(&gotLoc); err != nil {
		t.Fatalf("query product location: %v", err)
	}
	if gotLoc != 1 {
		t.Fatalf("expected product moved to loc2")
	}

	// Pindah produk berlapis: batch unassigned ikut pindah, batch eksplisit tetap.
	if _, err := svc.MoveItemLocation(ctx, tenantID, opname.MoveItemInput{
		ProductID:    pLayered.String(),
		ToLocationID: loc2.ID,
	}); err != nil {
		t.Fatalf("MoveItemLocation layered: %v", err)
	}
	var unassignedLoc, explicitLoc pgtype.UUID
	_ = pool.QueryRow(ctx, `SELECT location_id FROM product_batches WHERE tenant_id = $1 AND id = $2`, tenantID, bUnassigned).Scan(&unassignedLoc)
	_ = pool.QueryRow(ctx, `SELECT location_id FROM product_batches WHERE tenant_id = $1 AND id = $2`, tenantID, bExplicit).Scan(&explicitLoc)
	if unassignedLoc != loc2ID {
		t.Fatalf("batch unassigned harus ikut pindah ke loc2")
	}
	if explicitLoc != loc1ID {
		t.Fatalf("batch eksplisit tidak boleh ikut pindah")
	}

	// Pindah satu lapisan batch secara eksplisit.
	if _, err := svc.MoveItemLocation(ctx, tenantID, opname.MoveItemInput{
		ProductID:    pLayered.String(),
		BatchID:      bExplicit.String(),
		ToLocationID: loc2.ID,
	}); err != nil {
		t.Fatalf("MoveItemLocation batch: %v", err)
	}
	explicitLoc = pgtype.UUID{}
	_ = pool.QueryRow(ctx, `SELECT location_id FROM product_batches WHERE tenant_id = $1 AND id = $2`, tenantID, bExplicit).Scan(&explicitLoc)
	if explicitLoc != loc2ID {
		t.Fatalf("batch eksplisit harus pindah ke loc2")
	}

	// Batch milik produk lain ditolak.
	if _, err := svc.MoveItemLocation(ctx, tenantID, opname.MoveItemInput{
		ProductID:    pSimple.String(),
		BatchID:      bExplicit.String(),
		ToLocationID: loc1.ID,
	}); !errors.Is(err, opname.ErrBatchNotFound) {
		t.Fatalf("expected ErrBatchNotFound, got %v", err)
	}
}

func TestBlindCountApproveFlowAndTenantIsolation(t *testing.T) {
	pool, authSvc, svc := openOpnameTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()

	ownerA := registerOwner(t, authSvc, "A", suffix)
	ownerB := registerOwner(t, authSvc, "B", suffix)
	tenantA, tenantB := ownerA.Principal.TenantID, ownerB.Principal.TenantID

	staff, err := authSvc.CreateStaff(ctx, tenantA, auth.CreateStaffInput{
		FullName: "Budi Pramuniaga",
		Username: fmt.Sprintf("budi%d", suffix),
		PIN:      "123456",
		Role:     "STAFF",
	})
	if err != nil {
		t.Fatalf("CreateStaff: %v", err)
	}

	areaA, err := svc.CreateArea(ctx, tenantA, opname.CreateAreaInput{Name: "TOKO UTAMA"})
	if err != nil {
		t.Fatalf("CreateArea A: %v", err)
	}
	if _, err := svc.CreateArea(ctx, tenantA, opname.CreateAreaInput{Name: " toko utama "}); !errors.Is(err, opname.ErrDuplicateArea) {
		t.Fatalf("expected ErrDuplicateArea, got %v", err)
	}
	rakA1 := createLocation(t, svc, tenantA, areaA.ID, "RAK-A1", "Rak A1 - Minyak & Gula")
	createLocation(t, svc, tenantA, areaA.ID, "RAK-B2", "Rak B2 - Mie Instan")
	if _, err := svc.CreateLocation(ctx, tenantA, opname.CreateLocationInput{
		AreaID: areaA.ID, Code: "RAK-A1", Name: "Duplikat",
	}); !errors.Is(err, opname.ErrDuplicateLocation) {
		t.Fatalf("expected ErrDuplicateLocation, got %v", err)
	}
	rakA1ID := mustUUID(t, rakA1.ID)

	areaB, err := svc.CreateArea(ctx, tenantB, opname.CreateAreaInput{Name: "GUDANG B"})
	if err != nil {
		t.Fatalf("CreateArea B: %v", err)
	}
	locB := createLocation(t, svc, tenantB, areaB.ID, "RAK-B1", "Rak B1 B")
	locBID := mustUUID(t, locB.ID)

	pGula := seedProduct(t, pool, tenantA, rakA1ID, "GULA-1KG", "Gula Pasir Rose Brand 1kg", "PCS", 30, 14000, false, "RAK-A1")
	pBimoli := seedProduct(t, pool, tenantA, rakA1ID, "BIMOLI-2L", "Bimoli 2L Pouch", "PCS", 20, 14200, true, "RAK-A1")
	b1 := seedBatch(t, pool, tenantA, pBimoli, rakA1ID, "BIM-2608", 12, 14200, "2026-08-31")
	b2 := seedBatch(t, pool, tenantA, pBimoli, rakA1ID, "BIM-2611", 8, 14500, "2026-11-30")
	rakB2ID := mustUUID(t, findLocByCode(t, svc, tenantA, "RAK-B2"))
	pIndomie := seedProduct(t, pool, tenantA, rakB2ID, "INDOMIE-1", "Indomie Goreng", "PCS", 50, 3000, false, "RAK-B2")

	areas, err := svc.ListLocations(ctx, tenantA)
	if err != nil {
		t.Fatalf("ListLocations A: %v", err)
	}
	if len(areas) != 1 || len(areas[0].Locations) != 2 {
		t.Fatalf("expected 1 area dengan 2 lokasi, got %+v", areas)
	}
	for _, l := range areas[0].Locations {
		if l.LastOpnameAt != nil || l.DaysSinceOpname != nil {
			t.Fatalf("lokasi baru belum pernah opname, got %+v", l)
		}
		if l.Code == "RAK-A1" && l.SKUCount != 2 {
			t.Fatalf("expected SKUCount RAK-A1 = 2, got %d", l.SKUCount)
		}
	}

	// Staff membuat sesi blind count untuk Rak A1.
	session, err := svc.CreateSession(ctx, tenantA, staff.ID, "STAFF", opname.CreateSessionInput{
		LocationID: rakA1.ID,
		Note:       "Cek harian",
	})
	if err != nil {
		t.Fatalf("CreateSession staff: %v", err)
	}
	sessionID := mustUUID(t, session.ID)
	if session.Status != opname.StatusDraft {
		t.Fatalf("expected DRAFT, got %q", session.Status)
	}
	if len(session.Items) != 3 {
		t.Fatalf("expected 3 item (1 produk polos + 2 lapisan), got %d: %+v", len(session.Items), session.Items)
	}
	assertBlindRedacted(t, session.Items)

	gulaItem := findItem(t, session.Items, pGula.String(), "")
	b1Item := findItem(t, session.Items, pBimoli.String(), b1.String())
	b2Item := findItem(t, session.Items, pBimoli.String(), b2.String())
	if b1Item.LayerLabel != "Lapis A · Exp 08/26" {
		t.Fatalf("label lapis 1 = %q", b1Item.LayerLabel)
	}
	if b2Item.LayerLabel != "Lapis B · Exp 11/26" {
		t.Fatalf("label lapis 2 = %q", b2Item.LayerLabel)
	}

	if _, err := svc.CreateSession(ctx, tenantA, staff.ID, "STAFF", opname.CreateSessionInput{
		LocationID: rakA1.ID,
	}); !errors.Is(err, opname.ErrActiveSession) {
		t.Fatalf("expected ErrActiveSession, got %v", err)
	}

	// Draft parsial diizinkan; submit ditolak sampai semua item terhitung.
	saved, err := svc.SaveCounts(ctx, tenantA, staff.ID, "STAFF", sessionID, opname.SaveCountsInput{
		Items: []opname.CountItemInput{{ItemID: gulaItem.ID, CountedQty: qty3(29), Reason: "Hilang"}},
	})
	if err != nil {
		t.Fatalf("SaveCounts parsial: %v", err)
	}
	if saved.Progress.Counted != 1 || saved.Progress.Total != 3 {
		t.Fatalf("unexpected progress: %+v", saved.Progress)
	}
	assertBlindRedacted(t, saved.Items)
	if _, err := svc.SubmitSession(ctx, tenantA, staff.ID, "STAFF", sessionID); !errors.Is(err, opname.ErrIncompleteCount) {
		t.Fatalf("expected ErrIncompleteCount, got %v", err)
	}
	if _, err := svc.SaveCounts(ctx, tenantA, staff.ID, "STAFF", sessionID, opname.SaveCountsInput{
		Items: []opname.CountItemInput{{ItemID: b1Item.ID, CountedQty: qty3(-1)}},
	}); !errors.Is(err, opname.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput untuk qty negatif, got %v", err)
	}

	saved, err = svc.SaveCounts(ctx, tenantA, staff.ID, "STAFF", sessionID, opname.SaveCountsInput{
		Items: []opname.CountItemInput{
			{ItemID: b1Item.ID, CountedQty: qty3(10), Reason: "Kemasan bocor"},
			{ItemID: b2Item.ID, CountedQty: qty3(8)},
		},
	})
	if err != nil {
		t.Fatalf("SaveCounts lengkap: %v", err)
	}
	if saved.Progress.Counted != 3 {
		t.Fatalf("expected 3/3 counted, got %+v", saved.Progress)
	}
	submitted, err := svc.SubmitSession(ctx, tenantA, staff.ID, "STAFF", sessionID)
	if err != nil {
		t.Fatalf("SubmitSession: %v", err)
	}
	if submitted.Status != opname.StatusWaitingReview {
		t.Fatalf("expected MENUNGGU_REVIEW, got %q", submitted.Status)
	}
	if _, err := svc.ApproveSession(ctx, tenantA, staff.ID, "STAFF", sessionID, opname.ApproveInput{}); !errors.Is(err, opname.ErrForbidden) {
		t.Fatalf("expected ErrForbidden untuk STAFF approve, got %v", err)
	}

	// Visibilitas daftar sesi: staff hanya sesi miliknya, owner melihat semua.
	staffList, err := svc.ListSessions(ctx, tenantA, staff.ID, "STAFF", opname.ListSessionsFilter{})
	if err != nil || len(staffList) != 1 {
		t.Fatalf("expected 1 sesi staff, got %d (err=%v)", len(staffList), err)
	}
	ownerList, err := svc.ListSessions(ctx, tenantA, ownerA.Principal.UserID, "OWNER", opname.ListSessionsFilter{Status: opname.StatusWaitingReview})
	if err != nil || len(ownerList) != 1 {
		t.Fatalf("expected 1 sesi owner MENUNGGU_REVIEW, got %d (err=%v)", len(ownerList), err)
	}
	blindDetail, err := svc.GetSession(ctx, tenantA, staff.ID, "STAFF", sessionID)
	if err != nil {
		t.Fatalf("GetSession staff: %v", err)
	}
	assertBlindRedacted(t, blindDetail.Items)

	// Owner melihat perbandingan penuh + HPP/nilai selisih.
	ownerDetail, err := svc.GetSession(ctx, tenantA, ownerA.Principal.UserID, "OWNER", sessionID)
	if err != nil {
		t.Fatalf("GetSession owner: %v", err)
	}
	gulaOwner := findItem(t, ownerDetail.Items, pGula.String(), "")
	if gulaOwner.SystemQty == nil || *gulaOwner.SystemQty != 30 || gulaOwner.Delta == nil || *gulaOwner.Delta != -1 {
		t.Fatalf("unexpected gula owner item: %+v", gulaOwner)
	}
	if gulaOwner.UnitCost == nil || *gulaOwner.UnitCost != 14000 || gulaOwner.ValueDelta == nil || *gulaOwner.ValueDelta != -14000 {
		t.Fatalf("unexpected gula cost/value: %+v", gulaOwner)
	}
	b1Owner := findItem(t, ownerDetail.Items, pBimoli.String(), b1.String())
	if b1Owner.SystemQty == nil || *b1Owner.SystemQty != 12 || b1Owner.Delta == nil || *b1Owner.Delta != -2 {
		t.Fatalf("unexpected bimoli layer1 owner item: %+v", b1Owner)
	}
	if b1Owner.UnitCost == nil || *b1Owner.UnitCost != 14200 || b1Owner.ValueDelta == nil || *b1Owner.ValueDelta != -28400 {
		t.Fatalf("unexpected bimoli layer1 cost/value: %+v", b1Owner)
	}

	// Minta Hitung Ulang: hanya lapis 1 yang ditandai, stok & last_opname_at tidak berubah.
	recounted, err := svc.RecountSession(ctx, tenantA, ownerA.Principal.UserID, "OWNER", sessionID, opname.RecountInput{
		ItemIDs: []string{b1Item.ID},
		Note:    "Cek dus di atas rak A1 belakang",
	})
	if err != nil {
		t.Fatalf("RecountSession: %v", err)
	}
	if recounted.Status != opname.StatusNeedsRecount {
		t.Fatalf("expected NEEDS_RECOUNT, got %q", recounted.Status)
	}
	b1Recount := findItem(t, recounted.Items, pBimoli.String(), b1.String())
	if !b1Recount.RecountRequested || b1Recount.OwnerNote != "Cek dus di atas rak A1 belakang" {
		t.Fatalf("expected recount flag+note, got %+v", b1Recount)
	}
	if productStock(t, pool, tenantA, pGula) != 30 || productStock(t, pool, tenantA, pBimoli) != 20 {
		t.Fatalf("stok tidak boleh berubah saat recount")
	}
	if batchRemaining(t, pool, tenantA, b1) != 12 || batchRemaining(t, pool, tenantA, b2) != 8 {
		t.Fatalf("batch tidak boleh berubah saat recount")
	}
	if locationLastOpname(t, pool, tenantA, rakA1ID).Valid {
		t.Fatalf("last_opname_at tidak boleh terisi sebelum disetujui")
	}

	// Staff menghitung ulang lapis 1 = 11 lalu kirim ulang.
	stafRecount, err := svc.SaveCounts(ctx, tenantA, staff.ID, "STAFF", sessionID, opname.SaveCountsInput{
		Items: []opname.CountItemInput{{ItemID: b1Item.ID, CountedQty: qty3(11), Reason: "Salah hitung"}},
	})
	if err != nil {
		t.Fatalf("SaveCounts recount staff: %v", err)
	}
	b1After := findItem(t, stafRecount.Items, pBimoli.String(), b1.String())
	if b1After.RecountRequested {
		t.Fatalf("recount_requested harus bersih setelah dihitung ulang")
	}
	if _, err := svc.SubmitSession(ctx, tenantA, staff.ID, "STAFF", sessionID); err != nil {
		t.Fatalf("SubmitSession ulang: %v", err)
	}

	// Approve owner: gula 30->29, bimoli 20->19 (b1 12->11), movements, last_opname_at.
	result, err := svc.ApproveSession(ctx, tenantA, ownerA.Principal.UserID, "OWNER", sessionID, opname.ApproveInput{Note: "Sesuai hitungan"})
	if err != nil {
		t.Fatalf("ApproveSession: %v", err)
	}
	if result.AdjustedItems != 2 {
		t.Fatalf("expected 2 item disesuaikan (delta != 0), got %d", result.AdjustedItems)
	}
	if result.Session.Status != opname.StatusApproved || result.LastOpnameAt == "" {
		t.Fatalf("unexpected approve result: %+v", result)
	}
	if productStock(t, pool, tenantA, pGula) != 29 {
		t.Fatalf("expected stok gula 29, got %v", productStock(t, pool, tenantA, pGula))
	}
	if productStock(t, pool, tenantA, pBimoli) != 19 {
		t.Fatalf("expected stok bimoli 19, got %v", productStock(t, pool, tenantA, pBimoli))
	}
	if batchRemaining(t, pool, tenantA, b1) != 11 || batchRemaining(t, pool, tenantA, b2) != 8 {
		t.Fatalf("expected batch b1=11 b2=8, got %v/%v", batchRemaining(t, pool, tenantA, b1), batchRemaining(t, pool, tenantA, b2))
	}
	if !locationLastOpname(t, pool, tenantA, rakA1ID).Valid {
		t.Fatalf("last_opname_at harus terisi setelah approve")
	}
	afterAreas, err := svc.ListLocations(ctx, tenantA)
	if err != nil {
		t.Fatalf("ListLocations setelah approve: %v", err)
	}
	for _, l := range afterAreas[0].Locations {
		if l.Code == "RAK-A1" && (l.LastOpnameAt == nil || l.DaysSinceOpname == nil || *l.DaysSinceOpname != 0) {
			t.Fatalf("expected days_since_opname 0 untuk RAK-A1, got %+v", l)
		}
		if l.Code == "RAK-B2" && l.LastOpnameAt != nil {
			t.Fatalf("RAK-B2 belum diopname, last_opname_at harus nil")
		}
	}

	assertOpnameMovements(t, pool, tenantA, sessionID, rakA1ID, pGula, pBimoli, b1)

	if _, err := svc.ApproveSession(ctx, tenantA, ownerA.Principal.UserID, "OWNER", sessionID, opname.ApproveInput{}); !errors.Is(err, opname.ErrInvalidState) {
		t.Fatalf("expected ErrInvalidState saat approve ulang, got %v", err)
	}

	// Isolasi tenant_id: tenant B tidak boleh melihat/mengubah data tenant A.
	if _, err := svc.GetSession(ctx, tenantB, ownerB.Principal.UserID, "OWNER", sessionID); !errors.Is(err, opname.ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound lintas tenant, got %v", err)
	}
	if _, err := svc.ApproveSession(ctx, tenantB, ownerB.Principal.UserID, "OWNER", sessionID, opname.ApproveInput{}); !errors.Is(err, opname.ErrSessionNotFound) {
		t.Fatalf("expected ErrSessionNotFound approve lintas tenant, got %v", err)
	}
	if _, err := svc.CreateSession(ctx, tenantB, ownerB.Principal.UserID, "OWNER", opname.CreateSessionInput{LocationID: rakA1.ID}); !errors.Is(err, opname.ErrLocationNotFound) {
		t.Fatalf("expected ErrLocationNotFound sesi lintas tenant, got %v", err)
	}
	if _, err := svc.CreateLocation(ctx, tenantB, opname.CreateLocationInput{AreaID: areaA.ID, Code: "X", Name: "X"}); !errors.Is(err, opname.ErrAreaNotFound) {
		t.Fatalf("expected ErrAreaNotFound area lintas tenant, got %v", err)
	}
	if _, err := svc.MoveItemLocation(ctx, tenantB, opname.MoveItemInput{ProductID: pIndomie.String(), ToLocationID: locBID.String()}); !errors.Is(err, opname.ErrProductNotFound) {
		t.Fatalf("expected ErrProductNotFound move lintas tenant, got %v", err)
	}
	if _, err := svc.MoveItemLocation(ctx, tenantA, opname.MoveItemInput{ProductID: pIndomie.String(), ToLocationID: locBID.String()}); !errors.Is(err, opname.ErrLocationNotFound) {
		t.Fatalf("expected ErrLocationNotFound target lintas tenant, got %v", err)
	}
	listB, err := svc.ListSessions(ctx, tenantB, ownerB.Principal.UserID, "OWNER", opname.ListSessionsFilter{})
	if err != nil || len(listB) != 0 {
		t.Fatalf("tenant B tidak boleh melihat sesi tenant A, got %d (err=%v)", len(listB), err)
	}
}

// findLocByCode returns the location UUID string for code within tenant.
func findLocByCode(t *testing.T, svc *opname.Service, tenantID pgtype.UUID, code string) string {
	t.Helper()
	areas, err := svc.ListLocations(context.Background(), tenantID)
	if err != nil {
		t.Fatalf("ListLocations: %v", err)
	}
	for _, a := range areas {
		for _, l := range a.Locations {
			if l.Code == code {
				return l.ID
			}
		}
	}
	t.Fatalf("lokasi kode %q tidak ditemukan", code)
	return ""
}

func assertOpnameMovements(
	t *testing.T,
	pool *pgxpool.Pool,
	tenantID, sessionID, locationID, pGula, pBimoli, b1 pgtype.UUID,
) {
	t.Helper()
	rows, err := pool.Query(context.Background(), `
		SELECT product_id, batch_id, location_id, movement_type, qty_delta, unit_cost, reason
		FROM stock_movements
		WHERE tenant_id = $1 AND reference_id = $2`,
		tenantID, sessionID)
	if err != nil {
		t.Fatalf("query stock_movements: %v", err)
	}
	defer rows.Close()
	type movement struct {
		productID, batchID, locationID pgtype.UUID
		movementType, reason           string
		qtyDelta, unitCost             float64
	}
	found := make(map[string]movement)
	for rows.Next() {
		var m movement
		var qtyDelta, unitCost pgtype.Numeric
		if err := rows.Scan(&m.productID, &m.batchID, &m.locationID, &m.movementType, &qtyDelta, &unitCost, &m.reason); err != nil {
			t.Fatalf("scan movement: %v", err)
		}
		m.qtyDelta = db.FloatFromNumeric(qtyDelta)
		m.unitCost = db.FloatFromNumeric(unitCost)
		found[m.productID.String()] = m
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows movement: %v", err)
	}
	if len(found) != 2 {
		t.Fatalf("expected 2 stock_movements ADJUSTMENT, got %d: %+v", len(found), found)
	}
	gulaMove, ok := found[pGula.String()]
	if !ok {
		t.Fatalf("movement gula tidak ditemukan")
	}
	if gulaMove.movementType != "ADJUSTMENT" || gulaMove.qtyDelta != -1 || gulaMove.unitCost != 14000 ||
		gulaMove.locationID != locationID || gulaMove.reason != "OPNAME: Hilang" || gulaMove.batchID.Valid {
		t.Fatalf("unexpected gula movement: %+v", gulaMove)
	}
	bimoliMove, ok := found[pBimoli.String()]
	if !ok {
		t.Fatalf("movement bimoli tidak ditemukan")
	}
	if bimoliMove.movementType != "ADJUSTMENT" || bimoliMove.qtyDelta != -1 || bimoliMove.unitCost != 14200 ||
		bimoliMove.locationID != locationID || bimoliMove.batchID != b1 {
		t.Fatalf("unexpected bimoli movement: %+v", bimoliMove)
	}
	if !strings.Contains(bimoliMove.reason, "Salah hitung") {
		t.Fatalf("expected reason memuat alasan hitung ulang, got %q", bimoliMove.reason)
	}
}

func TestApproveRejectsNegativeStockAtomically(t *testing.T) {
	pool, authSvc, svc := openOpnameTestEnv(t)
	ctx := context.Background()
	suffix := time.Now().UnixNano()
	owner := registerOwner(t, authSvc, "Neg", suffix)
	tenantID := owner.Principal.TenantID
	ownerID := owner.Principal.UserID

	area, err := svc.CreateArea(ctx, tenantID, opname.CreateAreaInput{Name: "TOKO UTAMA"})
	if err != nil {
		t.Fatalf("CreateArea: %v", err)
	}
	locProd := createLocation(t, svc, tenantID, area.ID, "RAK-P1", "Rak Produk")
	locBatch := createLocation(t, svc, tenantID, area.ID, "RAK-B1", "Rak Batch")
	locProdID, locBatchID := mustUUID(t, locProd.ID), mustUUID(t, locBatch.ID)

	// Skenario 1: produk tanpa batch, current_stock turun drastis sebelum approve.
	pSimple := seedProduct(t, pool, tenantID, locProdID, "NEG-PROD", "Produk Negatif", "PCS", 5, 10000, false, "RAK-P1")
	sessProd, err := svc.CreateSession(ctx, tenantID, ownerID, "OWNER", opname.CreateSessionInput{LocationID: locProd.ID})
	if err != nil {
		t.Fatalf("CreateSession prod: %v", err)
	}
	sessProdID := mustUUID(t, sessProd.ID)
	prodItem := findItem(t, sessProd.Items, pSimple.String(), "")
	if _, err := svc.SaveCounts(ctx, tenantID, ownerID, "OWNER", sessProdID, opname.SaveCountsInput{
		Items: []opname.CountItemInput{{ItemID: prodItem.ID, CountedQty: qty3(3), Reason: "Hilang"}},
	}); err != nil {
		t.Fatalf("SaveCounts prod: %v", err)
	}
	if _, err := svc.SubmitSession(ctx, tenantID, ownerID, "OWNER", sessProdID); err != nil {
		t.Fatalf("SubmitSession prod: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE products SET current_stock = 1 WHERE tenant_id = $1 AND id = $2`, tenantID, pSimple); err != nil {
		t.Fatalf("lower stock: %v", err)
	}
	if _, err := svc.ApproveSession(ctx, tenantID, ownerID, "OWNER", sessProdID, opname.ApproveInput{}); !errors.Is(err, opname.ErrNegativeStock) {
		t.Fatalf("expected ErrNegativeStock produk, got %v", err)
	}
	if got := productStock(t, pool, tenantID, pSimple); got != 1 {
		t.Fatalf("expected stok tetap 1 setelah rollback, got %v", got)
	}
	if got := locationLastOpname(t, pool, tenantID, locProdID); got.Valid {
		t.Fatalf("last_opname_at tidak boleh terisi saat approve gagal")
	}
	assertSessionStatus(t, pool, tenantID, sessProdID, opname.StatusWaitingReview)
	assertMovementCount(t, pool, tenantID, sessProdID, 0)

	// Skenario 2: lapisan batch menjadi negatif walau stok produk cukup.
	pLayered := seedProduct(t, pool, tenantID, locBatchID, "NEG-BATCH", "Produk Batch Negatif", "PCS", 5, 11000, true, "RAK-B1")
	bNeg := seedBatch(t, pool, tenantID, pLayered, locBatchID, "NEG-B1", 5, 11000, "2027-01-31")
	sessBatch, err := svc.CreateSession(ctx, tenantID, ownerID, "OWNER", opname.CreateSessionInput{LocationID: locBatch.ID})
	if err != nil {
		t.Fatalf("CreateSession batch: %v", err)
	}
	sessBatchID := mustUUID(t, sessBatch.ID)
	batchItem := findItem(t, sessBatch.Items, pLayered.String(), bNeg.String())
	if _, err := svc.SaveCounts(ctx, tenantID, ownerID, "OWNER", sessBatchID, opname.SaveCountsInput{
		Items: []opname.CountItemInput{{ItemID: batchItem.ID, CountedQty: qty3(1), Reason: "Rusak"}},
	}); err != nil {
		t.Fatalf("SaveCounts batch: %v", err)
	}
	if _, err := svc.SubmitSession(ctx, tenantID, ownerID, "OWNER", sessBatchID); err != nil {
		t.Fatalf("SubmitSession batch: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE product_batches SET remaining_qty = 2 WHERE tenant_id = $1 AND id = $2`, tenantID, bNeg); err != nil {
		t.Fatalf("lower batch remaining: %v", err)
	}
	if _, err := svc.ApproveSession(ctx, tenantID, ownerID, "OWNER", sessBatchID, opname.ApproveInput{}); !errors.Is(err, opname.ErrNegativeStock) {
		t.Fatalf("expected ErrNegativeStock batch, got %v", err)
	}
	if got := batchRemaining(t, pool, tenantID, bNeg); got != 2 {
		t.Fatalf("expected batch remaining tetap 2, got %v", got)
	}
	if got := productStock(t, pool, tenantID, pLayered); got != 5 {
		t.Fatalf("expected stok produk tetap 5 (rollback penuh), got %v", got)
	}
	if got := locationLastOpname(t, pool, tenantID, locBatchID); got.Valid {
		t.Fatalf("last_opname_at tidak boleh terisi saat approve batch gagal")
	}
	assertSessionStatus(t, pool, tenantID, sessBatchID, opname.StatusWaitingReview)
	assertMovementCount(t, pool, tenantID, sessBatchID, 0)
}

func assertSessionStatus(t *testing.T, pool *pgxpool.Pool, tenantID, sessionID pgtype.UUID, want string) {
	t.Helper()
	var status string
	if err := pool.QueryRow(context.Background(),
		`SELECT status FROM opname_sessions WHERE tenant_id = $1 AND id = $2`,
		tenantID, sessionID).Scan(&status); err != nil {
		t.Fatalf("query session status: %v", err)
	}
	if status != want {
		t.Fatalf("expected status %q, got %q", want, status)
	}
}

func assertMovementCount(t *testing.T, pool *pgxpool.Pool, tenantID, sessionID pgtype.UUID, want int) {
	t.Helper()
	var count int
	if err := pool.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM stock_movements WHERE tenant_id = $1 AND reference_id = $2`,
		tenantID, sessionID).Scan(&count); err != nil {
		t.Fatalf("count movements: %v", err)
	}
	if count != want {
		t.Fatalf("expected %d movements, got %d", want, count)
	}
}

package opname

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db/sqlc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Service manages 2-layer storage locations and per-rack stock opname sessions.
type Service struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

// NewService creates an opname Service backed by pool.
func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, queries: sqlc.New(pool)}
}

func uuidStr(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}
	return u.String()
}

func timePtr(ts pgtype.Timestamptz) *string {
	if !ts.Valid {
		return nil
	}
	s := ts.Time.UTC().Format(time.RFC3339)
	return &s
}

func timeStr(ts pgtype.Timestamptz) string {
	if !ts.Valid {
		return ""
	}
	return ts.Time.UTC().Format(time.RFC3339)
}

func roundQty3(v float64) float64 {
	return math.Round(v*1000) / 1000
}

func daysSince(ts pgtype.Timestamptz) *int {
	if !ts.Valid {
		return nil
	}
	days := int(time.Since(ts.Time).Hours() / 24)
	if days < 0 {
		days = 0
	}
	return &days
}

func layerLetter(idx int) string {
	if idx < 26 {
		return string(rune('A' + idx))
	}
	return fmt.Sprintf("L%d", idx+1)
}

func buildLayerLabel(idx int, expiry pgtype.Date) string {
	label := "Lapis " + layerLetter(idx)
	if expiry.Valid {
		label += " · Exp " + expiry.Time.Format("01/06")
	}
	return label
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// ListLocations returns areas (Lapisan 1) with their locations (Lapisan 2),
// ordered for the daily cycle-count agenda (NULL/oldest last_opname_at first).
func (s *Service) ListLocations(ctx context.Context, tenantID pgtype.UUID) ([]AreaDTO, error) {
	areas, err := s.queries.ListStorageAreasByTenant(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list storage areas: %w", err)
	}
	locs, err := s.queries.ListStorageLocationsByTenant(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("list storage locations: %w", err)
	}
	byArea := make(map[string][]LocationDTO, len(areas))
	for _, l := range locs {
		key := uuidStr(l.AreaID)
		byArea[key] = append(byArea[key], locationRowToDTO(l))
	}
	out := make([]AreaDTO, 0, len(areas))
	for _, a := range areas {
		items := byArea[uuidStr(a.ID)]
		if items == nil {
			items = []LocationDTO{}
		}
		out = append(out, AreaDTO{
			ID:        uuidStr(a.ID),
			Name:      a.Name,
			SortOrder: a.SortOrder,
			IsActive:  a.IsActive,
			Locations: items,
		})
	}
	return out, nil
}

func locationRowToDTO(l sqlc.ListStorageLocationsByTenantRow) LocationDTO {
	return LocationDTO{
		ID:              uuidStr(l.ID),
		AreaID:          uuidStr(l.AreaID),
		AreaName:        l.AreaName,
		Code:            l.Code,
		Name:            l.Name,
		SortOrder:       l.SortOrder,
		IsActive:        l.IsActive,
		LastOpnameAt:    timePtr(l.LastOpnameAt),
		DaysSinceOpname: daysSince(l.LastOpnameAt),
		ActiveSessionID: uuidStr(l.ActiveSessionID),
		SKUCount:        l.SkuCount,
	}
}

// CreateArea inserts an Area Utama (Lapisan 1) for the tenant.
func (s *Service) CreateArea(ctx context.Context, tenantID pgtype.UUID, in CreateAreaInput) (AreaDTO, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return AreaDTO{}, fmt.Errorf("%w: nama area wajib diisi", ErrInvalidInput)
	}
	row, err := s.queries.CreateStorageArea(ctx, sqlc.CreateStorageAreaParams{
		TenantID:  tenantID,
		Name:      name,
		SortOrder: in.SortOrder,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) || isUniqueViolation(err) {
			return AreaDTO{}, ErrDuplicateArea
		}
		return AreaDTO{}, fmt.Errorf("create storage area: %w", err)
	}
	return AreaDTO{
		ID:        uuidStr(row.ID),
		Name:      row.Name,
		SortOrder: row.SortOrder,
		IsActive:  row.IsActive,
		Locations: []LocationDTO{},
	}, nil
}

// CreateLocation inserts a Titik Simpan (Lapisan 2) under an existing area.
func (s *Service) CreateLocation(ctx context.Context, tenantID pgtype.UUID, in CreateLocationInput) (LocationDTO, error) {
	areaID, err := db.ParseUUID(strings.TrimSpace(in.AreaID))
	if err != nil {
		return LocationDTO{}, fmt.Errorf("%w: area_id tidak valid", ErrInvalidInput)
	}
	code := strings.TrimSpace(in.Code)
	name := strings.TrimSpace(in.Name)
	if code == "" || name == "" {
		return LocationDTO{}, fmt.Errorf("%w: kode dan nama lokasi wajib diisi", ErrInvalidInput)
	}
	if _, err := s.queries.GetStorageAreaByID(ctx, sqlc.GetStorageAreaByIDParams{ID: areaID, TenantID: tenantID}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return LocationDTO{}, ErrAreaNotFound
		}
		return LocationDTO{}, fmt.Errorf("get storage area: %w", err)
	}
	row, err := s.queries.CreateStorageLocation(ctx, sqlc.CreateStorageLocationParams{
		TenantID:  tenantID,
		AreaID:    areaID,
		Code:      code,
		Name:      name,
		SortOrder: in.SortOrder,
	})
	if err != nil {
		if isUniqueViolation(err) {
			return LocationDTO{}, ErrDuplicateLocation
		}
		return LocationDTO{}, fmt.Errorf("create storage location: %w", err)
	}
	return s.getLocationDTO(ctx, tenantID, row.ID)
}

func (s *Service) getLocationDTO(ctx context.Context, tenantID, locationID pgtype.UUID) (LocationDTO, error) {
	row, err := s.queries.GetStorageLocationByID(ctx, sqlc.GetStorageLocationByIDParams{ID: locationID, TenantID: tenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return LocationDTO{}, ErrLocationNotFound
		}
		return LocationDTO{}, fmt.Errorf("get storage location: %w", err)
	}
	return LocationDTO{
		ID:              uuidStr(row.ID),
		AreaID:          uuidStr(row.AreaID),
		AreaName:        row.AreaName,
		Code:            row.Code,
		Name:            row.Name,
		SortOrder:       row.SortOrder,
		IsActive:        row.IsActive,
		LastOpnameAt:    timePtr(row.LastOpnameAt),
		DaysSinceOpname: daysSince(row.LastOpnameAt),
	}, nil
}

type locationUpdateValues struct {
	code      string
	name      string
	sortOrder int32
	isActive  bool
}

func resolveLocationUpdate(cur sqlc.GetStorageLocationByIDRow, in UpdateLocationInput) (locationUpdateValues, error) {
	v := locationUpdateValues{code: cur.Code, name: cur.Name, sortOrder: cur.SortOrder, isActive: cur.IsActive}
	if in.Code != nil {
		v.code = strings.TrimSpace(*in.Code)
	}
	if in.Name != nil {
		v.name = strings.TrimSpace(*in.Name)
	}
	if in.SortOrder != nil {
		v.sortOrder = *in.SortOrder
	}
	if in.IsActive != nil {
		v.isActive = *in.IsActive
	}
	if v.code == "" || v.name == "" {
		return locationUpdateValues{}, fmt.Errorf("%w: kode dan nama lokasi wajib diisi", ErrInvalidInput)
	}
	return v, nil
}

// UpdateLocation updates a location's metadata (name/code/sort/active).
func (s *Service) UpdateLocation(ctx context.Context, tenantID, locationID pgtype.UUID, in UpdateLocationInput) (LocationDTO, error) {
	cur, err := s.queries.GetStorageLocationByID(ctx, sqlc.GetStorageLocationByIDParams{ID: locationID, TenantID: tenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return LocationDTO{}, ErrLocationNotFound
		}
		return LocationDTO{}, fmt.Errorf("get storage location: %w", err)
	}
	values, err := resolveLocationUpdate(cur, in)
	if err != nil {
		return LocationDTO{}, err
	}
	row, err := s.queries.UpdateStorageLocation(ctx, sqlc.UpdateStorageLocationParams{
		ID:        locationID,
		TenantID:  tenantID,
		Code:      values.code,
		Name:      values.name,
		SortOrder: values.sortOrder,
		IsActive:  values.isActive,
	})
	if err != nil {
		if isUniqueViolation(err) {
			return LocationDTO{}, ErrDuplicateLocation
		}
		return LocationDTO{}, fmt.Errorf("update storage location: %w", err)
	}
	return s.getLocationDTO(ctx, tenantID, row.ID)
}

func parseMoveItemInput(in MoveItemInput) (pgtype.UUID, pgtype.UUID, pgtype.UUID, error) {
	productID, err := db.ParseUUID(strings.TrimSpace(in.ProductID))
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("%w: product_id tidak valid", ErrInvalidInput)
	}
	toLocationID, err := db.ParseUUID(strings.TrimSpace(in.ToLocationID))
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("%w: to_location_id tidak valid", ErrInvalidInput)
	}
	var batchID pgtype.UUID
	if raw := strings.TrimSpace(in.BatchID); raw != "" {
		batchID, err = db.ParseUUID(raw)
		if err != nil {
			return pgtype.UUID{}, pgtype.UUID{}, pgtype.UUID{}, fmt.Errorf("%w: batch_id tidak valid", ErrInvalidInput)
		}
	}
	return productID, batchID, toLocationID, nil
}

// MoveItemLocation moves a product default location or a specific batch layer.
func (s *Service) MoveItemLocation(ctx context.Context, tenantID pgtype.UUID, in MoveItemInput) (MoveItemResult, error) {
	productID, batchID, toLocationID, err := parseMoveItemInput(in)
	if err != nil {
		return MoveItemResult{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return MoveItemResult{}, fmt.Errorf("begin move location: %w", err)
	}
	defer tx.Rollback(ctx)
	q := s.queries.WithTx(tx)

	if err := ensureLocationExists(ctx, q, tenantID, toLocationID); err != nil {
		return MoveItemResult{}, err
	}
	if err := lockProductForMove(ctx, q, tenantID, productID); err != nil {
		return MoveItemResult{}, err
	}
	var res MoveItemResult
	if batchID.Valid {
		res, err = moveBatchLocation(ctx, q, tenantID, productID, batchID, toLocationID)
	} else {
		res, err = moveProductLocation(ctx, q, tenantID, productID, toLocationID)
	}
	if err != nil {
		return MoveItemResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return MoveItemResult{}, fmt.Errorf("commit move location: %w", err)
	}
	return res, nil
}

func ensureLocationExists(ctx context.Context, q *sqlc.Queries, tenantID, locationID pgtype.UUID) error {
	if _, err := q.GetStorageLocationByID(ctx, sqlc.GetStorageLocationByIDParams{ID: locationID, TenantID: tenantID}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrLocationNotFound
		}
		return fmt.Errorf("get target location: %w", err)
	}
	return nil
}

func lockProductForMove(ctx context.Context, q *sqlc.Queries, tenantID, productID pgtype.UUID) error {
	if _, err := q.LockProductByID(ctx, sqlc.LockProductByIDParams{ID: productID, TenantID: tenantID}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrProductNotFound
		}
		return fmt.Errorf("lock product: %w", err)
	}
	return nil
}

func moveProductLocation(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, productID, toLocationID pgtype.UUID,
) (MoveItemResult, error) {
	if _, err := q.UpdateProductLocation(ctx, sqlc.UpdateProductLocationParams{
		ID:         productID,
		TenantID:   tenantID,
		LocationID: toLocationID,
	}); err != nil {
		return MoveItemResult{}, fmt.Errorf("update product location: %w", err)
	}
	if err := q.MoveUnassignedProductBatchesLocation(ctx, sqlc.MoveUnassignedProductBatchesLocationParams{
		TenantID:   tenantID,
		ProductID:  productID,
		LocationID: toLocationID,
	}); err != nil {
		return MoveItemResult{}, fmt.Errorf("move unassigned batches: %w", err)
	}
	return MoveItemResult{ProductID: uuidStr(productID), LocationID: uuidStr(toLocationID)}, nil
}

func moveBatchLocation(
	ctx context.Context,
	q *sqlc.Queries,
	tenantID, productID, batchID, toLocationID pgtype.UUID,
) (MoveItemResult, error) {
	batch, err := q.LockProductBatchByID(ctx, sqlc.LockProductBatchByIDParams{ID: batchID, TenantID: tenantID})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return MoveItemResult{}, ErrBatchNotFound
		}
		return MoveItemResult{}, fmt.Errorf("lock batch: %w", err)
	}
	if batch.ProductID != productID {
		return MoveItemResult{}, ErrBatchNotFound
	}
	if _, err := q.UpdateProductBatchLocation(ctx, sqlc.UpdateProductBatchLocationParams{
		ID:         batchID,
		TenantID:   tenantID,
		LocationID: toLocationID,
	}); err != nil {
		return MoveItemResult{}, fmt.Errorf("update batch location: %w", err)
	}
	return MoveItemResult{
		ProductID:  uuidStr(productID),
		BatchID:    uuidStr(batchID),
		LocationID: uuidStr(toLocationID),
	}, nil
}

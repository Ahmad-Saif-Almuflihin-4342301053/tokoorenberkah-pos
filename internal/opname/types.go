package opname

import "errors"

// Status sesi opname per rak.
const (
	StatusDraft         = "DRAFT"
	StatusWaitingReview = "MENUNGGU_REVIEW"
	StatusNeedsRecount  = "NEEDS_RECOUNT"
	StatusApproved      = "APPROVED"
)

// Error sentinel domain opname/lokasi.
var (
	ErrAreaNotFound      = errors.New("area utama tidak ditemukan")
	ErrLocationNotFound  = errors.New("lokasi tidak ditemukan")
	ErrProductNotFound   = errors.New("barang tidak ditemukan")
	ErrBatchNotFound     = errors.New("batch tidak ditemukan")
	ErrSessionNotFound   = errors.New("sesi opname tidak ditemukan")
	ErrItemNotFound      = errors.New("item opname tidak ditemukan")
	ErrDuplicateArea     = errors.New("nama area utama sudah dipakai")
	ErrDuplicateLocation = errors.New("kode lokasi sudah dipakai")
	ErrActiveSession     = errors.New("masih ada sesi opname aktif untuk lokasi ini")
	ErrInvalidState      = errors.New("status sesi opname tidak mengizinkan aksi ini")
	ErrIncompleteCount   = errors.New("semua item wajib dihitung sebelum dikirim untuk review")
	ErrNegativeStock     = errors.New("penyesuaian opname membuat stok menjadi negatif")
	ErrInvalidInput      = errors.New("input tidak valid")
	ErrForbidden         = errors.New("role Anda tidak memiliki izin untuk aksi ini")
)

// LocationDTO represents one Titik Simpan (Lapisan 2) under an Area Utama.
type LocationDTO struct {
	ID              string  `json:"id"`
	AreaID          string  `json:"area_id"`
	AreaName        string  `json:"area_name"`
	Code            string  `json:"code"`
	Name            string  `json:"name"`
	SortOrder       int32   `json:"sort_order"`
	IsActive        bool    `json:"is_active"`
	LastOpnameAt    *string `json:"last_opname_at"`
	DaysSinceOpname *int    `json:"days_since_opname"`
	ActiveSessionID string  `json:"active_session_id,omitempty"`
	SKUCount        int64   `json:"sku_count"`
}

// AreaDTO represents an Area Utama (Lapisan 1) grouped with its locations.
type AreaDTO struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	SortOrder int32         `json:"sort_order"`
	IsActive  bool          `json:"is_active"`
	Locations []LocationDTO `json:"locations"`
}

// CreateAreaInput is the payload for POST /api/v1/locations/areas.
type CreateAreaInput struct {
	Name      string `json:"name"`
	SortOrder int32  `json:"sort_order"`
}

// CreateLocationInput is the payload for POST /api/v1/locations.
type CreateLocationInput struct {
	AreaID    string `json:"area_id"`
	Code      string `json:"code"`
	Name      string `json:"name"`
	SortOrder int32  `json:"sort_order"`
}

// UpdateLocationInput is the payload for PATCH /api/v1/locations/{id}.
type UpdateLocationInput struct {
	Name      *string `json:"name,omitempty"`
	Code      *string `json:"code,omitempty"`
	SortOrder *int32  `json:"sort_order,omitempty"`
	IsActive  *bool   `json:"is_active,omitempty"`
}

// MoveItemInput moves a product (or one batch layer) to another location.
type MoveItemInput struct {
	ProductID    string `json:"product_id"`
	BatchID      string `json:"batch_id,omitempty"`
	ToLocationID string `json:"to_location_id"`
}

// MoveItemResult reports where the product/batch ended up.
type MoveItemResult struct {
	ProductID  string `json:"product_id"`
	BatchID    string `json:"batch_id,omitempty"`
	LocationID string `json:"location_id"`
}

// ProgressDTO tracks how many items have been counted in a session.
type ProgressDTO struct {
	Counted int64 `json:"counted"`
	Total   int64 `json:"total"`
}

// SessionSummaryDTO is the header view of an opname session.
type SessionSummaryDTO struct {
	ID            string      `json:"id"`
	LocationID    string      `json:"location_id"`
	LocationCode  string      `json:"location_code"`
	LocationName  string      `json:"location_name"`
	AreaName      string      `json:"area_name"`
	Status        string      `json:"status"`
	Note          string      `json:"note,omitempty"`
	CreatedByName string      `json:"created_by_name,omitempty"`
	SubmittedAt   *string     `json:"submitted_at"`
	ReviewedAt    *string     `json:"reviewed_at"`
	ReviewNote    string      `json:"review_note,omitempty"`
	Progress      ProgressDTO `json:"progress"`
	CreatedAt     string      `json:"created_at"`
}

// ItemDTO represents one stock layer (or product-level row) in an opname session.
// SystemQty, Delta, UnitCost, and ValueDelta are nil (omitted from JSON) for
// blind-count actors without can_approve_opname/can_view_cost_and_profit.
type ItemDTO struct {
	ID          string   `json:"id"`
	ProductID   string   `json:"product_id"`
	ProductName string   `json:"product_name"`
	BaseUnit    string   `json:"base_unit"`
	BatchID     string   `json:"batch_id,omitempty"`
	LayerLabel  string   `json:"layer_label"`
	CountedQty  *float64 `json:"counted_qty"`
	Reason      string   `json:"reason"`

	SystemQty  *float64 `json:"system_qty,omitempty"`
	Delta      *float64 `json:"delta,omitempty"`
	UnitCost   *float64 `json:"unit_cost,omitempty"`
	ValueDelta *float64 `json:"value_delta,omitempty"`

	RecountRequested bool   `json:"recount_requested,omitempty"`
	OwnerNote        string `json:"owner_note,omitempty"`
}

// SessionDetailDTO is a session header plus its items.
type SessionDetailDTO struct {
	SessionSummaryDTO
	Items []ItemDTO `json:"items"`
}

// CreateSessionInput is the payload for POST /api/v1/opname/sessions.
type CreateSessionInput struct {
	LocationID string `json:"location_id"`
	Note       string `json:"note,omitempty"`
}

// CountItemInput is one counted row in PUT /api/v1/opname/sessions/{id}/counts.
type CountItemInput struct {
	ItemID     string   `json:"item_id"`
	CountedQty *float64 `json:"counted_qty"`
	Reason     string   `json:"reason"`
}

// SaveCountsInput is the payload for saving draft/count results.
type SaveCountsInput struct {
	Items []CountItemInput `json:"items"`
}

// RecountInput is the payload for POST /api/v1/opname/sessions/{id}/recount.
type RecountInput struct {
	ItemIDs []string `json:"item_ids"`
	Note    string   `json:"note"`
}

// ApproveInput is the payload for POST /api/v1/opname/sessions/{id}/approve.
type ApproveInput struct {
	Note string `json:"note,omitempty"`
}

// ApproveResult summarizes the approved session and what was adjusted.
type ApproveResult struct {
	Session       SessionDetailDTO `json:"session"`
	AdjustedItems int              `json:"adjusted_items"`
	LastOpnameAt  string           `json:"last_opname_at"`
}

// ListSessionsFilter filters GET /api/v1/opname/sessions.
type ListSessionsFilter struct {
	Status     string
	LocationID string
	Limit      int32
}

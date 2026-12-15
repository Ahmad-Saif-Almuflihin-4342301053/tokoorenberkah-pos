package reports

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db/sqlc"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrInvalidPeriod = errors.New("periode laporan tidak valid")

type SalesMatrixRow struct {
	ProductID   string  `json:"product_id"`
	SKU         string  `json:"sku"`
	Name        string  `json:"name"`
	QtySold     float64 `json:"qty_sold"`
	Revenue     int64   `json:"revenue"`
	TotalHPP    int64   `json:"total_hpp"`
	GrossProfit int64   `json:"gross_profit"`
}

type LowStockItem struct {
	ProductID    string  `json:"product_id"`
	SKU          string  `json:"sku"`
	Name         string  `json:"name"`
	BaseUnit     string  `json:"base_unit"`
	CurrentStock float64 `json:"current_stock"`
	MinStock     float64 `json:"min_stock"`
}

type ExpiringBatchItem struct {
	BatchID      string  `json:"batch_id"`
	ProductID    string  `json:"product_id"`
	SKU          string  `json:"sku"`
	ProductName  string  `json:"product_name"`
	BaseUnit     string  `json:"base_unit"`
	BatchCode    string  `json:"batch_code"`
	ExpiryDate   string  `json:"expiry_date"`
	RemainingQty float64 `json:"remaining_qty"`
}

type WriteOffItem struct {
	ID          string  `json:"id"`
	ProductName string  `json:"product_name"`
	Type        string  `json:"type"`
	Qty         float64 `json:"qty"`
	BaseUnit    string  `json:"base_unit"`
	Reason      string  `json:"reason"`
	BatchCode   string  `json:"batch_code"`
	LossAmount  int64   `json:"loss_amount"`
	CreatedAt   string  `json:"created_at"`
}

type Summary struct {
	Period          string              `json:"period"`
	PeriodLabel     string              `json:"period_label"`
	From            string              `json:"from"`
	To              string              `json:"to"`
	RecordedRevenue int64               `json:"recorded_revenue"`
	CashTotal       int64               `json:"cash_total"`
	QRISTotal       int64               `json:"qris_total"`
	TransferTotal   int64               `json:"transfer_total"`
	ReceivableTotal int64               `json:"receivable_total"`
	TotalHPP        int64               `json:"total_hpp"`
	GrossProfit     int64               `json:"gross_profit"`
	WriteOffLoss    int64               `json:"write_off_loss"`
	NetProfit       int64               `json:"net_profit"`
	PaidCount       int64               `json:"paid_count"`
	UnpaidCount     int64               `json:"unpaid_count"`
	WaitingCount    int64               `json:"waiting_count"`
	VoidCount       int64               `json:"void_count"`
	VoidTotal       int64               `json:"void_total"`
	SalesMatrix     []SalesMatrixRow    `json:"sales_matrix"`
	LowStock        []LowStockItem      `json:"low_stock"`
	ExpiringBatches []ExpiringBatchItem `json:"expiring_batches"`
	WriteOffs       []WriteOffItem      `json:"write_offs"`
}

type Service struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, queries: sqlc.New(pool)}
}

// ResolvePeriod resolves period ('today' | '7d' | '30d' | 'custom') into [start, end) bounds in WIB.
func ResolvePeriod(period, fromStr, toStr string, now time.Time) (start, end time.Time, canonical, label string, err error) {
	loc := time.FixedZone("Asia/Jakarta", 7*60*60)
	y, m, d := now.In(loc).Date()
	todayStart := time.Date(y, m, d, 0, 0, 0, 0, loc)

	switch strings.ToLower(strings.TrimSpace(period)) {
	case "", "today", "hari_ini":
		return todayStart, todayStart.AddDate(0, 0, 1), "today", "Hari Ini", nil
	case "7d":
		return todayStart.AddDate(0, 0, -6), todayStart.AddDate(0, 0, 1), "7d", "7 Hari Terakhir", nil
	case "30d":
		return todayStart.AddDate(0, 0, -29), todayStart.AddDate(0, 0, 1), "30d", "30 Hari Terakhir", nil
	case "custom":
		f, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(fromStr), loc)
		if err != nil {
			return time.Time{}, time.Time{}, "", "", fmt.Errorf("%w: format from harus YYYY-MM-DD", ErrInvalidPeriod)
		}
		t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(toStr), loc)
		if err != nil {
			t = f
		}
		if t.Before(f) {
			return time.Time{}, time.Time{}, "", "", fmt.Errorf("%w: tanggal akhir tidak boleh sebelum tanggal awal", ErrInvalidPeriod)
		}
		return f, t.AddDate(0, 0, 1), "custom", fmt.Sprintf("%s s/d %s", f.Format("2006-01-02"), t.Format("2006-01-02")), nil
	default:
		return time.Time{}, time.Time{}, "", "", fmt.Errorf("%w: gunakan today, 7d, 30d, atau custom", ErrInvalidPeriod)
	}
}

func (s *Service) GetSummary(ctx context.Context, tenantID pgtype.UUID, period, fromStr, toStr string) (Summary, error) {
	start, end, canonical, label, err := ResolvePeriod(period, fromStr, toStr, time.Now())
	if err != nil {
		return Summary{}, err
	}
	fromTS := pgtype.Timestamptz{Time: start, Valid: true}
	toTS := pgtype.Timestamptz{Time: end, Valid: true}

	totals, err := s.queries.ReportOrderTotals(ctx, sqlc.ReportOrderTotalsParams{
		TenantID:    tenantID,
		OrderedAt:   fromTS,
		OrderedAt_2: toTS,
	})
	if err != nil {
		return Summary{}, fmt.Errorf("report order totals: %w", err)
	}

	payRows, err := s.queries.ReportPaymentBreakdown(ctx, sqlc.ReportPaymentBreakdownParams{
		TenantID: tenantID,
		PaidAt:   fromTS,
		PaidAt_2: toTS,
	})
	if err != nil {
		return Summary{}, fmt.Errorf("report payment breakdown: %w", err)
	}
	var cashTotal, qrisTotal, transferTotal int64
	for _, r := range payRows {
		switch r.PaymentMethod {
		case "CASH":
			cashTotal = r.TotalAmount
		case "QRIS":
			qrisTotal = r.TotalAmount
		case "TRANSFER":
			transferTotal = r.TotalAmount
		}
	}

	writeOffLoss, err := s.queries.ReportWriteOffLoss(ctx, sqlc.ReportWriteOffLossParams{
		TenantID:    tenantID,
		CreatedAt:   fromTS,
		CreatedAt_2: toTS,
	})
	if err != nil {
		return Summary{}, fmt.Errorf("report write-off loss: %w", err)
	}

	writeOffRows, err := s.queries.ReportWriteOffs(ctx, sqlc.ReportWriteOffsParams{
		TenantID:    tenantID,
		CreatedAt:   fromTS,
		CreatedAt_2: toTS,
	})
	if err != nil {
		return Summary{}, fmt.Errorf("report write-offs: %w", err)
	}
	writeOffs := make([]WriteOffItem, 0, len(writeOffRows))
	for _, wo := range writeOffRows {
		writeOffs = append(writeOffs, WriteOffItem{
			ID:          wo.ID.String(),
			ProductName: wo.ProductName,
			Type:        wo.Type,
			Qty:         wo.Qty,
			BaseUnit:    wo.BaseUnit,
			Reason:      wo.Reason,
			BatchCode:   wo.BatchCode,
			LossAmount:  wo.LossAmount,
			CreatedAt:   wo.CreatedAt.Time.UTC().Format(time.RFC3339),
		})
	}

	matrixRows, err := s.queries.ReportSalesMatrix(ctx, sqlc.ReportSalesMatrixParams{
		TenantID:    tenantID,
		OrderedAt:   fromTS,
		OrderedAt_2: toTS,
	})
	if err != nil {
		return Summary{}, fmt.Errorf("report sales matrix: %w", err)
	}
	salesMatrix := make([]SalesMatrixRow, 0, len(matrixRows))
	for _, mr := range matrixRows {
		salesMatrix = append(salesMatrix, SalesMatrixRow{
			ProductID:   mr.ProductID.String(),
			SKU:         mr.Sku,
			Name:        mr.Name,
			QtySold:     mr.QtySold,
			Revenue:     mr.Revenue,
			TotalHPP:    mr.TotalHpp,
			GrossProfit: mr.Revenue - mr.TotalHpp,
		})
	}

	lowRows, err := s.queries.ReportLowStockProducts(ctx, tenantID)
	if err != nil {
		return Summary{}, fmt.Errorf("report low stock: %w", err)
	}
	lowStock := make([]LowStockItem, 0, len(lowRows))
	for _, lr := range lowRows {
		lowStock = append(lowStock, LowStockItem{
			ProductID:    lr.ID.String(),
			SKU:          lr.Sku,
			Name:         lr.Name,
			BaseUnit:     lr.BaseUnit,
			CurrentStock: db.FloatFromNumeric(lr.CurrentStock),
			MinStock:     db.FloatFromNumeric(lr.MinStock),
		})
	}

	expRows, err := s.queries.ReportExpiringBatches(ctx, tenantID)
	if err != nil {
		return Summary{}, fmt.Errorf("report expiring batches: %w", err)
	}
	expiring := make([]ExpiringBatchItem, 0, len(expRows))
	for _, er := range expRows {
		expDate := ""
		if er.ExpiryDate.Valid {
			expDate = er.ExpiryDate.Time.Format("2006-01-02")
		}
		expiring = append(expiring, ExpiringBatchItem{
			BatchID:      er.BatchID.String(),
			ProductID:    er.ProductID.String(),
			SKU:          er.Sku,
			ProductName:  er.ProductName,
			BaseUnit:     er.BaseUnit,
			BatchCode:    er.BatchCode,
			ExpiryDate:   expDate,
			RemainingQty: db.FloatFromNumeric(er.RemainingQty),
		})
	}

	grossProfit := totals.RecordedRevenue - totals.TotalHpp
	netProfit := grossProfit - writeOffLoss

	return Summary{
		Period:          canonical,
		PeriodLabel:     label,
		From:            start.Format("2006-01-02"),
		To:              end.AddDate(0, 0, -1).Format("2006-01-02"),
		RecordedRevenue: totals.RecordedRevenue,
		CashTotal:       cashTotal,
		QRISTotal:       qrisTotal,
		TransferTotal:   transferTotal,
		ReceivableTotal: totals.ReceivableTotal,
		TotalHPP:        totals.TotalHpp,
		GrossProfit:     grossProfit,
		WriteOffLoss:    writeOffLoss,
		NetProfit:       netProfit,
		PaidCount:       totals.PaidCount,
		UnpaidCount:     totals.UnpaidCount,
		WaitingCount:    totals.WaitingCount,
		VoidCount:       totals.VoidCount,
		VoidTotal:       totals.VoidTotal,
		SalesMatrix:     salesMatrix,
		LowStock:        lowStock,
		ExpiringBatches: expiring,
		WriteOffs:       writeOffs,
	}, nil
}

func (s *Service) ExportSalesCSV(ctx context.Context, tenantID pgtype.UUID, period, fromStr, toStr string) ([]byte, string, error) {
	summary, err := s.GetSummary(ctx, tenantID, period, fromStr, toStr)
	if err != nil {
		return nil, "", err
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"SKU", "Nama Barang", "Qty Terjual (Satuan Dasar)", "Omzet (Rp)", "HPP (Rp)", "Laba Kotor (Rp)", "Periode"})
	for _, r := range summary.SalesMatrix {
		_ = w.Write([]string{
			r.SKU,
			r.Name,
			strconv.FormatFloat(r.QtySold, 'f', 3, 64),
			strconv.FormatInt(r.Revenue, 10),
			strconv.FormatInt(r.TotalHPP, 10),
			strconv.FormatInt(r.GrossProfit, 10),
			summary.PeriodLabel,
		})
	}
	w.Flush()
	filename := fmt.Sprintf("serambi-barang-%s-%s.csv", summary.Period, time.Now().Format("2006-01-02"))
	return buf.Bytes(), filename, w.Error()
}

func (s *Service) ExportShiftsCSV(ctx context.Context, tenantID pgtype.UUID, period, fromStr, toStr string) ([]byte, string, error) {
	start, end, canonical, _, err := ResolvePeriod(period, fromStr, toStr, time.Now())
	if err != nil {
		return nil, "", err
	}
	shifts, err := s.queries.ReportShiftsInPeriod(ctx, sqlc.ReportShiftsInPeriodParams{
		TenantID:   tenantID,
		OpenedAt:   pgtype.Timestamptz{Time: start, Valid: true},
		OpenedAt_2: pgtype.Timestamptz{Time: end, Valid: true},
	})
	if err != nil {
		return nil, "", fmt.Errorf("report shifts in period: %w", err)
	}

	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"ID Shift", "PIC", "Status", "Dibuka", "Ditutup", "Modal Awal", "Tunai Masuk", "QRIS Masuk", "Kas Keluar", "Ekspektasi Kas", "Setoran Fisik", "Selisih"})
	for _, sh := range shifts {
		shUUID := pgtype.UUID{Bytes: sh.ID.Bytes, Valid: true}
		cashIn, _ := s.queries.SumShiftCashSales(ctx, sqlc.SumShiftCashSalesParams{TenantID: tenantID, CashShiftID: shUUID})
		qrisIn, _ := s.queries.SumShiftQrisSales(ctx, sqlc.SumShiftQrisSalesParams{TenantID: tenantID, CashShiftID: shUUID})
		mvs, _ := s.queries.ListCashMovementsByShift(ctx, sqlc.ListCashMovementsByShiftParams{TenantID: tenantID, ShiftID: sh.ID})
		var cashOut int64
		for _, m := range mvs {
			cashOut += m.Amount
		}
		expected := sh.OpeningCash + cashIn - cashOut
		if sh.Status == "CLOSED" {
			expected = sh.ExpectedCash
		}
		closedAt := ""
		if sh.ClosedAt.Valid {
			closedAt = sh.ClosedAt.Time.UTC().Format(time.RFC3339)
		}
		actualStr := ""
		if sh.ActualCash.Valid {
			actualStr = strconv.FormatInt(sh.ActualCash.Int64, 10)
		}
		varStr := ""
		if sh.Variance.Valid {
			varStr = strconv.FormatInt(sh.Variance.Int64, 10)
		}
		_ = w.Write([]string{
			sh.ID.String(),
			sh.PicName,
			sh.Status,
			sh.OpenedAt.Time.UTC().Format(time.RFC3339),
			closedAt,
			strconv.FormatInt(sh.OpeningCash, 10),
			strconv.FormatInt(cashIn, 10),
			strconv.FormatInt(qrisIn, 10),
			strconv.FormatInt(cashOut, 10),
			strconv.FormatInt(expected, 10),
			actualStr,
			varStr,
		})
	}
	w.Flush()
	filename := fmt.Sprintf("serambi-shift-laci-%s-%s.csv", canonical, time.Now().Format("2006-01-02"))
	return buf.Bytes(), filename, w.Error()
}

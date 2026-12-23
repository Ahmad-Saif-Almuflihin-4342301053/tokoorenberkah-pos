package httpx

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandlePrinterLog(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	payload := `{"event":"print_error","level":"error","mode":"bluetooth","error_name":"NotFoundError","message":"Printer tidak ditemukan","device":"RPP02"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/printer-logs", strings.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	handlePrinterLog(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d", rec.Code)
	}
	got := buf.String()
	for _, want := range []string{"bluetooth printer log", "event=print_error", "mode=bluetooth", "error_name=NotFoundError", "RPP02"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected log to contain %q, got %q", want, got)
		}
	}
}

func TestHandlePrinterLogRejectsOversized(t *testing.T) {
	big := `{"message":"` + strings.Repeat("a", maxPrinterLogBytes+100) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/printer-logs", strings.NewReader(big))
	rec := httptest.NewRecorder()

	handlePrinterLog(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413, got %d", rec.Code)
	}
}

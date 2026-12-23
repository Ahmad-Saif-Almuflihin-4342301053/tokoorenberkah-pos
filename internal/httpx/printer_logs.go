package httpx

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
)

const maxPrinterLogBytes = 4096

type printerLogPayload struct {
	Event     string `json:"event"`
	Level     string `json:"level"`
	Mode      string `json:"mode"`
	Message   string `json:"message"`
	ErrorName string `json:"error_name"`
	Device    string `json:"device"`
	UserAgent string `json:"user_agent"`
	Details   string `json:"details"`
}

func truncateLogField(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

// handlePrinterLog writes client-side Bluetooth/Serial/RawBT printer diagnostics
// to stdout via slog so they can be inspected with `docker logs`.
func handlePrinterLog(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxPrinterLogBytes+1))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if len(body) > maxPrinterLogBytes {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}

	var p printerLogPayload
	if err := json.Unmarshal(body, &p); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	attrs := []any{
		"event", truncateLogField(p.Event, 64),
		"mode", truncateLogField(p.Mode, 24),
		"error_name", truncateLogField(p.ErrorName, 64),
		"device", truncateLogField(p.Device, 80),
		"message", truncateLogField(p.Message, 300),
		"details", truncateLogField(p.Details, 400),
		"user_agent", truncateLogField(p.UserAgent, 180),
	}

	level := strings.ToLower(strings.TrimSpace(p.Level))
	if level == "error" || level == "warn" {
		slog.Warn("bluetooth printer log", attrs...)
	} else {
		slog.Info("bluetooth printer log", attrs...)
	}

	w.WriteHeader(http.StatusNoContent)
}

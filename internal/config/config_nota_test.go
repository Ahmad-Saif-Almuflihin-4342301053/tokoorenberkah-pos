package config

import "testing"

func TestLoad_NotaAIDefaults(t *testing.T) {
	t.Setenv("NOTA_AI_ENABLED", "")
	t.Setenv("DAHONO_API_KEY", "")
	t.Setenv("DAHONO_API_URL", "")
	t.Setenv("NOTA_AI_PRIMARY_MODEL", "")
	t.Setenv("NOTA_AI_FALLBACK_MODEL", "")
	t.Setenv("NOTA_AI_TIMEOUT_SEC", "")

	cfg := Load()
	if cfg.NotaAIEnabled {
		t.Fatalf("expected NotaAIEnabled default false")
	}
	if cfg.DahonoAPIURL != "https://gateway.dahono.com/v1/chat/completions" {
		t.Fatalf("unexpected default DahonoAPIURL: %s", cfg.DahonoAPIURL)
	}
	if cfg.NotaAIPrimaryModel != "dahono/mimo-v2.6-pro" {
		t.Fatalf("unexpected default primary model: %s", cfg.NotaAIPrimaryModel)
	}
	if cfg.NotaAIFallbackModel != "dahono/kimi-k2.8" {
		t.Fatalf("unexpected default fallback model: %s", cfg.NotaAIFallbackModel)
	}
	if cfg.NotaAITimeoutSec != 90 {
		t.Fatalf("unexpected default timeout: %d", cfg.NotaAITimeoutSec)
	}
}

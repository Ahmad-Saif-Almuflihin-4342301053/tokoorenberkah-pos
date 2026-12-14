package config

import "testing"

func TestLoadFeatureGatesDefaultOff(t *testing.T) {
	gates := loadFeatureGates()
	if gates != (FeatureGates{}) {
		t.Fatalf("expected all feature gates off by default, got %+v", gates)
	}
}

func TestLoadFeatureGatesFromEnv(t *testing.T) {
	t.Setenv("FEATURE_QRIS_DYNAMIC", "true")
	t.Setenv("FEATURE_GEOFENCING", "1")
	t.Setenv("FEATURE_TELEGRAM_ALERT", "not-a-bool")
	t.Setenv("FEATURE_AUDIT_GATE", "TRUE")

	gates := loadFeatureGates()
	if !gates.QRISDynamic || !gates.Geofencing || !gates.AuditGate {
		t.Fatalf("expected enabled gates to be parsed, got %+v", gates)
	}
	if gates.TelegramAlert || gates.BatchExpiry {
		t.Fatalf("invalid/unset gates must stay off, got %+v", gates)
	}
}

func TestEnvHelpers(t *testing.T) {
	t.Setenv("CFG_TEST_STR", "  value  ")
	if got := envOrDefault("CFG_TEST_STR", "fallback"); got != "value" {
		t.Fatalf("envOrDefault = %q, want value", got)
	}
	if got := envOrDefault("CFG_TEST_MISSING", "fallback"); got != "fallback" {
		t.Fatalf("envOrDefault missing = %q, want fallback", got)
	}
	if got := envBool("CFG_TEST_MISSING", true); !got {
		t.Fatal("envBool missing should honour default true")
	}

	t.Setenv("CFG_TEST_INT", "-3")
	if got := envPositiveInt("CFG_TEST_INT", 14); got != 14 {
		t.Fatalf("envPositiveInt negative = %d, want 14", got)
	}
	t.Setenv("CFG_TEST_INT", "7")
	if got := envPositiveInt("CFG_TEST_INT", 14); got != 7 {
		t.Fatalf("envPositiveInt = %d, want 7", got)
	}
}

func TestSplitOrigins(t *testing.T) {
	got := splitOrigins(" https://a.test , ,https://b.test ")
	if len(got) != 2 || got[0] != "https://a.test" || got[1] != "https://b.test" {
		t.Fatalf("unexpected origins: %#v", got)
	}
	if len(splitOrigins("")) != 0 {
		t.Fatalf("empty input must yield no origins")
	}
}

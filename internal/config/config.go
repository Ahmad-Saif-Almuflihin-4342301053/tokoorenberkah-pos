package config

import (
	"os"
	"strconv"
	"strings"
)

// FeatureGates toggles non-core capabilities. Every gate defaults to false
// (fail-open) so core POS flows never depend on an unimplemented feature.
type FeatureGates struct {
	QRISDynamic   bool `json:"qris_dynamic"`
	Geofencing    bool `json:"geofencing"`
	TelegramAlert bool `json:"telegram_alert"`
	AuditGate     bool `json:"audit_gate"`
	BatchExpiry   bool `json:"batch_expiry"`
}

// Config holds runtime settings loaded from environment variables.
type Config struct {
	Port               string
	AppEnv             string
	DatabaseURL        string
	SaasMode           bool
	TrialDays          int
	StorageDriver      string
	LocalStorageDir    string
	S3Endpoint          string
	S3Bucket            string
	S3Region            string
	S3AccessKeyID       string
	S3SecretAccessKey   string
	S3UsePathStyle      bool
	S3PresignTTLSeconds int
	AllowedOrigins     []string
	GoogleClientID     string
	GoogleClientSecret string
	GoogleRedirectURL  string
	DahonoAPIKey        string
	DahonoAPIURL        string
	NotaAIEnabled       bool
	NotaAIPrimaryModel  string
	NotaAIFallbackModel string
	NotaAITimeoutSec    int
	FeatureGates       FeatureGates
}

// Load reads configuration from environment variables with safe development defaults.
func Load() Config {
	return Config{
		Port:               envOrDefault("PORT", "8080"),
		AppEnv:             envOrDefault("APP_ENV", "development"),
		DatabaseURL:        strings.TrimSpace(os.Getenv("DATABASE_URL")),
		SaasMode:           envBool("SAAS_MODE", true),
		TrialDays:          envPositiveInt("TRIAL_DAYS", 14),
		StorageDriver:      envOrDefault("STORAGE_DRIVER", "local"),
		LocalStorageDir:    envOrDefault("LOCAL_STORAGE_DIR", "storage/public"),
		S3Endpoint:          strings.TrimSpace(os.Getenv("S3_ENDPOINT")),
		S3Bucket:            strings.TrimSpace(os.Getenv("S3_BUCKET")),
		S3Region:            envOrDefault("S3_REGION", "us-east-1"),
		S3AccessKeyID:       strings.TrimSpace(os.Getenv("S3_ACCESS_KEY_ID")),
		S3SecretAccessKey:   strings.TrimSpace(os.Getenv("S3_SECRET_ACCESS_KEY")),
		S3UsePathStyle:      envBool("S3_USE_PATH_STYLE", true),
		S3PresignTTLSeconds: envPositiveInt("S3_PRESIGN_TTL_SECONDS", 900),
		AllowedOrigins:     splitOrigins(os.Getenv("ALLOWED_ORIGINS")),
		GoogleClientID:     strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_ID")),
		GoogleClientSecret: strings.TrimSpace(os.Getenv("GOOGLE_CLIENT_SECRET")),
		GoogleRedirectURL:  strings.TrimSpace(os.Getenv("GOOGLE_REDIRECT_URL")),
		DahonoAPIKey:        strings.TrimSpace(os.Getenv("DAHONO_API_KEY")),
		DahonoAPIURL:        envOrDefault("DAHONO_API_URL", "https://gateway.dahono.com/v1/chat/completions"),
		NotaAIEnabled:       envBool("NOTA_AI_ENABLED", false),
		NotaAIPrimaryModel:  envOrDefault("NOTA_AI_PRIMARY_MODEL", "dahono/mimo-v2.6-pro"),
		NotaAIFallbackModel: envOrDefault("NOTA_AI_FALLBACK_MODEL", "dahono/kimi-k2.8"),
		NotaAITimeoutSec:    envPositiveInt("NOTA_AI_TIMEOUT_SEC", 90),
		FeatureGates:       loadFeatureGates(),
	}
}

// loadFeatureGates reads non-core feature toggles; missing/invalid values stay false.
func loadFeatureGates() FeatureGates {
	return FeatureGates{
		QRISDynamic:   envBool("FEATURE_QRIS_DYNAMIC"),
		Geofencing:    envBool("FEATURE_GEOFENCING"),
		TelegramAlert: envBool("FEATURE_TELEGRAM_ALERT"),
		AuditGate:     envBool("FEATURE_AUDIT_GATE"),
		BatchExpiry:   envBool("FEATURE_BATCH_EXPIRY"),
	}
}

// envOrDefault returns the trimmed env value, or def when unset/empty.
func envOrDefault(key, def string) string {
	if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
		return raw
	}
	return def
}

// envBool parses a boolean env var, falling back to the first default (false if omitted).
func envBool(key string, def ...bool) bool {
	fallback := false
	if len(def) > 0 {
		fallback = def[0]
	}
	if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
		if b, err := strconv.ParseBool(raw); err == nil {
			return b
		}
	}
	return fallback
}

// envPositiveInt parses a positive integer env var, falling back to def.
func envPositiveInt(key string, def int) int {
	if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	return def
}

// splitOrigins parses a comma-separated origin allowlist, dropping empty entries.
func splitOrigins(raw string) []string {
	var origins []string
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			origins = append(origins, trimmed)
		}
	}
	return origins
}

// GoogleEnabled reports whether Google OAuth credentials are configured.
func (c Config) GoogleEnabled() bool {
	return c.GoogleClientID != "" && c.GoogleClientSecret != "" && c.GoogleRedirectURL != ""
}

// IsProduction returns true when running in production (e.g. Heroku).
func (c Config) IsProduction() bool {
	return strings.EqualFold(c.AppEnv, "production")
}

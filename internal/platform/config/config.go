// Package config loads process configuration from environment variables.
package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	Env  string // local | preprod | prod
	Port string

	DatabaseURL string

	ClerkSecretKey string

	// AdminAPIKey gates internal/admin's endpoints (X-Admin-Key header,
	// constant-time compared). Deliberately not Clerk-backed — there's no
	// admin-role concept anywhere else in this system. See internal/admin.
	AdminAPIKey string

	// S3-compatible object storage for photos. With no bucket set, local
	// development keeps photos in MediaDir and hosted environments refuse uploads.
	S3Endpoint        string
	S3Region          string
	S3Bucket          string
	S3AccessKeyID     string
	S3SecretAccessKey string
	S3ForcePathStyle  bool
	S3PublicBaseURL   string // public address of the bucket or its CDN; without it photos go through this API
	MediaDir          string

	// FCMServiceAccountJSON is the Firebase service account key that sends push
	// notifications. Without it the API runs normally and sends none.
	FCMServiceAccountJSON string

	SentryDSN       string
	ConfigCatSDKKey string
	MSG91AuthKey    string // configured, unused in v1 (Clerk owns OTP)

	CORSAllowedOrigins []string

	ShutdownTimeout time.Duration
}

func Load() (Config, error) {
	cfg := Config{
		Env:                   getEnv("APP_ENV", "local"),
		Port:                  getEnv("PORT", "8080"),
		DatabaseURL:           os.Getenv("DATABASE_URL"),
		ClerkSecretKey:        os.Getenv("CLERK_SECRET_KEY"),
		AdminAPIKey:           os.Getenv("ADMIN_API_KEY"),
		S3Endpoint:            os.Getenv("S3_ENDPOINT"),
		S3Region:              getEnv("S3_REGION", "us-east-1"),
		S3Bucket:              os.Getenv("S3_BUCKET"),
		S3AccessKeyID:         os.Getenv("S3_ACCESS_KEY_ID"),
		S3SecretAccessKey:     os.Getenv("S3_SECRET_ACCESS_KEY"),
		S3ForcePathStyle:      getEnvBool("S3_FORCE_PATH_STYLE", true),
		S3PublicBaseURL:       os.Getenv("S3_PUBLIC_BASE_URL"),
		MediaDir:              getEnv("MEDIA_DIR", "data/media"),
		FCMServiceAccountJSON: os.Getenv("FCM_SERVICE_ACCOUNT_JSON"),
		SentryDSN:             os.Getenv("SENTRY_DSN"),
		ConfigCatSDKKey:       os.Getenv("CONFIGCAT_SDK_KEY"),
		MSG91AuthKey:          os.Getenv("MSG91_AUTH_KEY"),
		ShutdownTimeout:       15 * time.Second,
	}
	cfg.CORSAllowedOrigins = splitCSV(getEnv("CORS_ALLOWED_ORIGINS", "*"))

	if cfg.DatabaseURL == "" {
		return cfg, fmt.Errorf("DATABASE_URL is required")
	}
	if cfg.ClerkSecretKey == "" {
		return cfg, fmt.Errorf("CLERK_SECRET_KEY is required")
	}
	if cfg.AdminAPIKey == "" {
		return cfg, fmt.Errorf("ADMIN_API_KEY is required")
	}
	if cfg.S3Bucket != "" && (cfg.S3AccessKeyID == "" || cfg.S3SecretAccessKey == "") {
		return cfg, fmt.Errorf("S3_BUCKET is set, so S3_ACCESS_KEY_ID and S3_SECRET_ACCESS_KEY are required")
	}
	return cfg, nil
}

func (c Config) IsLocal() bool { return c.Env == "local" }

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

func splitCSV(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	return out
}

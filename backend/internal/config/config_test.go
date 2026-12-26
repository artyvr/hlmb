package config

import (
	"strings"
	"testing"
	"time"
)

const testSecret = "0123456789abcdef0123456789abcdef"

func TestLoadDefaultsAndValidation(t *testing.T) {
	t.Setenv("MUSICBOX_JWT_SECRET", testSecret)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, want :8080", cfg.HTTPAddr)
	}
	if cfg.DBPort != 5432 {
		t.Errorf("DBPort = %d, want 5432", cfg.DBPort)
	}
	if cfg.ScanInterval != 15*time.Minute {
		t.Errorf("ScanInterval = %v, want 15m", cfg.ScanInterval)
	}
	if cfg.AllowRegistration {
		t.Error("AllowRegistration should default to false")
	}
}

func TestLoadEnvOverrides(t *testing.T) {
	t.Setenv("MUSICBOX_JWT_SECRET", testSecret)
	t.Setenv("MUSICBOX_HTTP_ADDR", ":9000")
	t.Setenv("MUSICBOX_DB_PORT", "5433")
	t.Setenv("MUSICBOX_DB_PASSWORD", "p@ss:word/1")
	t.Setenv("MUSICBOX_SCAN_INTERVAL", "5m")
	t.Setenv("MUSICBOX_ALLOW_REGISTRATION", "true")
	t.Setenv("MUSICBOX_CORS_ORIGINS", "https://a.example, https://b.example")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.HTTPAddr != ":9000" || cfg.DBPort != 5433 || cfg.ScanInterval != 5*time.Minute {
		t.Errorf("unexpected overrides: %+v", cfg)
	}
	if !cfg.AllowRegistration {
		t.Error("AllowRegistration = false, want true")
	}
	if len(cfg.CORSOrigins) != 2 || cfg.CORSOrigins[1] != "https://b.example" {
		t.Errorf("CORSOrigins = %v", cfg.CORSOrigins)
	}
	if got := cfg.DatabaseURL(); !strings.Contains(got, "p%40ss%3Aword%2F1@") {
		t.Errorf("DatabaseURL did not escape password: %s", got)
	}
}

func TestLoadValidationErrors(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{
			name: "short jwt secret",
			env:  map[string]string{"MUSICBOX_JWT_SECRET": "short"},
			want: "MUSICBOX_JWT_SECRET",
		},
		{
			name: "bad db port",
			env:  map[string]string{"MUSICBOX_JWT_SECRET": testSecret, "MUSICBOX_DB_PORT": "abc"},
			want: "MUSICBOX_DB_PORT",
		},
		{
			name: "bad log level",
			env:  map[string]string{"MUSICBOX_JWT_SECRET": testSecret, "MUSICBOX_LOG_LEVEL": "verbose"},
			want: "MUSICBOX_LOG_LEVEL",
		},
		{
			name: "bad scan interval",
			env:  map[string]string{"MUSICBOX_JWT_SECRET": testSecret, "MUSICBOX_SCAN_INTERVAL": "0s"},
			want: "MUSICBOX_SCAN_INTERVAL",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load() error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

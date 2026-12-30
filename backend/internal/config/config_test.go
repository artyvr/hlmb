package config

import (
	"os"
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

func TestDBPoolEnvConfig(t *testing.T) {
	t.Setenv("MUSICBOX_JWT_SECRET", testSecret)
	t.Setenv("MUSICBOX_DB_MAX_CONNS", "48")
	t.Setenv("MUSICBOX_DB_MIN_CONNS", "4")
	t.Setenv("MUSICBOX_DB_MAX_CONN_LIFETIME", "45m")
	t.Setenv("MUSICBOX_DB_MAX_CONN_IDLE_TIME", "10m")
	t.Setenv("MUSICBOX_DB_HEALTH_CHECK_PERIOD", "30s")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load with custom pool env failed: %v", err)
	}
	if cfg.DBMaxConns != 48 || cfg.DBMinConns != 4 || cfg.DBConnMaxLifetime != 45*time.Minute || cfg.DBConnMaxIdleTime != 10*time.Minute || cfg.DBHealthCheckPeriod != 30*time.Second {
		t.Fatalf("unexpected pool config: %+v", cfg)
	}
}

func TestDBPoolValidationErrors(t *testing.T) {
	cases := []struct{ key, val string }{
		{"MUSICBOX_DB_MAX_CONNS", "1"},
		{"MUSICBOX_DB_MAX_CONNS", "500"},
		{"MUSICBOX_DB_MIN_CONNS", "50"}, // exceeds default max 20
		{"MUSICBOX_DB_MIN_CONNS", "-1"},
		{"MUSICBOX_DB_MAX_CONN_LIFETIME", "0s"},
		{"MUSICBOX_DB_MAX_CONN_IDLE_TIME", "-5s"},
		{"MUSICBOX_DB_HEALTH_CHECK_PERIOD", "0s"},
	}
	for _, tc := range cases {
		t.Run(tc.key+"="+tc.val, func(t *testing.T) {
			t.Setenv("MUSICBOX_JWT_SECRET", testSecret)
			t.Setenv(tc.key, tc.val)
			if _, err := Load(); err == nil {
				t.Fatalf("expected validation error for %s=%s", tc.key, tc.val)
			}
		})
	}
}

func TestPProfAddrValidation(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:6060", "localhost:6060", "[::1]:6060"} {
		t.Setenv("MUSICBOX_JWT_SECRET", testSecret)
		t.Setenv("MUSICBOX_PPROF_ADDR", addr)
		if _, err := Load(); err != nil {
			t.Fatalf("expected loopback PProfAddr %q accepted, got %v", addr, err)
		}
	}
	for _, addr := range []string{"0.0.0.0:6060", "192.168.1.10:6060", "::1"} {
		t.Setenv("MUSICBOX_JWT_SECRET", testSecret)
		t.Setenv("MUSICBOX_PPROF_ADDR", addr)
		if _, err := Load(); err == nil {
			t.Fatalf("expected non-loopback or malformed PProfAddr %q rejected", addr)
		}
	}
}

func TestScanRunsRetentionConfig(t *testing.T) {
	t.Setenv("MUSICBOX_JWT_SECRET", testSecret)
	os.Unsetenv("MUSICBOX_SCAN_RUNS_RETENTION_DAYS")
	cfg, err := Load()
	if err != nil || cfg.ScanRunsRetentionDays != 30 {
		t.Fatalf("default ScanRunsRetentionDays want 30, got %d err=%v", cfg.ScanRunsRetentionDays, err)
	}
	t.Setenv("MUSICBOX_SCAN_RUNS_RETENTION_DAYS", "0")
	cfg, err = Load()
	if err != nil || cfg.ScanRunsRetentionDays != 0 {
		t.Fatalf("explicit 0 should be accepted, got %d err=%v", cfg.ScanRunsRetentionDays, err)
	}
	t.Setenv("MUSICBOX_SCAN_RUNS_RETENTION_DAYS", "-1")
	if _, err := Load(); err == nil {
		t.Fatal("negative ScanRunsRetentionDays must fail validation")
	}
}

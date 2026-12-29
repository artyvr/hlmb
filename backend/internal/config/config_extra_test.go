package config

import (
	"net/netip"
	"strings"
	"testing"
	"time"
)

func validBaseConfig() Config {
	return Config{
		HTTPAddr:            ":8080",
		LogLevel:            "info",
		LogFormat:           "json",
		DBHost:              "localhost",
		DBPort:              5432,
		DBUser:              "musicbox",
		DBName:              "musicbox",
		DBSSLMode:           "disable",
		DBMaxConns:          20,
		DBMinConns:          2,
		DBConnMaxLifetime:   30 * time.Minute,
		DBConnMaxIdleTime:   5 * time.Minute,
		DBHealthCheckPeriod: time.Minute,
		JWTSecret:           "0123456789abcdef0123456789abcdef",
		JWTAccessTTL:        15 * time.Minute,
		JWTRefreshTTL:       24 * time.Hour,
		MaxLoginAttempts:    10,
		LoginRateWindow:     15 * time.Minute,
		ScanInterval:        15 * time.Minute,
		MusicPath:           "/music",
		CacheDir:            "./cache",
		StreamTokenTTL:      10 * time.Minute,
		TrustedProxyCIDRs:   splitList(DefaultTrustedProxyCIDRs),

		AuthRateLimitPerMin:     60,
		ScanWorkers:             4,
		ScanBatchSize:           64,
		TranscodeMaxConcurrency: 2,
		TranscodeTimeout:        5 * time.Minute,
		TranscodeCacheMaxMB:     2048,
		TranscodeCacheMaxAge:    168 * time.Hour,
		MaxConcurrentStreams:    64,
		WSMaxClients:            1000,
		HistoryRetentionDays:    365,
	}
}

func TestNewConfigDefaultsFromLoad(t *testing.T) {
	t.Setenv("MUSICBOX_JWT_SECRET", testSecret)
	t.Setenv("MUSICBOX_TRUSTED_PROXY_CIDRS", "")
	t.Setenv("MUSICBOX_STREAM_TOKEN_SECRET", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AuthRateLimitPerMin != 60 || cfg.ScanWorkers != 4 || cfg.ScanBatchSize != 64 {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
	if cfg.TranscodeMaxConcurrency != 2 || cfg.TranscodeTimeout != 5*time.Minute ||
		cfg.TranscodeCacheMaxMB != 2048 || cfg.TranscodeCacheMaxAge != 168*time.Hour {
		t.Errorf("unexpected transcode defaults: %+v", cfg)
	}
	if cfg.MaxConcurrentStreams != 64 || cfg.WSMaxClients != 1000 || cfg.HistoryRetentionDays != 365 {
		t.Errorf("unexpected limits defaults: %+v", cfg)
	}
	if len(cfg.TrustedProxyCIDRs) != 6 || cfg.StreamTokenSecret != cfg.JWTSecret {
		t.Errorf("CIDR defaults or stream token fallback wrong: %+v", cfg)
	}
	if cfg.AdminUsername != "" || cfg.AdminPassword != "" {
		t.Errorf("admin defaults should be empty")
	}
}

func TestConfigValidateNewFields(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*Config)
		want string
	}{
		{"placeholder jwt change_me", func(c *Config) { c.JWTSecret = "0123456789abcdefCHANGE_ME12345678" }, "MUSICBOX_JWT_SECRET"},
		{"placeholder jwt changeme", func(c *Config) { c.JWTSecret = "changeme-0123456789abcdef0123456789" }, "placeholder"},
		{"repeated char jwt", func(c *Config) { c.JWTSecret = strings.Repeat("a", 32) }, "repeated"},
		{"short stream token secret", func(c *Config) { c.StreamTokenSecret = "short" }, "MUSICBOX_STREAM_TOKEN_SECRET"},
		{"placeholder stream token secret", func(c *Config) { c.StreamTokenSecret = "CHANGE_ME_0123456789abcdef0123456789" }, "MUSICBOX_STREAM_TOKEN_SECRET"},
		{"bad CIDR", func(c *Config) { c.TrustedProxyCIDRs = []string{"999.1.1.0/24"} }, "MUSICBOX_TRUSTED_PROXY_CIDRS"},
		{"empty CIDRs", func(c *Config) { c.TrustedProxyCIDRs = []string{} }, "MUSICBOX_TRUSTED_PROXY_CIDRS"},
		{"zero auth rate limit", func(c *Config) { c.AuthRateLimitPerMin = 0 }, "MUSICBOX_AUTH_RATE_LIMIT_PER_MIN"},
		{"scan workers too high", func(c *Config) { c.ScanWorkers = 65 }, "MUSICBOX_SCAN_WORKERS"},
		{"scan workers zero", func(c *Config) { c.ScanWorkers = 0 }, "MUSICBOX_SCAN_WORKERS"},
		{"batch size zero", func(c *Config) { c.ScanBatchSize = 0 }, "MUSICBOX_SCAN_BATCH_SIZE"},
		{"batch size huge", func(c *Config) { c.ScanBatchSize = 1001 }, "MUSICBOX_SCAN_BATCH_SIZE"},
		{"transcode concurrency 0", func(c *Config) { c.TranscodeMaxConcurrency = 0 }, "MUSICBOX_TRANSCODE_MAX_CONCURRENCY"},
		{"transcode timeout 0", func(c *Config) { c.TranscodeTimeout = 0 }, "MUSICBOX_TRANSCODE_TIMEOUT"},
		{"transcode cache MB negative", func(c *Config) { c.TranscodeCacheMaxMB = -1 }, "MUSICBOX_TRANSCODE_CACHE_MAX_MB"},
		{"transcode cache age negative", func(c *Config) { c.TranscodeCacheMaxAge = -1 }, "MUSICBOX_TRANSCODE_CACHE_MAX_AGE"},
		{"max streams 0", func(c *Config) { c.MaxConcurrentStreams = 0 }, "MUSICBOX_MAX_CONCURRENT_STREAMS"},
		{"ws max clients 0", func(c *Config) { c.WSMaxClients = 0 }, "MUSICBOX_WS_MAX_CLIENTS"},
		{"history days negative", func(c *Config) { c.HistoryRetentionDays = -1 }, "MUSICBOX_HISTORY_RETENTION_DAYS"},
		{"only admin username", func(c *Config) { c.AdminUsername = "admin" }, "must both be set"},
		{"only admin password", func(c *Config) { c.AdminPassword = "somepassword123" }, "must both be set"},
		{"bad admin username", func(c *Config) { c.AdminUsername = "a b"; c.AdminPassword = "validpass123" }, "MUSICBOX_ADMIN_USERNAME"},
		{"short admin password", func(c *Config) { c.AdminUsername = "admin"; c.AdminPassword = "short" }, "MUSICBOX_ADMIN_PASSWORD"},
		{"nul admin password", func(c *Config) { c.AdminUsername = "admin"; c.AdminPassword = "validpass\x00123" }, "MUSICBOX_ADMIN_PASSWORD"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validBaseConfig()
			tc.mut(&cfg)
			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() err = %v, want containing %q", err, tc.want)
			}
		})
	}

	// Valid configurations pass.
	okCfg := validBaseConfig()
	okCfg.TrustedProxyCIDRs = []string{"127.0.0.1", "10.0.0.0/8", "2001:db8::1"}
	okCfg.AdminUsername = "admin.user-1"
	okCfg.AdminPassword = "StrongPassword!23"
	okCfg.TranscodeCacheMaxMB = 0
	okCfg.TranscodeCacheMaxAge = 0
	okCfg.HistoryRetentionDays = 0
	if err := okCfg.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}

	// Valid env overrides parse.
	t.Setenv("MUSICBOX_JWT_SECRET", testSecret)
	t.Setenv("MUSICBOX_SCAN_WORKERS", "8")
	t.Setenv("MUSICBOX_TRANSCODE_TIMEOUT", "2m30s")
	t.Setenv("MUSICBOX_HISTORY_RETENTION_DAYS", "0")
	loaded, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.ScanWorkers != 8 || loaded.TranscodeTimeout != 2*time.Minute+30*time.Second || loaded.HistoryRetentionDays != 0 {
		t.Errorf("env overrides not applied: %+v", loaded)
	}
}

func TestParseProxyPrefixesAndWithDefaults(t *testing.T) {
	prefixes, err := ParseProxyPrefixes([]string{" 127.0.0.1 ", "10.0.0.0/8", "::1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(prefixes) != 3 || !prefixes[0].Contains(netip.MustParseAddr("127.0.0.1")) || prefixes[0].Contains(netip.MustParseAddr("127.0.0.2")) {
		t.Fatalf("unexpected prefixes: %v", prefixes)
	}
	if _, err := ParseProxyPrefixes([]string{"not-an-ip"}); err == nil {
		t.Fatal("invalid IP should fail")
	}
	base := Config{JWTSecret: testSecret, TranscodeCacheMaxMB: 0, HistoryRetentionDays: 0}
	d := base.WithDefaults()
	if d.AuthRateLimitPerMin != 60 || d.MaxConcurrentStreams != 64 || d.StreamTokenSecret != testSecret || d.TranscodeCacheMaxMB != 0 {
		t.Errorf("unexpected WithDefaults result: %+v", d)
	}
}

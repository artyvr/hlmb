// Package config loads and validates MusicBox configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// DefaultTrustedProxyCIDRs is the default set of trusted proxy networks (loopback and RFC1918/ULA ranges).
const DefaultTrustedProxyCIDRs = "127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,fc00::/7"

var adminUsernameRE = regexp.MustCompile(`^[a-zA-Z0-9._-]{3,64}$`)

// Config holds all runtime configuration for the backend server.
type Config struct {
	HTTPAddr            string
	LogLevel            string
	LogFormat           string
	DBHost              string
	DBPort              uint16
	DBUser              string
	DBPassword          string
	DBName              string
	DBSSLMode           string
	DBMaxConns          int
	DBMinConns          int
	DBConnMaxLifetime   time.Duration
	DBConnMaxIdleTime   time.Duration
	DBHealthCheckPeriod time.Duration
	JWTSecret           string
	JWTAccessTTL        time.Duration
	JWTRefreshTTL       time.Duration
	MaxLoginAttempts    int
	LoginRateWindow     time.Duration
	AllowRegistration   bool
	ScanInterval        time.Duration
	MusicPath           string
	CacheDir            string
	DownloadsDir        string
	PProfAddr           string
	LogDir              string
	TrustedProxy        bool
	CORSOrigins         []string
	StreamTokenSecret   string
	StreamTokenTTL      time.Duration

	TrustedProxyCIDRs       []string
	AuthRateLimitPerMin     int
	ScanWorkers             int
	ScanBatchSize           int
	ScanFileEventsDisabled  bool
	ScanEventDebounce       time.Duration
	ScanFileProbeTimeout    time.Duration
	TranscodeMaxConcurrency int
	TranscodeTimeout        time.Duration
	TranscodeCacheMaxMB     int
	TranscodeCacheMaxAge    time.Duration
	MaxConcurrentStreams    int
	WSMaxClients            int
	HistoryRetentionDays    int
	ScanRunsRetentionDays   int
	AdminUsername           string
	AdminPassword           string
}

// Load reads configuration from the process environment and validates it.
func Load() (Config, error) {
	cfg := Config{
		HTTPAddr:            getEnv("MUSICBOX_HTTP_ADDR", ":8080"),
		LogLevel:            strings.ToLower(getEnv("MUSICBOX_LOG_LEVEL", "info")),
		LogFormat:           strings.ToLower(getEnv("MUSICBOX_LOG_FORMAT", "json")),
		DBHost:              getEnv("MUSICBOX_DB_HOST", "localhost"),
		DBPort:              5432,
		DBUser:              getEnv("MUSICBOX_DB_USER", "musicbox"),
		DBPassword:          os.Getenv("MUSICBOX_DB_PASSWORD"),
		DBName:              getEnv("MUSICBOX_DB_NAME", "musicbox"),
		DBSSLMode:           getEnv("MUSICBOX_DB_SSLMODE", "disable"),
		DBMaxConns:          20,
		DBMinConns:          2,
		DBConnMaxLifetime:   30 * time.Minute,
		DBConnMaxIdleTime:   5 * time.Minute,
		DBHealthCheckPeriod: time.Minute,
		JWTSecret:           os.Getenv("MUSICBOX_JWT_SECRET"),
		JWTAccessTTL:        15 * time.Minute,
		JWTRefreshTTL:       30 * 24 * time.Hour,
		MaxLoginAttempts:    10,
		LoginRateWindow:     15 * time.Minute,
		AllowRegistration:   getBool("MUSICBOX_ALLOW_REGISTRATION", false),
		ScanInterval:        15 * time.Minute,
		MusicPath:           getEnv("MUSICBOX_MUSIC_PATH", "/music"),
		CacheDir:            getEnv("MUSICBOX_CACHE_DIR", "./cache"),
		DownloadsDir:        getEnv("MUSICBOX_DOWNLOADS_DIR", "./downloads"),
		PProfAddr:           os.Getenv("MUSICBOX_PPROF_ADDR"),
		LogDir:              getEnv("MUSICBOX_LOG_DIR", ""),
		TrustedProxy:        getBool("MUSICBOX_TRUST_PROXY", false),
		CORSOrigins:         splitList(getEnv("MUSICBOX_CORS_ORIGINS", "")),
		StreamTokenSecret:   os.Getenv("MUSICBOX_STREAM_TOKEN_SECRET"),
		StreamTokenTTL:      10 * time.Minute,

		TrustedProxyCIDRs:       splitList(getEnv("MUSICBOX_TRUSTED_PROXY_CIDRS", DefaultTrustedProxyCIDRs)),
		AuthRateLimitPerMin:     60,
		ScanWorkers:             4,
		ScanBatchSize:           64,
		ScanEventDebounce:       time.Second,
		ScanFileProbeTimeout:    20 * time.Second,
		ScanFileEventsDisabled:  !getBool("MUSICBOX_SCAN_FILE_EVENTS", true),
		TranscodeMaxConcurrency: 2,
		TranscodeTimeout:        5 * time.Minute,
		TranscodeCacheMaxMB:     2048,
		TranscodeCacheMaxAge:    168 * time.Hour,
		MaxConcurrentStreams:    64,
		WSMaxClients:            1000,
		HistoryRetentionDays:    365,
		ScanRunsRetentionDays:   30,
		AdminUsername:           os.Getenv("MUSICBOX_ADMIN_USERNAME"),
		AdminPassword:           os.Getenv("MUSICBOX_ADMIN_PASSWORD"),
	}

	if v := os.Getenv("MUSICBOX_DB_PORT"); v != "" {
		port, err := strconv.ParseUint(v, 10, 16)
		if err != nil {
			return cfg, fmt.Errorf("invalid MUSICBOX_DB_PORT %q: %w", v, err)
		}
		cfg.DBPort = uint16(port)
	}

	durationEnvs := []struct {
		key    string
		target *time.Duration
	}{
		{"MUSICBOX_JWT_ACCESS_TTL", &cfg.JWTAccessTTL},
		{"MUSICBOX_JWT_REFRESH_TTL", &cfg.JWTRefreshTTL},
		{"MUSICBOX_LOGIN_RATE_WINDOW", &cfg.LoginRateWindow},
		{"MUSICBOX_STREAM_TOKEN_TTL", &cfg.StreamTokenTTL},
		{"MUSICBOX_TRANSCODE_TIMEOUT", &cfg.TranscodeTimeout},
		{"MUSICBOX_TRANSCODE_CACHE_MAX_AGE", &cfg.TranscodeCacheMaxAge},
		{"MUSICBOX_SCAN_INTERVAL", &cfg.ScanInterval},
		{"MUSICBOX_SCAN_EVENT_DEBOUNCE", &cfg.ScanEventDebounce},
		{"MUSICBOX_SCAN_FILE_TIMEOUT", &cfg.ScanFileProbeTimeout},
		{"MUSICBOX_DB_MAX_CONN_LIFETIME", &cfg.DBConnMaxLifetime},
		{"MUSICBOX_DB_MAX_CONN_IDLE_TIME", &cfg.DBConnMaxIdleTime},
		{"MUSICBOX_DB_HEALTH_CHECK_PERIOD", &cfg.DBHealthCheckPeriod},
	}
	for _, item := range durationEnvs {
		if err := parseDurationEnv(item.key, item.target); err != nil {
			return cfg, err
		}
	}

	intEnvs := []struct {
		key    string
		target *int
	}{
		{"MUSICBOX_MAX_LOGIN_ATTEMPTS", &cfg.MaxLoginAttempts},
		{"MUSICBOX_AUTH_RATE_LIMIT_PER_MIN", &cfg.AuthRateLimitPerMin},
		{"MUSICBOX_SCAN_WORKERS", &cfg.ScanWorkers},
		{"MUSICBOX_SCAN_BATCH_SIZE", &cfg.ScanBatchSize},
		{"MUSICBOX_TRANSCODE_MAX_CONCURRENCY", &cfg.TranscodeMaxConcurrency},
		{"MUSICBOX_TRANSCODE_CACHE_MAX_MB", &cfg.TranscodeCacheMaxMB},
		{"MUSICBOX_MAX_CONCURRENT_STREAMS", &cfg.MaxConcurrentStreams},
		{"MUSICBOX_WS_MAX_CLIENTS", &cfg.WSMaxClients},
		{"MUSICBOX_HISTORY_RETENTION_DAYS", &cfg.HistoryRetentionDays},
		{"MUSICBOX_SCAN_RUNS_RETENTION_DAYS", &cfg.ScanRunsRetentionDays},
		{"MUSICBOX_DB_MAX_CONNS", &cfg.DBMaxConns},
		{"MUSICBOX_DB_MIN_CONNS", &cfg.DBMinConns},
	}
	for _, item := range intEnvs {
		if err := parseIntEnv(item.key, item.target); err != nil {
			return cfg, err
		}
	}

	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	if cfg.StreamTokenSecret == "" {
		cfg.StreamTokenSecret = cfg.JWTSecret
	}
	return cfg, nil
}

// WithDefaults fills zero-valued fields whose valid range excludes zero.
// It is used for programmatically constructed Config structs that bypass Load().
// Fields where 0 has an explicit meaning (cache limits, retention days) are left unchanged.
func (c Config) WithDefaults() Config {
	if c.DBMaxConns <= 0 {
		c.DBMaxConns = 20
	}
	if c.DBMinConns < 0 {
		c.DBMinConns = 0
	}
	if c.DBMinConns > c.DBMaxConns {
		c.DBMinConns = c.DBMaxConns
	}
	if c.DBConnMaxLifetime <= 0 {
		c.DBConnMaxLifetime = 30 * time.Minute
	}
	if c.DBConnMaxIdleTime <= 0 {
		c.DBConnMaxIdleTime = 5 * time.Minute
	}
	if c.DBHealthCheckPeriod <= 0 {
		c.DBHealthCheckPeriod = time.Minute
	}
	if c.DownloadsDir == "" {
		c.DownloadsDir = "./downloads"
	}
	if c.StreamTokenSecret == "" {
		c.StreamTokenSecret = c.JWTSecret
	}
	if c.JWTAccessTTL <= 0 {
		c.JWTAccessTTL = 15 * time.Minute
	}
	if c.JWTRefreshTTL <= 0 {
		c.JWTRefreshTTL = 30 * 24 * time.Hour
	}
	if c.MaxLoginAttempts <= 0 {
		c.MaxLoginAttempts = 10
	}
	if c.LoginRateWindow <= 0 {
		c.LoginRateWindow = 15 * time.Minute
	}
	if c.StreamTokenTTL <= 0 {
		c.StreamTokenTTL = 10 * time.Minute
	}
	if c.ScanInterval <= 0 {
		c.ScanInterval = 15 * time.Minute
	}
	if c.TrustedProxyCIDRs == nil {
		c.TrustedProxyCIDRs = splitList(DefaultTrustedProxyCIDRs)
	}
	if c.AuthRateLimitPerMin == 0 {
		c.AuthRateLimitPerMin = 60
	}
	if c.ScanWorkers <= 0 {
		c.ScanWorkers = 4
	}
	if c.ScanBatchSize <= 0 {
		c.ScanBatchSize = 64
	}
	if c.ScanEventDebounce <= 0 {
		c.ScanEventDebounce = time.Second
	}
	if c.ScanFileProbeTimeout <= 0 {
		c.ScanFileProbeTimeout = 20 * time.Second
	}
	if c.TranscodeMaxConcurrency <= 0 {
		c.TranscodeMaxConcurrency = 2
	}
	if c.TranscodeTimeout <= 0 {
		c.TranscodeTimeout = 5 * time.Minute
	}
	if c.MaxConcurrentStreams <= 0 {
		c.MaxConcurrentStreams = 64
	}
	if c.WSMaxClients <= 0 {
		c.WSMaxClients = 1000
	}
	return c
}

// ParseProxyPrefixes parses TrustedProxyCIDRs entries (CIDR notation or bare IP addresses).
func ParseProxyPrefixes(entries []string) ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(entries))
	for _, raw := range entries {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if strings.Contains(s, "/") {
			p, err := netip.ParsePrefix(s)
			if err != nil {
				return nil, fmt.Errorf("invalid CIDR %q: %w", s, err)
			}
			out = append(out, p.Masked())
			continue
		}
		addr, err := netip.ParseAddr(s)
		if err != nil {
			return nil, fmt.Errorf("invalid IP or CIDR %q: %w", s, err)
		}
		out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
	}
	if len(out) == 0 {
		return nil, errors.New("MUSICBOX_TRUSTED_PROXY_CIDRS must contain at least one valid CIDR or IP")
	}
	return out, nil
}

func isPlaceholderSecret(s string) bool {
	lower := strings.ToLower(s)
	return strings.Contains(lower, "change_me") || strings.Contains(lower, "changeme")
}

func isRepeatedChar(s string) bool {
	runes := []rune(s)
	if len(runes) == 0 {
		return true
	}
	for _, r := range runes[1:] {
		if r != runes[0] {
			return false
		}
	}
	return true
}

// Validate checks configuration invariants.
func (c Config) Validate() error {
	var errs []error

	if c.HTTPAddr == "" {
		errs = append(errs, errors.New("MUSICBOX_HTTP_ADDR must not be empty"))
	}
	if c.DBHost == "" || c.DBUser == "" || c.DBName == "" {
		errs = append(errs, errors.New("database host, user and name must be set"))
	}
	if c.DBMaxConns < 2 || c.DBMaxConns > 200 {
		errs = append(errs, errors.New("MUSICBOX_DB_MAX_CONNS must be between 2 and 200"))
	}
	if c.DBMinConns < 0 || c.DBMinConns > c.DBMaxConns {
		errs = append(errs, errors.New("MUSICBOX_DB_MIN_CONNS must be between 0 and MUSICBOX_DB_MAX_CONNS"))
	}
	if c.DBConnMaxLifetime <= 0 || c.DBConnMaxIdleTime <= 0 || c.DBHealthCheckPeriod <= 0 {
		errs = append(errs, errors.New("MUSICBOX DB connection lifetime, idle time and health check period must be positive"))
	}
	if c.DBPort == 0 {
		errs = append(errs, errors.New("MUSICBOX_DB_PORT must be between 1 and 65535"))
	}
	if len(c.JWTSecret) < 32 {
		errs = append(errs, errors.New("MUSICBOX_JWT_SECRET must be at least 32 characters"))
	} else {
		if isPlaceholderSecret(c.JWTSecret) {
			errs = append(errs, errors.New("MUSICBOX_JWT_SECRET must not contain placeholder values (change_me/changeme)"))
		}
		if isRepeatedChar(c.JWTSecret) {
			errs = append(errs, errors.New("MUSICBOX_JWT_SECRET must not consist of a single repeated character"))
		}
	}
	if c.StreamTokenSecret != "" {
		if len(c.StreamTokenSecret) < 32 {
			errs = append(errs, errors.New("MUSICBOX_STREAM_TOKEN_SECRET must be at least 32 characters when set"))
		}
		if isPlaceholderSecret(c.StreamTokenSecret) {
			errs = append(errs, errors.New("MUSICBOX_STREAM_TOKEN_SECRET must not contain placeholder values (change_me/changeme)"))
		}
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("invalid MUSICBOX_LOG_LEVEL %q", c.LogLevel))
	}
	switch c.LogFormat {
	case "json", "text":
	default:
		errs = append(errs, fmt.Errorf("invalid MUSICBOX_LOG_FORMAT %q", c.LogFormat))
	}
	if c.ScanInterval <= 0 {
		errs = append(errs, errors.New("MUSICBOX_SCAN_INTERVAL must be positive"))
	}
	if c.JWTAccessTTL <= 0 || c.JWTAccessTTL > 24*time.Hour {
		errs = append(errs, errors.New("MUSICBOX_JWT_ACCESS_TTL must be between 1s and 24h"))
	}
	if c.JWTRefreshTTL <= c.JWTAccessTTL {
		errs = append(errs, errors.New("MUSICBOX_JWT_REFRESH_TTL must be greater than access TTL"))
	}
	if c.MaxLoginAttempts <= 0 {
		errs = append(errs, errors.New("MUSICBOX_MAX_LOGIN_ATTEMPTS must be positive"))
	}
	if c.LoginRateWindow <= 0 {
		errs = append(errs, errors.New("MUSICBOX_LOGIN_RATE_WINDOW must be positive"))
	}
	if c.StreamTokenTTL <= 0 {
		errs = append(errs, errors.New("MUSICBOX_STREAM_TOKEN_TTL must be positive"))
	}
	if c.PProfAddr != "" {
		host, _, err := net.SplitHostPort(c.PProfAddr)
		if err != nil {
			errs = append(errs, fmt.Errorf("MUSICBOX_PPROF_ADDR must be host:port: %w", err))
		} else {
			isLoopback := strings.EqualFold(host, "localhost")
			if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
				isLoopback = true
			}
			if !isLoopback {
				errs = append(errs, errors.New("MUSICBOX_PPROF_ADDR must bind to a loopback host (127.0.0.1, ::1 or localhost), never public interfaces"))
			}
		}
	}
	if c.MusicPath == "" || c.CacheDir == "" {
		errs = append(errs, errors.New("music path and cache dir must be set"))
	}

	if _, err := ParseProxyPrefixes(c.TrustedProxyCIDRs); err != nil {
		errs = append(errs, fmt.Errorf("invalid MUSICBOX_TRUSTED_PROXY_CIDRS: %w", err))
	}
	if c.AuthRateLimitPerMin <= 0 {
		errs = append(errs, errors.New("MUSICBOX_AUTH_RATE_LIMIT_PER_MIN must be positive"))
	}
	if c.ScanWorkers < 1 || c.ScanWorkers > 64 {
		errs = append(errs, errors.New("MUSICBOX_SCAN_WORKERS must be between 1 and 64"))
	}
	if c.ScanBatchSize < 1 || c.ScanBatchSize > 1000 {
		errs = append(errs, errors.New("MUSICBOX_SCAN_BATCH_SIZE must be between 1 and 1000"))
	}
	if c.TranscodeMaxConcurrency < 1 || c.TranscodeMaxConcurrency > 32 {
		errs = append(errs, errors.New("MUSICBOX_TRANSCODE_MAX_CONCURRENCY must be between 1 and 32"))
	}
	if c.TranscodeTimeout <= 0 {
		errs = append(errs, errors.New("MUSICBOX_TRANSCODE_TIMEOUT must be positive"))
	}
	if c.TranscodeCacheMaxMB < 0 {
		errs = append(errs, errors.New("MUSICBOX_TRANSCODE_CACHE_MAX_MB must be >= 0"))
	}
	if c.TranscodeCacheMaxAge < 0 {
		errs = append(errs, errors.New("MUSICBOX_TRANSCODE_CACHE_MAX_AGE must be >= 0"))
	}
	if c.MaxConcurrentStreams <= 0 {
		errs = append(errs, errors.New("MUSICBOX_MAX_CONCURRENT_STREAMS must be positive"))
	}
	if c.WSMaxClients <= 0 {
		errs = append(errs, errors.New("MUSICBOX_WS_MAX_CLIENTS must be positive"))
	}
	if c.HistoryRetentionDays < 0 {
		errs = append(errs, errors.New("MUSICBOX_HISTORY_RETENTION_DAYS must be >= 0"))
	}
	if c.ScanRunsRetentionDays < 0 {
		errs = append(errs, errors.New("MUSICBOX_SCAN_RUNS_RETENTION_DAYS must be >= 0"))
	}
	if c.ScanEventDebounce < 0 {
		errs = append(errs, errors.New("MUSICBOX_SCAN_EVENT_DEBOUNCE must be >= 0"))
	}
	if c.ScanFileProbeTimeout < 0 {
		errs = append(errs, errors.New("MUSICBOX_SCAN_FILE_TIMEOUT must be >= 0"))
	}

	if (c.AdminUsername == "") != (c.AdminPassword == "") {
		errs = append(errs, errors.New("MUSICBOX_ADMIN_USERNAME and MUSICBOX_ADMIN_PASSWORD must both be set or both be empty"))
	}
	if c.AdminUsername != "" {
		if !adminUsernameRE.MatchString(c.AdminUsername) {
			errs = append(errs, errors.New("MUSICBOX_ADMIN_USERNAME must be 3-64 characters matching [a-zA-Z0-9._-]+"))
		}
		pwRunes := utf8.RuneCountInString(c.AdminPassword)
		if pwRunes < 8 || pwRunes > 256 || strings.ContainsRune(c.AdminPassword, 0) || !utf8.ValidString(c.AdminPassword) {
			errs = append(errs, errors.New("MUSICBOX_ADMIN_PASSWORD must be 8-256 characters without NUL bytes"))
		}
	}

	return errors.Join(errs...)
}

// DatabaseURL returns a libpq/pgx connection string built from config.
func (c Config) DatabaseURL() string {
	return fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=%s",
		c.DBUser, urlEscape(c.DBPassword), c.DBHost, c.DBPort, c.DBName, c.DBSSLMode)
}

func urlEscape(s string) string {
	// Minimal escaping for libpq URL userinfo; replace characters that break URL parsing.
	r := strings.NewReplacer(
		" ", "%20", "@", "%40", ":", "%3A", "/", "%2F", "?", "%3F",
		"#", "%23", "%", "%25", "[", "%5B", "]", "%5D",
	)
	return r.Replace(s)
}

func parseDurationEnv(key string, target *time.Duration) error {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fmt.Errorf("invalid %s %q: %w", key, v, err)
	}
	*target = d
	return nil
}

func parseIntEnv(key string, target *int) error {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fmt.Errorf("invalid %s %q: %w", key, v, err)
	}
	*target = n
	return nil
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

func getBool(key string, fallback bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return b
}

func splitList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

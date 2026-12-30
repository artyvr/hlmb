package httpapi

import "net/http"

func (s *Server) handleAdminSettings(w http.ResponseWriter, _ *http.Request) {
	cidrs := s.Config.TrustedProxyCIDRs
	if cidrs == nil {
		cidrs = []string{}
	}
	cors := s.Config.CORSOrigins
	if cors == nil {
		cors = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"http_addr":                 s.Config.HTTPAddr,
		"log_level":                 s.Config.LogLevel,
		"log_format":                s.Config.LogFormat,
		"db_host":                   s.Config.DBHost,
		"db_port":                   s.Config.DBPort,
		"db_name":                   s.Config.DBName,
		"db_sslmode":                s.Config.DBSSLMode,
		"db_max_conns":              s.Config.DBMaxConns,
		"db_min_conns":              s.Config.DBMinConns,
		"db_max_conn_lifetime":      s.Config.DBConnMaxLifetime.String(),
		"db_max_conn_idle_time":     s.Config.DBConnMaxIdleTime.String(),
		"jwt_access_ttl":            s.Config.JWTAccessTTL.String(),
		"jwt_refresh_ttl":           s.Config.JWTRefreshTTL.String(),
		"max_login_attempts":        s.Config.MaxLoginAttempts,
		"login_rate_window":         s.Config.LoginRateWindow.String(),
		"allow_registration":        s.Config.AllowRegistration,
		"scan_interval":             s.Config.ScanInterval.String(),
		"music_path":                s.Config.MusicPath,
		"cache_dir":                 s.Config.CacheDir,
		"downloads_dir":             s.Config.DownloadsDir,
		"trusted_proxy":             s.Config.TrustedProxy,
		"cors_origins":              cors,
		"stream_token_ttl":          s.Config.StreamTokenTTL.String(),
		"transcoding_enabled":       s.Transcoder != nil,
		"trusted_proxy_cidrs":       cidrs,
		"auth_rate_limit_per_min":   s.Config.AuthRateLimitPerMin,
		"scan_workers":              s.Config.ScanWorkers,
		"scan_batch_size":           s.Config.ScanBatchSize,
		"transcode_max_concurrency": s.Config.TranscodeMaxConcurrency,
		"transcode_timeout":         s.Config.TranscodeTimeout.String(),
		"transcode_cache_max_mb":    s.Config.TranscodeCacheMaxMB,
		"transcode_cache_max_age":   s.Config.TranscodeCacheMaxAge.String(),
		"max_concurrent_streams":    s.Config.MaxConcurrentStreams,
		"ws_max_clients":            s.Config.WSMaxClients,
		"history_retention_days":    s.Config.HistoryRetentionDays,
		"scan_runs_retention_days":  s.Config.ScanRunsRetentionDays,
		"scan_file_events_enabled":  !s.Config.ScanFileEventsDisabled,
		"scan_event_debounce":       s.Config.ScanEventDebounce.String(),
		"scan_file_timeout":         s.Config.ScanFileProbeTimeout.String(),
	})
}

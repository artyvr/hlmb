package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

const clientDownloadsSettingKey = "client_downloads"

var (
	downloadPlatforms = []string{"android", "windows", "linux"}
	// Only package archives allowed for public local download — strict filename without path separators.
	localPackageNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$`)
)

type clientDownloadPlatformLinks struct {
	Platform      string `json:"platform"`
	Title         string `json:"title"`
	VersionLabel  string `json:"version_label"`
	GithubURL     string `json:"github_url"`
	LocalURL      string `json:"local_url"`
	PrimarySource string `json:"primary_source"` // "github" or "local"
	Hint          string `json:"hint"`
}

type clientDownloadPlatformInput struct {
	Platform      string `json:"platform"`
	Title         string `json:"title"`
	VersionLabel  string `json:"version_label"`
	GithubURL     string `json:"github_url"`
	LocalURL      string `json:"local_url"`
	PrimarySource string `json:"primary_source"`
	Hint          string `json:"hint"`
}

type clientDownloadsConfig struct {
	GithubReleasesURL string                        `json:"github_releases_url"`
	Platforms         []clientDownloadPlatformLinks `json:"platforms"`
	UpdatedAt         *time.Time                    `json:"updated_at"`
}

type clientDownloadsUpdateRequest struct {
	GithubReleasesURL string                        `json:"github_releases_url"`
	Platforms         []clientDownloadPlatformInput `json:"platforms"`
}

func defaultClientDownloads() clientDownloadsConfig {
	return clientDownloadsConfig{
		GithubReleasesURL: "https://github.com/artyvr/hlmb/releases",
		UpdatedAt:         nil,
		Platforms: []clientDownloadPlatformLinks{
			{
				Platform:      "android",
				Title:         "Android",
				VersionLabel:  "1.1.0",
				GithubURL:     "https://github.com/artyvr/hlmb/releases/download/v1.1.0/musicbox-1.1.0-android-universal.apk",
				LocalURL:      "/api/v1/client-downloads/files/musicbox-1.1.0-android-universal.apk",
				PrimarySource: "github",
				Hint:          "Универсальный APK для большинства смартфонов Android",
			},
			{
				Platform:      "windows",
				Title:         "Windows",
				VersionLabel:  "1.1.0 (x64)",
				GithubURL:     "https://github.com/artyvr/hlmb/releases/download/v1.1.0/musicbox-1.1.0-windows-x64.zip",
				LocalURL:      "/api/v1/client-downloads/files/musicbox-1.1.0-windows-x64.zip",
				PrimarySource: "github",
				Hint:          "Портативный архив ZIP для Windows 10/11 x64",
			},
			{
				Platform:      "linux",
				Title:         "Linux",
				VersionLabel:  "1.1.0 (amd64)",
				GithubURL:     "https://github.com/artyvr/hlmb/releases/download/v1.1.0/musicbox_1.1.0_amd64.deb",
				LocalURL:      "/api/v1/client-downloads/files/musicbox_1.1.0_amd64.deb",
				PrimarySource: "github",
				Hint:          "Пакет .deb для Debian/Ubuntu x86_64",
			},
		},
	}
}

func (s *Server) loadClientDownloads(ctx context.Context) clientDownloadsConfig {
	defaults := defaultClientDownloads()
	if s.Pool == nil {
		return defaults
	}
	qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var raw []byte
	var updatedAt time.Time
	err := s.Pool.QueryRow(qctx, `SELECT value, updated_at FROM server_settings WHERE key = $1`, clientDownloadsSettingKey).Scan(&raw, &updatedAt)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) && s.Logger != nil {
			s.Logger.Warn("client downloads settings read failed, using defaults", "error", err)
		}
		return defaults
	}

	var stored clientDownloadsUpdateRequest
	if err := json.Unmarshal(raw, &stored); err != nil {
		if s.Logger != nil {
			s.Logger.Warn("client downloads settings decode failed, using defaults", "error", err)
		}
		return defaults
	}

	merged := defaults
	if strings.TrimSpace(stored.GithubReleasesURL) != "" {
		merged.GithubReleasesURL = strings.TrimSpace(stored.GithubReleasesURL)
	}
	byID := make(map[string]clientDownloadPlatformInput, len(stored.Platforms))
	for _, p := range stored.Platforms {
		byID[p.Platform] = p
	}
	out := make([]clientDownloadPlatformLinks, 0, len(defaults.Platforms))
	for _, def := range defaults.Platforms {
		item := def
		if p, ok := byID[def.Platform]; ok {
			item.Title = p.Title
			item.VersionLabel = p.VersionLabel
			item.GithubURL = strings.TrimSpace(p.GithubURL)
			item.LocalURL = strings.TrimSpace(p.LocalURL)
			item.PrimarySource = p.PrimarySource
			item.Hint = p.Hint
			// Fallback to primary available source if stored preference points to an empty URL.
			if item.PrimarySource == "github" && item.GithubURL == "" && item.LocalURL != "" {
				item.PrimarySource = "local"
			} else if item.PrimarySource == "local" && item.LocalURL == "" && item.GithubURL != "" {
				item.PrimarySource = "github"
			}
		}
		out = append(out, item)
	}
	merged.Platforms = out
	merged.UpdatedAt = &updatedAt
	return merged
}

func (s *Server) handleClientDownloadsGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.loadClientDownloads(r.Context()))
}

func validateDownloadLinkURL(field, value string, allowEmpty bool) error {
	v := strings.TrimSpace(value)
	if v == "" {
		if allowEmpty {
			return nil
		}
		return wrapValidation("%s must not be empty", field)
	}
	if err := validateMaxLen(field, v, 2048); err != nil {
		return err
	}
	if strings.IndexFunc(v, unicode.IsSpace) >= 0 || strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return wrapValidation("%s must not contain whitespace or control characters", field)
	}
	if strings.HasPrefix(v, "/") {
		if strings.HasPrefix(v, "//") || len(v) < 2 {
			return wrapValidation("%s must start with a single / (server-relative path) or be an http(s) URL", field)
		}
		return nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return wrapValidation("%s must be an http(s) URL (with host) or a server-relative path starting with /", field)
	}
	return nil
}

func (s *Server) handleAdminClientDownloadsUpdate(w http.ResponseWriter, r *http.Request) {
	var req clientDownloadsUpdateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeValidationError(w, err)
		return
	}

	req.GithubReleasesURL = strings.TrimSpace(req.GithubReleasesURL)
	if err := validateDownloadLinkURL("github_releases_url", req.GithubReleasesURL, true); err != nil {
		writeValidationError(w, err)
		return
	}

	if len(req.Platforms) != len(downloadPlatforms) {
		writeValidationError(w, wrapValidation("platforms must contain exactly android, windows and linux (3 items)"))
		return
	}

	allowed := map[string]bool{"android": true, "windows": true, "linux": true}
	seen := make(map[string]bool, len(downloadPlatforms))
	for i := range req.Platforms {
		p := &req.Platforms[i]
		p.Platform = strings.TrimSpace(p.Platform)
		if !allowed[p.Platform] {
			writeValidationError(w, wrapValidation("platform %q is not supported (allowed: android, windows, linux)", p.Platform))
			return
		}
		if seen[p.Platform] {
			writeValidationError(w, wrapValidation("duplicate platform %q", p.Platform))
			return
		}
		seen[p.Platform] = true

		p.Title = strings.TrimSpace(p.Title)
		p.VersionLabel = strings.TrimSpace(p.VersionLabel)
		p.GithubURL = strings.TrimSpace(p.GithubURL)
		p.LocalURL = strings.TrimSpace(p.LocalURL)
		p.Hint = strings.TrimSpace(p.Hint)

		if p.Title == "" {
			writeValidationError(w, wrapValidation("title for %s must not be empty", p.Platform))
			return
		}
		for _, chk := range []struct {
			name string
			val  string
			max  int
		}{
			{"title", p.Title, 80},
			{"version_label", p.VersionLabel, 80},
			{"hint", p.Hint, 300},
		} {
			if err := validateMaxLen(chk.name+" ("+p.Platform+")", chk.val, chk.max); err != nil {
				writeValidationError(w, err)
				return
			}
		}

		if err := validateDownloadLinkURL(p.Platform+".github_url", p.GithubURL, true); err != nil {
			writeValidationError(w, err)
			return
		}
		if err := validateDownloadLinkURL(p.Platform+".local_url", p.LocalURL, true); err != nil {
			writeValidationError(w, err)
			return
		}
		if p.GithubURL == "" && p.LocalURL == "" {
			writeValidationError(w, wrapValidation("%s must have at least one download URL (github_url or local_url)", p.Platform))
			return
		}
		if p.PrimarySource != "github" && p.PrimarySource != "local" {
			writeValidationError(w, wrapValidation("primary_source for %s must be \"github\" or \"local\"", p.Platform))
			return
		}
		if (p.PrimarySource == "github" && p.GithubURL == "") || (p.PrimarySource == "local" && p.LocalURL == "") {
			// Auto-select whichever source URL is non-empty instead of failing on minor omission.
			if p.GithubURL != "" {
				p.PrimarySource = "github"
			} else {
				p.PrimarySource = "local"
			}
		}
	}

	// Persist platforms in canonical order (android, windows, linux).
	byID := make(map[string]clientDownloadPlatformInput, len(req.Platforms))
	for _, p := range req.Platforms {
		byID[p.Platform] = p
	}
	ordered := make([]clientDownloadPlatformInput, 0, len(downloadPlatforms))
	for _, id := range downloadPlatforms {
		ordered = append(ordered, byID[id])
	}

	payload, err := json.Marshal(clientDownloadsUpdateRequest{
		GithubReleasesURL: req.GithubReleasesURL,
		Platforms:         ordered,
	})
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	if s.Pool == nil {
		writeError(w, http.StatusServiceUnavailable, "db_unavailable", "database is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var updatedAt time.Time
	err = s.Pool.QueryRow(ctx, `
		INSERT INTO server_settings (key, value, updated_at)
		VALUES ($1, $2::jsonb, now())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()
		RETURNING updated_at
	`, clientDownloadsSettingKey, string(payload)).Scan(&updatedAt)
	if err != nil {
		s.handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, s.loadClientDownloads(r.Context()))
}

func isAllowedLocalPackageName(name string) bool {
	if !localPackageNameRE.MatchString(name) || strings.Contains(name, "..") || strings.HasPrefix(name, ".") {
		return false
	}
	lower := strings.ToLower(name)
	for _, ext := range []string{".apk", ".aab", ".zip", ".tar.gz", ".deb"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func (s *Server) handleClientDownloadFile(w http.ResponseWriter, r *http.Request) {
	filename := chi.URLParam(r, "filename")
	if !isAllowedLocalPackageName(filename) {
		writeValidationError(w, wrapValidation("filename must be a plain package filename ending in .apk, .aab, .zip, .tar.gz or .deb"))
		return
	}

	dir := s.Config.DownloadsDir
	if dir == "" {
		dir = "./downloads"
	}
	cleanDir := filepath.Clean(dir)
	fullPath := filepath.Join(cleanDir, filename)
	// Defense-in-depth: file must be a direct child of the configured downloads directory.
	if filepath.Dir(fullPath) != cleanDir {
		writeError(w, http.StatusNotFound, "not_found", "file not found")
		return
	}

	f, err := os.Open(fullPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "package file not found in local downloads directory")
		return
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		writeError(w, http.StatusNotFound, "not_found", "package file not found in local downloads directory")
		return
	}

	contentType := "application/octet-stream"
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".apk":
		contentType = "application/vnd.android.package-archive"
	case ".zip":
		contentType = "application/zip"
	}
	if strings.HasSuffix(strings.ToLower(filename), ".tar.gz") {
		contentType = "application/gzip"
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "public, max-age=300")
	// ServeContent supports HEAD, Range (206) and If-Modified-Since natively.
	http.ServeContent(w, r, filename, fi.ModTime(), f)
}

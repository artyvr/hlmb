// Package auth implements password hashing, JWTs, refresh sessions and login rate limiting.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/musicbox/hlmb/backend/internal/config"
	"github.com/musicbox/hlmb/backend/internal/domain"
	"github.com/musicbox/hlmb/backend/internal/user"
)

var (
	ErrInvalidCredentials   = errors.New("invalid credentials")
	ErrTooManyRequests      = errors.New("too many login attempts")
	ErrRegistrationDisabled = errors.New("registration is disabled")
	ErrForbidden            = errors.New("account is disabled")
	ErrNotFound             = errors.New("session not found")
	ErrValidation           = errors.New("validation error")
)

var dummyPasswordHash string

func init() {
	// Precomputed once at startup so unknown-user logins perform the same Argon2id work.
	h, err := HashPassword("musicbox-dummy-timing-equalization-password")
	if err != nil {
		panic(err)
	}
	dummyPasswordHash = h
}

// AuthResult is returned after successful login, registration or refresh.
type AuthResult struct {
	AccessToken  string       `json:"access_token"`
	RefreshToken string       `json:"refresh_token"`
	TokenType    string       `json:"token_type"`
	ExpiresIn    int64        `json:"expires_in"`
	SessionID    uuid.UUID    `json:"session_id"`
	User         *domain.User `json:"user"`
}

// SessionView extends Session with the owning username for admin views.
type SessionView struct {
	domain.Session
	Username string `json:"username"`
}

// Service coordinates authentication and session lifecycle.
type Service struct {
	pool   *pgxpool.Pool
	users  *user.Store
	tokens *TokenManager
	cfg    config.Config
	logger *slog.Logger

	hookMu                sync.RWMutex
	onSessionRevoked      func(sessionID uuid.UUID)
	onUserSessionsRevoked func(userID uuid.UUID)
}

// NewService creates an authentication service.
func NewService(pool *pgxpool.Pool, users *user.Store, cfg config.Config, logger *slog.Logger) *Service {
	cfg = cfg.WithDefaults()
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		pool:   pool,
		users:  users,
		tokens: NewTokenManager(cfg.JWTSecret, cfg.JWTAccessTTL),
		cfg:    cfg,
		logger: logger,
	}
}

// SetRevocationHooks registers callbacks fired after sessions are revoked (e.g. to close WebSockets).
func (s *Service) SetRevocationHooks(onSession func(sessionID uuid.UUID), onUser func(userID uuid.UUID)) {
	s.hookMu.Lock()
	defer s.hookMu.Unlock()
	s.onSessionRevoked = onSession
	s.onUserSessionsRevoked = onUser
}

func (s *Service) fireSessionRevoked(sessionID uuid.UUID) {
	s.hookMu.RLock()
	fn := s.onSessionRevoked
	s.hookMu.RUnlock()
	if fn != nil {
		fn(sessionID)
	}
}

func (s *Service) fireUserSessionsRevoked(userID uuid.UUID) {
	s.hookMu.RLock()
	fn := s.onUserSessionsRevoked
	s.hookMu.RUnlock()
	if fn != nil {
		fn(userID)
	}
}

// Login authenticates a user and creates a device session.
func (s *Service) Login(ctx context.Context, username, password, deviceName, userAgent, ip string) (*AuthResult, error) {
	if username == "" || len(username) > 128 || utf8.RuneCountInString(username) > 128 || !utf8.ValidString(username) || strings.ContainsRune(username, 0) {
		return nil, fmt.Errorf("%w: username must be 1-128 characters", ErrValidation)
	}
	if password == "" || len(password) > 1024 {
		return nil, fmt.Errorf("%w: invalid password length", ErrValidation)
	}
	if err := validateDeviceName(deviceName); err != nil {
		return nil, err
	}
	userAgent = sanitizeHeaderText(userAgent, 512)
	deviceName = strings.TrimSpace(deviceName)

	if err := s.checkRateLimit(ctx, username, ip); err != nil {
		return nil, err
	}

	u, hash, err := s.users.GetCredentials(ctx, username)
	if err != nil && !errors.Is(err, user.ErrNotFound) {
		return nil, fmt.Errorf("get credentials: %w", err)
	}

	ok := false
	if err == nil {
		ok = VerifyPassword(hash, password)
	} else {
		// Perform equivalent Argon2id verification to equalize timing for nonexistent accounts.
		_ = VerifyPassword(dummyPasswordHash, password)
	}
	if !ok || u == nil || !u.IsActive {
		_ = s.recordAttempt(ctx, username, ip, false)
		s.logger.Warn("failed login", "username", username, "ip", ip)
		return nil, ErrInvalidCredentials
	}

	result, err := s.issueSession(ctx, u, deviceName, userAgent, ip)
	if err != nil {
		return nil, err
	}
	_ = s.recordAttempt(ctx, username, ip, true)
	s.logger.Info("user logged in", "user_id", u.ID, "session_id", result.SessionID, "ip", ip)
	return result, nil
}

// Register creates a new user account if public registration is enabled.
func (s *Service) Register(ctx context.Context, username, password, displayName, deviceName, userAgent, ip string) (*AuthResult, error) {
	if !s.cfg.AllowRegistration {
		return nil, ErrRegistrationDisabled
	}
	if err := user.ValidateUsername(username); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	if err := user.ValidatePassword(password); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	if err := user.ValidateDisplayName(displayName); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	if err := validateDeviceName(deviceName); err != nil {
		return nil, err
	}
	deviceName = strings.TrimSpace(deviceName)
	userAgent = sanitizeHeaderText(userAgent, 512)
	hash, err := HashPassword(password)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}
	u, err := s.users.Create(ctx, username, displayName, hash, domain.RoleUser)
	if err != nil {
		return nil, err
	}
	result, err := s.issueSession(ctx, u, deviceName, userAgent, ip)
	if err != nil {
		return nil, err
	}
	s.logger.Info("user registered", "user_id", u.ID, "ip", ip)
	return result, nil
}

// Refresh atomically rotates a refresh token on the same session using compare-and-swap.
// Exactly one concurrent caller presenting the same old token succeeds.
func (s *Service) Refresh(ctx context.Context, rawRefresh, userAgent, ip string) (*AuthResult, error) {
	if len(rawRefresh) == 0 || len(rawRefresh) > 512 {
		return nil, ErrInvalidToken
	}
	userAgent = sanitizeHeaderText(userAgent, 512)
	refreshHash := hashToken(rawRefresh)

	newRefresh, err := newRefreshToken()
	if err != nil {
		return nil, err
	}
	newHash := hashToken(newRefresh)
	expires := time.Now().UTC().Add(s.cfg.JWTRefreshTTL)

	row := s.pool.QueryRow(ctx, `
		UPDATE user_sessions AS s
		SET refresh_token_hash = $1, last_used_at = now(), expires_at = $2,
		    user_agent = CASE WHEN $3 <> '' THEN $3 ELSE s.user_agent END,
		    ip = COALESCE($4::inet, s.ip)
		FROM users u
		WHERE u.id = s.user_id
		  AND s.refresh_token_hash = $5
		  AND s.revoked_at IS NULL
		  AND s.expires_at > now()
		  AND u.is_active
		RETURNING s.id, s.user_id, s.device_name, s.user_agent, COALESCE(host(s.ip), ''),
		          s.created_at, s.last_used_at, s.expires_at, s.revoked_at,
		          u.id, u.username, u.display_name, u.role, u.is_active, u.settings, u.created_at, u.updated_at
	`, newHash, expires, userAgent, nullableIP(ip), refreshHash)
	sess, u, err := scanSessionUserRow(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			s.logger.Warn("refresh token rejected (invalid, expired, or replayed)", "ip", ip)
			return nil, ErrInvalidToken
		}
		return nil, fmt.Errorf("rotate refresh token: %w", err)
	}
	if sess == nil || u == nil {
		return nil, ErrInvalidToken
	}

	access, accessExp, err := s.tokens.NewAccessToken(u.ID, u.Role, sess.ID)
	if err != nil {
		return nil, err
	}
	return &AuthResult{
		AccessToken:  access,
		RefreshToken: newRefresh,
		TokenType:    "Bearer",
		ExpiresIn:    int64(time.Until(accessExp).Seconds()),
		SessionID:    sess.ID,
		User:         u,
	}, nil
}

// Authenticate validates an access token against live user and session state.
func (s *Service) Authenticate(ctx context.Context, rawAccess string) (*domain.User, *domain.Session, error) {
	claims, err := s.tokens.ParseAccessToken(rawAccess)
	if err != nil {
		return nil, nil, ErrInvalidToken
	}
	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return nil, nil, ErrInvalidToken
	}
	sessionID, err := uuid.Parse(claims.SID)
	if err != nil {
		return nil, nil, ErrInvalidToken
	}

	row := s.pool.QueryRow(ctx, `
		SELECT s.id, s.user_id, s.device_name, s.user_agent, COALESCE(host(s.ip), ''),
		       s.created_at, s.last_used_at, s.expires_at, s.revoked_at,
		       u.id, u.username, u.display_name, u.role, u.is_active, u.settings, u.created_at, u.updated_at
		FROM user_sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.id = $1
	`, sessionID)
	sess, u, err := scanSessionUserRow(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, ErrInvalidToken
		}
		return nil, nil, fmt.Errorf("lookup access session: %w", err)
	}
	if sess == nil || u == nil || sess.RevokedAt != nil || sess.ExpiresAt.Before(time.Now()) || !u.IsActive || u.ID != userID {
		return nil, nil, ErrInvalidToken
	}
	return u, sess, nil
}

// Logout revokes the current session.
func (s *Service) Logout(ctx context.Context, sessionID uuid.UUID) error {
	return s.RevokeSession(ctx, sessionID, nil)
}

// ChangePassword verifies the current password, sets a new one and revokes all sessions.
func (s *Service) ChangePassword(ctx context.Context, userID uuid.UUID, current, newPassword string) error {
	if len(current) == 0 || len(current) > 1024 {
		return ErrInvalidCredentials
	}
	if err := user.ValidatePassword(newPassword); err != nil {
		return fmt.Errorf("%w: %v", ErrValidation, err)
	}
	u, hash, err := s.users.GetCredentialsByID(ctx, userID)
	if err != nil {
		return err
	}
	if !VerifyPassword(hash, current) {
		return ErrInvalidCredentials
	}
	return s.setPasswordAndRevoke(ctx, u.ID, newPassword)
}

// AdminResetPassword sets a new password without the old one and revokes all sessions.
func (s *Service) AdminResetPassword(ctx context.Context, userID uuid.UUID, newPassword string) error {
	if err := user.ValidatePassword(newPassword); err != nil {
		return fmt.Errorf("%w: %v", ErrValidation, err)
	}
	return s.setPasswordAndRevoke(ctx, userID, newPassword)
}

func (s *Service) setPasswordAndRevoke(ctx context.Context, userID uuid.UUID, newPassword string) error {
	hash, err := HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	if err := s.users.SetPassword(ctx, userID, hash); err != nil {
		return err
	}
	if err := s.RevokeAllForUser(ctx, userID); err != nil {
		return err
	}
	s.logger.Info("password changed", "user_id", userID)
	return nil
}

// Sessions lists active sessions for a specific user.
func (s *Service) Sessions(ctx context.Context, userID uuid.UUID) ([]SessionView, error) {
	return s.sessions(ctx, &userID, 200)
}

// AllSessions lists active sessions for all users (admin).
func (s *Service) AllSessions(ctx context.Context) ([]SessionView, error) {
	return s.sessions(ctx, nil, 500)
}

func (s *Service) sessions(ctx context.Context, userID *uuid.UUID, limit int) ([]SessionView, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.user_id, u.username, s.device_name, s.user_agent,
		       COALESCE(host(s.ip), ''), s.created_at, s.last_used_at, s.expires_at
		FROM user_sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.revoked_at IS NULL AND s.expires_at > now()
		  AND ($1::uuid IS NULL OR s.user_id = $1)
		ORDER BY s.created_at DESC
		LIMIT $2
	`, userID, limit)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer rows.Close()

	out := make([]SessionView, 0)
	for rows.Next() {
		var v SessionView
		if err := rows.Scan(&v.ID, &v.UserID, &v.Username, &v.DeviceName, &v.UserAgent,
			&v.IP, &v.CreatedAt, &v.LastUsedAt, &v.ExpiresAt); err != nil {
			return nil, fmt.Errorf("scan session: %w", err)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// RevokeSession revokes a session; userID restricts to that user when non-nil.
func (s *Service) RevokeSession(ctx context.Context, sessionID uuid.UUID, userID *uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE user_sessions SET revoked_at = now()
		WHERE id = $1 AND revoked_at IS NULL AND ($2::uuid IS NULL OR user_id = $2)
	`, sessionID, userID)
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	s.fireSessionRevoked(sessionID)
	s.logger.Info("session revoked", "session_id", sessionID)
	return nil
}

// RevokeAllForUser revokes every active session for a user.
func (s *Service) RevokeAllForUser(ctx context.Context, userID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE user_sessions SET revoked_at = now()
		WHERE user_id = $1 AND revoked_at IS NULL
	`, userID)
	if err != nil {
		return fmt.Errorf("revoke all sessions: %w", err)
	}
	s.fireUserSessionsRevoked(userID)
	return nil
}

func (s *Service) issueSession(ctx context.Context, u *domain.User, deviceName, userAgent, ip string) (*AuthResult, error) {
	if err := validateDeviceName(deviceName); err != nil {
		return nil, err
	}
	deviceName = strings.TrimSpace(deviceName)
	userAgent = sanitizeHeaderText(userAgent, 512)
	refresh, err := newRefreshToken()
	if err != nil {
		return nil, err
	}
	sessionID := uuid.New()
	_, err = s.pool.Exec(ctx, `
		INSERT INTO user_sessions (id, user_id, refresh_token_hash, device_name, user_agent, ip, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, sessionID, u.ID, hashToken(refresh), deviceName, userAgent, nullableIP(ip), time.Now().UTC().Add(s.cfg.JWTRefreshTTL))
	if err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	access, accessExp, err := s.tokens.NewAccessToken(u.ID, u.Role, sessionID)
	if err != nil {
		return nil, err
	}
	return &AuthResult{
		AccessToken:  access,
		RefreshToken: refresh,
		TokenType:    "Bearer",
		ExpiresIn:    int64(time.Until(accessExp).Seconds()),
		SessionID:    sessionID,
		User:         u,
	}, nil
}

func (s *Service) checkRateLimit(ctx context.Context, username, ip string) error {
	since := time.Now().UTC().Add(-s.cfg.LoginRateWindow)
	var count int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM auth_login_attempts
		WHERE created_at > $1 AND success = false
		  AND (username = $2 OR ($3::inet IS NOT NULL AND ip = $3))
	`, since, username, nullableIP(ip)).Scan(&count)
	if err != nil {
		return fmt.Errorf("check login rate limit: %w", err)
	}
	if count >= s.cfg.MaxLoginAttempts {
		s.logger.Warn("login rate limit exceeded", "username", username, "ip", ip, "count", count)
		return ErrTooManyRequests
	}
	return nil
}

func (s *Service) recordAttempt(ctx context.Context, username, ip string, success bool) error {
	// Cleanup of old attempt rows is handled by the periodic janitor, not the login hot path.
	_, err := s.pool.Exec(ctx, `
		INSERT INTO auth_login_attempts (username, ip, success) VALUES ($1, $2, $3)
	`, username, nullableIP(ip), success)
	if err != nil {
		return fmt.Errorf("record login attempt: %w", err)
	}
	return nil
}

func validateDeviceName(s string) error {
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) || utf8.RuneCountInString(s) > 128 {
		return fmt.Errorf("%w: device_name must be valid UTF-8 without NUL and at most 128 characters", ErrValidation)
	}
	return nil
}

func sanitizeHeaderText(s string, maxRunes int) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if r == 0 || (r < 32 && r != '\t') || r == 127 {
			return -1
		}
		return r
	}, s)
	runes := []rune(s)
	if len(runes) > maxRunes {
		runes = runes[:maxRunes]
	}
	return string(runes)
}

func newRefreshToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate refresh token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func nullableIP(ip string) net.IP {
	if ip == "" {
		return nil
	}
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return nil
	}
	return parsed
}

func scanSessionUserRow(row pgx.Row) (*domain.Session, *domain.User, error) {
	var sess domain.Session
	var u domain.User
	var settings []byte
	err := row.Scan(
		&sess.ID, &sess.UserID, &sess.DeviceName, &sess.UserAgent, &sess.IP,
		&sess.CreatedAt, &sess.LastUsedAt, &sess.ExpiresAt, &sess.RevokedAt,
		&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.IsActive,
		&settings, &u.CreatedAt, &u.UpdatedAt,
	)
	if err != nil {
		return nil, nil, err
	}
	u.Settings = json.RawMessage(normalizeSettings(settings))
	return &sess, &u, nil
}

func normalizeSettings(b []byte) []byte {
	if len(b) == 0 {
		return []byte("{}")
	}
	return b
}

// Package user implements persistence and validation for user accounts.
package user

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/musicbox/hlmb/backend/internal/domain"
)

var (
	ErrNotFound      = errors.New("user not found")
	ErrConflict      = errors.New("username already exists")
	ErrInvalidCursor = errors.New("invalid cursor")

	usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{3,64}$`)
)

const (
	MinPasswordLength = 8
	MaxPasswordLength = 256
	MaxDisplayNameLen = 128
)

// ValidateUsername checks username syntax.
func ValidateUsername(s string) error {
	if !usernamePattern.MatchString(s) {
		return errors.New("username must be 3-64 characters and contain only letters, digits, '.', '_' or '-'")
	}
	return nil
}

// ValidatePassword checks password length and encoding constraints.
func ValidatePassword(s string) error {
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return errors.New("password must be valid UTF-8 without NUL bytes")
	}
	n := utf8.RuneCountInString(s)
	if n < MinPasswordLength || n > MaxPasswordLength {
		return fmt.Errorf("password must be between %d and %d characters", MinPasswordLength, MaxPasswordLength)
	}
	return nil
}

// ValidateDisplayName checks optional display name length and encoding.
func ValidateDisplayName(s string) error {
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return errors.New("display_name must be valid UTF-8 without NUL bytes")
	}
	if utf8.RuneCountInString(s) > MaxDisplayNameLen {
		return fmt.Errorf("display_name must be at most %d characters", MaxDisplayNameLen)
	}
	return nil
}

// ValidateSettings validates a JSON settings object patch (max 64 KiB, no NUL, non-null object).
func ValidateSettings(raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	if len(raw) > 64<<10 {
		return errors.New("settings must be at most 64 KiB")
	}
	if !utf8.Valid(raw) {
		return errors.New("settings must be valid UTF-8")
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return errors.New("settings must be a valid JSON object")
	}
	obj, ok := v.(map[string]any)
	if !ok || obj == nil {
		return errors.New("settings must be a JSON object")
	}
	if hasNULValue(obj) {
		return errors.New("settings must not contain NUL characters")
	}
	return nil
}

func hasNULValue(v any) bool {
	switch x := v.(type) {
	case string:
		return strings.ContainsRune(x, 0)
	case map[string]any:
		for k, val := range x {
			if strings.ContainsRune(k, 0) || hasNULValue(val) {
				return true
			}
		}
	case []any:
		for _, item := range x {
			if hasNULValue(item) {
				return true
			}
		}
	}
	return false
}

// ValidateRole checks that role is a known value.
func ValidateRole(role string) error {
	if role != domain.RoleAdmin && role != domain.RoleUser {
		return errors.New("role must be 'admin' or 'user'")
	}
	return nil
}

// Patch describes optional fields to update on a user.
type Patch struct {
	DisplayName *string
	Role        *string
	IsActive    *bool
	Settings    *json.RawMessage
}

// Store provides PostgreSQL-backed user operations.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore creates a user store.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Create inserts a new user and returns the created record.
func (s *Store) Create(ctx context.Context, username, displayName, passwordHash, role string) (*domain.User, error) {
	if err := ValidateUsername(username); err != nil {
		return nil, err
	}
	if err := ValidateDisplayName(displayName); err != nil {
		return nil, err
	}
	if err := ValidateRole(role); err != nil {
		return nil, err
	}
	id := uuid.New()
	row := s.pool.QueryRow(ctx, `
		INSERT INTO users (id, username, display_name, password_hash, role)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, username, display_name, role, is_active, settings, created_at, updated_at
	`, id, username, displayName, passwordHash, role)
	u, err := scanUser(row)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("insert user: %w", err)
	}
	return u, nil
}

// GetByID returns a user by UUID.
func (s *Store) GetByID(ctx context.Context, id uuid.UUID) (*domain.User, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, username, display_name, role, is_active, settings, created_at, updated_at
		FROM users WHERE id = $1
	`, id)
	u, err := scanUser(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get user by id: %w", err)
	}
	return u, nil
}

// GetCredentials returns a user including the password hash by username (for authentication).
func (s *Store) GetCredentials(ctx context.Context, username string) (*domain.User, string, error) {
	return s.getCredentials(ctx, "username", username)
}

// GetCredentialsByID returns a user including the password hash by UUID.
func (s *Store) GetCredentialsByID(ctx context.Context, id uuid.UUID) (*domain.User, string, error) {
	return s.getCredentials(ctx, "id", id)
}

func (s *Store) getCredentials(ctx context.Context, field string, value any) (*domain.User, string, error) {
	var u domain.User
	var settings []byte
	var hash string
	err := s.pool.QueryRow(ctx, fmt.Sprintf(`
		SELECT id, username, display_name, role, is_active, settings, password_hash, created_at, updated_at
		FROM users WHERE %s = $1
	`, field), value).Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.IsActive,
		&settings, &hash, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", fmt.Errorf("get user credentials: %w", err)
	}
	u.Settings = normalizeSettings(settings)
	return &u, hash, nil
}

// Update applies a patch to a user.
func (s *Store) Update(ctx context.Context, id uuid.UUID, p Patch) (*domain.User, error) {
	var sets []string
	var args []any
	next := 1
	if p.DisplayName != nil {
		sets = append(sets, fmt.Sprintf("display_name = $%d", next))
		args = append(args, *p.DisplayName)
		next++
	}
	if p.Role != nil {
		sets = append(sets, fmt.Sprintf("role = $%d", next))
		args = append(args, *p.Role)
		next++
	}
	if p.IsActive != nil {
		sets = append(sets, fmt.Sprintf("is_active = $%d", next))
		args = append(args, *p.IsActive)
		next++
	}
	if p.Settings != nil {
		if err := ValidateSettings(*p.Settings); err != nil {
			return nil, err
		}
		sets = append(sets, fmt.Sprintf("settings = settings || $%d::jsonb", next))
		args = append(args, []byte(*p.Settings))
		next++
	}
	if p.DisplayName != nil {
		if err := ValidateDisplayName(*p.DisplayName); err != nil {
			return nil, err
		}
	}
	if p.Role != nil {
		if err := ValidateRole(*p.Role); err != nil {
			return nil, err
		}
	}
	if len(sets) == 0 {
		return s.GetByID(ctx, id)
	}
	sets = append(sets, "updated_at = now()")
	args = append(args, id)

	row := s.pool.QueryRow(ctx, fmt.Sprintf(`
		UPDATE users SET %s WHERE id = $%d
		RETURNING id, username, display_name, role, is_active, settings, created_at, updated_at
	`, strings.Join(sets, ", "), next), args...)
	u, err := scanUser(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("update user: %w", err)
	}
	return u, nil
}

// SetPassword replaces a user's password hash.
func (s *Store) SetPassword(ctx context.Context, id uuid.UUID, passwordHash string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE users SET password_hash = $1, updated_at = now() WHERE id = $2`, passwordHash, id)
	if err != nil {
		return fmt.Errorf("set password: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Delete removes a user and cascades owned data.
func (s *Store) Delete(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// List returns a page of users ordered by creation time descending.
func (s *Store) List(ctx context.Context, limit int, cursor string) ([]domain.User, string, error) {
	var afterTime time.Time
	var afterID uuid.UUID
	if cursor != "" {
		var err error
		afterTime, afterID, err = decodeCursor(cursor)
		if err != nil {
			return nil, "", err
		}
	}

	rows, err := s.pool.Query(ctx, `
		SELECT id, username, display_name, role, is_active, settings, created_at, updated_at
		FROM users
		WHERE ($1::timestamptz IS NULL OR (created_at, id) < ($1, $2))
		ORDER BY created_at DESC, id DESC
		LIMIT $3
	`, nullableTime(afterTime), afterID, limit+1)
	if err != nil {
		return nil, "", fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()

	users := make([]domain.User, 0, limit+1)
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, "", fmt.Errorf("scan user: %w", err)
		}
		users = append(users, *u)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("iterate users: %w", err)
	}

	var next string
	if len(users) > limit {
		last := users[limit-1]
		next = encodeCursor(last.CreatedAt, last.ID)
		users = users[:limit]
	}
	return users, next, nil
}

type cursorPayload struct {
	T string `json:"t"`
	I string `json:"i"`
}

func encodeCursor(t time.Time, id uuid.UUID) string {
	b, _ := json.Marshal(cursorPayload{T: t.Format(time.RFC3339Nano), I: id.String()})
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(cursor string) (time.Time, uuid.UUID, error) {
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, uuid.Nil, ErrInvalidCursor
	}
	var p cursorPayload
	if err := json.Unmarshal(b, &p); err != nil {
		return time.Time{}, uuid.Nil, ErrInvalidCursor
	}
	t, err := time.Parse(time.RFC3339Nano, p.T)
	if err != nil {
		return time.Time{}, uuid.Nil, ErrInvalidCursor
	}
	id, err := uuid.Parse(p.I)
	if err != nil {
		return time.Time{}, uuid.Nil, ErrInvalidCursor
	}
	return t, id, nil
}

func nullableTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func normalizeSettings(b []byte) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage("{}")
	}
	return json.RawMessage(b)
}

func scanUser(row pgx.Row) (*domain.User, error) {
	var u domain.User
	var settings []byte
	err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.IsActive,
		&settings, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		return nil, err
	}
	u.Settings = normalizeSettings(settings)
	return &u, nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

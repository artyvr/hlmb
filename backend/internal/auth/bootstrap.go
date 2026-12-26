package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/musicbox/hlmb/backend/internal/config"
	"github.com/musicbox/hlmb/backend/internal/domain"
	"github.com/musicbox/hlmb/backend/internal/user"
)

// adminBootstrapLockKey is an arbitrary advisory lock key shared by all MusicBox instances.
const adminBootstrapLockKey int64 = 0x4d42424f4f54

// BootstrapInitialAdmin creates or promotes the initial admin account from configuration.
// It uses a PostgreSQL advisory transaction lock so concurrent instances cannot race.
// Passwords and tokens are never logged.
func BootstrapInitialAdmin(ctx context.Context, pool *pgxpool.Pool, cfg config.Config, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}
	if pool == nil {
		return errors.New("bootstrap admin: database pool is nil")
	}

	if cfg.AdminUsername == "" && cfg.AdminPassword == "" {
		var hasAdmin bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE role = $1 AND is_active)`, domain.RoleAdmin).Scan(&hasAdmin); err != nil {
			return fmt.Errorf("check existing admins: %w", err)
		}
		if !hasAdmin {
			logger.Warn("no active admin account exists; set MUSICBOX_ADMIN_USERNAME and MUSICBOX_ADMIN_PASSWORD to bootstrap an initial admin account")
		}
		return nil
	}

	// Validate bootstrap credentials independently of unrelated config fields.
	if err := user.ValidateUsername(cfg.AdminUsername); err != nil {
		return fmt.Errorf("invalid bootstrap admin username: %w", err)
	}
	if !utf8.ValidString(cfg.AdminPassword) || strings.ContainsRune(cfg.AdminPassword, 0) ||
		utf8.RuneCountInString(cfg.AdminPassword) < 8 || utf8.RuneCountInString(cfg.AdminPassword) > 256 {
		return errors.New("invalid bootstrap admin password: must be 8-256 characters without NUL")
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin admin bootstrap: %w", err)
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, adminBootstrapLockKey); err != nil {
		return fmt.Errorf("acquire admin bootstrap lock: %w", err)
	}

	var hasActiveAdmin bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE role = $1 AND is_active)`, domain.RoleAdmin).Scan(&hasActiveAdmin); err != nil {
		return fmt.Errorf("check active admin: %w", err)
	}
	if hasActiveAdmin {
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		logger.Info("initial admin bootstrap skipped: an active admin already exists")
		return nil
	}

	var existingID uuid.UUID
	err = tx.QueryRow(ctx, `SELECT id FROM users WHERE username = $1`, cfg.AdminUsername).Scan(&existingID)
	switch {
	case err == nil:
		// No active admin exists: promote the explicitly named bootstrap account without touching its password.
		if _, err := tx.Exec(ctx, `UPDATE users SET role = $1, is_active = true, updated_at = now() WHERE id = $2`,
			domain.RoleAdmin, existingID); err != nil {
			return fmt.Errorf("promote bootstrap admin: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit admin promotion: %w", err)
		}
		logger.Info("bootstrap username promoted to active admin (existing password unchanged)",
			"user_id", existingID, "username", cfg.AdminUsername)
		return nil
	case !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("lookup bootstrap username: %w", err)
	}

	hash, err := HashPassword(cfg.AdminPassword)
	if err != nil {
		return fmt.Errorf("hash bootstrap admin password: %w", err)
	}
	newID := uuid.New()
	if _, err := tx.Exec(ctx, `
		INSERT INTO users (id, username, display_name, password_hash, role, is_active)
		VALUES ($1, $2, $3, $4, $5, true)
	`, newID, cfg.AdminUsername, "Administrator", hash, domain.RoleAdmin); err != nil {
		return fmt.Errorf("create bootstrap admin: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit bootstrap admin: %w", err)
	}
	logger.Info("initial admin account created", "user_id", newID, "username", cfg.AdminUsername)
	return nil
}

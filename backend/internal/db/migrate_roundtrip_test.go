package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	migratepgx "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/musicbox/hlmb/backend/migrations"
)

func TestMigrationsFullUpDownUpRoundTrip(t *testing.T) {
	databaseURL := os.Getenv("MUSICBOX_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set MUSICBOX_TEST_DATABASE_URL to run PostgreSQL migration round-trip test")
	}
	cfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		t.Fatalf("parse test database URL: %v", err)
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect admin db: %v", err)
	}
	defer admin.Close(ctx)

	dbName := fmt.Sprintf("musicbox_mig_rt_%d", os.Getpid())
	if _, err := admin.Exec(ctx, `DROP DATABASE IF EXISTS `+pgx.Identifier{dbName}.Sanitize()); err != nil {
		t.Fatalf("pre-clean stale temp db: %v", err)
	}
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+pgx.Identifier{dbName}.Sanitize()); err != nil {
		t.Fatalf("create temp db: %v", err)
	}
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 20_000_000_000)
		defer cancel()
		_, _ = admin.Exec(cleanCtx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname=$1 AND pid<>pg_backend_pid()`, dbName)
		_, _ = admin.Exec(cleanCtx, `DROP DATABASE IF EXISTS `+pgx.Identifier{dbName}.Sanitize())
	})

	sslMode := cfg.RuntimeParams["sslmode"]
	if sslMode == "" {
		if cfg.TLSConfig != nil {
			sslMode = "require"
		} else {
			sslMode = "disable"
		}
	}
	u := &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(cfg.User, cfg.Password),
		Host:     net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port))),
		Path:     "/" + dbName,
		RawQuery: "sslmode=" + sslMode,
	}
	logger := slog.New(slog.DiscardHandler)
	database, err := Connect(ctx, u.String(), logger)
	if err != nil {
		t.Fatalf("connect temp db: %v", err)
	}
	defer database.Close()

	if err := database.Migrate(logger); err != nil {
		t.Fatalf("initial migrate up: %v", err)
	}
	var version int
	var dirty bool
	if err := database.Pool.QueryRow(ctx, `SELECT version, dirty FROM schema_migrations`).Scan(&version, &dirty); err != nil || version != 5 || dirty {
		t.Fatalf("after up: version=%d dirty=%v err=%v (want version=5 dirty=false)", version, dirty, err)
	}

	var settingsReg *string
	if err := database.Pool.QueryRow(ctx, `SELECT to_regclass('public.server_settings')::text`).Scan(&settingsReg); err != nil || settingsReg == nil {
		t.Fatalf("server_settings table missing after initial up (000004): reg=%v err=%v", settingsReg, err)
	}

	m := newTestMigrator(t, database)
	if err := m.Steps(-5); err != nil {
		t.Fatalf("migrate steps -5: %v", err)
	}
	_, _, verErr := m.Version()
	if !errors.Is(verErr, migrate.ErrNilVersion) {
		t.Fatalf("after full down expected ErrNilVersion, got %v", verErr)
	}
	var reg *string
	if err := database.Pool.QueryRow(ctx, `SELECT to_regclass('public.users')::text`).Scan(&reg); err != nil || reg != nil {
		t.Fatalf("users table still present after full down: reg=%v err=%v", reg, err)
	}
	// Close and reopen migrator cleanly for second up (driver keeps pgx pool valid).
	_, _ = m.Close()
	m = newTestMigrator(t, database)
	defer func() { _, _ = m.Close() }()
	if err := m.Up(); err != nil {
		t.Fatalf("re-up after full down: %v", err)
	}
	var hasIdx bool
	if err := database.Pool.QueryRow(ctx, `SELECT to_regclass('public.tracks_active_added_idx') IS NOT NULL`).Scan(&hasIdx); err != nil || !hasIdx {
		t.Fatalf("index from migration 000003 missing after re-up: %v", err)
	}
	if err := database.Pool.QueryRow(ctx, `SELECT to_regclass('public.track_details') IS NOT NULL`).Scan(&hasIdx); err != nil || !hasIdx {
		t.Fatalf("view track_details missing after re-up: %v", err)
	}
}

func newTestMigrator(t *testing.T, database *DB) *migrate.Migrate {
	t.Helper()
	source, err := iofs.New(migrations.FS, ".")
	if err != nil {
		t.Fatalf("iofs: %v", err)
	}
	sqlDB := stdlib.OpenDBFromPool(database.Pool)
	driver, err := migratepgx.WithInstance(sqlDB, &migratepgx.Config{})
	if err != nil {
		_ = source.Close()
		_ = sqlDB.Close()
		t.Fatalf("migrator driver: %v", err)
	}
	m, err := migrate.NewWithInstance("iofs", source, "pgxv5", driver)
	if err != nil {
		_ = source.Close()
		_ = sqlDB.Close()
		t.Fatalf("migrator instance: %v", err)
	}
	return m
}

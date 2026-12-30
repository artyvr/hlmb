package tests

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	migrate "github.com/golang-migrate/migrate/v4"
	migratepgx "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/musicbox/hlmb/backend/internal/config"
	"github.com/musicbox/hlmb/backend/internal/db"
	"github.com/musicbox/hlmb/backend/migrations"
)

func TestMigration000005IndexesFKCoverageAndRoundTrip(t *testing.T) {
	scratchURL, pool := createScratchDB(t, "mb_pg5rt")
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	database, err := db.Connect(ctx, scratchURL, logger)
	if err != nil {
		t.Fatalf("connect scratch DB: %v", err)
	}
	// Runs BEFORE createScratchDB cleanup (LIFO) so its pool is closed before DROP DATABASE.
	t.Cleanup(database.Close)

	if err := database.Migrate(logger); err != nil {
		t.Fatalf("migrate up to latest: %v", err)
	}

	var ver int
	var dirty bool
	if err := pool.QueryRow(ctx, `SELECT version, dirty FROM schema_migrations`).Scan(&ver, &dirty); err != nil || ver != 6 || dirty {
		t.Fatalf("schema_migrations version=%d dirty=%v err=%v (want 6 clean)", ver, dirty, err)
	}

	hasIdx := func(name string) bool {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_indexes WHERE schemaname='public' AND indexname=$1`, name).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}

	for _, want := range []string{
		"play_history_track_idx", "playlist_tracks_added_by_idx", "scan_runs_root_idx",
		"tracks_active_genre_lower_added_idx", "play_history_user_time_idx",
	} {
		if !hasIdx(want) {
			t.Fatalf("expected index %s to exist after v5 up", want)
		}
	}
	if !hasIdx("tracks_isrc_idx") {
		t.Fatal("expected index tracks_isrc_idx to exist after v6 up")
	}
	var altCol int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema='public' AND table_name='tracks' AND column_name='alt_title'`).Scan(&altCol); err != nil || altCol != 1 {
		t.Fatalf("expected tracks.alt_title column after v6 up, count=%d err=%v", altCol, err)
	}
	for _, gone := range []string{"play_history_user_track_idx", "play_history_played_at_idx"} {
		if hasIdx(gone) {
			t.Fatalf("expected index %s to be dropped after v5 up", gone)
		}
	}

	var def string
	if err := pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname='public' AND indexname='play_history_user_time_idx'`).Scan(&def); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(def, "played_at DESC, id DESC") {
		t.Fatalf("play_history_user_time_idx missing id DESC tiebreaker: %s", def)
	}

	// Every foreign key now has a covering index on its child columns (0 uncovered FKs).
	var uncoveredFK int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM pg_constraint con
		WHERE con.contype='f' AND con.connamespace='public'::regnamespace
		  AND NOT EXISTS (
			SELECT 1 FROM pg_index idx WHERE idx.indrelid=con.conrelid
			AND (idx.indkey::int2[])[0:cardinality(con.conkey)-1]=con.conkey
		  )`).Scan(&uncoveredFK); err != nil {
		t.Fatal(err)
	}
	if uncoveredFK != 0 {
		t.Fatalf("expected 0 uncovered FKs after migration 000005, got %d", uncoveredFK)
	}

	// True migration engine down (-1 step -> v4) then Up (-> v5).
	source, err := iofs.New(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	sqlDB := stdlib.OpenDBFromPool(database.Pool)
	driver, err := migratepgx.WithInstance(sqlDB, &migratepgx.Config{})
	if err != nil {
		_ = source.Close()
		t.Fatalf("migrator driver: %v", err)
	}
	m, err := migrate.NewWithInstance("iofs", source, "pgxv5", driver)
	if err != nil {
		_ = source.Close()
		t.Fatalf("migrator instance: %v", err)
	}
	defer func() { _, _ = m.Close() }()

	// Step down from v6 to v5 first, then exercise 000005 down to v4 explicitly.
	if err := m.Steps(-1); err != nil {
		t.Fatalf("000006 down step (v6 -> v5) failed: %v", err)
	}
	if hasIdx("tracks_isrc_idx") {
		t.Fatal("000006 down left tracks_isrc_idx behind")
	}
	if err := m.Steps(-1); err != nil {
		t.Fatalf("000005 down step (v5 -> v4) failed: %v", err)
	}
	if !hasIdx("play_history_user_track_idx") || !hasIdx("play_history_played_at_idx") || hasIdx("play_history_track_idx") {
		t.Fatal("000005 down did not restore v4 index set properly")
	}
	if hasIdx("tracks_active_genre_lower_added_idx") {
		t.Fatal("000005 down left tracks_active_genre_lower_added_idx behind")
	}

	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		t.Fatalf("000005 re-up failed: %v", err)
	}
	if !hasIdx("play_history_track_idx") || hasIdx("play_history_user_track_idx") || !hasIdx("tracks_isrc_idx") {
		t.Fatal("re-up to v6 did not restore full index set")
	}
}

func TestJanitorScanRunsRetentionCascadeAndZeroKeep(t *testing.T) {
	ctx := context.Background()

	runEnv := func(t *testing.T, retentionDays int) {
		env := setupHTTPEnv(t, func(c *config.Config) {
			c.ScanRunsRetentionDays = retentionDays
			c.HistoryRetentionDays = 365
		})
		var oldDone, recentDone, freshRun, staleOldRun string
		err := env.pool.QueryRow(ctx, `INSERT INTO scan_runs (id, status, started_at, finished_at) VALUES (gen_random_uuid(), 'completed', now() - interval '45 days', now() - interval '45 days') RETURNING id::text`).Scan(&oldDone)
		if err != nil {
			t.Fatal(err)
		}
		err = env.pool.QueryRow(ctx, `INSERT INTO scan_runs (id, status, started_at, finished_at) VALUES (gen_random_uuid(), 'completed', now() - interval '5 days', now() - interval '5 days') RETURNING id::text`).Scan(&recentDone)
		if err != nil {
			t.Fatal(err)
		}
		err = env.pool.QueryRow(ctx, `INSERT INTO scan_runs (id, status, started_at) VALUES (gen_random_uuid(), 'running', now()) RETURNING id::text`).Scan(&freshRun)
		if err != nil {
			t.Fatal(err)
		}
		err = env.pool.QueryRow(ctx, `INSERT INTO scan_runs (id, status, started_at) VALUES (gen_random_uuid(), 'running', now() - interval '5 hours') RETURNING id::text`).Scan(&staleOldRun)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := env.pool.Exec(ctx, `INSERT INTO scan_errors (scan_run_id, path, error) VALUES ($1, '/music/old1.mp3', 'missing'), ($1, '/music/old2.mp3', 'missing'), ($2, '/music/recent.mp3', 'missing')`, oldDone, recentDone); err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := env.srv.RunJanitorOnce(ctx); err != nil {
			t.Fatalf("RunJanitorOnce: %v", err)
		}

		countRun := func(id string) int {
			var n int
			if err := env.pool.QueryRow(ctx, `SELECT count(*) FROM scan_runs WHERE id=$1`, id).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		var oldErrorsLeft int
		if err := env.pool.QueryRow(ctx, `SELECT count(*) FROM scan_errors WHERE scan_run_id=$1`, oldDone).Scan(&oldErrorsLeft); err != nil {
			t.Fatal(err)
		}

		if retentionDays == 0 {
			if countRun(oldDone) != 1 || oldErrorsLeft != 2 {
				t.Fatalf("retention=0 should keep old run and its errors: run=%d errors=%d", countRun(oldDone), oldErrorsLeft)
			}
		} else {
			if countRun(oldDone) != 0 || oldErrorsLeft != 0 {
				t.Fatalf("retention=30 should delete 45d-old completed run and cascade its errors: run=%d errors=%d", countRun(oldDone), oldErrorsLeft)
			}
		}
		if countRun(recentDone) != 1 {
			t.Fatal("5d-old completed scan run must be kept")
		}
		if countRun(freshRun) != 1 {
			t.Fatal("fresh running scan run must never be deleted")
		}
		// 5h-old running is marked failed by FailStaleScanRuns(2h) and is younger than 30d cutoff -> kept as failed.
		var staleStatus string
		if err := env.pool.QueryRow(ctx, `SELECT status FROM scan_runs WHERE id=$1`, staleOldRun).Scan(&staleStatus); err != nil {
			t.Fatalf("stale 5h-old run should still exist as failed, err=%v", err)
		}
		if staleStatus != "failed" {
			t.Fatalf("5h-old running run should have been marked failed, got status=%q", staleStatus)
		}
	}

	t.Run("retention 30 days", func(t *testing.T) { runEnv(t, 30) })
	t.Run("retention 0 keeps forever", func(t *testing.T) { runEnv(t, 0) })
}

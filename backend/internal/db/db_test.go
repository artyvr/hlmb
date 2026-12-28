package db

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"
)

func TestConnectAndMigrate(t *testing.T) {
	databaseURL := os.Getenv("MUSICBOX_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set MUSICBOX_TEST_DATABASE_URL to run PostgreSQL integration test")
	}

	logger := slog.New(slog.DiscardHandler)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	database, err := Connect(ctx, databaseURL, logger)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer database.Close()

	// Migrations must be idempotent.
	for i := 0; i < 2; i++ {
		if err := database.Migrate(logger); err != nil {
			t.Fatalf("Migrate() run %d error = %v", i+1, err)
		}
	}

	var version int
	var dirty bool
	if err := database.Pool.QueryRow(ctx, "SELECT version, dirty FROM schema_migrations").Scan(&version, &dirty); err != nil {
		t.Fatalf("query migration version: %v", err)
	}
	if version < 1 || dirty {
		t.Errorf("unexpected migration state: version=%d dirty=%t", version, dirty)
	}

	var tables int
	err = database.Pool.QueryRow(ctx, `
		SELECT count(*) FROM information_schema.tables
		WHERE table_schema = 'public' AND table_name IN
		('users', 'user_sessions', 'tracks', 'albums', 'artists', 'playlists', 'favorites', 'play_history', 'lyrics')
	`).Scan(&tables)
	if err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if tables != 9 {
		t.Errorf("found %d core tables, want 9", tables)
	}

	// Verify search_vector generated column is usable.
	var hasVector bool
	err = database.Pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_name = 'tracks' AND column_name = 'search_vector'
		)
	`).Scan(&hasVector)
	if err != nil {
		t.Fatalf("check generated column: %v", err)
	}
	if !hasVector {
		t.Error("tracks.search_vector column missing")
	}
}

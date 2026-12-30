package tests

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/musicbox/hlmb/backend/internal/catalog"
	"github.com/musicbox/hlmb/backend/internal/content"
)

// Opt-in PostgreSQL schema/query optimization benchmarks on dedicated scratch databases:
//   MUSICBOX_PG_BENCH_URL='postgres://.../mb_pg_base?sslmode=disable' \
//     go test ./tests -run '^$' -bench 'BenchmarkPGOpt' -benchmem -count=10

func pgBenchPoolAndIDs(b *testing.B) (*pgxpool.Pool, uuid.UUID, uuid.UUID) {
	b.Helper()
	url := os.Getenv("MUSICBOX_PG_BENCH_URL")
	if url == "" {
		b.Skip("set MUSICBOX_PG_BENCH_URL to run PostgreSQL optimization benchmarks")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(pool.Close)
	ctx := context.Background()
	var u0, u25 uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE username='user00'`).Scan(&u0); err != nil {
		b.Fatalf("user00 missing in bench DB: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE username='user25'`).Scan(&u25); err != nil {
		b.Fatalf("user25 missing in bench DB: %v", err)
	}
	return pool, u0, u25
}

func BenchmarkPGOptGenreTracks(b *testing.B) {
	pool, _, _ := pgBenchPoolAndIDs(b)
	cs := catalog.New(pool)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p, err := cs.ListTracks(ctx, catalog.TrackFilter{Genre: "Rock", Limit: 50})
		if err != nil || len(p.Items) == 0 {
			b.Fatalf("ListTracks genre: items=%d err=%v", len(p.Items), err)
		}
	}
}

func BenchmarkPGOptHistory(b *testing.B) {
	pool, u0, u25 := pgBenchPoolAndIDs(b)
	ct := content.New(pool)
	ctx := context.Background()
	b.Run("heavy_user_300k", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			h, err := ct.ListHistory(ctx, u0, 50)
			if err != nil || len(h) != 50 {
				b.Fatalf("ListHistory: len=%d err=%v", len(h), err)
			}
		}
	})
	b.Run("normal_user_14k", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			h, err := ct.ListHistory(ctx, u25, 50)
			if err != nil || len(h) != 50 {
				b.Fatalf("ListHistory: len=%d err=%v", len(h), err)
			}
		}
	})
}

func BenchmarkPGOptTopStats(b *testing.B) {
	pool, u0, u25 := pgBenchPoolAndIDs(b)
	ct := content.New(pool)
	ctx := context.Background()
	for _, sub := range []struct {
		name string
		fn   func(context.Context, uuid.UUID, string, int) ([]map[string]any, error)
	}{
		{"TopTracks_all", ct.TopTracks},
		{"TopAlbums_all", ct.TopAlbums},
		{"TopArtists_all", ct.TopArtists},
	} {
		b.Run(sub.name+"_heavy_300k", func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				r, err := sub.fn(ctx, u0, "all", 20)
				if err != nil || len(r) == 0 {
					b.Fatalf("%s: len=%d err=%v", sub.name, len(r), err)
				}
			}
		})
		b.Run(sub.name+"_normal_14k", func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				r, err := sub.fn(ctx, u25, "all", 20)
				if err != nil || len(r) == 0 {
					b.Fatalf("%s: len=%d err=%v", sub.name, len(r), err)
				}
			}
		})
	}
}

func BenchmarkPGOptRecordPlay(b *testing.B) {
	pool, _, _ := pgBenchPoolAndIDs(b)
	ct := content.New(pool)
	ctx := context.Background()
	var trackID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM tracks WHERE scan_status='active' LIMIT 1`).Scan(&trackID); err != nil {
		b.Fatal(err)
	}
	writerID := uuid.New()
	username := fmt.Sprintf("writer_%d", time.Now().UnixNano())
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, username, display_name, password_hash, role) VALUES ($1, $2, 'Writer Bench', 'hash', 'user')`, writerID, username); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, writerID)
	})
	b.ReportAllocs()
	b.ResetTimer()
	const block = 50
	done := 0
	for done < b.N {
		n := block
		if b.N-done < n {
			n = b.N - done
		}
		b.StopTimer()
		if _, err := pool.Exec(ctx, `DELETE FROM play_history WHERE user_id=$1`, writerID); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		for j := 0; j < n; j++ {
			if err := ct.RecordPlay(ctx, writerID, trackID, 180000, "web"); err != nil {
				b.Fatal(err)
			}
		}
		done += n
	}
	b.StopTimer()
}

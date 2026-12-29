# Backend Optimization & Architecture Audit (Section 5)

Date: **2026-12-29** · Base before optimization: `v1.1.0` line (`23b69a3` with identical benchmark harness) · Toolchain: **Go 1.27.5**, `-race` verified.

All optimizations in this change were **measurement-driven**: we benchmarked and profiled the unmodified code first (CPU, alloc_space, alloc_objects, execution trace, custom SQL `queries/op` counters), applied candidate changes, and accepted **only** changes with statistically significant improvements (`benchstat` p-values). Candidates that increased allocation count or lacked a significant benefit were **rejected and reverted**.

---

## 5.1 Architecture audit

### Package dependency graph & cycles

We computed the internal package graph from `go list -json ./...` and ran Tarjan strongly-connected-components analysis, plus `go build ./...` and `go vet ./...`:

- **Cyclic dependency groups: `[]` (zero cycles).**
- Package layering (DAG):

| Package | Internal dependencies | Responsibility |
|---|---|---|
| `internal/domain` | — | Shared domain types (`User`, `Session`, roles) |
| `internal/config` | — | Env configuration, defaults and validation |
| `internal/observability` | — | Structured logging ring buffer, pprof handler |
| `internal/metadata` | — | Tag + `ffprobe` metadata extraction |
| `internal/streaming` | — | HMAC stream tokens, FFmpeg transcoding & LRU cache |
| `internal/ws` | — | WebSocket hub, connection limits and events |
| `internal/catalog` | — | Read-only catalog queries, search, pagination cursors |
| `internal/content` | — | Playlists, favorites, history, lyrics, M3U import/export |
| `internal/db` | `migrations` | `pgxpool` setup, migration runner |
| `internal/user` | `domain` | User persistence and validation |
| `internal/auth` | `config`, `domain`, `user` | JWT, sessions, Argon2id password hashing, lockout |
| `internal/library` | `metadata` | Library roots, scanner, reconciliation, metadata overrides |
| `internal/httpapi` | `auth`, `catalog`, `config`, `content`, `domain`, `library`, `observability`, `streaming`, `user`, `ws` | HTTP routing, middleware, handlers, error mapping |

`httpapi` composes stores; lower-level stores do **not** import `httpapi` or each other.

### File size & cohesion (structural split, zero logic change)

Two monolithic files were split along existing domain boundaries using a Go AST splitter (`go/parser` + `go/printer` + `goimports`) and verified with exact function-count parity and full `go test -race ./...`:

| Old file (lines) | New files (lines) |
|---|---|
| `internal/library/store.go` (**1213**) | `store.go` (**93** — store, shared errors/helpers), `store_roots.go` (**127**), `store_scans.go` (**156**), `store_upsert.go` (**507** — transactional batch upserts), `store_tracks.go` (**530** — metadata overrides & track queries) |
| `internal/catalog/catalog.go` (**801**) | `catalog.go` (**143** — types & filter validation), `catalog_tracks.go` (**237** — track SQL & pagination), `catalog_albums_artists.go` (**279**), `catalog_search.go` (**112**), `catalog_cursor.go` (**142**) |

- Function count unchanged (`library`: 32 → 32; `catalog`: 22 → 22).
- Exported types and signatures are **byte-identical**. Cohesive transactional methods (e.g. batch upsert transaction) were intentionally kept intact rather than fragmented into artificial micro-services.

### Errors, context, concurrency, mutexes, resource lifecycle

- **Error handling:** domain sentinel errors (`ErrValidation`, `ErrNotFound`, `ErrConflict`, `ErrForbidden`, `ErrInvalidCursor`) and `pgconn.PgError` codes (`23505` → 409, `23503`/`23514` → 400, `57014` → 504) are mapped centrally in `httpapi.handleServiceError`. Raw SQL errors never leak to clients (unit-tested by asserting absence of `SQLSTATE`/`duplicate key value` in response bodies). `context.Canceled` maps to `408 request_canceled` without emitting server error logs; `context.DeadlineExceeded` maps to `504`.
- **Context execution:** HTTP handlers pass `r.Context()` down to store/pgx calls. Remaining `context.Background()` calls in `internal/` belong to background-service lifecycles (janitor advisory-lock unlock in `defer` with a fresh 3s timeout so unlock succeeds during shutdown, scheduler fallback, transcode worker manager lifetime, WS hub sweep lifetime) — not per-request handlers. **New:** `Search` wraps concurrent subqueries with `errgroup.WithContext(ctx)` so client disconnect or any single failing query cancels all sibling DB queries immediately.
- **Goroutines, mutexes & races:** full suite passes with `-race` (PostgreSQL 16 integration + concurrency tests). Background goroutines (janitor, scanner manager, transcode workers, WS hub sweep, WS pumps) have explicit context cancellation and shutdown paths. Janitor uses PostgreSQL advisory locks (`pg_advisory_lock` / unlock in `defer`) so only one backend instance performs retention cleanup across replicas.
- **Bounded caches / memory growth (no unbounded growth found):**
  - `ipRateLimiter`: fixed-window buckets capped at `maxKeys = 100,000` with expired-window eviction and oldest-10% eviction fallback.
  - Transcode cache: bounded by `MUSICBOX_TRANSCODE_CACHE_MAX_MB` (size LRU) and `MUSICBOX_TRANSCODE_CACHE_MAX_AGE` with TTL sweeps; `MUSICBOX_TRANSCODE_MAX_CONCURRENCY` caps simultaneous FFmpeg processes.
  - Concurrent stream guard `streamLimit`: atomic counter with hard cap `MaxConcurrentStreams` (`503` + `Retry-After` above cap).
  - Log ring buffer: fixed capacity (`1000` entries). M3U input is validated for UTF-8/NUL and deduplicated (`map[uuid.UUID]bool` per request only).
- **Graceful shutdown:** `main.go` uses `signal.NotifyContext` (`SIGINT`/`SIGTERM`), then concurrently drains `http.Server.Shutdown` (12s timeout) and `srv.Shutdown` (stops scans, transcodes and WS hub), closes lingering connections and only then closes `pgxpool` (`defer database.Close()`). The new pprof listener (when enabled) is drained in the same shutdown group and force-closed after timeout. Verified live: process exits with code `0` on `SIGTERM`.

---

## 5.2 Profiling & measurement methodology

- **Environment:** AMD Ryzen 3 3200G (4 threads), Linux amd64, PostgreSQL 16-alpine container on loopback (`127.0.0.1:5439`).
- **Dataset:** **100,000 active tracks**, **12,500 albums**, **2,000 artists**, `track_artists` links, seeded via `pgx.CopyFrom` into a **dedicated scratch database** (`musicbox_backend_opt_bench`), followed by `ANALYZE`. Seeder populates `search_text` using the exact same formula as the production scanner (`Title + albumTitle + artistName`).
- **Benchmark harness (kept in repo, opt-in so CI never runs it by accident):**
  - `backend/tests/backend_opt_bench_test.go` (`MUSICBOX_BENCH_DATABASE_URL` required): `BenchmarkOptSearch`, `BenchmarkOptListTracksCursor`, `BenchmarkOptImportM3U`, `BenchmarkOptSearchSequentialRef`. A `pgx.QueryTracer` counts actual SQL queries per operation and reports custom metric **`queries/op`**.
  - Pure microbenchmarks (no DB needed): `backend/internal/catalog/pure_bench_test.go` (`BenchmarkPureEscapeLikePattern`, `BenchmarkPureCursorEncodeDecode`) and `backend/internal/httpapi/response_bench_test.go` (`BenchmarkPureWriteJSONTrackLike`, `BenchmarkPureDecodeJSONUpdate`).
  - Statistical comparison: **`benchstat`** (`golang.org/x/perf/cmd/benchstat`) with `-count=10` samples per benchmark so confidence intervals and p-values are computed (not single runs).
- **Profiling used:**
  - CPU: `pprof` `-cpuprofile` + live `go tool pprof .../debug/pprof/profile?seconds=N` (under HTTP load).
  - Memory: `alloc_space` and `alloc_objects` profiles (`-memprofile`, live `/debug/pprof/heap`).
  - Goroutines: `/debug/pprof/goroutine?debug=1` on live server + full goroutine dump analysis when debugging a test connection-pool cleanup hang (which turned out to be a missing `.Scan()` on a test `QueryRow` fixture, not a backend leak — fixed with a test assertion).
  - Execution trace: `-trace` flag captured for baseline verification.

### Reproduction commands

```bash
# 1. DB benchmarks on a dedicated scratch DB (never point at a real/production DB)
export MUSICBOX_BENCH_DATABASE_URL='postgres://musicbox:musicbox@127.0.0.1:5439/musicbox_backend_opt_bench?sslmode=disable'
go test ./tests -run '^$' -bench 'BenchmarkOpt(Search|ListTracksCursor|ImportM3U)' \
  -benchmem -count=10 -benchtime=300ms > after-db.txt

# 2. Pure microbenchmarks (no DB needed)
go test ./internal/catalog ./internal/httpapi -run '^$' -bench 'BenchmarkPure' \
  -benchmem -count=10 -benchtime=500ms > after-pure.txt

# 3. Statistical comparison against saved before-*.txt files
go run golang.org/x/perf/cmd/benchstat@latest before-db.txt after-db.txt

# 4. Profile a benchmark process with pprof (binary written outside repo via -o)
go test -c -o /tmp/mb-tests.test ./tests
(cd /tmp && ./mb-tests.test -test.run '^$' -test.bench BenchmarkOptSearch -test.benchtime=2s \
  -test.cpuprofile=/tmp/cpu.pprof -test.memprofile=/tmp/mem.pprof -test.outputdir=/tmp)
go tool pprof -top -nodecount=25 /tmp/cpu.pprof
go tool pprof -top -sample_index=alloc_space /tmp/mem.pprof
```

### Live pprof diagnostics (optional, loopback-only and OFF by default)

To avoid exposing memory dumps and profiles on the public API, pprof is served on a **separate, loopback-only listener** controlled by `MUSICBOX_PPROF_ADDR` (default empty = **disabled**). Config validation rejects non-loopback bind addresses (`0.0.0.0`, LAN IPs) with an error, and it is **never** mounted behind Nginx `/api/` or `/debug/`.

```bash
# On server: set MUSICBOX_PPROF_ADDR=127.0.0.1:6060 in .env and restart backend
# From admin workstation: tunnel over SSH (no public exposure)
ssh -L 16060:127.0.0.1:6060 root@<server>

go tool pprof -top "http://127.0.0.1:16060/debug/pprof/profile?seconds=30"   # 30s CPU profile
go tool pprof -top "http://127.0.0.1:16060/debug/pprof/heap"                  # heap in-use
go tool pprof -top "http://127.0.0.1:16060/debug/pprof/allocs"                # cumulative allocations
go tool pprof -top "http://127.0.0.1:16060/debug/pprof/goroutine"             # goroutine stacks
go tool pprof -top "http://127.0.0.1:16060/debug/pprof/mutex"                 # mutex contention
curl -s "http://127.0.0.1:16060/debug/pprof/goroutine?debug=1" | head -40     # plain-text goroutine stacks
curl -s -o trace.out "http://127.0.0.1:16060/debug/pprof/trace?seconds=5" && go tool trace -top trace.out
```

Verified live against a real `cmd/server` process: index returns HTTP 200, idle server shows 11 goroutines, `go tool pprof` downloads CPU (under HTTP load: `Total samples = 130ms` non-zero) and heap profiles (64 MiB Argon2 blocks visible), and server shuts down with exit code 0 on SIGTERM.

---

## 5.2 / 5.3 Optimizations & measured results

Hardware/dataset as above. `benchstat` **n=10** per benchmark (confidence intervals shown; `p=0.000` means `p < 0.001`).

### Change 1 — `ImportM3U`: one batched `INSERT ... SELECT` instead of `2N+` SQL round-trips (5.3 fewer queries)

**Before (profiled):** for a playlist of N track references, `ImportM3U` ran `SELECT EXISTS(...)` per track plus `INSERT` with a nested `COALESCE((SELECT max(position)+1 ...))` **per row** — for 200 track refs (202 unique input refs, 200 active) this produced **407 SQL round trips** and O(N²) `MAX(position)` rescans inside the transaction.

**After:** inside the **same transaction** and the **same `SELECT owner_id FROM playlists ... FOR UPDATE` row lock**, one statement:
- `WITH base` computes `COALESCE(MAX(position)+1, 1)` once;
- `unnest($2::uuid[]) WITH ORDINALITY` joined to `tracks t ON t.id = u.track_id AND t.scan_status='active'` preserves `ParseM3U`'s deduplicated input order while filtering to active tracks;
- `row_number() OVER (ORDER BY u.ord)` assigns contiguous positions `next_pos + rn - 1` (all distinct, satisfying `PRIMARY KEY (playlist_id, position)`);
- `INSERT ... RETURNING` inside a CTE counted via `SELECT count(*)` returns exact `added` in one round trip.

Still returns `ErrValidation` on invalid UTF-8/NUL, `"no valid track references found"` on empty parsed list, `ErrNotFound` for missing playlist, `ErrForbidden` for non-owner, and touches `playlists.updated_at` on success.

| Metric (`ImportM3U`, 200 tracks) | Before | After | Delta (`benchstat`) |
|---|---:|---:|---:|
| SQL **`queries/op`** | **407.0** | **6.0** | **−98.53%** (`p=0.000`) |
| Latency (`sec/op`) | 68.11 ms ± 3% | 16.36 ms ± 4% | **−75.99%** (`p=0.000`, 4.16× faster) |
| Allocated bytes (`B/op`) | 581.9 KiB | 164.8 KiB | **−71.68%** (`p=0.000`) |
| Allocations (`allocs/op`) | 18,547 | 4,383 | **−76.37%** (`p=0.000`) |

**Verified by tests:** positions `5, 10` then appended `11, 12, 13` (contiguous from `max+1` despite gaps), exact input order of active tracks, skipping nonexistent and `scan_status != 'active'` tracks, deduplicating input IDs, second import continuing at `14`, non-owner rejection.

### Change 2 — `Search`: concurrent independent subqueries with shared cancellation (5.2 blocking operations, 5.3 response time)

**Before:** `tracks` (2 DB queries: `to_tsvector` lexeme extraction + page query), `albums` (1 query) and `artists` (1 query) ran strictly sequentially — wall time ≈ `sum(T)`. Typical real `Search` did **4 SQL queries** sequentially (~5 on typo fuzzy fallback).

**After:** `tracks`, `albums` and `artists` run concurrently via `errgroup.WithContext(ctx)`. `ValidateSearchQuery` and `limit` normalization still run first synchronously, preserving `ErrInvalidFilter` validation responses. Wall latency approaches `max(T_tracks, T_albums, T_artists)` instead of their sum. Result shape and ordering (`SearchResult{Tracks, Albums, Artists}`) are unchanged.

| `Search` query (`Search` 20 results) | Before (`ns/op` median) | After (`ns/op` median) | Latency delta | `B/op` delta |
|---|---:|---:|---:|---:|
| `Midnight Blue` | 8.475 ms | 4.352 ms | **−48.65%** (`p=0.000`) | −25.58% (`p=0.000`) |
| `Midnight` | 8.294 ms | 4.271 ms | **−48.50%** (`p=0.000`) | −25.70% (`p=0.000`) |
| `Neon Blu` (fuzzy typo) | 19.99 ms | 14.45 ms | **−27.73%** (`p=0.000`) | −33.12% (`p=0.000`) |
| `Ночь Тишина` | 10.88 ms | 7.19 ms | **−33.94%** (`p=0.000`) | −29.15% (`p=0.000`) |
| `Abbey` | 7.78 ms | 4.25 ms | **−45.42%** (`p=0.000`) | −29.61% (`p=0.000`) |
| `Silver Ocean` | 8.00 ms | 4.30 ms | **−46.32%** (`p=0.000`) | −29.68% (`p=0.000`) |
| `!!!` (pure symbols, full `LIKE` scan) | 33.55 ms | 36.63 ms | **+9.17%** (`p=0.029`) — see note | −52.14% (`p=0.000`) |

**Honest trade-off note on `q="!!!"`:** a pure-symbol query has no FTS lexemes and no trigrams, so tracks/albums/artists all run unindexed `LIKE '%!!!%'` table scans. Running three full-table scans concurrently on a 4-core host competes for CPU (`36.63 ms` vs sequential reference `33.70 ms`, +8–9%), whereas six indexed FTS/prefix/fuzzy query classes get **28–49% faster** and all classes allocate **25–52% fewer bytes**. We deliberately did **not** add special-case branching for symbol-only queries (5.1 simplicity) and document this measured trade-off.

### Change 3 — Track `SELECT`: one artist `LATERAL` lookup per row instead of two correlated subqueries (5.2 inefficient SQL/copies)

**Before:** `trackSelectCols` ran the correlated subquery `(SELECT a.name FROM track_artists ... WHERE role='main' LIMIT 1)` **twice per row** (once for `artist`, once inside `COALESCE(aa.name, ...)` for `album_artist`). Additionally `ListTracks` duplicated the `FROM ... LEFT JOIN ...` string by hand instead of sharing `trackFrom`.

**After:** single `LEFT JOIN LATERAL (... LIMIT 1) ma ON true` in a shared `trackJoins` constant (used by both `trackFrom` and `ListTracks` page query — removing string duplication), referenced by `COALESCE(ma.name, 'Unknown Artist')` and `COALESCE(aa.name, ma.name, 'Unknown Artist')`. Identical rows, order, NULL semantics and JSON output; all existing catalog/content tests pass.

| `ListTracksCursor` (50 tracks/page) | Before | After | Delta |
|---|---:|---:|---:|
| `first_title` | 2.692 ms | 2.481 ms | **−7.85%** (`p=0.000`) |
| `deep_cursor_title` | 2.762 ms | 2.538 ms | **−8.14%** (`p=0.000`) |
| `first_added` | 2.689 ms | 2.485 ms | **−7.57%** (`p=0.000`) |
| `deep_cursor_added` | 2.800 ms | 2.588 ms | **−7.59%** (`p=0.000`) |
| `first_year` | 2.756 ms | 2.535 ms | **−8.01%** (`p=0.000`) |
| `deep_cursor_year` | 2.867 ms | 2.640 ms | **−7.90%** (`p=0.000`) |
| `queries/op` | **1.000** (unchanged) | **1.000** | no extra queries |

### Change 4 — Package-level `strings.Replacer` (5.2 excessive allocations)

**Profile finding:** `BenchmarkPureEscapeLikePattern` spent **2.11 µs and 6,848 B (10 allocs)** per call, and `strings.(*Replacer).build` appeared at **14.08 MB** in the allocation profile because `escapeLikePattern` and `buildTSQueryText` constructed a new `strings.Replacer` (trie build) on every search query.

**After:** `strings.Replacer` is documented safe for concurrent use after construction — moved to package-level `likePatternEscaper` and `tsQueryEscaper`.

| Pure microbench (`n=10`) | Before | After | Delta |
|---|---:|---:|---:|
| `escapeLikePattern` `sec/op` | 2.106 µs | 0.423 µs | **−79.91%** (`p=0.000`) |
| `escapeLikePattern` `B/op` | 6,848 B | 88 B | **−98.71%** (`p=0.000`) |
| `escapeLikePattern` `allocs/op` | 10 | 3 | **−70.00%** (`p=0.000`) |

Post-optimization allocation profile: `strings.(*Replacer).build` **completely disappears** from top allocators. Combined with LATERAL/Search improvements, `Search` requests allocate **25–33% fewer bytes** overall.

---

## Rejected candidates (not applied — measured and not good enough)

Following "do not optimize without measurements", we **rejected** the following candidate changes and left the code unchanged:

1. **`scanTrack` via `pgtype.UUID` / `pgtype.Int4` / `pgtype.Float8` wrapper locals:** reduced allocated bytes by `−2.91%` and `sec/op` by `−2.28%`, **but increased `allocs/op` by `+3.57%` (`p=0.000`)**. Cause: taking addresses of 11 distinct local wrapper structs forces each wrapper to escape to the heap separately through `row.Scan(...any)`, whereas original `&t.Year` pointers point into the single already-allocated `Track` struct. Higher GC object churn for marginal speed — reverted to original 8-line `scanTrack`. Resulting `ListTracks` `B/op` and `allocs/op` remain unchanged (`~` in `benchstat`).
2. **JSON serialization (`writeJSON` / `decodeJSON`) micro-changes:** microbenchmarks `PureWriteJSONTrackLike` and `PureDecodeJSONUpdate` showed `benchstat` **`~` (no significant difference, `p > 0.09`)** before vs after testing; `writeJSON` already streams via `json.Encoder` (pool-backed encode state) and `decodeJSON` uses `DisallowUnknownFields` + `MaxBytesReader` (needed for security). Left unchanged rather than adding risky pooling code.
3. **Cursor encode/decode:** `PureCursorEncodeDecode` `~` (`p=0.912` after run) — small cursor overhead amortized by fast SQL query; unchanged.

---

## 5.3 API compatibility, authorization, caching & contracts

- **Routes, methods, path params, security schemes and JSON schemas:** **100% unchanged** — verified by `python3 scripts/verify-openapi.py --include-infra --strict-param-names --strict-security` (**78/78 routes match**, 0 warnings).
- **API response bodies and ordering:** `Search` concurrent execution returns identical `SearchResult` slices to sequential calls (asserted with `reflect.DeepEqual` on real PostgreSQL data, non-empty `Tracks`, `Albums`, `Artists` — tested). `ListTracks` cursor tokens, ordering, `next_cursor` format and `omitempty` pointer fields unchanged. `ImportM3U` returns identical `added` integer and writes identical rows.
- **Authorization:** unchanged — `GET /client-downloads` still requires any authenticated user, `PUT /admin/client-downloads` still requires admin (`s.authenticate` + `requireRole(admin)`), `Auth.Authenticate` still performs its single `user_sessions JOIN users` query with live `revoked_at`/`expires_at`/`is_active` checks on **every** protected request (we deliberately did not add user/session caching that would weaken revocation guarantees).
- **Cancellation semantics:** HTTP handlers pass `r.Context()` into pgx; cancelled client connections abort in-flight catalog queries and cancel sibling `Search` queries via `errgroup` context. Cancellation unit/integration tests assert prompt non-nil error return (<1s, observed <1ms).
- **Request volume & latency summary:**
  - Playlist M3U import: **407 → 6** SQL queries per 200-track import (−98.5%), **−76%** wall time.
  - Search: same query count, **−28% to −49%** latency on real queries via concurrency, **−25% to −33%** fewer allocated bytes.
  - Track list/cursor pagination: **−7.6% to −8.1%** latency with **1** SQL query per page.

---

## N+1 & error/cancellation audit sweep results (whole `internal/`)

A brace-balanced AST-like scan of `backend/internal/` non-test files found every `.Query` / `.QueryRow` / `.Exec` inside `for` loops (10 occurrences total after the M3U fix):

| Location | Why it is NOT per-item N+1 |
|---|---|
| `content/store.go` `br.Exec()` in loop (1) | `pgx.Batch` — queued items sent in one network round trip |
| `library/store_upsert.go` `br.QueryRow()` / `br.Exec()` in loops (4) | `pgx.Batch` / batch results — batched upserts |
| `library/store_upsert.go` `tx.Exec(... unnest($1))` in loop (1) | **Chunked array upload** (chunks of 10,000 hashes) with `ctx.Err()` check — bounded batches, not per-row |
| `httpapi/janitor.go` `conn.Exec(DELETE ... LIMIT $n)` in loops (3) | Background retention maintenance: `janitorMaxBatches` cap per run, fixed batch size `LIMIT`, breaks when `< batchSize` rows deleted, checks `ctx.Err()` each iteration — intentional short-transaction batch deletion to avoid long locks |

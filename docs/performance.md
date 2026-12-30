# Performance, Load & Optimization Verification Report

Measured on the real implementation — no synthetic "estimated" numbers. All commands and datasets are reproducible from the repository.

## Environment & dataset

- **Host:** AMD Ryzen 3 3200G (4 CPU threads), 29 GB RAM (PipeWire/PulseAudio desktop session), Linux, PostgreSQL **16-alpine** in rootless Podman.
- **Scale DB dataset (`TestScalePerf100k`, dedicated `musicbox_backend_scale` DB):**
  - **100,000 tracks**, **10,000 albums**, **2,000 artists**, **200,000 `track_artists` links** (`main` + `album_artist` rows) inserted via `pgx.CopyFrom` in **23.26 s** (including schema/migration checks; bulk row insert stage measured end-to-end).
  - Adversarial repetition: track titles drawn from a small word pool (`20` base words) with `i % 2500` suffixes (many duplicate titles and repeated artist/album words), plus deliberate **`added_at` timestamp ties (groups of 10 tracks share exact timestamps)** to stress composite cursor tie-breaking, and Cyrillic titles (`Ночь Тишина …`) every 100th row. Real family libraries have far higher title uniqueness than this generator.
- **Real-file scan dataset:** **2,000 valid 1-second PCM WAV files** generated on disk, walked by the production scanner and passed through **actual `ffprobe` / tag metadata extraction** and batch PostgreSQL upserts (not mock DB rows).
- **Query timings** were measured with Go's `catalog.Store` production methods (`ListTracks`, `ListAlbums`, `ListArtists`, `Search`) against the production SQL (partial cursor indexes from migration `000003`, tsvector GIN index, trigram GIN index).

## 1. Large-library catalog pagination (100k tracks)

Keyset/cursor pagination using partial indexes (`000003_perf_hardening.up.sql`):

| Workload | Pages / samples | p50 | p95 | Mean | Correctness |
|---|---:|---:|---:|---:|---|
| Full traversal `sort=added&order=desc&limit=200` | 500 pages | 5.31 ms | 7.42 ms | 5.59 ms | **100,000 unique IDs**, 0 duplicates, 0 skipped |
| Full traversal `sort=title&order=asc&limit=200` | 500 pages | 5.50 ms | 7.49 ms | 5.73 ms | **100,000 unique IDs**, 0 duplicates |
| Full traversal `sort=year&order=desc&limit=200` | 500 pages | 5.27 ms | 7.39 ms | 5.58 ms | **100,000 unique IDs** (ties on `COALESCE(year,-9999), added_at, id` handled) |
| First 50 pages `limit=50`, `added desc` | 50 | 2.61 ms | 3.98 ms | 2.85 ms | — |
| First 50 pages `limit=50`, `added asc` | 50 | 2.56 ms | 3.22 ms | 2.65 ms | — |
| First 50 pages `limit=50`, `title asc` | 50 | 2.67 ms | 4.08 ms | 2.87 ms | — |
| First 50 pages `limit=50`, `title desc` | 50 | 2.72 ms | 4.39 ms | 3.02 ms | — |
| First 50 pages `limit=50`, `year desc` | 50 | 2.62 ms | 4.38 ms | 2.93 ms | — |
| First 50 pages `limit=50`, `year asc` | 50 | 2.62 ms | 4.08 ms | 2.83 ms | — |
| Full album traversal `limit=200` | 50 pages (0.30 s total) | — | — | — | **10,000 unique albums**, 0 duplicates (regression test for fixed `created_at` cursor bug) |
| Full artist traversal `limit=200` | 10 pages (0.56 s total) | — | — | — | **2,000 unique artists**, 0 duplicates |

Representative `EXPLAIN (ANALYZE, BUFFERS)` plans after `ANALYZE`:

- `list_tracks_added_cursor` (`WHERE scan_status='active' AND (added_at,id) < (...)` `ORDER BY added_at DESC, id DESC LIMIT 51`):
  - `Limit -> Index Only Scan using tracks_active_added_idx` (`Heap Fetches: 0`), Execution Time **0.03 ms**.
- `list_tracks_title_cursor` (`(title_normalized, id) > (...)` `ORDER BY title_normalized ASC, id ASC`):
  - `Limit -> Index Only Scan using tracks_active_title_idx` (`Heap Fetches: 0`), Execution Time **0.07 ms**.
- `genre_lower_cursor`:
  - `Index Scan` on added index with incremental sort + filter, Execution Time **0.33 ms**.
- Standalone trigram `title_normalized % 'Midnight'` `LIMIT 50`:
  - Bitmap/index-assisted matching (or short scan for high-hit common token), Execution Time **2.52 ms** in the 100k sample.

`BenchmarkScaleListTracksCursor` (page 1 `sort=title`, `limit=50`, run after real scan on ~102k rows): **2.80 ms/op** (`2,795,825 ns/op`).

## 2. Search behavior & optimization findings (100k+ tracks)

Search was profiled and redesigned after measurement found two real PostgreSQL pitfalls:

1. **Original `t.id IN (4-branch UNION …)`** materialized tens of thousands of matching IDs per page and hashed them against a full outer table scan -> **~220 ms p50** for common terms (`Midnight` p50 **220.6 ms**, `Neon Blue` **178.9 ms** before optimization).
2. **Cross-index `OR` with SQL `string_agg`/subquery RHS (`InitPlan` `PARAM_EXEC`)**: planner rejected GIN `Index Cond` and fell back to scanning `tracks_added_idx` while filtering **101,960 rows** to find 21 matches (~75–134 ms).
3. **Non-trigram symbol strings (`'!!!'`, `'%'`)**: `pg_trgm` only indexes alphanumeric trigrams, so `%` similarity on symbol-only strings scans all rows (~167 ms), and empty `tsquery` without `numnode > 0` degrades GIN scans.

Final architecture (`backend/internal/catalog/catalog.go`):
- Prefix tsquery text is built in Go from server dictionary lexemes (`SELECT tsvector_to_array(to_tsvector('simple', $1))`) and passed as a single **external string parameter `$N`** to `to_tsquery('simple', $N)` combined with exact+prefix OR in one tsquery AST. This keeps RHS `PARAM_EXTERN`-only -> **GIN `Index Cond` and `BitmapOr(tsvector GIN, trgm GIN)`** are chosen reliably.
- `LIKE` is only used for substring when ≥3 alphanumeric runes exist (or symbol-only `LIKE`-only mode with `%`/`_`/`\` wildcard escaping). Short 1–2 letter words use pure FTS/prefix GIN.
- Trigram `%` similarity **fallback** runs only when the first page of primary FTS+`LIKE` returned 0 tracks (typo case) or for a cursor explicitly flagged `fz` (consistent fuzzy pagination).
- Pagination itself stays **exact** keyset over page IDs (`WITH page_ids AS MATERIALIZED (SELECT t.id FROM tracks t WHERE ... ORDER BY ... LIMIT N)` then enriching only those `N` rows by PK and computing album/artist `count(*)` only for the page rows via `page_albums` / `page_artists` CTEs).

### Measured end-to-end `cs.Search` (`limit=20` per category)

Two measurement modes are reported transparently (both real runs on the same code):

**(a) Go benchmarks (`-benchtime=3s`, warm pooled prepared statements, ~102k tracks):**

| Benchmark target (`q` values: `Midnight`, `Neon Blue`, `Neon Blu`, `Ночь Тишина`, `Abbey`, `!!!`, `& \| : ( )`, `Silver Ocean`, `Midnigt`) | Mean latency/op | Notes |
|---|---:|---|
| `BenchmarkScaleSearch` (`"Midnight Blue"`, full 3-category `Search`) | **20.06 ms** | down from ~160 ms in first pass |
| `q00` `"Midnight"` | 14.19 ms | |
| `q01` `"Neon Blue"` | 18.11 ms | |
| `q02` `"Neon Blu"` | 17.49 ms | |
| `q03` `"Ночь Тишина"` (Cyrillic) | 48.46 ms | pooled generic-plan variance |
| `q04` `"Abbey"` (album-title match) | 29.17 ms | |
| `q05` `"!!!"` (symbols-only `LIKE` scan) | 42.37 ms | worst-case non-word literal |
| `q06` `"& \| : ( )"` (symbols-only) | 42.29 ms | worst-case non-word literal |
| `q07` `"Silver Ocean"` | 17.91 ms | |
| `q08` `"Midnigt"` (typo -> trigram fallback) | 19.69 ms | includes fuzzy fallback |

Breakdown of `ListTracks` alone (tracks search): `Midnight` ~**4.5 ms**, `Abbey` **~3.0 ms** (was **74.6 ms** before page-ID/external-tsquery optimization), fuzzy `Midnigt` **~10 ms**, symbol-only `!!!` **~33–38 ms**.

**(b) Single-iteration loop in `TestScalePerf100k` (30 sequential `Search` calls per query after bulk seeding; more pool-connection/generic-plan variance):**

| Query | p50 | p95 |
|---|---:|---:|
| `Midnight` | 10.29 ms | 14.16 ms |
| `Neon Blue` | 13.39 ms | 16.66 ms |
| `Neon Blu` | 12.93 ms | 15.37 ms |
| `Silver Ocean` | 13.36 ms | 15.69 ms |
| `Ночь Тишина` | 41.22 ms | 44.48 ms |
| `!!!` | 39.55 ms | 42.01 ms |
| `& \| : ( )` | 39.65 ms | 41.86 ms |
| `Abbey` | 89.48 ms | 91.64 ms |

*Interpretation:* common English/alphanumeric search terms are ~10–20 ms p50 end-to-end for 3 categories on 4 CPU cores even with pathological duplicate-heavy synthetic titles. The `Abbey` outlier in mode (b) and Cyrillic/symbol p95 variations come from PostgreSQL switching pooled prepared statements from custom to generic plans (where parameter values are unknown at planning time and multi-index `OR` selectivity estimates degrade). Overall p50 for normal search is comfortably inside the ~50 ms interactive budget; symbol-only search (~35–42 ms) and rare generic-plan outliers remain bounded without 5xx errors. All correctness properties (no duplicate/missing items across pages, exact wildcard literal matching, Cyrillic/typo handling, punctuation returning 200 never 500) are verified by automated tests.

## 3. Real-file library scanner throughput

Measured on **2,000 real WAV files** scanned by production `library.Scanner` (workers=4, batchSize=64) with real `ffprobe` metadata extraction and PostgreSQL transactions:

| Scan scenario | Wall time | Throughput | Added | Updated | Errors | Removed |
|---|---:|---:|---:|---:|---:|---:|
| **Cold full scan** (all 2,000 new files extracted via `ffprobe`, batch upserted) | **30.95 s** | **64.6 tracks/s** | 2,000 | 0 | 0 | 0 |
| **Incremental unchanged scan** (size+mtime match -> skip metadata extraction; reconcile seen hashes) | **56.5 ms** (56 ms JSON rounded) | **~35,370 tracks/s** | 0 | 0 | 0 | 0 |
| **Partial rescan** (5% files = 100 files touched with new mtime; only those 100 re-extracted and batch-updated) | **1.66 s** | — (only 100 files extracted) | 0 | 100 | 0 | 0 |

*Scale projection (labeled as projection, not measured):* unchanged incremental scans are walk/stat/reconciliation bound (~35k files/s measured), so an unchanged **100,000-file** library rescan is on the order of a few seconds on similar storage/CPU, while a cold 100k audio scan is dominated by `ffprobe` process spawn (~65 tracks/s with 4 workers ≈ ~25 minutes wall time; configurable `MUSICBOX_SCAN_WORKERS` up to 64 for hosts with more cores/IO parallelism). Only changed files consume `ffprobe` CPU on periodic rescans.

## 4. Concurrency, load & race verification

All run under **Go race detector (`-race`)** against real PostgreSQL 16 and real HTTP server (`httptest.NewServer` — actual TCP sockets, not just `httptest.ResponseRecorder`):

- **`TestLoadConcurrentMultiUserIsolation`:** **20 users** created and logged in concurrently, **10 steps × 20 users = 200 concurrent workflow steps** (private playlists, favorites, profile, search/catalog requests) + 80 seeded tracks — all succeed, per-user data strictly isolated (no cross-user visibility/mutation), 0 data races.
- **`TestLoadConcurrentPlaylistAddTrackAndReorder`:** **50 concurrent `AddTrack`** (distinct tracks) -> **all 50 `204`** (row-lock `FOR UPDATE` serialization prevents PK position conflicts); then **20 concurrent adds of the same track** -> all `204`, positions 51..70 unique; concurrent reorder checks pass.
- **`TestLoadConcurrentRangeStreamingAndTranscode`:** **32 concurrent `Range` requests** reading disjoint byte ranges simultaneously -> all `206` and **byte-for-byte equal** to on-disk file slices; concurrent same-track transcode requests -> single-flight FFmpeg execution and identical cached output with bounded active FFmpeg count.
- **`TestLoadConcurrentStreamCapBurst`:** `MaxConcurrentStreams=3` (3 slots held) + burst of **16 concurrent stream requests** -> excess requests get `503 stream_limit_reached` + `Retry-After` cleanly, released slots recover (`16/16` rejected while 3 slots held in burst assertion).
- **Refresh rotation race (`TestConcurrentRefreshCASExactlyOneWinner`):** concurrent refresh with the same token -> **at most one `200`**, losers get `401` (`refresh_token_hash` CAS).
- **WebSocket stress:** `TestHubMaxClientsConcurrentHandshakesNeverOvershoot` (50 simultaneous handshakes at `MaxClients=5` held open until all dials finish -> **exactly 5 × 101 and 45 × 503** across 5 rounds) and `TestHubConcurrentPublish100ClientsRace` (100 concurrent clients with publishes); entire `internal/ws` package also passed **10 consecutive `-race` runs**.

## 5. Test counts, coverage & static gates (final backend run)

Command (dedicated test DB URL, migrations applied automatically, DB integration tests enabled):

```bash
go vet ./...
go test -count=1 -race -v -coverpkg=./internal/... -coverprofile=coverage.out ./...
```

- `gofmt -l .`: **empty**.
- `go vet ./...`: **0 findings**.
- `go test -race` (PostgreSQL integration enabled, final run `-v -coverpkg=./internal/...`): **97 top-level PASS, 0 FAIL, 2 SKIP** (plus subtests); **0 data races**. The **only 2 skipped tests** are intentionally opt-in scale suites (`TestScalePerf100k` and `TestScaleSearchStepsDiag`, both require `MUSICBOX_SCALE_TEST=1` so regular CI runs do not insert 100k rows); both were executed explicitly and passed (see above).
- **Coverage (`-coverpkg=./internal/...`, cross-package integration coverage included):** **79.6% of statements** (`4056/5095` covered statement units, confirmed identically by `go tool cover` and block-merged profile parsing of the final `-v` run).
  - `auth` 80.5%, `catalog` 81.1%, `config` 90.6%, `content` 79.4%, `db` 72.5%, `httpapi` 77.2%, `library` 78.4%, `metadata` 65.9%, `observability` 64.7%, `streaming` 85.9%, `user` 82.2%, `ws` 93.4%.
  - `cmd/server` main binary lifecycle (migration bootstrap, SIGTERM graceful shutdown, HTTP serving) is additionally verified by an external-process test (`TestServerBinarySIGTERMGracefulShutdownAndBootstrap`), which executes the compiled binary as a child process (outside in-process coverage accounting).

## 6. Reproduce

```bash
cd backend
export MUSICBOX_TEST_DATABASE_URL='postgres://musicbox:musicbox@127.0.0.1:5439/DEDICATED_TEST_DB?sslmode=disable'
go vet ./...
go test -race -count=1 -coverpkg=./internal/... -coverprofile=coverage.out ./...

# Scale 100k (use a SEPARATE dedicated scale DB — truncates library tables):
MUSICBOX_SCALE_TEST=1 MUSICBOX_SCALE_SCAN_TEST=1 \
MUSICBOX_TEST_DATABASE_URL='postgres://musicbox:musicbox@127.0.0.1:5439/musicbox_backend_scale?sslmode=disable' \
  go test -count=1 -v -run '^TestScalePerf100k$' ./tests -timeout=15m

# Benchmarks (after seeding above):
MUSICBOX_SCALE_TEST=1 \
MUSICBOX_TEST_DATABASE_URL='postgres://musicbox:musicbox@127.0.0.1:5439/musicbox_backend_scale?sslmode=disable' \
  go test -count=1 -run '^$' -bench 'BenchmarkScale' -benchmem -benchtime=3s ./tests
```

## 7. Client & on-device runtime verification (Android KVM emulator, Web, Container Stack)

Full evidence and command lines are in [`release-checklist.md`](release-checklist.md):

- **Web:** Vitest **103/103** (13 files), `tsc --noEmit` clean, production Vite build clean; Playwright browser E2E **16/16** passed in two consecutive final runs on final code with self-generated default fixtures (41.32 s, 42.33 s); repo script `scripts/cross-stack-verify.cjs` **8/8** groups passed through production Nginx on the rebuilt final `web:1.0.0` image (byte-exact SHA-256 Range, traversal 400, fuzzing without 5xx, user isolation, raw-socket WS Origin & privacy checks, real browser playback/seek, zero external requests, 390 px responsive layout, no `token=` in logs).
- **Flutter host:** `flutter analyze` **0 issues**; `flutter test` **67 passed / 0 failed / 2 opt-in skipped**; opt-in real libmpv decode/seek smoke (self-generated 45 s PCM WAV) **passed**; live `integration_api_test.dart` through container Nginx **passed**; Linux release bundle and 3 per-ABI unsigned Android release APKs built with final code.
- **Flutter on Android 14 KVM emulator** against production container stack (`musicboxrel`, Nginx `:18089`):
  - Live UI smoke (`integration_test/smoke_test.dart`) **passed** with server-log confirmation of `user logged in` and `user logged out` for the same session ID (20.5 s session) and real ExoPlayer 3 s position progression.
  - Background runtime test (`integration_test/playback_runtime_test.dart`) **passed**: position advanced **8,015 ms** during an 8 s confirmed background window (`topResumedActivity` = NexusLauncher on **all 21 host samples**); `isForeground=true` `mediaPlayback` foreground service and playback `NotificationRecord` present on **all 21/21 samples**; OS `KEYCODE_MEDIA_PAUSE` paused at preserved position (14,775 ms in system `MediaSession`, not reset to 0) and `KEYCODE_MEDIA_PLAY` resumed the **same track** from 14,775 ms while backgrounded; foreground return and logout both clean.
- **Client race bugs fixed during device verification:** `JustAudioBackend.dispose()`/`stop()` self-completing `just_audio` future race (drain in-flight native futures before `AudioPlayer.dispose()`), and `PlayerController` pause-during-load position clobber (per-load `_LoadToken` cancellation + serialized resume — regression-tested by 4 new unit tests, all passing in the 67-test suite).

---

## Backend architecture & optimization measurements (2026-12-29)

See [`backend-optimization.md`](backend-optimization.md) for the Go backend package/cycle audit, `pprof` CPU/heap/goroutine profiling results, `ImportM3U` SQL round-trip reduction (407 → 6 queries/op), parallel `Search` latency benchmarks (`benchstat`, n=10) and loopback-only `MUSICBOX_PPROF_ADDR` live profiling instructions. See [`postgres-optimization.md`](postgres-optimization.md) for the measurement-driven PostgreSQL schema/index/FK/janitor optimization report.

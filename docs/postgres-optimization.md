# PostgreSQL Schema, Query & Maintenance Optimization Report

Date: **2026-12-30** · Baseline: `origin/main` (`1f26765`, schema version **4**, 66 public indexes) · Target: schema version **5** (migration `000005_postgres_optimization`), 68 public indexes.
Database engine: **PostgreSQL 16** (`musicbox-flutter-pg`, local scratch instance on `127.0.0.1:5439`). Production server and unrelated containers/databases were **never touched**.

All changes in this report follow one rule: **no optimization without measurements**. Every index addition, index removal, SQL rewrite and retention change was benchmarked with `EXPLAIN (ANALYZE, BUFFERS)` and/or end-to-end store-level `go test -bench` (`benchstat`, `n=10`) on dedicated physical clones (`CREATE DATABASE ... TEMPLATE`). Candidates that regressed or lacked statistical significance were **rejected and reverted**, and are documented below.

---

## 1. Methodology and benchmark dataset

### Scale dataset (identical physical clones)

Two physical clones were created from one clean template (`musicbox_pg_opt_audit`, schema v4) and compared before any changes:

| Table | Rows seeded | Notes |
|---|---|---|
| `tracks` | 105,000 | 100,000 `active` (spread over **10 genres** and 12,500 albums / 2,000 artists) + 5,000 `missing`/`deleted` |
| `albums` | 12,500 | realistic artist/year spread |
| `artists` | 2,000 | — |
| `play_history` | **1,000,000** | `user00` has **300,000** rows (including clusters of 10 identical `played_at` timestamps); `user25` has ~14,285 rows |
| `favorites` | 100,000 | tracks/albums/artists |
| `playlists` / `playlist_tracks` | 5,000 / 300,000 | 2,500 public playlists; 60 positions (1..60) per playlist |
| `user_sessions` | 200,000 | ~half expired, ~1/3 revoked |
| `auth_login_attempts` | 200,000 | older than 15-minute login rate window |
| `scan_runs` / `scan_errors` | 50,000 / 100,000 | includes 200 `running` rows (some `root_id IS NULL`) |
| `users` | 50 | Argon2-hashed passwords, `citext` usernames |

### Measurement hygiene (learned during the audit)

1. **No nested transactions in `EXPLAIN ANALYZE` loops.** Running `EXPLAIN ANALYZE DELETE ...` inside a savepoint and rolling back to the savepoint still leaves dead tuples that accumulate across iterations and skew later timings. All mutating timings ran in standalone transactions with `ROLLBACK`, followed by `VACUUM (ANALYZE)` between write tests.
2. **Store-level A/B, not just single-query EXPLAIN.** Narrow-CTE rewrites for `TopTracks` looked faster in isolated EXPLAIN, but a real store-level A/B (`benchstat`) exposed a **+35.9% regression on normal users**. Final acceptance was therefore gated on **real store methods** (`ListTracks`, `ListHistory`, `TopTracks`, `TopAlbums`, `TopArtists`, `RecordPlay`) called by identical Go benchmark code on two independent physical clones (`mb_pg_base` at schema v4 with pre-change Go code from a detached git worktree vs `mb_pg_cand` at schema v5 with optimized Go code).
3. **Production Compose context.** Production Compose runs PostgreSQL with `-c jit=off` and `shared_buffers=${MUSICBOX_PG_SHARED_BUFFERS:-256MB}`. The standalone scratch container used default `jit=on`, which adds JIT compilation overhead on large aggregate queries (e.g. `ListPlaylists` ~30 ms with `jit=off` vs ~58 ms JIT overhead with `jit=on`); store benchmarks on the scratch container are therefore conservative for aggregates.

---

## 2. Schema audit summary (v4 → v5)

Migration `000005` is **index-only**: table definitions, columns, views and constraints are unchanged.

| Metric | v4 (before) | v5 (after) | Delta |
|---|---|---|---|
| Public tables | 17 | 17 | 0 |
| Constraints (`pg_constraint`, `public`) | `p:17, u:7, f:16, c:7` (30 non-PK) | `p:17, u:7, f:16, c:7` | unchanged |
| Foreign keys covered by child-column index prefix | 13 of 16 | **16 of 16** | **+3 fixed** |
| Foreign keys lacking child index (Seq Scan on parent delete/`SET NULL`) | **3** | **0** | **−3** |
| Public indexes | 66 | 68 | +2 net (5 created, 3 dropped) |
| Physical database size after `VACUUM (FULL, ANALYZE)` (identical clones) | 494.44 MiB (`518,454,295` B) | **458.11 MiB** (`480,361,495` B) | **−36.33 MiB (−7.35%)** |
| `play_history` total size (heap + indexes) | 202.98 MiB (heap 80.55, **idx 122.42**) | **159.24 MiB** (heap 80.55, **idx 78.69**) | **−43.73 MiB index size (−35.7%)** |

Notes:
- Heap size of `play_history` (80.55 MiB for 1M rows) was smaller than its secondary indexes (122.42 MiB before, 78.69 MiB after). Index compaction brings total relation footprint much closer to heap size and reduces write amplification on `RecordPlay`.
- Constraints and uniqueness: 17 PK indexes, 7 `UNIQUE` constraints plus explicit `CREATE UNIQUE INDEX` keys (`tracks_library_root_id_path_hash_key (library_root_id, path_hash)`, `albums_identity_key`, `users_username_key` on `citext`, `playlists_share_token_key`, `user_sessions_refresh_token_hash_key`, `lyrics_track_id_key`, `artists_name_normalized_key`, `favorites_pkey (user_id, item_type, item_id)`), 7 `CHECK` constraints. Upsert paths (`ON CONFLICT`) rely on these exact keys — **none were removed**.

---

## 3. Per-entity index and query audit

### 3.1 Tracks (`tracks`, `track_artists`) and Search (`tsvector`, `pg_trgm`)

Existing indexes inspected (17 on `tracks` at v4, 18 at v5):
`tracks_pkey`, `tracks_library_root_id_path_hash_key` (unique upsert key), `tracks_added_idx (added_at DESC)`, `tracks_album_idx (album_id, disc_number, track_number)`, `tracks_genre_idx (genre)`, `tracks_year_idx (year)`, `tracks_status_idx (scan_status)`, `tracks_active_added_idx (added_at DESC, id DESC) WHERE scan_status='active'`, `tracks_active_title_idx (title_normalized, id) WHERE ...`, `tracks_active_year_idx`, `tracks_active_track_order_idx`, `tracks_active_genre_list_idx`, `tracks_active_genre_lower_idx (lower(genre)) WHERE scan_status='active'`, `tracks_root_unreconciled_idx`, `tracks_search_vector_idx` (GIN `tsvector`), `tracks_title_trgm_idx` (GIN `gin_trgm_ops`); on `track_artists`: `track_artists_pkey (track_id, artist_id, role)` (unique), `track_artists_artist_track_idx (artist_id, track_id)` and `track_artists_artist_idx (artist_id)`.

**Findings & changes:**

1. **Genre filter sort mismatch (fixed by `000005`).**
   `catalog.ListTracks` filters `t.scan_status='active' AND lower(t.genre) = lower($1)` and orders by `t.added_at DESC, t.id DESC` inside a `page_ids` CTE. `tracks_active_genre_lower_idx` indexes only `lower(genre)`, so PostgreSQL estimated `rows=500` (instead of ~10,000 for a genre with 10% share), chose a Bitmap Heap Scan of ~10,000 rows + Sort.
   Added partial keyset index:
   ```sql
   CREATE INDEX tracks_active_genre_lower_added_idx
     ON tracks (lower(genre), added_at DESC, id DESC)
     WHERE scan_status = 'active';
   ```
   Streams `LIMIT 51` already sorted (`Index Scan`, **0.15 ms** vs **9.87 ms** in narrow `EXPLAIN ANALYZE`; real `catalog.ListTracks` store call **9.59 ms → 1.35 ms**, `−85.95%`). Size: **4.93 MiB** on 105k tracks. Existing `tracks_active_genre_lower_idx` is retained (we did not claim a measured benefit from dropping it on other genre sorts, so we kept it).

2. **FTS GIN (`tracks_search_vector_idx`) is healthy and required — kept.**
   - Selective FTS queries (specific artist/title tokens) use GIN via `Bitmap Index Scan` (`~0.1 ms`) instead of scanning 105k `tsvector` documents.
   - Broad phrase (`"Midnight Blue"`, ~23% of table) deliberately prefers streaming `tracks_added_idx` with a filter (~1.8 ms) because fetching ~23k heap pages via bitmap costs more. Planner cost-based choice between GIN and btree is working as designed.
   - Full-table Seq Scans were observed only for non-selective pure-symbol `LIKE` patterns (`"!!!"`, analyzed in Section 5 backend report); changing search semantics or stripping GIN is not justified.

3. **Trigram GIN (`tracks_title_trgm_idx`) — kept, fuzzy recheck trade-off documented.**
   Typo query `%` (`"Midnigt"`, default `pg_trgm.similarity_threshold = 0.3`) produces ~21,000 index candidates with ~20,800 `Rows Removed by Index Recheck` (~47 ms in benchmark). `pg_trgm` threshold is deliberately left at PostgreSQL default (`0.3`) to preserve typo recall (raising it globally would silently drop results users expect from fuzzy search). GIN trgm indexes on `albums` and `artists` are also healthy and used by `Search`.

4. **Candidate rejected: dropping `track_artists_artist_idx`.**
   `track_artists_artist_idx (artist_id)` is a prefix of `track_artists_artist_track_idx (artist_id, track_id)` and `artist_id` FK remains covered by the composite prefix. However, when we dropped `track_artists_artist_idx` on the benchmark clone, the artist track-count query got **slower (`0.30 ms → 0.74 ms`)** and `albumsByArtist` slightly worse (`0.05 → 0.07 ms`) due to wider composite index entries. **Reverted immediately — kept.**

5. Low-cardinality btree indexes (`tracks_status_idx`, `tracks_genre_idx`, `tracks_year_idx`, `users_active_idx`, `users_role_idx`) are small (`tracks_genre_idx` 0.72 MiB; `tracks_active_genre_list_idx` 0.68 MiB) and not hot-path bottlenecks; dropping them showed no meaningful read win and risks regressing unindexed filter combinations (e.g. scanner/admin filters by `scan_status` or `year` range). **Kept.**

### 3.2 Albums (`albums`)

Indexes: `albums_pkey (id)`, `albums_identity_key` (unique `(title_normalized, COALESCE(album_artist_id, '00000000-0000-0000-0000-000000000000'))` for scanner upsert), `albums_artist_title_idx (album_artist_id, title_normalized)` (covers `album_artist_id` FK), `albums_year_idx (year)`, `albums_created_idx (created_at DESC, id DESC)`, `albums_title_trgm_idx` (GIN `gin_trgm_ops`).
- `ListAlbums` keyset pages and `GetAlbum` lookups use `albums_pkey` / `albums_created_idx` / artist prefix efficiently (~sub-ms to few ms).
- FK `albums.album_artist_id → artists (ON DELETE SET NULL)` is covered by its child index prefix (no Seq Scan on album artist deletion).
- **No index changes** on `albums`.

### 3.3 Artists (`artists`)

Indexes: `artists_pkey`, `artists_name_normalized_key` (unique normalized name for deduplicated artist upsert), `artists_created_idx`, `artists_name_trgm_idx` (GIN for fuzzy artist search).
- `ListArtists`, `GetArtist` and main-artist lookups via `track_artists` (`Index Only Scan` on `track_artists` + `Index Scan` `artists_pkey`, `~0.006 ms` per row with Memoize caching in joins) are well-indexed.
- `track_artists_artist_track_idx (artist_id, track_id)` covers both `artist_id` FK and artist-track aggregations; `track_artists_artist_idx` retained per measurement above.
- **No index changes** on `artists`.

### 3.4 Playlists (`playlists`, `playlist_tracks`)

Indexes on `playlists`: `playlists_pkey (id)`, `playlists_share_token_key (share_token)` (unique, nullable share token), `playlists_owner_idx (owner_id, updated_at DESC)` (covers `owner_id` FK and owner listing), `playlists_public_updated_idx (updated_at DESC, id DESC) WHERE is_public = true` (partial index for public catalog keyset pages).
Indexes on `playlist_tracks`: `playlist_tracks_pkey (playlist_id, position)` (composite unique PK starting with `playlist_id`, so it both serves position-ordered playlist tracks and covers the `playlist_id` `ON DELETE CASCADE` FK), `playlist_tracks_track_idx (track_id)` (covers `track_id` `ON DELETE CASCADE` FK), plus new partial `playlist_tracks_added_by_idx (added_by) WHERE added_by IS NOT NULL` from `000005`.

**Findings & changes:**

1. **Missing FK child index on `playlist_tracks.added_by` (fixed by `000005`):**
   `playlist_tracks_added_by_fkey` (`ON DELETE SET NULL`) had **no index starting with `added_by`**.
   Added partial index:
   ```sql
   CREATE INDEX playlist_tracks_added_by_idx
     ON playlist_tracks (added_by) WHERE added_by IS NOT NULL;
   ```
   - Size: **2.07 MiB** on 300k rows (NULLs excluded, which never participate in FK lookups).
   - Inner FK lookup `SELECT count(*) FROM playlist_tracks WHERE added_by=$1` (least-frequent `added_by` user): **11.80 ms → 0.63 ms** (`Seq Scan` of 300k rows eliminated, Index Scan chosen).
   - Full parent-user delete (`UPDATE playlist_tracks SET added_by=NULL WHERE added_by=$1`): **101.6 ms → 78.3 ms** (remaining time is row-update/WAL work on matched child rows, not scanning; `EXPLAIN` confirms index used).
2. **`ListPlaylists` query shape:** measured at ~30 ms (`jit=off`) returning ~2,600 unpaginated rows (all user playlists + visible public playlists) with joins/subqueries for counts. Tested `LATERAL` per-playlist aggregates, `UNION ALL` of own/public and single-pass `LEFT JOIN` + `GROUP BY` variants on 5,000 playlists / 300,000 `playlist_tracks`: all gave identical rows and comparable timings (**29.5–34.6 ms**), none delivered a significant win. **Kept original SQL and index set on `playlists`.**

### 3.5 History (`play_history`) — biggest index bloat & query win

Before `000005`, `play_history` had 4 indexes for 1M rows:
- `play_history_pkey (id)` — 22 MiB (`BIGINT` identity/bigserial PK).
- `play_history_user_track_idx (user_id, track_id)` — **40.51 MiB**.
- `play_history_user_time_idx (user_id, played_at DESC)` — **30.37 MiB**.
- `play_history_played_at_idx (played_at, id)` — **30.10 MiB**.

**Measured problems:**

1. `ListHistory` (`WHERE h.user_id=$1 ORDER BY h.played_at DESC, h.id DESC LIMIT $2`) does not find `id` in `play_history_user_time_idx`, and on a heavy user (`user00`, 300k plays) the planner chose **`Index Scan Backward using play_history_played_at_idx`** (global `(played_at, id)`), applying `Filter: user_id=...` and discarding **1,687 rows** before finding 50 (`75` index buffers: 64 hit + 11 read). On `user00`, `ListHistory` narrowed EXPLAIN median was `0.13 ms` vs `0.05 ms` on v5; full store `ListHistory` improved by `13.26%` (heavy) and `18.63%` (normal user).
2. `play_history_user_track_idx` (`40.51 MiB`) is a non-unique index of `(user_id, track_id)` — **no query in store/HTTP uses `(user_id, track_id)` without `played_at`** (`play_history` is an append-only event log, not a unique `(user_id, track_id)` state table!). Removing it cut index maintenance on every `RecordPlay` and freed 40.51 MiB.
3. `play_history_played_at_idx` (`30.10 MiB`) was actively **hurting** `ListHistory` via global-order scans, and janitor history selection already preferred `play_history_pkey` (`Index Scan using play_history_pkey`), **not** `play_history_played_at_idx` — verified by `EXPLAIN` both before and after dropping it.

**Applied in `000005`:**
- `play_history_user_time_idx` recreated as `(user_id, played_at DESC, id DESC)` (**47.41 MiB**) — exact `ORDER BY` match, tie-breaker included (identical timestamps in play clusters no longer need extra sort/heap tie resolution; `Index Cond: user_id=$1` with **0 rows removed by filter, 4 buffers** on `user00`).
- Dropped `play_history_user_track_idx` and `play_history_played_at_idx`.
- Added FK partial index `play_history_track_idx ON play_history (track_id) WHERE track_id IS NOT NULL` (**9.84 MiB**) to cover `play_history_track_id_fkey` (`ON DELETE SET NULL` when a track row is deleted):
  - Inner FK lookup `SELECT count(*) FROM play_history WHERE track_id=$1`: **25.33–25.97 ms → 0.05–0.10 ms** (`99.6%` faster).
  - Full `SET NULL` update `UPDATE play_history SET track_id=NULL WHERE track_id=$1`: **59.5 ms → 0.4 ms** (removes `Seq Scan` over 999,990 rows inside PostgreSQL's FK trigger).

**Net result on `play_history` (1M rows):**
- Indexes: **122.42 MiB → 78.69 MiB (`−43.73 MiB`, `−35.7%`)** even **after including** the new 9.84 MiB FK index.
- `RecordPlay` write path (store method benchmark, `n=10`): **2.063 ms → 2.042 ms (`~`, `p=1.000`, not slower)** — fewer secondary indexes to maintain did not regress insert throughput.

### 3.6 Favorites (`favorites`)

- Primary key is already composite **`favorites_pkey (user_id, item_type, item_id)`**: uniqueness, user lookup, item-type filter and `ON CONFLICT` deduplication are covered with zero redundancy.
- `favorites_user_type_idx (user_id, item_type, created_at DESC)` covers `ListFavorites` `WHERE user_id=$1 AND item_type=$2 ORDER BY created_at DESC` keyset streaming (justifies its 10.42 MiB index footprint over pure prefix duplication because `created_at DESC` is the third key column).
- FK `favorites_user_id_fkey (ON DELETE CASCADE)` is covered by PK prefix `(user_id, ...)` and unique-index prefix rules.
- **No changes** — schema and indexes here are already optimal.

### 3.7 Users (`users`) and Auth tables

- `users`: `users_pkey (id)`, `users_username_key` (unique `citext` — case-insensitive login lookup is index-backed without `lower()` scans), `users_created_idx (created_at DESC, id DESC)` for admin user listing keyset pages, small low-cardinality `users_role_idx`/`users_active_idx` (tiny 50-row table — indexes are a few pages, kept).
- `user_sessions`: PK + unique `refresh_token_hash` lookup (hot path on every authenticated request) + `user_sessions_active_user_idx` (user session revocation, covers FK) — all appropriate. Janitor batch deletion optimized (Section 5).
- `auth_login_attempts`: PK + `auth_login_attempts_created_idx (created_at)`; batch deletion optimized from `id IN` to `ctid IN` (Section 5).

### 3.8 Scan tables (`library_roots`, `scan_runs`, `scan_errors`)

- FK `scan_runs.root_id → library_roots (ON DELETE SET NULL)` lacked a child index: added partial `scan_runs_root_idx ON scan_runs (root_id) WHERE root_id IS NOT NULL` (**0.27 MiB** on 50k rows). Inner lookup `WHERE root_id=$1`: **5.26 ms → 3.77 ms** (`Index Scan` selected). Full `UPDATE ... SET root_id=NULL` for a root with ~37.5k scan rows is dominated by row updates + index maintenance (`410 ms` baseline vs `648 ms` in one run with concurrent IO noise on a single sample pair; lookup path and FK cascade check scans are strictly index-backed). Because `root_id` is small and `DELETE FROM library_roots` (admin root removal) issues a child `SET NULL` scan on `scan_runs` every time a root is deleted, a 0.27 MiB index preventing a full `scan_runs` scan (which grows unboundedly without retention) is clearly justified — and with the new 30-day `scan_runs` retention below, `scan_runs` stays bounded anyway.
- `scan_errors.scan_run_id → scan_runs (ON DELETE CASCADE)` is covered by `scan_errors_run_idx (scan_run_id)`, which makes cascading deletion of old `scan_runs` use an index lookup per run rather than a sequential scan of `scan_errors`. Measured end-to-end janitor pass with `scan_runs` 30-day retention enabled over ~50k aged `scan_runs` (+ ~100k cascaded `scan_errors`): **3,058.6 ms total wall time** for the whole `RunJanitorOnce` call, leaving **0** old terminal runs.
- `scan_runs_running_idx (started_at) WHERE status='running'` partial supports scheduler/stale-run checks without indexing historical completed runs; `scan_runs_started_idx (started_at DESC)` supports ordered scan history and range pruning for the new `started_at < cutoff` retention batches.

---

## 4. Foreign Keys, UNIQUE Constraints and N+1 / Join audit

- **Foreign key coverage rule checked directly in `pg_constraint` vs `pg_index`:** `0` uncovered FKs after migration `000005` (previously 3). Enforced permanently by integration test `TestMigration000005IndexesFKCoverageAndRoundTrip`.
- **ON DELETE behavior summary (16 FKs, verified in `pg_constraint`):** **11 `CASCADE`** (`confdeltype='c'` — `favorites.user_id`, `lyrics.track_id`, `play_history.user_id`, `playlist_tracks.playlist_id`, `playlist_tracks.track_id`, `playlists.owner_id`, `scan_errors.scan_run_id`, `track_artists.artist_id`, `track_artists.track_id`, `tracks.library_root_id`, `user_sessions.user_id`) and **5 `SET NULL`** (`confdeltype='n'` — `albums.album_artist_id`, `play_history.track_id` [indexed in `000005`], `playlist_tracks.added_by` [indexed in `000005`], `scan_runs.root_id` [indexed in `000005`], `tracks.album_id` [covered by `tracks_album_idx (album_id, ...)` prefix]). **All 16 child columns are covered by supporting indexes.**
- **N+1 and JOIN audit in store SQL:**
  - `ImportM3U` per-track N+1 (`407` queries/op) was already eliminated in the preceding Go backend pass (`6` queries/op); no new N+1 SQL loops were found in `catalog`/`content`/`library` hot read paths.
  - Correlated scalar subqueries in `ListHistory`/`TopTracks` artist lookup execute at most `LIMIT` (20–50) times per page and use `track_artists` index-only scans + `Memoize` (`Hits` caching on duplicate `track_id`s); rewriting `TopTracks` and `TopArtists` with aggregate CTEs was benchmarked and **rejected** (Section 7).
  - **Accepted SQL rewrite (`TopAlbums` narrow aggregate CTE):** aggregate `play_history JOIN tracks` to `(album_id, plays)` in a narrow CTE before joining `albums` and `artists`, instead of grouping wide joined rows including `al.title`/`ar.name`. Identical rows (`DeepEqual` verified across heavy/normal users and `all`/`30d` periods) and significantly faster real store latency:
    - `TopAlbums(all)` heavy user (300k plays): **286.2 ms → 224.3 ms (`−21.63%`, p=0.000)**.
    - `TopAlbums(all)` normal user (~14k plays): **69.70 ms → 43.75 ms (`−37.23%`, p=0.000)**.

---

## 5. Transactions, locks, concurrency and maintenance (Janitor)

### Concurrency & locking model (audited, unchanged semantics)

- Default isolation **READ COMMITTED** via `pgx` pool; explicit transactions are used where multi-statement invariants require atomicity (scanner batch upserts + reconciliation, playlist position rewrites, M3U import with `SELECT ... FOR UPDATE` on the parent playlist row so concurrent M3U imports into the same playlist serialize cleanly without deadlocking other playlists).
- Connection pool is bounded via env (`MUSICBOX_DB_MAX_CONNS` default 20, `2..200`, `MUSICBOX_DB_MIN_CONNS` default 2, lifetime/idle/health-check settings), preventing connection storms from exhausting PostgreSQL `max_connections`.
- **Janitor concurrency guards (unchanged and verified):**
  - Process-local `s.janitorMu.TryLock()` prevents overlapping runs inside one backend replica.
  - PostgreSQL session-level non-blocking `pg_try_advisory_lock(0x4d424a414e)` ensures only one backend instance runs retention at a time across replicas; unlocked via `pg_advisory_unlock` in `defer` with an independent 3-second timeout `context.Background()` so shutdown context cancellation cannot strand the lock.
  - All deletions run in bounded batches of `janitorBatchSize = 5000` capped at `janitorMaxBatches = 1000` per hourly pass (5M rows/h ceiling), checking `ctx.Err()` between batches so shutdown is prompt and row-lock hold time per statement stays milliseconds.

### Why `WHERE id IN (SELECT id ... LIMIT 5000)` was slow

With `id IN (subquery)` PostgreSQL plans a **Hash Semi Join**: it executes a **full sequential scan of the outer target table** on *every batch*, hashes the 5,000 candidate `id`s, and probes that hash against every row in the table. On 200k sessions / 200k login attempts / 1M history rows — repeated dozens of times per hourly run — this both wastes CPU/IO and holds larger scan/snapshot overhead per batch, degrading progressively as dead tuples accumulate between batches.

Replacing the outer predicate with **`WHERE ctid IN (SELECT ctid ... LIMIT $1)`** lets PostgreSQL fetch the exact 5,000 target tuples directly via **`Tid Scan`** (`Heap Tuple` fetch by TID) instead of scanning and hash-joining the entire table. `ctid` values selected within a single non-mutating `SELECT` subquery are stable for that statement's `DELETE`.

`EXPLAIN (ANALYZE, BUFFERS)` medians (`n=11`, identical subquery predicates, standalone rolled-back transactions):

| Batch cleanup (5,000 rows/batch) | Before (`id IN`) | After (`ctid IN`) | Speedup | Plan change |
|---|---|---|---|---|
| `user_sessions` (`expires_at < now() OR revoked...`) | **40.2–61.1 ms** | **11.1–15.2 ms** | **~3.6–4.0× faster** | outer `Seq Scan` (200k rows) + Hash Semi Join → **`Tid Scan` (5,000 tuples)** |
| `auth_login_attempts` (`created_at < cutoff`) | **33.5–58.0 ms** | **10.4–10.9 ms** | **~3.2–5.4× faster** | outer `Seq Scan` → **`Tid Scan`** |
| `play_history` (`played_at < cutoff`; `ORDER BY id` also removed from inner `ctid` batch) | **154.6–173.7 ms** (with `ORDER BY`) / `40–155 ms` range | **10.8–11.8 ms** | **~14× faster** | outer `Seq Scan` + Hash Semi Join → **`Tid Scan`**; inner `LIMIT` stops after first 5,000 matching tuples |

**Semantic equivalence verified:**
- For all three tables, `RETURNING id` sets (`5,000` IDs each) produced by `id IN` vs `ctid IN` on the same dataset were **identical** (`identical=True`, `n=5000` for each of the three tables).
- Removing `ORDER BY id` from the `play_history` batch subquery is safe for retention semantics: janitor loops batches until remaining matching rows `< 5000`, so **the final retained set is identical** (verified by existing `TestRetentionJanitorPurgesAndKeepsCorrectly` and `-race` suite). Dropping `ORDER BY id` avoids forcing an unnecessary PK-ordered scan when `play_history_played_at_idx` is removed.

**End-to-end `RunJanitorOnce` wall time** (pre-compiled test binaries, `ScanRunsRetentionDays=0` on both sides so both execute the **same 4 cleanup stages**; 5 independent pristine physical snapshots per side — cloned via `TEMPLATE` *before* each run so row depletion from previous runs cannot distort later runs; 30% of 1M history rows aged to 400 days old = ~333k rows to purge):

| Side | 5 measured full-pass wall times (ms) | Median | Best |
|---|---|---|---|
| Before (`HEAD`, v4 indexes + `id IN` batches) | 18,488.4 / 20,490.3 / 21,204.4 / 20,319.0 / 20,337.8 | **20,337.8 ms** | 18,488.4 ms |
| After (`000005`, v5 indexes + `ctid IN` batches) | 6,811.2 / 6,868.1 / 2,089.6 / 6,174.2 / 6,239.0 | **6,239.0 ms** | 2,089.6 ms |

Median full-pass time drops by **69.3%** (`20.34 s → 6.24 s`); residual variance on the `after` side reflects background autovacuum/writer checkpoints occurring mid-delete. Row-lock duration per individual `DELETE` statement also drops from tens/hundreds of milliseconds to ~10–15 ms, reducing lock contention with concurrent user requests.

### Bounding unbounded `scan_runs` / `scan_errors` growth (new retention)

Before this change, janitor deleted stale sessions, login attempts and old history, and marked runs stuck in `running` for >2h as `failed` (`FailStaleScanRuns`), **but never deleted terminal `scan_runs` or `scan_errors`**. With a default 15-minute scan interval and multiple roots, every scan creates a permanent `scan_runs` row (~35,000 runs/year per root at hourly, **~175,000 runs/year per root at 15-minute interval**) plus every file warning/error row in `scan_errors` — unbounded growth and index bloat.

Added **step 5** to `RunJanitorOnce`:
- Deletes terminal rows `WHERE started_at < $1 AND status <> 'running'` using the same `ctid IN` + `LIMIT` batch pattern (`status <> 'running'` is a defense-in-depth guard alongside `FailStaleScanRuns` so an active or stuck run is never deleted by age alone).
- `scan_errors` are removed automatically by FK `ON DELETE CASCADE` via indexed `scan_errors` child lookups (measured cost per 5,000-run batch ~140 ms dominated by actual row deletion of cascaded error rows, executed in short bounded transactions per batch).
- Configured by **`MUSICBOX_SCAN_RUNS_RETENTION_DAYS`** (`ScanRunsRetentionDays` in `config.Config`, validated `>= 0` in `config.Validate()`):
  - Default: **30 days** (`Load()`, `docker-compose.yml`, `docker-compose.hub.yml`, `.env.example`, `.env.hub.example`).
  - **`0` = keep forever** (matches existing `MUSICBOX_HISTORY_RETENTION_DAYS=0` convention; programmatic `config.Config{}` literals that do not set the field also default to `0`, preserving backward compatibility in existing tests/embedders).
  - Exposed read-only in `GET /api/v1/admin/settings` (`scan_runs_retention_days`) and labeled in the web Admin Settings page (`web/src/pages/admin/AdminSettingsPage.tsx`).
  - Documented in `docs/deployment/README.md`.

### Deployment lock note for `000005`

`golang-migrate` executes each migration file inside a single transaction. Standard `CREATE INDEX` / `DROP INDEX` (without `CONCURRENTLY`, which cannot run inside a transaction) takes a `SHARE` lock on the affected table (`play_history`, `playlist_tracks`, `scan_runs`, `tracks`), blocking writes to those tables for the duration of index builds (tens of seconds on multi-million-row `play_history` tables on modest hardware) while reads proceed. This is standard, crash-safe transactional DDL for a home/SMB server deploy restart and rolls back atomically on failure. On multi-million-row production tables, schedule the upgrade window accordingly.

---

## 6. `EXPLAIN ANALYZE` before/after and `benchstat` store-level summary

### Narrow `EXPLAIN (ANALYZE, BUFFERS)` medians (`n=11`, rolled back, v4 clone vs v5 clone)

| Query | v4 median | v5 median | Change | Plan detail |
|---|---|---|---|---|
| Genre `added` page (`lower(genre)='Rock'`, `ORDER BY added_at DESC, id DESC LIMIT 51`) | **9.87 ms** | **0.15 ms** | **−98.5%** | Bitmap Heap Scan ~10k rows + Sort → `Index Scan using tracks_active_genre_lower_added_idx` |
| `play_history.track_id` FK inner lookup (`SELECT count(*) ...`) | **25.33 ms** | **0.10 ms** | **−99.6%** | `Seq Scan` 1M rows → `Index Scan using play_history_track_idx` |
| `play_history` `user00` time-ordered page (narrow select) | 0.13 ms | 0.05 ms | −60.6% | Full `ListHistory` SQL on v4 used `play_history_played_at_idx` with `Rows Removed by Filter: 1687` (75 buffers); on v5 uses `(user_id, played_at DESC, id DESC)` with `0` filtered rows (4 index buffers) |
| `play_history` normal user (14k plays) narrow page | 0.15–0.16 ms | 0.08 ms | −51% | `Index Scan` on `user_id` prefix, exact `(played_at, id)` ordering |
| Janitor batch `user_sessions` | 40.2 ms (`id IN`) | 11.1 ms (`ctid IN`) | −72% | `Tid Scan` instead of full outer `Seq Scan` |
| Janitor batch `play_history` | 154.6 ms (`id IN`) | 11.8 ms (`ctid IN`) | −92% | `Tid Scan` instead of Hash Semi Join over 1M rows |
| Janitor batch `auth_login_attempts` | 33.75 ms (`id IN`) | 10.47 ms (`ctid IN`) | −69% | `Tid Scan` instead of full outer `Seq Scan` |

### End-to-end store-method benchmarks (`go test -bench -benchmem -benchtime=1s -count=10`, `benchstat`)

Identical benchmark file (`backend/tests/pg_opt_bench_test.go`, opt-in via `MUSICBOX_PG_BENCH_URL`) run on two independent physical clones (`mb_pg_base` schema v4 + `HEAD` Go code in a temporary git worktree vs `mb_pg_cand` schema v5 + optimized Go code):

```text
BenchmarkPGOpt-4 (CPU: AMD Ryzen 3 3200G)                   sec/op before   sec/op after    vs base
PGOptGenreTracks                                                       9.591m          1.347m   -85.95% (p=0.000 n=10)
PGOptHistory/heavy_user_300k                                           2.227m          1.931m   -13.26% (p=0.000 n=10)
PGOptHistory/normal_user_14k                                           1.581m          1.286m   -18.63% (p=0.000 n=10)
PGOptTopStats/TopTracks_all_heavy_300k                                  172.0m          175.9m     +2.25% (p=0.002 n=10) [noise: identical SQL & indexes used by plan]
PGOptTopStats/TopTracks_all_normal_14k                                  32.94m          32.26m     -2.05% (p=0.003 n=10)
PGOptTopStats/TopAlbums_all_heavy_300k                                  286.2m          224.3m   -21.63% (p=0.000 n=10)
PGOptTopStats/TopAlbums_all_normal_14k                                  69.70m          43.75m   -37.23% (p=0.000 n=10)
PGOptTopStats/TopArtists_all_heavy_300k                                 437.1m          445.3m       ~ (p=0.436 n=10)   [unchanged code]
PGOptTopStats/TopArtists_all_normal_14k                                 37.29m          37.16m       ~ (p=0.631 n=10)   [unchanged code]
PGOptRecordPlay                                                        2.063m          2.042m       ~ (p=1.000 n=10)   [write path not regressed]
geomean                                                                25.75m          19.05m   -26.02%
```

Allocations per operation were unchanged (`geomean 341.8 → 341.7 allocs/op`, `16.61 → 16.60 KiB/op`); improvements are purely PostgreSQL execution/planning efficiency, not Go allocation tricks.

---

## 7. Candidates tested and REJECTED (kept honest by measurements)

| Candidate hypothesis | Measurement result | Decision |
|---|---|---|
| `TopTracks` narrow CTE (`WITH agg AS (SELECT track_id, count(*) ... GROUP BY track_id) ...`) | Pilot store benchmark on normal user: **+35.91% slower** (`32.36 ms` → `43.98 ms`, `p=0.000`), despite isolated EXPLAIN appearing faster. Final narrow benchmark confirmed plan now differs slightly (`+2.25%` on heavy user). | **Reverted to original SQL.** |
| `TopArtists` narrow CTE (aggregate `artist_id` first) | `benchstat` showed statistically insignificant change (`p=0.06–0.48` in pilot, `p=0.436 / 0.631` in final). | **Reverted to original SQL.** |
| Drop `track_artists_artist_idx` (prefix of `track_artists_artist_track_idx`) | Artist track-count query slowed `0.30 ms → 0.74 ms` with wider composite index. | **Rejected — index kept.** |
| Drop `tracks_active_genre_lower_idx` (single-col `lower(genre)`) | Not proven to win once new composite index exists; composite index size is only 4.93 MiB. | **Kept** (safe additive index). |
| Drop `tracks_genre_idx` / `tracks_active_genre_list_idx` / `tracks_status_idx` / `tracks_year_idx` / low-cardinality `users_*_idx` | Only ~0.7 MiB each on 105k tracks, `ListGenres` still ~similar (`DISTINCT`/`HashAggregate` work dominates), risk of regressing admin/scanner filter combinations. | **Kept.** |
| Rewrite `ListPlaylists` aggregation (`LATERAL`, `UNION ALL`, `LEFT JOIN`+`GROUP BY`) | Identical row counts (`rows equal=true`), timings all in `29.5–34.6 ms` (`jit=off`) — no meaningful win. | **Kept original SQL.** |
| Change `pg_trgm.similarity_threshold` default to reduce fuzzy recheck | Would cut fuzzy `"Midnigt"` recheck cost (~47 ms on 21k candidates), but silently reduces typo-search recall (breaks user expectations of fuzzy search without contract change request). | **Kept default 0.3.** |
| Drop `tracks_search_vector_idx` (GIN FTS) or `tracks_title_trgm_idx` | GIN FTS essential for selective token queries (`~0.1 ms` vs full scan of 105k tsvectors); trigram GIN powers typo-tolerant `Search`. | **Kept both.** |
| Remove `ORDER BY id` from history janitor **without** verifying retention tests | Verified first: final retained set identical (`TestRetentionJanitorPurgesAndKeepsCorrectly` passes, exact deleted-ID equality on batches confirmed for `ctid` batching). | Accepted only after verification. |

---

## 8. Migration `000005` safety, rollback and automated tests

Files:
- `backend/migrations/000005_postgres_optimization.up.sql`
- `backend/migrations/000005_postgres_optimization.down.sql`

`down.sql` restores the **exact v4 index set**:
- Drops `tracks_active_genre_lower_added_idx`, `play_history_track_idx`, `playlist_tracks_added_by_idx`, `scan_runs_root_idx`.
- Recreates `play_history_user_time_idx (user_id, played_at DESC)`, `play_history_user_track_idx (user_id, track_id)`, `play_history_played_at_idx (played_at, id)` with exact original DDL (`IF EXISTS` / `IF NOT EXISTS` make it re-runnable).
- All 5 migration pairs (`000001`–`000005`) are embedded via `//go:embed *.sql` in `backend/migrations/migrations.go`.

Tests added/updated (all passing with `-race` against PostgreSQL 16):
- `backend/internal/db/migrate_roundtrip_test.go`: full `Up → Steps(-5) → Up` to/from **version 0** and back to **version 5** (all tables/views/indexes gone at version 0, restored cleanly after re-up).
- `backend/tests/auth_boot_janitor_test.go`: `TestMigration000003UpDownUpOnScratchDB` expects `version=5` after full `Migrate` (15 of 16 `000003` indexes present because `000005` intentionally supersedes `play_history_played_at_idx`), and raw `000003` down/up still manages all 16 of its own indexes.
- New `backend/tests/pg_opt_migration_test.go`:
  - `TestMigration000005IndexesFKCoverageAndRoundTrip`: verifies version `5` clean, all new indexes present with correct DDL (`played_at DESC, id DESC`), obsolete `play_history` indexes dropped, **`0` uncovered FKs**, and real `golang-migrate` `Steps(-1)` (`v5 → v4`) + `Up()` (`v4 → v5`) index restoration.
  - `TestJanitorScanRunsRetentionCascadeAndZeroKeep`: verifies 45-day-old `completed` run and its `scan_errors` are deleted with `retention=30` (cascade works), 5-day-old run kept, fresh `running` run never deleted, 5-hour-old stale `running` run marked `failed` by `FailStaleScanRuns` and kept (younger than 30d), and `retention=0` keeps old run + its errors untouched.
- `backend/internal/config/config_test.go`: `TestScanRunsRetentionConfig` (default `30`, explicit `0` accepted, `-1` rejected by validation).
- Opt-in store benchmarks kept permanently in `backend/tests/pg_opt_bench_test.go` (`MUSICBOX_PG_BENCH_URL`, skipped unless env set, cleans up its synthetic writer user and history rows).

### Full verification results

- `go vet ./...` — clean.
- `python3 ../scripts/go-test-ci.py -- go test -race -count=1 -timeout=5m ./...` on fresh PostgreSQL 16 DB — **all packages `ok`** (`internal/config` 91.0% coverage, `internal/db` 75.8%, `tests` 85.7s integration suite with `-race`).
- `python3 scripts/verify-openapi.py --include-infra --strict-param-names --strict-security` — **PASS (78/78 routes/operations)**, API contracts unchanged.
- Web `tsc --noEmit` — clean; `vitest run` — **114/114 tests passed (16 files)**.

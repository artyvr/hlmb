# Upgrade & Rollback Guide

This guide covers upgrading an existing MusicBox v1.0 deployment to a newer release tag and rolling back safely when database migrations changed.

## 1. How upgrades work in MusicBox

- Migrations are **embedded** into the backend Go binary (`backend/migrations/*.sql` via `embed.FS`) and applied **automatically on backend startup** (`golang-migrate` `m.Up()`) before the HTTP server begins listening.
- `web` image bakes its hashed JS/CSS bundle and Nginx configuration. Nginx serves `/index.html` and `/` with `Cache-Control: no-cache` and `/assets/*` with `Cache-Control: public, max-age=31536000, immutable` — browsers immediately pick up new entry HTML on refresh and never load stale HTML pointing at deleted hashed chunks.
- `web` and `backend` depend on healthy services (`postgres` healthy -> `backend` healthy -> `web` starts), so `docker compose up -d --build` orders startup correctly.
- Nginx resolves `backend` dynamically at request time (`resolver` from `/etc/resolv.conf`, `valid=10s`, variable `proxy_pass`). Recreating `backend` at a new container IP does not permanently strand `web` on an old IP. (If backend IP changes, in-flight requests to the old IP may get one transient error within the resolver cache window, then automatically recover.)
- **Migrations are forward-only during normal operation.** Backend startup never automatically runs `.down.sql` migrations. That's intentional: automatic schema downgrade can destroy data columns added by the new release.

## 2. Pre-upgrade checklist

1. **Read release notes** in `CHANGELOG.md` for breaking changes, new required env vars, or known limitations. Compare your `.env` against `.env.example` (new env vars have safe defaults and are passed through with defaults by `docker-compose.yml`, so old `.env` files continue to work).
2. **Confirm stack is healthy before touching it**:
   ```bash
   docker compose ps
   curl -fsS http://127.0.0.1/readyz
   ```
3. **Take a verified pre-upgrade database backup** and verify checksum + gzip integrity:
   ```bash
   ./scripts/backup.sh --retention-days 30
   # Verify the latest backup explicitly:
   LATEST="$(ls -1t backups/musicbox-*.sql.gz | head -n 1)"
   (cd "$(dirname "$LATEST")" && sha256sum -c "$(basename "$LATEST").sha256")
   gzip -t "$LATEST"
   echo "Pre-upgrade backup verified: $LATEST"
   ```
   Copy this backup off the machine (or at minimum outside the Docker volume directory) so it survives any cleanup.
4. **Note current git revision / image tags** so you know exactly what you are rolling back to:
   ```bash
   git rev-parse HEAD > /tmp/musicbox-pre-upgrade-rev.txt 2>/dev/null || true
   cat VERSION
   ```
5. Plan for a **brief service interruption** (typically 10–60 seconds for container build/swap plus schema migration time; longer if a migration builds indexes on a huge table without `CONCURRENTLY`). Single-backend Compose deployments do not offer zero-downtime blue/green upgrades.

## 3. Standard upgrade procedure

If you build from a git checkout / release tag:
```bash
cd /opt/musicbox   # your MusicBox directory

# 1. Fetch release (if using git) or unpack the new release tarball into a clean directory
git fetch --tags origin
git checkout v1.0.1     # example target tag (replace with actual target release)

# 2. Fresh backup right before upgrade (and verify it)
./scripts/backup.sh
LATEST="$(ls -1t backups/musicbox-*.sql.gz | head -n 1)"
gzip -t "$LATEST" && (cd "$(dirname "$LATEST")" && sha256sum -c "$(basename "$LATEST").sha256")

# 3. Build new images and roll the stack (migrations run automatically on backend boot).
#    If you have extra -f override files (TLS, extra music mounts, SELinux), pass ALL the same -f flags!
docker compose build
docker compose up -d

#    Or the single equivalent command (build + recreate changed services in dependency order):
#    docker compose up -d --build

# 4. Watch startup and migration logs
docker compose logs --tail=80 backend
docker compose ps
```
If you are NOT using git (e.g. unpacked tarball installs): unpack the new release into a fresh directory (keep `.env` with `chmod 600` — copy it over, never `git pull` overwrite), verify paths in `MUSICBOX_MUSIC_PATH`, then run `./scripts/backup.sh` (from the old directory with `COMPOSE="docker compose --env-file /opt/musicbox/.env -p <project>"`) and `docker compose --env-file /path/.env -f /path/new/docker-compose.yml up -d --build` using **the same Compose project name** (directory name `-p` or `COMPOSE_PROJECT_NAME`) so named volumes `postgres_data` and `cache_data` are reused rather than creating new empty ones. **Always verify project name** (`docker compose ps` showing existing containers/volumes) before running `up` from a different directory.

### Post-upgrade verification
```bash
# Run automated smoke tests (streams, security headers, auth, refresh/logout, caching, metrics non-exposure)
./scripts/smoke-stack.sh --env-file .env --require-library

# Confirm migration version is not dirty and matches expected latest version:
docker compose exec postgres sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atc "SELECT version, dirty FROM schema_migrations;"'
# Expected: <latest_version>|f   (dirty must be f / false)

# Check logs for errors:
docker compose logs --since=10m backend
```
Also open the web UI in a browser and hard-refresh once (`Ctrl+Shift+R`) to verify the new SPA loads cleanly with zero console errors and plays a track.

## 4. Rollback procedures

### Case A — Application regression with NO schema change (or compatible schema)
If the release notes state schema is unchanged, or new migration is purely additive and compatible with the old binary (e.g. added index only, extra nullable column ignored by old code):

1. Check out the previous release tag / restore previous image build:
   ```bash
   git checkout v1.0.0
   docker compose up -d --build
   ```
2. Verify with `./scripts/smoke-stack.sh --require-library`.

### Case B — Schema migrations ran forward (rollback binary alone is unsafe!)
**Why you must restore the database together with rolling back the binary:**
New migrations may rename/drop columns, change constraints, or bump `schema_migrations` past what the old binary knows. An older binary encountering a higher `schema_migrations` version or altered columns can fail queries, refuse to start (golang-migrate "no migration found for version" / dirty), or write inconsistent data.

Safe combined rollback:
```bash
cd /opt/musicbox

# 1. Stop backend & web so no new writes happen during rollback (postgres stays up).
docker compose stop backend web

# 2. Restore pre-upgrade backup with restore.sh (--yes + --ready-timeout).
#    IMPORTANT: restore.sh starts `backend` after the DB swap. That `backend` container is still the NEW
#    binary at this moment and would re-run migrations forward if we let it start!
#    Therefore for Case B rollback, perform the DB restore via restore.sh with a pre-checkout override OR:
#    Check out the OLD tag FIRST (while containers are stopped), build old images, THEN run restore.sh:
git checkout v1.0.0
docker compose build backend web
# Now `docker compose up -d backend` inside restore.sh brings up the OLD backend binary!
./scripts/restore.sh --yes /path/to/pre-upgrade-backup.sql.gz

# 3. Start web and verify.
docker compose up -d
./scripts/smoke-stack.sh --require-library
```
Order summary for Case B (clean and minimal downtime while using tested `restore.sh`):
1. `docker compose stop backend web` (quiesce writes).
2. `git checkout <previous-tag>` (or restore old source tree).
3. `docker compose build backend web` (build old images now while DB is still intact — build failure here aborts with zero DB harm).
4. `./scripts/restore.sh --yes <pre-upgrade-backup.sql.gz>` (two-phase staging load & checksum verify, swap, starts **old** `backend` binary which sees DB already at its expected schema version -> `ErrNoChange` -> serves `/readyz` -> script drops `_old_` DB after health passes).
5. `docker compose up -d` (ensure web running on old image) and run `./scripts/smoke-stack.sh --require-library`.

If `restore.sh` itself fails readiness and auto-rolls back, your pre-upgrade state is restored to its exact database names; inspect logs before retrying manually (`./scripts/restore.sh` recovery trap never drops the original database without verified preservation).

### What about `_bad_` or `_old_` databases left behind?
- Normally `restore.sh` drops `<orig>_old_<rand>` only after the new DB passes `/readyz`.
- If a rollback had to preserve a failed new DB for forensics, it leaves `<orig>_bad_<rand>` (and prints its name). Inspect or export it if needed, then drop it manually via `docker compose exec postgres psql -U "$POSTGRES_USER" -d postgres` -> `DROP DATABASE "<name>";` so it does not waste disk space.

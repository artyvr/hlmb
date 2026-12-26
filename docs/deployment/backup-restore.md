# Backup, Restore & Disaster Recovery

MusicBox separates **database state** (users, password hashes, sessions, playlists, playlist tracks, favorites, play history, lyrics, library roots, indexed tracks/albums/artists metadata, scan runs/errors, manual metadata overrides, user settings) from **files on disk**.

## 1. What is backed up — and what is NOT

| Data | Location | Covered by `scripts/backup.sh`? | How to protect it |
|---|---|---|---|
| PostgreSQL database (all tables above + `schema_migrations` version) | Named volume `postgres_data` | **Yes** (`pg_dump` plain SQL, gzipped) | `scripts/backup.sh` (automated schedule below) |
| Music audio files, cover images beside files, external `.lrc`/`.m3u` files on disk | Host directory `MUSICBOX_MUSIC_PATH` (mounted read-only at `/music`) | **No** | File-level backup (rsync, restic, borg, ZFS snapshots, etc.) — see examples below |
| Transcode cache & hashed cover cache (`/app/cache`) | Named volume `cache_data` | **No** (by design) | Regenerated automatically on demand after restore; do not back up multi-GB caches |
| Secrets & runtime config | `.env` (`MUSICBOX_DB_PASSWORD`, `MUSICBOX_JWT_SECRET`, `MUSICBOX_STREAM_TOKEN_SECRET`, admin bootstrap vars) | **No** (scripts never copy `.env` into backups) | Store an encrypted copy of `.env` in your password manager / encrypted vault. Never commit `.env` to git |
| Release code & images | Repo checkout / built Docker images | Not needed | Re-clone release tag (`git checkout v1.0.0`) and rebuild |

**Secrets note for restores:** Backups contain password hashes and session token hashes, not plaintext passwords. Restoring a database onto a new server with a **new** `MUSICBOX_JWT_SECRET` immediately invalidates all previously issued JWT access tokens (users re-login), while bcrypt/Argon2id password hashes still verify so users log in with their existing passwords. Refresh tokens are random values hashed in `user_sessions`; after DB restore they remain valid in the DB (though clients must obtain fresh access tokens via refresh). Changing `MUSICBOX_STREAM_TOKEN_SECRET` (or JWT secret when stream secret is empty) invalidates unexpired `?token=` stream URLs, which clients transparently re-request.

---

## 2. Running a backup

```bash
./scripts/backup.sh
# Or specify destination and retention explicitly:
./scripts/backup.sh --output-dir /srv/musicbox-backups --retention-days 30
```

Make a backup via Make:
```bash
make backup
```

If your compose command is not default `docker compose`:
```bash
COMPOSE="podman compose" ./scripts/backup.sh
# Or a specific project / env file (compose global flags before subcommands work in COMPOSE):
COMPOSE="docker compose --env-file /srv/musicbox/.env -p musicbox" ./scripts/backup.sh --output-dir /srv/musicbox-backups
# Or use the dedicated flags:
./scripts/backup.sh --project-dir /srv/musicbox --env-file /srv/musicbox/.env --output-dir /srv/musicbox-backups
```
`COMPOSE` is split on spaces into an array (`read -r -a`) — **never `eval`ed**. Do not put quotes inside `COMPOSE` expecting shell re-parsing; pass simple flags with space-separated values without spaces in paths, or use `--project-dir` / `--env-file` flags.

### Output and guarantees
For each run, after verification succeeds:
```
/srv/musicbox-backups/musicbox-20261226-143015.sql.gz           (mode 0600)
/srv/musicbox-backups/musicbox-20261226-143015.sql.gz.sha256    (mode 0600, standard sha256sum format)
/srv/musicbox-backups/musicbox-20261226-143015.sql.gz.meta      (mode 0600, UTC timestamp, size, sha256, schema migration version/dirty flag)
```
Backup directory permissions are set to `0700`, and umask is `077` throughout.

How `backup.sh` avoids common failure modes:
1. **Never sources `.env`**: `.env` is never executed by `bash` (`source`/`eval` never used). Non-secret script settings (`MUSICBOX_BACKUP_DIR`, `MUSICBOX_BACKUP_RETENTION_DAYS`) are read line-by-line with a pure-bash reader that strips matching outer quotes and does **not** expand `$(...)`, backticks, or `$VAR`.
2. **No password on command line or host process list**: Runs `pg_dump` **inside** the `postgres` container via `sh -c 'exec pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" --no-owner --no-privileges'` using the container's own environment. Local socket auth inside the official Postgres container trusts the superuser.
3. **Atomic file publication**: Output is streamed to a hidden temporary file `.musicbox-dump.XXXXXX.tmp` (mode `0600`). It is only renamed to the final `musicbox-<UTC YYYYMMDD-HHMMSS>.sql.gz` name after:
   - `pg_dump` and `gzip -n -6` both exit `0` (`set -o pipefail`),
   - file is non-empty,
   - `gzip -t` passes,
   - decompressed header contains `PostgreSQL database dump`.
   On any error, an `EXIT` trap removes temporary files. **Existing valid backups are never touched by a failed run.**
4. **Timestamp collisions avoided**: If two backups run in the same second, `-1`, `-2`, ... suffixes are appended — existing files are never overwritten.
5. **Retention only after a successful verified backup**:
   - `MUSICBOX_BACKUP_RETENTION_DAYS` / `--retention-days` must match `^[0-9]+$` and be `<= 36500` — non-numeric or negative values abort before running `pg_dump` or pruning anything.
   - `0` disables pruning (`keep all` — safe default for long-term archives if you manage disk externally).
   - Otherwise `find "$BACKUP_DIR" -maxdepth 1 -type f -name 'musicbox-*.sql.gz' -mtime +N -delete` removes expired backups and deletes their matching `.sha256` and `.meta` sidecars. `-type f` never matches or follows symlinks, and `-maxdepth 1` never descends into subdirectories. (Note GNU `find -mtime +N` matches strictly greater than `N+1` 24-hour periods — treat `N` as approximate minimum days.)

Verifying backup integrity manually:
```bash
cd /srv/musicbox-backups
gzip -t musicbox-YYYYMMDD-HHMMSS.sql.gz && echo "gzip OK"
sha256sum -c musicbox-YYYYMMDD-HHMMSS.sql.gz.sha256
cat musicbox-YYYYMMDD-HHMMSS.sql.gz.meta
```

---

## 3. Scheduling automatic backups (cron & systemd)

### Option A: cron (simplest, host crontab)
Run as the user who owns Docker access (or root with `docker compose`):
```cron
# /etc/cron.d/musicbox-backup  (adjust /opt/musicbox to your repo path)
SHELL=/bin/bash
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
15 3 * * * root cd /opt/musicbox && ./scripts/backup.sh >> /var/log/musicbox-backup.log 2>&1
```
Or in the user crontab (`crontab -e`) if Docker group access belongs to `art`:
```cron
15 3 * * * cd /opt/musicbox && ./scripts/backup.sh >> /srv/musicbox-backups/backup.log 2>&1
```

### Option B: systemd timer (ships example units in `deploy/systemd/`)
Files provided:
- `deploy/systemd/musicbox-backup.service` (`Type=oneshot`, `UMask=0077`, `NoNewPrivileges=true`, `ProtectSystem=strict` with `ReadWritePaths=/opt/musicbox/backups`)
- `deploy/systemd/musicbox-backup.timer` (`OnCalendar=*-*-* 03:15:00`, `Persistent=true`, `RandomizedDelaySec=10m`)

Install steps (adjust `WorkingDirectory`, `User`, `ExecStart`, and `ReadWritePaths` inside the unit files if your checkout is NOT `/opt/musicbox` or your backup dir is outside `./backups`):
```bash
sudo cp deploy/systemd/musicbox-backup.service deploy/systemd/musicbox-backup.timer /etc/systemd/system/
# Edit paths/user in /etc/systemd/system/musicbox-backup.service before enabling if checkout != /opt/musicbox
sudo systemctl daemon-reload
sudo systemctl enable --now musicbox-backup.timer

# Verify schedule and run once manually:
systemctl list-timers musicbox-backup.timer
sudo systemctl start musicbox-backup.service
sudo systemctl status musicbox-backup.service
ls -la /opt/musicbox/backups
```
> For **rootless Podman**, run the timer in the owning **user's** systemd instance (`~/.config/systemd/user/`, `systemctl --user enable --now musicbox-backup.timer`, `loginctl enable-linger <user>` so timers run without login), set `WorkingDirectory` and `ReadWritePaths` to the user's checkout, and ensure the user's environment (`DOCKER_HOST` or `COMPOSE="podman compose"`) matches Method A/B in the deployment README. Do **not** put `User=` in a `--user` unit. Note systemd unit specifiers (`%`) in paths must be written `%%` (our paths contain none).

### Offsite / 3-2-1 recommendation
Backups on the same disk that holds PostgreSQL protect against accidental deletion, corruption, or failed upgrades — **not** disk failure, theft, or ransomware. Follow 3-2-1:
- 3 copies of music + database backups (live + local backup disk + offsite),
- 2 different media/filesystems,
- 1 offsite (or immutable cloud object storage with versioning / object lock).

Example syncing DB backups + music to another host (run after `backup.sh`):
```bash
rsync -a --chmod=go-rwx /srv/musicbox-backups/ backupuser@backup-host:/srv/backups/musicbox-db/
rsync -a --link-dest=/srv/musicbox-backups/musicbox-... # or simply rsync incremental music (append-only / snapshot-friendly):
rsync -a --delete /srv/music/ backupuser@backup-host:/srv/backups/musicbox-music/   # omit --delete if you want soft-delete grace
```
Prefer restic/borg with append-only repository keys over `--delete` mirrors for ransomware resilience.

---

## 4. Restoring a database (`scripts/restore.sh`)

```bash
# Interactive (recommended at a terminal): you are prompted to type the exact target DB name
./scripts/restore.sh backups/musicbox-20261226-143015.sql.gz

# Non-interactive (automation / disaster recovery scripts): explicit --yes
./scripts/restore.sh --yes backups/musicbox-20261226-143015.sql.gz

# Also via Make:
make restore BACKUP=backups/musicbox-20261226-143015.sql.gz RESTORE_ARGS='--yes'
```

Options:
- `--yes` / `-y`: skip interactive prompt. **Without `--yes`, stdin must be a TTY** — piping into the script or running non-interactively without `--yes` is refused, so cron/pipes can never accidentally wipe a database.
- `--require-checksum`: refuse if `<file>.sha256` sidecar is missing (recommended strict mode). Without this flag, missing sidecar prints a warning and continues after gzip/SQL verification, allowing restores from externally generated `.sql` or `.sql.gz` files.
- `--ready-timeout SEC` (default `180`, min `5`): max seconds to wait for backend `/readyz` after swap before automatic rollback.
- `--env-file FILE`, `--project-dir DIR`, and `COMPOSE` env: identical semantics to `backup.sh`.

Supported input formats:
- `.sql.gz` (detected by gzip magic bytes `1f 8b`, **not** filename extension alone) — `gzip -t` integrity checked, decompressed on the fly via `gzip -dc` into `psql` (`pipefail` catches decompression failures mid-stream).
- Plain `.sql` — checked non-empty and containing recognizable SQL/dump markers (`PostgreSQL database dump`, `CREATE`, `INSERT`, or `SET` near the start).

### How two-phase restore-and-swap protects your data

Unlike naive `DROP DATABASE` + `psql < backup.sql` pipelines (which leave you with a half-imported or empty database if the dump is truncated or has a SQL error), `restore.sh` stages into a brand-new database first:

1. **Phase 0 — offline verification (live stack completely untouched):**
   - Verify file readability, magic bytes, `gzip -t` (for gz), and `.sha256` sidecar (SHA-256 of the exact target file compared to expected hash — never executes filenames from the sidecar). Mismatch aborts **before** creating or stopping anything.
   - Verify `postgres` container responds to `pg_isready` and read exact `POSTGRES_DB` from container env. Refuse system databases (`postgres`, `template0`, `template1`).
   - Confirm operator intent (`--yes` or interactive typed DB name).
2. **Phase 1 — staging load (live backend keeps serving):**
   - Generate collision-free, <=63-byte identifier names: `<orig_prefix>_rst_<8hex>` (staging) and `<orig_prefix>_old_<8hex>` (preserved original).
   - `CREATE DATABASE "<tmp>" TEMPLATE template0;` via `psql` with `:"var"` identifier quoting (no SQL string injection — all SQL passes through stdin with psql `-v` variables, never interpolated into shell).
   - Stream dump into staging DB with `psql -X -q -v ON_ERROR_STOP=1 --single-transaction`:
     - `-X` (`--no-psqlrc`) prevents a custom `.psqlrc` inside the container altering behavior.
     - `--single-transaction` + `ON_ERROR_STOP=1` rolls back **everything** on the first SQL error. Newer PostgreSQL 16 `pg_dump` `\restrict`/`\unrestrict` meta-commands are handled natively by `psql`.
   - Validate staging DB contains `public.users` (refuses non-MusicBox or empty dumps). Also make sure `public` table restore succeeded before touching production.
   - **If anything in Phase 1 fails:** `trap` drops only the staging DB (`DROP DATABASE` only on the staging name, verified via `pg_database`), restarts nothing because backend was never stopped, and the **original database is 100% unchanged and the backend keeps running**.
3. **Phase 2 — minimal-downtime atomic swap + readiness verification:**
   - Stop `backend` container (`docker compose stop backend`) — only now does brief downtime begin.
   - Terminate remaining backend connections to target DB (`pg_terminate_backend` excluding current session).
   - `ALTER DATABASE "<orig>" RENAME TO "<old>";` — original data is **renamed and preserved**, never dropped first!
   - `ALTER DATABASE "<tmp>" RENAME TO "<orig>";`.
   - Start backend (`docker compose up -d backend`): backend runs embedded `golang-migrate` migrations automatically — **restoring an older backup into a newer release upgrades its schema on startup**.
   - Poll `wget -qO- http://127.0.0.1:8080/readyz` inside backend container until DB ready or `--ready-timeout` expires (up to 180s default for migrations on large libraries).
4. **Outcome:**
   - **Ready:** Sets success state, terminates connections to and drops the `<old>` pre-restore DB (if drop is blocked by a lingering connection it prints a manual `DROP DATABASE` command and still reports restore success — never rolls back a healthy new DB just because cleanup failed). Prints restored DB size and health.
   - **Any failure after swap (e.g. backend fails readiness within timeout):** Trap stops backend, checks **ground-truth database existence in `pg_database`** (never relying only on host flags), moves the failing new DB aside to `<orig_prefix>_bad_<8hex>` (retained for forensics — or drops it only if rename aside fails *and* `<old>` is confirmed to exist), renames `<old>` back to original name `<orig>`, and restarts backend. Your previous data returns intact.

Downtime window: Phase 1 (decompression + SQL import, which can take minutes on a multi-GB database) runs **while the live stack stays online**. Downtime is only Phase 2's `stop` -> two `ALTER DATABASE ... RENAME` statements -> backend start & migration check (typically 5–30 seconds).

### Restore script exit codes and signals
- `0` = restored, backend ready, migrations applied.
- Non-zero = restore aborted. Review stderr — the script explicitly states whether original DB was never touched or automatic rollback succeeded. On SIGINT/SIGTERM, trap runs the same recovery path and exits `130`/`143`.

---

## 5. Full disaster recovery on a brand-new machine

Scenario: the original server is gone. You have:
1. A backup file `musicbox-....sql.gz` (+ `.sha256`),
2. Your music files (or an external drive containing them),
3. Ideally your saved `.env` (or at least its secrets — see below).

Steps:
```bash
# 1. Install Docker Engine + Docker Compose on the new host. Verify:
docker compose version
ffmpeg -version   # host ffmpeg not required for container (baked in image), only needed if creating local test files

# 2. Clone repository and checkout exact release tag matching (or newer than) the backup:
git clone https://github.com/<you>/musicbox.git /opt/musicbox
cd /opt/musicbox
git checkout v1.0.0

# 3. Mount / copy music files to a host directory (e.g. /srv/music) and ensure UID 10001 can read them:
chmod -R a+rX /srv/music

# 4. Restore or create .env (mode 0600).
#    If restoring a saved .env: verify MUSICBOX_MUSIC_PATH points to the NEW host music path
#    and MUSICBOX_WEB_PORT is available.
cp /path/to/saved/.env ./.env
chmod 0600 ./.env

#    If you do NOT have the old .env: generate a fresh one. Users' passwords still work because
#    password hashes live in the database; all old JWTs are invalidated so everyone simply logs in again:
# ./scripts/init-env.sh --music-path /srv/music --port 80

# Ensure bootstrap admin vars in .env are BOTH empty if DB already has an admin, or leave generated pair —
# bootstrap skips when an active admin exists and never overwrites an existing password.

# 5. Edit MUSICBOX_MUSIC_PATH if needed (without sourcing .env), then start ONLY PostgreSQL first:
docker compose up -d postgres
docker compose exec postgres pg_isready

# 6. Restore the database into a brand-new DB. Note backend service is not running yet,
#    which is perfect: restore.sh stops/starts backend cleanly and verifies /readyz at the end,
#    automatically running migrations from the backup's schema version up to v1.0.0.
./scripts/restore.sh --require-checksum --yes /path/to/musicbox-YYYYMMDD-HHMMSS.sql.gz

# 7. Start web (and ensure backend healthy). Compose starts web once backend is healthy.
docker compose up -d

# 8. Verify application health and stream from restored catalog (tracks rows reference /music paths —
#    since music is mounted at the same container path /music, no rescan is required to stream existing tracks!):
docker compose ps
./scripts/smoke-stack.sh --env-file .env --require-library
```

If music files moved to a different mount structure so old `path` values no longer exist on disk, add the new library root in Admin -> Library (or update via SQL carefully) and trigger a fresh **scan** — MusicBox reconciles files by path/content hash and re-links metadata. Caches regenerate automatically as tracks are played.

---

## 6. Troubleshooting backup/restore

| Symptom | Cause | Fix |
|---|---|---|
| `pg_dump failed — no final backup file was written` | `postgres` container down/restarting, wrong compose project (`COMPOSE` without `-p` or wrong `--project-dir`), or disk full | Run `docker compose ps` with the same `COMPOSE`/`--project-dir`. Check `df -h` on backup filesystem. Old backups untouched — fix and re-run. |
| `SHA-256 checksum MISMATCH` or `gzip integrity check failed` | Backup file modified/truncated after creation (bad copy, interrupted rsync/scp) | Re-copy with `rsync -c` or re-download from offsite source and re-check `sha256sum -c`. Original DB untouched. |
| `restore.sh: ... SQL load into staging database failed` | SQL dump corrupted mid-way, non-compatible SQL, or non-MusicBox SQL | Nothing lost — staging DB dropped, original DB never touched, backend never stopped. Use a different verified backup. |
| `retention days must be a non-negative integer` | `MUSICBOX_BACKUP_RETENTION_DAYS` contains non-digits, negative number, or quotes/inline comment misquoted | Set integer `0`..`36500` on its own `MUSICBOX_BACKUP_RETENTION_DAYS=30` line (no inline `# comment` after unquoted value in `.env` readers — put comments on separate lines). |
| `MUSICBOX_DB_PASSWORD` contains `$` when edited manually in `.env` | Compose dotenv interpolation expands `$VAR` in unquoted/double-quoted values | Use hex passwords (as generated by `init-env.sh`) or single-quote values with `$` in `.env` (`MUSICBOX_DB_PASSWORD='abc$def'`). Changing DB password after first init requires `ALTER USER ... WITH PASSWORD` because Postgres ignores `POSTGRES_PASSWORD` on an already-initialized data directory! |

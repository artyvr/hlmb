#!/usr/bin/env bash
# shellcheck disable=SC2016,SC2317
# MusicBox two-phase atomic PostgreSQL restore.
# Phase 1: verify checksum/gzip, load into a brand-new temporary DB in ONE
#          transaction with ON_ERROR_STOP=1, validate it. Live DB untouched.
# Phase 2: briefly stop backend, rename current DB -> _old_<rand> and temp DB ->
#          current name, start backend (applies migrations), wait for /readyz.
#          On any failure after swap, automatic rollback renames original back.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PROJECT_DIR="$ROOT_DIR"
ENV_FILE=""
YES=0
REQUIRE_CHECKSUM=0
READY_TIMEOUT=180
BACKUP_ARG=""
COMPOSE_STR="${COMPOSE:-docker compose}"

usage() {
    cat <<'EOF'
Usage: ./scripts/restore.sh [options] <backup.sql.gz | backup.sql>

Restore a MusicBox PostgreSQL dump into the running compose `postgres` service.
Uses two-phase restore-and-swap so a corrupt dump or SQL error cannot destroy
your current database.

Options:
  --yes, -y               Skip interactive confirmation (required for non-TTY/cron)
  --require-checksum      Refuse backup if <file>.sha256 sidecar is missing
  --ready-timeout SEC     Seconds to wait for backend /readyz after swap (default: 180)
  --env-file FILE         Pass --env-file FILE to compose and read DB metadata from compose
  --project-dir DIR       Compose project directory (default: repository root)
  --help                  Show this help

Environment:
  COMPOSE                 Compose command (default: "docker compose"; e.g.
                          COMPOSE="podman compose" or COMPOSE="docker compose -p myproj").
                          Split on spaces into an array — never eval'd.

Safety properties:
  - Verifies gzip integrity and .sha256 sidecar (when present) BEFORE touching DB.
  - Without --yes, requires interactive TTY and typing the exact database name.
  - Stops backend only AFTER the new DB loads cleanly in full, minimizing downtime.
  - Original DB is renamed (never dropped first) and automatically restored if
    the restored DB fails to start backend / pass /readyz.
EOF
}

die() {
    printf 'restore.sh: error: %s\n' "$*" >&2
    exit 1
}

# Compose array + flags (populated after arg parsing).
COMPOSE_FULL=()
TMP_DB=""
OLD_DB=""
FAILED_DB=""
ORIG_DB=""
BACKEND_DISRUPTED=0
SUCCESS=0

# Run SQL (on stdin) against maintenance DB `postgres` inside postgres container.
# SQL uses psql vars :"orig", :"tmp", :"old", :"failed" (quoted identifiers) and
# :'orig' (quoted string literal) — never interpolated by host shell.
pg_admin_sql() {
    "${COMPOSE_FULL[@]}" exec -T postgres \
        sh -c 'exec psql -X -q -At -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d postgres -v orig="$POSTGRES_DB" -v tmp="$1" -v old="$2" -v failed="$3"' \
        sh "$TMP_DB" "$OLD_DB" "$FAILED_DB"
}

# Ground-truth existence check by exact database name (no reliance on host flags).
db_exists() {
    local name="$1"
    [[ -n "$name" ]] || return 1
    local out
    out="$(printf '%s\n' "SELECT 1 FROM pg_database WHERE datname = :'check' LIMIT 1;" | \
        "${COMPOSE_FULL[@]}" exec -T postgres \
            sh -c 'psql -X -q -At -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d postgres -v check="$1"' sh "$name" 2>/dev/null || true)"
    [[ "$out" == "1" ]]
}

terminate_db_conns() {
    local which_var="$1"
    case "$which_var" in
        orig)   printf '%s\n' "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = :'orig' AND pid <> pg_backend_pid();" ;;
        tmp)    printf '%s\n' "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = :'tmp' AND pid <> pg_backend_pid();" ;;
        old)    printf '%s\n' "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = :'old' AND pid <> pg_backend_pid();" ;;
        failed) printf '%s\n' "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = :'failed' AND pid <> pg_backend_pid();" ;;
    esac | pg_admin_sql >/dev/null 2>&1 || true
}

cleanup_exit() {
    local rc=$?
    trap - EXIT INT TERM
    set +e

    if (( SUCCESS == 1 )); then
        exit "$rc"
    fi

    echo "restore.sh: restore did NOT complete (exit ${rc}) — running recovery cleanup..." >&2

    # Drop leftover staging DB if one still exists under TMP_DB name.
    if db_exists "$TMP_DB"; then
        terminate_db_conns tmp
        printf '%s\n' 'DROP DATABASE IF EXISTS :"tmp";' | pg_admin_sql >/dev/null 2>&1 || true
    fi

    # Only roll back if the original database is still preserved under OLD_DB name.
    # Never drop ORIG_DB unless OLD_DB is verified to exist in pg_database first.
    if db_exists "$OLD_DB"; then
        "${COMPOSE_FULL[@]}" stop backend </dev/null >/dev/null 2>&1 || true
        BACKEND_DISRUPTED=1
        terminate_db_conns orig
        terminate_db_conns old

        if db_exists "$ORIG_DB"; then
            if printf '%s\n' 'ALTER DATABASE :"orig" RENAME TO :"failed";' | pg_admin_sql >/dev/null 2>&1; then
                echo "restore.sh: moved failed restored DB aside to '${FAILED_DB}' for inspection (drop manually when done)." >&2
            else
                terminate_db_conns orig
                if printf '%s\n' 'DROP DATABASE IF EXISTS :"orig";' | pg_admin_sql >/dev/null 2>&1; then
                    echo "restore.sh: dropped failed restored DB after rename aside failed (original safe in '${OLD_DB}')." >&2
                else
                    echo "restore.sh: CRITICAL: could not move failed DB '${ORIG_DB}' aside. Original data is SAFE in '${OLD_DB}'." >&2
                fi
            fi
        fi

        if ! db_exists "$ORIG_DB"; then
            if printf '%s\n' 'ALTER DATABASE :"old" RENAME TO :"orig";' | pg_admin_sql >/dev/null 2>&1; then
                echo "restore.sh: ROLLBACK OK — original database '${ORIG_DB}' restored." >&2
            else
                echo "restore.sh: CRITICAL: rollback rename failed. Original data is SAFE in '${OLD_DB}'." >&2
                echo "Manual recovery inside postgres container: ALTER DATABASE \"${OLD_DB}\" RENAME TO \"${ORIG_DB}\";" >&2
            fi
        else
            echo "restore.sh: CRITICAL: '${ORIG_DB}' still occupied. Original data is SAFE in '${OLD_DB}'." >&2
        fi
    elif (( BACKEND_DISRUPTED == 0 )); then
        echo "restore.sh: original database '${ORIG_DB:-<unknown>}' was NEVER modified." >&2
    fi

    # Always make a best effort to bring backend back up.
    if (( BACKEND_DISRUPTED == 1 )); then
        "${COMPOSE_FULL[@]}" start backend </dev/null >/dev/null 2>&1 || \
            "${COMPOSE_FULL[@]}" up -d backend </dev/null >/dev/null 2>&1 || \
            echo "restore.sh: WARNING: could not restart backend automatically; run 'docker compose up -d backend'." >&2
    fi

    exit "$rc"
}

trap cleanup_exit EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

while (($# > 0)); do
    case "$1" in
        --yes|-y)
            YES=1
            shift
            ;;
        --require-checksum)
            REQUIRE_CHECKSUM=1
            shift
            ;;
        --ready-timeout)
            (($# >= 2)) || die "--ready-timeout requires a value"
            READY_TIMEOUT="$2"
            shift 2
            ;;
        --env-file)
            (($# >= 2)) || die "--env-file requires a value"
            ENV_FILE="$2"
            shift 2
            ;;
        --project-dir)
            (($# >= 2)) || die "--project-dir requires a value"
            PROJECT_DIR="$2"
            shift 2
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        -*)
            die "unknown option: $1 (use --help)"
            ;;
        *)
            [[ -z "$BACKUP_ARG" ]] || die "multiple backup files given (expected exactly one)"
            BACKUP_ARG="$1"
            shift
            ;;
    esac
done

[[ -n "$BACKUP_ARG" ]] || { usage >&2; die "missing backup file argument"; }
if [[ ! "$READY_TIMEOUT" =~ ^[0-9]+$ ]] || ((10#$READY_TIMEOUT < 5)); then
    die "--ready-timeout must be an integer >= 5"
fi
[[ -f "$BACKUP_ARG" && -r "$BACKUP_ARG" ]] || die "backup file does not exist or is not readable: $BACKUP_ARG"
[[ -d "$PROJECT_DIR" ]] || die "project directory does not exist: $PROJECT_DIR"
PROJECT_DIR="$(cd "$PROJECT_DIR" && pwd)"
BACKUP_FILE="$(cd "$(dirname "$BACKUP_ARG")" && pwd)/$(basename "$BACKUP_ARG")"

read -r -a COMPOSE_BASE <<< "$COMPOSE_STR"
COMPOSE_FLAGS=()
if [[ -n "$ENV_FILE" ]]; then
    [[ -f "$ENV_FILE" ]] || die "--env-file not found: $ENV_FILE"
    ABS_ENV="$(cd "$(dirname "$ENV_FILE")" && pwd)/$(basename "$ENV_FILE")"
    COMPOSE_FLAGS+=(--env-file "$ABS_ENV")
fi
COMPOSE_FULL=("${COMPOSE_BASE[@]}" "${COMPOSE_FLAGS[@]}")

cd "$PROJECT_DIR"

# --- Phase 0: file integrity checks BEFORE any DB connection changes ---
MAGIC="$(head -c 2 -- "$BACKUP_FILE" | od -An -tx1 | tr -d ' \n')"
DECOMPRESS=()
if [[ "$MAGIC" == "1f8b" ]]; then
    gzip -t -- "$BACKUP_FILE" || die "gzip integrity check failed — file is truncated or corrupted (database NOT touched)"
    DECOMPRESS=(gzip -dc --)
    echo "Verified gzip stream integrity: $(basename "$BACKUP_FILE")"
else
    [[ -s "$BACKUP_FILE" ]] || die "SQL file is empty (database NOT touched)"
    HEAD_SAMPLE="$(head -c 8192 -- "$BACKUP_FILE" | LC_ALL=C tr -d '\000' || true)"
    if [[ "$HEAD_SAMPLE" != *"PostgreSQL database dump"* && "$HEAD_SAMPLE" != *"CREATE "* && "$HEAD_SAMPLE" != *"INSERT "* && "$HEAD_SAMPLE" != *"SET "* ]]; then
        die "file is neither gzip-compressed nor recognizable SQL dump (database NOT touched)"
    fi
    DECOMPRESS=(cat --)
    echo "Detected uncompressed plain SQL input"
fi

if [[ -f "$BACKUP_FILE.sha256" ]]; then
    EXPECTED_SHA="$(awk 'NF {print $1; exit}' "$BACKUP_FILE.sha256")"
    EXPECTED_SHA="${EXPECTED_SHA,,}"
    [[ "$EXPECTED_SHA" =~ ^[0-9a-f]{64}$ ]] || die "invalid SHA-256 sidecar format: $BACKUP_FILE.sha256"
    ACTUAL_SHA="$(sha256sum -- "$BACKUP_FILE" | awk '{print $1}')"
    [[ "$ACTUAL_SHA" == "$EXPECTED_SHA" ]] || die "SHA-256 checksum MISMATCH for $(basename "$BACKUP_FILE") — refusing to touch database"
    echo "Verified SHA-256 sidecar checksum: $ACTUAL_SHA"
else
    (( REQUIRE_CHECKSUM == 0 )) || die "--require-checksum set and sidecar missing: $BACKUP_FILE.sha256"
    echo "WARNING: no .sha256 sidecar found; verified gzip/SQL format only." >&2
fi

# --- Preflight postgres service and identify target database from container env ---
if ! "${COMPOSE_FULL[@]}" exec -T postgres sh -c 'exec pg_isready -q -U "$POSTGRES_USER"' </dev/null >/dev/null 2>&1; then
    die "postgres service is not running/ready in compose project ($PROJECT_DIR)"
fi
ORIG_DB="$("${COMPOSE_FULL[@]}" exec -T postgres sh -c 'printf "%s" "$POSTGRES_DB"' </dev/null)"
[[ -n "$ORIG_DB" ]] || die "could not determine POSTGRES_DB from postgres container"
[[ "$ORIG_DB" != "postgres" && "$ORIG_DB" != "template0" && "$ORIG_DB" != "template1" ]] || die "refusing to restore over system database '$ORIG_DB'"
[[ "$ORIG_DB" =~ ^[A-Za-z0-9_][A-Za-z0-9_.-]*$ ]] || die "database name '$ORIG_DB' contains unsupported characters for safe temp-name derivation"

if (( YES == 0 )); then
    if [[ ! -t 0 ]]; then
        die "refusing non-interactive restore without --yes (stdin is not a TTY)"
    fi
    echo "WARNING: This will replace database '${ORIG_DB}' in compose project '${PROJECT_DIR}'." >&2
    echo "A pre-restore copy is kept only until the new database becomes ready." >&2
    printf 'Type the database name (%s) to continue: ' "$ORIG_DB" >&2
    IFS= read -r CONFIRM_ANSWER
    [[ "$CONFIRM_ANSWER" == "$ORIG_DB" ]] || die "confirmation text did not match '$ORIG_DB' — aborted"
fi

SUFFIX="$(od -An -N4 -tx1 /dev/urandom | tr -d ' \n')"
BASE_PREFIX="${ORIG_DB:0:44}"
TMP_DB="${BASE_PREFIX}_rst_${SUFFIX}"
OLD_DB="${BASE_PREFIX}_old_${SUFFIX}"
FAILED_DB="${BASE_PREFIX}_bad_${SUFFIX}"

# --- Phase 1: create & load temporary database while live stack keeps serving ---
echo "Phase 1: creating temporary staging database '${TMP_DB}'..."
printf '%s\n' 'CREATE DATABASE :"tmp" TEMPLATE template0;' | pg_admin_sql

echo "Phase 1: loading SQL into staging database in a single transaction (ON_ERROR_STOP=1)..."
if ! "${DECOMPRESS[@]}" "$BACKUP_FILE" | "${COMPOSE_FULL[@]}" exec -T postgres \
    sh -c 'exec psql -X -q -v ON_ERROR_STOP=1 --single-transaction -U "$POSTGRES_USER" -d "$1"' sh "$TMP_DB" >/dev/null; then
    die "SQL load into staging database failed — original database '${ORIG_DB}' untouched"
fi

TMP_CHECK=""
if ! TMP_CHECK="$(
    printf '%s\n' "SELECT CASE WHEN to_regclass('public.users') IS NOT NULL THEN 'ok' ELSE 'missing' END;" |
        "${COMPOSE_FULL[@]}" exec -T postgres \
            sh -c 'psql -X -q -At -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$1"' sh "$TMP_DB"
)"; then
    die "could not validate staging database schema — original database '${ORIG_DB}' untouched"
fi
[[ "$TMP_CHECK" == "ok" ]] || die "staging database does not contain a MusicBox schema (missing public.users) — refusing to swap"

# --- Phase 2: minimal-downtime swap and readiness verification ---
echo "Phase 2: staging load succeeded — stopping backend for atomic database swap..."
BACKEND_DISRUPTED=1
"${COMPOSE_FULL[@]}" stop backend </dev/null >/dev/null

terminate_db_conns orig
echo "Phase 2: renaming '${ORIG_DB}' -> '${OLD_DB}' and '${TMP_DB}' -> '${ORIG_DB}'..."
printf '%s\n' 'ALTER DATABASE :"orig" RENAME TO :"old";' | pg_admin_sql

printf '%s\n' 'ALTER DATABASE :"tmp" RENAME TO :"orig";' | pg_admin_sql

echo "Phase 2: starting backend (automatic schema migrations run at startup)..."
"${COMPOSE_FULL[@]}" up -d backend </dev/null >/dev/null

echo "Waiting up to ${READY_TIMEOUT}s for backend /readyz..."
DEADLINE=$((SECONDS + 10#$READY_TIMEOUT))
READY=0
while (( SECONDS < DEADLINE )); do
    if "${COMPOSE_FULL[@]}" exec -T backend wget -qO- http://127.0.0.1:8080/readyz </dev/null >/dev/null 2>&1; then
        READY=1
        break
    fi
    sleep 2
done
(( READY == 1 )) || die "backend did not become ready after restore — rolling back to original database"

SUCCESS=1

# Drop retained pre-restore DB now that new one is verified healthy (best effort).
terminate_db_conns old
if ! printf '%s\n' 'DROP DATABASE IF EXISTS :"old";' | pg_admin_sql >/dev/null 2>&1; then
    echo "WARNING: could not drop retained pre-restore database '${OLD_DB}'. Drop it manually once confirmed unneeded:" >&2
    echo "  docker compose exec postgres psql -U \"\$POSTGRES_USER\" -d postgres -c 'DROP DATABASE \"${OLD_DB}\"'" >&2
fi

DB_SIZE="$("${COMPOSE_FULL[@]}" exec -T postgres sh -c 'psql -X -At -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "SELECT pg_size_pretty(pg_database_size(current_database()))"' </dev/null 2>/dev/null || true)"

printf 'Restore complete and backend ready:\n'
printf '  database: %s (size %s)\n' "$ORIG_DB" "${DB_SIZE:-unknown}"
printf '  source:   %s\n' "$BACKUP_FILE"
printf '  backend:  healthy (migrations applied automatically on startup)\n'
exit 0

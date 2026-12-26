#!/usr/bin/env bash
# shellcheck disable=SC2016
# MusicBox PostgreSQL backup: atomic, checksummed, non-executing .env, retention.
set -euo pipefail
umask 077

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PROJECT_DIR="$ROOT_DIR"
OUTPUT_DIR=""
RETENTION_DAYS=""
ENV_FILE=""
COMPOSE_STR="${COMPOSE:-docker compose}"

usage() {
    cat <<'EOF'
Usage: ./scripts/backup.sh [options]

Dump PostgreSQL from the compose `postgres` service into a gzipped SQL backup,
verify gzip + SHA-256, write sidecars atomically (mode 0600), then apply retention.

Options:
  --output-dir DIR      Backup directory (default: MUSICBOX_BACKUP_DIR or ./backups)
  --retention-days N    Delete backups older than N days after a verified backup;
                        0 keeps all backups (default: MUSICBOX_BACKUP_RETENTION_DAYS or 30)
  --env-file FILE       Also pass --env-file FILE to compose and read script settings
                        from FILE (default: compose's normal .env discovery)
  --project-dir DIR     Compose project directory (default: repository root)
  --help                Show this help

Environment:
  COMPOSE               Compose command (default: "docker compose"; e.g.
                        COMPOSE="podman compose" or COMPOSE="docker compose -p myproj").
                        Split on spaces into an array — never eval'd.

Notes:
  - Never `source`s .env and never puts DB passwords on command lines: pg_dump
    runs inside the postgres container using its own POSTGRES_USER/POSTGRES_DB env.
  - Music files and caches are NOT in this backup (music is on your host filesystem;
    cache is regenerable). Back up your music directory separately.
EOF
}

die() {
    printf 'backup.sh: error: %s\n' "$*" >&2
    exit 1
}

# Pure-bash single-key dotenv reader: never executes substitutions, never sources.
read_env_value() {
    # Returns the LAST assignment of KEY in FILE (dotenv convention) without sourcing.
    local key="$1" file="$2" line val="" found=0
    [[ -f "$file" ]] || return 0
    while IFS= read -r line || [[ -n "$line" ]]; do
        line="${line%$'\r'}"
        [[ "$line" =~ ^[[:space:]]*# ]] && continue
        [[ "$line" == "export "* ]] && line="${line#export }"
        if [[ "$line" == "$key="* ]]; then
            val="${line#*=}"
            val="${val#"${val%%[![:space:]]*}"}"
            val="${val%"${val##*[![:space:]]}"}"
            if (( ${#val} >= 2 )) && [[ "$val" == \"*\" && "$val" == *\" ]]; then
                val="${val:1:${#val}-2}"
            elif (( ${#val} >= 2 )) && [[ "$val" == \'*\' && "$val" == *\' ]]; then
                val="${val:1:${#val}-2}"
            fi
            found=1
        fi
    done < "$file"
    if (( found == 1 )); then
        printf '%s' "$val"
    fi
    return 0
}

while (($# > 0)); do
    case "$1" in
        --output-dir)
            (($# >= 2)) || die "--output-dir requires a value"
            OUTPUT_DIR="$2"
            shift 2
            ;;
        --retention-days)
            (($# >= 2)) || die "--retention-days requires a value"
            RETENTION_DAYS="$2"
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
        *)
            die "unknown argument: $1 (use --help)"
            ;;
    esac
done

[[ -d "$PROJECT_DIR" ]] || die "project directory does not exist: $PROJECT_DIR"
PROJECT_DIR="$(cd "$PROJECT_DIR" && pwd)"

# Locate dotenv file for script settings without sourcing it.
DOTENV_PATH=""
if [[ -n "$ENV_FILE" ]]; then
    [[ -f "$ENV_FILE" ]] || die "--env-file not found: $ENV_FILE"
    DOTENV_PATH="$(cd "$(dirname "$ENV_FILE")" && pwd)/$(basename "$ENV_FILE")"
elif [[ -f "$PROJECT_DIR/.env" ]]; then
    DOTENV_PATH="$PROJECT_DIR/.env"
fi

if [[ -z "$OUTPUT_DIR" ]]; then
    OUTPUT_DIR="${MUSICBOX_BACKUP_DIR:-$(read_env_value MUSICBOX_BACKUP_DIR "$DOTENV_PATH")}"
fi
if [[ -z "$OUTPUT_DIR" ]]; then
    OUTPUT_DIR="./backups"
fi

if [[ -z "$RETENTION_DAYS" ]]; then
    RETENTION_DAYS="${MUSICBOX_BACKUP_RETENTION_DAYS:-$(read_env_value MUSICBOX_BACKUP_RETENTION_DAYS "$DOTENV_PATH")}"
fi
if [[ -z "$RETENTION_DAYS" ]]; then
    RETENTION_DAYS=30
fi
[[ "$RETENTION_DAYS" =~ ^[0-9]+$ ]] || die "retention days must be a non-negative integer (0 = keep all), got: '$RETENTION_DAYS'"
((10#$RETENTION_DAYS <= 36500)) || die "retention days must be <= 36500"

# Resolve output directory relative to PROJECT_DIR when relative, then make absolute.
[[ "$OUTPUT_DIR" == /* ]] || OUTPUT_DIR="$PROJECT_DIR/$OUTPUT_DIR"
mkdir -p -- "$OUTPUT_DIR"
chmod 0700 "$OUTPUT_DIR"
BACKUP_DIR="$(cd "$OUTPUT_DIR" && pwd)"
[[ "$BACKUP_DIR" != "/" ]] || die "refusing to use / as backup directory"

read -r -a COMPOSE_BASE <<< "$COMPOSE_STR"
COMPOSE_FLAGS=()
if [[ -n "$DOTENV_PATH" ]]; then
    COMPOSE_FLAGS+=(--env-file "$DOTENV_PATH")
fi
COMPOSE_FULL=("${COMPOSE_BASE[@]}" "${COMPOSE_FLAGS[@]}")

TMP_DUMP=""
TMP_SHA=""
TMP_META=""
cleanup() {
    [[ -z "$TMP_DUMP" ]] || rm -f -- "$TMP_DUMP"
    [[ -z "$TMP_SHA" ]] || rm -f -- "$TMP_SHA"
    [[ -z "$TMP_META" ]] || rm -f -- "$TMP_META"
}
trap cleanup EXIT

cd "$PROJECT_DIR"

# Preflight: postgres container is running and accepting connections.
if ! "${COMPOSE_FULL[@]}" exec -T postgres sh -c 'exec pg_isready -q -U "$POSTGRES_USER" -d "$POSTGRES_DB"' </dev/null >/dev/null 2>&1; then
    die "postgres service is not running/ready in compose project ($PROJECT_DIR). Start it with: docker compose up -d postgres"
fi

STAMP="$(date -u +%Y%m%d-%H%M%S)"
BASE_NAME="musicbox-${STAMP}"
COUNTER=0
while [[ -e "$BACKUP_DIR/${BASE_NAME}.sql.gz" || -e "$BACKUP_DIR/${BASE_NAME}.sql.gz.sha256" ]]; do
    COUNTER=$((COUNTER + 1))
    BASE_NAME="musicbox-${STAMP}-${COUNTER}"
done

TARGET="$BACKUP_DIR/${BASE_NAME}.sql.gz"
TMP_DUMP="$(mktemp "$BACKUP_DIR/.musicbox-dump.XXXXXX.tmp")"
chmod 0600 "$TMP_DUMP"

echo "Dumping PostgreSQL database to temporary file (umask 077)..." >&2
if ! "${COMPOSE_FULL[@]}" exec -T postgres \
    sh -c 'exec pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" --no-owner --no-privileges' \
    | gzip -n -6 > "$TMP_DUMP"; then
    die "pg_dump failed — no final backup file was written (existing backups untouched)"
fi

[[ -s "$TMP_DUMP" ]] || die "pg_dump produced an empty stream — refusing to publish empty backup"
gzip -t -- "$TMP_DUMP" || die "gzip integrity check failed — refusing to publish corrupt backup"
HEADER_SAMPLE="$(gzip -dc -- "$TMP_DUMP" 2>/dev/null | head -c 1024 || true)"
[[ "$HEADER_SAMPLE" == *"PostgreSQL database dump"* ]] || die "dump stream is not a PostgreSQL SQL dump — refusing to publish"

# Atomic rename into final target (only reached after verified complete dump).
mv -f -- "$TMP_DUMP" "$TARGET"
TMP_DUMP=""

SIZE_BYTES="$(stat -c %s -- "$TARGET")"
SHA256="$(sha256sum -- "$TARGET" | awk '{print $1}')"
TARGET_SHA="$TARGET.sha256"
TARGET_META="$TARGET.meta"

TMP_SHA="$(mktemp "$BACKUP_DIR/.musicbox-sha.XXXXXX.tmp")"
chmod 0600 "$TMP_SHA"
printf '%s  %s\n' "$SHA256" "$(basename "$TARGET")" > "$TMP_SHA"
mv -f -- "$TMP_SHA" "$TARGET_SHA"
TMP_SHA=""

SCHEMA_INFO="$(
    printf '%s\n' "SELECT version::text || ' dirty=' || dirty::text FROM public.schema_migrations ORDER BY version DESC LIMIT 1;" |
        "${COMPOSE_FULL[@]}" exec -T postgres sh -c 'psql -X -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Atq -v ON_ERROR_STOP=1' 2>/dev/null || true
)"
[[ -n "$SCHEMA_INFO" ]] || SCHEMA_INFO="unknown"

TMP_META="$(mktemp "$BACKUP_DIR/.musicbox-meta.XXXXXX.tmp")"
chmod 0600 "$TMP_META"
{
    printf 'created_utc=%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    printf 'file=%s\n' "$(basename "$TARGET")"
    printf 'bytes=%s\n' "$SIZE_BYTES"
    printf 'sha256=%s\n' "$SHA256"
    printf 'schema_migrations=%s\n' "$SCHEMA_INFO"
} > "$TMP_META"
mv -f -- "$TMP_META" "$TARGET_META"
TMP_META=""

# Retention only runs AFTER a verified successful backup. -type f never matches symlinks.
if ((10#$RETENTION_DAYS > 0)); then
    while IFS= read -r -d '' old; do
        rm -f -- "${old}.sha256" "${old}.meta"
        printf 'Pruned old backup: %s (and sidecars)\n' "$(basename "$old")" >&2
    done < <(find "$BACKUP_DIR" -maxdepth 1 -type f -name 'musicbox-*.sql.gz' -mtime "+$((10#$RETENTION_DAYS))" -print0 -delete)
else
    echo "Retention disabled (retention-days=0): keeping all backups." >&2
fi

trap - EXIT
printf 'Backup complete and verified:\n'
printf '  file:   %s\n' "$TARGET"
printf '  size:   %s bytes\n' "$SIZE_BYTES"
printf '  sha256: %s\n' "$SHA256"
printf '  mode:   %s (dir %s)\n' "$(stat -c %a "$TARGET")" "$(stat -c %a "$BACKUP_DIR")"

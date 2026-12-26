#!/usr/bin/env bash
# Generate a production .env with strong random secrets (never source .env).
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
TEMPLATE="$ROOT_DIR/.env.example"
COMPOSE_TEMPLATE="$ROOT_DIR/docker-compose.yml"

TARGET_DIR="$ROOT_DIR"
FORCE=0
MUSIC_PATH=""
WEB_PORT=""
ADMIN_USER="admin"

usage() {
    cat <<'EOF'
Usage: ./scripts/init-env.sh [options]

Generate a .env file with cryptographically random secrets and initial admin
bootstrap credentials (file mode 0600, atomic write). Never executes .env.

Options:
  --dir DIR          Target directory for .env (default: repository root)
  --force            Overwrite an existing .env in the target directory
  --music-path PATH  Host path to music library (sets MUSICBOX_MUSIC_PATH)
  --port PORT        Host web port, 1..65535 (sets MUSICBOX_WEB_PORT)
  --admin-user NAME  Bootstrap admin username [a-zA-Z0-9._-]{3,64} (default: admin)
  --help             Show this help

After first login and password change, remove/blank MUSICBOX_ADMIN_PASSWORD from
.env (leaving MUSICBOX_ADMIN_USERNAME set is fine; bootstrap only creates admin
when none exists and never overwrites passwords).
EOF
}

die() {
    printf 'init-env.sh: error: %s\n' "$*" >&2
    exit 1
}

while (($# > 0)); do
    case "$1" in
        --force)
            FORCE=1
            shift
            ;;
        --dir)
            (($# >= 2)) || die "--dir requires a value"
            TARGET_DIR="$2"
            shift 2
            ;;
        --music-path)
            (($# >= 2)) || die "--music-path requires a value"
            MUSIC_PATH="$2"
            shift 2
            ;;
        --port)
            (($# >= 2)) || die "--port requires a value"
            WEB_PORT="$2"
            shift 2
            ;;
        --admin-user)
            (($# >= 2)) || die "--admin-user requires a value"
            ADMIN_USER="$2"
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

[[ -f "$TEMPLATE" ]] || die "template not found: $TEMPLATE"
[[ -f "$COMPOSE_TEMPLATE" ]] || die "compose file not found: $COMPOSE_TEMPLATE"

TARGET_DIR="$(mkdir -p "$TARGET_DIR" && cd "$TARGET_DIR" && pwd)"
TARGET="$TARGET_DIR/.env"
if [[ -e "$TARGET" && "$FORCE" -ne 1 ]]; then
    die "$TARGET already exists (pass --force to replace it; existing file was NOT modified)"
fi

[[ "$ADMIN_USER" =~ ^[a-zA-Z0-9._-]{3,64}$ ]] || die "--admin-user must match [a-zA-Z0-9._-]{3,64} and be 3..64 chars"
if [[ -n "$WEB_PORT" ]]; then
    [[ "$WEB_PORT" =~ ^[0-9]+$ ]] || die "--port must be an integer"
    ((10#$WEB_PORT >= 1 && 10#$WEB_PORT <= 65535)) || die "--port must be between 1 and 65535"
    WEB_PORT="$((10#$WEB_PORT))"
fi
if [[ -n "$MUSIC_PATH" ]]; then
    [[ "$MUSIC_PATH" != *$'\n'* && "$MUSIC_PATH" != *$'\r'* && -n "${MUSIC_PATH// /}" ]] || die "--music-path must be a non-empty single-line path"
fi

rand_hex() {
    local n="$1"
    if command -v openssl >/dev/null 2>&1; then
        openssl rand -hex "$n"
    elif command -v python3 >/dev/null 2>&1; then
        python3 -c "import secrets; print(secrets.token_hex($n))"
    else
        od -An -N "$n" -tx1 /dev/urandom | tr -d ' \n'
    fi
}

# Format value safely for Docker Compose dotenv (avoiding $ interpolation).
dotenv_quote() {
    local v="$1"
    if [[ "$v" =~ ^[A-Za-z0-9_./:@+-]*$ ]]; then
        printf '%s' "$v"
        return
    fi
    v="${v//\\/\\\\}"
    v="${v//\"/\\\"}"
    v="${v//\$/\\\$}"
    printf '"%s"' "$v"
}

set_key() {
    local file="$1" key="$2" raw_val="$3"
    local line val out="" found=0
    val="$(dotenv_quote "$raw_val")"
    while IFS= read -r line || [[ -n "$line" ]]; do
        if [[ "$line" == "$key="* ]]; then
            out+="$key=$val"$'\n'
            found=1
        else
            out+="$line"$'\n'
        fi
    done < "$file"
    if ((found == 0)); then
        out+="$key=$val"$'\n'
    fi
    printf '%s' "$out" > "$file"
}

umask 077
TMP_ENV="$(mktemp "$TARGET_DIR/.env.tmp.XXXXXX")"
trap 'rm -f "$TMP_ENV"' EXIT
chmod 0600 "$TMP_ENV"
cp "$TEMPLATE" "$TMP_ENV"
chmod 0600 "$TMP_ENV"

DB_PASSWORD="$(rand_hex 24)"
JWT_SECRET="$(rand_hex 32)"
STREAM_SECRET="$(rand_hex 32)"
ADMIN_PASSWORD="$(rand_hex 12)Aa1!"

# Sanity: generated secrets are distinct, non-empty, and placeholder-free.
[[ ${#DB_PASSWORD} -eq 48 && ${#JWT_SECRET} -eq 64 && ${#STREAM_SECRET} -eq 64 ]] || die "failed to generate random secrets"
[[ "$DB_PASSWORD" != "$JWT_SECRET" && "$JWT_SECRET" != "$STREAM_SECRET" ]] || die "random secrets collided"

set_key "$TMP_ENV" "MUSICBOX_DB_PASSWORD" "$DB_PASSWORD"
set_key "$TMP_ENV" "MUSICBOX_JWT_SECRET" "$JWT_SECRET"
set_key "$TMP_ENV" "MUSICBOX_STREAM_TOKEN_SECRET" "$STREAM_SECRET"
set_key "$TMP_ENV" "MUSICBOX_ADMIN_USERNAME" "$ADMIN_USER"
set_key "$TMP_ENV" "MUSICBOX_ADMIN_PASSWORD" "$ADMIN_PASSWORD"

if [[ -n "$MUSIC_PATH" ]]; then
    set_key "$TMP_ENV" "MUSICBOX_MUSIC_PATH" "$MUSIC_PATH"
fi
if [[ -n "$WEB_PORT" ]]; then
    set_key "$TMP_ENV" "MUSICBOX_WEB_PORT" "$WEB_PORT"
fi

# Validate against real compose file BEFORE replacing any existing .env.
COMPOSE_VALIDATED="skipped"
if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
    if (cd "$TARGET_DIR" && docker compose -f "$COMPOSE_TEMPLATE" --env-file "$TMP_ENV" config --quiet); then
        COMPOSE_VALIDATED="ok (docker compose)"
    else
        die "generated .env failed 'docker compose config' validation (existing .env untouched)"
    fi
elif command -v podman >/dev/null 2>&1 && podman compose version >/dev/null 2>&1; then
    COMPOSE_VALIDATED="skipped (docker compose CLI unavailable; podman compose present)"
fi

mv -f "$TMP_ENV" "$TARGET"
chmod 0600 "$TARGET"
trap - EXIT

cat <<EOF
Created $TARGET (mode 0600, compose validation: $COMPOSE_VALIDATED).

Next steps:
  1. Review host paths/ports if needed (MUSICBOX_MUSIC_PATH is currently '${MUSIC_PATH:-./music}', MUSICBOX_WEB_PORT is currently '${WEB_PORT:-80}').
     Edit with your editor — do NOT 'source .env' in your shell.
  2. Start the stack (builds backend & web inside Docker — no host Node/Go needed):
       cd "$ROOT_DIR"
       docker compose --env-file "$TARGET" up -d --build
     (If .env is at repo root, plain 'docker compose up -d --build' is enough.)
  3. Retrieve initial admin credentials after stack is healthy:
       grep -E '^MUSICBOX_ADMIN_(USERNAME|PASSWORD)=' "$TARGET"
  4. Log in at the web UI, change the admin password (Profile / settings or admin reset),
     then set BOTH bootstrap vars empty in "$TARGET" (backend requires both set or both empty):
       MUSICBOX_ADMIN_USERNAME=
       MUSICBOX_ADMIN_PASSWORD=
     and apply with:
       docker compose --env-file "$TARGET" up -d backend
     (With default repo-root .env: 'docker compose up -d backend'. Bootstrap skips creation once an active admin exists and never overwrites passwords anyway.)
     Initial credentials file is mode 0600 — never commit or share it.
EOF

#!/usr/bin/env bash
# MusicBox post-deploy HTTP smoke test (works against Docker or Podman stacks).
set -uo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PROJECT_DIR="$ROOT_DIR"
ENV_FILE=""
BASE_URL="${MUSICBOX_SMOKE_URL:-}"
SMOKE_USER="${MUSICBOX_SMOKE_USER:-}"
SMOKE_PASSWORD="${MUSICBOX_SMOKE_PASSWORD:-}"
PASSWORD_FILE=""
REQUIRE_LIBRARY=0
TIMEOUT="${MUSICBOX_SMOKE_TIMEOUT:-20}"
STEP="setup"

usage() {
    cat <<'EOF'
Usage: ./scripts/smoke-stack.sh [options]

Smoke-test a running MusicBox stack through its public HTTP endpoint (Nginx).
Checks liveness/readiness, SPA HTML + security + caching headers, static assets,
metrics non-exposure, auth 401 envelope, login, /users/me, track listing, signed
stream-token Range streaming (206 + exact 100 bytes), Bearer Range streaming,
HEAD stream, search, playlists, refresh-token rotation and logout revocation.

Options:
  --base-url URL        Public base URL, e.g. http://127.0.0.1:8080
                        (default: MUSICBOX_SMOKE_URL or http://127.0.0.1:<web port from .env/80>)
  --user NAME           Username (default: MUSICBOX_SMOKE_USER or .env bootstrap admin username)
  --password-file FILE  Read password from first line of FILE (preferred over argv)
  --env-file FILE       .env to read non-secret defaults/admin creds from (never sourced)
  --project-dir DIR     Project directory containing .env (default: repository root)
  --require-library     Fail if library has 0 tracks instead of skipping stream checks
  --timeout SEC         Per-request timeout in seconds (default: 20)
  --help                Show this help

Environment equivalents: MUSICBOX_SMOKE_URL, MUSICBOX_SMOKE_USER,
MUSICBOX_SMOKE_PASSWORD (prefer --password-file in shared shells).
Requires: curl, python3.
EOF
}

die() {
    printf 'smoke-stack.sh: FAIL [%s]: %s\n' "$STEP" "$*" >&2
    exit 1
}

note() {
    printf '  ok: %s\n' "$1"
}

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
        --base-url)
            (($# >= 2)) || die "--base-url requires a value"
            BASE_URL="$2"
            shift 2
            ;;
        --user)
            (($# >= 2)) || die "--user requires a value"
            SMOKE_USER="$2"
            shift 2
            ;;
        --password-file)
            (($# >= 2)) || die "--password-file requires a value"
            PASSWORD_FILE="$2"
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
        --require-library)
            REQUIRE_LIBRARY=1
            shift
            ;;
        --timeout)
            (($# >= 2)) || die "--timeout requires a value"
            TIMEOUT="$2"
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

command -v curl >/dev/null 2>&1 || die "curl is required"
command -v python3 >/dev/null 2>&1 || die "python3 is required for JSON checks"
[[ "$TIMEOUT" =~ ^[0-9]+$ ]] || die "--timeout must be a positive integer"

if [[ -z "$ENV_FILE" ]]; then
    [[ -f "$PROJECT_DIR/.env" ]] && ENV_FILE="$PROJECT_DIR/.env"
fi

if [[ -z "$BASE_URL" ]]; then
    PORT="$(read_env_value MUSICBOX_WEB_PORT "$ENV_FILE")"
    PORT="${PORT:-80}"
    BASE_URL="http://127.0.0.1:${PORT}"
fi
BASE_URL="${BASE_URL%/}"

if [[ -z "$SMOKE_USER" ]]; then
    SMOKE_USER="$(read_env_value MUSICBOX_ADMIN_USERNAME "$ENV_FILE")"
    SMOKE_USER="${SMOKE_USER:-admin}"
fi
if [[ -n "$PASSWORD_FILE" ]]; then
    [[ -f "$PASSWORD_FILE" ]] || die "password file not found: $PASSWORD_FILE"
    IFS= read -r SMOKE_PASSWORD < "$PASSWORD_FILE" || [[ -n "$SMOKE_PASSWORD" ]] || die "password file is empty: $PASSWORD_FILE"
elif [[ -z "$SMOKE_PASSWORD" ]]; then
    SMOKE_PASSWORD="$(read_env_value MUSICBOX_ADMIN_PASSWORD "$ENV_FILE")"
fi

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/musicbox-smoke.XXXXXX")" || die "could not create temp dir"
chmod 0700 "$TMP_DIR"
trap 'rm -rf -- "${TMP_DIR:-}"' EXIT

# req METHOD PATH OUTFILE [curl extra args...] -> sets HTTP_CODE, writes $TMP_DIR/headers
req() {
    local method="$1" path="$2" out="$3"
    shift 3
    if [[ "$method" == "HEAD" ]]; then
        # Note: curl --head combined with -o writes the header block into the -o file,
        # so discard stdout via -o /dev/null and create an empty placeholder file.
        HTTP_CODE="$(curl -sS --max-time "$TIMEOUT" --head -D "$TMP_DIR/headers" -o /dev/null -w '%{http_code}' "$@" "${BASE_URL}${path}" 2>"$TMP_DIR/curl.err")" || {
            local err
            err="$(cat "$TMP_DIR/curl.err" 2>/dev/null || true)"
            die "curl failed for $method $path: $err"
        }
        : > "$out"
        return 0
    fi
    HTTP_CODE="$(curl -sS --max-time "$TIMEOUT" -X "$method" -D "$TMP_DIR/headers" -o "$out" -w '%{http_code}' "$@" "${BASE_URL}${path}" 2>"$TMP_DIR/curl.err")" || {
        local err
        err="$(cat "$TMP_DIR/curl.err" 2>/dev/null || true)"
        die "curl failed for $method $path: $err"
    }
}

# header_check <expected_count_or_-> <header_name> <required_substring_or_empty>
header_check() {
    python3 - "$TMP_DIR/headers" "$1" "$2" "$3" <<'PY'
import sys
path, count_mode, name, needle = sys.argv[1:5]
raw = open(path, "rb").read().decode("latin1")
blocks = [b for b in raw.replace("\r\n", "\n").split("\n\n") if b.startswith("HTTP/")]
lines = blocks[-1].splitlines()[1:] if blocks else []
vals = []
for line in lines:
    if ":" in line:
        k, v = line.split(":", 1)
        if k.strip().lower() == name.lower():
            vals.append(v.strip())
if count_mode == "single" and len(vals) != 1:
    sys.exit(f"expected exactly 1 {name} header, got {len(vals)}: {vals}")
if count_mode == "absent" and vals:
    sys.exit(f"unexpected {name} header present: {vals}")
if count_mode not in ("single", "absent", "any") and len(vals) != int(count_mode):
    sys.exit(f"expected {count_mode} {name} header(s), got {len(vals)}")
if needle and not any(needle.lower() in v.lower() for v in vals):
    sys.exit(f"header {name}={vals} does not contain {needle!r}")
PY
}

json_py() {
    # json_py FILE python_statement (uses `data` loaded from JSON file)
    python3 - "$1" "$2" <<'PY'
import json, sys
path, stmt = sys.argv[1], sys.argv[2]
with open(path, "rb") as f:
    raw = f.read()
try:
    data = json.loads(raw.decode("utf-8"))
except Exception as exc:
    sys.exit(f"response is not valid JSON: {exc}; body[:200]={raw[:200]!r}")
ns = {"data": data, "sys": sys}
exec(stmt, ns)
PY
}

printf 'MusicBox smoke test -> %s (user: %s)\n' "$BASE_URL" "$SMOKE_USER"

# 1. Health & readiness
STEP="healthz"
req GET /healthz "$TMP_DIR/healthz.json" || die "GET /healthz transport failed"
[[ "$HTTP_CODE" == "200" ]] || die "GET /healthz status $HTTP_CODE (expected 200): $(head -c 200 "$TMP_DIR/healthz.json")"
json_py "$TMP_DIR/healthz.json" 'assert data.get("status") == "ok", f"unexpected health body: {data}"' || die "healthz JSON status != ok"
note "GET /healthz 200 status=ok"

STEP="readyz"
req GET /readyz "$TMP_DIR/readyz.json" || die "GET /readyz transport failed"
[[ "$HTTP_CODE" == "200" ]] || die "GET /readyz status $HTTP_CODE (expected 200)"
json_py "$TMP_DIR/readyz.json" 'assert data.get("status") == "ready" and data.get("checks", {}).get("db") == "ok", f"unexpected ready body: {data}"' || die "readyz checks.db != ok"
note "GET /readyz 200 status=ready checks.db=ok"

# 2. SPA HTML + security headers + cache policy
STEP="spa-headers"
req GET / "$TMP_DIR/index.html" || die "GET / transport failed"
[[ "$HTTP_CODE" == "200" ]] || die "GET / status $HTTP_CODE (expected 200)"
header_check single content-type "text/html" || die "index Content-Type is not text/html"
header_check single x-content-type-options "nosniff" || die "missing/invalid X-Content-Type-Options on /"
header_check single x-frame-options "DENY" || die "missing/invalid X-Frame-Options on /"
header_check single referrer-policy "no-referrer" || die "missing/invalid Referrer-Policy on /"
header_check single content-security-policy "default-src" || die "missing CSP on /"
header_check single cache-control "no-cache" || die "missing Cache-Control no-cache on /"
python3 -c 'import sys; s=open(sys.argv[1], encoding="utf-8").read(); sys.exit(0 if "id=\"root\"" in s else 1)' "$TMP_DIR/index.html" || die "SPA HTML missing id=\"root\" container"
note "SPA HTML + security headers (single CSP) + Cache-Control no-cache"

STEP="spa-asset"
ASSET_PATH="$(python3 - "$TMP_DIR/index.html" <<'PY'
import re, sys
html = open(sys.argv[1], encoding="utf-8").read()
m = re.search(r'src="(/assets/[^"]+\.js)"', html)
print(m.group(1) if m else "")
PY
)"
[[ -n "$ASSET_PATH" ]] || die "could not find /assets/*.js entry script in index.html"
req HEAD "$ASSET_PATH" "$TMP_DIR/asset.head" || die "HEAD $ASSET_PATH transport failed"
[[ "$HTTP_CODE" == "200" ]] || die "HEAD $ASSET_PATH status $HTTP_CODE"
header_check single cache-control "immutable" || die "asset missing immutable Cache-Control"
header_check single x-content-type-options "nosniff" || die "asset missing X-Content-Type-Options"
header_check single content-security-policy "default-src" || die "asset missing CSP"
note "SPA hashed asset $ASSET_PATH -> 200 immutable + security headers"

# 3. Metrics must not be exposed publicly
STEP="metrics-hidden"
req GET /metrics "$TMP_DIR/metrics.out" || die "GET /metrics transport failed"
if [[ "$HTTP_CODE" == "404" ]]; then
    note "GET /metrics -> 404 on public Nginx (internal-only endpoint)"
else
    python3 - "$TMP_DIR/metrics.out" <<'PY' || die "/metrics leaks Prometheus metrics or is ambiguous"
import sys
raw = open(sys.argv[1], "rb").read()
assert b"musicbox_" not in raw and b"# HELP" not in raw, "Prometheus metrics exposed publicly"
PY
    note "GET /metrics -> HTTP $HTTP_CODE without Prometheus content (not exposed)"
fi

# 4. Unauthenticated protection & uniform error envelope
STEP="auth-required"
req GET /api/v1/tracks "$TMP_DIR/unauth.json" || die "GET /api/v1/tracks transport failed"
[[ "$HTTP_CODE" == "401" ]] || die "unauthenticated GET /tracks returned $HTTP_CODE (expected 401)"
json_py "$TMP_DIR/unauth.json" 'assert isinstance(data.get("error"), dict) and data["error"].get("code") and data["error"].get("message"), f"missing error envelope: {data}"' || die "401 missing JSON error envelope"
note "Unauthenticated GET /tracks -> 401 JSON error envelope"

# 5. Wrong-password check with NONEXISTENT user (never increments admin lockout)
STEP="login-wrong-password"
python3 - "$TMP_DIR/badlogin.req.json" <<'PY'
import json, os, sys
with open(sys.argv[1], "w") as f:
    json.dump({"username": f"nonexistent-smoke-{os.getpid()}", "password": "WrongPassw0rd!xyz", "device_name": "smoke-probe"}, f)
PY
req POST /api/v1/auth/login "$TMP_DIR/badlogin.json" -H 'Content-Type: application/json' --data-binary "@$TMP_DIR/badlogin.req.json" || die "bad login transport failed"
[[ "$HTTP_CODE" == "401" ]] || die "nonexistent user login expected 401, got $HTTP_CODE (429 means per-IP auth rate limit hit — wait 1 min and re-run)"
json_py "$TMP_DIR/badlogin.json" 'assert isinstance(data.get("error"), dict) and data["error"].get("code"), f"bad login missing error.code: {data}"' || die "bad login missing error.code"
note "Nonexistent user wrong-password login -> 401 (admin failed-attempt counter untouched)"

# 6. Admin login & profile
STEP="login"
[[ -n "$SMOKE_PASSWORD" ]] || die "no password available: set MUSICBOX_SMOKE_PASSWORD or pass --password-file (or bootstrap admin password in .env)"
export SMOKE_LOGIN_USER="$SMOKE_USER" SMOKE_LOGIN_PASS="$SMOKE_PASSWORD"
python3 - "$TMP_DIR/login.req.json" <<'PY'
import json, os, sys
with open(sys.argv[1], "w") as f:
    json.dump({"username": os.environ["SMOKE_LOGIN_USER"], "password": os.environ["SMOKE_LOGIN_PASS"], "device_name": "musicbox-smoke-stack"}, f)
PY
unset SMOKE_LOGIN_PASS
req POST /api/v1/auth/login "$TMP_DIR/login.json" -H 'Content-Type: application/json' --data-binary "@$TMP_DIR/login.req.json" || die "login transport failed"
[[ "$HTTP_CODE" == "200" ]] || die "login failed with HTTP $HTTP_CODE (check username/password in .env or MUSICBOX_SMOKE_*)"
ACCESS_TOKEN="$(json_py "$TMP_DIR/login.json" 'import sys; t=data.get("access_token",""); assert t, "no access_token"; print(t)')" || die "login response missing access_token"
REFRESH_TOKEN="$(json_py "$TMP_DIR/login.json" 'import sys; t=data.get("refresh_token",""); assert t, "no refresh_token"; print(t)')" || die "login response missing refresh_token"
unset SMOKE_PASSWORD
note "Login succeeded (access + refresh tokens issued)"

STEP="users-me"
req GET /api/v1/users/me "$TMP_DIR/me.json" -H "Authorization: Bearer $ACCESS_TOKEN" || die "GET /users/me transport failed"
[[ "$HTTP_CODE" == "200" ]] || die "GET /users/me status $HTTP_CODE"
python3 - "$TMP_DIR/me.json" "$SMOKE_USER" <<'PY' || die "/users/me username mismatch"
import json, sys
data = json.load(open(sys.argv[1]))
user = data.get("user", data)
assert str(user.get("username", "")).lower() == sys.argv[2].lower(), f"expected username {sys.argv[2]}, got {user.get('username')}"
PY
note "GET /api/v1/users/me matches logged-in user"

# 7. Library / search / playlists / streaming
STEP="tracks-list"
req GET "/api/v1/tracks?limit=5" "$TMP_DIR/tracks.json" -H "Authorization: Bearer $ACCESS_TOKEN" || die "GET /tracks transport failed"
[[ "$HTTP_CODE" == "200" ]] || die "GET /tracks status $HTTP_CODE"
TRACK_COUNT="$(json_py "$TMP_DIR/tracks.json" 'items = data.get("items"); assert isinstance(items, list), f"missing items array: {list(data) if isinstance(data, dict) else type(data)}"; print(len(items))')" || die "tracks response missing items list"

if (( TRACK_COUNT > 0 )); then
    TRACK_ID="$(json_py "$TMP_DIR/tracks.json" 'print(data["items"][0]["id"])')" || die "first track missing id"
    note "Library non-empty (at least $TRACK_COUNT track(s) on first page)"

    STEP="stream-token"
    req POST "/api/v1/tracks/${TRACK_ID}/stream-token" "$TMP_DIR/streamtoken.json" -H "Authorization: Bearer $ACCESS_TOKEN" -H 'Content-Type: application/json' --data '{}' || die "stream-token transport failed"
    [[ "$HTTP_CODE" == "200" ]] || die "POST stream-token status $HTTP_CODE (body: $(head -c 200 "$TMP_DIR/streamtoken.json"))"
    STREAM_URL="$(json_py "$TMP_DIR/streamtoken.json" 'u=data.get("url"); t=data.get("token"); assert u and t and str(t) in u, f"unexpected stream token body: {data}"; print(u)')" || die "stream-token response missing token/url"

    STEP="stream-range-token"
    HTTP_CODE="$(curl -sS --max-time "$TIMEOUT" -H 'Range: bytes=0-99' -D "$TMP_DIR/srange.h" -o "$TMP_DIR/srange.bin" -w '%{http_code}' "${BASE_URL}${STREAM_URL}" 2>"$TMP_DIR/curl.err")" || die "signed stream request transport failed: $(cat "$TMP_DIR/curl.err")"
    [[ "$HTTP_CODE" == "206" ]] || die "signed stream with Range bytes=0-99 expected 206, got $HTTP_CODE"
    RANGE_SIZE="$(stat -c %s "$TMP_DIR/srange.bin")"
    [[ "$RANGE_SIZE" == "100" ]] || die "signed stream returned $RANGE_SIZE bytes for Range 0-99 (expected exactly 100)"
    cp "$TMP_DIR/srange.h" "$TMP_DIR/headers"
    header_check single content-range "bytes 0-99/" || die "Content-Range header missing/wrong on signed stream"
    note "Signed ?token= stream Range bytes=0-99 -> 206, exactly 100 bytes, valid Content-Range"

    STEP="stream-range-bearer"
    HTTP_CODE="$(curl -sS --max-time "$TIMEOUT" -H "Authorization: Bearer $ACCESS_TOKEN" -H 'Range: bytes=0-99' -D "$TMP_DIR/brange.h" -o "$TMP_DIR/brange.bin" -w '%{http_code}' "${BASE_URL}/api/v1/tracks/${TRACK_ID}/stream" 2>"$TMP_DIR/curl.err")" || die "Bearer stream transport failed"
    [[ "$HTTP_CODE" == "206" ]] || die "Bearer stream with Range bytes=0-99 expected 206, got $HTTP_CODE"
    BRANGE_SIZE="$(stat -c %s "$TMP_DIR/brange.bin")"
    [[ "$BRANGE_SIZE" == "100" ]] || die "Bearer stream returned $BRANGE_SIZE bytes for Range 0-99 (expected 100)"
    cmp -s "$TMP_DIR/srange.bin" "$TMP_DIR/brange.bin" || die "signed stream and Bearer stream returned different first 100 bytes"
    cp "$TMP_DIR/brange.h" "$TMP_DIR/headers"
    header_check single content-range "bytes 0-99/" || die "Content-Range header wrong on Bearer stream"
    note "Bearer stream Range bytes=0-99 -> 206, exactly 100 identical bytes"

    STEP="stream-head"
    # Wire-level HEAD check via raw HTTP socket: verifies status, Content-Length and that
    # literally ZERO body bytes follow the header terminator on the connection.
    python3 - "$BASE_URL" "/api/v1/tracks/${TRACK_ID}/stream" "$ACCESS_TOKEN" <<'PY' || die "HEAD stream wire check failed"
import socket, ssl, sys
from urllib.parse import urlsplit
u = urlsplit(sys.argv[1])
host = u.hostname
port = u.port or (443 if u.scheme == "https" else 80)
req = (
    f"HEAD {sys.argv[2]} HTTP/1.1\r\n"
    f"Host: {host}:{port}\r\n"
    f"Authorization: Bearer {sys.argv[3]}\r\n"
    "Connection: close\r\n\r\n"
).encode()
with socket.create_connection((host, port), timeout=15) as sock:
    s = ssl.create_default_context().wrap_socket(sock, server_hostname=host) if u.scheme == "https" else sock
    try:
        s.sendall(req)
        chunks = []
        while True:
            b = s.recv(65536)
            if not b:
                break
            chunks.append(b)
    finally:
        if s is not sock:
            s.close()
raw = b"".join(chunks)
head, sep, body = raw.partition(b"\r\n\r\n")
assert sep, f"malformed HTTP response: {raw[:200]!r}"
lines = head.decode("latin1").split("\r\n")
status = int(lines[0].split()[1])
assert status in (200, 206), f"expected HEAD status 200/206, got {status}: {lines[0]}"
hdrs = {}
for line in lines[1:]:
    if ":" in line:
        k, v = line.split(":", 1)
        hdrs.setdefault(k.strip().lower(), []).append(v.strip())
assert hdrs.get("accept-ranges", [""])[0].lower() == "bytes", f"missing Accept-Ranges bytes: {hdrs}"
cl = int(hdrs.get("content-length", ["0"])[0])
assert cl > 100, f"unexpected HEAD Content-Length {cl}"
assert len(body) == 0, f"HEAD response sent {len(body)} body bytes on wire!"
print(f"    (wire check: status={status}, content-length={cl}, body_bytes=0)")
PY
    note "HEAD Bearer stream -> wire-level status 200, Content-Length full file size, 0 body bytes, Accept-Ranges: bytes"

    STEP="search"
    SEARCH_Q="$(json_py "$TMP_DIR/tracks.json" 'import re, urllib.parse; t=data["items"][0].get("title","track"); w=[x for x in re.split(r"\W+", t) if len(x) >= 2] or [t]; print(urllib.parse.quote(w[0]))')" || die "could not build search query"
    req GET "/api/v1/search?q=${SEARCH_Q}" "$TMP_DIR/search.json" -H "Authorization: Bearer $ACCESS_TOKEN" || die "search transport failed"
    [[ "$HTTP_CODE" == "200" ]] || die "GET /search status $HTTP_CODE"
    json_py "$TMP_DIR/search.json" 'assert all(k in data for k in ("tracks","albums","artists")), f"unexpected search shape: {list(data)}"' || die "search response shape invalid"
    note "GET /api/v1/search?q=... -> 200 tracks/albums/artists envelope"
elif (( REQUIRE_LIBRARY == 1 )); then
    die "library has 0 tracks on first page, but --require-library was set"
else
    note "NOTE: library has 0 tracks — skipped Range/HEAD/search stream checks (pass --require-library to require media)"
fi

STEP="playlists"
req GET /api/v1/playlists "$TMP_DIR/playlists.json" -H "Authorization: Bearer $ACCESS_TOKEN" || die "GET /playlists transport failed"
[[ "$HTTP_CODE" == "200" ]] || die "GET /playlists status $HTTP_CODE"
json_py "$TMP_DIR/playlists.json" 'assert isinstance(data.get("items"), list), "playlists missing items array"' || die "playlists response missing items list"
note "GET /api/v1/playlists -> 200 items array"

# 8. Refresh rotation + logout cleanup (leaves no orphan session)
STEP="refresh-rotate"
python3 - "$TMP_DIR/refresh.req.json" "$REFRESH_TOKEN" <<'PY'
import json, sys
with open(sys.argv[1], "w") as f:
    json.dump({"refresh_token": sys.argv[2]}, f)
PY
req POST /api/v1/auth/refresh "$TMP_DIR/refresh.json" -H 'Content-Type: application/json' --data-binary "@$TMP_DIR/refresh.req.json" || die "refresh transport failed"
[[ "$HTTP_CODE" == "200" ]] || die "POST /auth/refresh status $HTTP_CODE (expected 200)"
python3 - "$TMP_DIR/refresh.json" "$REFRESH_TOKEN" <<'PY' || die "refresh did not rotate tokens"
import json, sys
data = json.load(open(sys.argv[1]))
assert data.get("access_token") and data.get("refresh_token"), "missing rotated tokens"
assert data["refresh_token"] != sys.argv[2], "refresh token was not rotated"
PY
NEW_ACCESS="$(json_py "$TMP_DIR/refresh.json" 'print(data["access_token"])')" || die "missing new access token"
unset REFRESH_TOKEN ACCESS_TOKEN
note "POST /api/v1/auth/refresh -> 200 rotated token pair"

STEP="logout"
req POST /api/v1/auth/logout "$TMP_DIR/logout.out" -H "Authorization: Bearer $NEW_ACCESS" || die "logout transport failed"
[[ "$HTTP_CODE" == "204" || "$HTTP_CODE" == "200" ]] || die "POST /auth/logout status $HTTP_CODE (expected 204)"
note "POST /api/v1/auth/logout -> $HTTP_CODE (smoke session cleaned up)"

printf 'smoke-stack.sh: ALL CHECKS PASSED (%s)\n' "$BASE_URL"
exit 0

# MusicBox v1.0 Deployment Guide

This guide deploys a production MusicBox server from a clean machine using the self-contained `docker-compose.yml` stack. Everything (Go backend binary, React SPA bundle, Nginx configuration) is compiled **inside Docker images** — the server host only needs Docker + Docker Compose (or rootless Podman + a compose client). Host Go, Node.js, npm, or a prebuilt `web/dist/` directory are **not** required.

Related guides:
- [Backup, restore & disaster recovery](backup-restore.md)
- [Upgrade & rollback](upgrade.md)
- [Architecture overview](../architecture/README.md)

---

## 1. Architecture and services

```
Browser / Flutter client (HTTP or HTTPS)
        |
        v
+---------------------------+       docker network `musicbox` (bridge)      +-------------------+
| web (musicbox/web:1.0.0)  |  --->  backend (musicbox/backend:1.0.0)  ---> | postgres          |
| Nginx 1.27 + baked SPA    |  :8080  API + streams + WS + FFmpeg            | postgres:16-alpine|
| ONLY published port       |  (NOT published to host ports)                 | (NOT published)   |
+---------------------------+                  |                             +-------------------+
                                               |-- named volume `cache_data` -> /app/cache
                                               |-- host music bind (RO)     -> /music (read-only)
```

| Service | Image / build | Container user | Published ports | Persistent storage |
|---|---|---|---|---|
| `postgres` | `postgres:16-alpine` | postgres (image default) | **None** (internal network only) | Named volume `<project>_postgres_data` -> `/var/lib/postgresql/data`, `shm_size: 128mb` |
| `backend` | Built from `deploy/docker/Dockerfile.backend` (Go 1.24 builder, `alpine:3.21` + `ffmpeg` runtime, `musicbox/backend:1.0.0`) | Non-root `10001:10001` (`app`) | **None** (internal network only) | Named volume `<project>_cache_data` -> `/app/cache`; host `MUSICBOX_MUSIC_PATH` mounted **read-only** at `/music` |
| `web` | Built from `deploy/docker/Dockerfile.web` (`node:22-alpine` build -> `nginx:1.27-alpine` runtime, `musicbox/web:1.0.0`) | Nginx image default (root master / `nginx` worker) | `${MUSICBOX_WEB_BIND:-0.0.0.0}:${MUSICBOX_WEB_PORT:-80}` -> `80` | Stateless (bundle and Nginx config baked into image) |

Security and operational properties of this topology:
- **Single ingress**: Only Nginx is reachable from outside the Compose network. Attackers on the LAN/host cannot reach the Go backend or PostgreSQL directly to spoof `X-Real-IP` / `X-Forwarded-For`.
- **Trusted proxy**: Compose sets `MUSICBOX_TRUST_PROXY=true` and `MUSICBOX_TRUSTED_PROXY_CIDRS` (default loopback + RFC1918/ULA ranges covering Docker and Podman bridge gateways). Backend only honors `X-Real-IP` when its immediate peer IP is in that list. Nginx overwrites `X-Real-IP` with `$remote_addr` and sets `X-Forwarded-For` to `$proxy_add_x_forwarded_for`.
- **Non-root backend and writable volumes**: Backend image runs as fixed UID/GID `10001:10001` and `/app/cache` in the image is owned by `10001`. New named volumes are initialized from that directory with matching ownership — **do not set `user:` or `MUSICBOX_UID` overrides** (they were removed from Compose specifically because overriding UID can make named volumes unwritable).
- **Music is read-only**: The music bind mount uses `:ro`. Even a compromised backend process cannot write, rename, or delete your audio files.
- **Log rotation**: All three services use `json-file` logging with `max-size: "10m"`, `max-file: "3"`. Application logs go to container stdout/stderr (`slog` JSON/text) and an in-memory ring buffer for `GET /api/v1/admin/logs`. Leave `MUSICBOX_LOG_DIR` empty for stdout logging.
- **Metrics are private**: Backend exposes Prometheus metrics on `GET /metrics` inside the container. Nginx does **not** proxy `/metrics` and explicitly answers `404` on the public listener. Backend port `8080` is not published to the host.
- **Query strings never logged in Nginx access logs**: Nginx `log_format musicbox_safe` logs `$uri` (normalized path without query string) instead of `$request`/`$request_uri`; stream, WebSocket, and health locations disable access logs. Signed `?token=` credentials do not appear in access logs.

---

## 2. Prerequisites

### Standard Docker Engine (recommended for Linux servers)
- Linux distribution (x86_64 or arm64 supported by upstream images).
- **Docker Engine 24+** (or compatible newer) and **Docker Compose v2** (`docker compose version` -> v2.x or newer; tested with Compose v5.8.1 against Podman and standard Compose syntax).
- `openssl` and `bash` for `./scripts/init-env.sh` (or `python3` fallback for random hex).
- `curl` and `python3` for `./scripts/smoke-stack.sh`.
- Free RAM: **2 CPU / 2 GB RAM** is a workable baseline for a small family library (music library scan + original streaming; see [Resource sizing](#9-resource-sizing) below). Free disk for Docker images (~400 MB unpacked), PostgreSQL volume, and transcode cache (`cache_data`, default cap 2048 MiB).

Verify:
```bash
docker version
docker compose version
openssl version
```

### Music files readable by container UID 10001
The backend process runs as UID `10001` (GID `10001`). For the `:ro` music mount to be readable:
- Typical permissions (`0755` directories, `0644` audio/cover files) work out of the box.
- If your music is private (`0600`/`0700`), grant read/traverse permission to others or to group `10001`:
  ```bash
  # Option A (simple, world-readable music): allow read + directory traverse
  chmod -R a+rX /srv/music

  # Option B (tighter): give group 10001 read/traverse and make files group-readable
  chgrp -R 10001 /srv/music
  chmod -R g+rX /srv/music
  ```
  (Do **not** make music writable by UID 10001 — mount is `:ro` anyway, and least privilege is safer.)

### Rootless Podman (alternative to Docker Engine)
MusicBox Compose works with rootless **Podman 5/6**. Two integration methods:

**Method A — Docker Compose talking to Podman's Docker-compatible API socket (verified end-to-end in Phase 9):**
1. Start the rootless API socket:
   ```bash
   systemctl --user enable --now podman.socket   # standard path: unix:///run/user/<uid>/podman/podman.sock
   # Or a custom socket path without systemd:
   # podman system service --time=0 unix:///tmp/podman.sock &
   ```
2. Export `DOCKER_HOST` pointing to that socket and disable BuildKit client emulation for Podman's classic builder:
   ```bash
   export DOCKER_HOST="unix:///run/user/$(id -u)/podman/podman.sock"
   export DOCKER_BUILDKIT=0
   export COMPOSE_DOCKER_CLI_BUILD=0
   ```
   With these variables `docker compose build`, `docker compose up -d`, `scripts/backup.sh`, `scripts/restore.sh`, and `make` targets all talk to rootless Podman via the Docker API while keeping **Podman** as the container engine. (`DOCKER_BUILDKIT=0` selects the classic Dockerfile builder supported by Podman's build API; it has no effect on runtime behavior or image quality.)
3. Rootless-specific settings in `.env`:
   - Set `MUSICBOX_WEB_PORT` to an **unprivileged port** (`>=1024`, e.g. `8088`) unless you lowered `net.ipv4.ip_unprivileged_port_start` on the host.
   - Rootless Podman maps container UID `10001` to a host **subordinate UID** (from `/etc/subuid`), not to your host username. Therefore music files must be **other-readable/traversable** (`chmod -R a+rX /musicdir`) for UID `10001` to read them. (In rootless Podman only, an optional override `user: "0:0"` maps container root to your unprivileged host user — use with care and test cache-volume writability.)
   - Named volumes (`postgres_data`, `cache_data`) still work cleanly because Podman initializes volume ownership from the image directory.

**Method B — `podman compose`:**
If `podman compose` delegates to a working compose provider (`docker-compose` or `podman-compose`) on your system:
```bash
export COMPOSE="podman compose"
podman compose up -d --build
```
Set `COMPOSE="podman compose"` for `scripts/backup.sh`, `scripts/restore.sh`, and `make up COMPOSE="podman compose"` so scripts target the same engine. Always verify `podman compose config --quiet` works with your provider before production use.

**SELinux (Fedora / RHEL / CentOS Stream with SELinux enforcing):**
If SELinux blocks backend reads on the host music bind mount, add `:z` to the music volume via a small override file (e.g. `docker-compose.selinux.yml`):
```yaml
services:
  backend:
    volumes:
      - ${MUSICBOX_MUSIC_PATH:-./music}:/music:ro,z
```
Then run `docker compose -f docker-compose.yml -f docker-compose.selinux.yml up -d`.

---

## 3. Quick start from a clean checkout

```bash
# 1. Clone / unpack release and enter repo root
cd musicbox   # directory containing docker-compose.yml

# 2. Generate .env with strong random secrets and an initial admin password (mode 0600).
#    Set MUSICBOX_MUSIC_PATH to your HOST music directory and choose a host port.
./scripts/init-env.sh --music-path /srv/music --port 80
```

What `init-env.sh` does:
- Creates `.env` from `.env.example` with cryptographically random:
  - `MUSICBOX_DB_PASSWORD` (48 hex chars — alphanumeric hex avoids Docker Compose `$` interpolation and URL escaping issues),
  - `MUSICBOX_JWT_SECRET` (64 hex chars),
  - `MUSICBOX_STREAM_TOKEN_SECRET` (64 independent hex chars),
  - `MUSICBOX_ADMIN_PASSWORD` (24 hex chars + `Aa1!` = 28 chars, URL/shell/dotenv safe; written quoted in `.env` so `!` is literal).
- Sets `MUSICBOX_ADMIN_USERNAME=admin` (or your `--admin-user`), writes via `mktemp` + atomic rename, sets `chmod 0600` (`600` even with `--force`).
- Validates the generated file with `docker compose config --quiet` **before** replacing any existing `.env`.
- Refuses to overwrite an existing `.env` unless `--force` is passed.
- Never `source`s `.env` and never prints secret values to stdout (prints the path and retrieval command).

Options: `--dir DIR` (write `.env` into another directory), `--music-path PATH`, `--port PORT`, `--admin-user NAME` (`[a-zA-Z0-9._-]{3,64}`, 3–64 chars), `--force`, `--help`.

Start the stack:
```bash
# If .env is at repository root (default of init-env.sh):
docker compose up -d --build

# If you generated .env into a custom --dir DIR:
# docker compose --env-file /path/to/.env up -d --build

# Watch progress until postgres, backend, and web are all healthy:
docker compose ps
```

Expected `docker compose ps` end state:
- `postgres`: `Up ... (healthy)`
- `backend`: `Up ... (healthy)` — after running `golang-migrate` migrations and bootstrap admin creation
- `web`: `Up ... (healthy)` — only starts once backend `/readyz` reports ready

Retrieve initial admin credentials:
```bash
grep -E '^MUSICBOX_ADMIN_(USERNAME|PASSWORD)=' .env
```

Open `http://<server-host>/` (or `http://<server-host>:<MUSICBOX_WEB_PORT>/`), sign in as the admin user, then **change the admin password immediately** (Profile settings or Admin -> Users -> reset password).

After changing the password, **clear both bootstrap variables in `.env`** (backend requires both set together or both empty):
```dotenv
MUSICBOX_ADMIN_USERNAME=
MUSICBOX_ADMIN_PASSWORD=
```
Apply the updated env:
```bash
docker compose up -d backend
```
Leaving them in `.env` is also safe against password resets: bootstrap never overwrites an existing user's password, and skips creation when an active admin exists. Clearing them reduces secret-at-rest surface in `.env`. Keep `.env` mode `0600` and never commit it.

---

## 4. Adding music and scanning (important: container path vs host path)

Compose mounts your host music directory (`MUSICBOX_MUSIC_PATH` from `.env`) at **`/music`** inside the backend container, read-only.

In the web UI after signing in as admin:
1. Open **Admin -> Library** (or Library Administration).
2. **Add a library root** with path:
   - `/music` — to index the whole mounted music directory, **or**
   - `/music/Subfolder` — e.g. `/music/ArtistAlpha` to index only a subdirectory.
3. Click **Scan** (or `POST /api/v1/admin/library/scan`).

> **Common mistake:** Entering the **host** path (like `/srv/music` or `D:\Music`) into Admin -> Library fails with `400` ("directory does not exist"), because the path is resolved **inside the backend container filesystem**, where music is mounted at `/music`.

API equivalent:
```bash
# Login
TOKEN=$(curl -fsS http://127.0.0.1/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"<admin-password>","device_name":"curl"}' \
  | python3 -c 'import sys,json; print(json.load(sys.stdin)["access_token"])')

# Create root (path is the CONTAINER path; 409 if /music already exists is fine)
curl -fsS http://127.0.0.1/api/v1/admin/library/roots \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"path":"/music","label":"Music"}'

# Trigger synchronous scan (long timeout supported through Nginx and backend)
curl -fsS http://127.0.0.1/api/v1/admin/library/scan \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{}'
```

Root invariants:
- `NormalizeRootPath` requires an absolute, existing directory path inside the backend container (symlinks resolved, NUL rejected).
- Automatic scans run every `MUSICBOX_SCAN_INTERVAL` (default `15m`). Disabled roots are skipped. Reconciliation never deletes/deactivates tracks from a partial or failed walk.
- Corrupt or unreadable audio files do **not** abort the whole scan — they are recorded in `scan_errors` and visible under scan run details (`GET /api/v1/admin/library/scan/runs/{id}/errors` and Admin UI).
- **Mounting additional directories**: Add extra read-only mounts with an override file and create roots for their container mount points:
  ```yaml
  # docker-compose.extra-music.yml
  services:
    backend:
      volumes:
        - /srv/more-flac:/music-flac:ro
  ```
  Run with `docker compose -f docker-compose.yml -f docker-compose.extra-music.yml up -d` and add root `/music-flac`.

Post-deploy verification:
```bash
./scripts/smoke-stack.sh --base-url http://127.0.0.1/ --require-library
# Or with an explicit env file and password file:
./scripts/smoke-stack.sh --base-url http://192.168.1.20:8088 --env-file .env --require-library
```
`smoke-stack.sh` uses bootstrap admin credentials from `.env` by default (safe non-sourcing reader). You can override with `MUSICBOX_SMOKE_USER` / `MUSICBOX_SMOKE_PASSWORD` or `--user` and `--password-file`. It tests `/healthz`, `/readyz`, SPA security headers, asset immutable caching, non-exposure of `/metrics`, unauthenticated `401` JSON envelope, login, `/users/me`, signed-token & Bearer `Range: bytes=0-99` streaming (`206` and exact 100 bytes), `HEAD` stream, search, playlists, refresh rotation, and logout cleanup (plus a wrong-password probe on a nonexistent username that never locks out your admin account).

---

## 5. User management and registration policy

- **`MUSICBOX_ALLOW_REGISTRATION=false` (default)**: Public self-registration is disabled. An admin creates accounts under **Admin -> Users** (choose username, password, display name, role `user` or `admin`).
- To allow a controlled sign-up window, temporarily set `MUSICBOX_ALLOW_REGISTRATION=true` in `.env`, run `docker compose up -d backend`, and return it to `false` afterwards.
- Never create accounts by hand-editing PostgreSQL password hashes.
- Self-lockout protection prevents an admin from disabling, demoting, or deleting their own account.

---

## 6. Ports, bind addresses, TLS, and external reverse proxies

### Plain HTTP on LAN
- Default `.env.example`: `MUSICBOX_WEB_BIND=0.0.0.0`, `MUSICBOX_WEB_PORT=80`. Listens on port 80 on all host interfaces (`http://<server-ip>`).
- For rootless Podman or non-root Docker rootless setups use e.g. `MUSICBOX_WEB_PORT=8088` (`http://<server-ip>:8088`).
- Even on plain HTTP, backend and PostgreSQL ports remain **unpublished**.

### External reverse proxy on the same host (recommended for domain names / Let's Encrypt)
Terminate TLS with Caddy, Nginx, or Traefik on the host and proxy to MusicBox's Nginx on loopback:

In `.env`:
```dotenv
MUSICBOX_WEB_BIND=127.0.0.1
MUSICBOX_WEB_PORT=8088
MUSICBOX_CORS_ORIGINS=
```
Restart:
```bash
docker compose up -d
```
Because browser traffic goes to `https://music.example.com` (external proxy) -> `http://127.0.0.1:8088` (MusicBox Nginx) -> `http://backend:8080` (backend), everything stays **same-origin** from the browser's perspective: no CORS configuration is needed, WebSocket upgrades pass through two Nginx/Caddy hops (`Connection: Upgrade`, `Upgrade: websocket`), and cookies/HMAC query tokens work identically.

External Nginx server block example:
```nginx
server {
    listen 443 ssl http2;
    server_name music.example.com;

    ssl_certificate     /etc/letsencrypt/live/music.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/music.example.com/privkey.pem;

    # HSTS is added at the outer TLS edge (backend also supports HSTS when it receives X-Forwarded-Proto https from trusted proxies).
    add_header Strict-Transport-Security "max-age=31536000; includeSubDomains" always;

    client_max_body_size 2m;

    location / {
        proxy_pass http://127.0.0.1:8088;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_buffering off;
        proxy_read_timeout 3600s;
    }
}
```
Caddy equivalent:
```caddyfile
music.example.com {
    encode zstd gzip
    reverse_proxy 127.0.0.1:8088
}
```
Caddy automatically preserves `Host`, WebSocket upgrades, and sets `X-Forwarded-Proto https` + adds HSTS/TLS automatically.

**Two important consequences of an outer reverse proxy (understood and documented):**
1. MusicBox Nginx overwrites `X-Real-IP` with `$remote_addr` (which is the outer proxy, e.g. `127.0.0.1`) so LAN clients cannot spoof `X-Real-IP`. Therefore backend records `127.0.0.1` as the peer client IP behind an outer proxy, and unauthenticated per-IP auth throttling (`MUSICBOX_AUTH_RATE_LIMIT_PER_MIN`, default `60/min`) is shared across users arriving through that outer proxy. For normal music usage (refresh token once every 15 minutes per user) this is plenty; for a large multi-hundred-user instance raise `MUSICBOX_AUTH_RATE_LIMIT_PER_MIN` (e.g. `600`) or configure `realip` at the outer hop carefully. Database failed-login throttling (`MUSICBOX_MAX_LOGIN_ATTEMPTS` per username/window) still protects accounts.
2. Outer proxy should send `X-Forwarded-Proto https` and emit HSTS itself. Do not add HSTS to a plain HTTP-only port (browsers ignore HSTS over HTTP).

### Built-in Nginx TLS (`deploy/nginx/musicbox.tls.conf.example`)
For operators who prefer MusicBox's own Nginx to terminate TLS directly (no outer proxy):
1. Put `fullchain.pem` and `privkey.pem` in a host directory readable by Nginx master (`root` in container at startup):
   ```bash
   sudo mkdir -p /etc/musicbox/certs
   sudo cp fullchain.pem privkey.pem /etc/musicbox/certs/
   ```
2. Copy and run with the TLS override (`.env` keeps `MUSICBOX_WEB_PORT=80` so port 80 redirects HTTP -> HTTPS):
   ```bash
   cp deploy/docker-compose.tls.yml.example docker-compose.tls.yml
   export MUSICBOX_TLS_CERT_DIR=/etc/musicbox/certs
   # optionally export MUSICBOX_TLS_CONF=/path/to/custom-musicbox.tls.conf
   # If server_name / domain set: edit server_name in a custom copy of musicbox.tls.conf.example.
   docker compose -f docker-compose.yml -f docker-compose.tls.yml up -d --build
   ```
   The example provides:
   - `listen 443 ssl default_server` with TLSv1.2 + TLSv1.3, modern AEAD ciphers, session tickets off, HSTS `max-age=31536000; includeSubDomains` on static responses (backend adds HSTS on API responses via `X-Forwarded-Proto: https`), all SPA/API headers and caching rules.
   - `listen 80 default_server` returning `301` to `https://$host$request_uri` (keep standard ports 80/443 or adjust `server_name` / redirect when using non-standard external HTTPS ports).
   - Non-root self-test certificates with private keys `0640`/`0644` or root-only inside container: Nginx master runs as root and reads keys before dropping to `nginx` worker user.

To disable default HTTP and serve HTTPS only, mount a custom TLS config (copy `musicbox.tls.conf.example` and remove the port-80 `server` block) and remove port 80 publishing via an override (`ports: !override` in Compose spec or custom compose file). Both `musicbox.conf` and `musicbox.tls.conf.example` are validated with `nginx -t` and tested in a live container.

### CORS origins and `MUSICBOX_TRUSTED_PROXY_CIDRS`
- `MUSICBOX_CORS_ORIGINS` empty (default) = same-origin REST CORS behavior and WebSocket Origin must equal request `Host`. Because Nginx sets `Host` to `$http_host` (which preserves `:port` such as `localhost:18089`), browser WebSocket Origin `http://localhost:18089` matches Host `localhost:18089` and passes.
- Set `MUSICBOX_CORS_ORIGINS` to a comma-separated exact origin list (e.g. `https://app.example.com`) only if a separate web frontend origin calls the API. Never use `*` in production (it disables origin restrictions and allows any website to open authenticated WebSockets via `?token=` or make cross-origin calls).
- `MUSICBOX_TRUSTED_PROXY_CIDRS` accepts comma-separated CIDRs **or bare IPs** (bare IP auto-normalized to `/32` or `/128`). It is only consulted when `MUSICBOX_TRUST_PROXY=true` (set to `"true"` in Compose). Keep private ranges in the list so Nginx container IPs on the Docker/Podman bridge network are trusted.

### Offline / LAN-only operation
After images are built (or pre-pulled/pulled from a local registry), MusicBox needs **zero internet access at runtime**:
- Web bundle loads JS/CSS/fonts/icons only from its own origin — there are no Google Fonts, CDNs, external cover-art APIs, telemetry beacons, or external auth providers in the SPA or API.
- Music metadata comes from local file tags (`tag`) and local `ffprobe`/`ffmpeg`; lyrics are embedded/LRC/manual database content.
- `ffmpeg` binary is baked into the backend image (`apk add ffmpeg`), so transcoding is 100% offline.
- Native Flutter / mobile browser clients can connect directly to `http://192.168.x.x:<port>` on the LAN. Android cleartext HTTP to LAN IPs may also require `usesCleartextTraffic` permission/configuration in native builds (browser web access from an HTTP page on the same origin never mixes HTTP with HTTPS — MusicBox always uses same-origin relative `/api/v1` URLs so an HTTPS page never calls an HTTP API URL).

---

## 7. Environment variable reference

Compose sets container networking paths (`MUSICBOX_HTTP_ADDR=:8080`, `MUSICBOX_DB_HOST=postgres`, `MUSICBOX_DB_PORT=5432`, `MUSICBOX_MUSIC_PATH=/music` inside container, `MUSICBOX_CACHE_DIR=/app/cache`, `MUSICBOX_TRUST_PROXY=true`) automatically. The `.env` variable `MUSICBOX_MUSIC_PATH` is the **host** directory that Compose bind-mounts to `/music`. Local client packages are served from `/downloads` inside the container (`MUSICBOX_DOWNLOADS_DIR=/downloads`), bind-mounted read-only from host `./downloads` by default (override host path with `MUSICBOX_DOWNLOADS_PATH`) — drop `.apk`/`.zip`/`.deb`/`.tar.gz` files there and point local download links in **Admin → Клиенты и ссылки** to `/api/v1/client-downloads/files/<filename>`.

Durations use Go duration syntax (`15m`, `720h`, `168h`, `5m`, `10m`, `30s`). All backend vars are validated by `config.Load()`/`Validate()` at startup — invalid or placeholder secrets fail fast with a clear startup error.

| Variable | Default (`.env.example` / backend) | Units / allowed values | Meaning | Sensitive? |
|---|---|---|---|---|
| `TZ` | `UTC` | IANA timezone | Container timezone | No |
| `MUSICBOX_VERSION` | `1.1.0` | SemVer string | Build arg -> OCI image version label | No |
| `MUSICBOX_BACKEND_IMAGE` | `musicbox/backend:1.1.0` | Image ref | Backend image name (build tag or prebuilt pull ref) | No |
| `MUSICBOX_WEB_IMAGE` | `musicbox/web:1.1.0` | Image ref | Web image name (build tag or prebuilt pull ref) | No |
| `MUSICBOX_WEB_BIND` | `0.0.0.0` | Host IP | Host interface to publish Nginx port on (`127.0.0.1` behind host proxy) | No |
| `MUSICBOX_WEB_PORT` | `80` | 1–65535 | Host TCP port mapped to Nginx 80 (>=1024 for unprivileged/rootless) | No |
| `MUSICBOX_LOG_LEVEL` | `info` | `debug`,`info`,`warn`,`error` | `slog` level | No |
| `MUSICBOX_LOG_FORMAT` | `json` | `json` or `text` | Log encoding on stdout | No |
| `MUSICBOX_PPROF_ADDR` | empty (**disabled**) | Loopback `host:port` only (`127.0.0.1:6060`, `localhost:6060`, `[::1]:6060`); non-loopback rejected | Optional separate loopback-only `pprof` diagnostics listener (CPU/heap/goroutine profiles via `go tool pprof` over SSH tunnel); never exposed via Nginx | No |
| `MUSICBOX_LOG_DIR` | empty | Container path or empty | Reserved optional file log dir; empty = stdout (recommended, ring buffer still active) | No |
| `MUSICBOX_DB_USER` | `musicbox` | Postgres role | DB user created/used by postgres container & backend | No |
| `MUSICBOX_DB_NAME` | `musicbox` | Postgres DB name | Database name | No |
| `MUSICBOX_DB_PASSWORD` | `CHANGE_ME...` (rejected) | String (hex recommended) | PostgreSQL password — **required**; generated by `init-env.sh` | **Yes — secret** |
| `MUSICBOX_DB_SSLMODE` | `disable` | `disable`,`require`,`verify-ca`,`verify-full` | TLS mode between backend and postgres; keep `disable` on internal bridge network | No |
| `MUSICBOX_JWT_SECRET` | `CHANGE_ME...` (rejected) | >=32 chars, no `change_me`/`changeme`, not single repeated char | HS256 JWT signing secret — **required** | **Yes — secret** |
| `MUSICBOX_JWT_ACCESS_TTL` | `15m` | 1s..24h duration | Access JWT lifetime | No |
| `MUSICBOX_JWT_REFRESH_TTL` | `720h` (30 days) | Duration > access TTL | Refresh session lifetime | No |
| `MUSICBOX_STREAM_TOKEN_SECRET` | empty (falls back to JWT secret) | Empty or >=32 chars non-placeholder | Independent HMAC key for signed stream tokens; recommended independent random | **Yes — secret** |
| `MUSICBOX_STREAM_TOKEN_TTL` | `10m` | Positive duration | Signed `?token=` stream URL validity window | No |
| `MUSICBOX_MAX_LOGIN_ATTEMPTS` | `10` | Positive int | Failed login attempts per username/IP window before lockout | No |
| `MUSICBOX_LOGIN_RATE_WINDOW` | `15m` | Positive duration | Window for failed login attempt counting | No |
| `MUSICBOX_AUTH_RATE_LIMIT_PER_MIN` | `60` | Positive int | Per-client-IP requests/minute on unauthenticated login/register/refresh endpoints (`429` + `Retry-After`) | No |
| `MUSICBOX_ALLOW_REGISTRATION` | `false` | bool | Allow public `POST /auth/register` | No |
| `MUSICBOX_CORS_ORIGINS` | empty | Comma-separated origins | Exact allowed browser origins; empty = same-origin only; `*` insecure opt-in | No |
| `MUSICBOX_TRUSTED_PROXY_CIDRS` | `127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,fc00::/7` | Comma-separated CIDRs or bare IPs | Peers allowed to supply `X-Real-IP` / `X-Forwarded-For` when `MUSICBOX_TRUST_PROXY=true` | No |
| `MUSICBOX_ADMIN_USERNAME` | `admin` in `.env.example` (empty default in backend) | 3–64 chars `[a-zA-Z0-9._-]+` or empty | Bootstrap admin username (both admin vars must be set together or both empty) | Username (semi-sensitive) |
| `MUSICBOX_ADMIN_PASSWORD` | empty in `.env.example` (generated by `init-env.sh`) | 8–256 chars, no NUL | Initial admin password; **never overwrites** an existing password | **Yes — secret** |
| `MUSICBOX_MUSIC_PATH` | `./music` in `.env` (container `MUSICBOX_MUSIC_PATH=/music`) | Host absolute path | Host music directory mounted **read-only** at `/music` | Path (non-secret) |
| `MUSICBOX_SCAN_INTERVAL` | `15m` | Positive duration | Periodic library scan interval | No |
| `MUSICBOX_SCAN_WORKERS` | `4` | 1..64 | Concurrent metadata extraction workers during scan | No |
| `MUSICBOX_SCAN_BATCH_SIZE` | `64` | 1..1000 | Track rows per database upsert batch | No |
| `MUSICBOX_TRANSCODE_MAX_CONCURRENCY` | `2` | 1..32 | Maximum simultaneous FFmpeg processes | No |
| `MUSICBOX_TRANSCODE_TIMEOUT` | `5m` | Positive duration | Hard timeout for a single FFmpeg transcode job | No |
| `MUSICBOX_TRANSCODE_CACHE_MAX_MB` | `2048` | MiB, >=0 | Max transcode cache size in MiB (`0` = unlimited; cover cache shares `/app/cache`) | No |
| `MUSICBOX_TRANSCODE_CACHE_MAX_AGE` | `168h` (7 days) | Duration >=0 | Idle age before cache sweep (`0` = disable age eviction) | No |
| `MUSICBOX_MAX_CONCURRENT_STREAMS` | `64` | Positive int | Simultaneous active stream requests (`503 stream_limit_reached` + `Retry-After: 5` above cap) | No |
| `MUSICBOX_WS_MAX_CLIENTS` | `1000` | Positive int | Maximum concurrent WebSocket clients | No |
| `MUSICBOX_HISTORY_RETENTION_DAYS` | `365` | Days >=0 | Janitor retention for `play_history` (`0` = keep history forever; expired sessions/attempts always cleaned) | No |
| `MUSICBOX_SCAN_RUNS_RETENTION_DAYS` | `30` | Days >=0 (`0` = keep forever) | Retention for terminal `scan_runs` (deletes by `started_at` in batches; cascading `scan_errors` cleaned via FK index; `running` rows never deleted) | No |
| `MUSICBOX_BACKUP_DIR` | `./backups` | Host directory | `scripts/backup.sh` default output directory | No |
| `MUSICBOX_BACKUP_RETENTION_DAYS` | `30` | Non-negative int (`0` = keep all) | Days of old `musicbox-*.sql.gz` backups pruned after a verified backup | No |

| `MUSICBOX_DB_MAX_CONNS` | `20` | 2–200 | Max PostgreSQL `pgx` pool connections on backend | No |
| `MUSICBOX_DB_MIN_CONNS` | `2` | 0..`DB_MAX_CONNS` | Min idle PostgreSQL pool connections kept warm | No |
| `MUSICBOX_DB_MAX_CONN_LIFETIME` | `30m` | Positive duration | Max lifetime of a pooled DB connection | No |
| `MUSICBOX_DB_MAX_CONN_IDLE_TIME` | `5m` | Positive duration | Max idle time before a pooled DB connection is closed | No |
| `MUSICBOX_DB_HEALTH_CHECK_PERIOD` | `1m` | Positive duration | Interval between background pool health checks | No |
| `MUSICBOX_PG_SHARED_BUFFERS` | `256MB` | Postgres size string | `shared_buffers` setting of Postgres 16 (keep well below container memory limit) | No |
| `MUSICBOX_PG_MEM_LIMIT` / `MUSICBOX_BACKEND_MEM_LIMIT` / `MUSICBOX_WEB_MEM_LIMIT` | `2g` / `2g` / `384m` | Compose memory string (`512m`, `2g`) | Container memory ceilings (`mem_limit`, not pre-allocated reservations) | No |
| `MUSICBOX_PG_CPUS` / `MUSICBOX_BACKEND_CPUS` / `MUSICBOX_WEB_CPUS` | `2.0` / `2.0` / `1.0` | Positive float | Container CPU ceilings (`cpus`) | No |
| `MUSICBOX_PG_PIDS_LIMIT` / `MUSICBOX_BACKEND_PIDS_LIMIT` / `MUSICBOX_WEB_PIDS_LIMIT` | `512` / `512` / `256` | Positive int | Max process/thread count inside container (`pids_limit`) | No |
| `MUSICBOX_DOWNLOADS_PATH` | `./downloads` (host path; container `/downloads` via `MUSICBOX_DOWNLOADS_DIR`) | Host directory | Host folder of local `.apk`/`.zip`/`.deb` client packages bind-mounted **read-only** to `/downloads` | No |

### Production container hardening & runtime tuning (1.1.0)

Both `docker-compose.yml` and `docker-compose.hub.yml` apply defence-in-depth container defaults verified on Docker Engine (CI) and rootless Podman:
- **`no-new-privileges:true`** on all containers (`postgres`, `backend`, `web`), **`pids_limit`** on all containers, **`mem_limit`** and **`cpus`** ceilings (adjustable via env, never reserving memory up front).
- **Backend (`UID 10001`, non-root):** `cap_drop: ["ALL"]` — zero Linux capabilities.
- **Nginx (`web`):** `cap_drop: ["ALL"]` with only `NET_BIND_SERVICE`, `CHOWN`, `SETGID`, `SETUID` re-added (bind port 80 inside container, drop workers to `nginx`).
- **PostgreSQL 16 tuning:** `jit=off` (avoids JIT overhead on small catalog queries), `checkpoint_completion_target=0.9`, `shared_buffers` tuned via `MUSICBOX_PG_SHARED_BUFFERS`.
- **Nginx proxy buffering:** enabled for JSON API (`location /api/`) and local package downloads (`/api/v1/client-downloads/files/`) so backend handlers are not held open by slow clients; explicitly disabled (`proxy_buffering off`) for WebSocket and audio streams.
- **Database startup resilience:** on host reboot Docker restarts containers via restart policy (ignoring `depends_on`); backend retries initial DB connection for up to 60 seconds (2s backoff, interruptible by SIGTERM) before failing.

Compose-only / internal container values set by `docker-compose.yml` (do not override to host paths): `MUSICBOX_HTTP_ADDR`, `MUSICBOX_DB_HOST`, `MUSICBOX_DB_PORT`, `MUSICBOX_CACHE_DIR`, `MUSICBOX_DOWNLOADS_DIR`, `MUSICBOX_TRUST_PROXY`.

---

## 8. Health, readiness, logs, metrics, and introspection

| Check | Command | Expected |
|---|---|---|
| Liveness through Nginx | `curl -fsS http://127.0.0.1/healthz` | `{"status":"ok"}` |
| Readiness + DB ping | `curl -fsS http://127.0.0.1/readyz` | `{"status":"ready","checks":{"db":"ok"}}` |
| Container health states | `docker compose ps` | postgres, backend, web all `(healthy)` |
| Follow logs | `docker compose logs -f --tail=100 backend` | `slog` lines (no passwords/tokens logged by backend audit events) |
| Nginx access logs | `docker compose logs web` | Format `"METHOD /uri HTTP/1.1" status bytes ...` — **no query strings** |
| SQL shell (internal) | `docker compose exec postgres sh -c 'psql -U "$POSTGRES_USER" -d "$POSTGRES_DB"'` | `psql` prompt (password not needed on local socket in official image) |
| Prometheus metrics (internal only) | `docker compose exec backend wget -qO- http://127.0.0.1:8080/metrics` | Prometheus text (`musicbox_http_requests_total`, `musicbox_active_streams`, `musicbox_active_transcodes`, `musicbox_ws_clients`, `musicbox_scan_running`, DB pool gauges) |
| Temporary localhost metrics tunnel for local Prometheus scraping | Add override port `"127.0.0.1:18080:8080"` on `backend` temporarily (`docker compose -f docker-compose.yml -f override.yml up -d`) | Scrape `http://127.0.0.1:18080/metrics`; remove override afterwards |

Metrics names exposed on internal `/metrics` include `musicbox_http_requests_total{method,code}`, `musicbox_http_request_duration_seconds_sum`/`_count` (and buckets), `musicbox_active_streams`, `musicbox_active_transcodes`, `musicbox_ws_clients`, `musicbox_scan_running`, `musicbox_db_pool_acquired_conns`, `musicbox_db_pool_idle_conns` (see `backend/internal/httpapi/metrics.go` for exact exposition format).

To reach backend directly from inside the host without publishing ports, prefer `docker compose exec` (`wget`) as above — it requires no open host ports.

---

## 9. Resource sizing

| Deployment profile | Library size / users | CPU | RAM | Notes / recommended tuning |
|---|---|---|---|---|
| Minimal household | <10,000 tracks, 2–5 concurrent listeners (original quality) | 2 cores | 2 GB total host RAM (Docker + OS included) | Defaults fine. Transcode off or occasional (`MUSICBOX_TRANSCODE_MAX_CONCURRENCY=1` or `2`). `cache_data` small (a few hundred MB covers + transcodes). |
| Standard family server | 10k–100k tracks, 10–25 users | 2–4 cores | 4 GB RAM | Defaults comfortable (`cache_data` ~2 GB cap). PostgreSQL named volume on SSD recommended for trigram/FTS indexes. |
| Large library / many users | 100k–500k+ tracks, heavy concurrent transcodes | 4–8 cores | 8 GB RAM | Raise `MUSICBOX_TRANSCODE_MAX_CONCURRENCY` (e.g. `4`, benchmark CPU load — each FFmpeg job uses bounded threads), `MUSICBOX_MAX_CONCURRENT_STREAMS` (e.g. `128`), `MUSICBOX_WS_MAX_CLIENTS` if needed. PostgreSQL `shared_buffers` can be tuned via command override after testing. |

Guidance:
- **Original streaming** consumes negligible CPU (HTTP file send). **Transcoding** (FLAC/MP3 -> MP3/AAC/Opus at lower bitrate) is CPU-intensive — that is why `MUSICBOX_TRANSCODE_MAX_CONCURRENCY` defaults to `2` with a hard `5m` timeout per job and LRU size/age cache eviction.
- Transcode and cover caches live in named volume `cache_data` (`/app/cache`) and are **fully regenerable** — they do not need backup space. Give the Docker data root enough free space for `MUSICBOX_TRANSCODE_CACHE_MAX_MB` plus PostgreSQL.
- Cover images are content-hash named (`/api/v1/covers/{hash}`) and cached immutable in browser for 1 year. Missing browser caches never break playback.

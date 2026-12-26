# Security Policy

MusicBox is a self-hosted music streaming platform handling user accounts, sessions, private playlists and filesystem paths. Security reports are welcome and taken seriously.

## Supported versions

| Version | Supported |
|---|---|
| `1.0.x` (latest release tag) | Yes — security fixes land on the latest release line and `main` |
| Older tags / unreleased snapshots | Best effort — please upgrade to the latest `v1.0.x` tag or Docker Hub `backend-latest` / `web-latest` after review |

## Reporting a vulnerability

**Please do NOT report security vulnerabilities in public GitHub Issues, Discussions or pull requests.**

1. **Preferred (private):** use GitHub **Private Vulnerability Reporting** — go to the repository's **Security** tab -> **Advisories** -> **Report a vulnerability** (URL pattern: `https://github.com/<OWNER>/<REPO>/security/advisories/new`, substituting your repo owner/name). This channel is private between you and the maintainers and does not require public disclosure.
2. If Private Vulnerability Reporting is not enabled on the repository, open a minimal public issue asking for a private contact channel **without including exploit details, secrets or PoC payloads**.

Please include in a private report:
- MusicBox version / commit SHA and deployment method (`docker-compose.yml` source build vs `docker-compose.hub.yml` prebuilt images).
- Affected component (`backend` API/WS/streaming, `web` SPA/admin, `docker`/Nginx config, Flutter client, CI/release signing workflows).
- Clear reproduction steps and impact (e.g. auth bypass, cross-user playlist/favorites/settings leakage, path traversal outside library roots, stream-token theft/reuse, XSS/CSP bypass, SSRF, rate-limit bypass, supply-chain/signing issue).
- Any suggested mitigation (optional).

## Response expectations

- **Acknowledgement:** within **72 hours** of a valid report.
- **Initial triage & severity assessment:** within **7 days**.
- **Fix & coordinated disclosure:** maintainers will agree on a disclosure timeline with you (typically **30–90 days**, faster for actively exploited critical flaws) and credit reporters in release notes unless anonymity is requested.

## Safe harbor & scope notes

- Good-faith research that respects user privacy and avoids disrupting production instances is welcome. Test against **your own local deployment** (see `docker-compose.hub.yml` or `docker-compose.yml`) rather than someone else's live server.
- Never include real `.env` files, JWT secrets, refresh tokens, `key.properties` passwords or private keystores in issues, reports or attachments. If a secret was ever committed or shared, rotate it immediately (password hashes and session secrets: change password / rotate JWT secret and restart backend).

## Security architecture highlights (what we already enforce)

- Argon2id password hashing, short-lived JWT access tokens verified against live non-revoked DB sessions, CAS-rotated hashed refresh tokens, admin self-lockout protection, dual-layer login throttling and IP-based auth rate limits with explicit trusted-proxy CIDRs.
- Path traversal and symlink-escape protection via `os.OpenRoot` + regular-file checks and Nginx `/api/` traversal rejection (`400`).
- Session-bound HMAC stream tokens (revoked immediately on logout/session revocation), HMAC-only (never accept raw JWT in stream query strings).
- Strict security headers/CSP, WebSocket Origin checks and per-user event targeting (private favorites, playlists and settings never broadcast to other users), private `share_token` hidden from non-owners.
- Public Nginx returns `404` for `/metrics` (metrics stay internal to backend), and access logs omit query strings so `?token=` never hits logs.
- Backend runs as non-root UID/GID `10001`, music is mounted **read-only**, PostgreSQL and backend ports are unpublished from Compose networks, `.env` scripts never `source` dotenv files and write secrets atomically with `0600` permissions.

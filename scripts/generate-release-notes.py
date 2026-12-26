#!/usr/bin/env python3
"""Generate GitHub release notes from CHANGELOG.md + verified release assets.

Used by .github/workflows/release-clients.yml and runnable locally to inspect notes.
Never reads or prints secret values; derives Docker Hub image tags from version.
"""
import argparse
import re
from pathlib import Path


def extract_changelog_section(changelog: str, version: str) -> str:
    lines = changelog.splitlines()
    start = None
    for i, line in enumerate(lines):
        if re.match(rf"^##\s+\[{re.escape(version)}\](?:\s|$)", line):
            start = i + 1
            break
    if start is None:
        return ""
    body = []
    for line in lines[start:]:
        if line.startswith("## ["):
            break
        body.append(line)
    return "\n".join(body).strip()


def main() -> int:
    ap = argparse.ArgumentParser(description="Build MusicBox GitHub release notes markdown.")
    ap.add_argument("--version", required=True, help="Release version without leading 'v' (e.g. 1.0.0)")
    ap.add_argument("--tag", required=True, help="Git tag name (e.g. v1.0.0)")
    ap.add_argument("--assets-dir", required=True, help="Directory containing verified release files")
    ap.add_argument("--changelog", default="CHANGELOG.md", help="Path to CHANGELOG.md")
    ap.add_argument("--dockerhub-namespace", default=None, help="Docker Hub namespace for pull instructions")
    ap.add_argument("--signed-android", action="store_true", help="Mark Android artifacts as release-signed")
    ap.add_argument("--repo-url", default="https://github.com/<OWNER>/<REPO>", help="GitHub repository base URL for links")
    ap.add_argument("--output", required=True, help="Output markdown file path")
    args = ap.parse_args()

    version = args.version
    tag = args.tag
    ns = args.dockerhub_namespace or "<DOCKERHUB_USERNAME>"
    repo_url = args.repo_url.rstrip("/")
    compose_url = f"{repo_url}/releases/download/{tag}/docker-compose.hub.yml"

    changelog_text = Path(args.changelog).read_text(encoding="utf-8") if Path(args.changelog).is_file() else ""
    body = extract_changelog_section(changelog_text, version)

    parts = []
    if body:
        parts.append(f"## Changes in MusicBox {version}\n\n{body}")
    else:
        parts.append(f"## MusicBox {version}\n\nRelease `{tag}`. See commit history and `CHANGELOG.md` for details.")

    parts.append(
        f"""## Docker Hub (server — prebuilt images)

Published to ONE Docker Hub repository with component-prefixed tags:

- Backend API: `{ns}/musicbox:backend-{version}` (plus `backend-latest`)
- Web SPA + Nginx: `{ns}/musicbox:web-{version}` (plus `web-latest`)
- PostgreSQL: official `postgres:16-alpine` (pulled automatically)

Run on a clean Linux server with **only Docker + Compose v2** (no source build):

```bash
mkdir -p musicbox-server && cd musicbox-server
curl -fLO {compose_url}

# Generate protected .env (mode 0600) with random secrets for version {version}:
python3 - "$ns" "{version}" <<'PY'
import os, secrets, sys
ns, ver = sys.argv[1], sys.argv[2]
lines = [
    f"DOCKERHUB_USERNAME={{ns}}",
    f"MUSICBOX_VERSION={{ver}}",
    "MUSICBOX_WEB_PORT=80",
    "MUSICBOX_MUSIC_PATH=/srv/music",
    "MUSICBOX_DB_USER=musicbox",
    "MUSICBOX_DB_NAME=musicbox",
    f"MUSICBOX_DB_PASSWORD={{secrets.token_hex(24)}}",
    f"MUSICBOX_JWT_SECRET={{secrets.token_hex(32)}}",
    f"MUSICBOX_STREAM_TOKEN_SECRET={{secrets.token_hex(32)}}",
    "MUSICBOX_ADMIN_USERNAME=admin",
    f"MUSICBOX_ADMIN_PASSWORD={{secrets.token_hex(16)}}",
]
with open('.env.tmp', 'w') as f:
    f.write('\\n'.join(lines) + '\\n')
os.chmod('.env.tmp', 0o600)
os.replace('.env.tmp', '.env')
PY

# Set MUSICBOX_MUSIC_PATH in .env to your music folder, then start:
docker compose -f docker-compose.hub.yml up -d
grep MUSICBOX_ADMIN_PASSWORD .env
```
(If you have the repository checkout, simply run `python3 scripts/init-hub-env.py --dockerhub-user <namespace> --version {version} --music-path /srv/music` and `docker compose -f docker-compose.hub.yml up -d`.)
"""
    )

    android_signing = (
        "**Android signing:** release keystore was configured in CI — APKs are signed with your upload key and verified with `apksigner`."
        if args.signed_android else
        "**Android signing:** `ANDROID_KEYSTORE_*` secrets were not set — APKs are **unsigned release builds** and must be signed with your key before installing on a phone."
    )

    parts.append(
        f"""## Client downloads

### Android
- `musicbox-{version}-android-universal.apk` — universal APK for most phones.
- `musicbox-{version}-android-arm64-v8a.apk` — 64-bit ARM (**recommended for modern phones**).
- `musicbox-{version}-android-armeabi-v7a.apk` — 32-bit ARM (older devices).
- `musicbox-{version}-android-x86_64.apk` — x86_64 (emulators/tablets).
- `musicbox-{version}-android.aab` — Android App Bundle for Play Store upload.

{android_signing}

### Windows (x64)
- `musicbox-{version}-windows-x64.zip` — complete portable bundle (`musicbox.exe` at zip root, `data/` and bundled libmpv `libmpv-2.dll`). Extract the **whole** zip into a folder and run `musicbox.exe`. If prompted for `VCRUNTIME140.dll`/`MSVCP140.dll`, install Visual C++ Redistributable 2015–2022 (x64).

### Linux (x64)
- `musicbox_{version}_amd64.deb` — Debian/Ubuntu package installing to `/opt/musicbox` with `musicbox` command and desktop launcher; pulls `libgtk-3-0`, `libsecret-1-0`, `libegl1`, `libgles2`, `libmpv2 | libmpv1` automatically:
  `sudo apt install ./musicbox_{version}_amd64.deb`
- `musicbox-{version}-linux-amd64.tar.gz` — portable tarball (unpack and run `./musicbox-{version}/musicbox`; install runtime libs via apt: `sudo apt install libgtk-3-0 libsecret-1-0 libegl1 libgles2 libmpv2` — or `libmpv1` on Ubuntu 22.04).

### Server compose file
- `docker-compose.hub.yml` — ready-to-run Compose file that pulls `backend-{version}` / `web-{version}` images from Docker Hub when `MUSICBOX_VERSION={version}` is set in `.env`.

### Checksums & iOS
Verify downloads against `SHA256SUMS.txt`:
```bash
sha256sum -c SHA256SUMS.txt
```

*iOS note:* iOS builds (`--no-codesign`) are verified in `ci.yml` on `macos-latest`; installable iOS packages require Apple Developer signing/provisioning in Xcode and are intentionally not distributed as unsigned raw binaries.
"""
    )

    assets = sorted(p.name for p in Path(args.assets_dir).iterdir() if p.is_file() and p.name not in ("SHA256SUMS.txt",))
    if assets:
        parts.append("## Included assets\n\n" + "\n".join(f"- `{name}`" for name in assets))

    out = "\n\n".join(parts).rstrip() + "\n"
    Path(args.output).write_text(out, encoding="utf-8")
    print(f"Release notes written to {args.output} ({len(out)} bytes)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

#!/usr/bin/env bash
# Package a built Flutter Linux release bundle into versioned .tar.gz and .deb artifacts.
# Used by .github/workflows/release-clients.yml and directly testable on Linux with dpkg-deb.
set -euo pipefail

VERSION=""
BUNDLE_DIR=""
OUTPUT_DIR=""
ARCH="amd64"
PACKAGE_NAME="musicbox"

usage() {
    cat <<'EOF'
Usage: scripts/package-linux-release.sh --version VER --bundle DIR --output DIR [--arch amd64]

Produces in DIR:
  musicbox-<VER>-linux-<arch>.tar.gz   (top-level folder musicbox-<VER>/ with bundle + README.txt)
  musicbox_<VER>_<arch>.deb            (installs to /opt/musicbox, /usr/bin/musicbox symlink + .desktop)
  corresponding .sha256 files next to each archive

Requires: bash, tar, find, sha256sum, dpkg-deb (for .deb; Debian/Ubuntu host or container).
EOF
}

die() {
    printf 'package-linux-release.sh: error: %s\n' "$*" >&2
    exit 1
}

while (($# > 0)); do
    case "$1" in
        --version) (($# >= 2)) || die "--version requires a value"; VERSION="$2"; shift 2 ;;
        --bundle)  (($# >= 2)) || die "--bundle requires a value";  BUNDLE_DIR="$2"; shift 2 ;;
        --output)  (($# >= 2)) || die "--output requires a value";  OUTPUT_DIR="$2"; shift 2 ;;
        --arch)    (($# >= 2)) || die "--arch requires a value";    ARCH="$2"; shift 2 ;;
        -h|--help) usage; exit 0 ;;
        *) die "unknown argument: $1" ;;
    esac
done

[[ -n "$VERSION" ]] || die "--version is required"
[[ "$VERSION" =~ ^[A-Za-z0-9][A-Za-z0-9._+-]*$ ]] || die "unsafe --version string: '$VERSION'"
[[ -n "$BUNDLE_DIR" ]] || die "--bundle is required"
[[ -n "$OUTPUT_DIR" ]] || die "--output is required"
[[ -n "$ARCH" ]] || die "--arch must not be empty"
command -v dpkg-deb >/dev/null 2>&1 || die "dpkg-deb is required (install dpkg / dpkg-dev)"

BUNDLE_DIR="$(cd "$BUNDLE_DIR" 2>/dev/null && pwd)" || die "bundle directory does not exist: $BUNDLE_DIR"
[[ -x "$BUNDLE_DIR/musicbox" ]] || die "executable not found: $BUNDLE_DIR/musicbox"
[[ -d "$BUNDLE_DIR/lib" ]] || die "missing lib/ in bundle directory"
[[ -d "$BUNDLE_DIR/data" ]] || die "missing data/ in bundle directory"

mkdir -p "$OUTPUT_DIR"
OUTPUT_DIR="$(cd "$OUTPUT_DIR" && pwd)"
WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

cat > "$WORK_DIR/README.txt" <<EOF
MusicBox ${VERSION} — клиент для Linux (x86_64)

Интерфейс на русском языке. Темы Catppuccin (Mocha, Macchiato, Frappé, Latte)
выбираются в разделе «Настройки → Оформление» и синхронизируются с веб-версией.

ЗАПУСК ИЗ АРХИВА
  tar -xzf musicbox-${VERSION}-linux-${ARCH}.tar.gz
  cd musicbox-${VERSION}
  ./musicbox

ЗАВИСИМОСТИ ВО ВРЕМЯ ИСПОЛНЕНИЯ (Debian / Ubuntu)
  sudo apt update
  sudo apt install libgtk-3-0 libsecret-1-0 libegl1 libgles2 libmpv2 libgl1-mesa-dri
  # На Ubuntu 22.04 используйте libmpv1 вместо libmpv2, если libmpv2 недоступен.

Пакет .deb устанавливает зависимости через apt (sudo apt install ./musicbox_${VERSION}_${ARCH}.deb),
создаёт команду musicbox и ярлык в меню приложений с иконкой MusicBox.

ПЕРВЫЙ ЗАПУСК
  На экране «С возвращением» нажмите «Сервер: …» и укажите адрес сервера MusicBox
  (например, http://192.168.50.51 или http://192.168.1.20:8080 — без суффикса /api/v1).
  Ключи доступа хранятся в системном хранилище Secret Service, если оно доступно;
  иначе — только в памяти текущего сеанса. Звук воспроизводится движком libmpv (media_kit).
EOF

# --- 1. Tarball (top-level folder musicbox-<VER>) ---
PKG_ROOT="$WORK_DIR/tar/musicbox-${VERSION}"
mkdir -p "$PKG_ROOT"
cp -a "$BUNDLE_DIR/musicbox" "$BUNDLE_DIR/lib" "$BUNDLE_DIR/data" "$PKG_ROOT/"
cp "$WORK_DIR/README.txt" "$PKG_ROOT/README.txt"
chmod 0755 "$PKG_ROOT/musicbox"

TARBALL="$OUTPUT_DIR/musicbox-${VERSION}-linux-${ARCH}.tar.gz"
tar -czf "$TARBALL.tmp" -C "$WORK_DIR/tar" "musicbox-${VERSION}"
mv "$TARBALL.tmp" "$TARBALL"

# --- 2. Debian package (.deb) ---
DEB_ROOT="$WORK_DIR/deb"
mkdir -p "$DEB_ROOT/DEBIAN" "$DEB_ROOT/opt/musicbox" "$DEB_ROOT/usr/bin" "$DEB_ROOT/usr/share/applications" "$DEB_ROOT/usr/share/icons/hicolor/512x512/apps"
ICON_SRC="$BUNDLE_DIR/data/flutter_assets/assets/icon/app_icon.png"
[[ -f "$ICON_SRC" ]] || die "bundled icon missing: $ICON_SRC"
cp "$ICON_SRC" "$DEB_ROOT/usr/share/icons/hicolor/512x512/apps/musicbox.png"
cp "$ICON_SRC" "$PKG_ROOT/musicbox.png"
cp -a "$BUNDLE_DIR/musicbox" "$BUNDLE_DIR/lib" "$BUNDLE_DIR/data" "$DEB_ROOT/opt/musicbox/"
cp "$WORK_DIR/README.txt" "$DEB_ROOT/opt/musicbox/README.txt"

# Normalize permissions: dirs 0755, executables and .so libraries 0755, other files 0644.
find "$DEB_ROOT" -type d -exec chmod 0755 {} +
find "$DEB_ROOT" -type f -exec chmod 0644 {} +
chmod 0755 "$DEB_ROOT/opt/musicbox/musicbox"
find "$DEB_ROOT/opt/musicbox/lib" -name '*.so' -type f -exec chmod 0755 {} + 2>/dev/null || true
while IFS= read -r -d '' so; do chmod 0755 "$so"; done < <(find "$DEB_ROOT/opt/musicbox/lib" -name '*.so*' -type f -print0)

ln -s /opt/musicbox/musicbox "$DEB_ROOT/usr/bin/musicbox"

cat > "$DEB_ROOT/usr/share/applications/musicbox.desktop" <<'EOF'
[Desktop Entry]
Type=Application
Name=MusicBox
Comment=Музыкальный плеер MusicBox (Catppuccin)
Comment[ru]=Музыкальный плеер MusicBox (Catppuccin)
Comment[en]=Self-hosted MusicBox music player
Exec=musicbox
Icon=musicbox
Terminal=false
Categories=AudioVideo;Audio;Music;Player;
StartupWMClass=musicbox
EOF

# Debian version must not contain '-' unless revision is intended: convert '-' to '.' safely.
DEB_VERSION="$(printf '%s' "$VERSION" | tr '-' '.')"
cat > "$DEB_ROOT/DEBIAN/control" <<EOF
Package: ${PACKAGE_NAME}
Version: ${DEB_VERSION}
Section: sound
Priority: optional
Architecture: ${ARCH}
Depends: libgtk-3-0, libsecret-1-0, libegl1, libgles2, libmpv2 | libmpv1
Recommends: libgl1-mesa-dri, dbus
Maintainer: MusicBox contributors <noreply@users.noreply.github.com>
Homepage: https://github.com/${GITHUB_REPOSITORY:-musicbox/musicbox}
Description: MusicBox self-hosted music streaming client
 Cross-platform Flutter desktop client for MusicBox servers using libmpv
 (media_kit) audio engine and optional MPRIS media controls.
EOF

DEB_FILE="$OUTPUT_DIR/${PACKAGE_NAME}_${DEB_VERSION}_${ARCH}.deb"
dpkg-deb --root-owner-group --build "$DEB_ROOT" "$DEB_FILE.tmp"
mv "$DEB_FILE.tmp" "$DEB_FILE"

# Verify package structure and metadata.
dpkg-deb --info "$DEB_FILE" >/dev/null
DEB_CONTENTS="$(dpkg-deb --contents "$DEB_FILE")"
grep -q 'opt/musicbox/musicbox$' <<<"$DEB_CONTENTS" || die "deb missing /opt/musicbox/musicbox payload"

# Checksums for local verification (release job verifies and builds combined SHA256SUMS.txt).
(cd "$OUTPUT_DIR" && sha256sum "$(basename "$TARBALL")" > "$(basename "$TARBALL").sha256")
(cd "$OUTPUT_DIR" && sha256sum "$(basename "$DEB_FILE")" > "$(basename "$DEB_FILE").sha256")
(cd "$OUTPUT_DIR" && sha256sum -c "$(basename "$TARBALL").sha256" "$(basename "$DEB_FILE").sha256")

printf 'Linux release artifacts created:\n  %s\n  %s\n' "$TARBALL" "$DEB_FILE"

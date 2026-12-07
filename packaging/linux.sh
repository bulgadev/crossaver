#!/bin/sh
# Builds the Linux release files for one architecture into OUT:
#   crossaver-VERSION-linux-ARCH.tar.gz          the agent, for any distro
#   crossaver_VERSION_ARCH.deb                   the agent, for Debian and Ubuntu
#   crossaver-server-VERSION-linux-ARCH.tar.gz   the server, for self-hosting without Docker
#
#   packaging/linux.sh VERSION ARCH OUT
#
# Needs Go, dpkg-deb and ImageMagick's convert. Run from the repository root.
set -eu
umask 022
VERSION=${1:?version}; ARCH=${2:?arch: amd64 or arm64}; OUT=${3:?output folder}
V=${VERSION#v}
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$OUT"
LDFLAGS="-s -w -X main.version=$VERSION"

GOOS=linux GOARCH=$ARCH CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o "$WORK/crossaver" ./cmd/crossaver
GOOS=linux GOARCH=$ARCH CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o "$WORK/crossaver-server" ./cmd/crossaver-server
convert packaging/icon-1024.png -resize 256x256 "$WORK/crossaver.png"

# Tarballs.
T="$WORK/crossaver-$V"
mkdir -p "$T"
cp "$WORK/crossaver" packaging/crossaver.desktop "$WORK/crossaver.png" LICENSE NOTICE README.md "$T/"
tar -C "$WORK" -czf "$OUT/crossaver-$V-linux-$ARCH.tar.gz" "crossaver-$V"
S="$WORK/crossaver-server-$V"
mkdir -p "$S"
cp "$WORK/crossaver-server" LICENSE NOTICE README.md "$S/"
tar -C "$WORK" -czf "$OUT/crossaver-server-$V-linux-$ARCH.tar.gz" "crossaver-server-$V"

# Debian package: the binary, a menu entry and its icon. Start at login
# stays a choice made in the tray, per user.
D="$WORK/deb"
mkdir -p "$D/DEBIAN" "$D/usr/bin" "$D/usr/share/applications" \
  "$D/usr/share/icons/hicolor/256x256/apps" "$D/usr/share/doc/crossaver"
install -m 0755 "$WORK/crossaver" "$D/usr/bin/crossaver"
install -m 0644 packaging/crossaver.desktop "$D/usr/share/applications/crossaver.desktop"
install -m 0644 "$WORK/crossaver.png" "$D/usr/share/icons/hicolor/256x256/apps/crossaver.png"
install -m 0644 LICENSE "$D/usr/share/doc/crossaver/copyright"
cat > "$D/DEBIAN/control" <<CONTROL
Package: crossaver
Version: $V
Architecture: $ARCH
Maintainer: crossaver <https://github.com/bulgadev/crossaver>
Section: games
Priority: optional
Homepage: https://github.com/bulgadev/crossaver
Description: keeps emulator saves in sync with your consoles
 The crossaver PC agent finds Eden, Ryujinx and Cemu saves and keeps
 them in sync with a crossaver server, and so with your Switch and
 Wii U. It runs in the tray.
CONTROL
dpkg-deb --root-owner-group --build "$D" "$OUT/crossaver_${V}_$ARCH.deb" >/dev/null

echo "built $(ls "$OUT")"

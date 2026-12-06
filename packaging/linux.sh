#!/bin/sh
# Builds the Linux release files for one architecture into OUT:
#   transaver-VERSION-linux-ARCH.tar.gz          the agent, for any distro
#   transaver_VERSION_ARCH.deb                   the agent, for Debian and Ubuntu
#   transaver-server-VERSION-linux-ARCH.tar.gz   the server, for self-hosting without Docker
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

GOOS=linux GOARCH=$ARCH CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o "$WORK/transaver" ./cmd/transaver
GOOS=linux GOARCH=$ARCH CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o "$WORK/transaver-server" ./cmd/transaver-server
convert packaging/icon-1024.png -resize 256x256 "$WORK/transaver.png"

# Tarballs.
T="$WORK/transaver-$V"
mkdir -p "$T"
cp "$WORK/transaver" packaging/transaver.desktop "$WORK/transaver.png" LICENSE NOTICE README.md "$T/"
tar -C "$WORK" -czf "$OUT/transaver-$V-linux-$ARCH.tar.gz" "transaver-$V"
S="$WORK/transaver-server-$V"
mkdir -p "$S"
cp "$WORK/transaver-server" LICENSE NOTICE README.md "$S/"
tar -C "$WORK" -czf "$OUT/transaver-server-$V-linux-$ARCH.tar.gz" "transaver-server-$V"

# Debian package: the binary, a menu entry and its icon. Start at login
# stays a choice made in the tray, per user.
D="$WORK/deb"
mkdir -p "$D/DEBIAN" "$D/usr/bin" "$D/usr/share/applications" \
  "$D/usr/share/icons/hicolor/256x256/apps" "$D/usr/share/doc/transaver"
install -m 0755 "$WORK/transaver" "$D/usr/bin/transaver"
install -m 0644 packaging/transaver.desktop "$D/usr/share/applications/transaver.desktop"
install -m 0644 "$WORK/transaver.png" "$D/usr/share/icons/hicolor/256x256/apps/transaver.png"
install -m 0644 LICENSE "$D/usr/share/doc/transaver/copyright"
cat > "$D/DEBIAN/control" <<CONTROL
Package: transaver
Version: $V
Architecture: $ARCH
Maintainer: transaver <https://github.com/bulgadev/transaver>
Section: games
Priority: optional
Homepage: https://github.com/bulgadev/transaver
Description: keeps emulator saves in sync with your consoles
 The transaver PC agent finds Eden, Ryujinx and Cemu saves and keeps
 them in sync with a transaver server, and so with your Switch and
 Wii U. It runs in the tray.
CONTROL
dpkg-deb --root-owner-group --build "$D" "$OUT/transaver_${V}_$ARCH.deb" >/dev/null

echo "built $(ls "$OUT")"

#!/bin/sh
# Builds the macOS release files into OUT, for Apple silicon and Intel in
# one (a universal binary):
#   transaver-VERSION-macos.dmg      transaver.app, the menu-bar agent
#   transaver-VERSION-macos.tar.gz   the bare program, for the command line
#
#   packaging/macos.sh VERSION OUT
#
# Runs on a Mac: the menu-bar icon needs cgo, so it can't be cross-built.
# Needs Go and the Xcode command line tools. Run from the repository root.
#
# The app is signed ad hoc, not with a Developer ID, and isn't notarized,
# so Gatekeeper asks before the first start (see docs/releasing.md).
set -eu
umask 022
VERSION=${1:?version}; OUT=${2:?output folder}
V=${VERSION#v}
NUM=$(echo "$V" | sed 's/[^0-9.].*//')
mkdir -p "$OUT"; OUT=$(cd "$OUT" && pwd)
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

LDFLAGS="-s -w -X main.version=$VERSION"
for arch in arm64 amd64; do
  CGO_ENABLED=1 GOOS=darwin GOARCH=$arch go build -trimpath -ldflags "$LDFLAGS" \
    -o "$WORK/transaver-$arch" ./cmd/transaver
done
lipo -create -output "$WORK/transaver" "$WORK/transaver-arm64" "$WORK/transaver-amd64"

# The icon, at every size Finder and the Dock ask for.
I="$WORK/transaver.iconset"
mkdir "$I"
for s in 16 32 128 256 512; do
  sips -z $s $s packaging/icon-1024.png --out "$I/icon_${s}x$s.png" >/dev/null
  sips -z $((s * 2)) $((s * 2)) packaging/icon-1024.png --out "$I/icon_${s}x$s@2x.png" >/dev/null
done

D="$WORK/dmg"
APP="$D/transaver.app"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp "$WORK/transaver" "$APP/Contents/MacOS/transaver"
iconutil -c icns -o "$APP/Contents/Resources/transaver.icns" "$I"
sed -e "s/@VERSION@/$V/" -e "s/@NUMVERSION@/$NUM/" packaging/macos-Info.plist > "$APP/Contents/Info.plist"
plutil -lint "$APP/Contents/Info.plist" >/dev/null
codesign --force --sign - "$APP"
ln -s /Applications "$D/Applications"
hdiutil create -quiet -volname transaver -srcfolder "$D" -ov -format UDZO "$OUT/transaver-$V-macos.dmg"

T="$WORK/transaver-$V"
mkdir "$T"
cp "$WORK/transaver" LICENSE NOTICE README.md "$T/"
tar -C "$WORK" -czf "$OUT/transaver-$V-macos.tar.gz" "transaver-$V"
echo "built transaver-$V-macos.dmg transaver-$V-macos.tar.gz"

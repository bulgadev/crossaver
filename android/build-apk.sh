#!/usr/bin/env bash
set -euo pipefail

# Builds the Go mobile core AAR via gomobile and assembles the Android APK.
# Usage: ./android/build-apk.sh [version] [output_dir]
#   version    defaults to $VERSION or "0.1.0-dev"
#   output_dir defaults to "android" (produces crossaver.apk, or crossaver-<ver>-android.apk when dist)

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

VERSION="${1:-${VERSION:-0.1.0-dev}}"
OUT_DIR="${2:-android}"
CLEAN_VER="${VERSION#v}"

# Derive a monotonic numeric versionCode from semver (major*10000 + minor*100 + patch), fallback 1.
VCODE=1
if [[ "$CLEAN_VER" =~ ^([0-9]+)\.([0-9]+)\.([0-9]+) ]]; then
  VCODE=$(( 10#${BASH_REMATCH[1]} * 10000 + 10#${BASH_REMATCH[2]} * 100 + 10#${BASH_REMATCH[3]} ))
  if (( VCODE < 1 )); then VCODE=1; fi
fi

mkdir -p android/app/libs "$OUT_DIR"

echo "==> Building crossaver-core.aar with gomobile..."
gomobile bind \
  -target=android \
  -androidapi 26 \
  -javapkg com.bulgaaw.crossaver.core \
  -ldflags "-s -w" \
  -o android/app/libs/crossaver-core.aar \
  ./mobile

echo "==> Building the root helper..."
# A plain executable, named like a library so Android installs it next to
# the app's native libraries, where su can run it.
for pair in arm64-v8a:arm64 armeabi-v7a:arm x86_64:amd64 x86:386; do
  abi="${pair%%:*}"; arch="${pair##*:}"
  mkdir -p "android/app/src/main/jniLibs/$abi"
  GOOS=linux GOARCH="$arch" GOARM=7 CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-s -w" \
    -o "android/app/src/main/jniLibs/$abi/libcrossaverroot.so" ./cmd/crossaver-root
done

echo "==> Assembling Android APK (version=${CLEAN_VER}, code=${VCODE})..."
gradle -p android --no-daemon assembleRelease \
  -PcrossaverVersion="$CLEAN_VER" \
  -PcrossaverVersionCode="$VCODE"

APK_SRC="android/app/build/outputs/apk/release/app-release.apk"
if [[ "$OUT_DIR" == "android" ]]; then
  cp "$APK_SRC" "$OUT_DIR/crossaver.apk"
  echo "==> Built $OUT_DIR/crossaver.apk"
else
  cp "$APK_SRC" "$OUT_DIR/crossaver-${CLEAN_VER}-android.apk"
  echo "==> Built $OUT_DIR/crossaver-${CLEAN_VER}-android.apk"
fi

if [[ -n "${HOST_UID:-}" && -n "${HOST_GID:-}" ]]; then
  chown -R "${HOST_UID}:${HOST_GID}" android/app/libs android/app/build android/.gradle "$OUT_DIR" 2>/dev/null || true
fi

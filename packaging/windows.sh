#!/bin/sh
# Builds the Windows release files into OUT:
#   crossaver-VERSION-windows-amd64-setup.exe   the installer
#   crossaver-VERSION-windows-amd64.zip         the same programs, unpacked
#
#   packaging/windows.sh VERSION OUT
#
# There are two programs: crossaver.exe, the command line, and
# crossaver-tray.exe, the same code built as a GUI program, so starting
# the tray (from the Start menu, or at login) opens no console window.
#
# Needs Go, x86_64-w64-mingw32-windres (Debian and Ubuntu:
# binutils-mingw-w64-x86-64), makensis (nsis), ImageMagick's convert,
# cpp, python3 and zip. Run from the repository root.
set -eu
umask 022
VERSION=${1:?version}; OUT=${2:?output folder}
V=${VERSION#v}
# Windows wants four numbers: 0.1.0-rc1 is 0.1.0.0.
# shellcheck disable=SC2046 # splitting into numbers is the point
set -- $(echo "$V" | sed 's/[^0-9.].*//' | tr . ' ') 0 0 0 0
NUM="$1.$2.$3.$4"; NUMC="$1,$2,$3,$4"
mkdir -p "$OUT"; OUT=$(cd "$OUT" && pwd)
WORK=$(mktemp -d)
SYSO=cmd/crossaver/rsrc_windows_amd64.syso
trap 'rm -rf "$WORK" "$SYSO"' EXIT

for s in 16 20 24 32 40 48 64 256; do
  convert packaging/icon-1024.png -resize "${s}x$s" "$WORK/icon-$s.png"
done
python3 packaging/mkico.py "$WORK/crossaver.ico" "$WORK"/icon-*.png

# The icon, version and manifest, as a resource object Go links in.
cp packaging/windows.manifest "$WORK/"
cat > "$WORK/crossaver.rc" <<RC
1 ICON "$WORK/crossaver.ico"
1 24 "$WORK/windows.manifest"
1 VERSIONINFO
FILEVERSION $NUMC
PRODUCTVERSION $NUMC
BEGIN
  BLOCK "StringFileInfo"
  BEGIN
    BLOCK "040904B0"
    BEGIN
      VALUE "CompanyName", "crossaver"
      VALUE "FileDescription", "crossaver"
      VALUE "FileVersion", "$V"
      VALUE "ProductName", "crossaver"
      VALUE "ProductVersion", "$V"
      VALUE "LegalCopyright", "Apache-2.0"
      VALUE "OriginalFilename", "crossaver.exe"
    END
  END
  BLOCK "VarFileInfo"
  BEGIN
    VALUE "Translation", 0x409, 1200
  END
END
RC
# The .rc needs no Windows headers, so the ordinary C preprocessor will do.
x86_64-w64-mingw32-windres --preprocessor=cpp -O coff -i "$WORK/crossaver.rc" -o "$SYSO"

LDFLAGS="-s -w -X main.version=$VERSION"
export GOOS=windows GOARCH=amd64 CGO_ENABLED=0
go build -trimpath -ldflags "$LDFLAGS" -o "$WORK/crossaver.exe" ./cmd/crossaver
go build -trimpath -ldflags "$LDFLAGS -H windowsgui" -o "$WORK/crossaver-tray.exe" ./cmd/crossaver
unset GOOS GOARCH

cp LICENSE "$WORK/LICENSE.txt"
cp NOTICE "$WORK/NOTICE.txt"
cp packaging/windows.nsi "$WORK/"
makensis -V2 -DVERSION="$V" -DNUMVERSION="$NUM" \
  -DOUTFILE="$OUT/crossaver-$V-windows-amd64-setup.exe" "$WORK/windows.nsi"

Z="$WORK/crossaver-$V"
mkdir "$Z"
cp "$WORK/crossaver.exe" "$WORK/crossaver-tray.exe" "$WORK/LICENSE.txt" "$WORK/NOTICE.txt" "$Z/"
(cd "$WORK" && zip -qr "$OUT/crossaver-$V-windows-amd64.zip" "crossaver-$V")
echo "built crossaver-$V-windows-amd64-setup.exe crossaver-$V-windows-amd64.zip"

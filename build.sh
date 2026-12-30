#!/bin/bash
# Compila el motor y la app a la vez y monta dist/WSP-MCP.app. El nombre y la versión salen de
# app/Info.plist. Uso: ./build.sh [release|debug]
# Con UPDATES=1 (lo pone scripts/release.sh) la app se actualiza sola desde GitHub.
set -euo pipefail
cd "$(dirname "$0")"
CONFIG=${1:-release}
info() { plutil -extract "$1" raw app/Info.plist; }
NAME="$(info CFBundleName)" VERSION="$(info CFBundleShortVersionString)" EXE="$(info CFBundleExecutable)"
FEED=https://github.com/taguirrer/wsp-mcp/releases/download/beta/appcast.xml
KEY=app/Resources/update-key.pub

mkdir -p build
(cd core && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X 'main.appName=$NAME' -X main.version=$VERSION" -o ../build/chats-mcp .) & core=$!
swift build -c "$CONFIG" --package-path app
wait $core
BIN="$(swift build -c "$CONFIG" --package-path app --show-bin-path)"

OUT=dist
[ "$CONFIG" = release ] || OUT=build
APP="$OUT/${NAME:?}.app"
rm -rf "./$OUT/${NAME:?}.app"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources" "$APP/Contents/Frameworks"
cp "$BIN/$EXE" build/chats-mcp "$APP/Contents/MacOS/"
cp app/Info.plist "$APP/Contents/Info.plist"
cp app/Resources/AppIcon.icns LICENSE "$APP/Contents/Resources/"
scripts/licencias.sh > "$APP/Contents/Resources/LICENCIAS.txt"
PLIST="$APP/Contents/Info.plist"
# La de pruebas es otra app para macOS: ni comparte ajustes con la instalada ni choca con ella.
[ "$CONFIG" = release ] || plutil -replace CFBundleIdentifier -string "$(info CFBundleIdentifier).test" "$PLIST"
if [ -n "${UPDATES:-}" ]; then
    plutil -insert SUFeedURL -string "${FEED_URL:-$FEED}" "$PLIST"
    plutil -insert SUPublicEDKey -string "$(tr -d '[:space:]' < "${UPDATE_PUB:-$KEY}")" "$PLIST"
    for k in SURequireSignedFeed SUVerifyUpdateBeforeExtraction SUEnableAutomaticChecks SUAutomaticallyUpdate; do
        plutil -insert $k -bool YES "$PLIST"
    done
    plutil -insert SUScheduledCheckInterval -integer 21600 "$PLIST"
fi

# Sparkle, sin las cabeceras, los servicios que solo usan las apps en sandbox ni la mitad de Intel.
S="$APP/Contents/Frameworks/Sparkle.framework"
rsync -a --exclude Headers --exclude PrivateHeaders --exclude Modules --exclude XPCServices "$BIN/Sparkle.framework" "$APP/Contents/Frameworks/"
for b in Sparkle Autoupdate Updater.app/Contents/MacOS/Updater; do
    lipo -thin arm64 "$S/Versions/B/$b" -output "$S/Versions/B/$b.arm64"
    mv "$S/Versions/B/$b.arm64" "$S/Versions/B/$b"
done
# Carpetas de este Mac que deja la compilación en el programa.
otool -l "$APP/Contents/MacOS/$EXE" | awk '$1 == "path" && $2 ~ /^\// && $2 !~ /^\/usr\/lib/ { print $2 }' | sort -u |
    while read -r p; do install_name_tool -delete_rpath "$p" "$APP/Contents/MacOS/$EXE" 2>/dev/null; done
[ "$CONFIG" != release ] || strip -S -x "$APP/Contents/MacOS/$EXE" 2>/dev/null
# SwiftPM anota como SDK la versión mínima, y macOS 26 daría a la app el aspecto antiguo.
vtool -set-build-version macos "$(info LSMinimumSystemVersion)" 26.0 -replace -output "$APP/Contents/MacOS/$EXE" "$APP/Contents/MacOS/$EXE" 2>/dev/null

# Con el certificado de scripts/make-cert.sh, macOS la reconoce como la misma app en cada versión.
ID="${SIGN_IDENTITY:-WSP-MCP Dev}"
if [ "$ID" != - ] && ! security find-certificate -c "$ID" >/dev/null 2>&1; then
    [ -z "${SIGN_IDENTITY:-}" ] || { echo "no está el certificado «$ID»" >&2; exit 1; }
    ID=-
fi
sign() { codesign --force --options runtime --timestamp=none -s "$ID" "$@"; }
sign "$S/Versions/B/Autoupdate" "$S/Versions/B/Updater.app" "$S"
sign "$APP/Contents/MacOS/chats-mcp"
sign --entitlements app/Resources/app.entitlements "$APP"
codesign --verify --strict --deep "$APP"
echo "Listo: $APP ($VERSION, firma: $ID)"

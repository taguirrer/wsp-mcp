#!/bin/bash
# Escribe appcast.xml junto a la imagen que anuncia, y firma los dos con la clave de actualizaciones.
# Uso: scripts/make-appcast.sh <app> <dmg>
#   La clave está en el llavero (docs/beta.md dice cómo se crea) o en el archivo UPDATE_KEY_FILE.
#   DOWNLOAD_URL: la carpeta donde estará la imagen, si no es la de GitHub.
set -euo pipefail
APP="$1" DMG="$2"
info() { plutil -extract "$1" raw "$APP/Contents/Info.plist"; }
VERSION="$(info CFBundleShortVersionString)" NAME="$(info CFBundleName)"
PAGE="https://github.com/taguirrer/wsp-mcp/releases"
APPCAST="$(dirname "$DMG")/appcast.xml"
SIGN="$(find "$(dirname "$0")/../app/.build/artifacts" -path '*/Sparkle/bin/sign_update' | head -1)"
[ -x "$SIGN" ] || { echo "falta sign_update: compila antes la app" >&2; exit 1; }
if [ -n "${UPDATE_KEY_FILE:-}" ]; then KEY=(--ed-key-file "$UPDATE_KEY_FILE"); else KEY=(--account wsp-mcp); fi

SIGNATURE="$("$SIGN" "${KEY[@]}" "$DMG")" # sparkle:edSignature="…" length="…"
# Con otra clave, las copias instaladas nunca aceptarían esta versión.
swift "$(dirname "$0")/check-update-signature.swift" "$DMG" "$("$SIGN" "${KEY[@]}" -p "$DMG")" "$(info SUPublicEDKey)" ||
    { echo "la clave no es la pareja de la que lleva la app" >&2; exit 1; }
cat > "$APPCAST" <<XML
<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle">
    <channel>
        <title>$NAME</title>
        <item>
            <title>$NAME $VERSION</title>
            <pubDate>$(LC_ALL=C date -u '+%a, %d %b %Y %H:%M:%S +0000')</pubDate>
            <link>$PAGE/tag/beta</link>
            <sparkle:fullReleaseNotesLink>$PAGE</sparkle:fullReleaseNotesLink>
            <sparkle:version>$(info CFBundleVersion)</sparkle:version>
            <sparkle:shortVersionString>$VERSION</sparkle:shortVersionString>
            <sparkle:minimumSystemVersion>$(info LSMinimumSystemVersion)</sparkle:minimumSystemVersion>
            <enclosure url="${DOWNLOAD_URL:-$PAGE/download/beta}/$(basename "$DMG")" type="application/octet-stream" $SIGNATURE/>
        </item>
    </channel>
</rss>
XML
"$SIGN" "${KEY[@]}" "$APPCAST" >/dev/null
echo "escrito $APPCAST"

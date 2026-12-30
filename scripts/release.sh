#!/bin/bash
# Prepara la beta que descargan los demás: pasa las pruebas, compila, firma y deja en dist/ el
# instalador, su SHA-256 y el appcast.xml que la anuncia. No publica nada: ver docs/beta.md.
# La versión es la de app/Info.plist; hay que subir también CFBundleVersion, que las distingue.
# Uso: scripts/release.sh [--test]
#   --test  para probarlo todo aquí: admite cambios sin guardar, firma sin certificado y no escribe
#           appcast.xml salvo que se indique UPDATE_KEY_FILE.
set -euo pipefail
cd "$(dirname "$0")/.."
stop() { echo "release: $1" >&2; exit 1; }
TEST=""
case "${1:-}" in --test) TEST=1 ;; "") ;; *) stop "solo admite --test" ;; esac
info() { plutil -extract "$1" raw app/Info.plist; }
NAME="$(info CFBundleName)" VERSION="$(info CFBundleShortVersionString)"
APP="dist/$NAME.app" DMG="dist/$NAME-$VERSION.dmg"
PUB="${UPDATE_PUB:-app/Resources/update-key.pub}"
if [ -z "$TEST" ]; then
    [ -z "$(git status --porcelain)" ] || stop "hay cambios sin guardar"
    [ -f "$PUB" ] || stop "falta $PUB: esta versión no se podría actualizar nunca (docs/beta.md)"
    export SIGN_IDENTITY="${SIGN_IDENTITY:-WSP-MCP Dev}"
    security find-certificate -c "$SIGN_IDENTITY" >/dev/null 2>&1 || stop "falta el certificado: scripts/make-cert.sh"
fi

echo "1/4 Pruebas"
(cd core && go vet ./... && go test -race ./...)
echo "2/4 La app"
if [ -f "$PUB" ]; then UPDATES=1 ./build.sh; else ./build.sh; fi
if grep -rqaF "$HOME" "$APP"; then stop "algo en la app nombra una carpeta de este Mac"; fi
echo "3/4 El instalador"
scripts/make-dmg.sh "$APP" "$DMG"
if [ -z "$TEST" ] || [ -n "${UPDATE_KEY_FILE:-}" ]; then scripts/make-appcast.sh "$APP" "$DMG"; fi
echo "4/4 Comprobación"
hdiutil verify -quiet "$DMG"
(cd dist && shasum -a 256 "$(basename "$DMG")" | tee "$(basename "$DMG").sha256")
echo "Listo: $DMG ($(($(stat -f %z "$DMG") / 1000000)) MB)"

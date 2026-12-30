#!/bin/bash
# Monta la imagen de disco en la que se descarga la app, con un enlace a Aplicaciones.
# Uso: scripts/make-dmg.sh <app> <salida.dmg>
#      scripts/make-dmg.sh --layout <app>   vuelve a dibujar el fondo y a colocar los iconos, en
#          app/Resources/dmg. Solo tras cambiar el nombre o el dibujo; necesita uv, que baja dmgbuild.
set -euo pipefail
cd "$(dirname "$0")/.."
LAYOUT=app/Resources/dmg
NAME="$(plutil -extract CFBundleName raw app/Info.plist)"
WORK="$(mktemp -d)"
trap 'rm -rf "${WORK:?}"' EXIT

if [ "$1" = --layout ]; then
    mkdir -p "$LAYOUT"
    swift scripts/make-dmg-background.swift "$WORK" "$NAME"
    tiffutil -cathidpicheck "$WORK/background.png" "$WORK/background@2x.png" -out "$LAYOUT/background.tiff" 2>/dev/null
    cat > "$WORK/settings.py" <<PY
files = ["$2"]
symlinks = {"Applications": "/Applications"}
background = "$LAYOUT/background.tiff"
window_rect = ((200, 200), (660, 420))
default_view = "icon-view"
icon_size = 128
text_size = 13
icon_locations = {"$NAME.app": (180, 200), "Applications": (480, 200)}
PY
    uv run --quiet --no-project --with dmgbuild==2.0.0 dmgbuild -s "$WORK/settings.py" "$NAME" "$WORK/layout.dmg" >/dev/null
    hdiutil attach -quiet -nobrowse -readonly -mountpoint "$WORK/volume" "$WORK/layout.dmg"
    cp "$WORK/volume/.DS_Store" "$LAYOUT/DS_Store"
    hdiutil detach -quiet "$WORK/volume"
    echo "escrito $LAYOUT"
    exit 0
fi

mkdir "$WORK/dmg"
ditto "$1" "$WORK/dmg/$NAME.app"
ln -s /Applications "$WORK/dmg/Applications"
cp "$LAYOUT/background.tiff" "$WORK/dmg/.background.tiff" # los nombres que espera DS_Store
cp "$LAYOUT/DS_Store" "$WORK/dmg/.DS_Store"
hdiutil create -quiet -ov -volname "$NAME" -srcfolder "$WORK/dmg" -fs HFS+ -format ULMO "$2"

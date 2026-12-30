#!/bin/bash
# Escribe las licencias de todo lo que va dentro de la app. Lo usa build.sh, después de compilar.
set -euo pipefail
cd "$(dirname "$0")/.."
cat <<TXT
$(plutil -extract CFBundleName raw app/Info.plist) es software libre, con licencia GNU GPL 3.0 (archivo LICENSE).
Su código: https://github.com/taguirrer/wsp-mcp

No está afiliado a WhatsApp ni a Meta. WhatsApp es una marca de WhatsApp LLC.

Incluye el software siguiente. El código de cada pieza está en la dirección y la versión que se indican.
TXT
piece() { # nombre, archivos
    printf '\n\n%s\n%s\n' "$(printf '=%.0s' {1..80})" "$1"
    shift
    for f in "$@"; do printf '\n%s\n\n' "--- $(basename "$f") ---"; cat "$f"; done
}
SPARKLE="$(find "$PWD/app/.build/artifacts" -path '*/Sparkle/LICENSE' | head -1)"
[ -n "$SPARKLE" ] || { echo "falta la licencia de Sparkle: compila antes la app" >&2; exit 1; }
cd core
GO="$(go env GOROOT)/LICENSE"
[ -f "$GO" ] || GO="$(go env GOROOT)/../LICENSE" # la de Homebrew
piece "Go $(go env GOVERSION) · https://go.dev" "$GO"
go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' . | sort -u |
while read -r path version dir; do
    [ -n "$path" ] || continue
    files=()
    while IFS= read -r f; do files+=("$f"); done < <(find "$dir" -maxdepth 1 -type f \( -iname 'LICEN[SC]E*' -o -iname 'COPYING*' -o -iname 'NOTICE*' \) | sort)
    [ ${#files[@]} -gt 0 ] || { echo "$path no trae su licencia" >&2; exit 1; }
    piece "$path $version · https://$path" "${files[@]}"
done
piece "Sparkle · https://github.com/sparkle-project/Sparkle" "$SPARKLE"

#!/bin/bash
# Crea en tu llavero el certificado con el que build.sh firma la app. Con él, macOS la reconoce como
# la misma en cada versión y no vuelve a pedir los permisos. Solo sirve para eso: nadie más se fía de él.
# Uso: scripts/make-cert.sh      Nombre: $SIGN_IDENTITY (de serie, «WSP-MCP Dev»)
#                                Llavero: $KEYCHAIN (de serie, el de inicio de sesión)
set -euo pipefail
IDENTITY="${SIGN_IDENTITY:-WSP-MCP Dev}"
KEYCHAIN="${KEYCHAIN:-$HOME/Library/Keychains/login.keychain-db}"
if security find-certificate -c "$IDENTITY" "$KEYCHAIN" >/dev/null 2>&1; then
    echo "«$IDENTITY» ya está en el llavero"
    exit 0
fi
WORK="$(mktemp -d)"
trap 'rm -rf "${WORK:?}"' EXIT
cat > "$WORK/cert.cnf" <<CNF
[req]
distinguished_name = dn
x509_extensions = ext
prompt = no
[dn]
CN = $IDENTITY
[ext]
basicConstraints = critical, CA:false
keyUsage = critical, digitalSignature
extendedKeyUsage = critical, codeSigning
CNF
# El openssl del sistema escribe un PKCS#12 que el llavero sabe leer. La contraseña solo protege
# el archivo de camino.
PASS="$(/usr/bin/openssl rand -hex 16)"
/usr/bin/openssl req -x509 -newkey rsa:2048 -nodes -days 3650 -config "$WORK/cert.cnf" \
    -keyout "$WORK/key.pem" -out "$WORK/cert.pem" 2>/dev/null
/usr/bin/openssl pkcs12 -export -inkey "$WORK/key.pem" -in "$WORK/cert.pem" -name "$IDENTITY" \
    -out "$WORK/dev.p12" -passout "pass:$PASS"
# -x: la clave no se puede volver a sacar. -T: codesign la usa sin preguntar cada vez.
security import "$WORK/dev.p12" -k "$KEYCHAIN" -P "$PASS" -x -T /usr/bin/codesign >/dev/null
echo "creado «$IDENTITY»"

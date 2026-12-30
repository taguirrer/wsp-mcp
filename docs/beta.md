# La beta

Se reparte firmada con un certificado propio y sin pasar por Apple: macOS la bloquea la primera vez y cada persona la permite a mano.
Después se actualiza sola. Todas las betas comparten una publicación de GitHub, `beta`, marcada como *pre-release*.

**El repositorio tiene que ser público**: las copias instaladas leen ahí `appcast.xml` sin cuenta, y la GPL obliga a ofrecer el código a quien reciba la app.

## Una sola vez, en el Mac que las hace

El certificado, que se queda en el llavero:

```bash
scripts/make-cert.sh
```

La clave que firma las actualizaciones (antes, `./build.sh`, que descarga Sparkle). La primera orden guarda la privada en el llavero y la segunda escribe la pública, que va en el repositorio:

```bash
$(find app/.build/artifacts -path '*/Sparkle/bin/generate_keys' | head -1) --account wsp-mcp
```

```bash
$(find app/.build/artifacts -path '*/Sparkle/bin/generate_keys' | head -1) --account wsp-mcp -p > app/Resources/update-key.pub
```

Guarda una copia de la privada (`--account wsp-mcp -x <archivo>`) en un sitio seguro, fuera del repositorio. **Si se pierde, nadie podrá actualizar**; y quien la tenga puede firmar una versión por ti.

## Cada beta

1. En `app/Info.plist`, sube `CFBundleShortVersionString` y `CFBundleVersion`. Si trae algo que contar, añádelo a `Release.all`, en `app/Sources/App/News.swift`: quien se actualice lo verá una vez. Guarda el cambio en `main`.
2. `scripts/release.sh` deja en `dist/` el instalador y `appcast.xml`. No publica nada. Prueba el instalador.
3. La primera vez, crea la publicación:

```bash
gh release create beta --prerelease --target main --title "WSP-MCP beta" --notes "Apple no la ha comprobado: cómo abrirla está en el README."
```

4. Sube el instalador y, al final, la lista. **Lo último actualiza a todo el mundo**, sin preguntar: cada copia mira cada seis horas.

```bash
gh release upload beta dist/WSP-MCP-*.dmg dist/WSP-MCP-*.dmg.sha256
```

```bash
gh release upload beta dist/appcast.xml --clobber
```

`dist/` puede tener instaladores de otras versiones: sube solo el nuevo.

## Si se cambia el nombre

Está en `CFBundleName`, en `app/Info.plist`. El identificador y la carpeta de datos no lo llevan, así que no hay que mover nada. Después, `scripts/make-dmg.sh --layout dist/<nombre>.app` vuelve a dibujar el instalador.

# WSP-MCP

**Tu WhatsApp, con todo el contexto para tu IA.** WSP-MCP conecta tus chats con Claude, ChatGPT o cualquier app con MCP, y le cuenta
con quién está hablando: quién es cada persona, qué relación tenéis, de qué habláis y cómo le escribes tú.

- **Conoce a tu gente.** Crea sola una ficha de cada contacto a partir de tus chats, con un modelo de lenguaje que funciona en tu Mac.
- **Responde como tú.** Tu IA recibe esa ficha junto a la conversación, así que ya parte con contexto y con tu forma de escribir a cada uno.
- **Sabe a qué número escribir.** Conecta varios WhatsApp, como el personal y el del trabajo: si alguien tiene más de un número, la ficha dice cuál toca desde cada cuenta.
- **Mejora con el uso.** Tu IA anota lo que aprende de cada persona y tú puedes añadir tus notas.
- **Sigue la conversación.** Puede preguntar algo, esperar la respuesta y continuar con lo que le pediste.
- **Tú das el visto bueno.** Cada mensaje se te enseña antes de salir, en el Mac o en el móvil, y puedes dejar que en algunos chats salga directamente.

El contexto se guarda en tu Mac y es tuyo. Es software libre y sin ánimo de lucro.

## Instalarla

Hace falta un Mac con chip de Apple y macOS 14.2 o posterior. Lo único que pide más es el modelo de lenguaje que lee los chats en tu Mac:
macOS 26 con Apple Intelligence. Sin él, las fichas se crean igual con el historial y lo que anote tu IA, pero sin deducir solas la relación ni los temas.

1. Descarga el archivo `.dmg` de [la beta](https://github.com/taguirrer/wsp-mcp/releases/tag/beta), ábrelo y arrastra WSP-MCP a Aplicaciones.
2. Ábrela. Apple no la ha comprobado, así que macOS la bloquea la primera vez: cierra el aviso y ve a Ajustes del Sistema › Privacidad y seguridad › «Abrir igualmente».
3. Vincula tu WhatsApp con el código QR y, en «Asistentes», conecta el tuyo.

> [!NOTE]
> WSP-MCP es un proyecto independiente, sin relación con WhatsApp ni con Meta. WhatsApp no permite apps de terceros y podría bloquear
> la cuenta con la que la uses: no la uses para envíos masivos ni con una cuenta que no te puedas permitir perder.

Se abre al iniciar sesión y se actualiza sola; las dos cosas se quitan con clic derecho en el icono. Tras actualizarse enseña una vez las
novedades, que también están en ese menú. La 0.7 se llamaba Local WhatsApp MCP: ciérrala antes de abrir esta, que se queda con sus cuentas,
sus ajustes y su conexión con Claude o ChatGPT, y luego bórrala.

## Dónde está cada cosa

- **Los mensajes y las fichas se guardan solo en tu Mac**, sin cifrar aparte: los protegen tu usuario y FileVault, si lo tienes activado.
- **Tu IA recibe lo que consulta**: los mensajes que lee, los nombres y las fichas van a la empresa que la ofrece, con sus condiciones. En cada cuenta puedes elegir qué chats ve.
- **La app solo se conecta a WhatsApp y a GitHub**, para buscar actualizaciones. No hay servidores propios ni estadísticas.
- Los mensajes de otras personas también son suyos: piensa qué chats compartes.

## Cómo funciona

No es un cliente de WhatsApp: la app vincula cuentas, prepara el contexto y te enseña lo que se va a enviar.

- `core/`: motor en Go con [whatsmeow](https://github.com/tulir/whatsmeow). Sesiones, copia local de mensajes y 14 herramientas MCP.
- `app/`: icono de la barra de menús en Swift (macOS 14.2 o posterior; el cristal y el modelo de lenguaje, desde macOS 26). El diseño sigue el de Musita.
- `./build.sh` monta `dist/WSP-MCP.app`. Las pruebas: `cd core && go test -race ./...`

## Conectarlo

En la app, **Asistentes → Conectar** y reinicia el asistente. Se añade a su configuración, sin tocar lo demás, y se quita igual:

- **Claude**: `claude_desktop_config.json`. Para Claude Code, la app da el comando.
- **ChatGPT**: `~/.codex/config.toml`, que comparten la app de Mac y Codex. Si lo añades a mano, pon también `tool_timeout_sec = 90000`:
  ChatGPT corta las llamadas a los 60 segundos, y una aprobación puede tardar 15 minutos y `wait_for_reply`, 24 horas.
  **Si un chat no lo ve, úsalo en Codex**, en el menú de arriba a la izquierda. ChatGPT arranca el servidor, pero no en todos los chats le da sus
  herramientas al modelo; les pasa también a [otros servidores locales](https://github.com/openai/codex/issues/38162). Si tu ChatGPT aún separa
  «Chat» y «Work», en «Chat» no aparece y en «Work» sí; si ahí tampoco sale, prueba fuera de un proyecto.
- **Otra app con MCP**: la app copia la configuración en el formato que usan casi todas.

Las webs y las apps móviles de ChatGPT y Claude no pueden arrancar programas en tu Mac, así que ahí no funciona. Cada aprobación dice
qué asistente la pide. ChatGPT puede pedir además su propio permiso antes de usar una herramienta que envía.

El asistente ejecuta `chats-mcp bridge`, que se conecta a la app por un socket que solo puede abrir tu usuario. No hay puertos de red.
Si la app se cierra o se actualiza, el puente la reabre y se reconecta con la siguiente petición.

Los datos están en `~/Library/Application Support/chats-mcp`: `accounts.json` y una carpeta por cuenta en `accounts/`,
con su sesión, sus mensajes y sus permisos. Las herramientas leen de todas las cuentas y dicen de cuál es cada cosa. Para enviar,
si el chat no está en una sola cuenta, hay que indicar cuál (`account`).

En cada cuenta se elige a quién escribe la IA sin preguntar: a nadie (de serie), a unos chats o a todos. Los archivos se autorizan
aparte, lo enviado así se enseña unos segundos en el Mac y, tras 20 envíos en 10 minutos, vuelve a preguntar. El asistente solo
puede ampliarlo si apruebas el cambio, pero otro programa con acceso a tus archivos, como un agente con Terminal, sí podría tocar la base de datos.

`people.db` guarda las fichas, comunes a todas las cuentas. Se crean y se completan solas ("Rellenar solas", en Contactos) de tres
fuentes: el historial (quién es cada número, cuál se usa desde cada cuenta, cómo le escribe el usuario), el modelo de lenguaje de
macOS, sin red (solo elige una relación de una lista y propone temas, que el motor comprueba en los mensajes; quien escribe con el
usuario en un grupo de trabajo cuenta como del trabajo), y el asistente, con
`save_contact`. Nada de eso pisa lo que escribe el usuario ni toca el permiso de envío. Se pregunta antes de añadir un número con
el que nunca se ha hablado, o cualquiera a una ficha que permita enviar sin preguntar. Una ficha borrada no vuelve a crearse.

`wait_for_reply` deja una llamada abierta (24 horas como mucho) hasta que contesten en un chat y pasen 45 segundos sin más mensajes.
Claude Code la pasa a segundo plano y retoma el trabajo cuando termina; ChatGPT mantiene el turno abierto. La sesión tiene que seguir abierta y el Mac, despierto. Las
esperas se ven y se cancelan en la app. Si la app se reinicia, el puente las repite sin perder lo que llegó mientras tanto. Durante la
hora siguiente a una respuesta, esa conexión pide aprobación para cada envío aunque el chat permita enviar sin preguntar.

Si también tienes [Musita](https://github.com/taguirrer/musita), los audios y las notas de voz salen ya transcritos en `read_messages`,
`download_media` y `wait_for_reply`. No hay que configurar nada ni conectar Musita al asistente: WSP-MCP usa su servidor MCP, que trabaja con
Musita cerrada. El audio no sale del Mac; el texto llega al asistente, como el de cualquier mensaje. Se transcriben al leerlos, hasta 20 por
lectura, y una sola vez: después también los encuentra `search_messages`, y el texto se borra con el mensaje.

`mark_chat` marca un chat como leído o no leído, también en el móvil. No pide aprobación, porque no envía ningún mensaje.

`app_settings` dice la versión instalada y los ajustes, `change_settings` los cambia y `check_updates` busca una versión nueva y, si se lo
pides, la instala. Se aprueba antes, en el mismo aviso que los envíos, lo que da más permisos a la IA (ver más chats, enviar sin preguntar,
aprobar desde el móvil), cambiar el nombre de una cuenta y quitar las actualizaciones automáticas; lo demás se cambia al momento. Durante
la hora siguiente a una respuesta de `wait_for_reply` se pregunta todo. Vincular y desvincular cuentas, conectar asistentes y el permiso de
cada ficha se cambian solo en la app.

Con «Aprobar desde el móvil», si no hay nadie delante del Mac la pregunta llega también a tu propio chat de WhatsApp. Se contesta
con sí o no, o con 👍 o 👎, y solo vale lo escrito desde el teléfono de esa cuenta.

Los errores, y cuándo se conecta o se va cada asistente, se apuntan en `~/Library/Logs/WSP-MCP.log` (clic derecho en el icono ›
Mostrar el registro de errores): sin mensajes ni nombres de contactos, y con los teléfonos tapados. Si el motor se para, se reinicia solo; tras cinco intentos seguidos lo
sigue intentando cada cinco minutos, o al momento con «Reintentar».

Para probar sin WhatsApp: `open -n dist/WSP-MCP.app --args -demo -data /tmp/wsp-mcp-demo`

Si WhatsApp deja de conectar, suele bastar con actualizar whatsmeow:
`cd core && go get go.mau.fi/whatsmeow@latest && go mod tidy && cd .. && ./build.sh`

El nombre y la versión están solo en `app/Info.plist`. Cómo se prepara una beta: [docs/beta.md](docs/beta.md).

## Licencia

[GNU GPL 3.0](LICENSE). La app lleva dentro las licencias de lo que usa, en `Contents/Resources/LICENCIAS.txt`; las escribe
`scripts/licencias.sh`. WhatsApp es una marca de WhatsApp LLC.

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Ajustes, versión y actualizaciones desde el asistente. Lo que da más permisos a la IA, o podría
// engañar al usuario o dejarlo sin protección, no se cambia sin que él lo apruebe; quitar permisos,
// sí. Vincular o desvincular cuentas y el permiso de cada ficha siguen siendo solo de la app.

// appInfo es lo que solo sabe la app de macOS.
type appInfo struct {
	Version string `json:"version"`
	Build   string `json:"build"`
	Updates bool   `json:"updates"` // si esta copia se puede actualizar
	Auto    bool   `json:"auto_update"`
	Login   bool   `json:"open_at_login"`
	Phone   bool   `json:"approve_from_phone"`
	State   string `json:"state"` // cómo está la actualización
	New     string `json:"new"`   // la versión nueva, si la hay
}

type settingsArgs struct {
	Login     *bool    `json:"open_at_login,omitempty" jsonschema:"abrir la app al iniciar sesión en el Mac"`
	Update    *bool    `json:"auto_update,omitempty" jsonschema:"actualizar la app automáticamente"`
	Phone     *bool    `json:"approve_from_phone,omitempty" jsonschema:"preguntar también en el chat de WhatsApp del usuario cuando no está en el Mac"`
	Contacts  *bool    `json:"auto_contacts,omitempty" jsonschema:"crear y completar solas las fichas de los contactos"`
	Account   string   `json:"account,omitempty" jsonschema:"nombre o teléfono de la cuenta a la que se aplica lo que sigue; obligatorio si hay varias"`
	Name      string   `json:"account_name,omitempty" jsonschema:"nombre nuevo de la cuenta"`
	Access    string   `json:"chat_access,omitempty" jsonschema:"qué chats ve la IA: all (todos) o list (solo los elegidos)"`
	Allow     []string `json:"allow_chats,omitempty" jsonschema:"con chat_access=list, chats que la IA pasa a ver: identificador, teléfono o nombre exacto"`
	Hide      []string `json:"hide_chats,omitempty" jsonschema:"con chat_access=list, chats que la IA deja de ver"`
	Trust     string   `json:"send_without_asking,omitempty" jsonschema:"a quién se envía sin preguntar: off (a nadie), list (a los chats elegidos) o all (a todos)"`
	Files     *bool    `json:"files_without_asking,omitempty" jsonschema:"si lo que se envía sin preguntar incluye fotos y archivos"`
	TrustChat []string `json:"no_ask_chats,omitempty" jsonschema:"con send_without_asking=list, chats a los que se pasa a enviar sin preguntar"`
	AskChat   []string `json:"ask_chats,omitempty" jsonschema:"con send_without_asking=list, chats en los que se vuelve a preguntar"`
}

type updateArgs struct {
	Install bool `json:"install,omitempty" jsonschema:"si hay una versión nueva, instalarla y reiniciar la app; solo si lo pide el usuario"`
}

// askApp pide algo a la app de macOS.
func (h *Hub) askApp(ctx context.Context, do string, more map[string]any, timeout time.Duration) (appInfo, error) {
	msg := map[string]any{"ev": "app", "do": do}
	for k, v := range more {
		msg[k] = v
	}
	r, err := h.ask(ctx, newID(), msg, timeout)
	switch {
	case errors.Is(err, errTimeout):
		return appInfo{}, errors.New(appName + " no ha contestado a tiempo")
	case err != nil:
		return appInfo{}, err
	case !r.OK:
		return appInfo{}, errors.New(r.Error)
	case r.App == nil:
		return appInfo{}, errors.New(appName + " ha contestado algo que no se entiende")
	}
	return *r.App, nil
}

func yesNo(b bool) string {
	if b {
		return "sí"
	}
	return "no"
}

var accessNames = map[bool]string{true: "todos los chats", false: "solo los elegidos"}
var trustNames = map[string]string{trustNone: "a nadie", trustList: "a los chats elegidos", trustAll: "a todos los chats"}
var trustRank = map[string]int{trustNone: 0, trustList: 1, trustAll: 2}

// MARK: consultar

func (h *Hub) toolSettings(ctx context.Context, _ noArgs) (*mcp.CallToolResult, error) {
	i, err := h.askApp(ctx, "info", nil, 10*time.Second)
	if err != nil {
		return nil, err
	}
	var b, chosen strings.Builder
	fmt.Fprintf(&b, "%s %s (%s)\n", appName, i.Version, i.Build)
	switch {
	case !i.Updates:
		b.WriteString("Esta copia se ha compilado a mano y no se actualiza sola.\n")
	case i.New != "":
		fmt.Fprintf(&b, "La versión %s está descargada, lista para instalar.\n", i.New)
	}
	if i.Updates {
		fmt.Fprintf(&b, "auto_update: %s\n", yesNo(i.Auto))
	}
	fmt.Fprintf(&b, "open_at_login: %s\napprove_from_phone: %s\nauto_contacts: %s\n", yesNo(i.Login), yesNo(i.Phone), yesNo(h.auto()))
	for _, a := range h.linked() {
		all, t := a.store.AllowAll(), a.store.Trust()
		access := "list"
		if all {
			access = "all"
		}
		fmt.Fprintf(&b, "\nCuenta «%s» · %s\nchat_access: %s (%s)\nsend_without_asking: %s (%s)\nfiles_without_asking: %s\n",
			a.title(), a.number(), access, accessNames[all], t.Mode, trustNames[t.Mode], yesNo(t.Files))
		cs, err := a.store.ListChats("", false, -1) // solo los que la IA puede ver
		if err != nil {
			return nil, err
		}
		if !all {
			listChosen(&chosen, "La IA ve, en «"+a.title()+"»", cs)
		}
		if t.Mode == trustList {
			listChosen(&chosen, "Sin preguntar, en «"+a.title()+"»", slices.DeleteFunc(cs, func(c Chat) bool { return !c.Trusted }))
		}
	}
	r := text(b.String())
	if chosen.Len() > 0 { // los nombres de los grupos los ponen otras personas
		r.Content = append(r.Content, untrusted(chosen.String()).Content...)
	}
	return r, nil
}

func listChosen(b *strings.Builder, title string, cs []Chat) {
	const most = 100
	fmt.Fprintf(b, "%s (%d):\n", title, len(cs))
	for _, c := range cs[:min(len(cs), most)] {
		fmt.Fprintf(b, "- %s · chat=%s\n", oneLine(c.Name), c.JID)
	}
	if len(cs) > most {
		b.WriteString("- …\n")
	}
}

// MARK: cambiar

// change es un cambio que falta por hacer.
type change struct {
	text string // cómo se cuenta
	more string // lo que solo se le enseña al usuario: puede nombrar chats que la IA no ve
	ask  bool   // necesita su aprobación
	do   func(context.Context) error
}

// pickChats busca cada chat por identificador, teléfono o nombre exacto.
func (a *Account) pickChats(ctx context.Context, from []Chat, asked []string) ([]Chat, bool) {
	var out []Chat
	for _, s := range asked {
		jid := ""
		if j, err := a.chatID(ctx, s); err == nil {
			jid = j.String()
		}
		var found []Chat
		for _, c := range from {
			if c.JID == jid || jid == "" && fold(oneLine(c.Name)) == fold(oneLine(s)) {
				found = append(found, c)
			}
		}
		if len(found) != 1 {
			return nil, false
		}
		if !slices.ContainsFunc(out, func(c Chat) bool { return c.JID == found[0].JID }) {
			out = append(out, found[0])
		}
	}
	return out, true
}

func chatNames(cs []Chat) string {
	var out []string
	for _, c := range cs {
		n := "«" + oneLine(c.Name) + "»"
		if p := prettyJID(c.JID); !c.IsGroup && p != c.Name {
			n += " (" + p + ")"
		}
		out = append(out, n)
	}
	return strings.Join(out, ", ")
}

func ids(cs []Chat) (out []string) {
	for _, c := range cs {
		out = append(out, c.JID)
	}
	return
}

// planApp son los cambios que valen para toda la app.
func (h *Hub) planApp(in settingsArgs, i appInfo) (out []change, err error) {
	flip := func(key, name string, now bool, want *bool, ask func(bool) bool) {
		if want == nil || *want == now {
			return
		}
		v := *want
		out = append(out, change{text: fmt.Sprintf("%s: %s → %s", name, yesNo(now), yesNo(v)), ask: ask(v), do: func(ctx context.Context) error {
			_, err := h.askApp(ctx, "set", map[string]any{"key": key, "on": v}, 10*time.Second)
			return err
		}})
	}
	if in.Update != nil && !i.Updates {
		return nil, errors.New("esta copia se ha compilado a mano y no se actualiza sola")
	}
	flip("open_at_login", "Abrir al iniciar sesión", i.Login, in.Login, func(bool) bool { return false })
	flip("auto_update", "Actualizar automáticamente", i.Auto, in.Update, func(on bool) bool { return !on })
	flip("approve_from_phone", "Aprobar desde el móvil", i.Phone, in.Phone, func(on bool) bool { return on })
	if now := h.auto(); in.Contacts != nil && *in.Contacts != now {
		v := *in.Contacts
		out = append(out, change{text: fmt.Sprintf("Rellenar solas las fichas: %s → %s", yesNo(now), yesNo(v)), do: func(context.Context) error { return h.setAuto(v) }})
	}
	return out, nil
}

// planAccount son los de una cuenta.
func (h *Hub) planAccount(ctx context.Context, a *Account, in settingsArgs) (out []change, warn string, err error) {
	all, t := a.store.AllowAll(), a.store.Trust()
	toAll, mode := all, t.Mode
	switch in.Access {
	case "":
	case "all", "list":
		toAll = in.Access == "all"
	default:
		return nil, "", errors.New("chat_access tiene que ser all o list")
	}
	if in.Trust != "" {
		if _, ok := trustRank[in.Trust]; !ok {
			return nil, "", errors.New("send_without_asking tiene que ser off, list o all")
		}
		mode = in.Trust
	}
	if toAll && len(in.Allow)+len(in.Hide) > 0 {
		return nil, "", errors.New("allow_chats y hide_chats solo valen con chat_access=list")
	}
	if mode != trustList && len(in.TrustChat)+len(in.AskChat) > 0 {
		return nil, "", errors.New("no_ask_chats y ask_chats solo valen con send_without_asking=list")
	}
	seen, err := a.store.ListChats("", false, -1)
	if err != nil {
		return nil, "", err
	}
	every, err := a.store.AllChats()
	if err != nil {
		return nil, "", err
	}
	missing := func(field string) error {
		return errors.New("algún chat de " + field + " no se encuentra, o hay varios con ese nombre. Usa su identificador, o pide al usuario que lo elija en " + appName)
	}
	hide, ok := a.pickChats(ctx, seen, in.Hide)
	if !ok {
		return nil, "", missing("hide_chats")
	}
	again, ok := a.pickChats(ctx, seen, in.AskChat)
	if !ok {
		return nil, "", missing("ask_chats")
	}
	free, ok := a.pickChats(ctx, seen, in.TrustChat)
	if !ok {
		return nil, "", missing("no_ask_chats")
	}
	// El último, y sin decir cuál falla: así no se puede averiguar qué chats ocultos hay sin que
	// el usuario vea la pregunta.
	allow, ok := a.pickChats(ctx, every, in.Allow)
	if !ok {
		return nil, "", missing("allow_chats")
	}
	both := func(x, y []Chat) bool {
		return slices.ContainsFunc(x, func(c Chat) bool { return slices.Contains(ids(y), c.JID) })
	}
	if both(allow, hide) || both(free, again) {
		return nil, "", errors.New("hay un chat en dos listas contrarias")
	}

	if in.Name != "" {
		if name := h.freeName(in.Name, a); name != a.title() {
			// Se pregunta: los avisos de envío dicen desde qué cuenta sale cada mensaje por su nombre.
			out = append(out, change{text: "Nombre de la cuenta: «" + a.title() + "» → «" + name + "»", ask: true, do: func(context.Context) error { return h.rename(a, name) }})
		}
	}
	access := func(all bool, add, drop []Chat) func(context.Context) error {
		return func(context.Context) error {
			err := a.store.ChangeAllowed(all, ids(add), ids(drop))
			h.emitAccounts()
			a.sendChats()
			return err
		}
	}
	if toAll != all {
		out = append(out, change{text: "Qué ve la IA: " + accessNames[all] + " → " + accessNames[toAll], ask: toAll, do: access(toAll, nil, nil)})
	}
	if allow = slices.DeleteFunc(allow, func(c Chat) bool { return c.Allowed }); len(allow) > 0 {
		out = append(out, change{text: "La IA pasa a ver: " + chatNames(allow), ask: !all, do: access(false, allow, nil)})
	}
	if hide = slices.DeleteFunc(hide, func(c Chat) bool { return !c.Allowed }); len(hide) > 0 {
		out = append(out, change{text: "La IA deja de ver: " + chatNames(hide), do: access(false, nil, hide)})
	}

	trust := func(set func(*Trust)) func(context.Context) error {
		return func(context.Context) error {
			t := a.store.Trust()
			set(&t)
			err := a.store.SetTrust(t)
			h.emitAccounts()
			return err
		}
	}
	mark := func(cs []Chat, on bool) func(context.Context) error {
		return func(context.Context) error {
			defer a.sendChats()
			for _, c := range cs {
				if err := a.store.SetTrusted(c.JID, on); err != nil {
					return err
				}
			}
			return nil
		}
	}
	// Las marcas, antes que el modo: al pasar a «elegidos» ya tienen que estar bien.
	if again = slices.DeleteFunc(again, func(c Chat) bool { return !c.Trusted }); len(again) > 0 {
		out = append(out, change{text: "Volver a preguntar antes de enviar a: " + chatNames(again), do: mark(again, false)})
	}
	if free = slices.DeleteFunc(free, func(c Chat) bool { return c.Trusted }); len(free) > 0 {
		out = append(out, change{text: "Enviar sin preguntar a: " + chatNames(free), ask: true, do: mark(free, true)})
	}
	if mode != t.Mode {
		c := change{text: "Enviar sin preguntar: " + trustNames[t.Mode] + " → " + trustNames[mode], ask: trustRank[mode] > trustRank[t.Mode],
			do: trust(func(t *Trust) { t.Mode = mode })}
		if mode == trustList {
			old := slices.DeleteFunc(every, func(c Chat) bool { return !c.Trusted || slices.Contains(ids(again), c.JID) })
			if len(old) > 0 {
				c.more = "Ya estaban elegidos: " + chatNames(old)
			}
		}
		if mode == trustAll {
			warn = "Podrá escribir a cualquiera sin que lo apruebes, aunque lo haya engañado un mensaje que ha leído."
		}
		out = append(out, c)
	}
	if in.Files != nil && *in.Files != t.Files {
		v := *in.Files
		out = append(out, change{text: fmt.Sprintf("También fotos y archivos sin preguntar: %s → %s", yesNo(t.Files), yesNo(v)), ask: v, do: trust(func(t *Trust) { t.Files = v })})
	}
	return out, warn, nil
}

func (in settingsArgs) forAccount() bool {
	return in.Name != "" || in.Access != "" || in.Trust != "" || in.Files != nil || len(in.Allow)+len(in.Hide)+len(in.TrustChat)+len(in.AskChat) > 0
}

func (h *Hub) toolChange(ctx context.Context, in settingsArgs) (*mcp.CallToolResult, error) {
	i, err := h.askApp(ctx, "info", nil, 10*time.Second)
	if err != nil {
		return nil, err
	}
	changes, err := h.planApp(in, i)
	if err != nil {
		return nil, err
	}
	var a *Account
	warn := ""
	if in.forAccount() {
		as, err := h.pick(in.Account)
		if err != nil {
			return nil, err
		}
		if len(as) > 1 {
			return nil, fmt.Errorf("hay varias cuentas (%s): indica en account cuál se cambia", names(as))
		}
		a = as[0]
		more, w, err := h.planAccount(ctx, a, in)
		if err != nil {
			return nil, err
		}
		changes, warn = append(changes, more...), w
	}
	if len(changes) == 0 {
		return text("Nada que cambiar: ya está así, o no se ha indicado ningún ajuste."), nil
	}
	var said, shown []string
	ask := false
	for _, c := range changes {
		said, shown, ask = append(said, c.text), append(shown, c.text), ask || c.ask
		if c.more != "" {
			shown = append(shown, c.more)
		}
	}
	tell, err := h.agree(ctx, a, strings.Join(shown, "\n"), warn, ask)
	if err != nil {
		return nil, err
	}
	// Ya decidido, no se deja a medias porque el asistente se desconecte.
	ctx = context.WithoutCancel(ctx)
	for n, c := range changes {
		if err := c.do(ctx); err != nil {
			err = fmt.Errorf("no se ha podido cambiar «%s»: %w", c.text, err)
			tell(err.Error())
			if n > 0 {
				err = fmt.Errorf("%w. Sí ha cambiado: %s", err, strings.Join(said[:n], "; "))
			}
			return nil, err
		}
	}
	tell("Cambiado.")
	return text("Cambiado:\n" + strings.Join(said, "\n")), nil
}

// agree enseña los cambios al usuario si hace falta su permiso. Un asistente que sigue solo tras
// una respuesta lo necesita para todo: puede estar haciendo caso a quien le ha contestado.
func (h *Hub) agree(ctx context.Context, a *Account, body, warn string, ask bool) (func(string), error) {
	if isAlone(ctx) {
		ask, warn = true, strings.TrimSpace(clientFrom(ctx)+" sigue trabajando solo tras una respuesta que esperaba. "+warn)
	}
	if !ask {
		return func(string) {}, nil
	}
	t := target{name: "Ajustes de " + appName, detail: "Para toda la app", warn: warn}
	if a != nil {
		t.detail = "Cuenta «" + a.title() + "» · " + a.number()
	}
	_, tell, err := h.confirm(ctx, &pending{a: h.speaker(a), t: t, body: body, kind: askSettings},
		map[string]any{"kind": askSettings, "to": t.name, "detail": t.detail, "warn": warn, "text": body})
	return tell, err
}

// speaker es la cuenta desde la que se pregunta en el móvil: la que se prefiera si está conectada,
// u otra que lo esté. Puede no haber ninguna.
func (h *Hub) speaker(first *Account) *Account {
	as := h.linked()
	if first != nil {
		as = append([]*Account{first}, as...)
	}
	for _, a := range as {
		if a.wa.Connected() {
			return a
		}
	}
	return first
}

func (h *Hub) setAuto(on bool) error {
	v := "off"
	if on {
		v = "on"
	}
	err := h.people.SetSetting("auto", v)
	h.sendPeople()
	h.refill()
	return err
}

// ChangeAllowed cambia qué chats ve la IA sin tocar los que no se nombran.
func (s *Store) ChangeAllowed(all bool, add, drop []string) error {
	mode := "list"
	if all {
		mode = "all"
	}
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO settings VALUES('allow',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, mode); err != nil {
			return err
		}
		for on, jids := range [][]string{drop, add} {
			for _, j := range jids {
				if _, err := tx.Exec(`UPDATE chats SET allowed=? WHERE jid=?`, on, j); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// MARK: actualizaciones

func (h *Hub) toolUpdates(ctx context.Context, in updateArgs) (*mcp.CallToolResult, error) {
	if in.Install {
		if _, err := h.agree(ctx, nil, "Instalar la última versión de "+appName+" y reiniciarla", "", false); err != nil {
			return nil, err
		}
	}
	i, err := h.askApp(ctx, "check", map[string]any{"install": in.Install}, time.Minute)
	if err != nil {
		return nil, fmt.Errorf("no se ha podido buscar: %w", err)
	}
	s := map[string]string{
		"unavailable": "Esta copia se ha compilado a mano y no se actualiza sola.",
		"current":     "Es la última versión.",
		"busy":        "Ya se está buscando o descargando una actualización. Vuelve a mirarlo en un momento.",
		"available":   "Hay una versión nueva, la " + i.New + ". Para instalarla ahora, usa install.",
		"ready":       "La versión " + i.New + " está descargada. Se instala al cerrar la app o cuando nadie la usa; para hacerlo ahora, usa install.",
		"restarting":  "Se instala la versión " + i.New + ": la app se reinicia en unos segundos y vuelve sola.",
		"downloading": "Se está descargando la versión nueva. Al terminar se instala y la app se reinicia sola.",
		"later":       "La versión " + i.New + " se instalará cuando el usuario conteste a lo que tiene pendiente de aprobar.",
		"window":      "Hay una versión nueva, la " + i.New + ". Las actualizaciones automáticas están quitadas, así que el usuario tiene que aceptarla en la ventana que se ha abierto en su Mac.",
	}[i.State]
	if s == "" {
		return nil, errors.New("no se ha podido buscar: respuesta desconocida")
	}
	return text(fmt.Sprintf("Instalada: %s %s (%s). %s", appName, i.Version, i.Build, s)), nil
}

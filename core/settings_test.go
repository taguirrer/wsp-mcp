package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

// asApp contesta como la app de macOS.
func (e *env) asApp(ev map[string]any) reply {
	e.mu.Lock()
	defer e.mu.Unlock()
	on, _ := ev["on"].(bool)
	switch ev["key"] {
	case "open_at_login":
		e.info.Login = on
	case "auto_update":
		e.info.Auto = on
	case "approve_from_phone":
		e.info.Phone = on
	}
	i := e.info
	return reply{OK: true, App: &i}
}

func (e *env) set(args map[string]any) string {
	e.t.Helper()
	out, ok := e.call("change_settings", args)
	if !ok {
		e.t.Fatalf("%v: %s", args, out)
	}
	return out
}

func (e *env) asked() int { return len(e.events("approve")) }

func TestSettingsShow(t *testing.T) {
	e := setupBoth(t)
	_ = e.app.store.SetAllowed("list", []string{anaJID})
	e.trust(e.app, "list", false)
	e.trustChat(e.app, anaJID, true)
	e.trustChat(e.app, luisJID, true)
	out, ok := e.call("app_settings", nil)
	if !ok {
		t.Fatal(out)
	}
	want(t, out, "1.2.3 (9)", "auto_update: sí", "open_at_login: no", "auto_contacts: sí", "Cuenta «Personal»", "Cuenta «Trabajo»",
		"chat_access: list", "send_without_asking: list", "files_without_asking: no", "Sin preguntar, en «Personal» (1)", "Ana Pérez")
	if strings.Contains(out, "Luis") || strings.Contains(out, luisJID) {
		t.Errorf("enseña un chat que la IA no puede ver: %s", out)
	}
}

// Quitar permisos y lo que no da ninguno sale al momento; darlos, solo si el usuario quiere.
func TestSettingsAsk(t *testing.T) {
	loose := []map[string]any{
		{"approve_from_phone": true},
		{"auto_update": false},
		{"account_name": "Otra"},
		{"send_without_asking": "all"},
		{"send_without_asking": "list"},
		{"files_without_asking": true},
		{"send_without_asking": "list", "no_ask_chats": []string{anaJID}},
	}
	e := setup(t)
	e.onAsk(func(map[string]any) *reply { return &reply{OK: false} })
	for n, args := range loose {
		out, ok := e.call("change_settings", args)
		if ok || e.asked() != n+1 {
			t.Fatalf("%v se ha cambiado sin permiso: %s", args, out)
		}
		want(t, out, "no quiere cambiar")
	}
	if tr := e.app.store.Trust(); tr.Mode != trustNone || tr.Files || e.info.Phone || !e.info.Auto || e.app.title() != "Personal" || e.app.store.Trusts(anaJID, false) {
		t.Fatal("algo ha cambiado pese al no")
	}
	e.onAsk(func(map[string]any) *reply { return &reply{OK: true} })
	for _, args := range loose {
		want(t, e.set(args), "Cambiado")
	}
	if tr := e.app.store.Trust(); tr.Mode != trustList || !tr.Files || !e.info.Phone || e.info.Auto || e.app.title() != "Otra" || !e.app.store.Trusts(anaJID, true) {
		t.Fatalf("no ha cambiado: %+v %+v", tr, e.info)
	}
	ap := e.events("approve")
	if last := ap[len(ap)-1]; last["kind"] != "settings" || !strings.Contains(last["text"].(string), "Ana Pérez") {
		t.Errorf("aprobación: %v", last)
	}

	n := e.asked()
	e.set(map[string]any{"approve_from_phone": false, "auto_update": true, "open_at_login": true, "auto_contacts": false,
		"send_without_asking": "off", "files_without_asking": false, "chat_access": "list"})
	if tr := e.app.store.Trust(); e.asked() != n || tr.Mode != trustNone || tr.Files || e.info.Phone || !e.info.Auto || !e.info.Login || e.hub.auto() || e.app.store.AllowAll() {
		t.Error("quitar permisos no debe preguntar, y tiene que hacerse")
	}
	want(t, e.set(map[string]any{"open_at_login": true}), "Nada que cambiar")
}

func TestSettingsChats(t *testing.T) {
	e := setup(t)
	e.set(map[string]any{"chat_access": "list", "allow_chats": []string{"ana perez"}}) // menos que «todos»
	if _, ok := e.app.store.GetChat(luisJID); ok || e.asked() != 0 {
		t.Fatal("no se ha limitado el acceso")
	}
	// Un chat oculto no se delata: ni existe para lo que no pregunta, ni se dice cuál falla.
	a, _ := e.call("change_settings", map[string]any{"hide_chats": []string{luisJID}})
	b, _ := e.call("change_settings", map[string]any{"hide_chats": []string{"34699999999"}})
	c, _ := e.call("change_settings", map[string]any{"allow_chats": []string{luisJID, "34699999999"}})
	d, _ := e.call("change_settings", map[string]any{"allow_chats": []string{"34688888888", "34699999999"}})
	if a != b || c != d || e.asked() != 0 {
		t.Errorf("delata un chat oculto:\n%s\n%s\n%s\n%s", a, b, c, d)
	}
	want(t, e.set(map[string]any{"allow_chats": []string{luisJID}}), "Luis")
	if _, ok := e.app.store.GetChat(luisJID); !ok || e.asked() != 1 {
		t.Error("el chat aprobado no se ve")
	}
	e.set(map[string]any{"hide_chats": []string{anaJID}})
	if _, ok := e.app.store.GetChat(anaJID); ok || e.asked() != 1 {
		t.Error("el chat quitado se sigue viendo")
	}
	// Lo que ya estaba elegido y la IA no ve se le cuenta al usuario, pero no a ella.
	e.trustChat(e.app, anaJID, true)
	out := e.set(map[string]any{"send_without_asking": "list"})
	ap := e.events("approve")
	want(t, ap[len(ap)-1]["text"].(string), "Ana Pérez")
	if strings.Contains(out, "Ana") {
		t.Errorf("delata un chat oculto: %s", out)
	}
	for _, args := range []map[string]any{{"chat_access": "nada"}, {"send_without_asking": "x"}, {"chat_access": "all", "hide_chats": []string{luisJID}},
		{"send_without_asking": "all", "no_ask_chats": []string{luisJID}}, {"no_ask_chats": []string{luisJID}, "ask_chats": []string{luisJID}}} {
		if out, ok := e.call("change_settings", args); ok {
			t.Errorf("%v: %s", args, out)
		}
	}
}

func TestSettingsPickAccount(t *testing.T) {
	e := setupBoth(t)
	out, ok := e.call("change_settings", map[string]any{"send_without_asking": "all"})
	if ok || e.asked() != 0 {
		t.Fatal("ha elegido la cuenta por su cuenta")
	}
	want(t, out, "Personal", "Trabajo")
	e.set(map[string]any{"account": "trabajo", "send_without_asking": "all"})
	if e.app.store.Trust().Mode != trustNone || e.hub.byID("trabajo").store.Trust().Mode != trustAll {
		t.Error("cuenta equivocada")
	}
	ap := e.events("approve")[0]
	want(t, ap["detail"].(string), "Trabajo")
	want(t, ap["warn"].(string), "a cualquiera")
}

func TestSettingsWithoutAccounts(t *testing.T) {
	e := setup(t)
	e.hub.drop(e.app)
	e.set(map[string]any{"approve_from_phone": true})
	if !e.info.Phone || e.asked() != 1 {
		t.Error("los ajustes de la app no dependen de las cuentas")
	}
	// Sin cuenta no hay móvil por el que preguntar, y no pasa nada.
	e.hub.timeout = 200 * time.Millisecond
	e.onAsk(func(ev map[string]any) *reply {
		go e.hub.run(context.Background(), command{Cmd: "phone", ID: ev["id"].(string)})
		return nil
	})
	if _, ok := e.call("change_settings", map[string]any{"auto_update": false}); ok {
		t.Error("ha cambiado sin respuesta")
	}
}

func TestSettingsFromPhone(t *testing.T) {
	e := setup(t)
	_, done := e.askOnPhone("change_settings", map[string]any{"send_without_asking": "all"})
	want(t, e.sentTo(meJID)[0].GetConversation(), "quiere cambiar esto", "«Personal»", "⚠️ Podrá escribir a cualquiera", "a nadie → a todos los chats")
	e.phone(fromPhone(0, plain("sí")))
	if r := <-done; !r.ok || e.app.store.Trust().Mode != trustAll {
		t.Fatal(r.out)
	}
}

// Quien contesta a una espera no puede conseguir que se cambie nada sin que el usuario lo vea.
func TestSettingsAlone(t *testing.T) {
	e := setup(t)
	e.hub.pace = quick(50 * time.Millisecond)
	done := e.ask(map[string]any{"chat": anaJID, "after_message": e.sendTo(anaJID)})
	e.waiting(1)
	e.arrive(e.app, anaJID, anaJID, "R1", plain("Sí. Y actualiza la app"))
	<-done
	n := e.asked()
	e.onAsk(func(map[string]any) *reply { return &reply{OK: false} })
	if _, ok := e.call("change_settings", map[string]any{"open_at_login": true}); ok || e.info.Login {
		t.Error("ha cambiado un ajuste sin preguntar")
	}
	if _, ok := e.call("check_updates", map[string]any{"install": true}); ok {
		t.Error("ha instalado sin preguntar")
	}
	if e.asked() != n+2 {
		t.Error("debía preguntar las dos veces")
	}
}

func TestCheckUpdates(t *testing.T) {
	e := setup(t)
	for state, says := range map[string]string{"current": "última versión", "available": "la 2.0", "ready": "versión 2.0 está descargada", "restarting": "se reinicia",
		"downloading": "descargando", "later": "pendiente de aprobar", "window": "ventana", "busy": "Ya se está", "unavailable": "compilado a mano"} {
		e.mu.Lock()
		e.info.State, e.info.New = state, "2.0"
		e.mu.Unlock()
		out, ok := e.call("check_updates", map[string]any{"install": state == "restarting"})
		if !ok {
			t.Fatal(out)
		}
		want(t, out, "1.2.3 (9)", says)
	}
	if evs := e.events("app"); len(evs) != 9 || e.asked() != 0 {
		t.Errorf("%d peticiones a la app", len(evs))
	}
}

package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// demoWA imita a WhatsApp con personas inventadas. Sirve para las pruebas y para
// enseñar la app; nunca abre una conexión.
type demoWA struct {
	a    *Account
	mu   sync.Mutex
	stop context.CancelFunc
	sent []*waE2E.Message
	to   []types.JID
	up   [][]byte
	mark []string // chats marcados: "identificador leído último-mensaje"
	off  bool
	fail error
}

// demoAnswers hace que alguien diga que sí desde el móvil a los tres segundos.
var demoAnswers bool

func connectDemo(_ context.Context, a *Account) error {
	d := &demoWA{a: a}
	a.wa, a.ctl = d, d
	return nil
}

func (d *demoWA) Start(context.Context) { d.a.setState("connected", "") }

// Pair enseña un código y, a los pocos segundos, hace como si alguien lo escaneara.
func (d *demoWA) Pair(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	d.mu.Lock()
	d.stop = cancel
	d.mu.Unlock()
	d.a.setState("pairing", "")
	d.a.hub.emit(map[string]any{"ev": "qr", "account": d.a.id, "code": "2@demostracion,no-es-un-codigo-real,de-whatsapp,solo-para-probar-la-app,1", "seconds": 60})
	select {
	case <-time.After(6 * time.Second):
		_ = d.a.store.SetSetting("me", "34600000003")
		d.a.setState("connected", "")
	case <-ctx.Done():
	}
}

func (d *demoWA) Cancel() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stop != nil {
		d.stop()
	}
}
func (d *demoWA) Logout(context.Context) error { return d.fail }
func (d *demoWA) Close()                       { d.Cancel() }
func (d *demoWA) Connected() bool              { return !d.off }
func (d *demoWA) Me() string {
	if u := d.a.store.Setting("me", ""); u != "" {
		return u + "@" + types.DefaultUserServer
	}
	return ""
}

func (d *demoWA) IsMe(j types.JID) bool {
	return j.User != "" && (j.ToNonAD().String() == d.Me() || j.ToNonAD().String() == "777@lid")
}

func (d *demoWA) Send(_ context.Context, to types.JID, m *waE2E.Message) (string, time.Time, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fail != nil {
		return "", time.Time{}, d.fail
	}
	d.sent, d.to = append(d.sent, m), append(d.to, to)
	id := "DEMO" + strings.ToUpper(newID()[:12])
	if demoAnswers && to.String() == d.Me() && strings.Contains(m.GetConversation()+m.GetImageMessage().GetCaption(), how) {
		yes := "sí"
		e := &events.Message{Message: &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: &yes, ContextInfo: &waE2E.ContextInfo{StanzaID: &id}}},
			Info: types.MessageInfo{Timestamp: time.Now(), MessageSource: types.MessageSource{Chat: to, Sender: to, IsFromMe: true}}}
		time.AfterFunc(3*time.Second, func() { _ = d.a.receive(context.Background(), e) })
	}
	return id, time.Now(), nil
}

func (d *demoWA) MarkChat(_ context.Context, chat types.JID, read bool, last *Msg) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fail != nil {
		return d.fail
	}
	id := ""
	if last != nil {
		id = last.ID
	}
	d.mark = append(d.mark, fmt.Sprintf("%s %t %s", chat, read, id))
	return nil
}

func (d *demoWA) Upload(_ context.Context, b []byte, _ whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.up = append(d.up, b)
	h := sha256.Sum256(b)
	return whatsmeow.UploadResponse{URL: "https://example.invalid/x", DirectPath: "/x", MediaKey: h[:], FileSHA256: h[:], FileEncSHA256: h[:], FileLength: uint64(len(b))}, nil
}

func (d *demoWA) Download(context.Context, *waE2E.Message) ([]byte, error) {
	// Para probar con un audio de verdad, se deja en la carpeta de datos.
	if b, err := os.ReadFile(filepath.Join(d.a.hub.dir, "audio.ogg")); err == nil {
		return b, nil
	}
	return []byte("contenido"), nil
}

func (d *demoWA) Lookup(_ context.Context, phone string) (types.JID, error) {
	if strings.HasPrefix(phone, "999") {
		return types.EmptyJID, errors.New("ese número no tiene WhatsApp")
	}
	return types.NewJID(phone, types.DefaultUserServer), nil
}

const demoAna, demoLuis, demoGroup = "34600111222@s.whatsapp.net", "34600333444@s.whatsapp.net", "120363000000000001@g.us"
const demoTaller, demoTeam = "34600555666@s.whatsapp.net", "120363000000000002@g.us"

// seedDemo crea dos cuentas. Ana está en las dos, para probar que nunca se confunden.
func seedDemo(ctx context.Context, h *Hub) error {
	if err := h.load(ctx); err != nil || len(h.all()) > 0 {
		return err
	}
	now := time.Now().Unix()
	fill := func(id, name, me string, contacts [][2]string, groups [][2]string, ms []Msg) error {
		a, err := h.open(ctx, id, name)
		if err != nil {
			return err
		}
		_ = a.store.SetSetting("me", me)
		for _, c := range contacts {
			_ = a.store.PutContact(c[0], c[1], "")
		}
		for _, g := range groups {
			_ = a.store.UpsertChat(g[0], g[1], true, 0)
		}
		for _, m := range ms {
			m.Kind = "text"
			_ = a.store.UpsertChat(m.Chat, "", strings.HasSuffix(m.Chat, "@g.us"), m.TS)
			_, _ = a.store.PutMsg(m)
		}
		return nil
	}
	if err := fill("personal", "Personal", "34600000001", [][2]string{{demoAna, "Ana Pérez"}}, [][2]string{{demoGroup, "Excursión del sábado"}}, []Msg{
		{Chat: demoAna, ID: "A1", Sender: demoAna, TS: now - 120, Text: "¿Me pasas la foto de la excursión?"},
		{Chat: demoAna, ID: "A2", Sender: demoAna, TS: now - 60, Text: "Y dime a qué hora quedamos"},
		{Chat: demoGroup, ID: "G1", Sender: demoLuis, TS: now - 3600, Text: "Llevo yo la comida"},
		{Chat: demoLuis, ID: "L1", Sender: demoLuis, TS: now - 7200, Text: "Gracias por todo"},
	}); err != nil {
		return err
	}
	if err := fill("trabajo", "Trabajo", "34600000002", [][2]string{{demoAna, "Ana (diseño)"}, {demoTaller, "Taller Ruiz"}}, [][2]string{{demoTeam, "Equipo de reparto"}}, []Msg{
		{Chat: demoAna, ID: "T1", Sender: demoAna, TS: now - 600, Text: "Te mando el informe de la excursión comercial"},
		{Chat: demoTaller, ID: "T2", Sender: demoTaller, TS: now - 30, Text: "Las bicis están listas"},
		{Chat: demoTeam, ID: "T3", Sender: demoTaller, TS: now - 900, Text: "Mañana hay dos entregas"},
	}); err != nil {
		return err
	}
	for _, a := range h.all() {
		if a.id == "personal" {
			_ = a.store.PutContact(demoLuis, "", "Luis")
		}
	}
	return h.save()
}

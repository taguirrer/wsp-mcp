package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.mau.fi/whatsmeow/types"
)

// Hub reúne las cuentas de WhatsApp y habla con la app de macOS por stdin/stdout,
// una línea JSON por mensaje.
type Hub struct {
	dir     string
	timeout time.Duration                         // cuánto se espera la decisión del usuario
	connect func(context.Context, *Account) error // pone wa y ctl; en las pruebas se sustituye

	outMu sync.Mutex
	out   io.Writer

	log    io.Writer // la app lo pasa al registro de errores
	visits atomic.Int64

	mu       sync.Mutex
	accounts []*Account
	waiting  map[string]chan reply
	pending  map[string]*pending // preguntas sin contestar
	people   *People
	peopleMu sync.Mutex    // leer una ficha, cambiarla y guardarla es una sola operación
	wake     chan struct{} // poner las fichas al día ahora
	waits    map[string]*wait
	pace     Pace
}

// Account es una cuenta de WhatsApp, con su sesión, sus mensajes y sus permisos en
// una carpeta propia: nada se comparte entre cuentas.
type Account struct {
	hub      *Hub
	id, dir  string
	store    *Store
	wa       WA
	ctl      Controls
	pnForLID func(context.Context, types.JID) types.JID

	// protegidos por hub.mu
	name, state, detail string
	lapsed              time.Time   // cuándo se cerró la última pregunta sin contestarla en el móvil
	trusted             []time.Time // últimos envíos hechos sin preguntar
}

// Controls son las acciones que solo puede pedir la app, nunca el MCP.
type Controls interface {
	Start(context.Context)
	Pair(context.Context)
	Cancel()
	Logout(context.Context) error
	Close()
}

type reply struct {
	OK      bool     `json:"ok"`
	Text    *string  `json:"text"`
	Error   string   `json:"error"`
	Width   uint32   `json:"width"`
	Height  uint32   `json:"height"`
	Seconds uint32   `json:"seconds"`
	Kinds   []string `json:"kinds"`
	Topics  []string `json:"topics"`
	phone   bool     // contestado desde el teléfono
}

func NewHub(dir string, out io.Writer) *Hub {
	return &Hub{dir: dir, out: out, log: os.Stderr, waiting: map[string]chan reply{}, pending: map[string]*pending{}, wake: make(chan struct{}, 1), waits: map[string]*wait{}, pace: defaultPace, timeout: 15 * time.Minute}
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// MARK: cuentas

type savedAccount struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (h *Hub) file() string { return filepath.Join(h.dir, "accounts.json") }

// load abre las cuentas guardadas. Las que nunca llegaron a vincularse se descartan.
func (h *Hub) load(ctx context.Context) (err error) {
	if h.people, err = OpenPeople(h.dir); err != nil {
		return fmt.Errorf("las fichas no se pueden abrir: %w", err)
	}
	b, err := os.ReadFile(h.file())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var saved []savedAccount
	if err = json.Unmarshal(b, &saved); err != nil {
		return fmt.Errorf("la lista de cuentas no se puede leer: %w", err)
	}
	for _, s := range saved {
		if s.ID == "" || s.ID != filepath.Base(s.ID) {
			return errors.New("la lista de cuentas no es válida")
		}
		a, err := h.open(ctx, s.ID, s.Name)
		if err != nil {
			return err
		}
		if a.number() == "" {
			h.drop(a)
		}
	}
	return h.save()
}

func (h *Hub) save() error {
	saved := []savedAccount{}
	h.mu.Lock()
	for _, a := range h.accounts {
		saved = append(saved, savedAccount{a.id, a.name})
	}
	h.mu.Unlock()
	b, _ := json.MarshalIndent(saved, "", "  ")
	tmp := h.file() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, h.file())
}

func (h *Hub) open(ctx context.Context, id, name string) (*Account, error) {
	a := &Account{hub: h, id: id, name: name, dir: filepath.Join(h.dir, "accounts", id), state: "starting"}
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		return nil, err
	}
	var err error
	if a.store, err = OpenStore(a.dir); err != nil {
		return nil, err
	}
	if err = h.connect(ctx, a); err != nil {
		a.store.Close()
		return nil, err
	}
	h.mu.Lock()
	h.accounts = append(h.accounts, a)
	h.mu.Unlock()
	return a, nil
}

// drop cierra una cuenta y borra su carpeta.
func (h *Hub) drop(a *Account) {
	h.mu.Lock()
	for i, x := range h.accounts {
		if x == a {
			h.accounts = append(h.accounts[:i:i], h.accounts[i+1:]...)
			break
		}
	}
	h.mu.Unlock()
	a.ctl.Close()
	_ = a.store.Close()
	_ = os.RemoveAll(a.dir)
}

func (h *Hub) all() []*Account {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]*Account(nil), h.accounts...)
}

func (h *Hub) byID(id string) *Account {
	for _, a := range h.all() {
		if a.id == id {
			return a
		}
	}
	return nil
}

// freeName evita dos cuentas con el mismo nombre: el asistente las distingue por él.
func (h *Hub) freeName(name string, except *Account) string {
	if name = oneLine(name); name == "" {
		name = "WhatsApp"
	}
	if r := []rune(name); len(r) > 30 {
		name = strings.TrimSpace(string(r[:30]))
	}
	taken := func(s string) bool {
		for _, a := range h.all() {
			if a != except && fold(a.title()) == fold(s) {
				return true
			}
		}
		return false
	}
	free := name
	for n := 2; taken(free); n++ {
		free = fmt.Sprintf("%s %d", name, n)
	}
	return free
}

// add crea una cuenta y empieza a vincularla. Si ya había una a medias, sigue con ella.
func (h *Hub) add(ctx context.Context, name string) error {
	for _, a := range h.all() {
		if a.number() == "" {
			go a.ctl.Pair(ctx)
			return h.rename(a, name)
		}
	}
	a, err := h.open(ctx, newID()[:12], h.freeName(name, nil))
	if err != nil {
		return err
	}
	go a.ctl.Pair(ctx)
	return h.save()
}

func (h *Hub) rename(a *Account, name string) error {
	name = h.freeName(name, a)
	h.mu.Lock()
	a.name = name
	h.mu.Unlock()
	h.emitAccounts()
	return h.save()
}

// remove cierra la sesión en WhatsApp y borra todo lo que hay de la cuenta en el Mac.
func (h *Hub) remove(ctx context.Context, a *Account) error {
	if err := a.ctl.Logout(ctx); err != nil {
		return fmt.Errorf("WhatsApp no ha confirmado la desvinculación (%w). Quita el dispositivo desde el móvil y vuelve a intentarlo", err)
	}
	h.drop(a)
	h.people.DropAccount(a.id)
	h.emitAccounts()
	h.sendPeople()
	return h.save()
}

func (a *Account) downloads() string { return filepath.Join(a.dir, "downloads") }

func (a *Account) title() string {
	a.hub.mu.Lock()
	defer a.hub.mu.Unlock()
	return a.name
}

// number es el teléfono de la cuenta, también si su sesión se ha cerrado; vacío si nunca se vinculó.
func (a *Account) number() string {
	if me := a.wa.Me(); me != "" {
		return prettyJID(me)
	}
	if u := a.store.Setting("me", ""); u != "" {
		return prettyJID(u + "@" + types.DefaultUserServer)
	}
	return ""
}

func (a *Account) setState(state, detail string) {
	a.hub.mu.Lock()
	a.state, a.detail = state, detail
	a.hub.mu.Unlock()
	a.hub.emitAccounts()
}

func (a *Account) getState() (string, string) {
	a.hub.mu.Lock()
	defer a.hub.mu.Unlock()
	return a.state, a.detail
}

// MARK: mensajes a la app

func (h *Hub) write(v any) {
	if b, err := json.Marshal(v); err == nil {
		_, _ = h.out.Write(append(b, '\n'))
	}
}

func (h *Hub) emit(v map[string]any) {
	h.outMu.Lock()
	defer h.outMu.Unlock()
	h.write(v)
}

func (h *Hub) emitError(err error) { h.emit(map[string]any{"ev": "error", "text": err.Error()}) }

// emitAccounts manda la lista entera. Se calcula con la salida reservada para que dos
// cambios seguidos no lleguen en orden inverso.
func (h *Hub) emitAccounts() {
	h.outMu.Lock()
	defer h.outMu.Unlock()
	list := []map[string]any{}
	for _, a := range h.all() {
		st, detail := a.getState()
		t := a.store.Trust()
		list = append(list, map[string]any{"id": a.id, "name": a.title(), "me": a.number(), "state": st, "detail": detail, "all": a.store.AllowAll(),
			"trust": t.Mode, "trust_files": t.Files})
	}
	h.write(map[string]any{"ev": "accounts", "accounts": list})
}

func (a *Account) sendChats() {
	cs, err := a.store.AllChats()
	if err != nil {
		a.hub.emitError(err)
		return
	}
	if cs == nil {
		cs = []Chat{}
	}
	a.hub.emit(map[string]any{"ev": "chats", "account": a.id, "chats": cs})
}

var errTimeout = errors.New("tiempo agotado")

// ask manda una petición a la app y espera su respuesta.
func (h *Hub) ask(ctx context.Context, id string, msg map[string]any, timeout time.Duration) (reply, error) {
	ch := make(chan reply, 1)
	h.mu.Lock()
	h.waiting[id] = ch
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.waiting, id)
		h.mu.Unlock()
	}()
	msg["id"] = id
	h.emit(msg)
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case r := <-ch:
		return r, nil
	case <-t.C:
		h.emit(map[string]any{"ev": "cancel", "id": id})
		return reply{}, errTimeout
	case <-ctx.Done():
		h.emit(map[string]any{"ev": "cancel", "id": id})
		return reply{}, ctx.Err()
	}
}

func (h *Hub) answer(id string, r reply) {
	h.mu.Lock()
	ch := h.waiting[id]
	delete(h.waiting, id)
	h.mu.Unlock()
	if ch != nil {
		ch <- r
	}
}

// MARK: órdenes de la app

type command struct {
	Cmd     string   `json:"cmd"`
	ID      string   `json:"id"`
	Account string   `json:"account"`
	Name    string   `json:"name"`
	Mode    string   `json:"mode"`
	Chats   []string `json:"chats"`
	Chat    string   `json:"chat"`
	On      bool     `json:"on"`
	Files   bool     `json:"files"`
	Person  Person   `json:"person"`
	reply
}

// listen atiende a la app hasta que cierra stdin.
func (h *Hub) listen(ctx context.Context, in io.Reader) {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	for sc.Scan() {
		var m command
		if json.Unmarshal(sc.Bytes(), &m) == nil {
			h.run(ctx, m)
		}
	}
}

func (h *Hub) run(ctx context.Context, m command) {
	var err error
	switch m.Cmd {
	case "answer":
		h.answer(m.ID, m.reply)
		return
	case "wait_stop":
		h.stopWait(m.ID)
		h.sendWaits()
		return
	case "phone":
		go h.askPhone(ctx, m.ID)
		return
	case "person":
		err = h.edited(m.Person)
		h.sendPeople()
	case "person_delete":
		h.peopleMu.Lock()
		err = h.people.Delete(m.ID)
		h.peopleMu.Unlock()
		h.sendPeople()
	case "auto":
		v := "off"
		if m.On {
			v = "on"
		}
		err = h.people.SetSetting("auto", v)
		h.sendPeople()
		h.refill()
	case "updating":
		err = os.WriteFile(filepath.Join(h.dir, updating), nil, 0o600)
	case "contacts":
		h.sendContacts()
	case "add":
		err = h.add(ctx, m.Name)
	default:
		a := h.byID(m.Account)
		if a == nil {
			return
		}
		switch m.Cmd {
		case "pair":
			go a.ctl.Pair(ctx)
		case "cancel": // deja de vincular; si la cuenta era nueva, no queda nada de ella
			a.ctl.Cancel()
			if a.number() == "" {
				h.drop(a)
				err = h.save()
				h.emitAccounts()
			}
		case "remove":
			go func() {
				if err := h.remove(ctx, a); err != nil {
					h.emitError(err)
				}
			}()
		case "rename":
			err = h.rename(a, m.Name)
		case "allow":
			err = a.store.SetAllowed(m.Mode, m.Chats)
			h.emitAccounts()
			a.sendChats()
		case "trust": // cuándo se envía sin preguntar
			err = a.store.SetTrust(Trust{Mode: m.Mode, Files: m.Files})
			h.emitAccounts()
		case "trust_chat":
			err = a.store.SetTrusted(m.Chat, m.On)
			a.sendChats()
		case "chats":
			a.sendChats()
		}
	}
	if err != nil {
		h.emitError(err)
	}
}

func (h *Hub) refill() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// housekeeping borra mensajes temporales caducados y restos de envíos.
func (h *Hub) housekeeping(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		for _, a := range h.all() {
			_ = a.store.PurgeExpired(time.Now())
		}
		select {
		case <-t.C:
		case <-ctx.Done():
			return
		}
	}
}

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCompanionReg"
	"go.mau.fi/whatsmeow/proto/waE2E"
	wastore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

// WA es lo único que las herramientas necesitan de WhatsApp (en las pruebas se sustituye).
type WA interface {
	Connected() bool
	Send(ctx context.Context, to types.JID, m *waE2E.Message) (id string, ts time.Time, err error)
	Upload(ctx context.Context, data []byte, t whatsmeow.MediaType) (whatsmeow.UploadResponse, error)
	Download(ctx context.Context, m *waE2E.Message) ([]byte, error)
	Lookup(ctx context.Context, phone string) (types.JID, error)
	Me() string
	IsMe(types.JID) bool // también con el identificador anónimo (@lid) de la cuenta
}

type Phone struct {
	app       *Account
	log       waLog.Logger
	container *sqlstore.Container
	mu        sync.Mutex
	cli       *whatsmeow.Client
	pairing   context.CancelFunc // no nil mientras se muestran códigos QR
}

// OpenPhone abre la sesión de una cuenta y la conecta a su Account.
func OpenPhone(ctx context.Context, app *Account, log waLog.Logger) error {
	// Nombre con el que aparece en Ajustes → Dispositivos vinculados.
	var v [3]uint32
	_, _ = fmt.Sscanf(version, "%d.%d.%d", &v[0], &v[1], &v[2])
	wastore.SetOSInfo(appName, v)
	wastore.DeviceProps.PlatformType = waCompanionReg.DeviceProps_DESKTOP.Enum()

	path := filepath.Join(app.dir, "session.db")
	c, err := sqlstore.New(ctx, "sqlite", dsn(path), log.Sub("store"))
	if err != nil {
		return fmt.Errorf("no se pudo abrir la sesión: %w", err)
	}
	_ = os.Chmod(path, 0o600)
	p := &Phone{app: app, log: log, container: c}
	if err = p.reset(ctx); err != nil {
		c.Close()
		return err
	}
	app.wa, app.ctl, app.pnForLID = p, p, p.pnForLID
	return nil
}

// reset crea un cliente nuevo a partir de la sesión guardada (o vacío si no hay).
func (p *Phone) reset(ctx context.Context) error {
	dev, err := p.container.GetFirstDevice(ctx)
	if err != nil {
		return err
	}
	cli := whatsmeow.NewClient(dev, p.log.Sub("wa"))
	cli.EnableAutoReconnect = true
	cli.InitialAutoReconnect = true
	cli.UseRetryMessageStore = true
	cli.AutomaticMessageRerequestFromPhone = true
	cli.PrePairCallback = func(jid types.JID, _, _ string) bool {
		for _, o := range p.app.hub.all() {
			if o != p.app && o.number() == prettyJID(jid.ToNonAD().String()) {
				p.app.setState("unlinked", "Ese número ya está vinculado como «"+o.title()+"».")
				return false
			}
		}
		return true
	}
	cli.AddEventHandler(p.handle)
	p.mu.Lock()
	old := p.cli
	p.cli = cli
	p.mu.Unlock()
	if old != nil {
		old.Disconnect()
	}
	return nil
}

func (p *Phone) client() *whatsmeow.Client {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cli
}

func (p *Phone) Linked() bool { return p.client().Store.ID != nil }

// Start conecta si hay sesión; si se cerró, espera a que el usuario pida otro código.
func (p *Phone) Start(ctx context.Context) {
	if p.Linked() {
		p.app.setState("connecting", "")
		if err := p.client().Connect(); err != nil {
			p.app.setState("offline", err.Error())
		}
		return
	}
	p.app.setState("unlinked", "")
}

func (p *Phone) Pair(ctx context.Context) {
	p.mu.Lock()
	if p.pairing != nil || p.cli.Store.ID != nil {
		p.mu.Unlock()
		return
	}
	ctx, p.pairing = context.WithCancel(ctx)
	p.mu.Unlock()
	defer func() { p.mu.Lock(); p.pairing(); p.pairing = nil; p.mu.Unlock() }()

	if err := p.reset(ctx); err != nil {
		p.app.setState("error", err.Error())
		return
	}
	cli := p.client()
	p.app.setState("pairing", "")
	ch, err := cli.GetQRChannel(ctx)
	if err == nil {
		err = cli.Connect()
	}
	if err != nil {
		p.app.setState("unlinked", "No se pudo conectar con WhatsApp: "+err.Error())
		return
	}
	if ctx.Err() != nil { // cancelado mientras conectaba
		cli.Disconnect()
		return
	}
	for {
		var it whatsmeow.QRChannelItem
		var ok bool
		select {
		case it, ok = <-ch:
		case <-ctx.Done():
		}
		if !ok {
			return
		}
		switch it.Event {
		case whatsmeow.QRChannelEventCode:
			p.app.hub.emit(map[string]any{"ev": "qr", "account": p.app.id, "code": it.Code, "seconds": int(it.Timeout.Seconds())})
		case "success":
			p.app.setState("connecting", "")
		case "timeout":
			p.app.setState("unlinked", "El código ha caducado.")
		case whatsmeow.QRChannelEventPasskeyRequest, whatsmeow.QRChannelEventPasskeyResponse:
			p.app.setState("unlinked", "Tu cuenta pide una clave de acceso (passkey) para vincular dispositivos, y esta app todavía no lo admite.")
			cli.Disconnect()
			return
		case "err-client-outdated":
			p.app.setState("unlinked", "WhatsApp exige una versión más reciente del protocolo: hay que actualizar whatsmeow.")
		case "err-scanned-without-multidevice":
			p.app.setState("pairing", "Activa la función multidispositivo en el móvil y vuelve a escanear.")
		default:
			if errors.Is(it.Error, whatsmeow.ErrPairRejectedLocally) {
				continue // el motivo ya está puesto
			}
			p.app.setState("unlinked", fmt.Sprintf("No se pudo vincular (%s %v)", it.Event, it.Error))
		}
	}
}

// Cancel deja de mostrar códigos QR.
func (p *Phone) Cancel() {
	p.mu.Lock()
	stop, cli := p.pairing, p.cli
	p.mu.Unlock()
	if stop != nil {
		stop()
		cli.Disconnect()
		p.app.setState("unlinked", "")
	}
}

// Logout quita este Mac de los dispositivos vinculados del móvil.
func (p *Phone) Logout(ctx context.Context) error {
	if !p.Linked() {
		return nil
	}
	return p.client().Logout(ctx)
}

func (p *Phone) Close() {
	p.mu.Lock()
	stop, cli := p.pairing, p.cli
	p.mu.Unlock()
	if stop != nil {
		stop()
	}
	cli.Disconnect()
	_ = p.container.Close()
}

func (p *Phone) handle(raw any) {
	ctx, a := context.Background(), p.app
	warn := func(what string, err error) {
		if err != nil {
			p.log.Warnf("%s: %v", what, err)
		}
	}
	switch e := raw.(type) {
	case *events.PairSuccess:
		// Otra cuenta: lo guardado ya no corresponde.
		if prev := a.store.Setting("me", ""); prev != "" && prev != e.ID.User {
			mode := a.store.Setting("allow", "all") // con acceso limitado, sigue limitado
			warn("limpiar", a.store.Wipe())
			warn("acceso", a.store.SetSetting("allow", mode))
		}
		warn("cuenta", a.store.SetSetting("me", e.ID.User))
	case *events.Connected:
		a.setState("connected", "")
		go p.sync(ctx)
	case *events.Disconnected:
		if p.Linked() {
			a.setState("connecting", "Reconectando…")
		}
	case *events.StreamReplaced:
		a.setState("offline", "Otra copia de la app está usando esta sesión.")
	case *events.ClientOutdated:
		a.setState("offline", "WhatsApp exige una versión más reciente: hay que actualizar whatsmeow.")
	case *events.TemporaryBan:
		a.setState("offline", "WhatsApp ha limitado temporalmente la cuenta: "+e.String())
	case *events.LoggedOut:
		a.setState("unlinked", "La sesión se ha cerrado desde el móvil o ha caducado.")
	case *events.Message:
		if e.Message.GetSecretEncryptedMessage() != nil {
			if dec, err := p.client().DecryptSecretEncryptedMessage(ctx, e); err == nil {
				e.Message = dec
			}
		}
		warn("guardar mensaje", a.receive(ctx, e))
	case *events.HistorySync:
		p.history(ctx, e)
	case *events.Receipt:
		if e.Type == types.ReceiptTypeReadSelf || (e.Type == types.ReceiptTypeRead && e.IsFromMe) {
			warn("leído", a.store.SetUnread(a.canon(ctx, e.Chat, types.EmptyJID).String(), 0))
		}
	case *events.MarkChatAsRead:
		if e.Action.GetRead() {
			warn("leído", a.store.SetUnread(a.canon(ctx, e.JID, types.EmptyJID).String(), 0))
		}
	case *events.Contact:
		warn("contacto", a.store.PutContact(a.canon(ctx, e.JID, types.EmptyJID).String(), e.Action.GetFullName(), ""))
	case *events.PushName:
		warn("contacto", a.store.PutContact(a.canon(ctx, e.JID, types.EmptyJID).String(), "", e.NewPushName))
	case *events.JoinedGroup:
		warn("grupo", a.store.UpsertChat(e.JID.String(), e.Name, true, 0))
	case *events.GroupInfo:
		if e.Name != nil {
			warn("grupo", a.store.UpsertChat(e.JID.String(), e.Name.Name, true, 0))
		}
	}
}

func (p *Phone) history(ctx context.Context, e *events.HistorySync) {
	cli, a := p.client(), p.app
	for _, n := range e.Data.GetPushnames() {
		if j, err := types.ParseJID(n.GetID()); err == nil {
			_ = a.store.PutContact(a.canon(ctx, j, types.EmptyJID).String(), "", n.GetPushname())
		}
	}
	for _, c := range e.Data.GetConversations() {
		j, err := types.ParseJID(c.GetID())
		if err != nil || (j.Server != types.DefaultUserServer && j.Server != types.HiddenUserServer && j.Server != types.GroupServer) {
			continue
		}
		key := a.canon(ctx, j, types.EmptyJID).String()
		_ = a.store.UpsertChat(key, c.GetName(), j.Server == types.GroupServer, int64(c.GetConversationTimestamp()))
		_ = a.store.SetUnread(key, int(c.GetUnreadCount()))
		_ = a.store.SetEphemeral(key, c.GetEphemeralExpiration())
		for _, h := range c.GetMessages() {
			if m, err := cli.ParseWebMessage(j, h.GetMessage()); err == nil {
				if err = a.ingest(ctx, m, false); err != nil {
					p.log.Warnf("historial: %v", err)
				}
			}
		}
	}
	p.mergeLIDs(ctx)
	a.sendChats()
}

// sync pone al día nombres de contactos y grupos tras conectar.
func (p *Phone) sync(ctx context.Context) {
	cli, a := p.client(), p.app
	if cs, err := cli.Store.Contacts.GetAllContacts(ctx); err == nil {
		for j, c := range cs {
			push := c.PushName
			if push == "" {
				push = c.BusinessName
			}
			_ = a.store.PutContact(a.canon(ctx, j, types.EmptyJID).String(), c.FullName, push)
		}
	}
	gctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if gs, err := cli.GetJoinedGroups(gctx); err == nil {
		for _, g := range gs {
			_ = a.store.UpsertChat(g.JID.String(), g.Name, true, 0)
		}
	} else {
		p.log.Warnf("grupos: %v", err)
	}
	p.mergeLIDs(ctx)
	a.setState("connected", "")
}

func (p *Phone) mergeLIDs(ctx context.Context) {
	lids, err := p.app.store.LIDs()
	if err != nil {
		return
	}
	for _, l := range lids {
		if j, err := types.ParseJID(l); err == nil {
			if pn := p.app.canon(ctx, j, types.EmptyJID); pn != j {
				if err = p.app.store.MergeChat(l, pn.String()); err != nil {
					p.log.Warnf("unir chat: %v", err)
				}
			}
		}
	}
}

func (p *Phone) pnForLID(ctx context.Context, lid types.JID) types.JID {
	pn, err := p.client().Store.LIDs.GetPNForLID(ctx, lid)
	if err != nil {
		return types.EmptyJID
	}
	return pn
}

func (p *Phone) Connected() bool { return p.client().IsLoggedIn() }

func (p *Phone) Me() string {
	if id := p.client().Store.ID; id != nil {
		return id.ToNonAD().String()
	}
	return ""
}

func (p *Phone) IsMe(j types.JID) bool {
	s := p.client().Store
	return s.ID != nil && ((j.Server == types.DefaultUserServer && j.User == s.ID.User) ||
		(j.Server == types.HiddenUserServer && j.User != "" && j.User == s.LID.User))
}

func (p *Phone) Send(ctx context.Context, to types.JID, m *waE2E.Message) (string, time.Time, error) {
	r, err := p.client().SendMessage(ctx, to, m)
	return r.ID, r.Timestamp, err
}

func (p *Phone) Upload(ctx context.Context, data []byte, t whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	return p.client().Upload(ctx, data, t)
}

func (p *Phone) Download(ctx context.Context, m *waE2E.Message) ([]byte, error) {
	return p.client().DownloadAny(ctx, m)
}

func (p *Phone) Lookup(ctx context.Context, phone string) (types.JID, error) {
	r, err := p.client().IsOnWhatsApp(ctx, []string{"+" + phone})
	if err != nil {
		return types.EmptyJID, err
	}
	for _, x := range r {
		if x.IsIn {
			if !x.PhoneNumber.IsEmpty() {
				return x.PhoneNumber.ToNonAD(), nil
			}
			return p.app.canon(ctx, x.JID, types.EmptyJID), nil
		}
	}
	return types.EmptyJID, errors.New("ese número no tiene WhatsApp")
}

func unmarshalMsg(raw []byte) (*waE2E.Message, error) {
	m := &waE2E.Message{}
	return m, proto.Unmarshal(raw, m)
}

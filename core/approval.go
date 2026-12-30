package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// pending es un envío, o un cambio en una ficha o en los ajustes, que espera el sí del usuario. Se enseña en el Mac y, si la app lo pide
// porque no hay nadie delante, también en el propio chat de WhatsApp de la cuenta («Tú»).
type pending struct {
	id    string
	by    string   // qué asistente lo pide
	a     *Account // desde la que se pregunta en el móvil; nil si no se puede
	t     target
	from  string
	body  string
	quote string
	file  *Attachment
	kind  string // qué se pregunta: askSend, askContact o askSettings

	// protegidos por hub.mu
	asked bool      // ya se ha empezado a preguntar en el móvil
	msgID string    // mensaje de la pregunta; vacío hasta que sale
	since time.Time // cuándo salió
}

const (
	askSend     = "send"
	askContact  = "contact"
	askSettings = "settings"
)

var (
	errRejected       = errors.New("el usuario ha rechazado el envío. No lo repitas salvo que te lo pida")
	errNoAnswer       = errors.New("el usuario no ha respondido a tiempo y el mensaje no se ha enviado")
	errNotSaved       = errors.New("el usuario no quiere guardar ese cambio. No lo repitas salvo que te lo pida")
	errNotSavedLate   = errors.New("el usuario no ha respondido a tiempo y la ficha no ha cambiado")
	errNotChanged     = errors.New("el usuario no quiere cambiar esos ajustes. No lo repitas salvo que te lo pida")
	errNotChangedLate = errors.New("el usuario no ha respondido a tiempo y los ajustes no han cambiado")
)

const maxPending = 5

// approval es un envío autorizado.
type approval struct {
	body    string       // el texto final, que el usuario puede haber editado en el Mac
	trusted bool         // salió sin preguntar, porque el usuario lo tiene configurado así
	tell    func(string) // cuenta en el móvil cómo ha acabado, si la respuesta vino de allí
}

// approve pregunta al usuario, salvo que haya elegido que a ese chat o a esa persona se le
// escriba sin preguntar. Lo que diga la ficha de la persona manda sobre lo de la cuenta.
func (a *Account) approve(ctx context.Context, t target, body, quote string, f *Attachment) (approval, error) {
	tr := a.store.Trust()
	free := t.free && (f == nil || tr.Mode != trustNone && tr.Files)
	if !t.ask && (free || a.store.Trusts(t.jid.String(), f != nil)) {
		if isAlone(ctx) {
			t.warn = strings.TrimSpace(clientFrom(ctx) + " sigue trabajando solo tras una respuesta que esperaba. " + t.warn)
		} else if a.takeTrusted() {
			return approval{body, true, func(string) {}}, nil
		} else {
			t.warn = strings.TrimSpace(clientFrom(ctx) + " ha enviado muchos mensajes seguidos sin preguntar. " + t.warn)
		}
	}
	p := &pending{a: a, t: t, body: body, quote: quote, file: f, kind: askSend}
	if len(a.hub.linked()) > 1 {
		p.from = a.title() + " · " + a.number()
	}
	msg := map[string]any{"kind": askSend, "from": p.from, "to": t.name, "detail": t.detail, "warn": t.warn, "group": t.group, "text": body, "quote": quote}
	if f != nil {
		msg["file"] = map[string]any{"origin": f.Origin, "path": f.Path, "name": f.Name, "kind": f.Kind, "size": f.Size}
	}
	r, tell, err := a.hub.confirm(ctx, p, msg)
	if err != nil {
		return approval{}, err
	}
	if r.Text != nil {
		body = *r.Text
	}
	return approval{body, false, tell}, nil
}

// confirm hace la pregunta y espera. Solo devuelve sin error si el usuario dice que sí.
func (h *Hub) confirm(ctx context.Context, p *pending, msg map[string]any) (reply, func(string), error) {
	p.id, p.by = newID(), clientFrom(ctx)
	h.mu.Lock()
	if len(h.pending) >= maxPending {
		h.mu.Unlock()
		return reply{}, nil, errors.New("ya hay varias preguntas esperando la respuesta del usuario")
	}
	h.pending[p.id] = p
	h.mu.Unlock()

	msg["ev"], msg["by"], msg["seconds"] = "approve", p.by, int(h.timeout.Seconds())
	r, err := h.ask(ctx, p.id, msg, h.timeout)

	h.mu.Lock()
	delete(h.pending, p.id)
	question := p.msgID
	if question != "" && !r.phone {
		p.a.lapsed = time.Now()
	}
	h.mu.Unlock()
	tell := func(s string) {
		if question != "" {
			go p.a.note(question, s)
		}
	}
	not, no, rejected, late := "no se ha enviado", "no se envía", errRejected, errNoAnswer
	switch p.kind {
	case askSettings:
		not, no, rejected, late = "no se ha cambiado nada", "no se cambia nada", errNotChanged, errNotChangedLate
	case askContact:
		not, no, rejected, late = "no se ha guardado", "no se guarda", errNotSaved, errNotSavedLate
	}
	switch {
	case errors.Is(err, errTimeout):
		tell("Sin respuesta: " + not + ".")
		return reply{}, nil, late
	case err != nil:
		tell(p.by + " lo ha cancelado: " + not + ".")
		return reply{}, nil, err
	case !r.OK:
		tell("De acuerdo, " + no + ".")
		return reply{}, nil, rejected
	}
	return r, tell, nil
}

// askPhone repite la pregunta en el chat del usuario consigo mismo.
func (h *Hub) askPhone(ctx context.Context, id string) {
	h.mu.Lock()
	p := h.pending[id]
	if p == nil || p.a == nil || p.asked {
		h.mu.Unlock()
		return
	}
	p.asked = true
	h.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	msgID, err := p.a.question(ctx, p)
	if err != nil {
		if h.isPending(id) {
			h.emitError(errors.New("No se ha podido pedir la aprobación en tu WhatsApp: " + err.Error()))
		}
		return
	}
	h.mu.Lock()
	still := h.pending[id] != nil
	p.msgID, p.since = msgID, time.Now()
	h.mu.Unlock()
	if !still { // se ha resuelto en el Mac mientras salía
		p.a.note(msgID, "Ya no hace falta: se ha resuelto sin el móvil.")
	}
}

func (h *Hub) isPending(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pending[id] != nil
}

const how = "Responde *sí* o *no* a este mensaje, o reacciona con 👍 o 👎."

// question manda la pregunta, con la misma copia del archivo que se enviaría.
func (a *Account) question(ctx context.Context, p *pending) (string, error) {
	me, err := types.ParseJID(a.wa.Me())
	if err != nil || me.User == "" {
		return "", errors.New("la cuenta no está vinculada")
	}
	// El mensaje va al final: nada de lo que diga puede hacerse pasar por el destinatario.
	var b strings.Builder
	if p.kind != askSend {
		ask := "*" + p.by + map[string]string{askContact: " quiere guardar esto en una ficha", askSettings: " quiere cambiar esto"}[p.kind] + "*\n" + p.t.name + " · " + p.t.detail
		if p.t.warn != "" {
			ask += "\n⚠️ " + p.t.warn
		}
		ask += "\n\n" + how + "\n\n" + p.body
		id, _, err := a.wa.Send(ctx, me, &waE2E.Message{Conversation: &ask})
		return id, err
	}
	b.WriteString("*" + p.by + " quiere enviar esto*\nPara: " + p.t.name)
	if p.t.detail != p.t.name {
		b.WriteString(" (" + p.t.detail + ")")
	}
	if p.from != "" {
		b.WriteString("\nDesde: " + p.from)
	}
	if p.t.warn != "" {
		b.WriteString("\n⚠️ " + p.t.warn)
	}
	if p.quote != "" {
		b.WriteString("\nEn respuesta a: " + oneLine(p.quote))
	}
	if p.file != nil {
		b.WriteString("\nArchivo: " + oneLine(p.file.Name))
	}
	b.WriteString("\n\n" + how)
	if p.body != "" {
		b.WriteString("\n\nTexto:\n" + p.body)
	}
	ask := b.String()
	if p.file != nil {
		sound := p.file.Kind == "audio" || p.file.Kind == "voice"
		caption := ask
		if sound {
			caption = "" // los audios no llevan texto: la pregunta va detrás
		}
		m, err := p.file.message(ctx, a.wa, caption, nil)
		if err != nil {
			return "", err
		}
		id, _, err := a.wa.Send(ctx, me, m)
		if err != nil || !sound {
			return id, err
		}
	}
	id, _, err := a.wa.Send(ctx, me, &waE2E.Message{Conversation: &ask})
	return id, err
}

// note responde a la pregunta en el chat del usuario.
func (a *Account) note(question, s string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	me, err := types.ParseJID(a.wa.Me())
	if err != nil || me.User == "" {
		return
	}
	_, _, _ = a.wa.Send(ctx, me, &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: &s, ContextInfo: &waE2E.ContextInfo{
		StanzaID: &question, Participant: proto.String(me.String()), QuotedMessage: &waE2E.Message{Conversation: proto.String("Pregunta de " + appName)}}}})
}

// receive atiende un mensaje recién llegado.
func (a *Account) receive(ctx context.Context, e *events.Message) error {
	if a.phoneReply(e) {
		return nil
	}
	return a.ingest(ctx, e, true)
}

// phoneReply mira si el mensaje contesta a una pregunta. Solo vale lo escrito en el chat propio
// desde el teléfono, que es siempre el dispositivo 0: ni otras personas, ni WhatsApp Web, ni
// este mismo programa pueden aprobar nada.
func (a *Account) phoneReply(e *events.Message) bool {
	i := e.Info
	if !i.IsFromMe || i.IsGroup || i.Sender.Device != 0 || !a.wa.IsMe(i.Sender) || !a.wa.IsMe(i.Chat) || e.IsEdit {
		return false
	}
	m := e.Message
	question, said := "", ""
	if r := m.GetReactionMessage(); r != nil {
		question, said = r.GetKey().GetID(), r.GetText()
		if question == "" {
			return false
		}
	} else if x := m.GetExtendedTextMessage(); x != nil {
		question, said = x.GetContextInfo().GetStanzaID(), x.GetText()
	} else {
		said = m.GetConversation()
	}
	ok, clear := yesOrNo(said)

	h := a.hub
	h.mu.Lock()
	var mine []*pending
	var p *pending
	for _, x := range h.pending {
		if x.a == a && x.msgID != "" {
			mine = append(mine, x)
			if x.msgID == question {
				p = x
			}
		}
	}
	// Un «sí» suelto solo vale si no hay duda de a qué contesta: una única pregunta, y ninguna
	// otra que se acabe de cerrar mientras el usuario escribía.
	loose := question == "" && clear && len(mine) > 0
	if loose && len(mine) == 1 && time.Since(a.lapsed) > 2*time.Minute {
		p = mine[0]
	}
	early := p != nil && i.Timestamp.Before(p.since.Add(-time.Minute))
	h.mu.Unlock()

	switch {
	case early:
		return false
	case p != nil && clear:
		h.emit(map[string]any{"ev": "cancel", "id": p.id}) // cierra el aviso del Mac
		h.answer(p.id, reply{OK: ok, phone: true})
		return true
	case loose:
		go a.note(mine[len(mine)-1].msgID, "No sé a cuál contestas. Desliza el mensaje para responderle, o reacciona con 👍 o 👎.")
		return true
	}
	return false
}

// yesOrNo entiende la respuesta; clear es falso si no es ni sí ni no.
func yesOrNo(s string) (yes, clear bool) {
	s = strings.TrimRight(strings.TrimSpace(s), "\ufe0f🏻🏼🏽🏾🏿")
	switch strings.Trim(fold(s), " .,!¡") {
	case "si", "👍", "✅":
		return true, true
	case "no", "👎", "❌":
		return false, true
	}
	return false, false
}

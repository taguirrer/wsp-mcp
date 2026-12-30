package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// describe extrae de un mensaje lo que se puede leer y buscar.
func describe(m *waE2E.Message) (d Msg, ctx *waE2E.ContextInfo) {
	switch {
	case m.GetConversation() != "":
		d.Kind, d.Text = "text", m.GetConversation()
	case m.ExtendedTextMessage != nil:
		x := m.ExtendedTextMessage
		d.Kind, d.Text, ctx = "text", x.GetText(), x.ContextInfo
	case m.ImageMessage != nil:
		x := m.ImageMessage
		d.Kind, d.Text, d.Mime, d.Size, ctx = "image", x.GetCaption(), x.GetMimetype(), int64(x.GetFileLength()), x.ContextInfo
	case m.VideoMessage != nil:
		x := m.VideoMessage
		d.Kind, d.Text, d.Mime, d.Size, ctx = "video", x.GetCaption(), x.GetMimetype(), int64(x.GetFileLength()), x.ContextInfo
	case m.PtvMessage != nil:
		x := m.PtvMessage
		d.Kind, d.Mime, d.Size, ctx = "video", x.GetMimetype(), int64(x.GetFileLength()), x.ContextInfo
	case m.AudioMessage != nil:
		x := m.AudioMessage
		d.Kind, d.Mime, d.Size, ctx = "audio", x.GetMimetype(), int64(x.GetFileLength()), x.ContextInfo
		if x.GetPTT() {
			d.Kind = "voice"
		}
	case m.DocumentMessage != nil:
		x := m.DocumentMessage
		d.Kind, d.Text, d.Filename, d.Mime, d.Size, ctx = "document", x.GetCaption(), x.GetFileName(), x.GetMimetype(), int64(x.GetFileLength()), x.ContextInfo
	case m.StickerMessage != nil:
		x := m.StickerMessage
		d.Kind, d.Mime, d.Size, ctx = "sticker", x.GetMimetype(), int64(x.GetFileLength()), x.ContextInfo
	case m.LocationMessage != nil:
		x := m.LocationMessage
		d.Kind, ctx = "location", x.ContextInfo
		d.Text = strings.TrimSpace(fmt.Sprintf("%s %s (%.5f, %.5f)", x.GetName(), x.GetAddress(), x.GetDegreesLatitude(), x.GetDegreesLongitude()))
	case m.ContactMessage != nil:
		d.Kind, d.Text, ctx = "contact", m.ContactMessage.GetDisplayName(), m.ContactMessage.ContextInfo
	case m.ContactsArrayMessage != nil:
		d.Kind, d.Text, ctx = "contact", m.ContactsArrayMessage.GetDisplayName(), m.ContactsArrayMessage.ContextInfo
	default:
		for _, p := range []*waE2E.PollCreationMessage{m.PollCreationMessage, m.PollCreationMessageV2, m.PollCreationMessageV3, m.PollCreationMessageV5, m.PollCreationMessageV6} {
			if p != nil {
				var o []string
				for _, x := range p.GetOptions() {
					o = append(o, x.GetOptionName())
				}
				d.Kind, d.Text, ctx = "poll", p.GetName()+" ["+strings.Join(o, " / ")+"]", p.ContextInfo
			}
		}
	}
	return
}

func hasMedia(kind string) bool {
	switch kind {
	case "image", "video", "audio", "voice", "document", "sticker":
		return true
	}
	return false
}

// canon convierte un identificador en la clave que usamos: sin dispositivo y,
// si se conoce, con el número real en lugar del identificador anónimo (@lid).
func (a *Account) canon(ctx context.Context, j, alt types.JID) types.JID {
	j, alt = j.ToNonAD(), alt.ToNonAD()
	if j.Server != types.HiddenUserServer {
		return j
	}
	if alt.Server == types.DefaultUserServer {
		return alt
	}
	if a.pnForLID != nil {
		if pn := a.pnForLID(ctx, j); !pn.IsEmpty() {
			return pn.ToNonAD()
		}
	}
	return j
}

// marked apunta que el usuario ha marcado un chat como leído o no leído, aquí o en otro dispositivo.
func (a *Account) marked(ctx context.Context, e *events.MarkChatAsRead) error {
	chat := a.canon(ctx, e.JID, types.EmptyJID).String()
	if e.Action.GetRead() {
		return a.store.SetUnread(chat, 0)
	}
	return a.store.MarkUnread(chat)
}

// ingest guarda un mensaje. live distingue los recibidos ahora de los del historial.
func (a *Account) ingest(ctx context.Context, e *events.Message, live bool) error {
	i := e.Info
	if i.Chat.Server != types.DefaultUserServer && i.Chat.Server != types.HiddenUserServer && i.Chat.Server != types.GroupServer {
		return nil // estados, canales y listas de difusión: fuera
	}
	chatAlt := i.SenderAlt
	if i.IsFromMe {
		chatAlt = i.RecipientAlt
	}
	if i.IsGroup {
		chatAlt = types.EmptyJID
	}
	chat, sender := a.canon(ctx, i.Chat, chatAlt).String(), a.canon(ctx, i.Sender, i.SenderAlt).String()
	m := e.Message
	if m == nil {
		return nil
	}

	if p := m.GetProtocolMessage(); p != nil {
		switch p.GetType() {
		case waE2E.ProtocolMessage_REVOKE:
			return a.store.DeleteMsg(chat, p.GetKey().GetID())
		case waE2E.ProtocolMessage_MESSAGE_EDIT:
			d, _ := describe(p.GetEditedMessage())
			return a.store.EditMsg(chat, p.GetKey().GetID(), sender, d.Text)
		case waE2E.ProtocolMessage_EPHEMERAL_SETTING:
			return a.store.SetEphemeral(chat, p.GetEphemeralExpiration())
		}
		return nil
	}

	if r := m.GetReactionMessage(); r != nil && live && !i.IsFromMe && r.GetText() != "" {
		a.hub.arrived(a.id, chat, r.GetKey().GetID(), clip(oneLine(r.GetText()), 8))
		return nil
	}

	d, info := describe(m)
	if d.Kind == "" {
		return nil // reacciones, claves y otros mensajes internos
	}
	d.Chat, d.ID, d.Sender, d.FromMe, d.TS = chat, i.ID, sender, i.IsFromMe, i.Timestamp.Unix()
	if e.IsViewOnce {
		d.Kind, d.Text, d.Filename = "view_once", "", ""
	} else if exp := info.GetExpiration(); exp > 0 {
		d.Expires = d.TS + int64(exp)
		if d.Expires <= time.Now().Unix() {
			return nil
		}
	}
	if hasMedia(d.Kind) {
		// Se guarda el mensaje sin la miniatura: solo hace falta para descargar el archivo.
		c := proto.Clone(m).(*waE2E.Message)
		if c.ImageMessage != nil {
			c.ImageMessage.JPEGThumbnail = nil
		}
		if c.VideoMessage != nil {
			c.VideoMessage.JPEGThumbnail = nil
		}
		if c.DocumentMessage != nil {
			c.DocumentMessage.JPEGThumbnail = nil
		}
		d.Raw, _ = proto.Marshal(c)
	}
	if err := a.store.UpsertChat(chat, "", i.IsGroup, d.TS); err != nil {
		return err
	}
	if !i.IsFromMe && i.PushName != "" {
		_ = a.store.PutContact(sender, "", i.PushName)
	}
	isNew, err := a.store.PutMsg(d)
	if err != nil || !isNew || !live {
		return err
	}
	if exp := info.GetExpiration(); info != nil && exp > 0 {
		_ = a.store.SetEphemeral(chat, exp)
	}
	if i.IsFromMe {
		return a.store.SetUnread(chat, 0)
	}
	err = a.store.AddUnread(chat)
	a.hub.arrived(a.id, chat, "", "")
	return err
}

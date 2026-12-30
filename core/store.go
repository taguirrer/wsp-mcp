package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	_ "modernc.org/sqlite"
)

// Store es la copia local y consultable de los chats. La sesión de WhatsApp
// (claves de cifrado) vive aparte, en session.db, que gestiona whatsmeow.
type Store struct{ db *sql.DB }

type Chat struct {
	JID       string `json:"jid"`
	Name      string `json:"name"`
	IsGroup   bool   `json:"group"`
	LastTS    int64  `json:"last"`
	Unread    int    `json:"unread"` // mensajes sin leer, o markedUnread
	Ephemeral uint32 `json:"-"`
	Allowed   bool   `json:"allowed"`
	Trusted   bool   `json:"trusted"` // se le escribe sin preguntar
}

type Msg struct {
	Chat, ID, Sender, SenderName string
	FromMe                       bool
	TS                           int64
	Kind, Text, Filename, Mime   string
	Size                         int64
	Raw                          []byte
	Expires                      int64
	Deleted, Edited              bool
	ChatName                     string
	Account                      string // solo al juntar resultados de varias cuentas
	Note                         string // por qué un audio no lleva transcripción; no se guarda
}

const schema = `
CREATE TABLE IF NOT EXISTS chats(
  jid TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '', is_group INTEGER NOT NULL DEFAULT 0,
  last_ts INTEGER NOT NULL DEFAULT 0, unread INTEGER NOT NULL DEFAULT 0,
  ephemeral INTEGER NOT NULL DEFAULT 0, allowed INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS messages(
  rowid INTEGER PRIMARY KEY, chat TEXT NOT NULL, id TEXT NOT NULL, sender TEXT NOT NULL,
  from_me INTEGER NOT NULL, ts INTEGER NOT NULL, kind TEXT NOT NULL, text TEXT NOT NULL DEFAULT '',
  filename TEXT NOT NULL DEFAULT '', mime TEXT NOT NULL DEFAULT '', size INTEGER NOT NULL DEFAULT 0,
  raw BLOB, expires INTEGER NOT NULL DEFAULT 0, deleted INTEGER NOT NULL DEFAULT 0,
  edited INTEGER NOT NULL DEFAULT 0, UNIQUE(chat,id));
CREATE INDEX IF NOT EXISTS messages_chat_ts ON messages(chat, ts);
CREATE INDEX IF NOT EXISTS messages_sender ON messages(sender);
CREATE INDEX IF NOT EXISTS messages_expires ON messages(expires) WHERE expires > 0;
CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(text, tokenize='unicode61 remove_diacritics 2');
CREATE TABLE IF NOT EXISTS contacts(jid TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '', push TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS trusted(jid TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS settings(k TEXT PRIMARY KEY, v TEXT NOT NULL);
`

func dsn(path string) string {
	return "file:" + strings.ReplaceAll(path, " ", "%20") +
		"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=secure_delete(1)&_txlock=immediate"
}

func OpenStore(dir string) (*Store, error) {
	db, err := sql.Open("sqlite", dsn(filepath.Join(dir, "messages.db")))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if _, err = db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	_ = os.Chmod(filepath.Join(dir, "messages.db"), 0o600)
	return &Store{db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) tx(f func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if err = f(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (s *Store) Setting(k, def string) string {
	var v string
	if s.db.QueryRow(`SELECT v FROM settings WHERE k=?`, k).Scan(&v) != nil {
		return def
	}
	return v
}

func (s *Store) SetSetting(k, v string) error {
	_, err := s.db.Exec(`INSERT INTO settings VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, k, v)
	return err
}

// Wipe borra chats, mensajes y contactos (al desvincular o cambiar de cuenta).
func (s *Store) Wipe() error {
	return s.tx(func(tx *sql.Tx) error {
		for _, t := range []string{"messages", "messages_fts", "chats", "contacts", "trusted", "settings"} {
			if _, err := tx.Exec(`DELETE FROM ` + t); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) PutContact(jid, name, push string) error {
	_, err := s.db.Exec(`INSERT INTO contacts VALUES(?,?,?) ON CONFLICT(jid) DO UPDATE SET
	  name=CASE WHEN excluded.name<>'' THEN excluded.name ELSE name END,
	  push=CASE WHEN excluded.push<>'' THEN excluded.push ELSE push END`, jid, name, push)
	return err
}

// UpsertChat crea o actualiza un chat. Los valores vacíos no pisan a los existentes.
func (s *Store) UpsertChat(jid, name string, group bool, ts int64) error {
	_, err := s.db.Exec(`INSERT INTO chats(jid,name,is_group,last_ts) VALUES(?,?,?,?) ON CONFLICT(jid) DO UPDATE SET
	  name=CASE WHEN excluded.name<>'' THEN excluded.name ELSE name END,
	  last_ts=MAX(last_ts, excluded.last_ts)`, jid, name, group, ts)
	return err
}

func (s *Store) SetUnread(jid string, n int) error {
	_, err := s.db.Exec(`UPDATE chats SET unread=? WHERE jid=?`, n, jid)
	return err
}

func (s *Store) AddUnread(jid string) error {
	_, err := s.db.Exec(`UPDATE chats SET unread=MAX(unread,0)+1 WHERE jid=?`, jid)
	return err
}

// markedUnread es el valor de unread de un chat ya leído que el usuario ha marcado como no leído.
const markedUnread = -1

// MarkUnread marca un chat como no leído. Si tiene mensajes sin leer, conserva cuántos.
func (s *Store) MarkUnread(jid string) error {
	_, err := s.db.Exec(`UPDATE chats SET unread=? WHERE jid=? AND unread=0`, markedUnread, jid)
	return err
}

func (s *Store) SetEphemeral(jid string, secs uint32) error {
	_, err := s.db.Exec(`UPDATE chats SET ephemeral=? WHERE jid=?`, secs, jid)
	return err
}

// PutMsg guarda un mensaje y devuelve true si no existía.
func (s *Store) PutMsg(m Msg) (isNew bool, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		r, err := tx.Exec(`INSERT INTO messages(chat,id,sender,from_me,ts,kind,text,filename,mime,size,raw,expires)
		  VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(chat,id) DO NOTHING`,
			m.Chat, m.ID, m.Sender, m.FromMe, m.TS, m.Kind, m.Text, m.Filename, m.Mime, m.Size, m.Raw, m.Expires)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n == 0 {
			return nil
		}
		isNew = true
		id, _ := r.LastInsertId()
		return index(tx, id, m.Text+" "+m.Filename)
	})
	return
}

func index(tx *sql.Tx, rowid int64, text string) error {
	if _, err := tx.Exec(`DELETE FROM messages_fts WHERE rowid=?`, rowid); err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO messages_fts(rowid,text) VALUES(?,?)`, rowid, text)
	return err
}

// EditMsg cambia el texto solo si quien edita es quien escribió el original.
func (s *Store) EditMsg(chat, id, sender, text string) error {
	return s.tx(func(tx *sql.Tx) error {
		var rowid int64
		err := tx.QueryRow(`SELECT rowid FROM messages WHERE chat=? AND id=? AND sender=? AND deleted=0`, chat, id, sender).Scan(&rowid)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE messages SET text=?, edited=1 WHERE rowid=?`, text, rowid); err != nil {
			return err
		}
		return index(tx, rowid, text)
	})
}

// DeleteMsg vacía el contenido de un mensaje eliminado por su autor y deja la marca.
func (s *Store) DeleteMsg(chat, id string) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM messages_fts WHERE rowid IN (SELECT rowid FROM messages WHERE chat=? AND id=?)`, chat, id); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE messages SET deleted=1, text='', filename='', raw=NULL WHERE chat=? AND id=?`, chat, id)
		return err
	})
}

// PurgeExpired elimina los mensajes temporales caducados.
func (s *Store) PurgeExpired(now time.Time) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM messages_fts WHERE rowid IN (SELECT rowid FROM messages WHERE expires>0 AND expires<=?)`, now.Unix()); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM messages WHERE expires>0 AND expires<=?`, now.Unix())
		return err
	})
}

// MergeChat pasa todo lo guardado en un identificador anónimo (@lid) al número real.
func (s *Store) MergeChat(from, to string) error {
	if from == to {
		return nil
	}
	return s.tx(func(tx *sql.Tx) error {
		for _, q := range []string{
			`INSERT INTO chats(jid,name,is_group,last_ts,unread,ephemeral,allowed) SELECT ?2,name,is_group,last_ts,unread,ephemeral,allowed FROM chats WHERE jid=?1
			   ON CONFLICT(jid) DO UPDATE SET last_ts=MAX(last_ts,excluded.last_ts), unread=CASE WHEN MAX(unread,excluded.unread)>0 THEN MAX(unread,excluded.unread) ELSE MIN(unread,excluded.unread) END,
			   name=CASE WHEN name='' THEN excluded.name ELSE name END`,
			`UPDATE OR IGNORE messages SET chat=?2 WHERE chat=?1`,
			`UPDATE messages SET sender=?2 WHERE sender=?1`,
			`INSERT OR IGNORE INTO trusted SELECT ?2 FROM trusted WHERE jid=?1`,
			`DELETE FROM trusted WHERE jid=?1 AND ?2=?2`,
			`DELETE FROM messages_fts WHERE rowid IN (SELECT rowid FROM messages WHERE chat=?1) AND ?2=?2`,
			`DELETE FROM messages WHERE chat=?1 AND ?2=?2`,
			`DELETE FROM chats WHERE jid=?1 AND ?2=?2`,
		} {
			if _, err := tx.Exec(q, from, to); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) LIDs() (out []string, err error) {
	rows, err := s.db.Query(`SELECT jid FROM chats WHERE jid LIKE '%@lid' UNION SELECT DISTINCT sender FROM messages WHERE sender LIKE '%@lid'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var j string
		if err = rows.Scan(&j); err != nil {
			return
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// nombre visible: agenda > nombre del chat > nombre público > número
const chatName = `COALESCE(NULLIF(ct.name,''), NULLIF(c.name,''), NULLIF(ct.push,''), '')`

func (s *Store) AllowAll() bool { return s.Setting("allow", "all") == "all" }

func (s *Store) SetAllowed(mode string, jids []string) error {
	if mode != "all" && mode != "list" {
		return fmt.Errorf("modo desconocido %q", mode)
	}
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO settings VALUES('allow',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, mode); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE chats SET allowed=0`); err != nil {
			return err
		}
		for _, j := range jids {
			if _, err := tx.Exec(`UPDATE chats SET allowed=1 WHERE jid=?`, j); err != nil {
				return err
			}
		}
		return nil
	})
}

const permitted = ` (c.allowed=1 OR COALESCE((SELECT v FROM settings WHERE k='allow'),'all')='all') `

func (s *Store) chats(where string, args ...any) ([]Chat, error) {
	rows, err := s.db.Query(`SELECT c.jid,`+chatName+`,c.is_group,c.last_ts,c.unread,c.ephemeral,c.allowed,
	    EXISTS(SELECT 1 FROM trusted t WHERE t.jid=c.jid) FROM chats c LEFT JOIN contacts ct ON ct.jid=c.jid WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Chat
	for rows.Next() {
		var c Chat
		if err = rows.Scan(&c.JID, &c.Name, &c.IsGroup, &c.LastTS, &c.Unread, &c.Ephemeral, &c.Allowed, &c.Trusted); err != nil {
			return nil, err
		}
		if c.Name == "" {
			c.Name = prettyJID(c.JID)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AllChats es para la app (sin filtrar); ListChats es para el MCP (solo permitidos).
func (s *Store) AllChats() ([]Chat, error) { return s.chats(`1 ORDER BY c.last_ts DESC`) }

func (s *Store) ListChats(query string, unreadOnly bool, limit int) ([]Chat, error) {
	all, err := s.chats(permitted + `ORDER BY c.last_ts DESC`)
	if err != nil {
		return nil, err
	}
	var out []Chat
	for _, c := range all {
		if (query == "" || matches(query, c.Name, c.JID)) && (!unreadOnly || c.Unread != 0) {
			if out = append(out, c); len(out) == limit { // -1: todos
				break
			}
		}
	}
	return out, nil
}

// GetChat devuelve el chat solo si el MCP tiene permiso para verlo.
func (s *Store) GetChat(jid string) (Chat, bool) {
	cs, err := s.chats(permitted+`AND c.jid=?`, jid)
	if err != nil || len(cs) == 0 {
		return Chat{}, false
	}
	return cs[0], true
}

type Contact struct{ JID, Name, Push string }

func (s *Store) SearchContacts(query string, limit int) ([]Contact, error) {
	q := `SELECT ct.jid, ct.name, ct.push FROM contacts ct LEFT JOIN chats c ON c.jid=ct.jid
	  WHERE ct.jid LIKE '%@s.whatsapp.net' AND ` + permitted + ` ORDER BY ct.name='' , ct.name`
	rows, err := s.db.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Contact
	for rows.Next() && len(out) < limit {
		var c Contact
		if err = rows.Scan(&c.JID, &c.Name, &c.Push); err != nil {
			return nil, err
		}
		if matches(query, c.Name, c.Push, c.JID) {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// AllContacts es para la app (sin filtrar).
func (s *Store) AllContacts() ([]Contact, error) {
	rows, err := s.db.Query(`SELECT jid,name,push FROM contacts WHERE jid LIKE '%@s.whatsapp.net' AND name||push<>'' ORDER BY name='',name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Contact
	for rows.Next() {
		var c Contact
		if err = rows.Scan(&c.JID, &c.Name, &c.Push); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// HasSent dice si el usuario ha escrito alguna vez a ese número.
func (s *Store) HasSent(jid string) bool {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE chat=? AND from_me=1`, jid).Scan(&n)
	return n > 0
}

func (s *Store) ContactName(jid string) (name string) {
	_ = s.db.QueryRow(`SELECT COALESCE(NULLIF(name,''),push) FROM contacts WHERE jid=?`, jid).Scan(&name)
	return
}

type Group struct {
	Name    string
	Senders []string
}

// GroupsOf devuelve los grupos permitidos en los que ha escrito alguno de esos números, del más
// reciente al más antiguo, y quién más ha escrito en ellos.
func (s *Store) GroupsOf(ns []Number) ([]Group, error) {
	if len(ns) == 0 {
		return nil, nil
	}
	var args []any
	for _, n := range ns {
		args = append(args, n.JID)
	}
	rows, err := s.db.Query(`SELECT c.jid,COALESCE(NULLIF(c.name,''),'Grupo sin nombre'),(SELECT GROUP_CONCAT(DISTINCT x.sender) FROM messages x WHERE x.chat=c.jid)
	  FROM chats c WHERE c.is_group=1 AND `+permitted+` AND c.jid IN (SELECT chat FROM messages WHERE sender IN (?`+strings.Repeat(",?", len(ns)-1)+`)) ORDER BY c.last_ts DESC LIMIT 6`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Group
	for rows.Next() {
		var jid, senders string
		var g Group
		if err = rows.Scan(&jid, &g.Name, &senders); err != nil {
			return nil, err
		}
		g.Senders = strings.Split(senders, ",")
		out = append(out, g)
	}
	return out, rows.Err()
}

// InAgenda indica si la persona está en la agenda del móvil.
func (s *Store) InAgenda(jid string) bool {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM contacts WHERE jid=? AND name<>''`, jid).Scan(&n)
	return n > 0
}

const msgCols = `m.chat,m.id,m.sender,COALESCE(NULLIF(sc.name,''),NULLIF(sc.push,''),''),m.from_me,m.ts,m.kind,m.text,
  m.filename,m.mime,m.size,m.raw,m.expires,m.deleted,m.edited,` + chatName
const msgFrom = ` FROM messages m JOIN chats c ON c.jid=m.chat LEFT JOIN contacts ct ON ct.jid=c.jid LEFT JOIN contacts sc ON sc.jid=m.sender `

func (s *Store) msgs(q string, args ...any) ([]Msg, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Msg
	for rows.Next() {
		var m Msg
		if err = rows.Scan(&m.Chat, &m.ID, &m.Sender, &m.SenderName, &m.FromMe, &m.TS, &m.Kind, &m.Text, &m.Filename,
			&m.Mime, &m.Size, &m.Raw, &m.Expires, &m.Deleted, &m.Edited, &m.ChatName); err != nil {
			return nil, err
		}
		if m.SenderName == "" {
			m.SenderName = prettyJID(m.Sender)
		}
		if m.ChatName == "" {
			m.ChatName = prettyJID(m.Chat)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetMsg(chat, id string) (Msg, bool) {
	ms, err := s.msgs(`SELECT `+msgCols+msgFrom+`WHERE `+permitted+`AND m.chat=? AND m.id=?`, chat, id)
	if err != nil || len(ms) == 0 {
		return Msg{}, false
	}
	return ms[0], true
}

// Messages devuelve los últimos mensajes del intervalo, en orden cronológico.
func (s *Store) Messages(chat string, after, before int64, limit int) ([]Msg, error) {
	if before == 0 {
		before = 1 << 60
	}
	ms, err := s.msgs(`SELECT `+msgCols+msgFrom+`WHERE `+permitted+`AND m.chat=? AND m.ts>=? AND m.ts<?
	  ORDER BY m.ts DESC, m.rowid DESC LIMIT ?`, chat, after, before, limit)
	for i, j := 0, len(ms)-1; i < j; i, j = i+1, j-1 {
		ms[i], ms[j] = ms[j], ms[i]
	}
	return ms, err
}

func (s *Store) Search(query, chat string, after, before int64, limit int) ([]Msg, error) {
	var terms []string
	for _, w := range strings.FieldsFunc(query, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		terms = append(terms, `"`+w+`"*`)
	}
	if len(terms) == 0 {
		return nil, errors.New("la búsqueda necesita al menos una palabra")
	}
	if before == 0 {
		before = 1 << 60
	}
	return s.msgs(`SELECT `+msgCols+msgFrom+`JOIN messages_fts f ON f.rowid=m.rowid WHERE messages_fts MATCH ? AND `+permitted+`
	  AND (?='' OR m.chat=?) AND m.ts>=? AND m.ts<? ORDER BY m.ts DESC LIMIT ?`, strings.Join(terms, " "), chat, chat, after, before, limit)
}

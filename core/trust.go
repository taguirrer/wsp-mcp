package main

import (
	"database/sql"
	"fmt"
	"slices"
	"time"
)

// Envío sin preguntar. De serie está apagado y solo lo enciende el usuario, en la app o
// aprobando lo que le pida el asistente (settings.go). Se decide por cuenta («nunca», unos chats o todos) y
// los archivos se autorizan aparte.

const (
	trustNone = "off"
	trustList = "list"
	trustAll  = "all"

	// Un error o un mensaje malicioso no puede convertirse en un envío masivo: pasado este
	// número de envíos sin preguntar en una cuenta, se vuelve a pedir la aprobación.
	trustMax    = 20
	trustWindow = 10 * time.Minute
)

type Trust struct {
	Mode  string
	Files bool
}

func (s *Store) Trust() Trust {
	t := Trust{Mode: s.Setting("trust", trustNone), Files: s.Setting("trust_files", "") == "1"}
	if t.Mode != trustList && t.Mode != trustAll {
		t.Mode = trustNone
	}
	return t
}

func (s *Store) SetTrust(t Trust) error {
	if t.Mode != trustNone && t.Mode != trustList && t.Mode != trustAll {
		return fmt.Errorf("modo desconocido %q", t.Mode)
	}
	files := ""
	if t.Files {
		files = "1"
	}
	return s.tx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO settings VALUES('trust',?),('trust_files',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, t.Mode, files)
		return err
	})
}

// SetTrusted marca o desmarca un chat. La lista se conserva aunque se cambie de modo.
func (s *Store) SetTrusted(jid string, on bool) error {
	q := `DELETE FROM trusted WHERE jid=?`
	if on {
		q = `INSERT OR IGNORE INTO trusted SELECT jid FROM chats WHERE jid=?`
	}
	_, err := s.db.Exec(q, jid)
	return err
}

// Trusts dice si a ese chat se le puede enviar sin preguntar.
func (s *Store) Trusts(jid string, file bool) bool {
	t := s.Trust()
	if t.Mode == trustNone || file && !t.Files {
		return false
	}
	if t.Mode == trustAll {
		return true
	}
	var n int
	return s.db.QueryRow(`SELECT COUNT(*) FROM trusted WHERE jid=?`, jid).Scan(&n) == nil && n == 1
}

// takeTrusted gasta uno de los envíos sin preguntar de la cuenta; falso si ya no quedan.
func (a *Account) takeTrusted() bool {
	a.hub.mu.Lock()
	defer a.hub.mu.Unlock()
	a.trusted = slices.DeleteFunc(a.trusted, func(t time.Time) bool { return time.Since(t) > trustWindow })
	if len(a.trusted) >= trustMax {
		return false
	}
	a.trusted = append(a.trusted, time.Now())
	return true
}

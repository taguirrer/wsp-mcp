package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Transcribir audios con Musita (github.com/taguirrer/musita), si también está en este Mac. Se usa su servidor
// MCP, que va dentro de la app, trabaja con ella cerrada y no saca el audio del Mac. La transcripción se guarda
// como texto del mensaje: se hace una sola vez, sale en las búsquedas y se borra con él.

const (
	maxHeard    = 20 // audios que se transcriben de una vez, los más recientes
	maxSpeech   = 200_000
	hearRead    = 25 * time.Second // lo que espera una lectura; ChatGPT puede cortar las llamadas al minuto
	hearOne     = 40 * time.Second // cuando se ha pedido ese audio, o es la respuesta que se esperaba
	noSpeech    = "(no se oye ninguna voz)"
	musitaTools = "Contents/MacOS/musita-mcp"
)

// scribe tiene la cola de audios. Van de uno en uno: Musita también los hace así.
type scribe struct {
	find func() string // dónde está el servidor de Musita; vacío si no está
	idle time.Duration // cuánto se deja abierto sin nada que hacer

	mu    sync.Mutex
	jobs  map[string]*hearing
	queue []*hearing
	wake  chan struct{}
	busy  bool
}

// hearing es un audio que se está transcribiendo, o que hace poco no se ha podido.
type hearing struct {
	key  string
	a    *Account
	m    Msg
	done chan struct{}
	// Se leen después de done.
	text string
	err  error
	end  time.Time
}

func newScribe() *scribe {
	return &scribe{find: findMusita, idle: 3 * time.Minute, jobs: map[string]*hearing{}, wake: make(chan struct{}, 1)}
}

// findMusita se mira cada vez: puede instalarse o quitarse con esta app abierta.
func findMusita() string {
	home, _ := os.UserHomeDir()
	for _, dir := range []string{"/Applications", filepath.Join(home, "Applications")} {
		p := filepath.Join(dir, "Musita.app", musitaTools)
		if i, err := os.Stat(p); err == nil && i.Mode().IsRegular() && i.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

func isSpeech(kind string) bool { return kind == "audio" || kind == "voice" }

// hear pone en cada audio lo que se dice en él. Lo que no dé tiempo sigue haciéndose y saldrá en la siguiente lectura.
func (h *Hub) hear(ctx context.Context, a *Account, ms []Msg, patience time.Duration) {
	if h.scribe.find() == "" {
		return
	}
	jobs := map[int]*hearing{}
	for i := len(ms) - 1; i >= 0; i-- {
		m := &ms[i]
		switch {
		case !isSpeech(m.Kind) || m.Text != "" || m.Deleted || len(m.Raw) == 0:
		case m.Size > maxFile:
			m.Note = "demasiado grande para transcribirlo"
		case len(jobs) == maxHeard:
			m.Note = "sin transcribir: usa download_media con este mensaje"
		default:
			jobs[i] = h.scribe.start(h, a, *m)
		}
	}
	t := time.NewTimer(patience)
	defer t.Stop()
	late := false
	for i, j := range jobs {
		if !late {
			select {
			case <-j.done:
			case <-t.C:
				late = true
			case <-ctx.Done():
				late = true
			}
		}
		select {
		case <-j.done:
			if ms[i].Text = j.text; j.err != nil {
				ms[i].Note = "no se ha podido transcribir: " + clip(oneLine(j.err.Error()), 200)
			}
		default:
			ms[i].Note = "se está transcribiendo: vuelve a leerlo en un momento"
		}
	}
}

func (s *scribe) start(h *Hub, a *Account, m Msg) *hearing {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, j := range s.jobs { // lo que ha fallado no se repite en cada lectura
		if !j.end.IsZero() && time.Since(j.end) > 10*time.Minute {
			delete(s.jobs, k)
		}
	}
	key := a.id + "|" + m.Chat + "|" + m.ID
	if j := s.jobs[key]; j != nil {
		return j
	}
	j := &hearing{key: key, a: a, m: m, done: make(chan struct{})}
	s.jobs[key], s.queue = j, append(s.queue, j)
	if !s.busy {
		s.busy = true
		go s.work(h)
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return j
}

// next espera al siguiente audio. Si no llega ninguno en un rato, se termina.
func (s *scribe) next() *hearing {
	for end := time.Now().Add(s.idle); ; {
		s.mu.Lock()
		if len(s.queue) > 0 {
			j := s.queue[0]
			s.queue = s.queue[1:]
			s.mu.Unlock()
			return j
		}
		left := time.Until(end)
		if left <= 0 {
			s.busy = false
			s.mu.Unlock()
			return nil
		}
		s.mu.Unlock()
		select {
		case <-s.wake:
		case <-time.After(left):
		}
	}
}

func (s *scribe) work(h *Hub) {
	m := &musita{}
	defer m.close()
	for j := s.next(); j != nil; j = s.next() {
		began := time.Now()
		text, err := j.listen(h, m, s.find())
		if err == nil {
			err = j.a.store.SetSpeech(j.m.Chat, j.m.ID, text)
		}
		// Al registro, sin el motivo: puede llevar rutas o lo que se dice en el audio.
		if err != nil {
			fmt.Fprintf(h.log, "Musita no ha podido con un audio de %s tras %s\n", size(j.m.Size), time.Since(began).Round(time.Millisecond))
		} else {
			fmt.Fprintf(h.log, "Musita ha transcrito un audio de %s en %s\n", size(j.m.Size), time.Since(began).Round(time.Millisecond))
		}
		s.mu.Lock()
		if j.text, j.err, j.end = text, err, time.Now(); err == nil {
			delete(s.jobs, j.key) // ya está guardado
		}
		s.mu.Unlock()
		close(j.done)
	}
}

func (j *hearing) listen(h *Hub, m *musita, path string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	pm, err := unmarshalMsg(j.m.Raw)
	if err != nil {
		return "", err
	}
	load, stop := context.WithTimeout(ctx, time.Minute)
	data, err := j.a.wa.Download(load, pm)
	stop()
	if err != nil {
		return "", errors.New("no se pudo descargar; puede que WhatsApp ya no guarde el archivo")
	}
	dir := filepath.Join(h.dir, "outbox", newID())
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "audio"+extension(j.m.Mime))
	if err = os.WriteFile(file, data, 0o600); err != nil {
		return "", err
	}
	text, err := m.transcribe(ctx, path, file)
	if errors.Is(err, errMusita) { // se ha cerrado, o se está actualizando
		text, err = m.transcribe(ctx, path, file)
	}
	return text, err
}

// MARK: el servidor de Musita

var errMusita = errors.New("Musita no contesta")

// musita es una conexión con su servidor. La usa solo quien atiende la cola.
type musita struct {
	s    *mcp.ClientSession
	kill context.CancelFunc
}

func (m *musita) close() {
	if m.s != nil {
		_ = m.s.Close()
		m.kill()
		m.s = nil
	}
}

func (m *musita) open(path string) error {
	if m.s != nil {
		return nil
	}
	if path == "" {
		return errMusita
	}
	ctx, kill := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, path)
	cmd.Dir = "/"
	stuck := time.AfterFunc(30*time.Second, kill) // solo para arrancar: después la conexión sigue abierta
	defer stuck.Stop()
	s, err := mcp.NewClient(&mcp.Implementation{Name: appName, Version: version}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		kill()
		return errMusita
	}
	m.s, m.kill = s, kill
	return nil
}

func (m *musita) call(ctx context.Context, tool string, args map[string]any) (string, error) {
	// Musita contesta antes de 40 segundos, aunque sea para decir que no ha terminado.
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	r, err := m.s.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		m.close()
		return "", errMusita
	}
	var b strings.Builder
	for _, c := range r.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	if r.IsError {
		return "", errors.New(b.String())
	}
	return b.String(), nil
}

// Musita contesta con texto para un asistente: una cabecera, un trozo de la transcripción y, al final, si falta algo.
var (
	partRe  = regexp.MustCompile(`(?s)^[^\n]* · id: [^\n]+\n\n(.*)\n\n\[([^\n]*)\]$`)
	moreRe  = regexp.MustCompile(`^There is more: call read_transcript with id "([^"]+)" and offset (\d+)\.$`)
	laterRe = regexp.MustCompile(`Call read_transcript with id "([^"]+)"`)
	startRe = regexp.MustCompile(`^\[0:00:00\] `)
)

func (m *musita) transcribe(ctx context.Context, path, file string) (string, error) {
	if err := m.open(path); err != nil {
		return "", err
	}
	out, err := m.call(ctx, "transcribe_audio", map[string]any{"path": file})
	var b strings.Builder
	for {
		if err != nil {
			if strings.HasPrefix(err.Error(), "No speech was heard") {
				return noSpeech, nil
			}
			return "", err
		}
		next := map[string]any{}
		if p := partRe.FindStringSubmatch(out); p != nil {
			b.WriteString(p[1])
			more := moreRe.FindStringSubmatch(p[2])
			if more == nil && p[2] != "End of the transcript." {
				return "", errors.New("Musita ha contestado algo que no se entiende")
			}
			if more == nil || b.Len() > maxSpeech {
				break
			}
			var from int
			_, _ = fmt.Sscan(more[2], &from)
			next["id"], next["offset"] = more[1], from
		} else if later := laterRe.FindStringSubmatch(out); later != nil {
			next["id"] = later[1]
		} else {
			return "", errors.New("Musita ha contestado algo que no se entiende")
		}
		if err = ctx.Err(); err == nil {
			out, err = m.call(ctx, "read_transcript", next)
		}
	}
	text := strings.TrimSpace(b.String())
	if !strings.Contains(text, "\n") { // en una nota corta, la hora de inicio no dice nada
		text = startRe.ReplaceAllString(text, "")
	}
	if text == "" {
		text = noSpeech
	}
	return text, nil
}

// SetSpeech guarda lo que se dice en un audio. Si entretanto se ha eliminado, no.
func (s *Store) SetSpeech(chat, id, text string) error {
	return s.tx(func(tx *sql.Tx) error {
		var rowid int64
		err := tx.QueryRow(`SELECT rowid FROM messages WHERE chat=? AND id=? AND deleted=0 AND kind IN ('audio','voice')`, chat, id).Scan(&rowid)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("el mensaje ya no está")
		} else if err != nil {
			return err
		}
		if _, err = tx.Exec(`UPDATE messages SET text=? WHERE rowid=?`, text, rowid); err != nil {
			return err
		}
		return index(tx, rowid, text)
	})
}

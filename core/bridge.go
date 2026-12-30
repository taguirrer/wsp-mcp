package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// bridge conecta a un cliente MCP, por su entrada y salida estándar, con la app en marcha.
// Si la app se cierra o se actualiza, el cliente no se entera: el puente vuelve a conectar
// con la siguiente petición y repite el saludo por él.
type bridge struct {
	path string
	open func() // abre la app
	out  io.Writer

	mu      sync.Mutex
	closed  bool                       // el cliente se ha ido
	conn    *net.UnixConn              // nil si no hay conexión
	hello   []byte                     // la petición «initialize» del cliente
	ready   []byte                     // y su «notifications/initialized»
	waiting map[string]json.RawMessage // peticiones sin respuesta
	readers sync.WaitGroup
	resume  map[string][]byte // esperas abiertas: no envían nada, así que se pueden repetir
	retry   time.Duration     // cada cuánto se busca la app si se ha cerrado con esperas abiertas
	give    time.Duration     // y hasta cuándo
}

// frame es lo único que el puente mira de cada mensaje.
type frame struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params struct {
		Name      string          `json:"name"`
		RequestID json.RawMessage `json:"requestId"`
	} `json:"params"`
}

func newBridge(dir string, out io.Writer, open func()) *bridge {
	return &bridge{path: filepath.Join(dir, "mcp.sock"), out: out, open: open, waiting: map[string]json.RawMessage{}, resume: map[string][]byte{}, retry: 2 * time.Second, give: 10 * time.Minute}
}

// openApp abre la misma app a la que pertenece este programa, sin traerla al frente.
func openApp() {
	if exe, err := os.Executable(); err == nil {
		_ = exec.Command("/usr/bin/open", "-g", filepath.Join(filepath.Dir(exe), "..", "..")).Run()
	}
}

func (b *bridge) run(in io.Reader) error {
	b.mu.Lock()
	err := b.connect()
	b.mu.Unlock()
	if err != nil {
		return err
	}
	r := bufio.NewReader(in)
	for {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			b.send(line)
		}
		if err != nil {
			break
		}
	}
	b.mu.Lock()
	b.closed = true
	if b.conn != nil {
		_ = b.conn.CloseWrite()
	}
	b.mu.Unlock()
	b.readers.Wait() // las respuestas que falten
	return nil
}

func (b *bridge) send(line []byte) {
	var f frame
	_ = json.Unmarshal(line, &f)
	b.mu.Lock()
	defer b.mu.Unlock()
	if f.Method == "notifications/cancelled" {
		id := string(f.Params.RequestID)
		delete(b.resume, id)
		if b.conn == nil { // no hay a quién decírselo
			delete(b.waiting, id)
			return
		}
	}
	if b.conn == nil {
		if err := b.connect(); err != nil {
			if f.Method != "" && f.ID != nil {
				b.refuse(f.ID, err.Error())
			}
			return
		}
	}
	switch {
	case f.Method == "initialize":
		b.hello = line
	case f.Method == "notifications/initialized":
		b.ready = line
	}
	if f.Method != "" && f.ID != nil {
		b.waiting[string(f.ID)] = f.ID
	}
	if f.Method == "tools/call" && f.Params.Name == "wait_for_reply" && f.ID != nil {
		b.resume[string(f.ID)] = stampSince(line, time.Now()) // solo se usa al repetirla
	}
	_, _ = b.conn.Write(line) // si falla, receive ve el corte y contesta
}

// connect se llama con mu tomado.
func (b *bridge) connect() error {
	c, err := net.Dial("unix", b.path)
	if err != nil {
		// Recién empezada a actualizar, vuelve sola.
		if fi, e := os.Stat(filepath.Join(filepath.Dir(b.path), updating)); e != nil || time.Since(fi.ModTime()) > 30*time.Second {
			b.open()
		}
		for i := 0; i < 50 && err != nil; i++ {
			time.Sleep(200 * time.Millisecond)
			c, err = net.Dial("unix", b.path)
		}
		if err != nil {
			return errors.New(appName + " no está abierto")
		}
	}
	r := bufio.NewReader(c)
	if b.hello != nil { // reconexión: la app es nueva y hay que presentarse otra vez
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		_, _ = c.Write(b.hello)
		if _, err := r.ReadBytes('\n'); err != nil {
			c.Close()
			return errors.New(appName + " no responde")
		}
		_, _ = c.Write(b.ready)
		_ = c.SetDeadline(time.Time{})
		// Puede ser otra versión, con otras herramientas.
		_, _ = io.WriteString(b.out, `{"jsonrpc":"2.0","method":"notifications/tools/list_changed","params":{}}`+"\n")
	}
	b.conn = c.(*net.UnixConn)
	b.readers.Add(1)
	go b.receive(b.conn, r)
	for id, line := range b.resume {
		b.waiting[id] = json.RawMessage(id)
		_, _ = b.conn.Write(line)
	}
	return nil
}

func (b *bridge) receive(c *net.UnixConn, r *bufio.Reader) {
	defer b.readers.Done()
	defer c.Close()
	for {
		line, err := r.ReadBytes('\n')
		b.mu.Lock()
		if err != nil {
			b.conn = nil
			// No se repite nada por si acaso: podría ser un envío que sí salió.
			for k, id := range b.waiting {
				if b.resume[k] != nil {
					continue
				}
				b.refuse(id, appName+" se ha cerrado antes de contestar. Si era un envío, comprueba el chat antes de repetirlo")
			}
			if len(b.resume) > 0 && !b.closed {
				go b.recover()
			}
			b.mu.Unlock()
			return
		}
		var f frame
		if json.Unmarshal(line, &f) == nil && f.Method == "" {
			delete(b.waiting, string(f.ID))
			delete(b.resume, string(f.ID))
		}
		_, _ = b.out.Write(line)
		b.mu.Unlock()
	}
}

// recover busca la app para seguir con las esperas abiertas. No la abre: si la ha cerrado el
// usuario, sus motivos tendrá; y si se está actualizando, vuelve sola.
func (b *bridge) recover() {
	for end := time.Now().Add(b.give); ; {
		time.Sleep(b.retry)
		b.mu.Lock()
		if b.conn != nil || b.closed || len(b.resume) == 0 {
			b.mu.Unlock()
			return
		}
		if c, err := net.Dial("unix", b.path); err == nil {
			c.Close()
			_ = b.connect()
		} else if time.Now().After(end) {
			for id := range b.resume {
				b.refuse(json.RawMessage(id), appName+" está cerrado y la espera se ha cancelado. Díselo al usuario")
			}
		}
		b.mu.Unlock()
	}
}

// stampSince apunta en la petición cuándo empezó la espera, para que al repetirla no se pierda lo
// que llegó mientras la app estaba cerrada.
func stampSince(line []byte, now time.Time) []byte {
	var m, p, meta map[string]json.RawMessage
	if json.Unmarshal(line, &m) != nil || json.Unmarshal(m["params"], &p) != nil {
		return line
	}
	if p["_meta"] == nil || json.Unmarshal(p["_meta"], &meta) != nil || meta == nil {
		meta = map[string]json.RawMessage{}
	}
	meta[sinceKey], _ = json.Marshal(now.Unix())
	p["_meta"], _ = json.Marshal(meta)
	m["params"], _ = json.Marshal(p)
	out, err := json.Marshal(m)
	if err != nil {
		return line
	}
	return append(out, '\n')
}

// refuse contesta con un error a una petición que la app no va a contestar.
func (b *bridge) refuse(id json.RawMessage, why string) {
	delete(b.waiting, string(id))
	delete(b.resume, string(id))
	m, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32000, "message": why}})
	_, _ = b.out.Write(append(m, '\n'))
}

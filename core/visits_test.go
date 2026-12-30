package main

import (
	"bytes"
	"context"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func (l *logBuffer) wait(t *testing.T, s string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !strings.Contains(l.String(), s); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("falta %q en el registro:\n%s", s, l.String())
		}
	}
}

func TestLogsAssistants(t *testing.T) {
	e := setupBoth(t)
	want(t, e.log.String(), "asistente 1: se conecta test 1\n")
	if _, err := e.cli.ListTools(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	e.call("list_chats", map[string]any{"query": "Ana"})
	if strings.Contains(e.log.String(), "falla") {
		t.Errorf("apunta como fallo lo que va bien:\n%s", e.log.String())
	}
	e.call("read_messages", map[string]any{"chat": "34999888777", "account": "Personal"})
	e.call("list_chats", map[string]any{"account": "Secreta"})
	e.decide = func(map[string]any) *reply { return &reply{} }
	e.call("send_message", map[string]any{"chat": anaJID, "account": "Personal", "text": "texto privado"})
	_, _ = e.cli.CallTool(context.Background(), &mcp.CallToolParams{Name: "nada\nasistente 9: mentira"})
	e.conn.Close()
	e.log.wait(t, "se va tras")
	out := e.log.String()
	want(t, out, "asistente 1: pide la lista de herramientas\n", "read_messages falla a los ", errNoChat.Error(), "list_chats falla a los ", ": otro motivo\n",
		"send_message falla a los ", errRejected.Error(), "(?) falla a los ", "5 llamadas, 4 con error\n")
	for _, s := range []string{"Ana", "Personal", "Secreta", "texto privado", "34999888777", anaJID, "mentira"} {
		if strings.Contains(out, s) {
			t.Errorf("%q no debe estar en el registro:\n%s", s, out)
		}
	}
}

// El puente prueba a conectar para saber si la app está abierta: eso no es un asistente.
func TestLogSkipsProbes(t *testing.T) {
	e := setup(t)
	c, err := net.Dial("unix", filepath.Join(e.hub.dir, "mcp.sock"))
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	e.conn.Close()
	e.log.wait(t, "asistente 1: se va tras")
	time.Sleep(50 * time.Millisecond)
	if strings.Contains(e.log.String(), "asistente 2") {
		t.Error(e.log.String())
	}
}

// Los asistentes con el protocolo anterior se presentan con «initialize».
func TestLogsFormerGreeting(t *testing.T) {
	e := setup(t)
	c, err := net.Dial("unix", filepath.Join(e.hub.dir, "mcp.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, _ = c.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"codex-mcp-client","version":"0.9.1"}}}` + "\n"))
	e.log.wait(t, "asistente 2: se conecta codex-mcp-client 0.9.1\n")
}

func TestDeclared(t *testing.T) {
	for in, out := range map[string]string{"codex-mcp-client": "codex-mcp-client", "26.1215.41732": "26.1215.41732", "": "(?)", "a\nb": "(?)", "«Ana»": "(?)", strings.Repeat("a", 41): "(?)"} {
		if got := declared(in); got != out {
			t.Errorf("%q: %q", in, got)
		}
	}
}

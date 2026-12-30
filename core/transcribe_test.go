package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// Una Musita de mentira: este mismo programa de pruebas, que contesta como la de verdad a lo que
// diga el audio.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_MUSITA") == "" {
		os.Exit(m.Run())
	}
	type in struct {
		Path   string `json:"path,omitempty"`
		ID     string `json:"id,omitempty"`
		Offset int    `json:"offset,omitempty"`
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "musita", Version: "1"}, nil)
	say := func(t string) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: t}}}, nil, nil
	}
	const head = "audio.ogg · 0:00:07 · Cohere Transcribe · whole transcript · id: file-1\n\n"
	mcp.AddTool(s, &mcp.Tool{Name: "transcribe_audio"}, func(_ context.Context, _ *mcp.CallToolRequest, a in) (*mcp.CallToolResult, any, error) {
		b, err := os.ReadFile(a.Path)
		if err != nil {
			return nil, nil, err
		}
		if f, err := os.OpenFile(os.Getenv("FAKE_MUSITA"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			fmt.Fprintln(f, filepath.Base(a.Path))
			f.Close()
		}
		switch what, rest, _ := strings.Cut(string(b), ":"); what {
		case "silencio":
			return nil, nil, fmt.Errorf("No speech was heard in audio.ogg.")
		case "roto":
			return nil, nil, fmt.Errorf("macOS can't decode the audio of audio.ogg.")
		case "largo":
			return say(`audio.ogg (1:00:00) is being transcribed: 40 % done. Call read_transcript with id "file-1" to wait for the rest; don't answer the user from a part.`)
		case "lento":
			time.Sleep(700 * time.Millisecond)
			return say(head + "[0:00:00] " + rest + "\n\n[End of the transcript.]")
		case "raro":
			return say("otra cosa")
		case "muere":
			os.Exit(3)
		default:
			return say(head + "[0:00:00] " + string(b) + "\n\n[End of the transcript.]")
		}
		return nil, nil, nil
	})
	mcp.AddTool(s, &mcp.Tool{Name: "read_transcript"}, func(_ context.Context, _ *mcp.CallToolRequest, a in) (*mcp.CallToolResult, any, error) {
		if a.Offset == 0 {
			return say("audio.ogg · 1:00:00 · Cohere · characters 0–20 of 40 · id: file-1\n\n[0:00:00] Primera parte\n\n\n[There is more: call read_transcript with id \"file-1\" and offset 20.]")
		}
		return say("audio.ogg · 1:00:00 · Cohere · characters 20–40 of 40 · id: file-1\n\n[0:30:00] Segunda parte\n\n[End of the transcript.]")
	})
	_ = s.Run(context.Background(), &mcp.StdioTransport{})
	os.Exit(0)
}

// withMusita hace como si estuviera instalada y devuelve cuántos audios ha recibido.
func withMusita(t *testing.T, e *env) func() int {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "log")
	t.Setenv("FAKE_MUSITA", log)
	e.hub.scribe.find = func() string { return self }
	e.hub.scribe.idle = 300 * time.Millisecond
	return func() int {
		b, _ := os.ReadFile(log)
		return strings.Count(string(b), "\n")
	}
}

func (e *env) voice(id, kind string) {
	e.t.Helper()
	raw, _ := proto.Marshal(&waE2E.Message{AudioMessage: &waE2E.AudioMessage{Mimetype: proto.String("audio/ogg; codecs=opus")}})
	if _, err := e.app.store.PutMsg(Msg{Chat: anaJID, ID: id, Sender: anaJID, TS: time.Now().Unix(), Kind: kind, Mime: "audio/ogg; codecs=opus", Size: 2048, Raw: raw}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) audio(s string) {
	_ = os.WriteFile(filepath.Join(e.hub.dir, "audio.ogg"), []byte(s), 0o600)
}

func TestVoiceNotesAreTranscribedOnce(t *testing.T) {
	e := setup(t)
	heard := withMusita(t, e)
	e.audio("Quedamos el jueves en la estación")
	e.voice("V1", "voice")
	for range 2 {
		out, ok := e.call("read_messages", map[string]any{"chat": anaJID})
		if want(t, out, "<nota de voz, 2 KB> Transcripción: Quedamos el jueves en la estación [V1]"); !ok || strings.Contains(out, "0:00:00") {
			t.Error(out)
		}
	}
	if n := heard(); n != 1 {
		t.Errorf("transcrito %d veces", n)
	}
	out, _ := e.call("search_messages", map[string]any{"query": "estacion"})
	want(t, out, "[V1]")
	out, _ = e.call("status", nil)
	want(t, out, "Musita")
	if l, _ := os.ReadDir(filepath.Join(e.hub.dir, "outbox")); len(l) != 0 {
		t.Error("queda el audio en la carpeta temporal")
	}
	want(t, e.log.String(), "Musita ha transcrito un audio de 2 KB")
	if strings.Contains(e.log.String(), "jueves") {
		t.Error("el registro lleva lo que se dice")
	}
	// Al eliminarlo su autor, también se va lo que decía.
	_ = e.app.store.DeleteMsg(anaJID, "V1")
	if out, _ = e.call("search_messages", map[string]any{"query": "estacion"}); strings.Contains(out, "V1") {
		t.Error(out)
	}
}

func TestSpeechThatNeedsMore(t *testing.T) {
	for _, c := range []struct{ audio, want string }{
		{"largo", "Transcripción: [0:00:00] Primera parte\n    [0:30:00] Segunda parte [V1]"},
		{"silencio", noSpeech},
		{"roto", "(no se ha podido transcribir: macOS can't decode the audio of audio.ogg.)"},
		{"raro", "contestado algo que no se entiende"},
		{"muere", "Musita no contesta"},
	} {
		t.Run(c.audio, func(t *testing.T) {
			e := setup(t)
			heard := withMusita(t, e)
			e.audio(c.audio)
			e.voice("V1", "audio")
			out, _ := e.call("read_messages", map[string]any{"chat": anaJID})
			want(t, out, c.want)
			n := heard()
			if _, _ = e.call("read_messages", map[string]any{"chat": anaJID}); heard() != n {
				t.Error("lo ha repetido en la siguiente lectura")
			}
		})
	}
}

func TestSlowSpeechGoesOn(t *testing.T) {
	e := setup(t)
	withMusita(t, e)
	e.audio("lento:Ya está")
	e.voice("V1", "voice")
	ms, _ := e.app.store.Messages(anaJID, 0, 0, 10)
	e.hub.hear(context.Background(), e.app, ms, 50*time.Millisecond)
	want(t, render(ms, nil), "se está transcribiendo")
	out, _ := e.call("download_media", map[string]any{"chat": anaJID, "message_id": "V1"})
	want(t, out, "Guardado en: ", "Transcripción: Ya está")
	// Tras un rato sin audios se cierra, y vuelve a abrirse con el siguiente.
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		e.hub.scribe.mu.Lock()
		busy := e.hub.scribe.busy
		e.hub.scribe.mu.Unlock()
		if !busy {
			break
		}
		if time.Now().After(end) {
			t.Fatal("no se cierra")
		}
	}
	e.audio("Otra")
	e.voice("V2", "voice")
	out, _ = e.call("read_messages", map[string]any{"chat": anaJID})
	want(t, out, "Transcripción: Otra [V2]")
}

func TestManyAudiosAtOnce(t *testing.T) {
	e := setup(t)
	heard := withMusita(t, e)
	e.audio("Hola")
	for i := range maxHeard + 3 {
		e.voice(fmt.Sprintf("V%02d", i), "voice")
	}
	out, _ := e.call("read_messages", map[string]any{"chat": anaJID})
	want(t, out, "(sin transcribir: usa download_media con este mensaje) [V00]", "Transcripción: Hola [V22]")
	if n := heard(); n != maxHeard {
		t.Errorf("ha transcrito %d", n)
	}
}

func TestWithoutMusita(t *testing.T) {
	e := setup(t)
	e.voice("V1", "voice")
	out, _ := e.call("read_messages", map[string]any{"chat": anaJID})
	want(t, out, "<nota de voz, 2 KB>  [V1]")
	if out, _ = e.call("status", nil); strings.Contains(out, "Musita") {
		t.Error(out)
	}
}

// Con la Musita de este Mac: MUSITA_AUDIO=nota.ogg go test -run TestRealMusita -v
func TestRealMusita(t *testing.T) {
	file := os.Getenv("MUSITA_AUDIO")
	if file == "" {
		t.Skip("necesita MUSITA_AUDIO y Musita instalada")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	e := setup(t)
	if e.hub.scribe.find = findMusita; findMusita() == "" {
		t.Fatal("no está Musita")
	}
	e.audio(string(b))
	e.voice("V1", "voice")
	out, _ := e.call("read_messages", map[string]any{"chat": anaJID})
	t.Log("\n" + out + e.log.String())
	want(t, out, "Transcripción: ")
}

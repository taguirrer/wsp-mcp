// chats-mcp: el motor de la app. La app de macOS lo arranca y lo controla por
// stdin/stdout; los clientes MCP entran por un socket local mediante "bridge".
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// Los pone build.sh, que los lee de app/Info.plist.
var (
	appName = "WSP-MCP"
	version = "0.0.0"
)

const (
	// La carpeta de datos no lleva el nombre de la app, para que cambiarlo no obligue a moverla.
	// Corto: la ruta del socket no puede pasar de 104 caracteres.
	folder = "chats-mcp"
	former = "Local WhatsApp MCP" // hasta la 0.7
	// Mientras se instala una actualización, el puente no debe abrir la app a medio cambiar.
	updating = ".updating"
)

func defaultDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "Application Support", folder)
}

func main() {
	syscall.Umask(0o077)
	dir := flag.String("data", defaultDir(), "carpeta de datos")
	demo := flag.Bool("demo", false, "datos de ejemplo, sin conectar con WhatsApp")
	flag.Parse()
	var err error
	if flag.Arg(0) == "bridge" {
		err = newBridge(*dir, os.Stdout, openApp).run(os.Stdin)
	} else {
		err = serve(*dir, *demo)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "chats-mcp:", err)
		os.Exit(1)
	}
}

func serve(dir string, demo bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if demo && filepath.Clean(dir) == defaultDir() {
		return errors.New("el modo de prueba necesita su propia carpeta (-data)")
	}
	if dir == defaultDir() {
		if err := adoptFormer(filepath.Join(filepath.Dir(dir), former), dir); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(dir, 0o700)

	lock, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("ya hay otra copia de " + appName + " en marcha")
	}

	_ = os.Remove(filepath.Join(dir, updating))
	_ = os.RemoveAll(filepath.Join(dir, "outbox")) // restos de envíos interrumpidos

	h := NewHub(dir, os.Stdout)
	if demo {
		h.connect, demoAnswers = connectDemo, true
		if err = seedDemo(ctx, h); err != nil {
			return err
		}
	} else {
		log := waLog.Zerolog(zerolog.New(os.Stderr).Level(zerolog.WarnLevel).With().Timestamp().Logger())
		h.connect = func(ctx context.Context, a *Account) error { return OpenPhone(ctx, a, log) }
		if err = h.load(ctx); err != nil {
			return err
		}
	}
	defer func() {
		for _, a := range h.all() {
			a.ctl.Close()
			_ = a.store.Close()
		}
		_ = h.people.Close()
	}()
	h.emitAccounts()
	h.sendPeople()
	for _, a := range h.all() {
		go a.ctl.Start(ctx)
	}
	go h.housekeeping(ctx)
	go h.learn(ctx)
	l, err := listenMCP(ctx, h, filepath.Join(dir, "mcp.sock"))
	if err != nil {
		return err
	}
	defer l.Close()

	done := make(chan struct{})
	go func() { h.listen(ctx, os.Stdin); close(done) }()
	select {
	case <-ctx.Done():
	case <-done: // la app se ha cerrado
	}
	return nil
}

// adoptFormer pasa a la carpeta nueva la de cuando la app se llamaba de otra forma, y deja en su
// sitio un enlace: los puentes que ya estén abiertos siguen encontrando el socket.
func adoptFormer(old, dir string) error {
	if _, err := os.Lstat(dir); err == nil {
		return nil
	}
	if fi, err := os.Lstat(old); err != nil || !fi.IsDir() {
		return nil
	}
	lock, err := os.OpenFile(filepath.Join(old, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("la versión anterior, " + former + ", sigue abierta. Ciérrala para pasar aquí tus cuentas")
	}
	if err = os.Rename(old, dir); err != nil {
		return fmt.Errorf("no se han podido traer los datos de la versión anterior: %w", err)
	}
	_ = os.Symlink(dir, old)
	return nil
}

// listenMCP atiende clientes en un socket que solo puede abrir este usuario.
// No hay puerto de red: ni otros equipos ni las páginas web pueden llegar a él.
func listenMCP(ctx context.Context, h *Hub, path string) (net.Listener, error) {
	_ = os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	srv := h.server()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				ctx, v := h.enter(withAlone(ctx))
				defer h.leave(v)
				_ = srv.Run(ctx, &mcp.IOTransport{Reader: c, Writer: c})
			}()
		}
	}()
	return l, nil
}

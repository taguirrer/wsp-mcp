package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

const maxFile = 100 << 20

// Attachment es un archivo ya copiado y listo para enviar. Se aprueba y se envía
// exactamente esta copia, aunque el original cambie entretanto.
type Attachment struct {
	Origin, Path, Name, Mime, Kind string
	Size                           int64
	Thumb                          []byte
	Width, Height, Seconds         uint32
	dir                            string
}

func (f *Attachment) Close() { _ = os.RemoveAll(f.dir) }

func within(path, dir string) bool {
	r, err := filepath.Rel(dir, path)
	return err == nil && r != ".." && !strings.HasPrefix(r, "../")
}

// resolve valida la ruta y devuelve la real, sin enlaces simbólicos.
func (h *Hub) resolve(path string) (string, error) {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		home, _ := os.UserHomeDir()
		path = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("la ruta del archivo debe ser absoluta")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", errors.New("no se encuentra el archivo o " + appName + " no tiene permiso para leerlo")
	}
	base, err := filepath.EvalSymlinks(h.dir)
	if err != nil {
		return "", err
	}
	// Las sesiones y las bases de datos no se pueden enviar nunca; lo descargado de un chat, sí.
	if within(strings.ToLower(real), strings.ToLower(base)) {
		rel, _ := filepath.Rel(base, real)
		if p := strings.Split(rel, "/"); len(p) < 4 || p[0] != "accounts" || p[2] != "downloads" {
			return "", errors.New("los archivos internos de " + appName + " no se pueden enviar")
		}
	}
	st, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("la ruta no es un archivo")
	}
	if st.Size() == 0 || st.Size() > maxFile {
		return "", fmt.Errorf("el archivo debe pesar entre 1 byte y %d MB", maxFile>>20)
	}
	return real, nil
}

func (h *Hub) stage(ctx context.Context, path string, asDocument, voice bool) (f *Attachment, err error) {
	real, err := h.resolve(path)
	if err != nil {
		return nil, err
	}
	f = &Attachment{Origin: real, Name: filepath.Base(real), dir: filepath.Join(h.dir, "outbox", newID())}
	defer func() {
		if err != nil {
			f.Close()
		}
	}()
	if err = os.MkdirAll(f.dir, 0o700); err != nil {
		return nil, err
	}
	f.Path = filepath.Join(f.dir, "original"+filepath.Ext(real))
	if err = copyFile(real, f.Path); err != nil {
		return nil, err
	}
	f.Mime = sniff(f.Path)

	switch {
	case voice:
		err = f.toVoice(ctx)
	case asDocument:
		f.Kind = "document"
	case strings.HasPrefix(f.Mime, "image/") && f.Mime != "image/gif" && f.Mime != "image/svg+xml":
		err = h.convert(ctx, f, "image", ".jpg", "image/jpeg")
	case f.Mime == "video/mp4" || f.Mime == "video/quicktime" || f.Mime == "video/x-m4v":
		err = h.convert(ctx, f, "video", ".mp4", "video/mp4")
	case f.Mime == "audio/mpeg" || f.Mime == "audio/mp4" || f.Mime == "audio/x-m4a" || f.Mime == "audio/aac":
		f.Kind = "audio"
		if f.Mime == "audio/x-m4a" {
			f.Mime = "audio/mp4"
		}
	default:
		f.Kind = "document"
	}
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(f.Path)
	if err != nil {
		return nil, err
	}
	f.Size = st.Size()
	return f, nil
}

// convert pide a la app que prepare la foto o el vídeo con los códecs de macOS:
// orientación correcta, formato compatible y sin ubicación ni otros metadatos.
func (h *Hub) convert(ctx context.Context, f *Attachment, kind, ext, mimeType string) error {
	dst, thumb := filepath.Join(f.dir, "listo"+ext), filepath.Join(f.dir, "miniatura.jpg")
	r, err := h.ask(ctx, newID(), map[string]any{"ev": "prepare", "kind": kind, "src": f.Path, "dst": dst, "thumb": thumb}, 3*time.Minute)
	if err != nil {
		return fmt.Errorf("no se pudo preparar el archivo: %w", err)
	}
	if !r.OK {
		return fmt.Errorf("no se pudo preparar el archivo: %s. Prueba a enviarlo como documento", r.Error)
	}
	f.Thumb, _ = os.ReadFile(thumb)
	f.Path, f.Mime, f.Kind, f.Width, f.Height, f.Seconds = dst, mimeType, kind, r.Width, r.Height, r.Seconds
	return nil
}

func tool(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, d := range []string{"/opt/homebrew/bin/", "/usr/local/bin/"} {
		if _, err := os.Stat(d + name); err == nil {
			return d + name
		}
	}
	return ""
}

func (f *Attachment) toVoice(ctx context.Context) error {
	ff, probe := tool("ffmpeg"), tool("ffprobe")
	if ff == "" || probe == "" {
		return errors.New("las notas de voz necesitan ffmpeg (brew install ffmpeg)")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	dst := filepath.Join(f.dir, "voz.ogg")
	if err := exec.CommandContext(ctx, ff, "-nostdin", "-v", "error", "-protocol_whitelist", "file", "-i", f.Path, "-map", "0:a:0", "-map_metadata", "-1",
		"-ac", "1", "-ar", "48000", "-c:a", "libopus", "-b:a", "32k", dst).Run(); err != nil {
		return errors.New("el archivo no se puede convertir en nota de voz")
	}
	out, _ := exec.CommandContext(ctx, probe, "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", dst).Output()
	secs, _ := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	f.Path, f.Mime, f.Kind, f.Seconds = dst, "audio/ogg; codecs=opus", "voice", uint32(secs+0.5)
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return errors.New(appName + " no tiene permiso para leer ese archivo")
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(in, maxFile+1))
	if e := out.Close(); err == nil {
		err = e
	}
	if err == nil && n > maxFile {
		err = errors.New("el archivo es demasiado grande")
	}
	return err
}

func sniff(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".heic", ".heif":
		return "image/heic"
	case ".mov":
		return "video/quicktime"
	case ".m4v":
		return "video/x-m4v"
	case ".m4a":
		return "audio/mp4"
	}
	if t := mime.TypeByExtension(ext); t != "" {
		t, _, _ = strings.Cut(t, ";")
		return t
	}
	f, err := os.Open(path)
	if err != nil {
		return "application/octet-stream"
	}
	defer f.Close()
	b := make([]byte, 512)
	n, _ := f.Read(b)
	t, _, _ := strings.Cut(http.DetectContentType(b[:n]), ";")
	return t
}

// message sube el archivo cifrado y construye el mensaje que lo referencia.
func (f *Attachment) message(ctx context.Context, wa WA, caption string, ci *waE2E.ContextInfo) (*waE2E.Message, error) {
	data, err := os.ReadFile(f.Path)
	if err != nil {
		return nil, err
	}
	mt := map[string]whatsmeow.MediaType{"image": whatsmeow.MediaImage, "video": whatsmeow.MediaVideo,
		"audio": whatsmeow.MediaAudio, "voice": whatsmeow.MediaAudio}[f.Kind]
	if mt == "" {
		mt = whatsmeow.MediaDocument
	}
	u, err := wa.Upload(ctx, data, mt)
	if err != nil {
		return nil, fmt.Errorf("no se pudo subir el archivo: %w", err)
	}
	str := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	switch f.Kind {
	case "image":
		return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: str(caption), Mimetype: &f.Mime, Width: &f.Width, Height: &f.Height,
			JPEGThumbnail: f.Thumb, URL: &u.URL, DirectPath: &u.DirectPath, MediaKey: u.MediaKey, FileEncSHA256: u.FileEncSHA256,
			FileSHA256: u.FileSHA256, FileLength: &u.FileLength, ContextInfo: ci}}, nil
	case "video":
		return &waE2E.Message{VideoMessage: &waE2E.VideoMessage{Caption: str(caption), Mimetype: &f.Mime, Width: &f.Width, Height: &f.Height,
			Seconds: &f.Seconds, JPEGThumbnail: f.Thumb, URL: &u.URL, DirectPath: &u.DirectPath, MediaKey: u.MediaKey, FileEncSHA256: u.FileEncSHA256,
			FileSHA256: u.FileSHA256, FileLength: &u.FileLength, StreamingSidecar: u.StreamingSidecar, ContextInfo: ci}}, nil
	case "audio", "voice":
		return &waE2E.Message{AudioMessage: &waE2E.AudioMessage{Mimetype: &f.Mime, Seconds: &f.Seconds, PTT: proto.Bool(f.Kind == "voice"),
			URL: &u.URL, DirectPath: &u.DirectPath, MediaKey: u.MediaKey, FileEncSHA256: u.FileEncSHA256, FileSHA256: u.FileSHA256,
			FileLength: &u.FileLength, StreamingSidecar: u.StreamingSidecar, ContextInfo: ci}}, nil
	}
	return &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{Caption: str(caption), Mimetype: &f.Mime, FileName: &f.Name, Title: &f.Name,
		URL: &u.URL, DirectPath: &u.DirectPath, MediaKey: u.MediaKey, FileEncSHA256: u.FileEncSHA256, FileSHA256: u.FileSHA256,
		FileLength: &u.FileLength, ContextInfo: ci}}, nil
}

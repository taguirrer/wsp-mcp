package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Lo que se apunta en el registro de cada asistente: cuándo se conecta, si pide las herramientas,
// cuáles fallan y cuándo se va. Nunca lo que pide ni lo que recibe: el registro se manda a otras personas.

// visit es una conexión de un asistente. Cada vez que el puente vuelve a conectar es otra.
type visit struct {
	n             int64
	start         time.Time
	greeted       atomic.Bool // el puente también conecta solo para ver si la app está abierta
	calls, failed atomic.Int64
}

type visitKey struct{}

func (h *Hub) enter(ctx context.Context) (context.Context, *visit) {
	v := &visit{n: h.visits.Add(1), start: time.Now()}
	return context.WithValue(ctx, visitKey{}, v), v
}

func (h *Hub) leave(v *visit) {
	if v.greeted.Load() {
		h.note(v, "se va tras %s · %d llamadas, %d con error", time.Since(v.start).Round(time.Second), v.calls.Load(), v.failed.Load())
	}
}

func (h *Hub) note(v *visit, format string, args ...any) {
	fmt.Fprintf(h.log, "asistente %d: %s\n", v.n, fmt.Sprintf(format, args...))
}

func (h *Hub) watch(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		v, ok := ctx.Value(visitKey{}).(*visit)
		if !ok {
			return next(ctx, method, req)
		}
		if v.greeted.CompareAndSwap(false, true) {
			who := &mcp.Implementation{}
			if i := clientOf(req); i != nil {
				who = i
			}
			h.note(v, "se conecta %s %s", declared(who.Name), declared(who.Version))
		}
		start := time.Now()
		res, err := next(ctx, method, req)
		switch p := req.GetParams().(type) {
		case *mcp.ListToolsParams:
			h.note(v, "pide la lista de herramientas")
		case *mcp.CallToolParamsRaw:
			v.calls.Add(1)
			why, bad := "", err != nil
			if err != nil {
				why = "petición no válida"
			} else if r, ok := res.(*mcp.CallToolResult); ok && r.IsError {
				why, bad = reason(r.GetError()), true
			}
			if bad {
				v.failed.Add(1)
				h.note(v, "%s falla a los %s: %s", declared(p.Name), time.Since(start).Round(time.Millisecond), why)
			}
		}
		return res, err
	}
}

// clientOf dice quién hace la petición. Desde la versión 2026-07-28 del protocolo no hay saludo: va en cada una.
func clientOf(req mcp.Request) *mcp.Implementation {
	if p, ok := req.GetParams().(*mcp.InitializeParams); ok {
		return p.ClientInfo
	}
	if r, ok := req.(interface{ ClientInfo() *mcp.Implementation }); ok {
		return r.ClientInfo()
	}
	return nil
}

// reason dice por qué ha fallado una herramienta, solo si el texto es siempre el mismo. Los demás
// pueden llevar nombres, teléfonos o rutas.
func reason(err error) string {
	known := []error{errNoChat, errNoAccount, errOffline, errWhich, errSending, errRejected, errNoAnswer, errNotSaved, errNotSavedLate, errNotChanged, errNotChangedLate, errStopped, errOwnChat, errManyWaits, context.Canceled, context.DeadlineExceeded}
	if i := slices.IndexFunc(known, func(k error) bool { return errors.Is(err, k) }); i >= 0 {
		return known[i].Error()
	}
	return "otro motivo"
}

var declaredRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._/+-]{0,39}$`)

// declared deja pasar lo que declara el asistente solo si parece un nombre o una versión.
func declared(s string) string {
	if declaredRe.MatchString(s) {
		return s
	}
	return "(?)"
}

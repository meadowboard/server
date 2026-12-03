package api

import (
	"bufio"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"

	"github.com/meadowboard/server/internal/domain"
)

// RequestIDHeader carries the id the server gave a request
// (specs/operations.md, Logs).
const RequestIDHeader = "Meadowboard-Request-Id"

type requestIDKey struct{}

// RequestIDFrom returns the id the server gave the request, or "".
func RequestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// Observe wraps the server's whole handler. It gives each request a
// UUIDv7, returns it in the Meadowboard-Request-Id header, and logs the
// finished request with its route: route returns the matched route
// pattern, such as /v1/items/{itemId}, or "other". A request id sent by
// the client is ignored. m, when not nil, counts and times the requests;
// upgraded connections such as the sync stream are not counted.
func Observe(next http.Handler, ids domain.IDGenerator, clock domain.Clock, log *slog.Logger, m *Metrics, route func(*http.Request) string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := clock.Now()
		id := ids.NewID().String()
		w.Header().Set(RequestIDHeader, id)
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		routeName := route(r)
		next.ServeHTTP(sw, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
		elapsed := clock.Now().Sub(start)
		if sw.status != http.StatusSwitchingProtocols {
			m.request(r.Method, routeName, sw.status, elapsed.Seconds())
		}
		log.LogAttrs(r.Context(), slog.LevelInfo, "request",
			slog.String("method", r.Method),
			slog.String("route", routeName),
			slog.Int("status", sw.status),
			slog.Int64("duration_ms", elapsed.Milliseconds()),
			slog.String("request_id", id))
	})
}

// Route returns the API route pattern that serves r, such as
// /v1/items/{itemId}, or "other" when no route matches.
func (a *API) Route(r *http.Request) string {
	_, pattern := a.mux.Handler(r)
	return RoutePattern(pattern)
}

// RoutePattern turns a ServeMux pattern such as "GET /v1/items/{itemId}"
// into its path. Catch-all patterns, which answer 404, become "other".
func RoutePattern(pattern string) string {
	if _, path, ok := strings.Cut(pattern, " "); ok {
		pattern = path
	}
	if pattern == "" || strings.HasSuffix(pattern, "/") {
		return "other"
	}
	return pattern
}

// statusWriter records the status of a response. It keeps the writer's
// optional interfaces that the server uses: flushing and hijacking.
type statusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (w *statusWriter) WriteHeader(status int) {
	if !w.wroteHeader {
		w.status, w.wroteHeader = status, true
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	w.wroteHeader = true
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("api: the response writer can't be hijacked")
	}
	w.status, w.wroteHeader = http.StatusSwitchingProtocols, true
	return h.Hijack()
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

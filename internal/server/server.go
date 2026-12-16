// Package server is echo-lab's local HTTP API. It is meant to run on the
// user's own machine and answer a browser on the same machine: it only
// accepts requests addressed to a loopback host name, refuses
// cross-origin writes, caps every body and every computation, and keeps
// nothing on disk.
//
// Quick requests (a scene summary, the paths to one listener, an impulse
// response, a clap to listen to) are answered directly. Grids, experiments and comparisons run
// as jobs on a small fixed pool, report progress as server-sent events and
// can be cancelled. A new job with the same key as an older one replaces
// it, so a client that resubmits as the user drags a listener never has
// stale work holding the CPU.
//
// Given the built page in Config.UI, it also serves the browser front end
// at /, under its own content security policy.
package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/not0aag/echo-lab/experiment"
)

// Config sets the server's limits. The zero value of a field means its
// default.
type Config struct {
	// Running is how many jobs compute at once (default 1: a grid already
	// uses every core).
	Running int
	// Queued is how many jobs may wait to start (default 8).
	Queued int
	// Kept is how many jobs, finished or not, are remembered (default 32).
	Kept int
	// Scenes is how many uploaded scenes are kept (default 16).
	Scenes int
	// MaxCells caps a grid, per variant (default 250 000).
	MaxCells int
	// MaxOrder caps the number of reflections asked for (default 4).
	MaxOrder int
	// MaxRays caps the guided search's rays (default 200 000).
	MaxRays int
	// MaxAudioSeconds caps a recording sent to be rendered (default 60).
	MaxAudioSeconds float64
	// Logger receives one line per request. Nil means no logging.
	Logger *slog.Logger
	// UI is the browser front end, served at /. Nil serves only the API.
	UI fs.FS
}

func (c Config) withDefaults() Config {
	def := func(v *int, d int) {
		if *v <= 0 {
			*v = d
		}
	}
	def(&c.Running, 1)
	def(&c.Queued, 8)
	def(&c.Kept, 32)
	def(&c.Scenes, 16)
	def(&c.MaxCells, 250_000)
	def(&c.MaxOrder, 4)
	def(&c.MaxRays, 200_000)
	if c.MaxAudioSeconds <= 0 {
		c.MaxAudioSeconds = 60
	}
	c.Kept = max(c.Kept, c.Running+c.Queued+1)
	return c
}

// Server is the HTTP handler. Create one with New and stop it with Close.
type Server struct {
	cfg     Config
	scenes  *scenes
	jobs    *jobs
	quick   chan struct{} // slots for requests answered directly
	handler http.Handler
}

// New makes a server and starts its job workers.
func New(cfg Config) *Server {
	cfg = cfg.withDefaults()
	s := &Server{
		cfg:    cfg,
		scenes: newScenes(cfg.Scenes),
		jobs:   newJobs(cfg.Running, cfg.Queued, cfg.Kept),
		quick:  make(chan struct{}, 2),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/version", s.version)
	mux.HandleFunc("POST /api/scenes", s.addScene)
	mux.HandleFunc("GET /api/scenes", s.listScenes)
	mux.HandleFunc("GET /api/scenes/{id}", s.getScene)
	mux.HandleFunc("GET /api/scenes/{id}/scene", s.sceneFile)
	mux.HandleFunc("POST /api/scenes/{id}/paths", s.paths)
	mux.HandleFunc("POST /api/scenes/{id}/impulse", s.impulse)
	mux.HandleFunc("POST /api/scenes/{id}/render", s.render)
	mux.HandleFunc("POST /api/jobs", s.submit)
	mux.HandleFunc("GET /api/jobs", s.listJobs)
	mux.HandleFunc("GET /api/jobs/{id}", s.getJob)
	mux.HandleFunc("DELETE /api/jobs/{id}", s.cancelJob)
	mux.HandleFunc("GET /api/jobs/{id}/events", s.events)
	mux.HandleFunc("GET /api/jobs/{id}/result", s.result)
	mux.HandleFunc("GET /api/jobs/{id}/map.png", s.levelMap)
	mux.HandleFunc("POST /api/scenes/{id}/listen", s.listen)
	mux.HandleFunc("GET /api/examples", s.listExamples)
	mux.HandleFunc("GET /api/examples/{name}", s.example)
	notFound := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fail(w, http.StatusNotFound, "not_found", "no such endpoint: %s %s", r.Method, r.URL.Path)
	})
	mux.Handle("/", notFound)
	if cfg.UI != nil {
		mux.Handle("GET /", ui(cfg.UI))
	}

	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fail(w, http.StatusForbidden, "cross_origin", "requests from another site are refused")
	}))
	s.handler = s.logged(loopbackOnly(headers(cop.Handler(mux))))
	return s
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.handler.ServeHTTP(w, r) }

// Close cancels every job, ends every event stream and waits for the
// workers to stop. Register it with http.Server.RegisterOnShutdown so that
// Shutdown does not wait on streams that never end by themselves.
func (s *Server) Close() { s.jobs.close() }

// CheckAddr reports whether addr is a loopback address to listen on.
// Listening anywhere else would expose the engine to the network.
func CheckAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("%s is not a loopback address; use 127.0.0.1 or localhost", addr)
}

// loopbackOnly refuses requests whose Host header names anything but this
// machine. A browser sends the name it looked up, so this stops a web page
// that points its own domain at 127.0.0.1 (DNS rebinding) from reaching
// the API.
func loopbackOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.Trim(strings.ToLower(host), "[]")
		ip := net.ParseIP(host)
		if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			fail(w, http.StatusForbidden, "host", "this server only answers requests for localhost")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

// Unwrap lets http.ResponseController reach Flush and SetWriteDeadline.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// logged writes one line per request: method, path (never the query),
// status, size and time taken. Bodies are not logged.
func (s *Server) logged(next http.Handler) http.Handler {
	if s.cfg.Logger == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		s.cfg.Logger.Info("request", "method", r.Method, "path", r.URL.Path, "status", sw.status,
			"bytes", sw.bytes, "ms", time.Since(start).Milliseconds())
	})
}

// apiError is the body of every error response.
type apiError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func fail(w http.ResponseWriter, status int, code, format string, args ...any) {
	var e apiError
	e.Error.Code, e.Error.Message = code, fmt.Sprintf(format, args...)
	writeJSON(w, status, e)
}

// readBody reads the whole request body, up to limit bytes. On failure it
// has already written the error response.
func readBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		fail(w, http.StatusRequestEntityTooLarge, "too_large", "the request body is over %d bytes", tooBig.Limit)
		return nil, false
	case err != nil:
		fail(w, http.StatusBadRequest, "bad_request", "reading the request: %v", err)
		return nil, false
	}
	return b, true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	// Encode first: once the status line is out, a value that cannot be
	// encoded would leave the client with a success code and no body.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		if _, isErr := v.(apiError); isErr {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		fail(w, http.StatusInternalServerError, "internal", "the result could not be encoded: %v", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes()) // a broken connection has nowhere to be reported
}

// wantJSON checks the request says it sends JSON. Requiring it also means
// a browser will not send the request cross-origin without asking first.
func wantJSON(w http.ResponseWriter, r *http.Request) bool {
	return wantType(w, r, "application/json")
}

func wantType(w http.ResponseWriter, r *http.Request, types ...string) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err == nil {
		for _, t := range types {
			if mt == t {
				return true
			}
		}
	}
	fail(w, http.StatusUnsupportedMediaType, "content_type", "send the body as %s", strings.Join(types, " or "))
	return false
}

// decode reads a JSON body of at most limit bytes into v, refusing
// unknown fields and anything after the value. On failure it has already
// written the error response.
func decode(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	if !wantJSON(w, r) {
		return false
	}
	b, ok := readBody(w, r, limit)
	if !ok {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil && dec.More() {
		err = errors.New("unexpected data after the JSON value")
	}
	if err != nil {
		fail(w, http.StatusBadRequest, "bad_request", "%v", err)
		return false
	}
	return true
}

func (s *Server) version(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, experiment.ThisEngine())
}

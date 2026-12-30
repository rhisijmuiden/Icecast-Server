// Package server is the HTTP side of the panel: the JSON API of
// API_CONTRACT.md and the embedded frontend.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/collector"
	"github.com/rhisijmuiden/icecast-server/panel/internal/icecast"
	"github.com/rhisijmuiden/icecast-server/panel/internal/iceconf"
	"github.com/rhisijmuiden/icecast-server/panel/internal/mailer"
	"github.com/rhisijmuiden/icecast-server/panel/internal/state"
	"github.com/rhisijmuiden/icecast-server/panel/internal/store"
	"github.com/rhisijmuiden/icecast-server/panel/internal/update"
)

type Server struct {
	Version    string
	StateDir   string
	TrustProxy bool
	Port       int // own port, refused as Icecast port
	File       *iceconf.File
	State      *state.Store
	Icecast    *icecast.Client
	Store      *store.Store
	Mailer     *mailer.Mailer
	Collector  *collector.Collector
	Updates    *update.Checker

	started  time.Time
	sessions *sessions
	limiter  *limiter
	playing  players
	// changeMu keeps session checks out of the moment between writing new
	// credentials and moving the current session to them.
	changeMu sync.RWMutex
}

// apiError is the error format of the contract.
type apiError struct {
	status     int
	Code       string `json:"code"`
	Field      string `json:"field,omitempty"`
	Detail     string `json:"errorDetail,omitempty"`
	RetryAfter int    `json:"retryAfter,omitempty"`
}

func (e apiError) Error() string { return e.Code + " " + e.Field + " " + e.Detail }

// errPasswordAgain: a stored password only goes to the server it was entered for.
var errPasswordAgain = apiError{status: 422, Code: "password_again", Field: "password"}

func invalid(field string) error { return apiError{status: 422, Code: "invalid", Field: field} }

var (
	errNotFound = apiError{status: 404, Code: "not_found"}
	errBusy     = apiError{status: 409, Code: "busy"}
)

func toAPIError(err error) apiError {
	if e, ok := errors.AsType[apiError](err); ok {
		return e
	}
	var tooBig *http.MaxBytesError
	switch {
	case errors.Is(err, icecast.ErrDown), errors.Is(err, icecast.ErrUnauthorized):
		return apiError{status: 502, Code: "icecast_down"}
	case errors.Is(err, icecast.ErrNotFound), errors.Is(err, iceconf.ErrNotFound):
		return errNotFound
	case errors.As(err, &tooBig):
		return apiError{status: 422, Code: "invalid", Detail: "too large"}
	}
	return apiError{status: 500, Code: "internal"}
}

type handler func(w http.ResponseWriter, r *http.Request) error

// Handler builds the routes. web holds the frontend.
func (s *Server) Handler(web fs.FS, reloadAssets bool) http.Handler {
	s.started, s.sessions, s.limiter = time.Now(), newSessions(), newLimiter()
	api := http.NewServeMux()
	open := func(pattern string, h handler) { api.Handle(pattern, s.wrap(h, false)) }
	auth := func(pattern string, h handler) { api.Handle(pattern, s.wrap(h, true)) }

	open("POST /api/login", s.login)
	open("POST /api/logout", s.logout)
	auth("GET /api/session", s.getSession)

	auth("GET /api/overview", s.overview)
	auth("GET /api/stats", s.stats)
	auth("GET /api/stats.csv", s.statsCSV)
	auth("GET /api/titles", s.titles)
	auth("GET /api/listen", s.listen)
	auth("GET /api/mounts/listeners", s.listeners)
	auth("POST /api/mounts/kick-listener", s.kickListener)
	auth("POST /api/mounts/kick-source", s.kickSource)

	auth("GET /api/mounts", s.getMounts)
	auth("POST /api/mounts", s.postMount)
	auth("PUT /api/mounts", s.putMount)
	auth("DELETE /api/mounts", s.deleteMount)
	auth("GET /api/relays", s.getRelays)
	auth("POST /api/relays", s.postRelay)
	auth("PUT /api/relays", s.putRelay)
	auth("DELETE /api/relays", s.deleteRelay)
	auth("POST /api/relays/test", s.testRelay)

	auth("GET /api/passwords", s.getPasswords)
	auth("PUT /api/passwords", s.putPassword)
	auth("PUT /api/admin-user", s.putAdminUser)
	auth("GET /api/settings", s.getSettings)
	auth("PUT /api/settings", s.putSettings)

	auth("GET /api/mail", s.getMail)
	auth("PUT /api/mail", s.putMail)
	auth("POST /api/mail/test", s.testMail)
	auth("POST /api/mail/dkim", s.newDKIM)

	auth("GET /api/backups", s.getBackups)
	auth("POST /api/backups/restore", s.restoreBackup)
	auth("POST /api/backup/export", s.exportBackup)
	auth("POST /api/backup/import", s.importBackup)
	auth("GET /api/logs", s.logs)

	auth("GET /api/info", s.info)
	auth("GET /api/update", s.getUpdate)
	auth("POST /api/update/check", s.checkUpdate)
	auth("PUT /api/update/channel", s.putChannel)
	auth("POST /api/update/install", s.installUpdate)
	auth("POST /api/restart", s.restart)
	open("/api/", func(http.ResponseWriter, *http.Request) error { return errNotFound })

	mux := http.NewServeMux()
	mux.Handle("/api/", api)
	mux.Handle("/", newAssets(web, reloadAssets))
	return securityHeaders(mux)
}

const csp = "default-src 'self'; img-src 'self' data:; media-src 'self' http: https: blob:; " +
	"style-src 'self' 'unsafe-inline'; script-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

const (
	maxBody       = 64 << 10
	maxImportBody = 5 << 20
)

// wrap adds the rules that hold for every API call.
func (s *Server) wrap(h handler, needSession bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		defer func() {
			if p := recover(); p != nil {
				slog.Error("panic", "path", r.URL.Path, "err", p, "stack", string(debug.Stack()))
				writeError(w, apiError{status: 500, Code: "internal"})
			}
		}()
		limit := int64(maxBody)
		if r.URL.Path == "/api/backup/import" {
			limit = maxImportBody
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Panel") != "1" {
			writeError(w, apiError{status: 403, Code: "csrf"})
			return
		}
		if needSession {
			if ok, err := s.loggedIn(r); err != nil {
				slog.Error("cannot read icecast.xml", "err", err)
				writeError(w, apiError{status: 500, Code: "internal"})
				return
			} else if !ok {
				writeError(w, apiError{status: 401, Code: "unauthorized"})
				return
			}
		}
		if err := h(w, r); err != nil {
			e := toAPIError(err)
			if e.status == 500 {
				slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
			}
			writeError(w, e)
		}
	})
}

func (s *Server) loggedIn(r *http.Request) (bool, error) {
	t := token(r)
	if t == "" {
		return false, nil
	}
	s.changeMu.RLock()
	defer s.changeMu.RUnlock()
	conf, err := s.File.Load()
	if err != nil {
		return false, err
	}
	return s.sessions.valid(t, conf, time.Now()), nil
}

func writeError(w http.ResponseWriter, e apiError) {
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(e.RetryAfter))
	}
	writeJSON(w, e.status, map[string]apiError{"error": e})
}

func writeJSON(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("client gone", "err", err)
	}
	return nil
}

func ok(w http.ResponseWriter, v any) error { return writeJSON(w, 200, v) }

func noContent(w http.ResponseWriter) error { w.WriteHeader(204); return nil }

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return err
		}
		var wrongType *json.UnmarshalTypeError
		if errors.As(err, &wrongType) {
			return invalid(wrongType.Field)
		}
		return invalid("")
	}
	if _, err := dec.Token(); err != io.EOF {
		return invalid("")
	}
	return nil
}

// portsFree tries every new port. Icecast stops completely when a reload leaves
// it without a usable port, and that would take all streams off air.
func portsFree(old, next map[int]iceconf.Listen) error {
	for port, l := range next {
		if _, inUse := old[port]; inUse {
			continue
		}
		t, err := net.Listen("tcp", net.JoinHostPort(l.Bind, strconv.Itoa(port)))
		if err != nil {
			slog.Warn("new port refused", "port", port, "err", err)
			return invalid("port")
		}
		t.Close()
	}
	return nil
}

// change edits icecast.xml and lets the running server take it over. An
// Icecast that is down is not an error: it reads the file when it starts.
func (s *Server) change(r *http.Request, reason string, fn func(*iceconf.Config) (*iceconf.Config, error)) (restartRequired bool, err error) {
	s.changeMu.Lock()
	before, after, err := s.File.Update(reason, func(c *iceconf.Config) (*iceconf.Config, error) {
		old := c.Listens()
		next, err := fn(c)
		if err != nil {
			return nil, err
		}
		return next, portsFree(old, next.Listens())
	})
	if err == nil {
		s.sessions.rebind(token(r), after)
	}
	s.changeMu.Unlock()
	if err != nil {
		return false, err
	}
	slog.Info("configuration changed", "reason", reason, "from", s.clientIP(r))
	// Finish the reload even when the browser goes away.
	ctx := context.WithoutCancel(r.Context())
	listening, err := s.Icecast.Reload(ctx, icecast.EndpointOf(before), icecast.EndpointOf(after))
	if err != nil {
		slog.Warn("saved, but icecast did not confirm the reload", "err", err)
		return false, nil // not running: it reads the new file when it starts
	}
	if listening && before.RestartKey() == after.RestartKey() {
		return false, nil
	}
	return true, s.needRestart(ctx)
}

// needRestart remembers that the running Icecast has to restart.
func (s *Server) needRestart(ctx context.Context) error {
	st, err := s.Icecast.Stats(ctx, 2*time.Second)
	if err != nil {
		return nil // not running
	}
	return s.State.Update(func(x *state.Settings) error { x.RestartPending = st.ServerStart; return nil })
}

// restartPending is true until the running Icecast has a new start time.
func (s *Server) restartPending(ctx context.Context) bool {
	since := s.State.Get().RestartPending
	if since == 0 {
		return false
	}
	st, err := s.Icecast.Stats(ctx, 2*time.Second)
	if err != nil {
		return false // not running: the next start reads the new file
	}
	if st.ServerStart == since {
		return true
	}
	if err := s.State.Update(func(x *state.Settings) error { x.RestartPending = 0; return nil }); err != nil {
		slog.Error("cannot save settings", "err", err)
	}
	return false
}

// edit is change for the common case of an in-place edit.
func (s *Server) edit(r *http.Request, reason string, fn func(*iceconf.Config) error) (bool, error) {
	return s.change(r, reason, func(c *iceconf.Config) (*iceconf.Config, error) { return c, fn(c) })
}

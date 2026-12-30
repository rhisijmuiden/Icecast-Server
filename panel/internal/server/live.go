package server

import (
	"encoding/csv"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/icecast"
	"github.com/rhisijmuiden/icecast-server/panel/internal/iceconf"
	"github.com/rhisijmuiden/icecast-server/panel/internal/store"
)

func (s *Server) login(w http.ResponseWriter, r *http.Request) error {
	var in struct{ User, Password string }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	conf, err := s.File.Load()
	if err != nil {
		return err
	}
	if err := s.checkPassword(r, conf, in.User, in.Password); err != nil {
		slog.Warn("login refused", "from", s.clientIP(r))
		return err
	}
	slog.Info("login", "from", s.clientIP(r))
	s.setCookie(w, r, s.sessions.create(conf, time.Now()), int(sessionMax/time.Second))
	return noContent(w)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) error {
	s.sessions.remove(token(r))
	s.setCookie(w, r, "", -1)
	return noContent(w)
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) error {
	conf, err := s.File.Load()
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"user": conf.AdminUser(), "host": conf.Hostname(), "version": s.Version,
		"setupNeeded": conf.SetupNeeded(), "restartRequired": s.restartPending(r.Context())})
}

type mountView struct {
	Path        string `json:"path"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Genre       string `json:"genre"`
	Live        bool   `json:"live"`
	Relay       bool   `json:"relay"`
	Configured  bool   `json:"configured"`
	Title       string `json:"title"`
	ContentType string `json:"contentType"`
	Format      string `json:"format"`
	Bitrate     *int   `json:"bitrate"`
	Listeners   int    `json:"listeners"`
	Peak        int    `json:"peak"`
	Since       *int64 `json:"since"`
	ListenURL   string `json:"listenUrl"`
	Spark       []*int `json:"spark"`
}

type overview struct {
	Online        bool   `json:"online"`
	Host          string `json:"host"`
	ServerStart   *int64 `json:"serverStart"`
	Listeners     int    `json:"listeners"`
	PeakToday     int    `json:"peakToday"`
	BandwidthKbps int    `json:"bandwidthKbps"`
	SourcesActive int    `json:"sourcesActive"`
	MountsTotal   int    `json:"mountsTotal"`
	PublicURL     string `json:"publicUrl"`
	// RestartRequired: a saved change waits for a restart of Icecast.
	RestartRequired bool         `json:"restartRequired"`
	Mounts          []*mountView `json:"mounts"`
}

// publicBase is Icecast's address as this browser can reach it.
func publicBase(r *http.Request, conf *iceconf.Config) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(r.Host); err == nil {
		host = h
	} else if len(host) > 2 && host[0] == '[' {
		host = host[1 : len(host)-1]
	}
	if !validHost(host) {
		host = conf.Hostname()
	}
	l := conf.Listen()
	return l.Scheme() + "://" + net.JoinHostPort(host, strconv.Itoa(l.Port))
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) error {
	conf, err := s.File.Load()
	if err != nil {
		return err
	}
	now := time.Now()
	base := publicBase(r, conf)
	out := overview{Host: conf.Hostname(), PublicURL: base + "/", Mounts: []*mountView{}}
	sparks, err := s.Store.Sparks(now)
	if err != nil {
		return err
	}
	byPath := map[string]*mountView{}
	view := func(path string) *mountView {
		v := byPath[path]
		if v == nil {
			v = &mountView{Path: path, ListenURL: base + (&url.URL{Path: path}).EscapedPath(), Spark: sparks[path]}
			if v.Spark == nil {
				v.Spark = sparks[""]
			}
			byPath[path] = v
			out.Mounts = append(out.Mounts, v)
		}
		return v
	}
	for _, m := range conf.Mounts() {
		v := view(m.Path)
		v.Configured, v.Name, v.Description, v.Genre = true, m.Name, m.Description, m.Genre
	}
	for _, m := range conf.Relays() {
		view(m.Mount).Relay = true
	}
	st, err := s.Icecast.Stats(r.Context(), 2*time.Second)
	if err != nil && !errors.Is(err, icecast.ErrDown) && !errors.Is(err, icecast.ErrUnauthorized) {
		slog.Warn("unexpected answer from icecast", "err", err)
	}
	if err == nil {
		out.Online = true
		out.ServerStart = &st.ServerStart
		out.BandwidthKbps = s.Collector.Kbps()
		for _, src := range st.Sources {
			v := view(src.Mount)
			v.Live = src.Live
			if !src.Live {
				continue
			}
			out.SourcesActive++
			out.Listeners += src.Listeners
			v.Title, v.ContentType, v.Format = src.Title, src.ContentType, src.Format
			v.Listeners, v.Peak = src.Listeners, src.Peak
			if src.Name != "" {
				v.Name = src.Name
			}
			if src.Description != "" {
				v.Description = src.Description
			}
			if src.Genre != "" {
				v.Genre = src.Genre
			}
			if src.Bitrate > 0 {
				v.Bitrate = &src.Bitrate
			}
			v.Since = &src.Since
		}
	}
	for _, v := range out.Mounts {
		if v.Name == "" {
			v.Name = v.Path
		}
	}
	out.MountsTotal = len(out.Mounts)
	y, m, d := now.Date()
	peak, err := s.Store.PeakSince(time.Date(y, m, d, 0, 0, 0, 0, now.Location()))
	if err != nil {
		return err
	}
	out.RestartRequired = s.restartPending(r.Context())
	out.PeakToday = max(peak, out.Listeners)
	return ok(w, out)
}

func (s *Server) queryStats(r *http.Request) (*store.Stats, string, error) {
	rng := r.URL.Query().Get("range")
	if !store.ValidRange(rng) {
		return nil, "", invalid("range")
	}
	st, err := s.Store.Query(rng, time.Now())
	return st, rng, err
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) error {
	st, _, err := s.queryStats(r)
	if err != nil {
		return err
	}
	return ok(w, st)
}

func (s *Server) statsCSV(w http.ResponseWriter, r *http.Request) error {
	st, rng, err := s.queryStats(r)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="icecast-stats-%s-%s.csv"`, rng, time.Now().Format("2006-01-02")))
	cw := csv.NewWriter(w)
	head := []string{"time", "listeners", "bandwidth_kbps"}
	for _, x := range st.Series {
		if x.Path == "*other" {
			x.Path = "other"
		}
		head = append(head, x.Path) // always starts with "/", so no formula
	}
	cw.Write(head)
	cell := func(v *int) string {
		if v == nil {
			return ""
		}
		return strconv.Itoa(*v)
	}
	for i := range st.Total {
		at := st.Start(i)
		row := []string{at.Format(time.RFC3339), cell(st.Total[i]), cell(st.Bandwidth[i])}
		for _, x := range st.Series {
			row = append(row, cell(x.Values[i]))
		}
		cw.Write(row)
	}
	cw.Flush()
	return nil
}

func (s *Server) titles(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	rng, order := q.Get("range"), q.Get("sort")
	if !store.ValidRange(rng) {
		return invalid("range")
	}
	if !store.ValidTitleOrder(order) {
		return invalid("sort")
	}
	list, err := s.Store.Titles(rng, q.Get("mount"), order, time.Now())
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"titles": list})
}

func (s *Server) listeners(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Icecast.Listeners(r.Context(), r.URL.Query().Get("mount"))
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"listeners": list})
}

func (s *Server) kickListener(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Mount string
		ID    int64
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := s.Icecast.KillClient(r.Context(), in.Mount, in.ID); err != nil {
		return err
	}
	return noContent(w)
}

func (s *Server) kickSource(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Mount string }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := s.Icecast.KillSource(r.Context(), in.Mount); err != nil {
		return err
	}
	return noContent(w)
}

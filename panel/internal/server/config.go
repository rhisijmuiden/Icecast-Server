package server

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/icecast"
	"github.com/rhisijmuiden/icecast-server/panel/internal/iceconf"
	"github.com/rhisijmuiden/icecast-server/panel/internal/mailer"
	"github.com/rhisijmuiden/icecast-server/panel/internal/state"
)

func (s *Server) getMounts(w http.ResponseWriter, _ *http.Request) error {
	conf, err := s.File.Load()
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"mounts": conf.Mounts()})
}

type mountInput struct {
	iceconf.Mount
	Password      string `json:"password"`
	ClearPassword bool   `json:"clearPassword"`
}

func (in *mountInput) check() error {
	m := &in.Mount
	switch {
	case !validMount(m.Path):
		return invalid("path")
	case !cleanText(&m.Name, 200):
		return invalid("name")
	case !cleanText(&m.Description, 500):
		return invalid("description")
	case !cleanText(&m.Genre, 200):
		return invalid("genre")
	case !cleanText(&m.URL, 1000) || (m.URL != "" && !validWebURL(m.URL)):
		return invalid("url")
	case m.MaxListeners < 0 || m.MaxListeners > 1_000_000:
		return invalid("maxListeners")
	case m.Fallback != "" && (!validMount(m.Fallback) || m.Fallback == m.Path):
		return invalid("fallback")
	case m.Username != "" && !validUser(m.Username):
		return invalid("username")
	case in.Password != "" && (!ValidPassword(in.Password) || in.ClearPassword):
		return invalid("password")
	}
	return nil
}

func (s *Server) saveMount(w http.ResponseWriter, r *http.Request, create bool) error {
	var in mountInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := in.check(); err != nil {
		return err
	}
	reason, status := "mount-edit", 200
	if create {
		reason, status = "mount-add", 201
	}
	var saved iceconf.Mount
	_, err := s.edit(r, reason, func(c *iceconf.Config) error {
		if _, exists := c.Mount(in.Path); exists == create {
			if create {
				return apiError{status: 409, Code: "exists", Field: "path"}
			}
			return errNotFound
		}
		c.PutMount(in.Mount, in.Password)
		if in.ClearPassword {
			c.ClearMountPassword(in.Path)
		}
		saved, _ = c.Mount(in.Path)
		return nil
	})
	if err != nil {
		return err
	}
	return writeJSON(w, status, saved)
}

func (s *Server) postMount(w http.ResponseWriter, r *http.Request) error {
	return s.saveMount(w, r, true)
}
func (s *Server) putMount(w http.ResponseWriter, r *http.Request) error {
	return s.saveMount(w, r, false)
}

func (s *Server) deleteMount(w http.ResponseWriter, r *http.Request) error {
	_, err := s.edit(r, "mount-delete", func(c *iceconf.Config) error {
		if !c.DeleteMount(r.URL.Query().Get("mount")) {
			return errNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}
	return noContent(w)
}

func (s *Server) getRelays(w http.ResponseWriter, r *http.Request) error {
	conf, err := s.File.Load()
	if err != nil {
		return err
	}
	list := conf.Relays()
	if st, err := s.Icecast.Stats(r.Context(), 2*time.Second); err == nil {
		for i := range list {
			src := st.Source(list[i].Mount)
			list[i].Live = src != nil && src.Live
		}
	}
	return ok(w, map[string]any{"relays": list})
}

type relayInput struct {
	Mount    string `json:"mount"`
	URL      string `json:"url"`
	OnDemand bool   `json:"onDemand"`
	Username string `json:"username"`
	Password string `json:"password"`
	Metadata *bool  `json:"metadata"`

	ClearPassword bool `json:"clearPassword"`
}

func sameServer(stored string, u *url.URL) bool {
	old, err := parseRelayURL(stored)
	return err == nil && strings.EqualFold(old.Host, u.Host) && old.Scheme == u.Scheme
}

func (s *Server) saveRelay(w http.ResponseWriter, r *http.Request, create bool) error {
	var in relayInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if !validMount(in.Mount) {
		return invalid("mount")
	}
	u, err := parseRelayURL(in.URL)
	if err != nil {
		return err
	}
	if in.Username != "" && !validUser(in.Username) {
		return invalid("username")
	}
	if in.Password != "" && (!printable(in.Password, 1, maxPassword) || in.ClearPassword) {
		return invalid("password")
	}
	reason, status := "relay-edit", 200
	if create {
		reason, status = "relay-add", 201
	}
	var saved iceconf.RelayConfig
	_, err = s.edit(r, reason, func(c *iceconf.Config) error {
		stored, pw, exists := c.Relay(in.Mount)
		if exists == create {
			if create {
				return apiError{status: 409, Code: "exists", Field: "mount"}
			}
			return errNotFound
		}
		if pw != "" && in.Password == "" && !in.ClearPassword && !sameServer(stored.URL, u) {
			return errPasswordAgain
		}
		c.PutRelay(iceconf.RelayConfig{Mount: in.Mount, URL: u.String(), OnDemand: in.OnDemand,
			Username: in.Username, Metadata: in.Metadata == nil || *in.Metadata}, in.Password)
		if in.ClearPassword {
			c.ClearRelayPassword(in.Mount)
		}
		saved, _, _ = c.Relay(in.Mount)
		return nil
	})
	if err != nil {
		return err
	}
	return writeJSON(w, status, saved)
}

func (s *Server) postRelay(w http.ResponseWriter, r *http.Request) error {
	return s.saveRelay(w, r, true)
}
func (s *Server) putRelay(w http.ResponseWriter, r *http.Request) error {
	return s.saveRelay(w, r, false)
}

func (s *Server) deleteRelay(w http.ResponseWriter, r *http.Request) error {
	_, err := s.edit(r, "relay-delete", func(c *iceconf.Config) error {
		if !c.DeleteRelay(r.URL.Query().Get("mount")) {
			return errNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}
	return noContent(w)
}

func (s *Server) testRelay(w http.ResponseWriter, r *http.Request) error {
	var in relayInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	u, err := parseRelayURL(in.URL)
	if err != nil {
		return err
	}
	if in.Password == "" && in.Mount != "" {
		conf, err := s.File.Load()
		if err != nil {
			return err
		}
		// Only for the same host: else a stored password could be sent anywhere.
		if stored, pw, found := conf.Relay(in.Mount); found {
			if sameServer(stored.URL, u) {
				in.Password = pw
			}
		}
	}
	res, err := probeRelay(r.Context(), u, in.Username, in.Password)
	if err != nil {
		return err
	}
	return ok(w, res)
}

func (s *Server) getPasswords(w http.ResponseWriter, _ *http.Request) error {
	conf, err := s.File.Load()
	if err != nil {
		return err
	}
	type item struct {
		ChangedAt *int64 `json:"changedAt"`
		Default   bool   `json:"default"`
	}
	changed := s.State.Get().PasswordChangedAt
	items := map[string]item{}
	for _, kind := range []string{iceconf.Admin, iceconf.Source, iceconf.Relay} {
		i := item{Default: conf.Password(kind) == iceconf.DefaultPassword}
		if at, ok := changed[kind]; ok {
			i.ChangedAt = &at
		}
		items[kind] = i
	}
	return ok(w, map[string]any{"adminUser": conf.AdminUser(), "items": items})
}

// confirm checks the admin password that must accompany credential changes.
func (s *Server) confirm(r *http.Request, password string) error {
	conf, err := s.File.Load()
	if err != nil {
		return err
	}
	err = s.checkPassword(r, conf, conf.AdminUser(), password)
	if e, ok := err.(apiError); ok && e.status == 401 {
		return invalid("currentPassword")
	}
	return err
}

func (s *Server) putPassword(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Kind, Password, CurrentPassword string }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.Kind != iceconf.Admin && in.Kind != iceconf.Source && in.Kind != iceconf.Relay {
		return invalid("kind")
	}
	if !ValidPassword(in.Password) {
		return invalid("password")
	}
	if err := s.confirm(r, in.CurrentPassword); err != nil {
		return err
	}
	now := time.Now()
	// First the timestamp: the collector uses it to recognise our own change.
	if err := s.State.Update(func(st *state.Settings) error {
		st.PasswordChangedAt[in.Kind] = now.Unix()
		return nil
	}); err != nil {
		return err
	}
	if _, err := s.edit(r, "password-"+in.Kind, func(c *iceconf.Config) error {
		c.SetPassword(in.Kind, in.Password)
		return nil
	}); err != nil {
		return err
	}
	s.Mailer.Notify(mailer.Event{Kind: mailer.PasswordChanged, Detail: in.Kind, At: now})
	return noContent(w)
}

func (s *Server) putAdminUser(w http.ResponseWriter, r *http.Request) error {
	var in struct{ User, CurrentPassword string }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if !validUser(in.User) {
		return invalid("user")
	}
	if err := s.confirm(r, in.CurrentPassword); err != nil {
		return err
	}
	if _, err := s.edit(r, "admin-user", func(c *iceconf.Config) error {
		c.SetAdminUser(in.User)
		return nil
	}); err != nil {
		return err
	}
	return noContent(w)
}

func (s *Server) getSettings(w http.ResponseWriter, _ *http.Request) error {
	conf, err := s.File.Load()
	if err != nil {
		return err
	}
	return ok(w, conf.Settings())
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) error {
	var in iceconf.Settings
	if err := readJSON(r, &in); err != nil {
		return err
	}
	switch {
	case !cleanText(&in.Hostname, 253) || !validHost(in.Hostname):
		return invalid("hostname")
	case !cleanText(&in.Location, 200):
		return invalid("location")
	case !cleanText(&in.AdminEmail, 254) || !validEmail(in.AdminEmail):
		return invalid("adminEmail")
	case in.MaxSources < 1 || in.MaxSources > 10_000:
		return invalid("maxSources")
	// Icecast itself calls anything lower a configuration error.
	case in.MaxClients <= 2*in.MaxSources || in.MaxClients > 1_000_000:
		return invalid("maxClients")
	case in.BurstSize < 0 || in.BurstSize > 512<<10:
		return invalid("burstSize")
	case in.Port < 1 || in.Port > 65535 || in.Port == s.Port:
		return invalid("port")
	}
	burstChanged := false
	var mounts []iceconf.Mount
	restart, err := s.edit(r, "settings", func(c *iceconf.Config) error {
		burstChanged = c.Settings().BurstSize != in.BurstSize
		mounts = c.Mounts()
		c.SetSettings(in)
		return nil
	})
	if err != nil {
		return err
	}
	if burstChanged && !restart && s.hasLooseSource(r.Context(), mounts) {
		restart = true
		if err := s.needRestart(r.Context()); err != nil {
			return err
		}
	}
	return ok(w, map[string]bool{"restartRequired": restart})
}

// hasLooseSource is true when a mount without its own <mount> block is on air.
// Icecast gives such a source a new burst size only when it connects again.
func (s *Server) hasLooseSource(ctx context.Context, configured []iceconf.Mount) bool {
	st, err := s.Icecast.Stats(ctx, 2*time.Second)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(st.Sources, func(src icecast.Source) bool {
		return src.Live && !slices.ContainsFunc(configured, func(m iceconf.Mount) bool { return m.Path == src.Mount })
	})
}

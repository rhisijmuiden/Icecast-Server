package server

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/iceconf"
	"github.com/rhisijmuiden/icecast-server/panel/internal/mailer"
	"github.com/rhisijmuiden/icecast-server/panel/internal/state"
	"github.com/rhisijmuiden/icecast-server/panel/internal/update"
)

type dkimView struct {
	Enabled   bool   `json:"enabled"`
	Domain    string `json:"domain"`
	Selector  string `json:"selector"`
	HasKey    bool   `json:"hasKey"`
	DNSRecord string `json:"dnsRecord"`
}

// mailView is GET and PUT /mail. Password is only read, never sent.
type mailView struct {
	Enabled          bool         `json:"enabled"`
	Host             string       `json:"host"`
	Port             int          `json:"port"`
	Security         string       `json:"security"`
	Auth             string       `json:"auth"`
	Username         string       `json:"username"`
	Password         string       `json:"password,omitempty"`
	HasPassword      bool         `json:"hasPassword"`
	FromName         string       `json:"fromName"`
	FromAddress      string       `json:"fromAddress"`
	ReplyTo          string       `json:"replyTo"`
	Recipients       []string     `json:"recipients"`
	DKIM             dkimView     `json:"dkim"`
	Events           state.Events `json:"events"`
	DownDelaySeconds int          `json:"downDelaySeconds"`
	Lang             string       `json:"lang"`
}

func viewMail(s state.Settings) mailView {
	m := s.Mail
	if m.Recipients == nil {
		m.Recipients = []string{}
	}
	return mailView{Enabled: m.Enabled, Host: m.Host, Port: m.Port, Security: m.Security, Auth: m.Auth,
		Username: m.Username, HasPassword: m.Password != "", FromName: m.FromName, FromAddress: m.FromAddress,
		ReplyTo: m.ReplyTo, Recipients: m.Recipients, Events: m.Events, DownDelaySeconds: m.DownDelaySeconds, Lang: s.Language,
		DKIM: dkimView{Enabled: m.DKIM.Enabled, Domain: m.DKIM.Domain, Selector: m.DKIM.Selector, HasKey: m.DKIM.Key != "", DNSRecord: m.DKIM.Record}}
}

func (s *Server) getMail(w http.ResponseWriter, _ *http.Request) error {
	return ok(w, viewMail(s.State.Get()))
}

// applyMail validates in and copies it to the settings.
func (s *Server) applyMail(in mailView, st *state.Settings) error {
	needed := in.Enabled // an unfinished form may be saved while mail is off
	switch {
	case !cleanText(&in.Host, 253) || (in.Host != "" && !validHost(in.Host)) || (needed && in.Host == ""):
		return invalid("host")
	case in.Port < 1 || in.Port > 65535:
		return invalid("port")
	case !slices.Contains([]string{"starttls", "tls", "none"}, in.Security):
		return invalid("security")
	case !slices.Contains([]string{"auto", "plain", "login", "cram-md5", "scram-sha-256", "xoauth2", "none"}, in.Auth):
		return invalid("auth")
	case !cleanText(&in.Username, 254):
		return invalid("username")
	case in.Username == "" && in.Auth != "auto" && in.Auth != "none":
		return invalid("username")
	case len(in.Password) > 8192 || strings.ContainsAny(in.Password, "\r\n\x00"): // tokens are long
		return invalid("password")
	case !cleanText(&in.FromName, 100):
		return invalid("fromName")
	case (needed || in.FromAddress != "") && !validEmail(in.FromAddress):
		return invalid("fromAddress")
	case in.ReplyTo != "" && !validEmail(in.ReplyTo):
		return invalid("replyTo")
	case len(in.Recipients) > 20 || (needed && len(in.Recipients) == 0):
		return invalid("recipients")
	case in.DownDelaySeconds < 0 || in.DownDelaySeconds > 86400:
		return invalid("downDelaySeconds")
	case in.Lang != "" && in.Lang != "en" && in.Lang != "nl":
		return invalid("lang")
	}
	for _, a := range in.Recipients {
		if !validEmail(a) {
			return invalid("recipients")
		}
	}
	m := &st.Mail
	password := m.Password
	if in.Password != "" {
		password = s.State.Seal(in.Password)
	} else if password != "" && in.Username != "" && in.Auth != "none" && m.Host != "" && !strings.EqualFold(in.Host, m.Host) {
		return errPasswordAgain
	}
	if in.Security == "none" && in.Auth != "none" && in.Username != "" && !mailer.IsLoopback(in.Host) {
		return apiError{status: 422, Code: "invalid", Field: "security", Detail: "credentials_need_encryption"}
	}
	d := in.DKIM
	if d.Domain != "" && (!hostPattern.MatchString(d.Domain) || !strings.Contains(d.Domain, ".")) {
		return invalid("dkim.domain")
	}
	if d.Selector != "" && !selectorPattern.MatchString(d.Selector) {
		return invalid("dkim.selector")
	}
	if d.Enabled {
		switch {
		case d.Domain == "":
			return invalid("dkim.domain")
		case d.Selector == "":
			return invalid("dkim.selector")
		case m.DKIM.Key == "":
			return apiError{status: 422, Code: "invalid", Field: "dkim.enabled", Detail: "no_key"}
		}
	}
	*m = state.Mail{Enabled: in.Enabled, Host: in.Host, Port: in.Port, Security: in.Security, Auth: in.Auth,
		Username: in.Username, Password: password, FromName: in.FromName, FromAddress: in.FromAddress,
		ReplyTo: in.ReplyTo, Recipients: in.Recipients, Events: in.Events, DownDelaySeconds: in.DownDelaySeconds,
		DKIM: state.DKIM{Enabled: d.Enabled, Domain: d.Domain, Selector: d.Selector, Key: m.DKIM.Key, Record: m.DKIM.Record}}
	if in.Lang != "" {
		st.Language = in.Lang
	}
	return nil
}

func (s *Server) putMail(w http.ResponseWriter, r *http.Request) error {
	in := viewMail(s.State.Get()) // absent fields keep their value
	in.Password = ""
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := s.State.Update(func(st *state.Settings) error { return s.applyMail(in, st) }); err != nil {
		return err
	}
	return ok(w, viewMail(s.State.Get()))
}

func (s *Server) testMail(w http.ResponseWriter, r *http.Request) error {
	var in struct{ To string }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if !validEmail(in.To) {
		return invalid("to")
	}
	if err := s.Mailer.SendTest(r.Context(), in.To); err != nil {
		detail := err.Error()
		return apiError{status: 502, Code: "smtp_failed", Detail: strings.ToValidUTF8(detail[:min(len(detail), 500)], "")}
	}
	return noContent(w)
}

func (s *Server) newDKIM(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Domain, Selector string }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if !hostPattern.MatchString(in.Domain) || !strings.Contains(in.Domain, ".") {
		return invalid("domain")
	}
	if !selectorPattern.MatchString(in.Selector) {
		return invalid("selector")
	}
	key, record, err := mailer.NewDKIMKey()
	if err != nil {
		return err
	}
	if err := s.State.Update(func(st *state.Settings) error {
		st.Mail.DKIM = state.DKIM{Enabled: st.Mail.DKIM.Enabled, Domain: in.Domain, Selector: in.Selector, Key: s.State.Seal(key), Record: record}
		return nil
	}); err != nil {
		return err
	}
	return ok(w, map[string]string{"dnsRecord": record})
}

func (s *Server) getBackups(w http.ResponseWriter, _ *http.Request) error {
	list, err := s.File.Backups()
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"items": list})
}

func (s *Server) restoreBackup(w http.ResponseWriter, r *http.Request) error {
	var in struct{ ID, CurrentPassword string }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := s.confirm(r, in.CurrentPassword); err != nil {
		return err
	}
	conf, err := s.File.ReadBackup(in.ID)
	if err != nil {
		return err
	}
	return s.replaceConfig(w, r, "restore", conf)
}

// errNoAdmin: with such a configuration nobody could log in any more.
var errNoAdmin = apiError{status: 422, Code: "invalid", Field: "icecastXml", Detail: "no_admin_password"}

// errExecEvent: whoever is logged in to the panel must not be able to start
// programs on the server. Such an event has to be added on the server itself.
var errExecEvent = apiError{status: 422, Code: "exec_event"}

func (s *Server) replaceConfig(w http.ResponseWriter, r *http.Request, reason string, conf *iceconf.Config) error {
	if conf.Password(iceconf.Admin) == "" {
		return errNoAdmin
	}
	restart, err := s.change(r, reason, func(current *iceconf.Config) (*iceconf.Config, error) {
		if conf.AddsExec(current) {
			return nil, errExecEvent
		}
		return conf, nil
	})
	if err != nil {
		return err
	}
	return ok(w, map[string]bool{"restartRequired": restart})
}

const exportFormat = "icecast-panel-backup"

type exportFile struct {
	Format     string      `json:"format"`
	Version    int         `json:"version"`
	ExportedAt int64       `json:"exportedAt"`
	IcecastXML string      `json:"icecastXml"`
	Panel      exportPanel `json:"panel"`
}

type exportPanel struct {
	Channel string   `json:"channel"`
	Mail    mailView `json:"mail"` // password in plain text
	DKIMKey string   `json:"dkimKey,omitempty"`
}

func (s *Server) exportBackup(w http.ResponseWriter, r *http.Request) error {
	var in struct{ CurrentPassword string }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := s.confirm(r, in.CurrentPassword); err != nil {
		return err
	}
	conf, err := s.File.Load()
	if err != nil {
		return err
	}
	xml, err := conf.Bytes()
	if err != nil {
		return err
	}
	st := s.State.Get()
	out := exportFile{Format: exportFormat, Version: 1, ExportedAt: time.Now().Unix(), IcecastXML: string(xml),
		Panel: exportPanel{Channel: st.Channel, Mail: viewMail(st)}}
	if out.Panel.Mail.Password, err = s.State.Unseal(st.Mail.Password); err != nil {
		return err
	}
	if out.Panel.DKIMKey, err = s.State.Unseal(st.Mail.DKIM.Key); err != nil {
		return err
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="icecast-backup-%s.json"`, time.Now().Format("2006-01-02")))
	return ok(w, out)
}

func (s *Server) importBackup(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		exportFile
		CurrentPassword string
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := s.confirm(r, in.CurrentPassword); err != nil {
		return err
	}
	if in.Format != exportFormat || in.Version != 1 {
		return invalid("format")
	}
	conf, err := iceconf.Parse([]byte(in.IcecastXML))
	if err != nil {
		return invalid("icecastXml")
	}
	if conf.Password(iceconf.Admin) == "" {
		return errNoAdmin
	}
	current, err := s.File.Load()
	if err != nil {
		return err
	}
	if conf.AddsExec(current) { // replaceConfig checks too, but then the mail settings are already changed
		return errExecEvent
	}
	conf.AdoptPaths(current) // the file may come from another machine
	if in.Panel.Channel != update.Production && in.Panel.Channel != update.Testing {
		return invalid("panel.channel")
	}
	if err := s.State.Update(func(st *state.Settings) error {
		st.Channel = in.Panel.Channel
		st.Mail.Password = ""
		st.Mail.DKIM.Key, st.Mail.DKIM.Record = "", ""
		if in.Panel.DKIMKey != "" {
			record, err := mailer.RecordFromPEM(in.Panel.DKIMKey)
			if err != nil {
				return invalid("panel.dkimKey")
			}
			st.Mail.DKIM.Key, st.Mail.DKIM.Record = s.State.Seal(in.Panel.DKIMKey), record
		}
		return s.applyMail(in.Panel.Mail, st)
	}); err != nil {
		return err
	}
	return s.replaceConfig(w, r, "import", conf)
}

const maxLogTail = 1 << 20

func (s *Server) logs(w http.ResponseWriter, r *http.Request) error {
	name := r.URL.Query().Get("name")
	if name != "error" && name != "access" {
		return invalid("name")
	}
	n := 200
	if v := r.URL.Query().Get("lines"); v != "" {
		var err error
		if n, err = strconv.Atoi(v); err != nil || n < 1 {
			return invalid("lines")
		}
	}
	conf, err := s.File.Load()
	if err != nil {
		return err
	}
	lines := []string{}
	if path := conf.LogFile(name); path != "" {
		if lines, err = tail(path, min(n, 1000)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return ok(w, map[string]any{"lines": lines})
}

func tail(path string, n int) ([]string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return []string{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("log is not a regular file")
	}
	start := max(0, st.Size()-maxLogTail)
	data, err := io.ReadAll(io.NewSectionReader(f, start, maxLogTail))
	if err != nil {
		return nil, err
	}
	if start > 0 { // the first line is probably cut
		_, data, _ = bytes.Cut(data, []byte("\n"))
	}
	data = bytes.TrimRight(data, "\n")
	if len(data) == 0 {
		return []string{}, nil
	}
	lines := strings.Split(strings.ToValidUTF8(string(data), "?"), "\n")
	return lines[max(0, len(lines)-n):], nil
}

func (s *Server) info(w http.ResponseWriter, r *http.Request) error {
	out := map[string]any{
		"version": s.Version, "core": nil, "channel": s.State.Get().Channel, "os": s.Updates.Platform.OS,
		"arch": s.Updates.Platform.Arch, "repo": update.Repo, "uptime": nil,
		"panelUptime": int64(time.Since(s.started).Seconds()),
	}
	if st, err := s.Icecast.Stats(r.Context(), 2*time.Second); err == nil {
		out["core"] = strings.TrimPrefix(st.ServerID, "Icecast ")
		if st.ServerStart > 0 {
			out["uptime"] = max(0, time.Now().Unix()-st.ServerStart)
		}
	}
	return ok(w, out)
}

func (s *Server) getUpdate(w http.ResponseWriter, _ *http.Request) error {
	return ok(w, s.Updates.Info())
}

func (s *Server) checkUpdate(w http.ResponseWriter, r *http.Request) error {
	return ok(w, s.Updates.Check(r.Context()))
}

func (s *Server) putChannel(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Channel string }
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if in.Channel != update.Production && in.Channel != update.Testing {
		return invalid("channel")
	}
	if err := s.State.Update(func(st *state.Settings) error { st.Channel = in.Channel; return nil }); err != nil {
		return err
	}
	s.Updates.Forget()
	return ok(w, s.Updates.Check(r.Context()))
}

func (s *Server) installUpdate(w http.ResponseWriter, _ *http.Request) error {
	i := s.Updates.Info()
	if s.Updates.Busy() {
		return errBusy
	}
	if !i.Available || !i.Supported {
		return apiError{status: 422, Code: "invalid", Detail: "no update to install"}
	}
	if err := s.Updates.Install(); err != nil {
		return err
	}
	return writeJSON(w, 202, struct{}{})
}

func (s *Server) restart(w http.ResponseWriter, _ *http.Request) error {
	if s.Updates.Busy() {
		return errBusy
	}
	if err := update.WriteRequest(s.StateDir, update.Request{Action: "restart"}); err != nil {
		return err
	}
	return writeJSON(w, 202, struct{}{})
}

// OnUpdate mails once per version. It is the callback of the update checker.
func (s *Server) OnUpdate(version string) {
	if s.State.Get().NotifiedVersion == version {
		return
	}
	s.State.Update(func(st *state.Settings) error { st.NotifiedVersion = version; return nil })
	s.Mailer.Notify(mailer.Event{Kind: mailer.UpdateAvailable, Detail: version, At: time.Now()})
}

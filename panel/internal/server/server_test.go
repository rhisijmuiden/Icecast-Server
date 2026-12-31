package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/collector"
	"github.com/rhisijmuiden/icecast-server/panel/internal/icecast"
	"github.com/rhisijmuiden/icecast-server/panel/internal/iceconf"
	"github.com/rhisijmuiden/icecast-server/panel/internal/mailer"
	"github.com/rhisijmuiden/icecast-server/panel/internal/state"
	"github.com/rhisijmuiden/icecast-server/panel/internal/store"
	"github.com/rhisijmuiden/icecast-server/panel/internal/update"
)

// The port is closed: these tests run with an Icecast that is down.
const testConfig = `<icecast><hostname>radio.example</hostname><limits><clients>100</clients><sources>2</sources></limits>
<authentication><source-password>hackme</source-password><admin-user>admin</admin-user><admin-password>startpass1</admin-password></authentication>
<listen-socket><port>1</port></listen-socket><paths><logdir>%s</logdir></paths><logging><errorlog>error.log</errorlog></logging></icecast>`

type client struct {
	t    *testing.T
	base string
	http *http.Client
}

func start(t *testing.T) (*Server, func() *client) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "icecast.xml")
	os.WriteFile(path, fmt.Appendf(nil, testConfig, dir), 0o640)
	os.WriteFile(filepath.Join(dir, "error.log"), []byte("one\ntwo\nthree\n"), 0o640)
	file := iceconf.NewFile(path, filepath.Join(dir, "backups"))
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := &Server{Version: "1.0.0", StateDir: dir, Port: 8008, File: file, State: st, Icecast: icecast.New(file), Store: db,
		Mailer:    &mailer.Mailer{State: st, Queue: db, Host: func() string { return "h" }},
		Collector: &collector.Collector{},
		Updates:   &update.Checker{Current: "1.0.0", StateDir: dir, HelperDir: dir, Channel: func() string { return st.Get().Channel }}}
	srv := httptest.NewServer(s.Handler(fstest.MapFS{"index.html": {Data: []byte("<html>")}, "app.js": {Data: []byte(strings.Repeat("x", 5000))}}, false))
	t.Cleanup(srv.Close)
	return s, func() *client {
		jar, _ := cookiejar.New(nil)
		return &client{t, srv.URL, &http.Client{Jar: jar}}
	}
}

// do returns the status and the decoded body.
func (c *client) do(method, path, body string) (int, map[string]any) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.base+"/api"+path, strings.NewReader(body))
	req.Header.Set("X-Panel", "1")
	res, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	var out map[string]any
	json.Unmarshal(data, &out)
	return res.StatusCode, out
}

func (c *client) want(status int, method, path, body string) map[string]any {
	c.t.Helper()
	got, out := c.do(method, path, body)
	if got != status {
		c.t.Errorf("%s %s %s: %d %v, want %d", method, path, body, got, out, status)
	}
	return out
}

func field(out map[string]any) any { e, _ := out["error"].(map[string]any); return e["field"] }

func TestLoginAndPasswordChange(t *testing.T) {
	_, dial := start(t)
	a, b := dial(), dial()
	a.want(401, "GET", "/session", "")
	a.want(401, "POST", "/login", `{"user":"admin","password":"x"}`)
	a.want(204, "POST", "/login", `{"user":"admin","password":"startpass1"}`)
	b.want(204, "POST", "/login", `{"user":"admin","password":"startpass1"}`)
	if out := a.want(200, "GET", "/session", ""); out["setupNeeded"] != true {
		t.Error("source password is still hackme")
	}
	res, err := a.http.Post(a.base+"/api/logout", "", nil)
	if err != nil || res.StatusCode != 403 {
		t.Error("a write without X-Panel must be refused")
	}
	if out := a.want(422, "PUT", "/passwords", `{"kind":"admin","password":"longenough1","currentPassword":"bad"}`); field(out) != "currentPassword" {
		t.Error(out)
	}
	if out := a.want(422, "PUT", "/passwords", `{"kind":"admin","password":" short","currentPassword":"startpass1"}`); field(out) != "password" {
		t.Error(out)
	}
	a.want(204, "PUT", "/passwords", `{"kind":"admin","password":"longenough1","currentPassword":"startpass1"}`)
	a.want(200, "GET", "/session", "")
	b.want(401, "GET", "/session", "")
	a.want(204, "PUT", "/admin-user", `{"user":"baas","currentPassword":"longenough1"}`)
	a.want(200, "GET", "/session", "")
	a.want(204, "POST", "/logout", "")
	a.want(401, "GET", "/session", "")
}

func TestLoginThrottle(t *testing.T) {
	_, dial := start(t)
	c := dial()
	limited := false
	for range 8 {
		if status, out := c.do("POST", "/login", `{"user":"admin","password":"x"}`); status == 429 {
			limited = true
			if out["error"].(map[string]any)["retryAfter"].(float64) < 1 {
				t.Error(out)
			}
		}
	}
	if !limited {
		t.Error("no throttling")
	}
	c.want(429, "POST", "/login", `{"user":"admin","password":"startpass1"}`)

	l, now := newLimiter(), time.Unix(1_800_000_000, 0)
	for range 40 {
		now = now.Add(l.begin("a", now))
		l.begin("a", now)
	}
	if w := l.begin("a", now); w < 10*time.Minute || w > maxDelay {
		t.Errorf("delay does not grow: %v", w)
	}
	if w := l.begin("b", now); w > maxDelayGlobal {
		t.Errorf("other address waits %v", w)
	}
}

func TestConfigEndpoints(t *testing.T) {
	s, dial := start(t)
	c := dial()
	c.want(204, "POST", "/login", `{"user":"admin","password":"startpass1"}`)
	if out := c.want(200, "GET", "/overview", ""); out["online"] != false {
		t.Error(out)
	}
	c.want(502, "GET", "/mounts/listeners?mount=/x", "")
	c.want(201, "POST", "/mounts", `{"path":"/live","name":"Live","password":"geheim-lang"}`)
	c.want(409, "POST", "/mounts", `{"path":"/live"}`)
	if out := c.want(200, "PUT", "/mounts", `{"path":"/live","name":"Two"}`); out["hasPassword"] != true {
		t.Error("an absent password must be kept")
	}
	if out := c.want(200, "PUT", "/mounts", `{"path":"/live","name":"Two","clearPassword":true}`); out["hasPassword"] != false {
		t.Error("clearPassword")
	}
	c.want(404, "PUT", "/mounts", `{"path":"/nope"}`)
	for _, p := range []string{"live", "/", "/admin", "/admin/x", "/api/x", "/a b", "/a//b", "/../x", "/a<b"} {
		if out := c.want(422, "POST", "/mounts", `{"path":"`+p+`"}`); field(out) != "path" {
			t.Error(p, out)
		}
	}
	c.want(422, "POST", "/mounts", `{"path":"/x","maxListeners":"a"}`)
	c.want(201, "POST", "/relays", `{"mount":"/r","url":"http://up.example:8000/x","password":"pw"}`)
	for _, u := range []string{"ftp://a/b", "http://u:p@a/b", "http:///x", "http://a/b?c=1", ""} {
		if out := c.want(422, "PUT", "/relays", `{"mount":"/r","url":"`+u+`"}`); field(out) != "url" {
			t.Error(u, out)
		}
	}
	if out := c.want(200, "PUT", "/relays", `{"mount":"/r","url":"https://up.example/x","password":"pw"}`); out["url"] != "https://up.example/x" {
		t.Error(out)
	}
	if out := c.want(200, "PUT", "/relays", `{"mount":"/r","url":"http://up.example:8000/x","clearPassword":true}`); out["hasPassword"] != false {
		t.Error("clearPassword")
	}
	c.want(200, "PUT", "/relays", `{"mount":"/r","url":"http://up.example:8000/x","password":"pw"}`)
	c.want(200, "PUT", "/relays", `{"mount":"/r","url":"http://up.example:8000/y"}`)
	if out := c.want(422, "PUT", "/relays", `{"mount":"/r","url":"http://evil.example/x"}`); field(out) != "password" {
		t.Error("a stored password went to another server", out)
	}
	c.want(204, "DELETE", "/relays?mount=/r", "")
	c.want(422, "PUT", "/settings", `{"hostname":"x y"}`)
	c.want(200, "PUT", "/settings", `{"hostname":"x.example","adminEmail":"a@b.nl","maxClients":100,"maxSources":4,"burstSize":0,"port":1}`)
	busy, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	if out := c.want(422, "PUT", "/settings", fmt.Sprintf(`{"hostname":"x.example","adminEmail":"a@b.nl","maxClients":100,"maxSources":4,"port":%d}`, busy.Addr().(*net.TCPAddr).Port)); field(out) != "port" {
		t.Error("an occupied port must be refused", out)
	}
	if out := c.want(200, "GET", "/logs?name=error&lines=2", ""); fmt.Sprint(out["lines"]) != "[two three]" {
		t.Error(out)
	}

	// Mail: secrets stay inside.
	c.want(422, "PUT", "/mail", `{"host":"mail.example","security":"none","username":"u","password":"p"}`)
	c.want(200, "PUT", "/mail", `{"host":"mail.example","username":"u","password":"mailsecret","fromAddress":"a@b.nl","lang":"nl"}`)
	if out := c.want(200, "GET", "/mail", ""); out["hasPassword"] != true || out["password"] != nil || out["lang"] != "nl" {
		t.Error(out)
	}
	if out := c.want(422, "PUT", "/mail", `{"host":"evil.example"}`); field(out) != "password" {
		t.Error("a stored password went to another server", out)
	}
	saved, _ := os.ReadFile(filepath.Join(s.StateDir, "settings.json"))
	if strings.Contains(string(saved), "mailsecret") {
		t.Error("mail password is stored in plain text")
	}
	c.want(200, "POST", "/mail/dkim", `{"domain":"example.org","selector":"ice"}`)

	// Export, change, import: everything is back and the session survives.
	exported, _ := json.Marshal(c.want(200, "POST", "/backup/export", `{"currentPassword":"startpass1"}`))
	c.want(204, "PUT", "/passwords", `{"kind":"admin","password":"longenough1","currentPassword":"startpass1"}`)
	c.want(204, "DELETE", "/mounts?mount=/live", "")
	c.want(200, "PUT", "/mail", `{"password":"other"}`)
	c.want(422, "POST", "/backup/import", string(exported))
	c.want(200, "POST", "/backup/import", `{"currentPassword":"longenough1",`+string(exported[1:]))
	if out := c.want(422, "POST", "/backup/export", `{"currentPassword":"bad"}`); field(out) != "currentPassword" {
		t.Error(out)
	}
	c.want(200, "GET", "/session", "")
	conf, _ := s.File.Load()
	if conf.Password(iceconf.Admin) != "startpass1" || len(conf.Mounts()) != 1 {
		t.Error("configuration not imported")
	}
	if pw, _ := s.State.Unseal(s.State.Get().Mail.Password); pw != "mailsecret" {
		t.Error("mail password not imported")
	}
	c.want(422, "POST", "/backup/import", `{"currentPassword":"startpass1","format":"icecast-panel-backup","version":1,"icecastXml":"<!DOCTYPE x><icecast/>"}`)
	items := c.want(200, "GET", "/backups", "")["items"].([]any)
	id := items[len(items)-1].(map[string]any)["id"].(string)
	c.want(200, "POST", "/backups/restore", `{"currentPassword":"startpass1","id":"`+id+`"}`)
	c.want(404, "POST", "/backups/restore", `{"currentPassword":"startpass1","id":"../icecast"}`)

	c.want(202, "POST", "/restart", "{}")
	c.want(409, "POST", "/restart", "{}")
	c.want(200, "GET", "/stats?range=7d", "")
	c.want(422, "GET", "/stats?range=1y", "")
	c.want(200, "GET", "/titles?range=7d&sort=gain", "")
	c.want(422, "GET", "/titles?range=7d&sort=title", "")
	c.want(422, "GET", "/titles?sort=gain", "")
	c.want(404, "GET", "/nothing", "")
}

func TestAssets(t *testing.T) {
	_, dial := start(t)
	c := dial()
	req, _ := http.NewRequest("GET", c.base+"/app.js", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	res, err := c.http.Do(req)
	if err != nil || res.Header.Get("Content-Encoding") != "gzip" || res.Header.Get("Content-Security-Policy") == "" {
		t.Fatal(err, res.Header)
	}
	req.Header.Set("If-None-Match", res.Header.Get("ETag"))
	if res, _ = c.http.Do(req); res.StatusCode != 304 {
		t.Error("no 304")
	}
	if res, _ = c.http.Get(c.base + "/mounts"); res.StatusCode != 200 {
		t.Error("pages must fall back to index.html")
	}
	if res, _ = c.http.Get(c.base + "/none.js"); res.StatusCode != 404 {
		t.Error("missing file")
	}
}

func TestProbeRelay(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			http.ReadRequest(bufio.NewReader(c))
			io.WriteString(c, "ICY 200 OK\r\nicy-name:Old\r\nicy-br:64\r\nContent-Type: audio/mpeg\r\n\r\nabc")
			c.Close()
		}
	}()
	u, _ := url.Parse("http://" + l.Addr().String() + "/")
	res, err := probeRelay(context.Background(), u, "", "")
	if err != nil || res.Name != "Old" || *res.Bitrate != 64 || res.Format != "MP3" {
		t.Errorf("%+v %v", res, err)
	}
	redirect := httptest.NewServer(http.RedirectHandler("http://169.254.169.254/x", 302))
	defer redirect.Close()
	u, _ = url.Parse(redirect.URL)
	if _, err := probeRelay(context.Background(), u, "", ""); err == nil || err.(apiError).Detail != "blocked" {
		t.Error(err)
	}
	for addr, ok := range map[string]bool{"169.254.1.1:80": false, "[fe80::1%eth0]:80": false, "[::ffff:169.254.169.254]:80": false,
		"0.0.0.0:80": false, "192.168.1.5:80": true, "10.0.0.1:80": true, "8.8.8.8:80": true} {
		if (allowDial("tcp", addr, nil) == nil) != ok {
			t.Error(addr)
		}
	}
}

func TestTLSAndRedirect(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, l, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "hi") }), "auto", t.TempDir(), "radio.example")
	}()
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	res, err := c.Get("http://" + l.Addr().String() + "/a")
	if err != nil || res.Request.URL.Scheme != "https" || res.StatusCode != 200 {
		t.Fatal(err)
	}
	if err := res.TLS.PeerCertificates[0].VerifyHostname("radio.example"); err != nil {
		t.Error(err)
	}
	c.CloseIdleConnections()
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
}

func TestImportCannotAddPrograms(t *testing.T) {
	s, dial := start(t)
	c := dial()
	c.want(204, "POST", "/login", `{"user":"admin","password":"startpass1"}`)
	exported := c.want(200, "POST", "/backup/export", `{"currentPassword":"startpass1"}`)
	clean := exported["icecastXml"].(string)
	withEvent := strings.Replace(clean, "<paths>", `<mount><mount-name>/a</mount-name><on-connect>/bin/x</on-connect></mount><paths>`, 1)
	send := func(status int, xml string) {
		t.Helper()
		exported["icecastXml"], exported["currentPassword"] = xml, "startpass1"
		exported["panel"].(map[string]any)["channel"] = "test"
		body, _ := json.Marshal(exported)
		out := c.want(status, "POST", "/backup/import", string(body))
		if e, _ := out["error"].(map[string]any); status == 422 && e["code"] != "exec_event" {
			t.Error(out)
		}
	}
	send(422, withEvent)
	if s.State.Get().Channel != "production" {
		t.Error("a refused import changed the settings")
	}
	path := filepath.Join(s.StateDir, "icecast.xml")
	os.WriteFile(path, []byte(withEvent), 0o640) // the administrator adds it on the server
	send(200, withEvent)
	c.want(201, "POST", "/mounts", `{"path":"/b"}`) // makes a copy that has the event
	id := c.want(200, "GET", "/backups", "")["items"].([]any)[0].(map[string]any)["id"].(string)
	c.want(200, "POST", "/backups/restore", `{"currentPassword":"startpass1","id":"`+id+`"}`)
	os.WriteFile(path, []byte(clean), 0o640)
	out := c.want(422, "POST", "/backups/restore", `{"currentPassword":"startpass1","id":"`+id+`"}`)
	if e, _ := out["error"].(map[string]any); e["code"] != "exec_event" {
		t.Error(out)
	}
	if data, _ := os.ReadFile(path); string(data) != clean {
		t.Error("a refused restore changed icecast.xml")
	}
}

func TestRelayTestDropsLoginOnDowngrade(t *testing.T) {
	check := relayClient().CheckRedirect
	request := func(u string) *http.Request {
		r, _ := http.NewRequest("GET", u, nil)
		r.Header.Set("Authorization", "Basic x")
		return r
	}
	first, second := request("https://a.example/1"), request("http://a.example/2")
	for _, via := range [][]*http.Request{{first}, {first, second}} {
		next := request("http://a.example/3")
		if err := check(next, via); err != nil || next.Header.Get("Authorization") != "" {
			t.Error("login sent without encryption", len(via), err)
		}
	}
	if next := request("https://a.example/3"); check(next, []*http.Request{first}) != nil || next.Header.Get("Authorization") == "" {
		t.Error("login lost")
	}
}

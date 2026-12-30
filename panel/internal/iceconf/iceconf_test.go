package iceconf

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const sample = `<?xml version="1.0"?>
<icecast>
    <!-- keep me -->
    <hostname>old.example</hostname>
    <authentication><admin-password>secret</admin-password></authentication>
    <listen-socket><port>8000</port></listen-socket>
    <future-option a="1">x</future-option>
    <relay>
        <server>up.example</server>
        <port>9000</port>
        <mount>/up.mp3</mount>
        <local-mount>/flat.mp3</local-mount>
        <password>pw</password>
    </relay>
    <mount type="normal">
        <mount-name>/nested</mount-name>
        <public>client</public>
        <relay><upstream type="normal"><uri>http://u:p@h.example:81/n</uri></upstream></relay>
    </mount>
    <paths><logdir>/var/log/x</logdir></paths>
</icecast>
`

func parse(t *testing.T, s string) *Config {
	t.Helper()
	c, err := Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// again writes and re-reads the configuration.
func again(t *testing.T, c *Config) (*Config, string) {
	t.Helper()
	data, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return parse(t, string(data)), string(data)
}

func TestEditKeepsUnknownContent(t *testing.T) {
	c := parse(t, sample)
	c.SetPassword(Admin, `a<b>&"c' 1`)
	s := c.Settings()
	s.Hostname, s.Directory, s.Port = "new.example", true, 8100
	c.SetSettings(s)
	c, out := again(t, c)
	if c.Password(Admin) != `a<b>&"c' 1` || c.Settings() != s {
		t.Fatalf("lost changes: %+v", c.Settings())
	}
	for _, want := range []string{"<!-- keep me -->", `<future-option a="1">x</future-option>`} {
		if !strings.Contains(out, want) {
			t.Errorf("%q disappeared", want)
		}
	}
}

func TestRejectsDangerousXML(t *testing.T) {
	for name, s := range map[string]string{
		"doctype":   `<!DOCTYPE icecast [<!ENTITY x SYSTEM "file:///etc/passwd">]><icecast><hostname>&x;</hostname></icecast>`,
		"entity":    `<icecast>&x;</icecast>`,
		"root":      `<other/>`,
		"two roots": `<icecast/><icecast/>`,
		"cut":       `<icecast><a>`,
		"deep":      "<icecast>" + strings.Repeat("<a>", 100) + strings.Repeat("</a>", 100) + "</icecast>",
		"empty":     "",
		"utf-7":     `<?xml version="1.0" encoding = "UTF-7"?><icecast>+ADw-x/+AD4-</icecast>`,
	} {
		if _, err := Parse([]byte(s)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestOldRelayForms(t *testing.T) {
	c := parse(t, sample)
	flat, pw, ok := c.Relay("/flat.mp3")
	if !ok || flat.URL != "http://up.example:9000/up.mp3" || pw != "pw" || !flat.Metadata {
		t.Fatalf("flat: %+v %q", flat, pw)
	}
	nested, pw, ok := c.Relay("/nested")
	if !ok || nested.URL != "http://h.example:81/n" || nested.Username != "u" || pw != "p" {
		t.Fatalf("nested: %+v %q", nested, pw)
	}
	flat.URL, flat.OnDemand = "http://other.example/z", true
	c.PutRelay(flat, "")
	nested.URL = "http://h2.example/n"
	c.PutRelay(nested, "")
	c, _ = again(t, c)
	got, pw, _ := c.Relay("/flat.mp3")
	if got != flat || pw != "pw" {
		t.Errorf("flat after edit: %+v %q", got, pw)
	}
	got, pw, _ = c.Relay("/nested")
	if got != nested || pw != "p" {
		t.Errorf("nested after edit: %+v %q", got, pw)
	}
	if !c.DeleteRelay("/nested") || len(c.Relays()) != 1 || len(c.Mounts()) != 1 {
		t.Error("deleting the nested relay must keep its mount")
	}
}

func TestMounts(t *testing.T) {
	c := parse(t, sample)
	m, _ := c.Mount("/nested")
	m.Name = "Nested"
	c.PutMount(m, "")
	n := Mount{Path: "/new", Name: "Ünï & co", MaxListeners: 7, Fallback: "/nested", FallbackOverride: true, Username: "dj"}
	c.PutMount(n, "pass")
	c, out := again(t, c)
	if !strings.Contains(out, "<public>client</public>") {
		t.Error("an unrelated edit changed <public>")
	}
	n.HasPassword = true
	if got, _ := c.Mount("/new"); got != n {
		t.Errorf("got %+v", got)
	}
	if !c.DeleteMount("/new") || c.DeleteMount("/new") {
		t.Error("delete")
	}
}

func TestAdoptPaths(t *testing.T) {
	c := parse(t, `<icecast><paths><logdir>/old</logdir><pidfile>/run/x</pidfile><alias source="/a" destination="/b"/></paths>
<security><chroot>1</chroot><changeowner><user>icecast2</user></changeowner></security></icecast>`)
	c.AdoptPaths(parse(t, `<icecast><paths><logdir>/new</logdir><webroot>/web</webroot></paths><security><chroot>false</chroot></security></icecast>`))
	_, out := again(t, c)
	if !strings.Contains(out, "<logdir>/new</logdir>") || !strings.Contains(out, "<alias") ||
		strings.Contains(out, "pidfile") || strings.Contains(out, "changeowner") || !strings.Contains(out, "<chroot>false</chroot>") {
		t.Error(out)
	}
}

func TestUpdateWritesBackupAndKeepsThirty(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "icecast.xml")
	os.WriteFile(path, []byte(sample), 0o644)
	f := NewFile(path, filepath.Join(dir, "backups"))
	for i := range 35 {
		if _, _, err := f.Update("settings", func(c *Config) (*Config, error) {
			s := c.Settings()
			s.MaxClients = 1000 + i
			c.SetSettings(s)
			return c, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := f.Backups()
	if err != nil || len(list) == 0 || len(list) > 30 || list[0].Reason != "settings" {
		t.Fatalf("%d backups, %v", len(list), err)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", st.Mode())
	}
	c, err := f.ReadBackup(list[0].ID)
	if err != nil || c.Settings().MaxClients != 1033 {
		t.Errorf("newest backup: %v", err)
	}
	if _, err := f.ReadBackup("../icecast"); err != ErrNotFound {
		t.Error("path traversal")
	}
}

// Of several blocks for one mount Icecast uses the first; gaps are filled from
// the first matching default mount.
func TestEffectiveMounts(t *testing.T) {
	c := parse(t, `<icecast>
<mount type="default"><mount-name>/other/*</mount-name><genre>Wrong</genre></mount>
<mount type="default"><mount-name>/*.mp3</mount-name><genre>Jazz</genre><max-listeners>50</max-listeners><hidden>1</hidden><public>1</public>
  <fallback-mount>/f</fallback-mount><fallback-override>all</fallback-override><password>def</password></mount>
<mount type="default"><genre>All</genre></mount>
<mount><mount-name>/a.mp3</mount-name><stream-name>First</stream-name><public>client</public></mount>
<mount><mount-name>/a.mp3</mount-name><stream-name>Second</stream-name><stream-url>http://ignored</stream-url><password>x</password></mount>
<mount><mount-name>/b</mount-name><max-listeners>5</max-listeners></mount></icecast>`)
	want := []Mount{{Path: "/a.mp3", Name: "First", Genre: "Jazz", MaxListeners: 50, Hidden: true, Public: true, Fallback: "/f", FallbackOverride: true},
		{Path: "/b", Genre: "All", MaxListeners: 5}}
	if got := c.Mounts(); !slices.Equal(got, want) {
		t.Fatalf("got %+v", got)
	}
	// An edit changes the block that counts and copies nothing that is inherited.
	m := want[0]
	m.Name, m.MaxListeners = "New", 10
	c.PutMount(m, "")
	c, out := again(t, c)
	if got, _ := c.Mount("/a.mp3"); got != m {
		t.Errorf("got %+v", got)
	}
	if strings.Count(out, "Jazz") != 1 || strings.Count(out, "<max-listeners>10<") != 1 || !strings.Contains(out, "Second") {
		t.Error(out)
	}
}

func TestAddsExec(t *testing.T) {
	const event = `<event type="exec" trigger="source-connect"><option name="executable" value="/bin/x"/></event>`
	conf := func(s string) *Config { return parse(t, "<icecast>"+s+"</icecast>") }
	mount := func(s string) string { return `<mount><mount-name>/a</mount-name>` + s + `</mount>` }
	bind := func(s string) string { return "<event-bindings>" + s + "</event-bindings>" }
	for name, s := range map[string]string{
		"root":          bind(event),
		"alias":         "<kartoffelsalat>" + event + "</kartoffelsalat>",
		"mount":         mount(bind(event)),
		"default mount": `<mount type="default">` + bind(event) + `</mount>`,
		"on-connect":    mount(`<on-connect>/bin/x</on-connect>`),
		"on-disconnect": mount(`<on-disconnect><![CDATA[/bin/x]]></on-disconnect>`),
		"entity":        bind(strings.Replace(event, "exec", "&#101;xec", 1)),
		"namespace":     `<y:event-bindings xmlns:y="u">` + strings.NewReplacer("event ", "y:event ", "/event", "/y:event", "type", "y:type").Replace(event) + `</y:event-bindings>`,
		"two types":     bind(strings.Replace(event, "<event", `<event x:type="log"`, 1)),
		"second":        bind(strings.Replace(event, "exec", "log", 1) + event),
	} {
		if !conf(s).AddsExec(conf("")) {
			t.Errorf("%s: not noticed", name)
		}
		if conf(s).AddsExec(conf(s)) {
			t.Errorf("%s: already there", name)
		}
	}
	// The old and the new notation are the same event.
	if conf(mount(`<on-connect>/bin/x</on-connect>`)).AddsExec(conf(bind(event))) {
		t.Error("same event refused")
	}
	for _, other := range []string{strings.Replace(event, "/bin/x", "/bin/y", 1), strings.Replace(event, "source-connect", "source-disconnect", 1),
		strings.Replace(event, "</event>", `<option type="argument" value="-c"/></event>`, 1)} {
		if !conf(bind(other)).AddsExec(conf(bind(event))) {
			t.Errorf("changed event accepted: %s", other)
		}
	}
	// Icecast compares with strcmp: this is no exec event, and url and log start nothing.
	for _, s := range []string{"EXEC", "url", "log"} {
		if conf(bind(strings.Replace(event, "exec", s, 1))).AddsExec(conf("")) {
			t.Errorf("%s refused", s)
		}
	}
}

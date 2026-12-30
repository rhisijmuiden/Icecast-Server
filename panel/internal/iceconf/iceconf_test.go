package iceconf

import (
	"os"
	"path/filepath"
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

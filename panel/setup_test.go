package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rhisijmuiden/icecast-server/panel/internal/iceconf"
)

func initAt(t *testing.T, args ...string) (*iceconf.Config, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "x", "icecast.xml")
	var out bytes.Buffer
	if err := initConfig(append(args, "--config", path), &out); err != nil {
		t.Fatal(err)
	}
	c, err := iceconf.NewFile(path, "").Load()
	if err != nil {
		t.Fatal(err)
	}
	return c, out.String()
}

func TestInit(t *testing.T) {
	c, out := initAt(t, "--hostname", "radio.example")
	if c.SetupNeeded() || c.Hostname() != "radio.example" || out != "admin-password: "+c.Password(iceconf.Admin)+"\n" {
		t.Error(out)
	}
	t.Setenv(adminPasswordEnv, "chosen-password")
	if c, out = initAt(t); c.Password(iceconf.Admin) != "chosen-password" || out != "" {
		t.Error("password from the environment", out)
	}
	t.Setenv(adminPasswordEnv, "short")
	if c, out = initAt(t); c.Password(iceconf.Admin) == "short" || !strings.HasPrefix(out, "admin-password: ") {
		t.Error("a weak password must be replaced", out)
	}
	t.Setenv(adminPasswordEnv, "")
	old := filepath.Join(t.TempDir(), "old.xml")
	os.WriteFile(old, []byte(`<icecast><authentication><admin-password>old</admin-password></authentication><paths><logdir>/old</logdir></paths></icecast>`), 0o600)
	if c, out = initAt(t, "--import", old); c.Password(iceconf.Admin) != "old" || out != "" || c.LogFile("error") != "" {
		t.Error("import", out)
	}
}

func TestInitKeepsExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "icecast.xml")
	os.WriteFile(path, []byte("mine"), 0o600)
	if err := initConfig([]string{"--config", path}, os.Stdout); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "mine" {
		t.Error("overwritten")
	}
}

// The preview in the panel must be the player that visitors get.
func TestWebsitePlayerCopies(t *testing.T) {
	for public, own := range map[string]string{
		"../web/assets/js/player.js":     "web/js/website-player.js",
		"../web/assets/js/live-audio.js": "web/js/live-audio.js",
		"../web/assets/css/player.css":   "web/website-player.css",
	} {
		a, errA := os.ReadFile(public)
		b, errB := os.ReadFile(own)
		if errA != nil || errB != nil || string(a) != string(b) {
			t.Errorf("%s and %s differ, copy one over the other", public, own)
		}
	}
}

package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0}, {"1.0.0~test.1", "1.0.0", -1}, {"1.0.0~test.10", "1.0.0~test.9", 1},
		{"1.10.0", "1.9.9", 1}, {"1.0.1~test.1", "1.0.0", 1}, {"1.0", "1.0.0", -1}, {"2.0-1", "2.0", 1},
	} {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("Compare(%q,%q)=%d", c.a, c.b, got)
		}
		if got := Compare(c.b, c.a); got != -c.want {
			t.Errorf("Compare(%q,%q)=%d", c.b, c.a, got)
		}
	}
}

var debian = Platform{OS: "Debian", Codename: "bookworm", Arch: "amd64"}

// fakeGitHub serves releases: tag -> prerelease. Each has one .deb with content "deb <version>".
func fakeGitHub(t *testing.T, change func(m map[string]any, asset map[string]any)) *GitHub {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	var releases []map[string]any
	for _, v := range []struct {
		tag, version string
		pre          bool
	}{{"v1.0.0", "1.0.0", false}, {"v1.2.0-test.2", "1.2.0~test.2", true}, {"v1.1.0", "1.1.0", false}} {
		body := "deb " + v.version
		file := "icecast-server_" + strings.Replace(v.version, "~", ".", 1) + "_bookworm_amd64.deb"
		sum := sha256.Sum256([]byte(body))
		channel := Production
		if v.pre {
			channel = Testing
		}
		m := map[string]any{"version": v.version, "channel": channel, "assets": []any{
			map[string]any{"codename": "bookworm", "arch": "amd64", "file": file, "sha256": hex.EncodeToString(sum[:]), "size": len(body)}}}
		asset := map[string]any{"name": file, "browser_download_url": srv.URL + "/dl/" + file, "digest": "sha256:" + hex.EncodeToString(sum[:])}
		if change != nil {
			change(m, asset)
		}
		mux.HandleFunc("/dl/"+file, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) })
		mux.HandleFunc("/dl/"+v.tag+"/manifest.json", func(w http.ResponseWriter, _ *http.Request) { json.NewEncoder(w).Encode(m) })
		releases = append(releases, map[string]any{"tag_name": v.tag, "prerelease": v.pre, "body": "notes", "assets": []any{
			asset, map[string]any{"name": "manifest.json", "browser_download_url": srv.URL + "/dl/" + v.tag + "/manifest.json"}}})
	}
	mux.HandleFunc("/repos/"+Repo+"/releases", func(w http.ResponseWriter, _ *http.Request) { json.NewEncoder(w).Encode(releases) })
	return NewGitHub(srv.URL)
}

func TestLatest(t *testing.T) {
	g := fakeGitHub(t, nil)
	for channel, want := range map[string]string{Production: "1.1.0", Testing: "1.2.0~test.2"} {
		rel, err := g.Latest(context.Background(), channel, debian)
		if err != nil || rel.Version != want || rel.Asset == nil {
			t.Errorf("%s: %+v %v", channel, rel, err)
		}
	}
	if rel, err := g.Latest(context.Background(), Production, Platform{Codename: "sid", Arch: "riscv64"}); err != nil || rel.Asset != nil {
		t.Error("unsupported system", err)
	}
}

// run lets the helper handle one request on a system with this version.
func run(t *testing.T, g *GitHub, installed, request string) (Status, []string) {
	t.Helper()
	h := &Helper{StateDir: t.TempDir(), Dir: t.TempDir(), Service: "x.service", GitHub: g, Platform: debian}
	var calls []string
	h.Run = func(_ context.Context, _ io.Writer, _ []string, name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		switch name {
		case "dpkg-query":
			return installed, nil
		case "dpkg-deb":
			data, err := os.ReadFile(args[1])
			if args[2] == "Package" {
				return Package, err
			}
			return strings.TrimPrefix(string(data), "deb "), err
		}
		return "", nil
	}
	path := filepath.Join(h.StateDir, requestFile)
	os.WriteFile(path, []byte(request), 0o600)
	h.Handle(context.Background())
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("request must be deleted")
	}
	st, _ := ReadStatus(h.Dir)
	return st, calls
}

func TestHelper(t *testing.T) {
	good := fakeGitHub(t, nil)
	const prod, test = `{"action":"update","channel":"production"}`, `{"action":"update","channel":"test"}`
	for _, c := range []struct {
		name, installed, request string
		gh                       *GitHub
		state, code, version     string
		flag                     string // must be in the apt-get call
	}{
		{"update", "1.0.0", prod, good, "done", "", "1.1.0", "--force-confold"},
		{"to test", "1.0.0", test, good, "done", "", "1.2.0~test.2", ""},
		{"back to production", "1.2.0~test.1", prod, good, "done", "", "1.1.0", "--allow-downgrades"},
		{"no downgrade", "1.3.0", prod, good, "failed", "no_update", "", ""},
		{"same version", "1.1.0", prod, good, "failed", "no_update", "", ""},
		{"wrong sum", "1.0.0", prod, fakeGitHub(t, func(m, _ map[string]any) {
			m["assets"].([]any)[0].(map[string]any)["sha256"] = strings.Repeat("0", 64)
		}), "failed", "verify_failed", "", ""},
		{"wrong digest", "1.0.0", prod, fakeGitHub(t, func(_, a map[string]any) { a["digest"] = "sha256:00" }), "failed", "verify_failed", "", ""},
		{"other version inside", "1.0.0", prod, fakeGitHub(t, func(m, _ map[string]any) { m["version"] = "9.0" }), "failed", "verify_failed", "", ""},
		{"test build on production", "1.0.0", prod, fakeGitHub(t, func(m, _ map[string]any) { m["channel"] = "test" }), "failed", "check_failed", "", ""},
		{"restart", "1.0.0", `{"action":"restart"}`, good, "done", "", "", ""},
	} {
		st, calls := run(t, c.gh, c.installed, c.request)
		if st.State != c.state || st.ErrorCode != c.code || st.Version != c.version {
			t.Errorf("%s: %+v", c.name, st)
		}
		i := slices.IndexFunc(calls, func(s string) bool { return strings.HasPrefix(s, "apt-get ") })
		if (i >= 0) != (c.version != "") {
			t.Errorf("%s: calls %v", c.name, calls)
		}
		if i >= 0 && (!strings.Contains(calls[i], c.flag) || strings.Contains(calls[i], "--allow-downgrades") != (c.flag == "--allow-downgrades")) {
			t.Errorf("%s: %s", c.name, calls[i])
		}
	}
	for _, bad := range []string{``, `{}`, `[]`, `{"action":"update"}`, `{"action":"update","channel":"x"}`, `{"action":"restart","unit":"ssh"}`,
		`{"action":"restart"}{}`, strings.Repeat(" ", 2000) + `{"action":"restart"}`} {
		if _, calls := run(t, good, "1.0.0", bad); len(calls) != 0 {
			t.Errorf("request %.40q ran %v", bad, calls)
		}
	}
}

func TestRequestSymlinkIsRefused(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "other.json")
	os.WriteFile(target, []byte(`{"action":"restart"}`), 0o600)
	os.Symlink(target, filepath.Join(dir, requestFile))
	if _, err := takeRequest(dir); err == nil {
		t.Error("followed a symlink")
	}
	if _, err := os.Stat(target); err != nil {
		t.Error("the target must stay")
	}
}

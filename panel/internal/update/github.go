// Package update finds releases on GitHub and installs them.
package update

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

const (
	Repo       = "rhisijmuiden/Icecast-Server"
	apiBase    = "https://api.github.com"
	Production = "production"
	Testing    = "test"
	Package    = "icecast-server"

	maxDeb = 200 << 20
)

// ErrNoRelease means that this channel has no usable release.
var ErrNoRelease = errors.New("no release")

type Asset struct {
	Codename string `json:"codename"`
	Arch     string `json:"arch"`
	File     string `json:"file"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
}

type manifest struct {
	Version string  `json:"version"`
	Channel string  `json:"channel"`
	Assets  []Asset `json:"assets"`
}

type ghAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest"`
}

type ghRelease struct {
	Tag        string    `json:"tag_name"`
	Body       string    `json:"body"`
	HTMLURL    string    `json:"html_url"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Assets     []ghAsset `json:"assets"`
}

func (r *ghRelease) asset(name string) *ghAsset {
	for i := range r.Assets {
		if r.Assets[i].Name == name {
			return &r.Assets[i]
		}
	}
	return nil
}

// Release is the newest release of a channel. Asset is nil when there is no
// package for this system.
type Release struct {
	Version, Notes, URL string
	Asset               *Asset
	downloadURL, digest string
}

// Platform is the Debian codename and architecture.
type Platform struct{ OS, Codename, Arch string }

func CurrentPlatform() Platform {
	p := Platform{OS: runtime.GOOS, Arch: runtime.GOARCH}
	if p.Arch == "arm" {
		p.Arch = "armhf"
	}
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return p
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), "=")
		v = strings.Trim(v, `"'`)
		switch k {
		case "PRETTY_NAME":
			p.OS = v
		case "VERSION_CODENAME":
			p.Codename = v
		}
	}
	return p
}

// GitHub looks up releases. Base replaces the API address in tests.
type GitHub struct {
	Base string
	HTTP *http.Client
}

// NewGitHub uses base when set (tests), else the real GitHub, https only.
func NewGitHub(base string) *GitHub {
	strict := base == ""
	if strict {
		base = apiBase
	}
	return &GitHub{Base: strings.TrimRight(base, "/"), HTTP: &http.Client{
		Timeout: 10 * time.Minute, // also covers downloading the package
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 5 || (strict && req.URL.Scheme != "https") {
				return errors.New("redirect refused")
			}
			return nil
		},
	}}
}

func (g *GitHub) open(ctx context.Context, u string) (io.ReadCloser, error) {
	p, err := url.Parse(u)
	if err != nil {
		return nil, err
	}
	if p.Scheme != "https" && !strings.HasPrefix(g.Base, "http://") {
		return nil, errors.New("only https downloads are allowed")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "icecast-panel")
	res, err := g.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("HTTP %d for %s", res.StatusCode, p.Path)
	}
	return res.Body, nil
}

func (g *GitHub) getJSON(ctx context.Context, u string, v any) error {
	body, err := g.open(ctx, u)
	if err != nil {
		return err
	}
	defer body.Close()
	return json.NewDecoder(io.LimitReader(body, 8<<20)).Decode(v)
}

var (
	validVersion = regexp.MustCompile(`^[0-9][A-Za-z0-9.+~-]{0,60}$`)
	validFile    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+~-]{0,150}\.deb$`)
	validSHA     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Latest returns the newest release of a channel. The test channel also offers
// a production release when that is newer.
func (g *GitHub) Latest(ctx context.Context, channel string, p Platform) (*Release, error) {
	var all []ghRelease
	if err := g.getJSON(ctx, g.Base+"/repos/"+Repo+"/releases?per_page=50", &all); err != nil {
		return nil, err
	}
	var list []ghRelease
	for _, r := range all {
		if !r.Draft && (channel == Testing || !r.Prerelease) && r.asset("manifest.json") != nil {
			list = append(list, r)
		}
	}
	if len(list) == 0 {
		return nil, ErrNoRelease
	}
	sort.SliceStable(list, func(i, j int) bool {
		return Compare(versionOfTag(list[i].Tag), versionOfTag(list[j].Tag)) > 0
	})
	r := list[0]
	var m manifest
	if err := g.getJSON(ctx, r.asset("manifest.json").URL, &m); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	if !validVersion.MatchString(m.Version) || (channel == Production && (m.Channel != Production || IsTest(m.Version))) {
		return nil, errors.New("manifest does not fit the release")
	}
	rel := &Release{Version: m.Version, Notes: r.Body, URL: r.HTMLURL}
	for _, a := range m.Assets {
		if a.Codename != p.Codename || a.Arch != p.Arch {
			continue
		}
		gh := r.asset(a.File)
		if gh == nil || !validFile.MatchString(a.File) || !validSHA.MatchString(a.SHA256) || a.Size <= 0 || a.Size > maxDeb {
			return nil, errors.New("manifest has a broken asset")
		}
		rel.Asset, rel.downloadURL, rel.digest = &a, gh.URL, gh.Digest
		break
	}
	return rel, nil
}

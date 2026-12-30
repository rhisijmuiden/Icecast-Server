package iceconf

import (
	"cmp"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/beevik/etree"
)

// Mount is MountConfig of the API contract.
type Mount struct {
	Path             string `json:"path"`
	Name             string `json:"name"`
	Description      string `json:"description"`
	Genre            string `json:"genre"`
	URL              string `json:"url"`
	Hidden           bool   `json:"hidden"`
	Public           bool   `json:"public"`
	MaxListeners     int    `json:"maxListeners"`
	Fallback         string `json:"fallback"`
	FallbackOverride bool   `json:"fallbackOverride"`
	Username         string `json:"username"`
	HasPassword      bool   `json:"hasPassword"`
}

func (c *Config) mountElements(path string) []*etree.Element {
	var out []*etree.Element
	for _, e := range c.root.SelectElements("mount") {
		if e.SelectAttrValue("type", "normal") != "normal" {
			continue
		}
		name := text(e, "mount-name")
		if name != "" && (path == "" || name == path) {
			out = append(out, e)
		}
	}
	return out
}

// Mounts lists the mounts with the values Icecast uses. Of several <mount>
// blocks for the same path Icecast only uses the first (config_find_mount); it
// fills settings that are missing there from a <mount type="default">.
func (c *Config) Mounts() []Mount {
	out := []Mount{}
	seen := map[string]bool{}
	for _, e := range c.mountElements("") {
		if p := text(e, "mount-name"); !seen[p] {
			seen[p] = true
			out = append(out, readMount(e, c.mountDefaults(p)))
		}
	}
	return out
}

func (c *Config) Mount(path string) (Mount, bool) {
	if l := c.mountElements(path); path != "" && len(l) > 0 {
		return readMount(l[0], c.mountDefaults(path)), true
	}
	return Mount{}, false
}

// mountDefaults returns the first <mount type="default"> for this path, or nil.
// Its mount-name is a pattern; without one it holds for every mount.
func (c *Config) mountDefaults(mount string) *etree.Element {
	for _, e := range c.root.SelectElements("mount") {
		if e.SelectAttrValue("type", "") != "default" {
			continue
		}
		pattern := strings.ReplaceAll(text(e, "mount-name"), "[!", "[^") // fnmatch to path.Match
		if ok, _ := path.Match(pattern, mount); ok || pattern == "" {
			return e
		}
	}
	return nil
}

// readMount follows merge_mounts of Icecast; def may be nil. A user name and
// password are never inherited.
func readMount(e, def *etree.Element) Mount {
	either := func(tag string) string {
		if v := text(e, tag); v != "" {
			return v
		}
		return text(def, tag)
	}
	limit := func(e *etree.Element) int { return max(0, intOr(text(e, "max-listeners"), 0)) }
	override := func(e *etree.Element) bool {
		v := strings.ToLower(text(e, "fallback-override"))
		return v == "all" || v == "own" || isTrue(v)
	}
	public := text(e, "public")
	if public == "" || public == "-1" || strings.EqualFold(public, "client") {
		public = text(def, "public")
	}
	return Mount{
		Path:             text(e, "mount-name"),
		Name:             either("stream-name"),
		Description:      either("stream-description"),
		Genre:            either("genre"),
		URL:              either("stream-url"),
		Hidden:           isTrue(text(e, "hidden")) || isTrue(text(def, "hidden")),
		Public:           isTrue(public) && public != "-1",
		MaxListeners:     cmp.Or(limit(e), limit(def)),
		Fallback:         either("fallback-mount"),
		FallbackOverride: override(e) || override(def),
		Username:         text(e, "username"),
		HasPassword:      raw(e, "password") != "",
	}
}

// PutMount creates or updates a mount. An empty password keeps the old one.
// Only changed fields are written, so special values such as
// <public>client</public> survive an unrelated edit.
func (c *Config) PutMount(m Mount, password string) {
	var e *etree.Element
	created := false
	if l := c.mountElements(m.Path); len(l) > 0 {
		e = l[0]
	} else {
		created = true
		e = etree.NewElement("mount")
		e.CreateAttr("type", "normal")
		c.insertTop(e)
		set(e, "mount-name", m.Path)
	}
	old := readMount(e, c.mountDefaults(m.Path))
	str := func(tag, was, now string) {
		if was != now {
			set(e, tag, now)
		}
	}
	str("stream-name", old.Name, m.Name)
	str("stream-description", old.Description, m.Description)
	str("stream-url", old.URL, m.URL)
	str("genre", old.Genre, m.Genre)
	str("fallback-mount", old.Fallback, m.Fallback)
	str("username", old.Username, m.Username)
	if created || old.Hidden != m.Hidden {
		set(e, "hidden", boolText(m.Hidden))
	}
	if created || old.Public != m.Public {
		set(e, "public", boolText(m.Public))
	}
	if old.MaxListeners != m.MaxListeners {
		v := ""
		if m.MaxListeners > 0 {
			v = strconv.Itoa(m.MaxListeners)
		}
		set(e, "max-listeners", v)
	}
	if old.FallbackOverride != m.FallbackOverride {
		v := "none"
		if m.FallbackOverride {
			v = "all"
		}
		set(e, "fallback-override", v)
	}
	if password != "" {
		set(e, "password", password)
	}
}

// ClearMountPassword goes back to the shared source password.
func (c *Config) ClearMountPassword(path string) {
	for _, e := range c.mountElements(path) {
		removeAll(e, "password")
	}
}

func (c *Config) DeleteMount(path string) bool {
	l := c.mountElements(path)
	if path == "" {
		return false
	}
	for _, e := range l {
		remove(c.root, e)
	}
	return len(l) > 0
}

// RelayConfig is Relay of the API contract.
type RelayConfig struct {
	Mount       string `json:"mount"`
	URL         string `json:"url"`
	OnDemand    bool   `json:"onDemand"`
	Username    string `json:"username"`
	HasPassword bool   `json:"hasPassword"`
	Metadata    bool   `json:"metadata"`
	Live        bool   `json:"live"`
}

type relayRef struct {
	el    *etree.Element
	mount string
}

func (c *Config) relayRefs() []relayRef {
	var out []relayRef
	for _, e := range c.root.SelectElements("relay") {
		m := text(e, "local-mount")
		if m == "" { // the old flat form falls back to the remote mount
			m = text(e, "mount")
		}
		if m != "" {
			out = append(out, relayRef{e, m})
		}
	}
	for _, me := range c.mountElements("") {
		for _, e := range me.SelectElements("relay") {
			out = append(out, relayRef{e, text(me, "mount-name")})
		}
	}
	return out
}

// upstream returns the first real upstream, or nil for the old flat form.
func upstream(e *etree.Element) *etree.Element {
	for _, u := range e.SelectElements("upstream") {
		if u.SelectAttrValue("type", "normal") == "normal" {
			return u
		}
	}
	return nil
}

// layers lists the elements that define the effective upstream, strongest first.
func layers(e *etree.Element) []*etree.Element {
	var out []*etree.Element
	if u := upstream(e); u != nil {
		out = append(out, u)
	}
	for _, u := range e.SelectElements("upstream") {
		if u.SelectAttrValue("type", "normal") == "default" {
			out = append(out, u)
		}
	}
	return append(out, e)
}

func (c *Config) readRelay(r relayRef) (rc RelayConfig, password string) {
	rc = RelayConfig{Mount: r.mount, Metadata: true}
	rc.OnDemand = isTrue(text(c.root, "relays-on-demand"))
	if v := text(r.el, "on-demand"); v != "" {
		rc.OnDemand = isTrue(v)
	}
	var host, port, path string
	keep := func(dst *string, v string) {
		if *dst == "" {
			*dst = v
		}
	}
	scheme, meta := "http", ""
	for _, l := range layers(r.el) {
		if u, err := url.Parse(text(l, "uri")); err == nil && u.Host != "" {
			if host == "" {
				scheme = u.Scheme
			}
			keep(&host, u.Hostname())
			keep(&port, u.Port())
			keep(&path, u.EscapedPath())
			if u.User != nil {
				keep(&rc.Username, u.User.Username())
				pw, _ := u.User.Password()
				keep(&password, pw)
			}
		}
		keep(&host, text(l, "server"))
		keep(&port, text(l, "port"))
		keep(&path, text(l, "mount"))
		keep(&rc.Username, text(l, "username"))
		keep(&password, raw(l, "password"))
		keep(&meta, text(l, "relay-shoutcast-metadata"))
	}
	if meta != "" {
		rc.Metadata = isTrue(meta)
	}
	if host != "" {
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		if port != "" {
			host += ":" + port
		}
		if path == "" {
			path = "/"
		}
		rc.URL = scheme + "://" + host + path
	}
	rc.HasPassword = password != ""
	return rc, password
}

func (c *Config) Relays() []RelayConfig {
	out := []RelayConfig{}
	for _, r := range c.relayRefs() {
		rc, _ := c.readRelay(r)
		out = append(out, rc)
	}
	return out
}

// Relay returns one relay and its stored password.
func (c *Config) Relay(mount string) (RelayConfig, string, bool) {
	for _, r := range c.relayRefs() {
		if r.mount == mount {
			rc, pw := c.readRelay(r)
			return rc, pw, true
		}
	}
	return RelayConfig{}, "", false
}

// PutRelay creates or updates a relay. An empty password keeps the old one.
func (c *Config) PutRelay(rc RelayConfig, password string) {
	var e *etree.Element
	oldPassword := ""
	for _, r := range c.relayRefs() {
		if r.mount == rc.Mount {
			e = r.el
			_, oldPassword = c.readRelay(r)
			break
		}
	}
	if e == nil {
		e = etree.NewElement("relay")
		c.insertTop(e)
		set(e, "local-mount", rc.Mount)
	}
	set(e, "on-demand", boolText(rc.OnDemand))
	u := upstream(e)
	if u == nil {
		u = etree.NewElement("upstream")
		u.CreateAttr("type", "normal")
		addChild(e, u)
		// Convert the old flat form; other elements stay.
		if e.Parent() != nil && e.Parent().Tag == "icecast" && text(e, "local-mount") == "" {
			set(e, "local-mount", rc.Mount)
		}
		for _, tag := range []string{"server", "port", "mount", "uri", "username", "password", "relay-shoutcast-metadata"} {
			removeAll(e, tag)
		}
	}
	for _, tag := range []string{"server", "port", "mount"} {
		removeAll(u, tag)
	}
	set(u, "uri", rc.URL)
	set(u, "username", rc.Username)
	if password == "" {
		password = oldPassword
	}
	set(u, "password", password)
	set(u, "relay-shoutcast-metadata", boolText(rc.Metadata))
}

// ClearRelayPassword removes the password at every level where it can be set.
func (c *Config) ClearRelayPassword(mount string) {
	for _, r := range c.relayRefs() {
		if r.mount == mount {
			for _, l := range layers(r.el) {
				removeAll(l, "password")
			}
		}
	}
}

func (c *Config) DeleteRelay(mount string) bool {
	found := false
	for _, r := range c.relayRefs() {
		if r.mount == mount {
			remove(r.el.Parent(), r.el)
			found = true
		}
	}
	return found
}

package iceconf

import (
	"net/url"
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

func (c *Config) Mounts() []Mount {
	out := []Mount{}
	seen := map[string]bool{}
	for _, e := range c.mountElements("") {
		// TODO(DevPiet): Icecast merges duplicate <mount> blocks; we only show the first one.
		if p := text(e, "mount-name"); !seen[p] {
			seen[p] = true
			out = append(out, readMount(e))
		}
	}
	return out
}

func (c *Config) Mount(path string) (Mount, bool) {
	if l := c.mountElements(path); path != "" && len(l) > 0 {
		return readMount(l[0]), true
	}
	return Mount{}, false
}

func readMount(e *etree.Element) Mount {
	override := strings.ToLower(text(e, "fallback-override"))
	max := intOr(text(e, "max-listeners"), 0)
	if max < 0 {
		max = 0
	}
	return Mount{
		Path:             text(e, "mount-name"),
		Name:             text(e, "stream-name"),
		Description:      text(e, "stream-description"),
		Genre:            text(e, "genre"),
		URL:              text(e, "stream-url"),
		Hidden:           isTrue(text(e, "hidden")),
		Public:           isTrue(text(e, "public")) && text(e, "public") != "-1",
		MaxListeners:     max,
		Fallback:         text(e, "fallback-mount"),
		FallbackOverride: override == "all" || override == "own" || isTrue(override),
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
	old := readMount(e)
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

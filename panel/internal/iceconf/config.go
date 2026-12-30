package iceconf

import (
	"net"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/beevik/etree"
)

const DefaultPassword = "hackme"

const defaultDirectory = "https://dir.xiph.org/cgi-bin/yp-cgi"

// Password kinds.
const (
	Admin  = "admin"
	Source = "source"
	Relay  = "relay"
)

func (c *Config) auth(tag string) string { return raw(lastChild(c.root, "authentication"), tag) }

func (c *Config) AdminUser() string {
	if u := c.auth("admin-user"); u != "" {
		return u
	}
	return "admin"
}
func (c *Config) SetAdminUser(u string) { set(c.section("authentication"), "admin-user", u) }

func (c *Config) Password(kind string) string { return c.auth(kind + "-password") }
func (c *Config) SetPassword(kind, password string) {
	set(c.section("authentication"), kind+"-password", password)
}

// SetupNeeded is true while a well-known default password is still in use.
func (c *Config) SetupNeeded() bool {
	for _, k := range []string{Admin, Source, Relay} {
		if c.Password(k) == DefaultPassword {
			return true
		}
	}
	return false
}

// Settings are the general server settings of the API contract.
type Settings struct {
	Hostname   string `json:"hostname"`
	Location   string `json:"location"`
	AdminEmail string `json:"adminEmail"`
	MaxClients int    `json:"maxClients"`
	MaxSources int    `json:"maxSources"`
	BurstSize  int    `json:"burstSize"`
	Port       int    `json:"port"`
	Directory  bool   `json:"directory"`
}

func intOr(s string, def int) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return def
}

func (c *Config) Hostname() string {
	if h := text(c.root, "hostname"); h != "" {
		return h
	}
	return "localhost"
}

func (c *Config) Settings() Settings {
	lim := lastChild(c.root, "limits")
	return Settings{
		Hostname:   c.Hostname(),
		Location:   text(c.root, "location"),
		AdminEmail: text(c.root, "admin"),
		MaxClients: intOr(text(lim, "clients"), 256),
		MaxSources: intOr(text(lim, "sources"), 16),
		BurstSize:  intOr(text(lim, "burst-size"), 65536),
		Port:       c.Listen().Port,
		Directory:  c.root.SelectElement("yp-directory") != nil || c.root.SelectElement("directory") != nil,
	}
}

func (c *Config) SetSettings(s Settings) {
	old := c.Settings()
	set(c.root, "hostname", s.Hostname)
	set(c.root, "location", s.Location)
	set(c.root, "admin", s.AdminEmail)
	lim := c.section("limits")
	set(lim, "clients", strconv.Itoa(s.MaxClients))
	set(lim, "sources", strconv.Itoa(s.MaxSources))
	set(lim, "burst-size", strconv.Itoa(s.BurstSize))
	if s.Port != old.Port {
		if sock := c.firstSocket(); sock != nil {
			set(sock, "port", strconv.Itoa(s.Port))
		} else {
			set(c.root, "port", strconv.Itoa(s.Port))
		}
	}
	if s.Directory != old.Directory {
		removeAll(c.root, "yp-directory")
		removeAll(c.root, "directory")
		if s.Directory {
			e := etree.NewElement("yp-directory")
			e.CreateAttr("url", defaultDirectory)
			c.insertTop(e)
			opt := etree.NewElement("option")
			opt.CreateAttr("name", "timeout")
			opt.CreateAttr("value", "15")
			addChild(e, opt)
		}
	}
}

// Listen describes the first listen socket.
type Listen struct {
	Bind string
	Port int
	TLS  bool // plain HTTP is not available on this port
}

func (c *Config) firstSocket() *etree.Element {
	for _, s := range c.root.SelectElements("listen-socket") {
		if s.SelectAttrValue("type", "normal") != "virtual" {
			return s
		}
	}
	return nil
}

func (c *Config) Listen() Listen {
	s := c.firstSocket()
	if s == nil {
		return Listen{Bind: text(c.root, "bind-address"), Port: intOr(text(c.root, "port"), 8000)}
	}
	mode := strings.ToLower(text(s, "tls"))
	if mode == "" {
		mode = strings.ToLower(text(s, "ssl"))
	}
	return Listen{
		Bind: text(s, "bind-address"),
		Port: intOr(text(s, "port"), 8000),
		TLS:  mode == "auto_no_plain" || mode == "rfc2818" || isTrue(mode),
	}
}

// Listens returns all listen sockets by port number.
func (c *Config) Listens() map[int]Listen {
	first := c.Listen()
	out := map[int]Listen{first.Port: first}
	for _, s := range c.root.SelectElements("listen-socket") {
		if s.SelectAttrValue("type", "normal") != "virtual" {
			l := Listen{Bind: text(s, "bind-address"), Port: intOr(text(s, "port"), 8000)}
			if _, seen := out[l.Port]; !seen {
				out[l.Port] = l
			}
		}
	}
	return out
}

// BaseURL is the address on which the panel reaches Icecast.
func (l Listen) BaseURL() string {
	host := l.Bind
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return l.Scheme() + "://" + net.JoinHostPort(host, strconv.Itoa(l.Port))
}

func (l Listen) Scheme() string {
	if l.TLS {
		return "https"
	}
	return "http"
}

// LogFile returns the path of the error or access log; "" when not a file.
func (c *Config) LogFile(name string) string {
	file := text(lastChild(c.root, "logging"), name+"log")
	dir := text(lastChild(c.root, "paths"), "logdir")
	if file == "" || file == "-" || dir == "" {
		return ""
	}
	return filepath.Join(dir, filepath.Base(file))
}

// RestartKey changes when a setting changes that Icecast only applies at start.
func (c *Config) RestartKey() string {
	var sb strings.Builder
	sec := lastChild(c.root, "security")
	sb.WriteString(text(sec, "chroot"))
	if sec != nil {
		if o := sec.SelectElement("changeowner"); o != nil {
			sb.WriteString(text(o, "user") + text(o, "group"))
		}
	}
	return sb.String()
}

// AdoptPaths takes the installation-specific paths and process settings of
// from, so an imported file works on this machine.
func (c *Config) AdoptPaths(from *Config) {
	src, dst := lastChild(from.root, "paths"), c.section("paths")
	for _, tag := range []string{"basedir", "logdir", "webroot", "adminroot", "reportxmldb"} {
		set(dst, tag, text(src, tag))
	}
	removeAll(dst, "pidfile")
	srcSec, dstSec := lastChild(from.root, "security"), c.section("security")
	removeAll(dstSec, "changeowner")
	if text(srcSec, "chroot") != "" || text(dstSec, "chroot") != "" {
		set(dstSec, "chroot", boolText(isTrue(text(srcSec, "chroot"))))
	}
	if srcSec != nil {
		if o := srcSec.SelectElement("changeowner"); o != nil {
			addChild(dstSec, o.Copy())
		}
	}
}

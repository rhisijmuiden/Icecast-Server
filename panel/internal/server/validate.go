package server

import (
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	minPassword = 10
	maxPassword = 128
)

var (
	mountPattern    = regexp.MustCompile(`^/[A-Za-z0-9._~/-]{1,200}$`)
	hostPattern     = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	ipv6Pattern     = regexp.MustCompile(`^[0-9A-Fa-f:.]{2,45}$`)
	selectorPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
)

func validMount(p string) bool {
	if !mountPattern.MatchString(p) || strings.Contains(p, "//") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	first := strings.SplitN(p[1:], "/", 2)[0]
	return first != "admin" && first != "api"
}

func validHost(h string) bool { return hostPattern.MatchString(h) || ipv6Pattern.MatchString(h) }

// cleanText trims a text field; ok is false for control characters (which XML
// cannot hold and which could break mail headers) or when too long.
func cleanText(s *string, max int) bool {
	*s = strings.TrimSpace(*s)
	return utf8.ValidString(*s) && utf8.RuneCountInString(*s) <= max &&
		!strings.ContainsFunc(*s, func(r rune) bool { return unicode.IsControl(r) || r == 0xFFFE || r == 0xFFFF })
}

// printable is true for printable ASCII without spaces at either end.
func printable(s string, min, max int) bool {
	if len(s) < min || len(s) > max || strings.TrimSpace(s) != s {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r > 0x7e })
}

// ValidPassword is the rule for passwords that people set in the panel.
func ValidPassword(p string) bool { return printable(p, minPassword, maxPassword) }

// validUser refuses ":", which HTTP basic auth cannot carry in a name.
func validUser(u string) bool { return printable(u, 1, 64) && !strings.Contains(u, ":") }

func validEmail(a string) bool {
	p, err := mail.ParseAddress(a)
	return err == nil && p.Address == a && len(a) <= 254
}

func validWebURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && len(s) <= 1000
}

// coreRelaysHTTPS: Icecast 2.5.0 has no TLS for relays. It ignores an https
// address and silently connects to 127.0.0.1:80 instead, so we refuse it.
// Set to true when src/slave.c learns TLS.
const coreRelaysHTTPS = false

// parseRelayURL validates the address of an upstream stream.
func parseRelayURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || len(raw) > 1000 ||
		u.User != nil || !printable(u.String(), 1, 1000) {
		return nil, invalid("url")
	}
	// Icecast only uses host, port and path; a query would get lost.
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, apiError{status: 422, Code: "invalid", Field: "url", Detail: "query_unsupported"}
	}
	if u.Scheme == "https" && !coreRelaysHTTPS {
		return nil, apiError{status: 422, Code: "https_unsupported", Field: "url"}
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u, nil
}

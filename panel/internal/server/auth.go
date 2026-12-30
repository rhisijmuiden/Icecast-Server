package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/iceconf"
)

const (
	sessionCookie = "icp_session"
	sessionIdle   = 12 * time.Hour
	sessionMax    = 7 * 24 * time.Hour
	maxSessions   = 1000
)

type session struct {
	created, used time.Time
	credentials   [32]byte
}

// sessions live in memory only; the token itself is never kept.
type sessions struct {
	key  []byte
	mu   sync.Mutex
	list map[[32]byte]*session
}

func newSessions() *sessions {
	key := make([]byte, 32)
	rand.Read(key)
	return &sessions{key: key, list: map[[32]byte]*session{}}
}

// fingerprint ties a session to the credentials it was made with, so every
// way of changing the password ends it.
func (s *sessions) fingerprint(c *iceconf.Config) (out [32]byte) {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(c.AdminUser() + "\x00" + c.Password(iceconf.Admin)))
	copy(out[:], m.Sum(nil))
	return out
}

func (s *sessions) create(c *iceconf.Config, now time.Time) string {
	raw := make([]byte, 32)
	rand.Read(raw)
	token := hex.EncodeToString(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	var oldest [32]byte
	for id, x := range s.list {
		if x.expired(now) {
			delete(s.list, id)
		} else if o := s.list[oldest]; o == nil || x.used.Before(o.used) {
			oldest = id
		}
	}
	if len(s.list) >= maxSessions {
		delete(s.list, oldest)
	}
	s.list[sha256.Sum256([]byte(token))] = &session{created: now, used: now, credentials: s.fingerprint(c)}
	return token
}

func (x *session) expired(now time.Time) bool {
	return now.Sub(x.used) > sessionIdle || now.Sub(x.created) > sessionMax
}

func (s *sessions) valid(token string, c *iceconf.Config, now time.Time) bool {
	id := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.list[id]
	if x == nil {
		return false
	}
	if x.expired(now) || x.credentials != s.fingerprint(c) {
		delete(s.list, id)
		return false
	}
	x.used = now
	return true
}

// rebind keeps this session alive after it changed the credentials.
func (s *sessions) rebind(token string, c *iceconf.Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if x := s.list[sha256.Sum256([]byte(token))]; x != nil {
		x.credentials = s.fingerprint(c)
	}
}

func (s *sessions) remove(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.list, sha256.Sum256([]byte(token)))
}

// limiter slows down password guessing, per address and for everyone together.
type limiter struct {
	mu     sync.Mutex
	byIP   map[string]*failures
	global failures
}

type failures struct {
	count int
	last  time.Time
	next  time.Time
}

const (
	freeTries       = 5
	freeTriesGlobal = 50
	maxDelay        = 15 * time.Minute
	// Everyone shares this one, so keep it short: it must not lock out the owner.
	maxDelayGlobal = 5 * time.Second
	forgetFailures = time.Hour
)

func newLimiter() *limiter { return &limiter{byIP: map[string]*failures{}} }

func (f *failures) hit(now time.Time, free int, limit time.Duration) {
	if now.Sub(f.last) > forgetFailures {
		f.count = 0
	}
	f.count++
	f.last = now
	if f.count >= free {
		f.next = now.Add(min(time.Second<<min(f.count-free, 20), limit))
	}
}

// begin counts the attempt as failed in advance, so parallel guesses do not
// slip through. It returns how long to wait when the attempt is refused.
func (l *limiter) begin(ip string, now time.Time) (wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.byIP[ip]
	if f == nil {
		if len(l.byIP) > 10000 {
			for k, v := range l.byIP {
				if len(l.byIP) > 10000 || now.Sub(v.last) > forgetFailures {
					delete(l.byIP, k)
				}
			}
		}
		f = &failures{}
		l.byIP[ip] = f
	}
	if wait = max(f.next.Sub(now), l.global.next.Sub(now)); wait > 0 {
		return wait
	}
	f.hit(now, freeTries, maxDelay)
	l.global.hit(now, freeTriesGlobal, maxDelayGlobal)
	return 0
}

func (l *limiter) success(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.byIP, ip)
	if l.global.count > 0 {
		l.global.count--
	}
	l.global.next = time.Time{}
}

// equal compares in constant time, also for different lengths.
func equal(a, b string) bool {
	x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

// clientIP is the key for the limiter: the address, or the /64 for IPv6.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if s.TrustProxy {
		// The last entry was added by our own proxy, earlier ones can be forged.
		if list := r.Header.Values("X-Forwarded-For"); len(list) > 0 {
			parts := strings.Split(list[len(list)-1], ",")
			host = strings.TrimSpace(parts[len(parts)-1])
		}
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return "unknown"
	}
	ip = ip.Unmap()
	if ip.Is6() {
		p, _ := ip.WithZone("").Prefix(64)
		return p.String()
	}
	return ip.String()
}

func (s *Server) secure(r *http.Request) bool {
	return r.TLS != nil || (s.TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https")
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: s.secure(r)})
}

func token(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

// checkPassword verifies the admin password with throttling.
func (s *Server) checkPassword(r *http.Request, conf *iceconf.Config, user, password string) error {
	ip := s.clientIP(r)
	if wait := s.limiter.begin(ip, time.Now()); wait > 0 {
		return apiError{status: 429, Code: "rate_limited", RetryAfter: int(wait/time.Second) + 1}
	}
	want := conf.Password(iceconf.Admin)
	okUser, okPass := equal(user, conf.AdminUser()), equal(password, want)
	if !okUser || !okPass || want == "" {
		return apiError{status: 401, Code: "unauthorized"}
	}
	s.limiter.success(ip)
	return nil
}

// Package icecast talks to the admin interface of a running Icecast server.
package icecast

import (
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/iceconf"
)

var (
	ErrDown         = errors.New("icecast is not reachable")
	ErrUnauthorized = errors.New("icecast refused the admin credentials")
	ErrNotFound     = errors.New("no such mount or client")
)

// requestTimeout covers a whole request: a hanging server counts as down.
const requestTimeout = 5 * time.Second

// Endpoint is an address with admin credentials.
type Endpoint struct {
	Listen iceconf.Listen
	User   string
	Pass   string
}

func EndpointOf(c *iceconf.Config) Endpoint {
	return Endpoint{Listen: c.Listen(), User: c.AdminUser(), Pass: c.Password(iceconf.Admin)}
}

// Client uses the endpoint from icecast.xml. While the running Icecast has not
// taken over a change yet (new port, new password), it falls back to the last
// endpoint that worked.
type Client struct {
	file *iceconf.File
	http *http.Client
	// stream has no overall timeout, only one for the start.
	stream *http.Client

	mu       sync.Mutex
	lastGood *Endpoint
	stats    *Stats
	statsAt  time.Time
}

func New(file *iceconf.File) *Client {
	transport := &http.Transport{
		Proxy:                 nil,  // never send admin credentials through a proxy
		DisableKeepAlives:     true, // idle connections would count as Icecast clients
		DisableCompression:    true,
		DialContext:           (&net.Dialer{Timeout: requestTimeout}).DialContext,
		DialTLSContext:        dialTLS,
		ResponseHeaderTimeout: requestTimeout,
	}
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{file: file,
		http:   &http.Client{Timeout: requestTimeout, Transport: transport, CheckRedirect: noRedirect},
		stream: &http.Client{Transport: transport, CheckRedirect: noRedirect},
	}
}

// dialTLS verifies certificates except on loopback, where Icecast usually has
// a certificate for its public name.
func dialTLS(ctx context.Context, network, addr string) (net.Conn, error) {
	host, _, _ := net.SplitHostPort(addr)
	ip := net.ParseIP(host)
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: requestTimeout}, Config: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: ip != nil && ip.IsLoopback()}}
	return d.DialContext(ctx, network, addr)
}

// DoAt sends one admin request to exactly this endpoint.
func (c *Client) DoAt(ctx context.Context, ep Endpoint, method, path string, q url.Values) ([]byte, error) {
	u := ep.Listen.BaseURL() + "/admin/" + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(ep.User, ep.Pass)
	req.Header.Set("User-Agent", "icecast-panel")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDown, errors.Unwrap(err))
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDown, err)
	}
	switch {
	case res.StatusCode == 401 || res.StatusCode == 403:
		return nil, ErrUnauthorized
	case res.StatusCode == 404 || res.StatusCode == 400:
		return nil, ErrNotFound
	case res.StatusCode != 200:
		return nil, fmt.Errorf("icecast answered HTTP %d", res.StatusCode)
	}
	return body, nil
}

func (c *Client) good() *Endpoint {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastGood
}

func (c *Client) setGood(ep Endpoint) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastGood = &ep
}

func (c *Client) do(ctx context.Context, method, path string, q url.Values) ([]byte, error) {
	conf, err := c.file.Load()
	if err != nil {
		return nil, err
	}
	ep := EndpointOf(conf)
	body, err := c.DoAt(ctx, ep, method, path, q)
	if errors.Is(err, ErrDown) || errors.Is(err, ErrUnauthorized) {
		if last := c.good(); last != nil && *last != ep && ctx.Err() == nil {
			if b2, err2 := c.DoAt(ctx, *last, method, path, q); err2 == nil || errors.Is(err2, ErrNotFound) {
				return b2, err2
			}
		}
	}
	if err == nil {
		c.setGood(ep)
	}
	return body, err
}

// Reload asks the running server to read icecast.xml again. old holds the
// credentials the server still has. It then waits until the new ones work.
// listening is false when the server did not move to a changed address or port.
func (c *Client) Reload(ctx context.Context, old, new Endpoint) (listening bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if _, err := c.DoAt(ctx, old, http.MethodPost, "reloadconfig", nil); err != nil {
		last := c.good()
		if last == nil || *last == old {
			return false, err
		}
		old = *last
		if _, err = c.DoAt(ctx, old, http.MethodPost, "reloadconfig", nil); err != nil {
			return false, err
		}
	}
	defer func() {
		c.mu.Lock()
		c.stats = nil
		c.mu.Unlock()
	}()
	// Icecast handles the queued reload about once per second. When address and
	// credentials stay the same there is nothing to see, so give it one round.
	if new == old {
		select {
		case <-ctx.Done():
		case <-time.After(1200 * time.Millisecond):
		}
	}
	atOld := new
	atOld.Listen = old.Listen
	for start := time.Now(); ; {
		_, err := c.DoAt(ctx, new, http.MethodGet, "stats", nil)
		if err == nil {
			c.setGood(new)
			return true, nil
		}
		if old.Listen != new.Listen && time.Since(start) > 4*time.Second {
			if _, err := c.DoAt(ctx, atOld, http.MethodGet, "stats", nil); err == nil {
				c.setGood(atOld)
				return false, nil
			}
		}
		select {
		case <-ctx.Done():
			return false, err
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// Stats returns the server statistics, at most maxAge old.
func (c *Client) Stats(ctx context.Context, maxAge time.Duration) (*Stats, error) {
	c.mu.Lock()
	if c.stats != nil && time.Since(c.statsAt) < maxAge {
		s := c.stats
		c.mu.Unlock()
		return s, nil
	}
	c.mu.Unlock()
	body, err := c.do(ctx, http.MethodGet, "stats", nil)
	if err != nil {
		return nil, err
	}
	s, err := ParseStats(body)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.stats, c.statsAt = s, time.Now()
	c.mu.Unlock()
	return s, nil
}

func (c *Client) KillSource(ctx context.Context, mount string) error {
	_, err := c.do(ctx, http.MethodPost, "killsource", url.Values{"mount": {mount}})
	return err
}

func (c *Client) KillClient(ctx context.Context, mount string, id int64) error {
	_, err := c.do(ctx, http.MethodPost, "killclient", url.Values{"mount": {mount}, "id": {strconv.FormatInt(id, 10)}})
	return err
}

// OpenStream starts listening to a mount, without admin credentials. Cancelling
// ctx or closing the body ends the connection.
func (c *Client) OpenStream(ctx context.Context, mount string) (*http.Response, error) {
	conf, err := c.file.Load()
	if err != nil {
		return nil, err
	}
	addrs := []iceconf.Listen{conf.Listen()}
	if last := c.good(); last != nil && last.Listen != addrs[0] {
		addrs = append(addrs, last.Listen)
	}
	for _, l := range addrs {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.BaseURL()+(&url.URL{Path: mount}).EscapedPath(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "icecast-panel")
		res, err := c.stream.Do(req)
		if err != nil {
			continue
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			return nil, ErrNotFound
		}
		return res, nil
	}
	return nil, ErrDown
}

// Listener is one connected client.
type Listener struct {
	ID        int64  `json:"id" xml:"id"`
	IP        string `json:"ip" xml:"ip"`
	Agent     string `json:"agent" xml:"useragent"`
	Country   string `json:"country" xml:"-"`
	Connected int64  `json:"connectedSeconds" xml:"connected"`
	TLS       bool   `json:"tls" xml:"tls"`
	Geo       struct {
		Country struct {
			Code string `xml:"iso-alpha-2,attr"`
		} `xml:"country"`
	} `json:"-" xml:"geoip"`
}

func (c *Client) Listeners(ctx context.Context, mount string) ([]Listener, error) {
	body, err := c.do(ctx, http.MethodGet, "listclients", url.Values{"mount": {mount}})
	if err != nil {
		return nil, err
	}
	var doc struct {
		Sources []struct {
			Listeners []Listener `xml:"listener"`
		} `xml:"source"`
	}
	if err := xml.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	out := []Listener{}
	for _, s := range doc.Sources {
		for _, l := range s.Listeners {
			l.Country = l.Geo.Country.Code
			out = append(out, l)
		}
	}
	return out, nil
}

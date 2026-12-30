package server

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/icecast"
)

const (
	relayTestTimeout = 8 * time.Second
	relayTestBytes   = 32 << 10
)

var errBlocked = errors.New("blocked")

// Cloud metadata services outside the link-local ranges.
var metadataAddrs = []netip.Addr{
	netip.MustParseAddr("fd00:ec2::254"), netip.MustParseAddr("100.100.100.200"), netip.MustParseAddr("168.63.129.16"),
}

// allowDial runs after name resolution, on the address really connected to.
// Private LAN addresses stay allowed: people relay from their own network.
func allowDial(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return errBlocked
	}
	ip := ap.Addr().Unmap().WithZone("")
	if ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() || ip == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return errBlocked
	}
	for _, m := range metadataAddrs {
		if ip == m {
			return errBlocked
		}
	}
	return nil
}

// icyConn lets Go's HTTP client read the "ICY 200 OK" of old Shoutcast servers.
type icyConn struct {
	net.Conn
	head io.Reader
}

func (c *icyConn) Read(p []byte) (int, error) {
	if c.head == nil {
		buf := make([]byte, 4)
		n, err := io.ReadFull(c.Conn, buf)
		if n == 0 {
			return 0, err
		}
		start := string(buf[:n])
		if start == "ICY " {
			start = "HTTP/1.0 "
		}
		c.head = io.MultiReader(strings.NewReader(start), c.Conn)
	}
	return c.head.Read(p)
}

func relayClient() *http.Client {
	d := &net.Dialer{Timeout: relayTestTimeout, Control: allowDial}
	return &http.Client{
		Timeout: relayTestTimeout,
		Transport: &http.Transport{
			Proxy:             nil,
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				c, err := d.DialContext(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				return &icyConn{Conn: c}, nil
			},
			MaxResponseHeaderBytes: relayTestBytes,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 3 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errBlocked
			}
			// Go copies the headers of the first request at every step.
			if via[0].URL.Scheme == "https" && req.URL.Scheme == "http" {
				req.Header.Del("Authorization")
			}
			return nil
		},
	}
}

type relayTestResult struct {
	OK          bool   `json:"ok"`
	ContentType string `json:"contentType"`
	Format      string `json:"format"`
	Bitrate     *int   `json:"bitrate"`
	Name        string `json:"name"`
}

func connectFailed(detail string) error {
	return apiError{status: 502, Code: "connect_failed", Detail: detail}
}

// probeRelay checks that an address gives an audio stream. It only reports
// headers, never content.
func probeRelay(ctx context.Context, u *url.URL, user, password string) (*relayTestResult, error) {
	ctx, cancel := context.WithTimeout(ctx, relayTestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, invalid("url")
	}
	req.Header.Set("User-Agent", "Icecast (panel test)")
	req.Header.Set("Accept-Encoding", "identity")
	if user != "" || password != "" {
		if user == "" {
			user = "relay"
		}
		req.SetBasicAuth(user, password)
	}
	res, err := relayClient().Do(req)
	if err != nil {
		return nil, connectFailed(dialDetail(err))
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, connectFailed("http_" + res.Status[:min(3, len(res.Status))])
	}
	// A slow or broken stream still counts when it gave some data.
	body, _ := io.ReadAll(io.LimitReader(res.Body, relayTestBytes))
	if len(body) == 0 {
		return nil, connectFailed("no_data")
	}
	ct := res.Header.Get("Content-Type")
	if !playable(ct) {
		return nil, connectFailed("not_audio")
	}
	if len(ct) > 100 {
		ct = ct[:100]
	}
	out := &relayTestResult{OK: true, ContentType: ct, Format: icecast.FormatLabel(ct, oggCodec(body))}
	out.Name = res.Header.Get("Icy-Name")
	if !cleanText(&out.Name, 200) {
		out.Name = ""
	}
	for _, h := range []string{"Icy-Br", "Ice-Bitrate"} {
		if n := icecast.ParseBitrate(res.Header.Get(h)); n > 0 {
			out.Bitrate = &n
			break
		}
	}
	return out, nil
}

func oggCodec(body []byte) string {
	head := string(body[:min(len(body), 512)])
	switch {
	case !strings.HasPrefix(head, "OggS"):
		return ""
	case strings.Contains(head, "OpusHead"):
		return "Opus"
	case strings.Contains(head, "\x01vorbis"):
		return "Vorbis"
	case strings.Contains(head, "FLAC"):
		return "FLAC"
	}
	return ""
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func dialDetail(err error) string {
	var dns *net.DNSError
	switch {
	case errors.Is(err, errBlocked):
		return "blocked"
	case errors.As(err, &dns):
		return "dns"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	case errors.Is(err, context.DeadlineExceeded), isTimeout(err):
		return "timeout"
	case strings.Contains(err.Error(), "tls: ") || strings.Contains(err.Error(), "x509: "):
		return "tls"
	}
	return "no_http"
}

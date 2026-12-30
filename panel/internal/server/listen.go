package server

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/iceconf"
)

const (
	certDays    = 825
	renewBefore = 30 * 24 * time.Hour
)

// certSource gives the current certificate. It re-reads changed files, so a
// renewal by certbot needs no restart, and renews the self-signed one.
type certSource struct {
	certFile, keyFile string
	auto              bool
	hostname          string

	mu      sync.Mutex
	cert    *tls.Certificate
	stamp   time.Time
	checked time.Time
}

func newCertSource(mode, stateDir, hostname string) (*certSource, error) {
	c := &certSource{hostname: hostname}
	if mode == "auto" {
		c.auto = true
		c.certFile, c.keyFile = filepath.Join(stateDir, "tls.pem"), filepath.Join(stateDir, "tls.pem")
	} else {
		var ok bool
		if c.certFile, c.keyFile, ok = strings.Cut(mode, ","); !ok {
			return nil, errors.New(`--tls must be "auto", "off" or "cert.pem,key.pem"`)
		}
	}
	return c, c.refresh(time.Now())
}

func (c *certSource) refresh(now time.Time) error {
	st, err := os.Stat(c.certFile)
	if err == nil && c.cert != nil && st.ModTime().Equal(c.stamp) && !c.expiring(now) {
		return nil
	}
	if err == nil {
		cert, loadErr := tls.LoadX509KeyPair(c.certFile, c.keyFile)
		if loadErr == nil {
			c.cert, c.stamp = &cert, st.ModTime()
		}
		err = loadErr
	}
	if !c.auto || (err == nil && !c.expiring(now)) {
		return err
	}
	data, err := selfSigned(c.hostname, now)
	if err != nil {
		return err
	}
	if err := iceconf.WriteAtomic(c.certFile, data, 0o600, false); err != nil {
		return err
	}
	cert, err := tls.X509KeyPair(data, data)
	if err != nil {
		return err
	}
	c.cert = &cert
	if st, err := os.Stat(c.certFile); err == nil {
		c.stamp = st.ModTime()
	}
	slog.Info("created a self-signed certificate", "file", c.certFile)
	return nil
}

func (c *certSource) expiring(now time.Time) bool {
	return c.auto && c.cert != nil && c.cert.Leaf != nil && c.cert.Leaf.NotAfter.Sub(now) < renewBefore
}

func (c *certSource) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now := time.Now(); now.Sub(c.checked) > time.Minute {
		c.checked = now
		if err := c.refresh(now); err != nil {
			slog.Error("cannot refresh the certificate, keeping the old one", "err", err)
		}
	}
	return c.cert, nil
}

// selfSigned returns certificate and key in one PEM file.
func selfSigned(hostname string, now time.Time) ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, err
	}
	tpl := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "Icecast panel"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(0, 0, certDays).Add(-time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	names := []string{"localhost", hostname}
	if h, err := os.Hostname(); err == nil {
		names = append(names, h)
	}
	seen := map[string]bool{}
	for _, n := range names {
		n = strings.ToLower(n)
		if seen[n] {
			continue
		}
		seen[n] = true
		if ip := net.ParseIP(n); ip != nil {
			tpl.IPAddresses = append(tpl.IPAddresses, ip)
		} else if hostPattern.MatchString(n) {
			tpl.DNSNames = append(tpl.DNSNames, n)
		}
	}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLinkLocalUnicast() && len(tpl.IPAddresses) < 50 {
				tpl.IPAddresses = append(tpl.IPAddresses, ipn.IP)
			}
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	out := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return append(out, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})...), nil
}

// splitter sorts connections on one port by their first byte: TLS or plain HTTP.
type splitter struct {
	net.Listener
	tls, plain chan net.Conn
	done       chan struct{}
	once       sync.Once
	err        error
}

func newSplitter(l net.Listener) *splitter {
	s := &splitter{Listener: l, tls: make(chan net.Conn), plain: make(chan net.Conn), done: make(chan struct{})}
	go s.run()
	return s
}

func (s *splitter) run() {
	defer s.Close()
	for {
		c, err := s.Listener.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() || strings.Contains(err.Error(), "too many open files") {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			return
		}
		go s.sort(c)
	}
}

func (s *splitter) sort(c net.Conn) {
	br := bufio.NewReaderSize(c, 16)
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	first, err := br.Peek(1)
	if err != nil {
		c.Close()
		return
	}
	c.SetReadDeadline(time.Time{})
	target := s.plain
	if first[0] == 0x16 { // TLS handshake record
		target = s.tls
	}
	select {
	case target <- &peekedConn{Conn: c, r: br}:
	case <-s.done:
		c.Close()
	}
}

func (s *splitter) Close() error {
	s.once.Do(func() { close(s.done); s.err = s.Listener.Close() })
	return s.err
}

type peekedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// half is one side of the splitter as a net.Listener.
type half struct {
	*splitter
	ch chan net.Conn
}

func (h half) Accept() (net.Conn, error) {
	select {
	case c := <-h.ch:
		return c, nil
	case <-h.done:
		return nil, net.ErrClosed
	}
}

func redirectToHTTPS(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if !validHost(strings.Trim(host, "[]")) {
		http.Error(w, "use https", http.StatusBadRequest)
		return
	}
	w.Header().Set("Connection", "close")
	http.Redirect(w, r, "https://"+r.Host+r.URL.RequestURI(), http.StatusPermanentRedirect)
}

func httpServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    32 << 10,
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug),
	}
}

// Serve runs until ctx ends. tlsMode is "auto", "off" or "cert,key".
func Serve(ctx context.Context, l net.Listener, h http.Handler, tlsMode, stateDir, hostname string) error {
	main := httpServer(h)
	stop := context.AfterFunc(ctx, func() {
		end, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		main.Shutdown(end)
	})
	defer stop()
	var err error
	if tlsMode == "off" {
		err = main.Serve(l)
	} else {
		certs, certErr := newCertSource(tlsMode, stateDir, hostname)
		if certErr != nil {
			return certErr
		}
		sp := newSplitter(l)
		defer sp.Close()
		redirect := httpServer(http.HandlerFunc(redirectToHTTPS))
		go redirect.Serve(half{sp, sp.plain})
		main.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: certs.get}
		err = main.ServeTLS(half{sp, sp.tls}, "", "")
	}
	if ctx.Err() != nil {
		return nil
	}
	return err
}

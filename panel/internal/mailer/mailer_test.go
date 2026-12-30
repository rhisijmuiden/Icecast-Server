package mailer

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"math/big"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-msgauth/dkim"

	"github.com/rhisijmuiden/icecast-server/panel/internal/state"
	"github.com/rhisijmuiden/icecast-server/panel/internal/store"
)

// fakeSMTP accepts mail for user "u" with password "p".
type fakeSMTP struct {
	port int
	mail chan string
}

func startSMTP(t *testing.T, starttls bool) *fakeSMTP {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	conf := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	f := &fakeSMTP{port: l.Addr().(*net.TCPAddr).Port, mail: make(chan string, 10)}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go f.serve(c, conf, starttls)
		}
	}()
	return f
}

func (f *fakeSMTP) serve(c net.Conn, conf *tls.Config, starttls bool) {
	defer func() { c.Close() }()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(c)
	say := func(s string) { fmt.Fprint(c, s+"\r\n") }
	say("220 fake ESMTP")
	authed, encrypted := false, false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		verb := strings.ToUpper(strings.Fields(line + " x")[0])
		switch {
		case verb == "EHLO":
			if starttls && !encrypted {
				say("250-fake\r\n250 STARTTLS")
			} else {
				say("250-fake\r\n250 AUTH PLAIN LOGIN")
			}
		case verb == "STARTTLS":
			say("220 go")
			tc := tls.Server(c, conf)
			c, r, encrypted = tc, bufio.NewReader(tc), true
		case verb == "AUTH":
			if strings.Fields(line)[2] == base64.StdEncoding.EncodeToString([]byte("\x00u\x00p")) {
				authed = true
				say("235 ok")
			} else {
				say("535 wrong password")
			}
		case verb == "MAIL" && !authed:
			say("530 log in first")
		case verb == "DATA":
			say("354 go")
			var sb strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil || l == ".\r\n" {
					break
				}
				sb.WriteString(strings.TrimPrefix(l, "."))
			}
			f.mail <- sb.String()
			say("250 queued")
		case verb == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func newMailer(t *testing.T, port int, security string) *Mailer {
	t.Helper()
	dir := t.TempDir()
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	err = st.Update(func(s *state.Settings) error {
		m := &s.Mail
		m.Enabled, m.Host, m.Port, m.Security, m.Username = true, "127.0.0.1", port, security, "u"
		m.Password, m.FromAddress, m.Recipients = st.Seal("p"), "radio@example.org", []string{"beheer@example.org"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return &Mailer{State: st, Queue: db, Host: func() string { return "radio.example.org" }}
}

func receive(t *testing.T, f *fakeSMTP) string {
	t.Helper()
	select {
	case m := <-f.mail:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no mail received")
		return ""
	}
}

func TestSendWithDKIM(t *testing.T) {
	for _, security := range []string{"starttls", "none"} {
		f := startSMTP(t, security == "starttls")
		m := newMailer(t, f.port, security)
		key, record, err := NewDKIMKey()
		if err != nil {
			t.Fatal(err)
		}
		m.State.Update(func(s *state.Settings) error {
			s.Mail.DKIM = state.DKIM{Enabled: true, Domain: "example.org", Selector: "ice", Key: m.State.Seal(key)}
			return nil
		})
		if err := m.SendTest(context.Background(), "me@example.org"); err != nil {
			t.Fatal(security, err)
		}
		msg := receive(t, f)
		if !strings.Contains(msg, "To: <me@example.org>") || !strings.Contains(msg, "text/html") {
			t.Error(msg)
		}
		res, err := dkim.VerifyWithOptions(strings.NewReader(msg), &dkim.VerifyOptions{LookupTXT: func(name string) ([]string, error) {
			if name != "ice._domainkey.example.org" {
				t.Errorf("lookup of %s", name)
			}
			return []string{record}, nil
		}})
		if err != nil || len(res) != 1 || res[0].Err != nil {
			t.Errorf("DKIM: %v %+v", err, res)
		}
	}
}

func TestWrongPasswordAndInsecure(t *testing.T) {
	f := startSMTP(t, true)
	m := newMailer(t, f.port, "starttls")
	m.State.Update(func(s *state.Settings) error { s.Mail.Password = m.State.Seal("no"); return nil })
	if err := m.SendTest(context.Background(), "me@example.org"); err == nil || !strings.Contains(err.Error(), "535") {
		t.Error(err)
	}
	m.State.Update(func(s *state.Settings) error { s.Mail.Security, s.Mail.Host = "none", "mail.example.org"; return nil })
	if err := m.SendTest(context.Background(), "me@example.org"); err != ErrInsecure {
		t.Error(err)
	}
}

func TestQueueRetries(t *testing.T) {
	f := startSMTP(t, true)
	m := newMailer(t, 1, "starttls") // nothing listens on port 1
	m.State.Update(func(s *state.Settings) error { s.Language = "nl"; return nil })
	m.Notify(Event{Kind: SourceDown, Detail: "/live", At: time.Now()})
	m.ProcessQueue(context.Background())
	if due, _ := m.Queue.DueMail(time.Now()); len(due) != 0 {
		t.Fatal("must wait before the retry")
	}
	due, _ := m.Queue.DueMail(time.Now().Add(2 * time.Minute))
	if len(due) != 1 || due[0].Attempts != 1 {
		t.Fatalf("queue: %+v", due)
	}
	m.State.Update(func(s *state.Settings) error { s.Mail.Port = f.port; return nil })
	m.Queue.RetryMail(due[0].ID, time.Now().Add(-time.Second))
	m.ProcessQueue(context.Background())
	if msg := receive(t, f); !strings.Contains(msg, "/live is uit de lucht") {
		t.Error(msg)
	}
	m.State.Update(func(s *state.Settings) error { s.Mail.Events.SourceDown = false; return nil })
	m.Notify(Event{Kind: SourceDown, Detail: "/live", At: time.Now()})
	if due, _ := m.Queue.DueMail(time.Now().Add(time.Hour)); len(due) != 0 {
		t.Error("event is switched off")
	}
}

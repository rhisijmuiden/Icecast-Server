// Package mailer sends alert mails over SMTP, with a persistent retry queue.
package mailer

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"html"
	"log/slog"
	"net"
	"strings"
	"time"

	mail "github.com/wneessen/go-mail"

	"github.com/rhisijmuiden/icecast-server/panel/internal/state"
	"github.com/rhisijmuiden/icecast-server/panel/internal/store"
)

const sendTimeout = 20 * time.Second

var ErrInsecure = errors.New("credentials without encryption are only allowed to a local server")

type Mailer struct {
	State *state.Store
	Queue *store.Store
	Host  func() string // name of the Icecast server, for the texts
}

func IsLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// NewDKIMKey returns a PEM private key and the value for the DNS TXT record.
func NewDKIMKey() (keyPEM, record string, err error) {
	// RSA 2048: Ed25519 signatures are still ignored by large mail providers.
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", "", err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", "", err
	}
	record, err = recordFor(key)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), record, err
}

func recordFor(key *rsa.PrivateKey) (string, error) {
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	return "v=DKIM1; k=rsa; p=" + base64.StdEncoding.EncodeToString(pub), err
}

// RecordFromPEM validates an imported key and returns its DNS value.
func RecordFromPEM(keyPEM string) (string, error) {
	signer, err := mail.PrivKeyFromPEM([]byte(keyPEM))
	if err != nil {
		return "", err
	}
	key, ok := signer.(*rsa.PrivateKey)
	if !ok {
		return "", errors.New("not an RSA key")
	}
	return recordFor(key)
}

func (m *Mailer) client(cfg state.Mail) (*mail.Client, error) {
	local := IsLoopback(cfg.Host)
	opts := []mail.Option{
		mail.WithPort(cfg.Port), mail.WithTimeout(sendTimeout),
		// A local mail server normally has no certificate for "localhost".
		mail.WithTLSConfig(&tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: local}),
	}
	encrypted := true
	switch cfg.Security {
	case "tls":
		opts = append(opts, mail.WithSSL(), mail.WithTLSPolicy(mail.NoTLS))
	case "starttls":
		opts = append(opts, mail.WithTLSPolicy(mail.TLSMandatory))
	default:
		encrypted = false
		opts = append(opts, mail.WithTLSPolicy(mail.NoTLS))
	}
	if cfg.Auth != "none" && cfg.Username != "" {
		if !encrypted && !local {
			return nil, ErrInsecure
		}
		pw, err := m.State.Unseal(cfg.Password)
		if err != nil {
			return nil, err
		}
		plain, login := mail.SMTPAuthPlain, mail.SMTPAuthLogin
		if !encrypted {
			plain, login = mail.SMTPAuthPlainNoEnc, mail.SMTPAuthLoginNoEnc
		}
		opts = append(opts, mail.WithUsername(cfg.Username), mail.WithPassword(pw))
		switch cfg.Auth {
		case "plain":
			opts = append(opts, mail.WithSMTPAuth(plain))
		case "login":
			opts = append(opts, mail.WithSMTPAuth(login))
		case "cram-md5":
			opts = append(opts, mail.WithSMTPAuth(mail.SMTPAuthCramMD5))
		case "scram-sha-256":
			opts = append(opts, mail.WithSMTPAuth(mail.SMTPAuthSCRAMSHA256))
		case "xoauth2": // the password is the access token
			opts = append(opts, mail.WithSMTPAuth(mail.SMTPAuthXOAUTH2))
		default:
			opts = append(opts, mail.WithOpportunisticSMTPAuth(mail.SMTPAuthSCRAMSHA256, mail.SMTPAuthSCRAMSHA1, plain, login, mail.SMTPAuthCramMD5))
		}
	}
	if cfg.DKIM.Enabled {
		keyPEM, err := m.State.Unseal(cfg.DKIM.Key)
		if err != nil {
			return nil, err
		}
		key, err := mail.PrivKeyFromPEM([]byte(keyPEM))
		if err != nil {
			return nil, err
		}
		opts = append(opts, mail.WithAlwaysDKIMSign(mail.NewDKIMSigner(cfg.DKIM.Domain, cfg.DKIM.Selector, key)))
	}
	return mail.NewClient(cfg.Host, opts...)
}

// Send delivers one message now, with the saved settings.
func (m *Mailer) Send(ctx context.Context, to []string, subject, body string) error {
	cfg := m.State.Get().Mail
	if cfg.Host == "" || cfg.FromAddress == "" {
		return errors.New("mail is not configured")
	}
	msg := mail.NewMsg()
	if err := msg.FromFormat(cfg.FromName, cfg.FromAddress); err != nil {
		return err
	}
	if err := msg.To(to...); err != nil {
		return err
	}
	if cfg.ReplyTo != "" {
		if err := msg.ReplyTo(cfg.ReplyTo); err != nil {
			return err
		}
	}
	msg.Subject(subject)
	msg.SetDate()
	msg.SetMessageID()
	msg.SetGenHeader("Auto-Submitted", "auto-generated")
	msg.SetBodyString(mail.TypeTextPlain, body)
	msg.AddAlternativeString(mail.TypeTextHTML, htmlBody(subject, body))
	client, err := m.client(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	return client.DialAndSendWithContext(ctx, msg)
}

func htmlBody(subject, body string) string {
	var sb strings.Builder
	sb.WriteString(`<!doctype html><html><body style="font-family:sans-serif;font-size:15px;line-height:1.5"><h2 style="font-size:18px">`)
	sb.WriteString(html.EscapeString(subject) + "</h2>")
	for _, p := range strings.Split(body, "\n\n") {
		sb.WriteString("<p>" + strings.ReplaceAll(html.EscapeString(p), "\n", "<br>") + "</p>")
	}
	return sb.String() + "</body></html>"
}

// Compose writes the alert; wanted is false when mail or this event is switched off.
func (m *Mailer) Compose(ev Event) (msg store.Mail, wanted bool) {
	s := m.State.Get()
	if !s.Mail.Enabled || len(s.Mail.Recipients) == 0 || !ev.enabled(s.Mail.Events) {
		return msg, false
	}
	msg.Subject, msg.Body = ev.text(s.Language, m.Host())
	return msg, true
}

// Notify queues an alert when mail and this event are switched on.
func (m *Mailer) Notify(ev Event) {
	msg, wanted := m.Compose(ev)
	if !wanted {
		return
	}
	if err := m.Queue.QueueMail(time.Now(), msg.Subject, msg.Body); err != nil {
		slog.Error("cannot queue mail", "event", ev.Kind, "err", err)
	}
}

// SendTest sends a test mail to one address, also when alerts are off.
func (m *Mailer) SendTest(ctx context.Context, to string) error {
	subject, body := Event{Kind: Test, At: time.Now()}.text(m.State.Get().Language, m.Host())
	return m.Send(ctx, []string{to}, subject, body)
}

var retryDelays = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour}

// ProcessQueue sends everything that is due.
func (m *Mailer) ProcessQueue(ctx context.Context) {
	cfg := m.State.Get().Mail
	due, err := m.Queue.DueMail(time.Now())
	if err != nil {
		slog.Error("cannot read mail queue", "err", err)
		return
	}
	for _, msg := range due {
		if ctx.Err() != nil {
			return
		}
		var err error
		if cfg.Enabled && len(cfg.Recipients) > 0 { // else: switched off in the meantime
			err = m.Send(ctx, cfg.Recipients, msg.Subject, msg.Body)
		}
		if err != nil && msg.Attempts < len(retryDelays) {
			slog.Warn("mail not sent, will retry", "attempt", msg.Attempts+1, "err", err)
			err = m.Queue.RetryMail(msg.ID, time.Now().Add(retryDelays[msg.Attempts]))
		} else {
			if err != nil {
				slog.Error("mail dropped after too many attempts", "err", err)
			}
			err = m.Queue.DropMail(msg.ID)
		}
		if err != nil {
			slog.Error("cannot update mail queue", "err", err)
		}
	}
}

// Run processes the queue until ctx ends.
func (m *Mailer) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		m.ProcessQueue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

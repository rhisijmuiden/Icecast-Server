// Package state keeps the panel's own settings and encrypts its secrets.
package state

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/rhisijmuiden/icecast-server/panel/internal/iceconf"
)

// Secret is AES-256-GCM encrypted text, base64 encoded.
type Secret string

type DKIM struct {
	Enabled  bool   `json:"enabled"`
	Domain   string `json:"domain"`
	Selector string `json:"selector"`
	Key      Secret `json:"key,omitempty"` // PKCS#8 PEM
	Record   string `json:"record,omitempty"`
}

type Events struct {
	SourceDown      bool `json:"sourceDown"`
	SourceUp        bool `json:"sourceUp"`
	PasswordChanged bool `json:"passwordChanged"`
	UpdateAvailable bool `json:"updateAvailable"`
	ServerDown      bool `json:"serverDown"`
}

type Mail struct {
	Enabled          bool     `json:"enabled"`
	Host             string   `json:"host"`
	Port             int      `json:"port"`
	Security         string   `json:"security"`
	Auth             string   `json:"auth"`
	Username         string   `json:"username"`
	Password         Secret   `json:"password,omitempty"`
	FromName         string   `json:"fromName"`
	FromAddress      string   `json:"fromAddress"`
	ReplyTo          string   `json:"replyTo"`
	Recipients       []string `json:"recipients"`
	DKIM             DKIM     `json:"dkim"`
	Events           Events   `json:"events"`
	DownDelaySeconds int      `json:"downDelaySeconds"`
}

type Settings struct {
	Channel           string           `json:"channel"`
	Language          string           `json:"language"`
	Mail              Mail             `json:"mail"`
	PasswordChangedAt map[string]int64 `json:"passwordChangedAt"`
	// RestartPending is the start time of the Icecast process that still has to
	// restart for a saved change; 0 when there is none.
	RestartPending  int64  `json:"restartPending,omitempty"`
	NotifiedVersion string `json:"notifiedVersion,omitempty"`
}

func defaults() Settings {
	return Settings{
		Channel: "production", Language: "en",
		Mail: Mail{
			Port: 587, Security: "starttls", Auth: "auto", FromName: "Icecast", Recipients: []string{},
			DKIM:             DKIM{Selector: "icecast"},
			Events:           Events{SourceDown: true, SourceUp: true, PasswordChanged: true, UpdateAvailable: true, ServerDown: true},
			DownDelaySeconds: 60,
		},
		PasswordChangedAt: map[string]int64{},
	}
}

type Store struct {
	path string
	aead cipher.AEAD
	mu   sync.Mutex
	cur  Settings
}

// Open loads settings.json and secret.key from dir, creating what is missing.
func Open(dir string) (*Store, error) {
	key, err := loadKey(filepath.Join(dir, "secret.key"))
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	s := &Store{path: filepath.Join(dir, "settings.json"), aead: aead, cur: defaults()}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &s.cur); err != nil {
		return nil, fmt.Errorf("%s: %w", s.path, err)
	}
	if s.cur.PasswordChangedAt == nil {
		s.cur.PasswordChangedAt = map[string]int64{}
	}
	return s, nil
}

func loadKey(path string) ([]byte, error) {
	key, err := os.ReadFile(path)
	if err == nil {
		if len(key) != 32 {
			return nil, fmt.Errorf("%s: wrong size", path)
		}
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key = make([]byte, 32)
	rand.Read(key)
	return key, iceconf.WriteAtomic(path, key, 0o600, false)
}

// clone makes a deep copy, so callers cannot change shared slices and maps.
func clone(s Settings) Settings {
	data, _ := json.Marshal(s)
	var out Settings
	json.Unmarshal(data, &out)
	return out
}

func (s *Store) Get() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return clone(s.cur)
}

// Update changes the settings and saves them; fn may refuse with an error.
func (s *Store) Update(fn func(*Settings) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := clone(s.cur)
	if err := fn(&next); err != nil {
		return err
	}
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := iceconf.WriteAtomic(s.path, data, 0o600, false); err != nil {
		return err
	}
	s.cur = next
	return nil
}

func (s *Store) Seal(plain string) Secret {
	if plain == "" {
		return ""
	}
	nonce := make([]byte, s.aead.NonceSize())
	rand.Read(nonce)
	return Secret(base64.StdEncoding.EncodeToString(s.aead.Seal(nonce, nonce, []byte(plain), nil)))
}

func (s *Store) Unseal(sec Secret) (string, error) {
	if sec == "" {
		return "", nil
	}
	data, err := base64.StdEncoding.DecodeString(string(sec))
	n := s.aead.NonceSize()
	if err != nil || len(data) < n {
		return "", errors.New("damaged secret")
	}
	plain, err := s.aead.Open(nil, data[:n], data[n:], nil)
	if err != nil {
		return "", errors.New("secret does not match secret.key")
	}
	return string(plain), nil
}

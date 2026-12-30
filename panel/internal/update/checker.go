package update

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/iceconf"
)

// Info is the answer of GET /update.
type Info struct {
	CheckedAt *int64  `json:"checkedAt"`
	Current   string  `json:"current"`
	Latest    *string `json:"latest"`
	Available bool    `json:"available"`
	Notes     string  `json:"notes"`
	URL       string  `json:"url"`
	Supported bool    `json:"supported"`
	State     string  `json:"state"`
	ErrorCode string  `json:"errorCode"`
}

// Checker is the panel side: it checks for updates and asks for installation.
type Checker struct {
	Current   string
	StateDir  string
	HelperDir string
	GitHub    *GitHub
	Platform  Platform
	Channel   func() string
	// OnAvailable is called after a check that found an update.
	OnAvailable func(version string)

	checkMu sync.Mutex // one check at a time
	mu      sync.Mutex
	last    Info
	asked   int64 // when this process last asked for an installation
}

func (c *Checker) cachePath() string { return filepath.Join(c.StateDir, "update.json") }

// Load reads the cached result of the last check.
func (c *Checker) Load() {
	var i Info
	if data, err := os.ReadFile(c.cachePath()); err == nil && json.Unmarshal(data, &i) == nil {
		c.last = i
	}
	c.last.ErrorCode = ""
}

func (c *Checker) available(latest string) bool {
	if c.Current == "dev" {
		return false
	}
	ok, _ := Allowed(c.Current, latest, c.Channel())
	return ok
}

// Info returns the last check combined with the progress of the helper.
func (c *Checker) Info() Info {
	c.mu.Lock()
	i, asked := c.last, c.asked
	c.mu.Unlock()
	i.Current, i.State = c.Current, "idle"
	i.Available = i.Latest != nil && c.available(*i.Latest)
	st, ok := ReadStatus(c.HelperDir)
	if ok && st.Action == "update" && st.At >= asked && time.Since(time.Unix(st.At, 0)) < 24*time.Hour {
		i.State = st.State
		if st.State == "failed" {
			i.ErrorCode = st.ErrorCode
		}
		if st.State == "running" && time.Since(time.Unix(st.At, 0)) > 20*time.Minute {
			i.State, i.ErrorCode = "failed", "helper_died"
		}
	}
	if req, since, waiting := Pending(c.StateDir); waiting && req.Action == "update" {
		i.State, i.ErrorCode = "running", ""
		if time.Since(since) > time.Minute {
			i.State, i.ErrorCode = "failed", "helper_missing"
		}
	}
	return i
}

// Check asks GitHub now.
func (c *Checker) Check(ctx context.Context) Info {
	c.checkMu.Lock()
	defer c.checkMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	rel, err := c.GitHub.Latest(ctx, c.Channel(), c.Platform)
	c.mu.Lock()
	switch {
	case errors.Is(err, ErrNoRelease):
		c.last = Info{}
	case err != nil:
		slog.Warn("update check failed", "err", err)
		c.last.ErrorCode = "check_failed"
	default:
		c.last = Info{Latest: &rel.Version, Notes: rel.Notes, URL: rel.URL, Supported: rel.Asset != nil}
	}
	if c.last.ErrorCode == "" {
		now := time.Now().Unix()
		c.last.CheckedAt = &now
		data, _ := json.Marshal(c.last)
		if err := iceconf.WriteAtomic(c.cachePath(), data, 0o600, false); err != nil {
			slog.Error("cannot save update check", "err", err)
		}
	}
	c.mu.Unlock()
	i := c.Info()
	if i.Available && i.Supported && c.OnAvailable != nil {
		c.OnAvailable(*i.Latest)
	}
	return i
}

// Forget drops the cached result, for example after a channel change.
func (c *Checker) Forget() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last = Info{}
}

// Busy is true while the helper has a request to handle.
func (c *Checker) Busy() bool {
	if _, since, waiting := Pending(c.StateDir); waiting && time.Since(since) < time.Minute {
		return true
	}
	return c.Info().State == "running"
}

// Install asks the root helper to update.
func (c *Checker) Install() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked = time.Now().Unix()
	return WriteRequest(c.StateDir, Request{Action: "update", Channel: c.Channel()})
}

// Run checks once a day at a random moment, so servers do not all ask at once.
func (c *Checker) Run(ctx context.Context) {
	wait := time.Minute + rand.N(10*time.Minute)
	c.mu.Lock()
	if c.last.CheckedAt != nil {
		if left := time.Until(time.Unix(*c.last.CheckedAt, 0).Add(24 * time.Hour)); left > 0 {
			wait += min(left, 24*time.Hour)
		}
	}
	c.mu.Unlock()
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		c.Check(ctx)
		wait = 23*time.Hour + rand.N(2*time.Hour)
	}
}

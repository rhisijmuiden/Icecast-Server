// Package collector measures the Icecast server periodically.
package collector

import (
	"context"
	"crypto/sha256"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/icecast"
	"github.com/rhisijmuiden/icecast-server/panel/internal/iceconf"
	"github.com/rhisijmuiden/icecast-server/panel/internal/mailer"
	"github.com/rhisijmuiden/icecast-server/panel/internal/state"
	"github.com/rhisijmuiden/icecast-server/panel/internal/store"
)

const (
	audienceEvery = 5 * time.Minute
	// After a longer gap the byte counters say nothing about this minute.
	maxGap = 2 * time.Minute
)

type counter struct{ bytes, since int64 }

type Collector struct {
	Icecast  *icecast.Client
	File     *iceconf.File
	Store    *store.Store
	State    *state.Store
	Mailer   *mailer.Mailer
	Interval time.Duration

	counters   map[string]counter
	instance   string
	lastPoll   time.Time
	lastPeople time.Time
	lastClean  time.Time
	watch      watcher
	saved      map[string]int64 // as in the database; nil: not read yet
	unsent     []store.Mail     // for the next save
	adminHash  [32]byte

	mu   sync.Mutex
	kbps int
}

// Kbps is the outgoing bandwidth during the last interval.
func (c *Collector) Kbps() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.kbps
}

func (c *Collector) Run(ctx context.Context) {
	if err := c.Store.Rollup(time.Now()); err != nil {
		slog.Error("rollup failed", "err", err)
	}
	t := time.NewTicker(c.Interval)
	defer t.Stop()
	for {
		c.Poll(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Poll does one measurement.
func (c *Collector) Poll(ctx context.Context, now time.Time) {
	conf, err := c.File.Load()
	if err != nil {
		slog.Error("cannot read icecast.xml", "err", err)
		return
	}
	c.checkAdminPassword(conf, now)
	delay := time.Duration(c.State.Get().Mail.DownDelaySeconds) * time.Second
	st, err := c.Icecast.Stats(ctx, 0)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		slog.Warn("icecast not measured", "err", err)
		c.setKbps(0)
		c.observe(now, nil, nil, delay)
		return
	}
	samples, live := c.samples(st, now)
	if err := c.Store.Add(now, samples); err != nil {
		slog.Error("cannot store measurement", "err", err)
	}
	if err := c.Store.Rollup(now); err != nil {
		slog.Error("rollup failed", "err", err)
	}
	if now.Sub(c.lastClean) > 24*time.Hour {
		c.lastClean = now
		if err := c.Store.Cleanup(now); err != nil {
			slog.Error("cleanup failed", "err", err)
		}
	}
	if now.Sub(c.lastPeople) >= audienceEvery-time.Second {
		c.lastPeople = now
		c.audience(ctx, samples, now)
	}
	onDemand := map[string]bool{}
	for _, r := range conf.Relays() {
		if r.OnDemand {
			onDemand[r.Mount] = true
		}
	}
	c.observe(now, live, onDemand, delay)
}

// observe updates the alerts and stores every change at once with its mails.
func (c *Collector) observe(now time.Time, live, ignore map[string]bool, delay time.Duration) {
	if c.saved == nil {
		saved, err := c.Store.Watched()
		if err != nil {
			slog.Error("cannot read the state of the alerts", "err", err)
			return // next time better; observing now would forget it
		}
		c.saved = saved
		c.watch.restore(saved)
	}
	for _, e := range c.watch.observe(now, live, ignore, delay) {
		slog.Info("alert", "event", e.Kind, "detail", e.Detail)
		if m, wanted := c.Mailer.Compose(e); wanted {
			c.unsent = append(c.unsent, m)
		}
	}
	state := c.watch.snapshot()
	if maps.Equal(state, c.saved) && len(c.unsent) == 0 {
		return
	}
	if err := c.Store.SaveWatched(now, state, c.unsent); err != nil {
		slog.Error("cannot save the state of the alerts", "err", err)
		return
	}
	c.saved, c.unsent = state, nil
}

func (c *Collector) setKbps(n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.kbps = n
}

// samples turns Icecast's running totals into differences.
func (c *Collector) samples(st *icecast.Stats, now time.Time) ([]store.Sample, map[string]bool) {
	gap := now.Sub(c.lastPoll)
	known := !c.lastPoll.IsZero() && gap <= maxGap
	restarted := c.instance != st.Instance
	next := map[string]counter{}
	live := map[string]bool{}
	var out []store.Sample
	var total int64
	for _, s := range st.Sources {
		if !s.Live {
			continue
		}
		live[s.Mount] = true
		next[s.Mount] = counter{s.BytesSent, s.Since}
		delta := int64(0)
		if known {
			prev, seen := c.counters[s.Mount]
			delta = s.BytesSent // a new source or server counts from zero
			if seen && !restarted && prev.since == s.Since && s.BytesSent >= prev.bytes {
				delta -= prev.bytes
			}
		}
		total += delta
		out = append(out, store.Sample{Path: s.Mount, Name: s.Name, Listeners: s.Listeners, Bytes: delta})
	}
	if known && gap > 0 {
		c.setKbps(int(float64(total) * 8 / 1000 / gap.Seconds()))
	}
	c.counters, c.instance, c.lastPoll = next, st.Instance, now
	return out, live
}

// audience counts countries and players. Addresses are not kept (GDPR).
func (c *Collector) audience(ctx context.Context, samples []store.Sample, now time.Time) {
	countries, agents := map[string]int{}, map[string]int{}
	for _, s := range samples {
		if s.Listeners == 0 {
			continue
		}
		list, err := c.Icecast.Listeners(ctx, s.Path)
		if err != nil {
			slog.Warn("cannot list listeners", "mount", s.Path, "err", err)
			continue
		}
		for _, l := range list {
			if l.Country != "" {
				countries[l.Country]++
			}
			agents[icecast.AgentGroup(l.Agent)]++
		}
	}
	if err := c.Store.AddAudience(now, countries, agents); err != nil {
		slog.Error("cannot store audience", "err", err)
	}
}

// checkAdminPassword notices a password that was changed outside the panel
// (command line or text editor).
func (c *Collector) checkAdminPassword(conf *iceconf.Config, now time.Time) {
	hash := sha256.Sum256([]byte(conf.Password(iceconf.Admin)))
	first := c.adminHash == [32]byte{}
	changed := hash != c.adminHash
	c.adminHash = hash
	if first || !changed || now.Unix()-c.State.Get().PasswordChangedAt[iceconf.Admin] < 120 {
		return // the panel already recorded its own changes
	}
	if err := c.State.Update(func(s *state.Settings) error {
		s.PasswordChangedAt[iceconf.Admin] = now.Unix()
		return nil
	}); err != nil {
		slog.Error("cannot save settings", "err", err)
	}
	c.Mailer.Notify(mailer.Event{Kind: mailer.PasswordChanged, Detail: iceconf.Admin, At: now})
}

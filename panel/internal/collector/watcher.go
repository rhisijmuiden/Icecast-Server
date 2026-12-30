package collector

import (
	"sort"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/mailer"
)

const forgetAfter = 7 * 24 * time.Hour

type outage struct {
	since   time.Time // zero: up
	alerted bool
}

// step returns true when the up/down state must be reported.
func (o *outage) step(up bool, now time.Time, delay time.Duration) bool {
	if up {
		report := o.alerted
		*o = outage{}
		return report
	}
	if o.since.IsZero() {
		o.since = now
	}
	if o.alerted || now.Sub(o.since) < delay {
		return false
	}
	o.alerted = true
	return true
}

// watcher decides when an outage is worth a mail. It only knows mounts that
// were on air since the panel started.
// TODO(DevPiet): outages are forgotten when the panel itself restarts.
type watcher struct {
	server outage
	mounts map[string]*outage
}

// observe handles one measurement. live is nil when the server is unreachable;
// ignore holds mounts that come and go by design (on-demand relays).
func (w *watcher) observe(now time.Time, live, ignore map[string]bool, delay time.Duration) []mailer.Event {
	var out []mailer.Event
	add := func(up bool, whenUp, whenDown mailer.Kind, detail string) {
		kind := whenDown
		if up {
			kind = whenUp
		}
		out = append(out, mailer.Event{Kind: kind, Detail: detail, At: now})
	}
	up := live != nil
	if w.server.step(up, now, delay) {
		add(up, mailer.ServerUp, mailer.ServerDown, "")
	}
	if !up {
		return out // one mail about the server, not one per mount
	}
	if w.mounts == nil {
		w.mounts = map[string]*outage{}
	}
	for m := range live {
		if w.mounts[m] == nil {
			w.mounts[m] = &outage{}
		}
	}
	names := make([]string, 0, len(w.mounts))
	for m := range w.mounts {
		names = append(names, m)
	}
	sort.Strings(names)
	for _, m := range names {
		o := w.mounts[m]
		if ignore[m] || (!o.since.IsZero() && now.Sub(o.since) > forgetAfter) {
			delete(w.mounts, m)
			continue
		}
		if o.step(live[m], now, delay) {
			add(live[m], mailer.SourceUp, mailer.SourceDown, m)
		}
	}
	return out
}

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
// it has seen on air.
type watcher struct {
	server outage
	mounts map[string]*outage
}

// snapshot is what must survive a restart of the panel: the known mounts ("" is
// the server) with the start of an outage that was already reported, else 0. An
// outage that was not reported yet starts its delay again: nobody watched while
// the panel was away, and after a reboot the sources need time to come back.
func (w *watcher) snapshot() map[string]int64 {
	out := map[string]int64{"": w.server.reported()}
	for m, o := range w.mounts {
		out[m] = o.reported()
	}
	return out
}

func (o *outage) reported() int64 {
	if !o.alerted {
		return 0
	}
	return o.since.Unix()
}

func (w *watcher) restore(snapshot map[string]int64) {
	w.mounts = map[string]*outage{}
	for m, down := range snapshot {
		o := outage{}
		if down != 0 {
			o = outage{since: time.Unix(down, 0), alerted: true}
		}
		if m == "" {
			w.server = o
		} else {
			w.mounts[m] = &o
		}
	}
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
		if ignore[m] || (!live[m] && !o.since.IsZero() && now.Sub(o.since) > forgetAfter) {
			delete(w.mounts, m)
			continue
		}
		if o.step(live[m], now, delay) {
			add(live[m], mailer.SourceUp, mailer.SourceDown, m)
		}
	}
	return out
}

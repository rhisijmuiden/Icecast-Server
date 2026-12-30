package collector

import (
	"testing"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/icecast"
	"github.com/rhisijmuiden/icecast-server/panel/internal/mailer"
)

func TestWatcher(t *testing.T) {
	var w watcher
	now := time.Unix(1_800_000_000, 0)
	on, off := map[string]bool{"/a": true, "/od": true}, map[string]bool{}
	ignore := map[string]bool{"/od": true}
	step := func(live map[string]bool, want ...mailer.Kind) {
		t.Helper()
		now = now.Add(30 * time.Second)
		got := w.observe(now, live, ignore, time.Minute)
		if len(got) != len(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		for i := range want {
			if got[i].Kind != want[i] {
				t.Fatalf("got %v, want %v", got, want)
			}
		}
	}
	step(on)
	step(off)
	step(on) // short dropout: no mail
	step(off)
	step(off)
	step(off, mailer.SourceDown)
	step(off)
	step(on, mailer.SourceUp)
	step(nil)
	step(nil)
	step(nil, mailer.ServerDown) // and no mail about /a
	step(off, mailer.ServerUp)
	step(on)
}

func TestByteCounters(t *testing.T) {
	c := &Collector{}
	now := time.Unix(1_800_000_000, 0)
	poll := func(instance string, sent, since int64, after time.Duration, want int64) {
		t.Helper()
		now = now.Add(after)
		got, _ := c.samples(&icecast.Stats{Instance: instance, Sources: []icecast.Source{
			{Mount: "/a", BytesSent: sent, Since: since, Live: true}, {Mount: "/idle"}}}, now)
		if len(got) != 1 || got[0].Bytes != want {
			t.Errorf("sent %d: got %+v, want %d", sent, got, want)
		}
	}
	poll("x", 5000, 1, 0, 0) // unknown history
	poll("x", 5700, 1, 30*time.Second, 700)
	poll("x", 300, 2, 30*time.Second, 300)   // source reconnected
	poll("y", 9000, 2, 30*time.Second, 9000) // server restarted
	poll("y", 99000, 2, time.Hour, 0)        // panel was asleep
}

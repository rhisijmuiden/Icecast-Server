package collector

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/icecast"
	"github.com/rhisijmuiden/icecast-server/panel/internal/mailer"
	"github.com/rhisijmuiden/icecast-server/panel/internal/state"
	"github.com/rhisijmuiden/icecast-server/panel/internal/store"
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

func TestPlays(t *testing.T) {
	c := &Collector{}
	now := time.Unix(1_800_000_000, 0)
	begin := now.Unix()
	poll := func(title string, started int64, listeners int, after time.Duration) *store.Play {
		t.Helper()
		now = now.Add(after)
		got, _ := c.samples(&icecast.Stats{Instance: "x", Sources: []icecast.Source{
			{Mount: "/a", Name: "Station", Title: title, TitleSince: started, Listeners: listeners, Since: begin, Live: true}}}, now)
		return got[0].Play
	}
	if p := poll("One", begin, 5, 0); p == nil || p.Title != "One" || p.Before != nil {
		t.Errorf("%+v", p)
	}
	if p := poll("Two", begin+60, 50, time.Minute); p == nil || p.Before != nil {
		t.Errorf("listeners returning to a new source count for a title: %+v", p)
	}
	for range 5 {
		poll("Two", begin+60, 60, time.Minute)
	}
	if p := poll("Three", begin+370, 70, time.Minute); p == nil || p.Before == nil || *p.Before != 60 {
		t.Errorf("%+v", p)
	}
	for _, title := range []string{"", " ", "Station"} {
		if p := poll(title, begin+400, 70, time.Minute); p != nil {
			t.Errorf("%q: %+v", title, p)
		}
	}
	if p := poll("Old Icecast", 0, 70, time.Minute); p != nil {
		t.Errorf("%+v", p)
	}
	if p := poll(strings.Repeat("é", 5000), begin+500, 70, time.Minute); len([]rune(p.Title)) != maxTitle {
		t.Errorf("long title: %d", len(p.Title))
	}
	if p := poll("After a pause", begin+4000, 70, time.Hour); p == nil || p.Before != nil {
		t.Errorf("%+v", p)
	}
}

// Every step runs in a new panel process that only has the database.
func TestAlertsSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Update(func(s *state.Settings) error {
		s.Mail.Enabled, s.Mail.Recipients = true, []string{"a@b.nl"}
		return nil
	})
	db, err := store.Open(filepath.Join(dir, "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now, queued := time.Unix(1_800_000_000, 0), 0
	var c *Collector
	restart := func() {
		c = &Collector{Store: db, State: st, Mailer: &mailer.Mailer{State: st, Queue: db, Host: func() string { return "h" }}}
	}
	step := func(after time.Duration, live map[string]bool, want string) {
		t.Helper()
		now = now.Add(after)
		c.observe(now, live, nil, time.Minute)
		list, err := db.DueMail(now)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, m := range list[queued:] {
			got += m.Subject
		}
		queued = len(list)
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Fatalf("mails %q, want %q", got, want)
		}
	}
	on, off := map[string]bool{"/a": true}, map[string]bool{}
	restart()
	step(0, on, "")
	restart()
	step(time.Hour, off, "") // went off air while the panel was away
	step(time.Minute, off, "/a")
	restart()
	step(time.Minute, off, "") // no second mail
	restart()
	step(8*24*time.Hour, on, "/a") // and it is back
	restart()
	step(time.Minute, on, "")
	step(time.Minute, nil, "")
	step(time.Minute, nil, "Icecast")
	restart()
	step(time.Minute, nil, "")
	restart()
	step(time.Minute, on, "Icecast")

	// A failed save keeps the mail for the next round.
	db.DB.Exec(`ALTER TABLE watch RENAME TO gone`)
	step(time.Minute, off, "")
	step(time.Minute, off, "")
	db.DB.Exec(`ALTER TABLE gone RENAME TO watch`)
	step(time.Minute, off, "/a")
}

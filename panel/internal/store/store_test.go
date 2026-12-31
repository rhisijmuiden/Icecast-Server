package store

import (
	"maps"
	"path/filepath"
	"slices"
	"testing"
	"time"
	_ "time/tzdata"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "a?b #1.db")) // awkward characters on purpose
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestQuery(t *testing.T) {
	s := open(t)
	now := time.Unix(1_800_000_000, 0)
	paths := []string{"/a", "/b", "/c", "/d", "/e", "/f"}
	// One hour of measurements, then a gap of an hour, then half an hour.
	for _, start := range []time.Duration{-150 * time.Minute, -30 * time.Minute} {
		length := 60
		if start == -30*time.Minute {
			length = 30
		}
		for m := range length {
			at := now.Add(start + time.Duration(m)*time.Minute)
			var list []Sample
			for i, p := range paths {
				list = append(list, Sample{Path: p, Name: "N" + p, Listeners: 60 - 10*i, Bytes: 7500}) // 1 kbps
			}
			if err := s.Add(at, list); err != nil {
				t.Fatal(err)
			}
			if err := s.Rollup(at); err != nil {
				t.Fatal(err)
			}
		}
	}
	s.AddAudience(now.Add(-time.Minute), map[string]int{"NL": 3}, map[string]int{"VLC": 2, "Sonos": 5})
	for _, rng := range []string{"24h", "7d", "30d", "365d"} {
		st, err := s.Query(rng, now)
		if err != nil {
			t.Fatal(rng, err)
		}
		if len(st.Total) != len(st.Bandwidth) || int64(len(st.Total)) != (st.To-st.From)/st.Step {
			t.Errorf("%s: lengths differ", rng)
		}
		if len(st.Series) != 5 || st.Series[4].Path != "*other" || st.Series[0].Path != "/a" || len(st.Series[0].Values) != len(st.Total) {
			t.Errorf("%s: series %+v", rng, st.Series)
		}
		if st.Summary.Peak != 210 || st.Summary.Average != 210 || st.Summary.ListenerHours != 315 || st.Summary.TrafficBytes != 6*7500*90 {
			t.Errorf("%s: summary %+v", rng, st.Summary)
		}
		nulls := 0
		for i, v := range st.Total {
			if v == nil {
				nulls++
			} else if *v != 210 || *st.Bandwidth[i] != 6 || *st.Series[4].Values[i] != 30 {
				t.Errorf("%s: bucket %d", rng, i)
			}
		}
		if nulls == 0 {
			t.Errorf("%s: unmeasured time must be null", rng)
		}
		if len(st.Agents) != 2 || st.Agents[0].Name != "Sonos" || len(st.Countries) != 1 {
			t.Errorf("%s: audience", rng)
		}
	}
	sp, err := s.Sparks(now)
	if err != nil || len(sp["/a"]) != 24 || sp["/a"][0] != nil || sp["/a"][22] == nil || *sp["/a"][22] == 0 || *sp[""][22] != 0 {
		t.Errorf("sparks %v %v", sp["/a"], err)
	}
	if n, _ := s.PeakSince(now.Add(-time.Hour)); n != 210 {
		t.Errorf("peak %d", n)
	}
}

func TestOffAirIsZeroNotNull(t *testing.T) {
	s := open(t)
	now := time.Unix(1_800_000_000, 0)
	s.Add(now.Add(-10*time.Minute), []Sample{{Path: "/a", Listeners: 4}})
	s.Add(now.Add(-time.Minute), nil)
	st, err := s.Query("24h", now)
	if err != nil {
		t.Fatal(err)
	}
	v := st.Series[0].Values
	if last := v[len(v)-2]; last == nil || *last != 0 {
		t.Errorf("got %v", last)
	}
	if empty, err := open(t).Query("7d", now); err != nil || empty.Total[0] != nil || empty.Series == nil {
		t.Error("empty database", err)
	}
}

func TestYearHasLocalDays(t *testing.T) {
	s := open(t)
	loc, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Fatal(err)
	}
	at := func(month time.Month, day, hour, minute int) time.Time {
		return time.Date(2026, month, day, hour, minute, 0, 0, loc)
	}
	// One listener more in the last and in the first hour of a day.
	for i, when := range []time.Time{at(3, 28, 23, 10), at(3, 29, 0, 10), at(3, 29, 23, 10), at(3, 30, 0, 10), // 23 hours
		at(10, 25, 0, 10), at(10, 25, 23, 10), at(10, 26, 0, 10)} { // 25 hours
		if err := s.Add(when, []Sample{{Path: "/a", Listeners: i + 1}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DB.Exec(`INSERT INTO hours SELECT ts-ts%3600, mount, sum, 1, max, bytes FROM minutes`); err != nil {
		t.Fatal(err)
	}
	st, err := s.Query("365d", at(12, 30, 0, 5))
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Total) != 365 || time.Unix(st.To, 0) != at(12, 31, 0, 0).Local() {
		t.Errorf("%d days until %v", len(st.Total), time.Unix(st.To, 0).In(loc))
	}
	from := time.Unix(st.From, 0).In(loc)
	got := map[string]int{}
	for i, v := range st.Total {
		if v != nil {
			got[from.AddDate(0, 0, i).Format("01-02")] = *v
		}
	}
	// The rounded averages of 1 | 2,3 | 4 and 5,6 | 7.
	want := map[string]int{"03-28": 1, "03-29": 3, "03-30": 4, "10-25": 6, "10-26": 7}
	if !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if st.Summary.Peak != 7 || *st.Summary.PeakAt != at(10, 26, 0, 0).Unix() {
		t.Errorf("%+v", st.Summary)
	}
}

func TestTitles(t *testing.T) {
	s := open(t)
	now := time.Unix(1_800_000_000, 0)
	at := now.Add(-3 * time.Hour)
	play := func(path, title string, before *int, listeners ...int) {
		t.Helper()
		p := &Play{Title: title, Start: at.Unix(), Before: before}
		for _, n := range listeners {
			if err := s.Add(at, []Sample{{Path: path, Name: "N" + path, Listeners: n, Play: p}}); err != nil {
				t.Fatal(err)
			}
			at = at.Add(30 * time.Second)
		}
	}
	n := func(i int) *int { return &i }
	play("/a", "Unknown", nil, 100, 100)
	play("/a", "Winner", n(100), 110, 120)
	play("/a", "Loser", n(130), 130, 100)
	play("/a", "Winner", n(90), 90, 100)
	play("/b", "Winner", n(2), 2, 2)

	check := func(mount, order string, want ...string) []Title {
		t.Helper()
		list, err := s.Titles("24h", mount, order, now)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, x := range list {
			got = append(got, x.Path+" "+x.Title)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s %s: got %q", mount, order, got)
		}
		return list
	}
	list := check("", "gain", "/a Winner", "/b Winner", "/a Loser", "/a Unknown")
	if w := list[0]; w.Plays != 2 || w.Average != 105 || *w.Gain != 15 || w.Peak != 120 || w.Name != "N/a" {
		t.Errorf("%+v", w)
	}
	if *list[2].Gain != -30 || list[3].Gain != nil {
		t.Errorf("%+v", list)
	}
	check("/a", "average", "/a Loser", "/a Winner", "/a Unknown")
	if _, err := s.Titles("24h", "", "title; DROP TABLE plays", now); err == nil {
		t.Error("unknown order accepted")
	}
	if err := s.Cleanup(now.Add(keepPlays + time.Hour)); err != nil {
		t.Fatal(err)
	}
	check("", "gain")
}

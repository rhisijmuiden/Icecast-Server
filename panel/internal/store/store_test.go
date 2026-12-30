package store

import (
	"path/filepath"
	"testing"
	"time"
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

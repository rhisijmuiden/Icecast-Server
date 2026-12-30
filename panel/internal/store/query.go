package store

import (
	"errors"
	"math"
	"sort"
	"time"
)

type Series struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Values []*int `json:"values"`
}

type Summary struct {
	Peak          int     `json:"peak"`
	PeakAt        *int64  `json:"peakAt"`
	Average       float64 `json:"average"`
	ListenerHours float64 `json:"listenerHours"`
	TrafficBytes  int64   `json:"trafficBytes"`
}

type TopMount struct {
	Path          string  `json:"path"`
	Name          string  `json:"name"`
	Peak          int     `json:"peak"`
	Average       float64 `json:"average"`
	ListenerHours float64 `json:"listenerHours"`
	TrafficBytes  int64   `json:"trafficBytes"`
}

type Country struct {
	Code      string `json:"code"`
	Listeners int64  `json:"listeners"`
}

type Agent struct {
	Name      string `json:"name"`
	Listeners int64  `json:"listeners"`
}

// Stats is the answer of GET /stats.
type Stats struct {
	From      int64       `json:"from"`
	To        int64       `json:"to"`
	Step      int64       `json:"step"`
	Total     []*int      `json:"total"`
	Series    []Series    `json:"series"`
	Bandwidth []*int      `json:"bandwidth"`
	Summary   Summary     `json:"summary"`
	TopMounts []TopMount  `json:"topMounts"`
	Countries []Country   `json:"countries"`
	Agents    []Agent     `json:"agents"`
	Hours     [24]float64 `json:"hours"`
}

type rangeSpec struct {
	step, points int64
	source       string // rows (ts, mount, listener_minutes, minutes, max, bytes)
}

const fromMinutes = `(SELECT ts, mount, 1.0*sum/n AS listener_minutes, 1 AS minutes, max, bytes FROM minutes)`

var ranges = map[string]rangeSpec{
	"24h":  {300, 288, fromMinutes},
	"7d":   {1800, 336, fromMinutes},
	"30d":  {7200, 360, "hours"},
	"365d": {86400, 365, "hours"}, // TODO(DevPiet): days are UTC, not local time
}

func ValidRange(r string) bool { _, ok := ranges[r]; return ok }

const maxSeries = 4

type mountData struct {
	TopMount
	sums []float64 // listener minutes per bucket
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }

func rounded(f float64) *int { n := int(math.Round(f)); return &n }

// Query builds the statistics for one range.
func (s *Store) Query(rng string, now time.Time) (*Stats, error) {
	spec, ok := ranges[rng]
	if !ok {
		return nil, errors.New("unknown range")
	}
	n := spec.points
	to := now.Unix() - now.Unix()%spec.step + spec.step
	from := to - n*spec.step
	st := &Stats{From: from, To: to, Step: spec.step, Total: make([]*int, n), Bandwidth: make([]*int, n),
		Series: []Series{}, TopMounts: []TopMount{}, Countries: []Country{}, Agents: []Agent{}}

	minutes := make([]float64, n) // measured minutes per bucket
	measured := 0.0
	mounts := map[int64]*mountData{}
	rows, err := s.DB.Query(`SELECT (d.ts-?)/? AS b, d.mount, m.path, m.name,
			SUM(d.listener_minutes), SUM(d.minutes), MAX(d.max), SUM(d.bytes)
		FROM `+spec.source+` d JOIN mounts m ON m.id=d.mount
		WHERE d.ts>=? AND d.ts<? GROUP BY b, d.mount`, from, spec.step, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b, id, bytes int64
		var path, name string
		var sum, mins float64
		var peak int
		if err := rows.Scan(&b, &id, &path, &name, &sum, &mins, &peak, &bytes); err != nil {
			return nil, err
		}
		d := mounts[id]
		if d == nil {
			d = &mountData{TopMount: TopMount{Path: path, Name: name}, sums: make([]float64, n)}
			mounts[id] = d
		}
		d.sums[b] = sum
		d.Peak = max(d.Peak, peak)
		d.ListenerHours += sum / 60
		d.TrafficBytes += bytes
		if id == totalID {
			minutes[b] = mins
			measured += mins
			st.Total[b] = rounded(sum / mins)
			st.Bandwidth[b] = rounded(float64(bytes) * 8 / 1000 / (mins * 60))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	total := mounts[totalID]
	delete(mounts, totalID)
	if total == nil {
		return st, nil // nothing measured yet
	}
	st.Summary = Summary{Peak: total.Peak, Average: round1(total.ListenerHours * 60 / measured),
		ListenerHours: round1(total.ListenerHours), TrafficBytes: total.TrafficBytes}
	if total.Peak > 0 {
		var at int64
		if err := s.DB.QueryRow(`SELECT ts FROM `+spec.source+` WHERE mount=0 AND ts>=? AND ts<?
			ORDER BY max DESC, ts LIMIT 1`, from, to).Scan(&at); err != nil {
			return nil, err
		}
		st.Summary.PeakAt = &at
	}

	list := make([]*mountData, 0, len(mounts))
	for _, d := range mounts {
		list = append(list, d)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].ListenerHours != list[j].ListenerHours {
			return list[i].ListenerHours > list[j].ListenerHours
		}
		return list[i].Path < list[j].Path
	})
	// A mount that was off air had no listeners; without any measurement at
	// that moment the value is unknown.
	values := func(sums []float64) []*int {
		out := make([]*int, n)
		for i, m := range minutes {
			if m > 0 {
				out[i] = rounded(sums[i] / m)
			}
		}
		return out
	}
	other := make([]float64, n)
	for i, d := range list {
		top := d.TopMount
		top.Average = round1(d.ListenerHours * 60 / measured)
		top.ListenerHours = round1(d.ListenerHours)
		st.TopMounts = append(st.TopMounts, top)
		if i < maxSeries {
			st.Series = append(st.Series, Series{Path: d.Path, Name: d.Name, Values: values(d.sums)})
			continue
		}
		for b, v := range d.sums {
			other[b] += v
		}
	}
	if len(list) > maxSeries {
		st.Series = append(st.Series, Series{Path: "*other", Values: values(other)})
	}
	if err := s.audience(st); err != nil {
		return nil, err
	}
	return st, s.hoursOfDay(st)
}

func (s *Store) audience(st *Stats) error {
	rows, err := s.DB.Query(`SELECT kind, key, SUM(n) AS c FROM audience
		WHERE ts>=? AND ts<? GROUP BY kind, key ORDER BY c DESC, key`, hourOf(st.From), st.To)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, key string
		var n int64
		if err := rows.Scan(&kind, &key, &n); err != nil {
			return err
		}
		if kind == "country" {
			st.Countries = append(st.Countries, Country{key, n})
		} else {
			st.Agents = append(st.Agents, Agent{key, n})
		}
	}
	return rows.Err()
}

func (s *Store) hoursOfDay(st *Stats) error {
	rows, err := s.DB.Query(`SELECT ts, listener_minutes, minutes FROM hours
		WHERE mount=0 AND ts>=? AND ts<?`, hourOf(st.From), st.To)
	if err != nil {
		return err
	}
	defer rows.Close()
	var mins [24]float64
	for rows.Next() {
		var ts int64
		var sum, m float64
		if err := rows.Scan(&ts, &sum, &m); err != nil {
			return err
		}
		h := time.Unix(ts, 0).Hour()
		st.Hours[h] += sum
		mins[h] += m
	}
	for h := range mins {
		if mins[h] > 0 {
			st.Hours[h] = round1(st.Hours[h] / mins[h])
		}
	}
	return rows.Err()
}

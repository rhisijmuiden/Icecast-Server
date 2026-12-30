package store

import (
	"cmp"
	"errors"
	"math"
	"slices"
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
	step   int64
	points int
	source string // rows (ts, mount, listener_minutes, minutes, max, bytes)
}

const fromMinutes = `(SELECT ts, mount, 1.0*sum/n AS listener_minutes, 1 AS minutes, max, bytes FROM minutes)`

var ranges = map[string]rangeSpec{
	"24h":  {300, 288, fromMinutes},
	"7d":   {1800, 336, fromMinutes},
	"30d":  {7200, 360, "hours"},
	"365d": {day, 365, "hours"},
}

const day = 86400

// edges returns the start of each bucket plus the end of the last one. Days are
// calendar days in the time zone of now, so they last 23 or 25 hours when the
// clock changes; hourly rows keep that exact in zones with whole hours.
func (r rangeSpec) edges(now time.Time) []int64 {
	out := make([]int64, r.points+1)
	last := now.Unix() - now.Unix()%r.step + r.step
	y, m, d := now.Date()
	for i := range out {
		back := r.points - i
		if r.step == day {
			out[i] = time.Date(y, m, d+1-back, 0, 0, 0, 0, now.Location()).Unix()
		} else {
			out[i] = last - int64(back)*r.step
		}
	}
	return out
}

// Start is the beginning of bucket i, see edges.
func (st *Stats) Start(i int) time.Time {
	from := time.Unix(st.From, 0)
	if st.Step == day {
		return from.AddDate(0, 0, i)
	}
	return from.Add(time.Duration(int64(i)*st.Step) * time.Second)
}

func ValidRange(r string) bool { _, ok := ranges[r]; return ok }

const maxSeries = 4

type mountData struct {
	TopMount
	sums []float64 // listener minutes per bucket; nil without rows in this range
}

// mountNames returns empty data for every mount that ever was on air.
func (s *Store) mountNames() (map[int64]*mountData, error) {
	rows, err := s.DB.Query(`SELECT id, path, name FROM mounts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]*mountData{}
	for rows.Next() {
		var id int64
		d := &mountData{}
		if err := rows.Scan(&id, &d.Path, &d.Name); err != nil {
			return nil, err
		}
		out[id] = d
	}
	return out, rows.Err()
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
	edges := spec.edges(now)
	from, to := edges[0], edges[n]
	st := &Stats{From: from, To: to, Step: spec.step, Total: make([]*int, n), Bandwidth: make([]*int, n),
		Series: []Series{}, TopMounts: []TopMount{}, Countries: []Country{}, Agents: []Agent{}}

	mounts, err := s.mountNames()
	if err != nil {
		return nil, err
	}
	minutes := make([]float64, n) // measured minutes per bucket
	traffic := make([]int64, n)
	measured := 0.0
	// Adding up here takes half the time of GROUP BY: SQLite would sort all rows
	// first, and they already come in order of time.
	rows, err := s.DB.Query(`SELECT ts, mount, listener_minutes, minutes, max, bytes FROM `+spec.source+`
		WHERE ts>=? AND ts<? ORDER BY ts, mount`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for b := 0; rows.Next(); {
		var ts, id, bytes int64
		var sum, mins float64
		var peak int
		if err := rows.Scan(&ts, &id, &sum, &mins, &peak, &bytes); err != nil {
			return nil, err
		}
		for ts >= edges[b+1] {
			b++
		}
		d := mounts[id]
		if d == nil {
			continue // on air for the first time, since the names were read
		}
		if d.sums == nil {
			d.sums = make([]float64, n)
		}
		if id == totalID {
			minutes[b] += mins
			traffic[b] += bytes
			measured += mins
			if peak > d.Peak {
				st.Summary.PeakAt = &ts
			}
		}
		d.sums[b] += sum
		d.Peak = max(d.Peak, peak)
		d.ListenerHours += sum / 60
		d.TrafficBytes += bytes
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	total := mounts[totalID]
	delete(mounts, totalID)
	if total.sums == nil {
		return st, nil // nothing measured yet
	}
	for b, m := range minutes {
		if m > 0 {
			st.Total[b] = rounded(total.sums[b] / m)
			st.Bandwidth[b] = rounded(float64(traffic[b]) * 8 / 1000 / (m * 60))
		}
	}
	st.Summary = Summary{Peak: total.Peak, PeakAt: st.Summary.PeakAt, Average: round1(total.ListenerHours * 60 / measured),
		ListenerHours: round1(total.ListenerHours), TrafficBytes: total.TrafficBytes}

	list := make([]*mountData, 0, len(mounts))
	for _, d := range mounts {
		if d.sums != nil {
			list = append(list, d)
		}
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
	return st, s.hoursOfDay(st, now.Location())
}

func (s *Store) audience(st *Stats) error {
	rows, err := s.DB.Query(`SELECT kind, key, n FROM audience WHERE ts>=? AND ts<?`, hourOf(st.From), st.To)
	if err != nil {
		return err
	}
	defer rows.Close()
	type who struct{ kind, key string }
	counts := map[who]int64{} // twice as fast as GROUP BY, see Query
	for rows.Next() {
		var w who
		var n int64
		if err := rows.Scan(&w.kind, &w.key, &n); err != nil {
			return err
		}
		counts[w] += n
	}
	for w, n := range counts {
		if w.kind == "country" {
			st.Countries = append(st.Countries, Country{w.key, n})
		} else {
			st.Agents = append(st.Agents, Agent{w.key, n})
		}
	}
	slices.SortFunc(st.Countries, func(a, b Country) int {
		return cmp.Or(cmp.Compare(b.Listeners, a.Listeners), cmp.Compare(a.Code, b.Code))
	})
	slices.SortFunc(st.Agents, func(a, b Agent) int {
		return cmp.Or(cmp.Compare(b.Listeners, a.Listeners), cmp.Compare(a.Name, b.Name))
	})
	return rows.Err()
}

func (s *Store) hoursOfDay(st *Stats, loc *time.Location) error {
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
		h := time.Unix(ts, 0).In(loc).Hour()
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

// Title says how well one title did on one mount.
type Title struct {
	Path    string   `json:"path"`
	Name    string   `json:"name"`
	Title   string   `json:"title"`
	Plays   int      `json:"plays"`
	Average float64  `json:"average"`
	Gain    *float64 `json:"gain"` // listeners won or lost per play; nil: unknown
	Peak    int      `json:"peak"`
	LastAt  int64    `json:"lastAt"`
}

const maxTitles = 25

var titleOrder = map[string]string{
	"gain":    "gain DESC NULLS LAST, average DESC, last_at DESC",
	"average": "average DESC, last_at DESC",
}

func ValidTitleOrder(o string) bool { return titleOrder[o] != "" }

// Titles returns the best titles that started in this range; mount "" is all mounts.
func (s *Store) Titles(rng, mount, order string, now time.Time) ([]Title, error) {
	spec, ok := ranges[rng]
	if !ok || !ValidTitleOrder(order) {
		return nil, errors.New("unknown range or order")
	}
	edges := spec.edges(now)
	rows, err := s.DB.Query(`SELECT m.path, m.name, p.title, COUNT(*), 1.0*SUM(p.sum)/SUM(p.n) AS average,
		AVG(p.last-p.before) AS gain, MAX(p.max), MAX(p.start) AS last_at
		FROM plays p JOIN mounts m ON m.id=p.mount
		WHERE p.start>=? AND p.start<? AND (?='' OR m.path=?)
		GROUP BY p.mount, p.title ORDER BY `+titleOrder[order]+` LIMIT ?`,
		edges[0], edges[spec.points], mount, mount, maxTitles)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Title{}
	for rows.Next() {
		var t Title
		if err := rows.Scan(&t.Path, &t.Name, &t.Title, &t.Plays, &t.Average, &t.Gain, &t.Peak, &t.LastAt); err != nil {
			return nil, err
		}
		t.Average = round1(t.Average)
		if t.Gain != nil {
			*t.Gain = round1(*t.Gain)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

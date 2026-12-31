// Command seed fills a history database with plausible demo data, for
// screenshots and performance tests.
//
//	go run ./tools/seed --db /path/to/state/history.db --mount "/live=Live:120" --mount "/jazz=Jazz:45"
package main

import (
	"flag"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/store"
)

type mount struct {
	path, name string
	busy       float64 // listeners at the busiest moment
	id         int64
}

type mountFlag []mount

func (m *mountFlag) String() string { return "" }
func (m *mountFlag) Set(v string) error {
	path, rest, _ := strings.Cut(v, "=")
	name, busy, _ := strings.Cut(rest, ":")
	n := 50.0
	if busy != "" {
		var err error
		if n, err = strconv.ParseFloat(busy, 64); err != nil {
			return err
		}
	}
	if !strings.HasPrefix(path, "/") {
		return fmt.Errorf("mount must start with /")
	}
	*m = append(*m, mount{path: path, name: name, busy: n})
	return nil
}

func main() {
	var mounts mountFlag
	db := flag.String("db", "", "history.db to fill (stop the panel first)")
	days := flag.Int("days", 30, "days of history; older than 35 days gets hourly values only")
	seed := flag.Uint64("seed", 1, "random seed: same seed, same data")
	flag.Var(&mounts, "mount", `"/path=Name:busiest", repeatable`)
	flag.Parse()
	if *db == "" || len(mounts) == 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*db, mounts, *days, *seed); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

// demand is the share of the busiest moment: quiet nights, a morning peak, a
// higher evening peak and slightly busier weekends.
func demand(t time.Time) float64 {
	h := float64(t.Hour()) + float64(t.Minute())/60
	bump := func(at, width float64) float64 { return math.Exp(-(h - at) * (h - at) / (2 * width * width)) }
	d := 0.08 + 0.45*bump(8.5, 1.5) + 0.4*bump(13, 2.5) + 0.75*bump(20.5, 2)
	if wd := t.Weekday(); wd == time.Saturday || wd == time.Sunday {
		d = 0.1 + 0.6*bump(12, 3) + 0.8*bump(21, 2.5)
	}
	return math.Min(d, 1)
}

func run(path string, mounts []mount, days int, seed uint64) error {
	s, err := store.Open(path)
	if err != nil {
		return err
	}
	defer s.Close()
	rnd := rand.New(rand.NewPCG(seed, 42))
	now := time.Now()
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i := range mounts {
		m := &mounts[i]
		if err := tx.QueryRow(`INSERT INTO mounts(path,name) VALUES(?,?) ON CONFLICT(path) DO UPDATE SET name=excluded.name RETURNING id`, m.path, m.name).Scan(&m.id); err != nil {
			return err
		}
	}
	minute, err := tx.Prepare(`REPLACE INTO minutes(ts,mount,sum,n,max,bytes) VALUES(?,?,?,2,?,?)`)
	if err != nil {
		return err
	}
	hour, err := tx.Prepare(`REPLACE INTO hours(ts,mount,listener_minutes,minutes,max,bytes) VALUES(?,?,?,60,?,?)`)
	if err != nil {
		return err
	}
	level := make([]float64, len(mounts)) // slow random drift per mount
	listeners := func(i int, t time.Time) int {
		level[i] = level[i]*0.98 + rnd.NormFloat64()*0.02
		n := mounts[i].busy * demand(t) * (1 + level[i])
		return max(0, int(math.Round(n+rnd.NormFloat64()*math.Sqrt(math.Max(n, 0))*0.25)))
	}
	const bytesPerMinute = 128_000 / 8 * 60
	detail := now.Add(-34 * 24 * time.Hour)
	for h := now.AddDate(0, 0, -days).Truncate(time.Hour); h.Before(detail); h = h.Add(time.Hour) {
		total := 0
		for i, m := range mounts {
			n := listeners(i, h)
			total += n
			if _, err := hour.Exec(h.Unix(), m.id, n*60, n+n/8, n*60*bytesPerMinute); err != nil {
				return err
			}
		}
		if _, err := hour.Exec(h.Unix(), 0, total*60, total+total/8, total*60*bytesPerMinute); err != nil {
			return err
		}
	}
	start := now.AddDate(0, 0, -days)
	if start.Before(detail) {
		start = detail.Truncate(time.Hour)
	}
	// One short outage, so the charts show a gap.
	outage := now.Add(-time.Duration(days) * 24 * time.Hour / 3).Truncate(time.Hour)
	for t := start.Truncate(time.Minute); t.Before(now); t = t.Add(time.Minute) {
		if d := t.Sub(outage); d >= 0 && d < 3*time.Hour {
			continue
		}
		total := 0
		for i, m := range mounts {
			n := listeners(i, t)
			total += n
			if _, err := minute.Exec(t.Unix(), m.id, 2*n, n, n*bytesPerMinute); err != nil {
				return err
			}
		}
		if _, err := minute.Exec(t.Unix(), 0, 2*total, total, total*bytesPerMinute); err != nil {
			return err
		}
	}
	// The hours follow from the minutes.
	if _, err := tx.Exec(`REPLACE INTO hours(ts,mount,listener_minutes,minutes,max,bytes)
		SELECT ts-ts%3600 AS h, mount, SUM(1.0*sum/n), COUNT(*), MAX(max), SUM(bytes) FROM minutes WHERE ts>=? GROUP BY h, mount`,
		start.Truncate(time.Hour).Unix()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	shares := func(parts map[string]float64, n float64) map[string]int {
		out := map[string]int{}
		for k, p := range parts {
			if c := int(n*p*(0.8+0.4*rnd.Float64()) + 0.5); c > 0 {
				out[k] = c
			}
		}
		return out
	}
	if err := plays(s, mounts, now.AddDate(0, 0, -days), now, rnd); err != nil {
		return err
	}
	busy := 0.0
	for _, m := range mounts {
		busy += m.busy
	}
	for h := now.AddDate(0, 0, -days).Truncate(time.Hour); h.Before(now); h = h.Add(time.Hour) {
		n := busy * demand(h) * 12 // twelve counts per hour
		if err := s.AddAudience(h,
			shares(map[string]float64{"NL": .62, "BE": .14, "DE": .09, "GB": .05, "FR": .03, "US": .03, "ES": .02, "SE": .01}, n),
			shares(map[string]float64{"Browser": .41, "Sonos": .17, "VLC": .13, "Apple": .1, "Android app": .08, "TuneIn": .05, "foobar2000": .03, "Other": .03}, n)); err != nil {
			return err
		}
	}
	return nil
}

// songs per mount; the first ones win listeners, the last ones lose them.
var songs = []string{
	"Mira Holm - Winterlicht", "Kolvik - Onder nul", "Trio Sneeuwuil - Stille haven", "Fjordlicht - Langzaam",
	"De Dooiers - Eerste druppel", "Anna Berk - Noordwaarts", "Kompas - Lange nacht", "Vlok - Zonder geluid",
	"Lumi - Spoor in de sneeuw", "Halve Maan - Kustlijn", "Riet - Wind mee", "Oost 7 - Tussenstop",
	"Sanne Vuur - Gloed", "IJsvogel - Boven water", "Baken - Verder dan licht", "Mos - Traag groen",
	"Kano - Stroomafwaarts", "Tegenwind - Dijk", "Nova Brandt - Klein vuur", "Station Zuid - Laatste trein",
}

func plays(s *store.Store, mounts []mount, from, to time.Time, rnd *rand.Rand) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, m := range mounts {
		for t := from; t.Before(to); {
			k := int(float64(len(songs)) * math.Pow(rnd.Float64(), 1.3))
			length := time.Duration(150+rnd.IntN(150)) * time.Second
			before := m.busy * demand(t)
			drawn := m.busy * (0.05 - 0.008*float64((k+7*i)%len(songs)) + rnd.NormFloat64()*0.02)
			first, last := int(max(0, before)), int(max(0, before+drawn))
			n := int(length / (30 * time.Second))
			if _, err := tx.Exec(`REPLACE INTO plays(start,mount,title,sum,n,max,before,last) VALUES(?,?,?,?,?,?,?,?)`,
				t.Unix(), m.id, songs[k], (first+last)*n/2, n, max(first, last), first, last); err != nil {
				return err
			}
			t = t.Add(length)
		}
	}
	return tx.Commit()
}

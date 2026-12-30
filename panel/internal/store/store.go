// Package store keeps the listener history in SQLite. It never stores IP
// addresses, only aggregated counts.
package store

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"slices"
	"time"

	_ "modernc.org/sqlite" // pure Go driver, keeps the binary static
)

const (
	keepMinutes = 35 * 24 * time.Hour
	keepPlays   = 366 * 24 * time.Hour // the longest range
	keepHours   = 3 * 365 * 24 * time.Hour
	totalID     = 0 // pseudo mount: all mounts together
)

const schema = `
CREATE TABLE IF NOT EXISTS mounts(
  id INTEGER PRIMARY KEY, path TEXT NOT NULL UNIQUE, name TEXT NOT NULL DEFAULT '');
INSERT OR IGNORE INTO mounts(id, path) VALUES(0, '');

-- sum/n is the average number of listeners in that minute.
CREATE TABLE IF NOT EXISTS minutes(
  ts INTEGER NOT NULL, mount INTEGER NOT NULL,
  sum INTEGER NOT NULL, n INTEGER NOT NULL, max INTEGER NOT NULL, bytes INTEGER NOT NULL,
  PRIMARY KEY(ts, mount)) WITHOUT ROWID;

-- listener_minutes is the sum of the minute averages over 'minutes' measured minutes.
CREATE TABLE IF NOT EXISTS hours(
  ts INTEGER NOT NULL, mount INTEGER NOT NULL,
  listener_minutes REAL NOT NULL, minutes INTEGER NOT NULL, max INTEGER NOT NULL, bytes INTEGER NOT NULL,
  PRIMARY KEY(ts, mount)) WITHOUT ROWID;

-- One row each time a title was played: sum/n is the average number of listeners.
-- before is the number just before it started, NULL when that says nothing.
CREATE TABLE IF NOT EXISTS plays(
  start INTEGER NOT NULL, mount INTEGER NOT NULL, title TEXT NOT NULL,
  sum INTEGER NOT NULL, n INTEGER NOT NULL, max INTEGER NOT NULL,
  before INTEGER, last INTEGER NOT NULL,
  PRIMARY KEY(start, mount)) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS audience(
  ts INTEGER NOT NULL, kind TEXT NOT NULL, key TEXT NOT NULL, n INTEGER NOT NULL,
  PRIMARY KEY(ts, kind, key)) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS mailqueue(
  id INTEGER PRIMARY KEY, created INTEGER NOT NULL, next INTEGER NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0, subject TEXT NOT NULL, body TEXT NOT NULL);

-- What the alerts watch: '' is the server itself. down is the start of an outage
-- that was already mailed, or 0.
CREATE TABLE IF NOT EXISTS watch(mount TEXT PRIMARY KEY, down INTEGER NOT NULL) WITHOUT ROWID;
`

type Store struct{ DB *sql.DB }

func Open(path string) (*Store, error) {
	// Create the file ourselves, so it never is world readable.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	dsn := "file:" + (&url.URL{Path: path}).EscapedPath()
	db, err := sql.Open("sqlite", dsn+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("history database: %w", err)
	}
	return &Store{DB: db}, nil
}

func (s *Store) Close() error { return s.DB.Close() }

// Sample is one measurement of one mount.
type Sample struct {
	Path, Name string
	Listeners  int
	Bytes      int64 // sent since the previous measurement
	Play       *Play // nil: no title
}

// Play is the title that a mount plays.
type Play struct {
	Title  string
	Start  int64 // unix seconds, identifies this play
	Before *int  // listeners just before it started, nil: unknown
}

func hourOf(ts int64) int64 { return ts - ts%3600 }

// Add stores one measurement of the whole server. Calling it without samples
// is meaningful: the server was up and nobody listened.
func (s *Store) Add(at time.Time, samples []Sample) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ts := at.Unix() - at.Unix()%60
	put := func(id int64, listeners int, bytes int64) error {
		_, err := tx.Exec(`INSERT INTO minutes(ts,mount,sum,n,max,bytes) VALUES(?,?,?,1,?,?)
			ON CONFLICT DO UPDATE SET sum=sum+excluded.sum, n=n+1, max=MAX(max,excluded.max), bytes=bytes+excluded.bytes`,
			ts, id, listeners, listeners, bytes)
		return err
	}
	total, bytes := 0, int64(0)
	for _, m := range samples {
		var id int64
		err := tx.QueryRow(`INSERT INTO mounts(path,name) VALUES(?,?)
			ON CONFLICT(path) DO UPDATE SET name=CASE WHEN excluded.name='' THEN name ELSE excluded.name END
			RETURNING id`, m.Path, m.Name).Scan(&id)
		if err != nil {
			return err
		}
		if err := put(id, m.Listeners, m.Bytes); err != nil {
			return err
		}
		if p := m.Play; p != nil {
			if _, err := tx.Exec(`INSERT INTO plays(start,mount,title,sum,n,max,before,last) VALUES(?,?,?,?,1,?,?,?)
				ON CONFLICT DO UPDATE SET sum=sum+excluded.sum, n=n+1, max=MAX(max,excluded.max), last=excluded.last`,
				p.Start, id, p.Title, m.Listeners, m.Listeners, p.Before, m.Listeners); err != nil {
				return err
			}
		}
		total += m.Listeners
		bytes += m.Bytes
	}
	if err := put(totalID, total, bytes); err != nil {
		return err
	}
	return tx.Commit()
}

// Rollup rebuilds the hourly rows from the last (maybe incomplete) hour on.
func (s *Store) Rollup(now time.Time) error {
	var last sql.NullInt64
	if err := s.DB.QueryRow(`SELECT MAX(ts) FROM hours`).Scan(&last); err != nil {
		return err
	}
	// Never rebuild an hour of which the minutes are partly cleaned up.
	from := hourOf(now.Add(-keepMinutes).Unix()) + 3600
	if last.Valid {
		from = max(from, last.Int64)
	}
	_, err := s.DB.Exec(`REPLACE INTO hours(ts,mount,listener_minutes,minutes,max,bytes)
		SELECT ts-ts%3600 AS h, mount, SUM(1.0*sum/n), COUNT(*), MAX(max), SUM(bytes)
		FROM minutes WHERE ts>=? GROUP BY h, mount`, from)
	return err
}

func (s *Store) Cleanup(now time.Time) error {
	for _, q := range []struct {
		sql  string
		keep time.Duration
	}{
		{`DELETE FROM minutes WHERE ts<?`, keepMinutes},
		{`DELETE FROM hours WHERE ts<?`, keepHours},
		{`DELETE FROM audience WHERE ts<?`, keepHours},
		{`DELETE FROM plays WHERE start<?`, keepPlays},
	} {
		if _, err := s.DB.Exec(q.sql, now.Add(-q.keep).Unix()); err != nil {
			return err
		}
	}
	return nil
}

// AddAudience adds counts per country and per player group.
func (s *Store) AddAudience(at time.Time, countries, agents map[string]int) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for kind, m := range map[string]map[string]int{"country": countries, "agent": agents} {
		for key, n := range m {
			if _, err := tx.Exec(`INSERT INTO audience(ts,kind,key,n) VALUES(?,?,?,?)
				ON CONFLICT DO UPDATE SET n=n+excluded.n`, hourOf(at.Unix()), kind, key, n); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// PeakSince returns the highest number of simultaneous listeners.
func (s *Store) PeakSince(t time.Time) (int, error) {
	var n sql.NullInt64
	err := s.DB.QueryRow(`SELECT MAX(max) FROM minutes WHERE mount=0 AND ts>=?`, t.Unix()).Scan(&n)
	return int(n.Int64), err
}

// Sparks returns the average listeners per hour of the last 24 hours, oldest
// first, for each mount that was on air. Hours without a measurement are nil.
// The entry "" is for mounts without history.
func (s *Store) Sparks(now time.Time) (map[string][]*int, error) {
	from := hourOf(now.Unix()) - 23*3600
	rows, err := s.DB.Query(`SELECT m.path, (h.ts-?)/3600, h.listener_minutes/t.minutes
		FROM hours h JOIN mounts m ON m.id=h.mount JOIN hours t ON t.ts=h.ts AND t.mount=0
		WHERE h.ts>=? AND h.ts<? ORDER BY h.mount`, from, from, from+24*3600)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]*int{"": make([]*int, 24)}
	for rows.Next() {
		var path string
		var i int
		var avg float64
		if err := rows.Scan(&path, &i, &avg); err != nil {
			return nil, err
		}
		if path == "" { // comes first: which hours were measured
			out[""][i] = rounded(0)
			continue
		}
		if out[path] == nil {
			out[path] = slices.Clone(out[""])
		}
		out[path][i] = rounded(avg)
	}
	return out, rows.Err()
}

// Mail is one queued message; the recipients come from the settings when sent.
type Mail struct {
	ID       int64
	Attempts int
	Subject  string
	Body     string
}

const queueMail = `INSERT INTO mailqueue(created,next,subject,body) VALUES(?,?,?,?)`

func (s *Store) QueueMail(now time.Time, subject, body string) error {
	_, err := s.DB.Exec(queueMail, now.Unix(), now.Unix(), subject, body)
	return err
}

// Watched returns what SaveWatched stored.
func (s *Store) Watched() (map[string]int64, error) {
	rows, err := s.DB.Query(`SELECT mount, down FROM watch`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var mount string
		var down int64
		if err := rows.Scan(&mount, &down); err != nil {
			return nil, err
		}
		out[mount] = down
	}
	return out, rows.Err()
}

// SaveWatched stores the state of the alerts together with the mails that follow
// from it, so a restart in between can neither lose nor repeat one.
func (s *Store) SaveWatched(now time.Time, watched map[string]int64, mails []Mail) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM watch`); err != nil {
		return err
	}
	for mount, down := range watched {
		if _, err := tx.Exec(`INSERT INTO watch(mount,down) VALUES(?,?)`, mount, down); err != nil {
			return err
		}
	}
	for _, m := range mails {
		if _, err := tx.Exec(queueMail, now.Unix(), now.Unix(), m.Subject, m.Body); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) DueMail(now time.Time) ([]Mail, error) {
	rows, err := s.DB.Query(`SELECT id,attempts,subject,body FROM mailqueue WHERE next<=? ORDER BY id LIMIT 20`, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Mail
	for rows.Next() {
		var m Mail
		if err := rows.Scan(&m.ID, &m.Attempts, &m.Subject, &m.Body); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) DropMail(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM mailqueue WHERE id=?`, id)
	return err
}

func (s *Store) RetryMail(id int64, next time.Time) error {
	_, err := s.DB.Exec(`UPDATE mailqueue SET attempts=attempts+1, next=? WHERE id=?`, next.Unix(), id)
	return err
}

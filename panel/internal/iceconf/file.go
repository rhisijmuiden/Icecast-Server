package iceconf

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const keepBackups = 30

var ErrNotFound = errors.New("not found")

// File is icecast.xml on disk plus its automatic backups.
type File struct {
	path      string
	backupDir string // empty: no backups

	writeMu sync.Mutex
	cacheMu sync.Mutex
	cached  []byte
	stamp   string
}

func NewFile(path, backupDir string) *File { return &File{path: path, backupDir: backupDir} }

func (f *File) read() ([]byte, error) {
	fh, err := os.Open(f.path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil {
		return nil, err
	}
	sys, _ := st.Sys().(*syscall.Stat_t)
	stamp := fmt.Sprint(st.ModTime().UnixNano(), st.Size(), sys.Ino)
	f.cacheMu.Lock()
	defer f.cacheMu.Unlock()
	if stamp == f.stamp {
		return f.cached, nil
	}
	data, err := io.ReadAll(io.LimitReader(fh, MaxSize+1))
	if err != nil {
		return nil, err
	}
	f.cached, f.stamp = data, stamp
	return data, nil
}

// Load returns a private copy of the current configuration.
func (f *File) Load() (*Config, error) {
	data, err := f.read()
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// Update applies fn to the current configuration and writes the result. It
// returns the configuration before and after the change.
func (f *File) Update(reason string, fn func(*Config) (*Config, error)) (before, after *Config, err error) {
	f.writeMu.Lock()
	defer f.writeMu.Unlock()
	old, err := f.read()
	if err != nil {
		return nil, nil, err
	}
	if before, err = Parse(old); err != nil {
		return nil, nil, err
	}
	work, _ := Parse(old)
	if after, err = fn(work); err != nil {
		return nil, nil, err
	}
	data, err := after.Bytes()
	if err != nil {
		return nil, nil, err
	}
	if after, err = Parse(data); err != nil { // validate exactly what will be written
		return nil, nil, err
	}
	if string(data) == string(old) {
		return before, after, nil
	}
	if f.backupDir != "" {
		if err := f.backup(old, reason); err != nil {
			return nil, nil, fmt.Errorf("backup: %w", err)
		}
	}
	return before, after, WriteAtomic(f.path, data, 0o640, true)
}

// WriteAtomic replaces path through a temporary file in the same directory.
// With keepOwner the owner and group of the previous file are kept.
func WriteAtomic(path string, data []byte, mode os.FileMode, keepOwner bool) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	defer tmp.Close()
	if keepOwner {
		if st, err := os.Lstat(path); err == nil {
			sys := st.Sys().(*syscall.Stat_t)
			uid := -1
			if os.Geteuid() == 0 {
				uid = int(sys.Uid)
			}
			// Without the right group Icecast could no longer read the file.
			if err := tmp.Chown(uid, int(sys.Gid)); err != nil {
				return err
			}
		}
	}
	if err := tmp.Chmod(mode); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

// Backup is one automatic copy.
type Backup struct {
	ID     string `json:"id"`
	At     int64  `json:"at"`
	Reason string `json:"reason"`
}

var backupName = regexp.MustCompile(`^(\d{10,16})-([a-z-]{1,40})\.xml$`)

func (f *File) backup(data []byte, reason string) error {
	if err := os.MkdirAll(f.backupDir, 0o700); err != nil {
		return err
	}
	name := fmt.Sprintf("%d-%s.xml", time.Now().UnixMilli(), reason)
	if err := WriteAtomic(filepath.Join(f.backupDir, name), data, 0o600, false); err != nil {
		return err
	}
	list, err := f.Backups()
	if err != nil {
		return err
	}
	for i := keepBackups; i < len(list); i++ {
		os.Remove(filepath.Join(f.backupDir, list[i].ID+".xml"))
	}
	return nil
}

// Backups lists the copies, newest first.
func (f *File) Backups() ([]Backup, error) {
	out := []Backup{}
	entries, err := os.ReadDir(f.backupDir)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if m := backupName.FindStringSubmatch(e.Name()); m != nil {
			ms, _ := strconv.ParseInt(m[1], 10, 64)
			out = append(out, Backup{ID: strings.TrimSuffix(e.Name(), ".xml"), At: ms / 1000, Reason: m[2]})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
}

func (f *File) ReadBackup(id string) (*Config, error) {
	if !backupName.MatchString(id + ".xml") {
		return nil, ErrNotFound
	}
	data, err := os.ReadFile(filepath.Join(f.backupDir, id+".xml"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

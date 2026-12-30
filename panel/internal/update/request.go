package update

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/rhisijmuiden/icecast-server/panel/internal/iceconf"
)

// Request is all the unprivileged panel can ask of the root helper. It never
// contains a path, address or version.
type Request struct {
	Action  string `json:"action"` // restart | update
	Channel string `json:"channel,omitempty"`
}

const requestFile = "request.json"

// WriteRequest starts the helper through its systemd path unit.
func WriteRequest(stateDir string, r Request) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return iceconf.WriteAtomic(filepath.Join(stateDir, requestFile), data, 0o600, false)
}

// Pending returns the request that the helper did not pick up yet.
func Pending(stateDir string) (r Request, since time.Time, ok bool) {
	path := filepath.Join(stateDir, requestFile)
	st, err := os.Lstat(path)
	if err != nil {
		return Request{}, time.Time{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &r) != nil {
		return Request{}, time.Time{}, false
	}
	return r, st.ModTime(), true
}

// takeRequest reads and always deletes the request. The directory belongs to
// the unprivileged panel, so nothing in it can be trusted.
func takeRequest(stateDir string) (Request, error) {
	path := filepath.Join(stateDir, requestFile)
	defer os.RemoveAll(path) // must go, or the path unit starts us again
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Request{}, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() > 1024 {
		return Request{}, errors.New("request is not a small regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, 1025))
	if err != nil {
		return Request{}, err
	}
	var r Request
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil || dec.More() {
		return Request{}, errors.New("malformed request")
	}
	switch {
	case r.Action == "restart":
	case r.Action == "update" && (r.Channel == Production || r.Channel == Testing):
	default:
		return Request{}, errors.New("unknown request")
	}
	return r, nil
}

// Status is written by the helper and read by the panel.
type Status struct {
	Action    string `json:"action"`
	State     string `json:"state"` // running | done | failed
	Version   string `json:"version,omitempty"`
	ErrorCode string `json:"errorCode,omitempty"`
	At        int64  `json:"at"`
}

const statusFile = "status.json"

func ReadStatus(helperDir string) (Status, bool) {
	var s Status
	data, err := os.ReadFile(filepath.Join(helperDir, statusFile))
	if err != nil || json.Unmarshal(data, &s) != nil {
		return Status{}, false
	}
	return s, true
}

func writeStatus(helperDir string, s Status) error {
	s.At = time.Now().Unix()
	data, _ := json.Marshal(s)
	return iceconf.WriteAtomic(filepath.Join(helperDir, statusFile), data, 0o644, false)
}

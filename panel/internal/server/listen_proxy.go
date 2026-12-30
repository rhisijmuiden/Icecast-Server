package server

import (
	"crypto/sha256"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	maxStreams   = 5
	writeStall   = time.Minute // a browser that takes no data for this long is gone
	maxListening = 12 * time.Hour
)

// players counts the open streams per session.
type players struct {
	mu   sync.Mutex
	open map[[32]byte]int
}

func (p *players) enter(id [32]byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.open[id] >= maxStreams {
		return false
	}
	if p.open == nil {
		p.open = map[[32]byte]int{}
	}
	p.open[id]++
	return true
}

func (p *players) leave(id [32]byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.open[id]--; p.open[id] <= 0 {
		delete(p.open, id)
	}
}

func playable(contentType string) bool {
	media, _, _ := strings.Cut(strings.ToLower(contentType), ";")
	media = strings.TrimSpace(media)
	return strings.HasPrefix(media, "audio/") || strings.HasPrefix(media, "video/") || media == "application/ogg"
}

// listen passes a stream on, because browsers block http audio on a https page.
// The mount must be on air right now, so this cannot fetch anything else.
func (s *Server) listen(w http.ResponseWriter, r *http.Request) error {
	st, err := s.Icecast.Stats(r.Context(), 2*time.Second)
	if err != nil {
		return err
	}
	src := st.Source(r.URL.Query().Get("mount"))
	if src == nil || !src.Live {
		return errNotFound
	}
	id := sha256.Sum256([]byte(token(r)))
	if !s.playing.enter(id) {
		return errBusy
	}
	defer s.playing.leave(id)
	res, err := s.Icecast.OpenStream(r.Context(), src.Mount)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	ct := res.Header.Get("Content-Type")
	if !playable(ct) {
		return apiError{status: 415, Code: "not_audio"}
	}
	// The normal limits would cut the stream after a minute. The read deadline
	// matters too: when it passes, Go takes the browser for gone.
	rc := http.NewResponseController(w)
	if err := rc.SetReadDeadline(time.Time{}); err != nil {
		slog.Debug("cannot lift the read deadline", "err", err)
	}
	end := time.Now().Add(maxListening)
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Accept-Ranges", "none")
	buf := make([]byte, 16<<10)
	for time.Now().Before(end) {
		n, readErr := res.Body.Read(buf)
		if n > 0 {
			if err := rc.SetWriteDeadline(time.Now().Add(writeStall)); err != nil {
				return err
			}
			if _, err := w.Write(buf[:n]); err != nil {
				return nil // the browser left
			}
			if err := rc.Flush(); err != nil {
				return nil
			}
		}
		if readErr != nil {
			if readErr != io.EOF && r.Context().Err() == nil {
				slog.Debug("stream ended", "mount", src.Mount, "err", readErr)
			}
			return nil
		}
	}
	return nil
}

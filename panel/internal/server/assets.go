package server

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strings"
)

type asset struct {
	data, gz []byte
	etag     string
	ctype    string
}

type assets struct {
	fs     fs.FS
	files  map[string]*asset
	reload bool // development: read from disk on every request
}

var assetTypes = map[string]string{
	".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
	".css": "text/css; charset=utf-8", ".html": "text/html; charset=utf-8",
	".svg": "image/svg+xml", ".json": "application/json", ".webmanifest": "application/manifest+json",
	".woff2": "font/woff2", ".png": "image/png", ".ico": "image/x-icon", ".txt": "text/plain; charset=utf-8",
}

func newAssets(web fs.FS, reload bool) *assets {
	a := &assets{fs: web, files: map[string]*asset{}, reload: reload}
	if reload {
		return a
	}
	err := fs.WalkDir(web, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		a.files[name], err = a.load(name)
		return err
	})
	if err != nil {
		slog.Error("cannot load the frontend", "err", err)
	}
	return a
}

func (a *assets) load(name string) (*asset, error) {
	data, err := fs.ReadFile(a.fs, name)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	f := &asset{data: data, etag: hex.EncodeToString(sum[:12])}
	if f.ctype = assetTypes[path.Ext(name)]; f.ctype == "" {
		if f.ctype = mime.TypeByExtension(path.Ext(name)); f.ctype == "" {
			f.ctype = "application/octet-stream"
		}
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	zw.Write(data)
	zw.Close()
	if buf.Len() < len(data)*9/10 {
		f.gz = buf.Bytes()
	}
	return f, nil
}

func (a *assets) get(name string) *asset {
	if a.reload {
		f, _ := a.load(name)
		return f
	}
	return a.files[name]
}

func (a *assets) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	f := a.get(name)
	if f == nil && path.Ext(name) == "" {
		f = a.get("index.html") // pages are routed in the browser
	}
	if f == nil {
		http.NotFound(w, r)
		return
	}
	// File names have no hash, so let the browser ask each time; the ETag
	// makes that a short 304.
	h := w.Header()
	h.Set("Cache-Control", "no-cache")
	h.Set("Content-Type", f.ctype)
	h.Set("Vary", "Accept-Encoding")
	data, etag := f.data, `"`+f.etag+`"`
	if f.gz != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		data, etag = f.gz, `"`+f.etag+`-gz"`
		h.Set("Content-Encoding", "gzip")
	}
	h.Set("ETag", etag)
	if strings.Contains(r.Header.Get("If-None-Match"), etag) {
		h.Del("Content-Encoding")
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if r.Method == http.MethodGet {
		w.Write(data)
	}
}

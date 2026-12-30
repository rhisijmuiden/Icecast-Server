package main

import (
	"embed"
	"io/fs"
)

//go:embed all:web
var webFS embed.FS

// defaultTemplate is used by `init` when no --template is given.
//
//go:embed icecast.xml.tmpl
var defaultTemplate []byte

func webRoot() fs.FS {
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		panic(err) // the directory is embedded at build time
	}
	return sub
}

package web

import (
	"bytes"
	"embed"
	"io/fs"
	"time"
)

//go:embed all:dist
var embeddedDist embed.FS

// DistFS returns the embedded Vite production build rooted at web/dist.
// If web/dist has not been built yet (only .gitkeep is present on a fresh clone),
// a minimal fallback FS is returned so `go test ./...` works before `npm run build`.
func DistFS() (fs.FS, error) {
	sub, err := fs.Sub(embeddedDist, "dist")
	if err != nil {
		return nil, err
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return fallbackFS{}, nil
	}
	return sub, nil
}

var fallbackIndexHTML = []byte("<!doctype html><html lang=\"ru\"><head><meta charset=\"UTF-8\"><title>PingMe</title></head><body>PingMe Mini App (run make build-web)</body></html>")

type fallbackFS struct{}

func (fallbackFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) || name != "index.html" {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return &memFile{Reader: bytes.NewReader(fallbackIndexHTML)}, nil
}

type memFile struct {
	*bytes.Reader
}

func (f *memFile) Stat() (fs.FileInfo, error) { return memFileInfo{}, nil }
func (f *memFile) Close() error               { return nil }

type memFileInfo struct{}

func (memFileInfo) Name() string       { return "index.html" }
func (memFileInfo) Size() int64        { return int64(len(fallbackIndexHTML)) }
func (memFileInfo) Mode() fs.FileMode  { return 0o444 }
func (memFileInfo) ModTime() time.Time { return time.Time{} }
func (memFileInfo) IsDir() bool        { return false }
func (memFileInfo) Sys() any           { return nil }

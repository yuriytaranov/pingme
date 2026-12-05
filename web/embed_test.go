package web_test

import (
	"io/fs"
	"strings"
	"testing"

	"pingme/web"
)

func TestDistFSEmbedsFrontend(t *testing.T) {
	dist, err := web.DistFS()
	if err != nil {
		t.Fatalf("DistFS: %v", err)
	}
	indexBytes, err := fs.ReadFile(dist, "index.html")
	if err != nil {
		t.Fatalf("read embedded index.html: %v", err)
	}
	if !strings.Contains(string(indexBytes), "PingMe") {
		t.Fatalf("embedded index.html missing PingMe title: %s", string(indexBytes))
	}
}

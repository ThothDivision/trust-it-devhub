package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSPAHandler(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "assets"), 0o755)
	os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>app</html>"), 0o644)
	os.WriteFile(filepath.Join(dir, "assets", "a.js"), []byte("x"), 0o644)
	h := (&app{}).spaHandler(dir)
	for path, want := range map[string]int{"/": 200, "/products": 200, "/i/abc": 200, "/assets/a.js": 200, "/assets/missing.js": 404, "/api/nope": 404, "/../secret": 400} {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("%s: got %d, want %d", path, rec.Code, want)
		}
	}
}

func TestListenAddr(t *testing.T) {
	t.Setenv("HTTP_ADDR", "")
	t.Setenv("PORT", "")
	if got := listenAddr(); got != ":8080" {
		t.Fatal(got)
	}
	t.Setenv("PORT", "9000")
	if got := listenAddr(); got != ":9000" {
		t.Fatal(got)
	}
	t.Setenv("HTTP_ADDR", "127.0.0.1:1")
	if got := listenAddr(); got != "127.0.0.1:1" {
		t.Fatal(got)
	}
}

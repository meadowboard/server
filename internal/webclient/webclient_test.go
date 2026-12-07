package webclient

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func testFiles() fstest.MapFS {
	return fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><title>Meadowboard</title>")},
		"sw.js":                {Data: []byte("self.addEventListener('fetch', () => {})")},
		"manifest.webmanifest": {Data: []byte(`{"name":"Meadowboard"}`)},
		"assets/app-1a2b3c.js": {Data: []byte("console.log(1)")},
		"icons/icon-192.png":   {Data: []byte("png")},
		".well-hidden":         {Data: []byte("secret")},
		"assets/.hidden.js":    {Data: []byte("secret")},
	}
}

func TestHandler(t *testing.T) {
	h := Handler(testFiles())
	tests := []struct {
		name      string
		path      string
		status    int
		body      string
		cache     string
		mediaType string
		framable  bool
	}{
		{"root serves the shell", "/", 200, "<title>Meadowboard</title>", "no-cache", "text/html", false},
		{"index.html serves the shell", "/index.html", 200, "<title>Meadowboard</title>", "no-cache", "text/html", false},
		{"a client route serves the shell", "/p/0193a5e0/items", 200, "<title>Meadowboard</title>", "no-cache", "text/html", false},
		{"hashed assets are cached for a year", "/assets/app-1a2b3c.js", 200, "console.log(1)", "public, max-age=31536000, immutable", "text/javascript", false},
		{"the service worker is revalidated", "/sw.js", 200, "addEventListener", "no-cache", "text/javascript", false},
		{"other files are revalidated", "/icons/icon-192.png", 200, "png", "no-cache", "", false},
		{"a missing asset is not found", "/assets/gone-123.js", 404, "", "no-cache", "", false},
		{"a missing file with an extension is not found", "/robots.txt", 404, "", "no-cache", "", false},
		{"hidden files are not served", "/.well-hidden", 404, "", "no-cache", "", false},
		{"hidden files in folders are not served", "/assets/.hidden.js", 404, "", "no-cache", "", false},
		{"a public project page serves the shell", "/p/MB", 200, "<title>Meadowboard</title>", "no-cache", "text/html", false},
		{"an embedded roadmap may be framed", "/embed/MB/roadmap", 200, "<title>Meadowboard</title>", "no-cache", "text/html", true},
		{"an embedded board may be framed", "/embed/MB/board", 200, "<title>Meadowboard</title>", "no-cache", "text/html", true},
		{"paths only starting with embed may not be framed", "/embedded", 200, "<title>Meadowboard</title>", "no-cache", "text/html", false},
		{"paths are cleaned", "/icons/../index.html", 200, "<title>Meadowboard</title>", "no-cache", "text/html", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d", rec.Code, tt.status)
			}
			if !strings.Contains(rec.Body.String(), tt.body) {
				t.Errorf("body = %q, want it to contain %q", rec.Body.String(), tt.body)
			}
			if got := rec.Header().Get("Cache-Control"); got != tt.cache {
				t.Errorf("Cache-Control = %q, want %q", got, tt.cache)
			}
			if tt.mediaType != "" && !strings.HasPrefix(rec.Header().Get("Content-Type"), tt.mediaType) {
				t.Errorf("Content-Type = %q, want %s", rec.Header().Get("Content-Type"), tt.mediaType)
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q", got)
			}
			wantCSP := "frame-ancestors 'none'"
			if tt.framable {
				wantCSP = "frame-ancestors *"
			}
			if got := rec.Header().Get("Content-Security-Policy"); got != wantCSP {
				t.Errorf("Content-Security-Policy = %q", got)
			}
		})
	}
}

func TestHandler_HeadHasNoBody(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler(testFiles()).ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/p/abc", nil))
	if rec.Code != 200 || rec.Body.Len() != 0 {
		t.Fatalf("HEAD: status %d, body %q", rec.Code, rec.Body.String())
	}
}

func TestEmbedded(t *testing.T) {
	// dist/ holds only .gitkeep unless scripts/fetch-web-client.sh ran;
	// CI sets MB_TEST_WEB_CLIENT=embedded after running it.
	files := Embedded()
	if os.Getenv("MB_TEST_WEB_CLIENT") == "embedded" && files == nil {
		t.Fatal("Embedded() = nil, want the fetched client")
	}
	if files != nil {
		if _, err := files.Open("index.html"); err != nil {
			t.Fatalf("Embedded() returned files without index.html")
		}
	}
}

func TestHandler_OnlyReads(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler(testFiles()).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST: status %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

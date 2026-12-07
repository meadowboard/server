// Package webclient serves the built Meadowboard web client that is
// embedded in the binary (specs/operations.md, Web client).
//
// The client is a release of meadowboard/web, pinned in WEB_CLIENT_VERSION
// and fetched into dist/ by scripts/fetch-web-client.sh before the binary
// is built. A binary built without it serves only the API.
package webclient

import (
	"embed"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var embedded embed.FS

// Embedded returns the web client built into the binary, or nil when the
// binary was built without one.
func Embedded() fs.FS {
	dist, err := fs.Sub(embedded, "dist")
	if err != nil {
		return nil
	}
	if _, err := fs.Stat(dist, "index.html"); err != nil {
		return nil
	}
	return dist
}

// Handler serves the client in files, whose root holds index.html.
//
// Pages under /embed/ may be framed by any site; every other response
// refuses framing.
//
// A path naming a file serves that file. Any other path without a file
// extension serves index.html, so the client's own routes, such as
// /p/abc, work when opened directly or reloaded. Hidden files are never
// served. Files under /assets/ have content hashes in their names and are
// cached for a year; everything else must be revalidated, so a new
// release is picked up on the next load.
func Handler(files fs.FS) http.Handler {
	fileServer := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		// Only the embeddable views (/embed/...) may be framed, by any
		// site. Everything else refuses framing.
		if name == "embed" || strings.HasPrefix(name, "embed/") {
			h.Set("Content-Security-Policy", "frame-ancestors *")
		} else {
			h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		}
		if name == "" || name == "index.html" {
			serveIndex(w, r, files)
			return
		}
		hidden := false
		for part := range strings.SplitSeq(name, "/") {
			hidden = hidden || strings.HasPrefix(part, ".")
		}
		info, err := fs.Stat(files, name)
		switch {
		case !hidden && err == nil && !info.IsDir():
			if strings.HasPrefix(name, "assets/") {
				h.Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				h.Set("Cache-Control", "no-cache")
			}
			// Serve the cleaned path, so the file server never redirects.
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/" + name
			fileServer.ServeHTTP(w, r2)
		case !hidden && path.Ext(name) == "" && !strings.HasPrefix(name, "assets/") && (err == nil || errors.Is(err, fs.ErrNotExist)):
			serveIndex(w, r, files)
		default:
			h.Set("Cache-Control", "no-cache")
			http.NotFound(w, r)
		}
	})
}

// serveIndex serves the app shell. It is never cached without
// revalidation, because it names the current release's assets.
func serveIndex(w http.ResponseWriter, r *http.Request, files fs.FS) {
	w.Header().Set("Cache-Control", "no-cache")
	f, err := files.Open("index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	http.ServeContent(w, r, "index.html", info.ModTime(), rs)
}

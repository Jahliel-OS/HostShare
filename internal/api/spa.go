package api

import (
	"bytes"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

func newSPAHandler(webFS fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(webFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" ||
			strings.HasPrefix(r.URL.Path, "/admin/") || r.URL.Path == "/admin" {
			writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}

		cleanPath := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if cleanPath == "" || cleanPath == "." {
			serveHTMLAsset(w, r, webFS, "index.html")
			return
		}
		// Never serve admin.html from the external client listener.
		if cleanPath == "admin.html" {
			writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
			return
		}

		if info, err := fs.Stat(webFS, cleanPath); err == nil && !info.IsDir() {
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if strings.HasPrefix(cleanPath, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fileServer.ServeHTTP(w, r)
			return
		}

		// Missing file with an extension should return 404 rather than HTML.
		if strings.Contains(path.Base(cleanPath), ".") {
			writeError(w, http.StatusNotFound, "not_found", "asset not found")
			return
		}

		serveHTMLAsset(w, r, webFS, "index.html")
	})
}

func newAdminSPAHandler(webFS fs.FS) http.Handler {
	fileServer := http.FileServer(http.FS(webFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/admin/api/") || r.URL.Path == "/admin/api" ||
			strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" {
			writeError(w, http.StatusNotFound, "not_found", "endpoint not found")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}

		cleanPath := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if cleanPath == "" || cleanPath == "." || cleanPath == "admin" || cleanPath == "admin.html" {
			serveHTMLAsset(w, r, webFS, "admin.html")
			return
		}

		if info, err := fs.Stat(webFS, cleanPath); err == nil && !info.IsDir() {
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if strings.HasPrefix(cleanPath, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fileServer.ServeHTTP(w, r)
			return
		}

		if strings.Contains(path.Base(cleanPath), ".") {
			writeError(w, http.StatusNotFound, "not_found", "asset not found")
			return
		}

		serveHTMLAsset(w, r, webFS, "admin.html")
	})
}

func serveHTMLAsset(w http.ResponseWriter, r *http.Request, webFS fs.FS, name string) {
	data, err := fs.ReadFile(webFS, name)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "frontend bundle not available")
		return
	}
	info, err := fs.Stat(webFS, name)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "frontend bundle not available")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, name, info.ModTime(), bytes.NewReader(data))
}

package server

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/not0aag/echo-lab/examples"
)

// Example is one example scene the server can hand out.
type Example struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

func (s *Server) listExamples(w http.ResponseWriter, _ *http.Request) {
	names, _ := fs.Glob(examples.FS, "*.echo.json")
	out := []Example{}
	for _, n := range names {
		b, err := fs.ReadFile(examples.FS, n)
		if err != nil {
			continue
		}
		var head struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(b, &head)
		out = append(out, Example{Name: strings.TrimSuffix(n, ".echo.json"), Title: head.Name})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) example(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	b, err := fs.ReadFile(examples.FS, name+".echo.json")
	if err != nil || strings.ContainsAny(name, `/\.`) {
		fail(w, http.StatusNotFound, "no_example", "no example scene %q", name)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

// uiCSP lets the page load its own script, styles and images, fetch the
// API and play audio it made from responses, and nothing else.
const uiCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' blob: data:; " +
	"media-src 'self' blob:; connect-src 'self'; font-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// uiTypes are the kinds of file the page is made of.
var uiTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".woff2": "font/woff2",
	".ico":   "image/x-icon",
}

// ui serves the browser front end from files. Paths under /api never reach
// it, so an unknown endpoint is still a JSON error.
func ui(files fs.FS) http.Handler {
	fsrv := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := path.Clean("/" + r.URL.Path)
		ctype, known := uiTypes[path.Ext(p)]
		if strings.HasPrefix(p, "/api/") || p == "/api" || p != "/" && !known {
			fail(w, http.StatusNotFound, "not_found", "no such page: %s", r.URL.Path)
			return
		}
		if p != "/" {
			if _, err := fs.Stat(files, strings.TrimPrefix(p, "/")); err != nil {
				fail(w, http.StatusNotFound, "not_found", "no such page: %s", r.URL.Path)
				return
			}
		}
		w.Header().Set("Content-Security-Policy", uiCSP)
		if known {
			// Set here rather than looked up, since the system's table
			// differs (Windows calls JavaScript application/javascript).
			w.Header().Set("Content-Type", ctype)
		}
		fsrv.ServeHTTP(w, r)
	})
}

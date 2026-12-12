package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
)

func TestExamples(t *testing.T) {
	c := start(t, Config{})
	status, body := c.do("GET", "/api/examples", nil)
	want(t, status, body, http.StatusOK, "")
	var list []Example
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	if len(list) < 2 || list[0].Name != "canyon" || list[0].Title == "" {
		t.Fatalf("examples: %+v", list)
	}
	status, body = c.do("GET", "/api/examples/canyon", nil)
	want(t, status, body, http.StatusOK, "")
	if status, up := c.do("POST", "/api/scenes", body); status != http.StatusCreated && status != http.StatusOK {
		t.Errorf("the canyon example does not upload: %d %s", status, up)
	}
	for _, name := range []string{"nowhere", "..%2Fgo.mod", "cafe-screen"} {
		status, body := c.do("GET", "/api/examples/"+name, nil)
		want(t, status, body, http.StatusNotFound, "")
	}
}

func TestUI(t *testing.T) {
	files := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><title>echo-lab</title>")},
		"app.js":     {Data: []byte("console.log(1)")},
		"notes.txt":  {Data: []byte("not served")},
	}
	c := start(t, Config{UI: files})
	get := func(path string) (*http.Response, string) {
		t.Helper()
		resp, err := http.Get(c.base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var b bytes.Buffer
		_, _ = b.ReadFrom(resp.Body)
		return resp, b.String()
	}
	resp, body := get("/")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "<title>echo-lab") {
		t.Fatalf("/: %d %s", resp.StatusCode, body)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe") {
		t.Errorf("page CSP %q", csp)
	}
	if resp, _ := get("/app.js"); resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/javascript") {
		t.Errorf("app.js: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	for _, p := range []string{"/notes.txt", "/missing.js", "/api/nothing", "/api"} {
		if resp, body := get(p); resp.StatusCode != http.StatusNotFound || !strings.Contains(body, `"not_found"`) {
			t.Errorf("%s: %d %s", p, resp.StatusCode, body)
		}
	}
	// The API keeps its own, stricter policy.
	if resp, _ := get("/api/version"); resp.Header.Get("Content-Security-Policy") != "default-src 'none'; frame-ancestors 'none'" {
		t.Errorf("API CSP %q", resp.Header.Get("Content-Security-Policy"))
	}
	// Without a UI, / is an API 404.
	bare := start(t, Config{})
	r2, err := http.Get(bare.base + "/")
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	if r2.StatusCode != http.StatusNotFound {
		t.Errorf("/ without a UI: %d", r2.StatusCode)
	}
}

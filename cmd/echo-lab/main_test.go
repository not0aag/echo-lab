package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/not0aag/echo-lab/band"
	"github.com/not0aag/echo-lab/dsp"
	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/internal/server"
	"github.com/not0aag/echo-lab/scene"
	"github.com/not0aag/echo-lab/web"
)

const canyon = "../../examples/canyon.echo.json"

func cli(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(context.Background(), args, &out, &errOut)
	return code, out.String() + errOut.String()
}

func TestCommands(t *testing.T) {
	dir := t.TempDir()
	clap := filepath.Join(dir, "clap.wav")
	cases := []struct {
		args []string
		code int
		has  string
	}{
		{nil, 2, "usage"},
		{[]string{"help"}, 0, "impulse"},
		{[]string{"version"}, 0, "echo-lab dev"},
		{[]string{"nope"}, 2, "unknown command"},
		{[]string{"validate", canyon}, 0, "ok: 7 objects"},
		{[]string{"validate"}, 2, "want one scene file"},
		{[]string{"validate", "missing.json"}, 1, "open missing.json"},
		{[]string{"inspect", canyon}, 0, "glass"},
		{[]string{"paths", canyon, "-listener", "cafe"}, 0, "busker to cafe"},
		{[]string{"paths", "-listener", "nobody", canyon}, 1, `no listener "nobody"`},
		{[]string{"paths", canyon, "-search", "magic"}, 1, "unknown search"},
		{[]string{"paths", canyon, "-order", "12"}, 1, "max order"},
		{[]string{"paths", canyon, "-bogus"}, 2, "flag provided but not defined"},
		{[]string{"impulse", canyon}, 2, "-out is required"},
		{[]string{"signal", "-out", clap}, 0, "clap, 0.10 s"},
		{[]string{"signal", "-kind", "pink", "-out", clap + "x"}, 1, "unknown signal"},
		{[]string{"impulse", canyon, "-out", filepath.Join(dir, "ir.wav")}, 0, "at 48000 Hz"},
		{[]string{"render", canyon, "-in", clap, "-out", filepath.Join(dir, "wet.wav")}, 0, "wrote"},
		{[]string{"render", canyon, "-in", canyon, "-out", filepath.Join(dir, "x.wav")}, 1, "not a WAV file"},
		{[]string{"grid", canyon, "-step", "10", "-out", filepath.Join(dir, "g.json")}, 0, "18×13 cells"},
	}
	for _, c := range cases {
		code, out := cli(t, c.args...)
		if code != c.code || !strings.Contains(out, c.has) {
			t.Errorf("echo-lab %s: exit %d, want %d; output:\n%s", strings.Join(c.args, " "), code, c.code, out)
		}
	}

	// The written files read back.
	fh, err := os.Open(filepath.Join(dir, "ir.wav"))
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	a, err := dsp.ReadWAV(fh)
	if err != nil || a.Rate != 48000 || dsp.Peak(a.Channels[0]) == 0 {
		t.Errorf("impulse WAV: %v, %+v", err, a)
	}
	var g struct {
		NX, NY  int
		LevelDB []*float64 `json:"level_db"`
	}
	b, _ := os.ReadFile(filepath.Join(dir, "g.json"))
	if err := json.Unmarshal(b, &g); err != nil || len(g.LevelDB) != g.NX*g.NY {
		t.Errorf("grid JSON: %v, %d×%d with %d levels", err, g.NX, g.NY, len(g.LevelDB))
	}
}

func TestPathsJSON(t *testing.T) {
	code, out := cli(t, "paths", canyon, "-listener", "cafe", "-json")
	if code != 0 {
		t.Fatal(out)
	}
	var r struct {
		Bands []float64
		Paths []struct {
			Order int
			Via   []string
		}
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Paths) == 0 || r.Paths[0].Order != 0 || len(r.Paths[0].Via) != 0 {
		t.Errorf("first path should be the direct one: %+v", r.Paths)
	}
}

func TestGridCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	code := run(ctx, []string{"grid", canyon, "-step", "0.5", "-out", filepath.Join(t.TempDir(), "g.json")}, &out, &out)
	if code != 130 || !strings.Contains(out.String(), "interrupted") {
		t.Errorf("exit %d: %s", code, out.String())
	}
}

func TestExperimentCommands(t *testing.T) {
	dir := t.TempDir()
	exp := filepath.Join(dir, "e.json")
	clap := filepath.Join(dir, "clap.wav")
	example := "../../examples/cafe-screen.experiment.json"
	steps := []struct {
		args []string
		code int
		has  string
	}{
		{[]string{"experiment"}, 2, "new|run|check"},
		{[]string{"experiment", "new", canyon}, 2, "-out is required"},
		{[]string{"experiment", "new", canyon, "-source", "nobody", "-out", exp}, 1, `no source "nobody"`},
		{[]string{"experiment", "new", canyon, "-out", exp}, 0, "wrote"},
		{[]string{"experiment", "check", exp}, 1, "no saved results"},
		{[]string{"compare", exp}, 1, "one variant"},
		{[]string{"experiment", "run", exp}, 0, "as is  cafe"},
		{[]string{"experiment", "check", exp}, 0, "ok: reproduced"},
		{[]string{"compare", example, "-b", "nope"}, 1, `no variant "nope"`},
		{[]string{"compare", example, "-a", "glass screen", "-b", "glass screen"}, 1, "with itself"},
		{[]string{"compare", example, "-listen", "cafe"}, 2, "go together"},
		{[]string{"signal", "-out", clap}, 0, "clap"},
		{[]string{"compare", example, "-listen", "cafe", "-in", clap, "-out", filepath.Join(dir, "ab")}, 0, "both at the same gain"},
		{[]string{"compare", example}, 0, "only in A  direct"},
	}
	for _, s := range steps {
		code, out := cli(t, s.args...)
		if code != s.code || !strings.Contains(out, s.has) {
			t.Errorf("echo-lab %s: exit %d, want %d; output:\n%s", strings.Join(s.args, " "), code, s.code, out)
		}
	}

	// The A/B files keep the level difference: the screen makes B quieter.
	var rms [2]float64
	for k, name := range []string{"ab-a.wav", "ab-b.wav"} {
		fh, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		a, err := dsp.ReadWAV(fh)
		fh.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range a.Channels[0] {
			rms[k] += v * v
		}
	}
	if !(rms[1] < rms[0]/2) {
		t.Errorf("B should be well over 3 dB quieter than A: energies %v", rms)
	}

	code, out := cli(t, "compare", example, "-json")
	var c struct {
		Listeners []struct {
			ID    string
			OnlyA []struct{ Route string } `json:"only_in_a"`
		}
		Grid struct{ Cells, Quieter int }
	}
	if err := json.Unmarshal([]byte(out), &c); code != 0 || err != nil {
		t.Fatalf("exit %d, %v:\n%s", code, err, out)
	}
	if len(c.Listeners) != 2 || c.Listeners[0].OnlyA[0].Route != "direct" || c.Grid.Quieter == 0 {
		t.Errorf("unexpected comparison: %+v", c)
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestServe(t *testing.T) {
	if code, out := cli(t, "serve", "-addr", "0.0.0.0:8321"); code != 1 || !strings.Contains(out, "not a loopback address") {
		t.Errorf("serving on every interface: exit %d, %s", code, out)
	}
	if code, _ := cli(t, "serve", "extra"); code != 2 {
		t.Errorf("stray argument: exit %d", code)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var out lockedBuffer
	done := make(chan error, 1)
	cfg := server.Config{Logger: slog.New(slog.NewTextHandler(&out, nil)), UI: web.Files()}
	go func() { done <- serve(ctx, ln, cfg, &out) }()
	for path, want := range map[string]string{"/api/version": `"go":`, "/": "<title>echo-lab</title>", "/app.js": "", "/style.css": ".plan"} {
		resp, err := http.Get("http://" + ln.Addr().String() + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), want) {
			t.Errorf("%s: %s, %.80q", path, resp.Status, body)
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve returned %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("serve did not shut down")
	}
	log := out.String()
	for _, s := range []string{"listening on http://127.0.0.1:", "path=/api/version status=200", "shutting down"} {
		if !strings.Contains(log, s) {
			t.Errorf("output lacks %q:\n%s", s, log)
		}
	}
}

// TestSilentBandInJSON gives every surface a material that absorbs all of
// the 8 kHz band. Reflections then carry nothing in that band, a level of
// minus infinity, which JSON cannot hold; it must come out as the floor.
func TestSilentBandInJSON(t *testing.T) {
	sc, err := scene.Load(canyon)
	if err != nil {
		t.Fatal(err)
	}
	sc.Materials = map[string]scene.Material{"foam": {Absorption: band.Values{0, 0, 0, 0, 0, 0, 0, 1}, Source: "test"}}
	for i := range sc.Objects {
		sc.Objects[i].Material = "foam"
	}
	var b bytes.Buffer
	if err := scene.Encode(&b, sc); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "foam.echo.json")
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := cli(t, "paths", path, "-listener", "cafe", "-json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	var r struct {
		Paths []struct {
			Order   int
			LevelDB []float64 `json:"level_db"`
		}
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	reflected := 0
	for _, p := range r.Paths {
		if p.Order > 0 {
			reflected++
			if p.LevelDB[7] != band.FloorDB {
				t.Errorf("8 kHz level of a reflection is %v, want %v", p.LevelDB[7], band.FloorDB)
			}
		}
	}
	if reflected == 0 {
		t.Error("no reflections to check")
	}
}

func TestUsageGoesToStderr(t *testing.T) {
	for _, args := range [][]string{
		{"impulse", canyon},
		{"paths", canyon, "-order", "x"},
		{"experiment"},
		{"serve", "extra"},
		{},
	} {
		var out, errOut bytes.Buffer
		if code := run(context.Background(), args, &out, &errOut); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
		if out.Len() != 0 || errOut.Len() == 0 {
			t.Errorf("%q: %d bytes on stdout and %d on stderr; the usage belongs on stderr", args, out.Len(), errOut.Len())
		}
	}
}

func TestGridOfAnEmptyScene(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.echo.json")
	s := &scene.Scene{
		Sources:   []scene.Point{{ID: "s", Position: geom.V(0, 0, 1.5)}},
		Listeners: []scene.Point{{ID: "l", Position: geom.V(5, 0, 1.5)}},
	}
	var buf bytes.Buffer
	if err := scene.Encode(&buf, s); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := cli(t, "grid", path, "-margin", "10", "-out", filepath.Join(dir, "g.json")); code != 0 {
		t.Errorf("exit %d: %s", code, out)
	}
}

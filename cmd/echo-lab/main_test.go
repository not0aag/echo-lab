package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/not0aag/echo-lab/dsp"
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
	if code != 1 || !strings.Contains(out.String(), "context canceled") {
		t.Errorf("exit %d: %s", code, out.String())
	}
}

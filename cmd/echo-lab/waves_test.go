package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"image/gif"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWaves(t *testing.T) {
	dir := t.TempDir()
	traces, anim := filepath.Join(dir, "cafe.csv"), filepath.Join(dir, "waves.gif")
	code, out := cli(t, "waves", canyon, "-cell", "0.4", "-duration", "0.2", "-rays", "0", "-order", "3",
		"-csv", traces, "-gif", anim)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	for _, want := range []string{"slice at 1.50 m", "pulse at 29 Hz", "reflection paths", "the reflection paths miss"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	fh, err := os.Open(traces)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(fh).ReadAll()
	fh.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) < 100 || strings.Join(rows[0], ",") != "time_s,wave,rays" {
		t.Errorf("CSV has %d rows, header %v", len(rows), rows[0])
	}
	fh, err = os.Open(anim)
	if err != nil {
		t.Fatal(err)
	}
	g, err := gif.DecodeAll(fh)
	fh.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Image) < 50 || len(g.Image) > 70 {
		t.Errorf("%d frames, want about 60", len(g.Image))
	}

	if code, out := cli(t, "waves", canyon, "-listener", "nobody"); code != 1 || !strings.Contains(out, `no listener "nobody"`) {
		t.Errorf("unknown listener: exit %d: %s", code, out)
	}
	if code, out := cli(t, "waves", canyon, "-cell", "0"); code != 1 || !strings.Contains(out, "cell") {
		t.Errorf("zero cell: exit %d: %s", code, out)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var buf bytes.Buffer
	if code := run(ctx, []string{"waves", canyon, "-cell", "0.4"}, &buf, &buf); code != 1 || !strings.Contains(buf.String(), "context canceled") {
		t.Errorf("cancelled: exit %d: %s", code, buf.String())
	}
}

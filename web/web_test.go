package web

import (
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/not0aag/echo-lab/internal/colour"
)

// The server draws the level map and the page draws its legend, so the two
// must agree on the scale.
func TestScaleMatchesTheServer(t *testing.T) {
	src, err := os.ReadFile("src/plan.ts")
	if err != nil {
		t.Fatal(err)
	}
	stops := func(name string) []string {
		m := regexp.MustCompile(`export const ` + name + ` = \[([^\]]*)\]`).FindSubmatch(src)
		if m == nil {
			t.Fatalf("plan.ts has no %s", name)
		}
		var out []string
		for _, s := range strings.Split(string(m[1]), ",") {
			out = append(out, strings.Trim(strings.TrimSpace(s), `"`))
		}
		return out
	}
	for name, want := range map[string][]string{"SEQ_BLUE": colour.SeqBlue, "SEQ_DARK": colour.SeqDark} {
		if got := stops(name); strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%s is %v in plan.ts and %v in Go", name, got, want)
		}
	}
	for name, want := range map[string]float64{"LEVEL_LO": colour.LevelLo, "LEVEL_HI": colour.LevelHi} {
		m := regexp.MustCompile(`export const ` + name + ` = (-?[\d.]+);`).FindSubmatch(src)
		if m == nil {
			t.Fatalf("plan.ts has no %s", name)
		}
		if got, _ := strconv.ParseFloat(string(m[1]), 64); got != want {
			t.Errorf("%s is %v in plan.ts and %v in Go", name, got, want)
		}
	}
}

func TestBuiltPage(t *testing.T) {
	f := Files()
	page, err := fs.ReadFile(f, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`(?:src|href)="([^"]+)"`).FindAllSubmatch(page, -1) {
		if _, err := fs.Stat(f, string(m[1])); err != nil {
			t.Errorf("index.html refers to %s, which is not in dist", m[1])
		}
	}
	if regexp.MustCompile(`<script>|\sstyle="|\son[a-z]+="`).Match(page) {
		t.Error("index.html has inline script, style or handlers, which the page's policy blocks")
	}
}

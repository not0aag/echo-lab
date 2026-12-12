package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/not0aag/echo-lab/dsp"
	"github.com/not0aag/echo-lab/experiment"
	"github.com/not0aag/echo-lab/ir"
	"github.com/not0aag/echo-lab/sim"
)

func cmdExperiment(ctx context.Context, args []string, out io.Writer) error {
	subs := []command{
		{"new", "start an experiment from a scene", cmdExperimentNew},
		{"run", "run it and save the results in the file", cmdExperimentRun},
		{"check", "run it again and compare with the saved results", cmdExperimentCheck},
	}
	if len(args) > 0 {
		for _, c := range subs {
			if c.name == args[0] {
				return c.run(ctx, args[1:], out)
			}
		}
	}
	fmt.Fprintln(out, "usage: echo-lab experiment new|run|check [flags]")
	fmt.Fprintln(out)
	for _, c := range subs {
		fmt.Fprintf(out, "  %-6s %s\n", c.name, c.summary)
	}
	return errUsage
}

// oneFile parses flags around a single positional file argument.
func oneFile(fs *flag.FlagSet, args []string, what string) (string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if err == flag.ErrHelp {
				return "", err
			}
			return "", errUsage
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if len(pos) != 1 {
		fmt.Fprintf(fs.Output(), "%s: want one %s, got %d arguments\n", fs.Name(), what, len(pos))
		return "", errUsage
	}
	return pos[0], nil
}

func cmdExperimentNew(_ context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("experiment new", flag.ContinueOnError)
	fs.SetOutput(out)
	name := fs.String("name", "", "what the experiment is about")
	source := fs.String("source", "", "source ID (default: the scene's first)")
	step := fs.Float64("grid-step", 0, "also map the level on a grid this many metres apart (0: no grid)")
	dst := fs.String("out", "", "experiment file to write (required)")
	path, err := oneFile(fs, args, "scene file")
	if err != nil {
		return err
	}
	if *dst == "" {
		fmt.Fprintln(out, "experiment new: -out is required")
		return errUsage
	}
	s, m, err := load(path, out)
	if err != nil {
		return err
	}
	src, err := pick(s.Sources, *source, "source")
	if err != nil {
		return err
	}
	e := &experiment.Experiment{
		Name:     cmpOr(*name, s.Name),
		Scene:    s,
		Settings: experiment.DefaultSettings(src.ID),
		Variants: []experiment.Variant{{Name: "as is", Ops: []experiment.Op{}}},
	}
	if *step > 0 {
		b := m.Bounds
		e.Settings.Grid = &sim.Grid{Min: [2]float64{b.Min.X, b.Min.Y}, Max: [2]float64{b.Max.X, b.Max.Y}, Step: *step, Height: 1.5}
	}
	if err := e.Validate(); err != nil {
		return err
	}
	if err := saveExperiment(*dst, e); err != nil {
		return err
	}
	fmt.Fprintf(out, "wrote %s: add variants with ops, then run it\n", *dst)
	return nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// saveExperiment writes through a temporary file, so a failed write never
// leaves half an experiment where the old one was.
func saveExperiment(path string, e *experiment.Experiment) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".echo-experiment-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := experiment.Encode(tmp, e); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// CreateTemp makes the file private; give it the mode a new file
	// would have, or keep the old file's.
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func cmdExperimentRun(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("experiment run", flag.ContinueOnError)
	fs.SetOutput(out)
	dst := fs.String("out", "", "where to write the experiment with results (default: back to the same file)")
	path, err := oneFile(fs, args, "experiment file")
	if err != nil {
		return err
	}
	e, err := experiment.Load(path)
	if err != nil {
		return err
	}
	if _, err := experiment.Run(ctx, e, nil); err != nil {
		return err
	}
	target := cmpOr(*dst, path)
	if err := saveExperiment(target, e); err != nil {
		return err
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	for _, v := range e.Results.Variants {
		for _, l := range v.Listeners {
			fmt.Fprintf(w, "%s\t%s\t%d paths\t%s\n", v.Name, l.ID, l.Paths, fmtDB(l.OverallDB))
		}
		if g := v.Grid; g != nil {
			fmt.Fprintf(w, "%s\tgrid\t%d of %d cells reached\tmedian %s\n", v.Name, g.Reached, g.Cells, fmtDB(g.MedianDB))
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(out, "saved results in %s\n", target)
	return nil
}

func fmtDB(p *float64) string {
	if p == nil {
		return "silent"
	}
	return fmt.Sprintf("%.1f dB", *p)
}

func cmdExperimentCheck(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("experiment check", flag.ContinueOnError)
	fs.SetOutput(out)
	path, err := oneFile(fs, args, "experiment file")
	if err != nil {
		return err
	}
	e, err := experiment.Load(path)
	if err != nil {
		return err
	}
	r, err := experiment.Check(ctx, e)
	if err != nil {
		return err
	}
	if r.Then != r.Now {
		fmt.Fprintf(out, "saved by %s, checking with %s\n", engineName(r.Then), engineName(r.Now))
	}
	if !r.OK() {
		for _, p := range r.Problems {
			fmt.Fprintln(out, p)
		}
		return fmt.Errorf("%d differences from the saved results", len(r.Problems))
	}
	fmt.Fprintf(out, "ok: reproduced, largest level difference %.1e dB\n", r.WorstDB)
	return nil
}

func engineName(e experiment.Engine) string {
	s := "echo-lab " + e.Version
	if e.Revision != "" {
		s += " (" + e.Revision[:min(12, len(e.Revision))]
		if e.Modified {
			s += ", modified"
		}
		s += ")"
	}
	return s + " on " + e.Go
}

func cmdCompare(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	fs.SetOutput(out)
	nameA := fs.String("a", "", "first variant (default: the experiment's first)")
	nameB := fs.String("b", "", "second variant (default: the experiment's second)")
	asJSON := fs.Bool("json", false, "print JSON instead of text")
	listen := fs.String("listen", "", "listener to render A/B audio for (with -in and -out)")
	in := fs.String("in", "", "dry WAV recording for -listen")
	prefix := fs.String("out", "", "write PREFIX-a.wav and PREFIX-b.wav for -listen")
	path, err := oneFile(fs, args, "experiment file")
	if err != nil {
		return err
	}
	if set := btoi(*listen != "") + btoi(*in != "") + btoi(*prefix != ""); set != 0 && set != 3 {
		fmt.Fprintln(out, "compare: -listen, -in and -out go together")
		return errUsage
	}
	e, err := experiment.Load(path)
	if err != nil {
		return err
	}
	a, b, err := pickVariants(e, *nameA, *nameB)
	if err != nil {
		return err
	}
	// Simulate just the two variants being compared.
	pair := *e
	pair.Variants = []experiment.Variant{a, b}
	res, err := experiment.Simulate(ctx, &pair, nil)
	if err != nil {
		return err
	}
	c, err := experiment.Compare(res[0], res[1])
	if err != nil {
		return err
	}
	if *listen != "" {
		if err := renderAB(out, res[0], res[1], *listen, *in, *prefix); err != nil {
			return err
		}
	}
	if *asJSON {
		return writeComparisonJSON(out, c)
	}
	writeComparison(out, e, c)
	return nil
}

func pickVariants(e *experiment.Experiment, a, b string) (experiment.Variant, experiment.Variant, error) {
	var none experiment.Variant
	if a == "" && b == "" && len(e.Variants) < 2 {
		return none, none, fmt.Errorf("the experiment has one variant; add another to compare against")
	}
	get := func(name string, def int) (experiment.Variant, error) {
		if name == "" {
			return e.Variants[def], nil
		}
		if v, ok := e.Variant(name); ok {
			return v, nil
		}
		var names []string
		for _, v := range e.Variants {
			names = append(names, v.Name)
		}
		return none, fmt.Errorf("no variant %q (have %s)", name, strings.Join(names, ", "))
	}
	va, err := get(a, 0)
	if err != nil {
		return none, none, err
	}
	vb, err := get(b, min(1, len(e.Variants)-1))
	if err != nil {
		return none, none, err
	}
	if va.Name == vb.Name {
		return none, none, fmt.Errorf("comparing %q with itself", va.Name)
	}
	return va, vb, nil
}

func writeComparison(out io.Writer, e *experiment.Experiment, c *experiment.Comparison) {
	ops := func(o []string) string {
		if len(o) == 0 {
			return "no changes to the scene"
		}
		return strings.Join(o, "; ")
	}
	fmt.Fprintf(out, "A  %s: %s\n", c.A, ops(c.OpsA))
	fmt.Fprintf(out, "B  %s: %s\n", c.B, ops(c.OpsB))
	st := e.Settings
	fmt.Fprintf(out, "both: source %s, up to %d reflections and %d edges, %s search, %g °C, %g %% humidity\n\n",
		st.Source, st.Solver.MaxOrder, st.Solver.MaxDiffraction, st.Solver.Search, st.Air.TemperatureC, st.Air.RelativeHumidity)
	for _, l := range c.Listeners {
		moved := ""
		if l.Moved {
			moved = ", and B moves the listener"
		}
		fmt.Fprintf(out, "%s: %s in A, %s in B, %s%s\n", l.ID, dbOrSilent(l.OverallA), dbOrSilent(l.OverallB), change(l.Change()), moved)
		w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		for _, p := range l.Lost {
			fmt.Fprintf(w, "  only in A\t%s\t%.2f m\t%.1f dB\n", p.Route, p.LengthM, p.LevelDB)
		}
		for _, p := range l.New {
			fmt.Fprintf(w, "  only in B\t%s\t%.2f m\t%.1f dB\n", p.Route, p.LengthM, p.LevelDB)
		}
		for _, p := range l.Changed {
			fmt.Fprintf(w, "  changed\t%s\t%.2f m\t%.1f → %.1f dB\n", p.Route, p.LengthB, p.LevelA, p.LevelB)
		}
		if l.Same > 0 {
			fmt.Fprintf(w, "  unchanged\t%d more paths\t\t\n", l.Same)
		}
		w.Flush()
		fmt.Fprintln(out)
	}
	if g := c.Grid; g != nil {
		fmt.Fprintf(out, "grid of %d cells: %d quieter and %d louder by more than %g dB, %d about the same, %d reached only in B, %d only in A\n",
			g.Cells, g.Quieter, g.Louder, experiment.SameDB, g.Same, g.Gained, g.Lost)
	}
}

func dbOrSilent(v float64) string {
	if math.IsInf(v, -1) {
		return "silent"
	}
	return fmt.Sprintf("%.1f dB", v)
}

func change(d float64) string {
	switch {
	case math.IsNaN(d):
		return "silent in both"
	case math.IsInf(d, 1):
		return "heard only in B"
	case math.IsInf(d, -1):
		return "heard only in A"
	case d < 0:
		return fmt.Sprintf("%.1f dB quieter", -d)
	}
	return fmt.Sprintf("%.1f dB louder", d)
}

func writeComparisonJSON(out io.Writer, c *experiment.Comparison) error {
	type listener struct {
		ID       string                   `json:"id"`
		Moved    bool                     `json:"moved"`
		LevelA   []float64                `json:"level_a_db"`
		LevelB   []float64                `json:"level_b_db"`
		OverallA *float64                 `json:"overall_a_db"`
		OverallB *float64                 `json:"overall_b_db"`
		OnlyA    []experiment.PathSummary `json:"only_in_a"`
		OnlyB    []experiment.PathSummary `json:"only_in_b"`
		Changed  []experiment.PathChange  `json:"changed"`
		Same     int                      `json:"unchanged"`
	}
	finite := func(v float64) *float64 {
		if math.IsInf(v, 0) || math.IsNaN(v) {
			return nil
		}
		return &v
	}
	res := struct {
		A         string               `json:"a"`
		B         string               `json:"b"`
		ChangesA  []string             `json:"changes_a"`
		ChangesB  []string             `json:"changes_b"`
		Listeners []listener           `json:"listeners"`
		Grid      *experiment.GridDiff `json:"grid,omitempty"`
	}{A: c.A, B: c.B, ChangesA: c.OpsA, ChangesB: c.OpsB, Listeners: []listener{}, Grid: c.Grid}
	for _, l := range c.Listeners {
		res.Listeners = append(res.Listeners, listener{
			ID: l.ID, Moved: l.Moved, LevelA: l.LevelA, LevelB: l.LevelB,
			OverallA: finite(l.OverallA), OverallB: finite(l.OverallB),
			OnlyA: nonNil(l.Lost), OnlyB: nonNil(l.New), Changed: nonNil(l.Changed), Same: l.Same,
		})
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(res)
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// renderAB plays one dry recording through both variants at one listener.
// Both files get the same gain, so the level difference between them is
// the scene's and not the normaliser's.
func renderAB(out io.Writer, a, b *experiment.Outcome, listener, in, prefix string) error {
	fh, err := os.Open(in)
	if err != nil {
		return err
	}
	dry, err := dsp.ReadWAV(fh)
	fh.Close()
	if err != nil {
		return fmt.Errorf("%s: %w", in, err)
	}
	mono := make([]float64, dry.Frames())
	for _, c := range dry.Channels {
		for i, v := range c {
			mono[i] += v / float64(len(dry.Channels))
		}
	}
	var wet [2][]float64
	for k, o := range []*experiment.Outcome{a, b} {
		idx := -1
		for i, l := range o.Listeners {
			if l.ID == listener {
				idx = i
			}
		}
		if idx < 0 {
			return fmt.Errorf("listener %q is not in the experiment", listener)
		}
		if len(o.Paths[idx]) == 0 {
			wet[k] = make([]float64, len(mono))
			continue
		}
		opt := ir.DefaultOptions()
		opt.Rate = dry.Rate
		r, err := ir.Synthesize(o.Paths[idx], opt)
		if err != nil {
			return err
		}
		wet[k] = dsp.ConvolveOverlapAdd(mono, r.Samples, 1<<14)
	}
	gain := 1.0
	if p := max(dsp.Peak(wet[0]), dsp.Peak(wet[1])); p > 0.99 {
		gain = 0.99 / p
	}
	for k, suffix := range []string{"-a.wav", "-b.wav"} {
		for i := range wet[k] {
			wet[k][i] *= gain
		}
		if err := writeAudio(prefix+suffix, &dsp.Audio{Rate: dry.Rate, Channels: [][]float64{wet[k]}}, dsp.PCM16); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "wrote %s-a.wav and %s-b.wav for %s, both at the same gain", prefix, prefix, listener)
	if gain != 1 {
		fmt.Fprintf(out, " (turned down %.1f dB to avoid clipping)", -20*math.Log10(gain))
	}
	fmt.Fprintln(out)
	return nil
}

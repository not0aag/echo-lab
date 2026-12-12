// Command echo-lab simulates how sound travels through a scene of
// buildings, walls and ground.
//
//	echo-lab validate  SCENE            check a scene file
//	echo-lab inspect   SCENE            summarise what the solver will see
//	echo-lab paths     SCENE            list the paths from a source to a listener
//	echo-lab impulse   SCENE -out F     write the impulse response as WAV
//	echo-lab render    SCENE -in -out   play a dry recording through the scene
//	echo-lab grid      SCENE -out F     map the level over an area (JSON)
//	echo-lab signal    -out F           write a synthetic clap or sweep
//	echo-lab experiment new|run|check   save a study and reproduce it
//	echo-lab compare   EXPERIMENT       what changed between two variants
//
// Run a command with -h for its flags.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/not0aag/echo-lab/acoustics"
	"github.com/not0aag/echo-lab/band"
	"github.com/not0aag/echo-lab/dsp"
	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/ir"
	"github.com/not0aag/echo-lab/scene"
	"github.com/not0aag/echo-lab/sim"
)

// version is set by the release build.
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

// errUsage means the message has been printed and the exit code is 2.
var errUsage = errors.New("usage")

type command struct {
	name, summary string
	run           func(ctx context.Context, args []string, out io.Writer) error
}

func commands() []command {
	return []command{
		{"validate", "check a scene file", cmdValidate},
		{"inspect", "summarise what the solver will see", cmdInspect},
		{"paths", "list the paths from a source to a listener", cmdPaths},
		{"impulse", "write the impulse response as a WAV file", cmdImpulse},
		{"render", "play a dry recording through the scene", cmdRender},
		{"grid", "map the level over an area", cmdGrid},
		{"signal", "write a synthetic clap or sweep", cmdSignal},
		{"experiment", "save a study so it can be run again (new, run, check)", cmdExperiment},
		{"compare", "compare two variants of an experiment", cmdCompare},
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	usage := func() {
		fmt.Fprintln(stderr, "usage: echo-lab COMMAND [flags]")
		fmt.Fprintln(stderr)
		for _, c := range commands() {
			fmt.Fprintf(stderr, "  %-11s %s\n", c.name, c.summary)
		}
		fmt.Fprintln(stderr, "\nRun echo-lab COMMAND -h for a command's flags.")
	}
	if len(args) == 0 {
		usage()
		return 2
	}
	switch args[0] {
	case "-h", "-help", "--help", "help":
		usage()
		return 0
	case "version", "-version", "--version":
		fmt.Fprintln(stdout, "echo-lab", version)
		return 0
	}
	for _, c := range commands() {
		if c.name != args[0] {
			continue
		}
		err := c.run(ctx, args[1:], stdout)
		switch {
		case err == nil:
			return 0
		case errors.Is(err, flag.ErrHelp):
			return 0
		case errors.Is(err, errUsage):
			return 2
		default:
			fmt.Fprintf(stderr, "echo-lab %s: %v\n", c.name, err)
			return 1
		}
	}
	fmt.Fprintf(stderr, "echo-lab: unknown command %q\n\n", args[0])
	usage()
	return 2
}

// flags is a FlagSet that takes the scene file as its one positional
// argument, before or after the flags.
type flags struct {
	*flag.FlagSet
	order     int
	length    float64
	search    string
	rays      int
	tempC, rh float64
	source    string
	listener  string

	diffraction int
	scenePath   string
	wantsScene  bool
}

func newFlags(name string, out io.Writer, wantsScene, solver bool) *flags {
	f := &flags{FlagSet: flag.NewFlagSet(name, flag.ContinueOnError), wantsScene: wantsScene}
	f.SetOutput(out)
	if solver {
		d := acoustics.DefaultOptions()
		f.IntVar(&f.order, "order", d.MaxOrder, "most reflections per path")
		f.Float64Var(&f.length, "max-length", d.MaxLength, "longest path in metres")
		f.StringVar(&f.search, "search", "guided", "how to find reflections: guided or exhaustive")
		f.IntVar(&f.rays, "rays", d.Rays, "rays traced by the guided search")
		f.IntVar(&f.diffraction, "diffraction", d.MaxDiffraction, "most edges a path may bend round when the direct line is blocked (0 to 2)")
		f.Float64Var(&f.tempC, "temp", d.Atmosphere.TemperatureC, "air temperature in °C")
		f.Float64Var(&f.rh, "humidity", d.Atmosphere.RelativeHumidity, "relative humidity in %")
		f.StringVar(&f.source, "source", "", "source ID (default: the scene's first)")
	}
	return f
}

func (f *flags) parse(args []string) error {
	var pos []string
	for {
		if err := f.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return err
			}
			return errUsage
		}
		if f.NArg() == 0 {
			break
		}
		pos = append(pos, f.Arg(0))
		args = f.Args()[1:]
	}
	if !f.wantsScene {
		if len(pos) > 0 {
			fmt.Fprintf(f.Output(), "%s: unexpected argument %q\n", f.Name(), pos[0])
			return errUsage
		}
		return nil
	}
	if len(pos) != 1 {
		fmt.Fprintf(f.Output(), "%s: want one scene file, got %d arguments\n", f.Name(), len(pos))
		f.Usage()
		return errUsage
	}
	f.scenePath = pos[0]
	return nil
}

func (f *flags) options() (acoustics.Options, error) {
	o := acoustics.DefaultOptions()
	o.MaxOrder, o.MaxLength, o.Rays, o.MaxDiffraction = f.order, f.length, f.rays, f.diffraction
	o.Atmosphere.TemperatureC, o.Atmosphere.RelativeHumidity = f.tempC, f.rh
	switch f.search {
	case "guided":
		o.Search = acoustics.Guided
	case "exhaustive":
		o.Search = acoustics.Exhaustive
	default:
		return o, fmt.Errorf("unknown search %q (want guided or exhaustive)", f.search)
	}
	return o, o.Validate()
}

// load reads and compiles a scene, printing warnings and failing on
// errors.
func load(path string, out io.Writer) (*scene.Scene, *scene.Model, error) {
	s, err := scene.Load(path)
	if err != nil {
		return nil, nil, err
	}
	m, diags := scene.Compile(s)
	bad := 0
	for _, d := range diags {
		if d.Severity == scene.Error {
			bad++
		}
	}
	if bad > 0 {
		for _, d := range diags {
			fmt.Fprintln(out, d)
		}
		return nil, nil, fmt.Errorf("%d errors in %s", bad, path)
	}
	return s, m, nil
}

func pick(points []scene.Point, id, what string) (scene.Point, error) {
	if len(points) == 0 {
		return scene.Point{}, fmt.Errorf("the scene has no %ss", what)
	}
	if id == "" {
		return points[0], nil
	}
	var ids []string
	for _, p := range points {
		if p.ID == id {
			return p, nil
		}
		ids = append(ids, p.ID)
	}
	return scene.Point{}, fmt.Errorf("no %s %q (have %s)", what, id, strings.Join(ids, ", "))
}

func cmdValidate(_ context.Context, args []string, out io.Writer) error {
	f := newFlags("validate", out, true, false)
	if err := f.parse(args); err != nil {
		return err
	}
	s, err := scene.Load(f.scenePath)
	if err != nil {
		return err
	}
	m, diags := scene.Compile(s)
	errs := 0
	for _, d := range diags {
		fmt.Fprintln(out, d)
		if d.Severity == scene.Error {
			errs++
		}
	}
	if errs > 0 {
		return fmt.Errorf("%d errors, %d warnings", errs, len(diags)-errs)
	}
	fmt.Fprintf(out, "ok: %d objects, %d surfaces, %d triangles, %d warnings\n",
		len(s.Objects), len(m.Surfaces), len(m.Tris), len(diags))
	return nil
}

func cmdInspect(_ context.Context, args []string, out io.Writer) error {
	f := newFlags("inspect", out, true, false)
	if err := f.parse(args); err != nil {
		return err
	}
	s, m, err := load(f.scenePath, out)
	if err != nil {
		return err
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintf(w, "scene\t%s\n", s.Name)
	fmt.Fprintf(w, "objects\t%d\n", len(s.Objects))
	fmt.Fprintf(w, "surfaces\t%d\n", len(m.Surfaces))
	fmt.Fprintf(w, "edges\t%d that sound can bend round\n", len(m.Edges))
	fmt.Fprintf(w, "triangles\t%d\n", len(m.Tris))
	b := m.Bounds
	fmt.Fprintf(w, "extent\t%.1f × %.1f × %.1f m\n", b.Max.X-b.Min.X, b.Max.Y-b.Min.Y, b.Max.Z-b.Min.Z)
	for _, p := range s.Sources {
		fmt.Fprintf(w, "source\t%s at %s\n", p.ID, fmtVec(p.Position))
	}
	for _, p := range s.Listeners {
		fmt.Fprintf(w, "listener\t%s at %s\n", p.ID, fmtVec(p.Position))
	}
	area := map[string]float64{}
	for _, sf := range m.Surfaces {
		area[sf.Material] += sf.Area
	}
	for _, name := range sortedKeys(area) {
		fmt.Fprintf(w, "material\t%s, %.0f m²\n", name, area[name])
	}
	return w.Flush()
}

func cmdPaths(_ context.Context, args []string, out io.Writer) error {
	f := newFlags("paths", out, true, true)
	f.StringVar(&f.listener, "listener", "", "listener ID (default: the scene's first)")
	asJSON := f.Bool("json", false, "print JSON instead of a table")
	if err := f.parse(args); err != nil {
		return err
	}
	s, m, err := load(f.scenePath, out)
	if err != nil {
		return err
	}
	sv, src, rcv, err := setup(f, s, m)
	if err != nil {
		return err
	}
	paths := sv.Paths(sv.Candidates(src.Position), rcv.Position)
	if *asJSON {
		return writePathsJSON(out, m, paths)
	}
	fmt.Fprintf(out, "%d paths from %s to %s\n\n", len(paths), src.ID, rcv.ID)
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(w, "order\tdelay ms\tlength m\t125 Hz dB\t1 kHz dB\t4 kHz dB\tvia\t")
	for _, p := range paths {
		l := p.Level()
		fmt.Fprintf(w, "%d\t%.2f\t%.2f\t%.1f\t%.1f\t%.1f\t%s\t\n",
			p.Order(), p.Delay*1e3, p.Length, l[1], l[4], l[6], via(m, p))
	}
	return w.Flush()
}

func via(m *scene.Model, p acoustics.Path) string {
	if p.Diffractions() > 0 {
		return "round " + strings.Join(edgeNames(m, p), " → ")
	}
	if p.Order() == 0 {
		return "direct"
	}
	var parts []string
	for _, i := range p.Surfaces {
		parts = append(parts, m.Surfaces[i].Object)
	}
	return strings.Join(parts, " → ")
}

func edgeNames(m *scene.Model, p acoustics.Path) []string {
	out := []string{}
	for _, i := range p.Edges {
		e := m.Edges[i]
		out = append(out, e.Object+" "+e.Label)
	}
	return out
}

type jsonPath struct {
	Order   int         `json:"order"`
	DelayMS float64     `json:"delay_ms"`
	Length  float64     `json:"length_m"`
	LevelDB []float64   `json:"level_db"`
	Via     []string    `json:"via"`
	Edges   []string    `json:"edges"`
	Points  []geom.Vec3 `json:"points"`
}

func writePathsJSON(out io.Writer, m *scene.Model, paths []acoustics.Path) error {
	res := struct {
		Bands []float64  `json:"bands_hz"`
		Paths []jsonPath `json:"paths"`
	}{Bands: band.Centers[:], Paths: []jsonPath{}}
	for _, p := range paths {
		l := p.Level()
		jp := jsonPath{Order: p.Order(), DelayMS: p.Delay * 1e3, Length: p.Length, LevelDB: l[:], Points: p.Points, Via: []string{}, Edges: edgeNames(m, p)}
		for _, i := range p.Surfaces {
			jp.Via = append(jp.Via, m.Surfaces[i].Object)
		}
		res.Paths = append(res.Paths, jp)
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(res)
}

func setup(f *flags, s *scene.Scene, m *scene.Model) (*acoustics.Solver, scene.Point, scene.Point, error) {
	var src, rcv scene.Point
	o, err := f.options()
	if err != nil {
		return nil, src, rcv, err
	}
	if src, err = pick(s.Sources, f.source, "source"); err != nil {
		return nil, src, rcv, err
	}
	if f.Lookup("listener") != nil {
		if rcv, err = pick(s.Listeners, f.listener, "listener"); err != nil {
			return nil, src, rcv, err
		}
	}
	sv, err := acoustics.NewSolver(m, o)
	return sv, src, rcv, err
}

func impulse(f *flags, rate int, out io.Writer) (*ir.Response, error) {
	s, m, err := load(f.scenePath, out)
	if err != nil {
		return nil, err
	}
	sv, src, rcv, err := setup(f, s, m)
	if err != nil {
		return nil, err
	}
	paths := sv.Paths(sv.Candidates(src.Position), rcv.Position)
	if len(paths) == 0 {
		return nil, fmt.Errorf("no sound reaches %s from %s with these settings", rcv.ID, src.ID)
	}
	o := ir.DefaultOptions()
	o.Rate = rate
	return ir.Synthesize(paths, o)
}

func writeAudio(path string, a *dsp.Audio, format dsp.SampleFormat) (err error) {
	fh, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := fh.Close(); err == nil {
			err = cerr
		}
	}()
	return dsp.WriteWAV(fh, a, format)
}

func cmdImpulse(_ context.Context, args []string, out io.Writer) error {
	f := newFlags("impulse", out, true, true)
	f.StringVar(&f.listener, "listener", "", "listener ID (default: the scene's first)")
	dst := f.String("out", "", "WAV file to write (required)")
	rate := f.Int("rate", 48000, "sample rate in Hz")
	if err := f.parse(args); err != nil {
		return err
	}
	if *dst == "" {
		fmt.Fprintln(out, "impulse: -out is required")
		return errUsage
	}
	r, err := impulse(f, *rate, out)
	if err != nil {
		return err
	}
	// Float WAV keeps the real level, which can exceed 1 near the source.
	if err := writeAudio(*dst, &dsp.Audio{Rate: r.Rate, Channels: [][]float64{r.Samples}}, dsp.Float32); err != nil {
		return err
	}
	fmt.Fprintf(out, "wrote %s: %.3f s at %d Hz, peak %.3f\n", *dst, float64(len(r.Samples))/float64(r.Rate), r.Rate, dsp.Peak(r.Samples))
	return nil
}

func cmdRender(_ context.Context, args []string, out io.Writer) error {
	f := newFlags("render", out, true, true)
	f.StringVar(&f.listener, "listener", "", "listener ID (default: the scene's first)")
	in := f.String("in", "", "dry WAV recording (required)")
	dst := f.String("out", "", "WAV file to write (required)")
	if err := f.parse(args); err != nil {
		return err
	}
	if *in == "" || *dst == "" {
		fmt.Fprintln(out, "render: -in and -out are required")
		return errUsage
	}
	fh, err := os.Open(*in)
	if err != nil {
		return err
	}
	dry, err := dsp.ReadWAV(fh)
	fh.Close()
	if err != nil {
		return fmt.Errorf("%s: %w", *in, err)
	}
	r, err := impulse(f, dry.Rate, out)
	if err != nil {
		return err
	}
	// Mix the recording to mono; the scene has one listener position, not
	// two ears.
	mono := make([]float64, dry.Frames())
	for _, c := range dry.Channels {
		for i, v := range c {
			mono[i] += v / float64(len(dry.Channels))
		}
	}
	wet := dsp.ConvolveOverlapAdd(mono, r.Samples, 1<<14)
	gain := 1.0
	if p := dsp.Peak(wet); p > 0.99 {
		gain = 0.99 / p
		for i := range wet {
			wet[i] *= gain
		}
	}
	if err := writeAudio(*dst, &dsp.Audio{Rate: dry.Rate, Channels: [][]float64{wet}}, dsp.PCM16); err != nil {
		return err
	}
	fmt.Fprintf(out, "wrote %s: %.2f s", *dst, float64(len(wet))/float64(dry.Rate))
	if gain != 1 {
		fmt.Fprintf(out, ", turned down %.1f dB to avoid clipping", -20*math.Log10(gain))
	}
	fmt.Fprintln(out)
	return nil
}

func cmdGrid(ctx context.Context, args []string, out io.Writer) error {
	f := newFlags("grid", out, true, true)
	dst := f.String("out", "", "JSON file to write (required)")
	step := f.Float64("step", 2, "grid spacing in metres")
	height := f.Float64("height", 1.5, "listener height in metres")
	margin := f.Float64("margin", 0, "extend the grid past the scene's extent by this many metres")
	workers := f.Int("workers", 0, "goroutines to use (default: one per CPU)")
	if err := f.parse(args); err != nil {
		return err
	}
	if *dst == "" {
		fmt.Fprintln(out, "grid: -out is required")
		return errUsage
	}
	s, m, err := load(f.scenePath, out)
	if err != nil {
		return err
	}
	sv, src, _, err := setup(f, s, m)
	if err != nil {
		return err
	}
	b := m.Bounds
	g := sim.Grid{
		Min:    [2]float64{b.Min.X - *margin, b.Min.Y - *margin},
		Max:    [2]float64{b.Max.X + *margin, b.Max.Y + *margin},
		Step:   *step,
		Height: *height,
	}
	start := time.Now()
	field, err := sim.Run(ctx, sv, src.Position, g, *workers, nil)
	if err != nil {
		return err
	}
	if err := writeFieldJSON(*dst, field, src); err != nil {
		return err
	}
	fmt.Fprintf(out, "wrote %s: %d×%d cells in %v\n", *dst, field.NX, field.NY, time.Since(start).Round(time.Millisecond))
	return nil
}

// writeFieldJSON stores levels in dB with null where nothing arrives.
func writeFieldJSON(path string, fl *sim.Field, src scene.Point) (err error) {
	type out struct {
		Source  string     `json:"source"`
		Min     [2]float64 `json:"min"`
		Step    float64    `json:"step"`
		Height  float64    `json:"height"`
		NX      int        `json:"nx"`
		NY      int        `json:"ny"`
		LevelDB []*float64 `json:"level_db"`
		Direct  []bool     `json:"direct"`
	}
	o := out{Source: src.ID, Min: fl.Grid.Min, Step: fl.Grid.Step, Height: fl.Grid.Height, NX: fl.NX, NY: fl.NY}
	for _, c := range fl.Cells {
		var p *float64
		if l := c.Level(); !math.IsInf(l, 0) && !math.IsNaN(l) {
			r := math.Round(l*100) / 100
			p = &r
		}
		o.LevelDB = append(o.LevelDB, p)
		o.Direct = append(o.Direct, c.Direct)
	}
	fh, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := fh.Close(); err == nil {
			err = cerr
		}
	}()
	return json.NewEncoder(fh).Encode(o)
}

func cmdSignal(_ context.Context, args []string, out io.Writer) error {
	f := newFlags("signal", out, false, false)
	kind := f.String("kind", "clap", "clap or sweep")
	dst := f.String("out", "", "WAV file to write (required)")
	rate := f.Int("rate", 48000, "sample rate in Hz")
	if err := f.parse(args); err != nil {
		return err
	}
	if *dst == "" {
		fmt.Fprintln(out, "signal: -out is required")
		return errUsage
	}
	if *rate < 8000 || *rate > 192000 {
		return fmt.Errorf("sample rate %d is outside 8 to 192 kHz", *rate)
	}
	var x []float64
	switch *kind {
	case "clap":
		x = dsp.Clap(*rate)
	case "sweep":
		x = dsp.Sweep(*rate, 50, min(16000, 0.45*float64(*rate)), 3)
	default:
		return fmt.Errorf("unknown signal %q (want clap or sweep)", *kind)
	}
	if err := writeAudio(*dst, &dsp.Audio{Rate: *rate, Channels: [][]float64{x}}, dsp.PCM16); err != nil {
		return err
	}
	fmt.Fprintf(out, "wrote %s: %s, %.2f s\n", *dst, *kind, float64(len(x))/float64(*rate))
	return nil
}

func fmtVec(v geom.Vec3) string { return fmt.Sprintf("(%.1f, %.1f, %.1f)", v.X, v.Y, v.Z) }

func sortedKeys[V any](m map[string]V) []string {
	var k []string
	for s := range m {
		k = append(k, s)
	}
	slices.Sort(k)
	return k
}

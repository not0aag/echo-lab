package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/not0aag/echo-lab/acoustics"
	"github.com/not0aag/echo-lab/experiment"
	"github.com/not0aag/echo-lab/internal/colour"
	"github.com/not0aag/echo-lab/internal/report"
	"github.com/not0aag/echo-lab/sim"
)

// maxVariants caps the variants an experiment job may simulate.
const maxVariants = 16

// jobRequest is the body of POST /api/jobs. Which fields apply depends on
// Kind:
//
//	grid        scene, source, solver, air, grid
//	experiment  experiment
//	compare     experiment, a, b
//
// Key is optional for every kind: a new job replaces any unfinished job
// with the same key.
type jobRequest struct {
	Kind string `json:"kind"`
	Key  string `json:"key"`

	Scene string `json:"scene"`
	solve
	Grid *gridRequest `json:"grid"`

	Experiment json.RawMessage `json:"experiment"`
	A          string          `json:"a"`
	B          string          `json:"b"`
}

// gridRequest is a grid over the scene. Min and Max default to the
// scene's extent, grown by Margin on every side.
type gridRequest struct {
	Min    *[2]float64 `json:"min"`
	Max    *[2]float64 `json:"max"`
	Margin float64     `json:"margin_m"`
	Step   float64     `json:"step"`
	Height float64     `json:"height_m"`
}

// keyPattern keeps keys short and printable; they are echoed back in
// statuses.
var keyPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{0,64}$`)

func (s *Server) submit(w http.ResponseWriter, r *http.Request) {
	req := jobRequest{solve: defaultSolve()}
	if !decode(w, r, experimentBytes, &req) {
		return
	}
	if !keyPattern.MatchString(req.Key) {
		fail(w, http.StatusBadRequest, "bad_key", "a key is up to 64 letters, digits, dots, colons, dashes or underscores")
		return
	}
	var (
		run work
		err error
	)
	switch req.Kind {
	case "grid":
		run, err = s.gridJob(&req)
	case "experiment", "compare":
		run, err = s.experimentJob(&req)
	default:
		err = fmt.Errorf("kind %q is not grid, experiment or compare", req.Kind)
	}
	if err != nil {
		var nf notFound
		if errors.As(err, &nf) {
			fail(w, http.StatusNotFound, "no_scene", "%v", err)
			return
		}
		fail(w, http.StatusBadRequest, "bad_job", "%v", err)
		return
	}
	j, err := s.jobs.submit(req.Kind, req.Key, run)
	switch {
	case errors.Is(err, errBusy):
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusTooManyRequests, "busy", "%v", err)
		return
	case errors.Is(err, errClosed):
		fail(w, http.StatusServiceUnavailable, "closing", "%v", err)
		return
	}
	st, _ := j.status()
	w.Header().Set("Location", "/api/jobs/"+st.ID)
	writeJSON(w, http.StatusAccepted, st)
}

type notFound struct{ id string }

func (e notFound) Error() string {
	return fmt.Sprintf("no scene %q; upload it to /api/scenes first", e.id)
}

// unused returns an error naming the first field set that kind does not
// take, so a misplaced field is reported instead of ignored.
func unused(kind string, fields map[string]bool) error {
	for _, name := range []string{"scene", "source", "grid", "experiment", "a", "b"} {
		if fields[name] {
			return fmt.Errorf("a %s job does not take %q", kind, name)
		}
	}
	return nil
}

func (s *Server) gridJob(req *jobRequest) (work, error) {
	if err := unused("grid", map[string]bool{"experiment": len(req.Experiment) > 0, "a": req.A != "", "b": req.B != ""}); err != nil {
		return nil, err
	}
	st, ok := s.scenes.get(req.Scene)
	if !ok {
		return nil, notFound{req.Scene}
	}
	o, err := s.options(experiment.Settings{Solver: req.Solver, Air: req.Air})
	if err != nil {
		return nil, err
	}
	src, err := pick(st.scene.Sources, req.Source, "source")
	if err != nil {
		return nil, err
	}
	if req.Grid == nil {
		return nil, errors.New("a grid job needs a grid, at least {\"step\": 1}")
	}
	gr := *req.Grid
	b := st.model.Bounds
	g := sim.Grid{
		Min:    [2]float64{b.Min.X - gr.Margin, b.Min.Y - gr.Margin},
		Max:    [2]float64{b.Max.X + gr.Margin, b.Max.Y + gr.Margin},
		Step:   gr.Step,
		Height: gr.Height,
	}
	if gr.Min != nil {
		g.Min = *gr.Min
	}
	if gr.Max != nil {
		g.Max = *gr.Max
	}
	if gr.Height == 0 {
		g.Height = 1.5
	}
	if err := s.checkGrid(g); err != nil {
		return nil, err
	}
	return func(ctx context.Context, progress progressFunc) (output, error) {
		progress("solver", 0, 0)
		sv, err := acoustics.NewSolver(st.model, o)
		if err != nil {
			return output{}, err
		}
		f, err := sim.Run(ctx, sv, src.Position, g, 0, func(done, total int) { progress("grid", done, total) })
		if err != nil {
			return output{}, err
		}
		out, err := jsonOutput(report.Grid(f, src.ID), "")
		out.field = f
		return out, err
	}, nil
}

func (s *Server) checkGrid(g sim.Grid) error {
	if err := g.Validate(); err != nil {
		return err
	}
	if nx, ny := g.Dims(); nx*ny > s.cfg.MaxCells {
		return fmt.Errorf("a %d×%d grid is over this server's limit of %d cells; use a larger step", nx, ny, s.cfg.MaxCells)
	}
	return nil
}

func (s *Server) experimentJob(req *jobRequest) (work, error) {
	fields := map[string]bool{"scene": req.Scene != "", "source": req.Source != "", "grid": req.Grid != nil}
	if req.Kind == "experiment" {
		fields["a"], fields["b"] = req.A != "", req.B != ""
	}
	if err := unused(req.Kind, fields); err != nil {
		return nil, err
	}
	if req.Solver != defaultSolve().Solver || req.Air != defaultSolve().Air {
		return nil, fmt.Errorf("a %s job takes its solver and air settings from the experiment", req.Kind)
	}
	if len(req.Experiment) == 0 {
		return nil, fmt.Errorf("a %s job needs an experiment", req.Kind)
	}
	e, err := experiment.Decode(bytes.NewReader(req.Experiment))
	if err != nil {
		return nil, err
	}
	if len(e.Variants) > maxVariants {
		return nil, fmt.Errorf("%d variants is over this server's limit of %d", len(e.Variants), maxVariants)
	}
	if _, err := s.options(e.Settings); err != nil {
		return nil, err
	}
	if e.Settings.Grid != nil {
		if err := s.checkGrid(*e.Settings.Grid); err != nil {
			return nil, err
		}
	}
	if req.Kind == "compare" {
		if _, _, err := e.Pair(req.A, req.B); err != nil {
			return nil, err
		}
		return func(ctx context.Context, progress progressFunc) (output, error) {
			c, _, err := experiment.Comparing(ctx, e, req.A, req.B, variantProgress(progress))
			if err != nil {
				return output{}, err
			}
			return jsonOutput(report.Compare(c), "")
		}, nil
	}
	return func(ctx context.Context, progress progressFunc) (output, error) {
		if _, err := experiment.Run(ctx, e, variantProgress(progress)); err != nil {
			return output{}, err
		}
		var buf bytes.Buffer
		if err := experiment.Encode(&buf, e); err != nil {
			return output{}, err
		}
		return output{body: buf.Bytes(), contentType: "application/json", filename: fileName(e.Name) + ".experiment.json"}, nil
	}, nil
}

func variantProgress(p progressFunc) experiment.Progress {
	return func(variant string, done, total int) { p(variant, done, total) }
}

func jsonOutput(v any, filename string) (output, error) {
	b, err := json.Marshal(v)
	return output{body: b, contentType: "application/json", filename: filename}, err
}

// fileName turns an experiment's name into a safe file name.
func fileName(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 48 {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "experiment"
	}
	return out
}

func (s *Server) listJobs(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.jobs.list())
}

func (s *Server) job(w http.ResponseWriter, r *http.Request) (*job, bool) {
	j, ok := s.jobs.get(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusNotFound, "no_job", "no job %q", r.PathValue("id"))
	}
	return j, ok
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	if j, ok := s.job(w, r); ok {
		st, _ := j.status()
		writeJSON(w, http.StatusOK, st)
	}
}

// cancelJob stops a job and returns its status. Cancelling a finished job
// changes nothing.
func (s *Server) cancelJob(w http.ResponseWriter, r *http.Request) {
	j, ok := s.job(w, r)
	if !ok {
		return
	}
	if st, _ := j.status(); !st.State.final() {
		s.jobs.stop(j, errCanceled)
	}
	st, _ := j.status()
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) result(w http.ResponseWriter, r *http.Request) {
	j, ok := s.job(w, r)
	if !ok {
		return
	}
	st, _ := j.status()
	switch st.State {
	case Done:
	case Failed:
		fail(w, http.StatusConflict, "failed", "the job failed: %s", st.Error)
		return
	case Cancelled:
		fail(w, http.StatusConflict, "cancelled", "the job was cancelled: %s", st.Error)
		return
	default:
		fail(w, http.StatusConflict, "not_ready", "the job is %s", st.State)
		return
	}
	j.mu.Lock()
	out := j.out
	j.mu.Unlock()
	w.Header().Set("Content-Type", out.contentType)
	if out.filename != "" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+out.filename+`"`)
	}
	_, _ = w.Write(out.body)
}

// keepAlive is how often an idle event stream gets a comment line, so
// proxies and browsers do not give up on it.
var keepAlive = 15 * time.Second

// events streams a job's status as server-sent events until the job
// finishes, the client goes away or the server shuts down. Each event is
// the whole status, so a client that misses some only skips ahead. The
// last event is named after the final state (done, failed or cancelled)
// so a client knows to close the stream instead of reconnecting.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	j, ok := s.job(w, r)
	if !ok {
		return
	}
	rc := http.NewResponseController(w)
	// The server's write timeout is meant for ordinary responses; this one
	// lasts as long as the job, so each write gets its own deadline.
	_ = rc.SetWriteDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	send := func(format string, args ...any) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send("retry: 2000\n\n") {
		return
	}
	tick := time.NewTicker(keepAlive)
	defer tick.Stop()
	var last uint64
	for first := true; ; first = false {
		st, changed := j.status()
		if first || st.Seq != last {
			last = st.Seq
			name := "progress"
			if st.State.final() {
				name = string(st.State)
			}
			b, _ := json.Marshal(st)
			if !send("id: %d\nevent: %s\ndata: %s\n\n", st.Seq, name, b) || st.State.final() {
				return
			}
		}
		select {
		case <-changed:
		case <-tick.C:
			if !send(": still here\n\n") {
				return
			}
		case <-r.Context().Done():
			return
		case <-s.jobs.quit:
			return
		}
	}
}

// levelMap draws a finished grid job as a PNG, one pixel per cell, north
// up, on the same colour scale as the figures in the docs. Cells no path
// reaches are transparent, so the page can draw its own pattern there.
func (s *Server) levelMap(w http.ResponseWriter, r *http.Request) {
	j, ok := s.job(w, r)
	if !ok {
		return
	}
	if st, _ := j.status(); st.State != Done {
		fail(w, http.StatusConflict, "not_ready", "the job is %s", st.State)
		return
	}
	j.mu.Lock()
	f := j.out.field
	j.mu.Unlock()
	if f == nil {
		fail(w, http.StatusNotFound, "no_map", "only grid jobs have a level map")
		return
	}
	q := r.URL.Query()
	stops := colour.SeqBlue
	switch q.Get("theme") {
	case "", "light":
	case "dark":
		stops = colour.SeqDark
	default:
		fail(w, http.StatusBadRequest, "bad_theme", "theme %q is not light or dark", q.Get("theme"))
		return
	}
	lo, hi := colour.LevelLo, colour.LevelHi
	for name, dst := range map[string]*float64{"lo": &lo, "hi": &hi} {
		if v := q.Get(name); v != "" {
			x, err := strconv.ParseFloat(v, 64)
			if err != nil || math.IsNaN(x) || x < -200 || x > 50 {
				fail(w, http.StatusBadRequest, "bad_range", "%s=%q is not a level between -200 and 50 dB", name, v)
				return
			}
			*dst = x
		}
	}
	if lo >= hi {
		fail(w, http.StatusBadRequest, "bad_range", "lo (%g dB) must be below hi (%g dB)", lo, hi)
		return
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, colour.Heat(f, colour.Level(stops, lo, hi, color.RGBA{}))); err != nil {
		fail(w, http.StatusInternalServerError, "internal", "%v", err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	_, _ = w.Write(buf.Bytes())
}

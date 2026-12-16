package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/not0aag/echo-lab/acoustics"
	"github.com/not0aag/echo-lab/dsp"
	"github.com/not0aag/echo-lab/experiment"
	"github.com/not0aag/echo-lab/geom"
	"github.com/not0aag/echo-lab/internal/report"
	"github.com/not0aag/echo-lab/ir"
	"github.com/not0aag/echo-lab/scene"
)

// Body limits. Scenes sent over HTTP are capped well below what the file
// format allows, since they are held in memory.
const (
	sceneBytes      = 16 << 20
	experimentBytes = sceneBytes + 1<<20
	requestBytes    = 64 << 10
	audioBytes      = 32 << 20
)

// stored is an uploaded scene, compiled once. Nothing changes it after it
// is stored, so jobs and requests share it without locking.
type stored struct {
	id      string
	scene   *scene.Scene
	model   *scene.Model
	summary report.Scene
	file    []byte // the scene re-encoded, which is what id hashes
	used    uint64
}

// scenes keeps the most recently used scenes, up to max.
type scenes struct {
	mu    sync.Mutex
	max   int
	byID  map[string]*stored
	clock uint64
}

func newScenes(max int) *scenes { return &scenes{max: max, byID: map[string]*stored{}} }

// add stores sc and reports whether it was new. A scene sent twice gets
// the same ID, because the ID is the hash of its normalised encoding.
func (s *scenes) add(sc *scene.Scene, m *scene.Model, diags []scene.Diagnostic) (*stored, bool, error) {
	var buf bytes.Buffer
	if err := scene.Encode(&buf, sc); err != nil {
		return nil, false, err
	}
	sum := sha256.Sum256(buf.Bytes())
	id := hex.EncodeToString(sum[:12])
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clock++
	if st, ok := s.byID[id]; ok {
		st.used = s.clock
		return st, false, nil
	}
	if len(s.byID) >= s.max {
		var oldest *stored
		for _, st := range s.byID {
			if oldest == nil || st.used < oldest.used {
				oldest = st
			}
		}
		delete(s.byID, oldest.id)
	}
	st := &stored{id: id, scene: sc, model: m, summary: report.Summary(sc, m, diags), file: buf.Bytes(), used: s.clock}
	s.byID[id] = st
	return st, true, nil
}

func (s *scenes) get(id string) (*stored, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.byID[id]
	if ok {
		s.clock++
		st.used = s.clock
	}
	return st, ok
}

type sceneInfo struct {
	ID string `json:"id"`
	report.Scene
}

func (s *Server) addScene(w http.ResponseWriter, r *http.Request) {
	if !wantJSON(w, r) {
		return
	}
	b, ok := readBody(w, r, sceneBytes)
	if !ok {
		return
	}
	sc, err := scene.Decode(bytes.NewReader(b))
	if err != nil {
		fail(w, http.StatusBadRequest, "bad_scene", "%v", err)
		return
	}
	m, diags := scene.Compile(sc)
	var bad []string
	for _, d := range diags {
		if d.Severity == scene.Error {
			bad = append(bad, d.String())
		}
	}
	if len(bad) > 0 {
		fail(w, http.StatusUnprocessableEntity, "invalid_scene", "%s", strings.Join(bad, "; "))
		return
	}
	st, isNew, err := s.scenes.add(sc, m, diags)
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "%v", err)
		return
	}
	status := http.StatusOK
	if isNew {
		status = http.StatusCreated
	}
	w.Header().Set("Location", "/api/scenes/"+st.id)
	writeJSON(w, status, sceneInfo{st.id, st.summary})
}

func (s *Server) listScenes(w http.ResponseWriter, _ *http.Request) {
	s.scenes.mu.Lock()
	out := []sceneInfo{}
	for _, st := range s.scenes.byID {
		out = append(out, sceneInfo{st.id, st.summary})
	}
	s.scenes.mu.Unlock()
	slices.SortFunc(out, func(a, b sceneInfo) int { return strings.Compare(a.ID, b.ID) })
	writeJSON(w, http.StatusOK, out)
}

// lookup finds the scene named in the path, or answers 404.
func (s *Server) lookup(w http.ResponseWriter, r *http.Request) (*stored, bool) {
	st, ok := s.scenes.get(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusNotFound, "no_scene", "no scene %q; upload it to /api/scenes first", r.PathValue("id"))
	}
	return st, ok
}

func (s *Server) getScene(w http.ResponseWriter, r *http.Request) {
	if st, ok := s.lookup(w, r); ok {
		writeJSON(w, http.StatusOK, sceneInfo{st.id, st.summary})
	}
}

func (s *Server) sceneFile(w http.ResponseWriter, r *http.Request) {
	if st, ok := s.lookup(w, r); ok {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(st.file)
	}
}

// solve is the part of a request that sets up the solver. Fields left out
// keep the engine defaults.
type solve struct {
	Source string               `json:"source"`
	Solver experiment.Solver    `json:"solver"`
	Air    acoustics.Atmosphere `json:"air"`
}

func defaultSolve() solve {
	d := experiment.DefaultSettings("")
	return solve{Solver: d.Solver, Air: d.Air}
}

// options checks the settings against the engine's ranges and the
// server's own limits.
func (s *Server) options(sv experiment.Settings) (acoustics.Options, error) {
	o, err := sv.Options()
	if err != nil {
		return o, err
	}
	if o.MaxOrder > s.cfg.MaxOrder {
		return o, fmt.Errorf("max_order %d is over this server's limit of %d", o.MaxOrder, s.cfg.MaxOrder)
	}
	if o.Search == acoustics.Guided && o.Rays > s.cfg.MaxRays {
		return o, fmt.Errorf("rays %d is over this server's limit of %d", o.Rays, s.cfg.MaxRays)
	}
	return o, nil
}

// point is a listener named by ID, or a position anywhere in the scene.
type point struct {
	Listener string     `json:"listener"`
	Position *geom.Vec3 `json:"position"`
}

func (p point) resolve(sc *scene.Scene) (geom.Vec3, error) {
	if p.Position != nil {
		if p.Listener != "" {
			return geom.Vec3{}, fmt.Errorf("give a listener or a position, not both")
		}
		v := *p.Position
		if !v.IsFinite() {
			return v, fmt.Errorf("position %v is not finite", v)
		}
		return v, nil
	}
	l, err := pick(sc.Listeners, p.Listener, "listener")
	return l.Position, err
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
		ids = append(ids, strconv.Quote(p.ID))
	}
	return scene.Point{}, fmt.Errorf("no %s %q (have %s)", what, id, strings.Join(ids, ", "))
}

// trace finds the paths for a quick request. It waits for one of a few
// slots, so a burst of requests cannot run more traces at once than the
// machine has room for; a client that gives up while waiting costs
// nothing.
func (s *Server) trace(w http.ResponseWriter, r *http.Request, st *stored, req solve, at point) ([]acoustics.Path, bool) {
	o, err := s.options(experiment.Settings{Solver: req.Solver, Air: req.Air})
	if err != nil {
		fail(w, http.StatusBadRequest, "bad_settings", "%v", err)
		return nil, false
	}
	src, err := pick(st.scene.Sources, req.Source, "source")
	if err != nil {
		fail(w, http.StatusBadRequest, "bad_source", "%v", err)
		return nil, false
	}
	rcv, err := at.resolve(st.scene)
	if err != nil {
		fail(w, http.StatusBadRequest, "bad_listener", "%v", err)
		return nil, false
	}
	select {
	case s.quick <- struct{}{}:
		defer func() { <-s.quick }()
	case <-r.Context().Done():
		return nil, false
	}
	sv, err := acoustics.NewSolver(st.model, o)
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "%v", err)
		return nil, false
	}
	cands, err := sv.CandidatesContext(r.Context(), src.Position)
	switch {
	case errors.Is(err, acoustics.ErrTooManySequences):
		fail(w, http.StatusBadRequest, "too_many_sequences", "%v", err)
		return nil, false
	case err != nil:
		return nil, false // the client went away
	}
	return sv.Paths(cands, rcv), true
}

type pathsRequest struct {
	solve
	point
}

func (s *Server) paths(w http.ResponseWriter, r *http.Request) {
	st, ok := s.lookup(w, r)
	if !ok {
		return
	}
	req := pathsRequest{solve: defaultSolve()}
	if !decode(w, r, requestBytes, &req) {
		return
	}
	paths, ok := s.trace(w, r, st, req.solve, req.point)
	if ok {
		writeJSON(w, http.StatusOK, report.Paths(st.model, paths))
	}
}

type impulseRequest struct {
	solve
	point
	Rate   int    `json:"rate"`
	Format string `json:"format"`
}

func (s *Server) impulse(w http.ResponseWriter, r *http.Request) {
	st, ok := s.lookup(w, r)
	if !ok {
		return
	}
	req := impulseRequest{solve: defaultSolve(), Rate: 48000, Format: "pcm16"}
	if !decode(w, r, requestBytes, &req) {
		return
	}
	format, ok := map[string]dsp.SampleFormat{"pcm16": dsp.PCM16, "float32": dsp.Float32}[req.Format]
	if !ok {
		fail(w, http.StatusBadRequest, "bad_format", "format %q is not pcm16 or float32", req.Format)
		return
	}
	if req.Rate < 8000 || req.Rate > 192000 {
		fail(w, http.StatusBadRequest, "bad_rate", "rate %d is outside 8000 to 192000 Hz", req.Rate)
		return
	}
	paths, ok := s.trace(w, r, st, req.solve, req.point)
	if !ok {
		return
	}
	if len(paths) == 0 {
		fail(w, http.StatusUnprocessableEntity, "silent", "no sound reaches the listener with these settings")
		return
	}
	o := ir.DefaultOptions()
	o.Rate = req.Rate
	resp, err := ir.Synthesize(paths, o)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, "impulse", "%v", err)
		return
	}
	writeWAV(w, "impulse.wav", &dsp.Audio{Rate: resp.Rate, Channels: [][]float64{resp.Samples}}, format)
}

// render plays a dry recording, sent as the request body, through the
// scene. The recording is held in memory for the request and never kept.
// The source, listener and solver settings come from the query, since the
// body is the audio.
func (s *Server) render(w http.ResponseWriter, r *http.Request) {
	st, ok := s.lookup(w, r)
	if !ok {
		return
	}
	if !wantType(w, r, "audio/wav", "audio/wave", "audio/x-wav") {
		return
	}
	req := defaultSolve()
	q := r.URL.Query()
	req.Source = q.Get("source")
	for name, dst := range map[string]*int{"max_order": &req.Solver.MaxOrder, "max_diffraction": &req.Solver.MaxDiffraction} {
		if v := q.Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				fail(w, http.StatusBadRequest, "bad_settings", "%s=%q is not a whole number", name, v)
				return
			}
			*dst = n
		}
	}
	b, ok := readBody(w, r, audioBytes)
	if !ok {
		return
	}
	dry, err := dsp.ReadWAV(bytes.NewReader(b))
	if err != nil {
		fail(w, http.StatusBadRequest, "bad_audio", "%v", err)
		return
	}
	if secs := float64(dry.Frames()) / float64(dry.Rate); secs > s.cfg.MaxAudioSeconds {
		fail(w, http.StatusRequestEntityTooLarge, "too_long", "the recording is %.1f s; the limit is %.0f s", secs, s.cfg.MaxAudioSeconds)
		return
	}
	paths, ok := s.trace(w, r, st, req, point{Listener: q.Get("listener")})
	if !ok {
		return
	}
	if len(paths) == 0 {
		fail(w, http.StatusUnprocessableEntity, "silent", "no sound reaches the listener with these settings")
		return
	}
	o := ir.DefaultOptions()
	o.Rate = dry.Rate
	resp, err := ir.Synthesize(paths, o)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, "impulse", "%v", err)
		return
	}
	wet := dsp.ConvolveOverlapAdd(dsp.Mono(dry), resp.Samples, 1<<14)
	dsp.Headroom(0.99, wet)
	writeWAV(w, "rendered.wav", &dsp.Audio{Rate: dry.Rate, Channels: [][]float64{wet}}, dsp.PCM16)
}

type listenRequest struct {
	solve
	point
	Dry bool `json:"dry"`
}

// listenPeak is the peak a clip from /listen is scaled to, about -6 dBFS.
const listenPeak = 0.5

// listen renders a synthetic hand clap at the source as heard at the
// listener, ready to play. Far listeners are very quiet, so the clip is
// scaled to a fixed peak and the gain that took is sent in the
// Echo-Gain-dB header, so a page can say how much it was turned up. With
// dry set it returns the clap itself, scaled the same way, for comparison.
func (s *Server) listen(w http.ResponseWriter, r *http.Request) {
	st, ok := s.lookup(w, r)
	if !ok {
		return
	}
	req := listenRequest{solve: defaultSolve()}
	if !decode(w, r, requestBytes, &req) {
		return
	}
	const rate = 48000
	clip := dsp.Clap(rate)
	if !req.Dry {
		paths, ok := s.trace(w, r, st, req.solve, req.point)
		if !ok {
			return
		}
		if len(paths) == 0 {
			fail(w, http.StatusUnprocessableEntity, "silent", "no sound reaches the listener with these settings")
			return
		}
		o := ir.DefaultOptions()
		o.Rate = rate
		resp, err := ir.Synthesize(paths, o)
		if err != nil {
			fail(w, http.StatusUnprocessableEntity, "impulse", "%v", err)
			return
		}
		clip = dsp.ConvolveFFT(clip, resp.Samples)
	}
	p := dsp.Peak(clip)
	if p == 0 {
		fail(w, http.StatusUnprocessableEntity, "silent", "the clip is silent")
		return
	}
	g := listenPeak / p
	for i := range clip {
		clip[i] *= g
	}
	w.Header().Set("Echo-Gain-dB", strconv.FormatFloat(20*math.Log10(g), 'f', 1, 64))
	writeWAV(w, "listen.wav", &dsp.Audio{Rate: rate, Channels: [][]float64{clip}}, dsp.PCM16)
}

func writeWAV(w http.ResponseWriter, name string, a *dsp.Audio, f dsp.SampleFormat) {
	var buf bytes.Buffer
	if err := dsp.WriteWAV(&buf, a, f); err != nil {
		fail(w, http.StatusInternalServerError, "internal", "%v", err)
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	_, _ = w.Write(buf.Bytes())
}

package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/not0aag/echo-lab/acoustics"
	"github.com/not0aag/echo-lab/dsp"
	"github.com/not0aag/echo-lab/experiment"
	"github.com/not0aag/echo-lab/internal/report"
	"github.com/not0aag/echo-lab/scene"
	"github.com/not0aag/echo-lab/sim"
)

const canyonFile = "../../examples/canyon.echo.json"

type client struct {
	t    *testing.T
	base string
	api  *Server
}

func start(t *testing.T, cfg Config) *client {
	t.Helper()
	api := New(cfg)
	ts := httptest.NewServer(api)
	t.Cleanup(func() {
		api.Close()
		ts.Close()
	})
	return &client{t: t, base: ts.URL, api: api}
}

// do sends a request and returns the status and body. A body that is a
// string or []byte is sent as is; anything else is encoded as JSON.
func (c *client) do(method, path string, body any, header ...string) (int, []byte) {
	c.t.Helper()
	var rd io.Reader
	ctype := "application/json"
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		js, err := json.Marshal(b)
		if err != nil {
			c.t.Fatal(err)
		}
		rd = bytes.NewReader(js)
	}
	req, err := http.NewRequest(method, c.base+path, rd)
	if err != nil {
		c.t.Fatal(err)
	}
	if rd != nil {
		req.Header.Set("Content-Type", ctype)
	}
	for i := 0; i+1 < len(header); i += 2 {
		if strings.EqualFold(header[i], "Host") {
			req.Host = header[i+1]
		} else {
			req.Header.Set(header[i], header[i+1])
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	return resp.StatusCode, out
}

// want checks the status and, for an error, its code.
func want(t *testing.T, status int, body []byte, wantStatus int, wantCode string) {
	t.Helper()
	if status != wantStatus {
		t.Fatalf("status %d, want %d: %s", status, wantStatus, body)
	}
	if wantCode == "" {
		return
	}
	var e apiError
	if err := json.Unmarshal(body, &e); err != nil || e.Error.Code != wantCode {
		t.Fatalf("want error code %q, got %s", wantCode, body)
	}
}

func (c *client) upload(path string) string {
	c.t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		c.t.Fatal(err)
	}
	status, body := c.do("POST", "/api/scenes", b)
	if status != http.StatusCreated && status != http.StatusOK {
		c.t.Fatalf("upload: %d %s", status, body)
	}
	var info sceneInfo
	if err := json.Unmarshal(body, &info); err != nil {
		c.t.Fatal(err)
	}
	return info.ID
}

func (c *client) submit(req any) Status {
	c.t.Helper()
	status, body := c.do("POST", "/api/jobs", req)
	want(c.t, status, body, http.StatusAccepted, "")
	var st Status
	if err := json.Unmarshal(body, &st); err != nil {
		c.t.Fatal(err)
	}
	return st
}

func (c *client) status(id string) Status {
	c.t.Helper()
	_, body := c.do("GET", "/api/jobs/"+id, nil)
	var st Status
	if err := json.Unmarshal(body, &st); err != nil {
		c.t.Fatalf("%v: %s", err, body)
	}
	return st
}

type event struct {
	name string
	st   Status
}

// stream reads a job's events until the server ends the stream.
func (c *client) stream(id string) []event {
	c.t.Helper()
	resp, err := http.Get(c.base + "/api/jobs/" + id + "/events")
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		c.t.Fatalf("content type %q", ct)
	}
	var (
		out  []event
		name string
	)
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			var st Status
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &st); err != nil {
				c.t.Fatal(err)
			}
			out = append(out, event{name, st})
		}
	}
	return out
}

// waitFor polls until a job reaches a state.
func (c *client) waitFor(id string, state State) Status {
	c.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if st := c.status(id); st.State == state {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	c.t.Fatalf("job %s never became %s; it is %+v", id, state, c.status(id))
	return Status{}
}

func TestCheckAddr(t *testing.T) {
	for addr, ok := range map[string]bool{
		"127.0.0.1:8321": true, "localhost:80": true, "[::1]:9000": true, "127.0.0.2:1": true,
		"0.0.0.0:8321": false, ":8321": false, "192.168.1.20:80": false, "[::]:80": false,
		"example.com:80": false, "127.0.0.1": false,
	} {
		if err := CheckAddr(addr); (err == nil) != ok {
			t.Errorf("CheckAddr(%q) = %v", addr, err)
		}
	}
}

func TestOnlyLocalRequests(t *testing.T) {
	c := start(t, Config{})
	status, body := c.do("GET", "/api/version", nil, "Host", "attacker.example:8321")
	want(t, status, body, http.StatusForbidden, "host")
	status, body = c.do("GET", "/api/version", nil, "Host", "localhost:8321")
	want(t, status, body, http.StatusOK, "")
	status, body = c.do("GET", "/api/version", nil, "Host", "[::1]:8321")
	want(t, status, body, http.StatusOK, "")

	// A page on another site may not post to the API, but the API's own
	// origin may.
	status, body = c.do("POST", "/api/jobs", "{}", "Origin", "https://attacker.example", "Sec-Fetch-Site", "cross-site")
	want(t, status, body, http.StatusForbidden, "cross_origin")
	status, body = c.do("POST", "/api/jobs", `{"kind":"nope"}`, "Origin", c.base)
	want(t, status, body, http.StatusBadRequest, "bad_job")

	status, body = c.do("GET", "/api/nothing", nil)
	want(t, status, body, http.StatusNotFound, "not_found")
}

func TestScenes(t *testing.T) {
	c := start(t, Config{Scenes: 2})
	file, err := os.ReadFile(canyonFile)
	if err != nil {
		t.Fatal(err)
	}
	status, body := c.do("POST", "/api/scenes", file)
	want(t, status, body, http.StatusCreated, "")
	var info sceneInfo
	if err := json.Unmarshal(body, &info); err != nil {
		t.Fatal(err)
	}
	if info.Objects != 7 || len(info.Listeners) != 3 || info.Sources[0].ID != "busker" {
		t.Errorf("summary: %+v", info)
	}

	// The same scene, laid out differently, is the same scene.
	var compact bytes.Buffer
	if err := json.Compact(&compact, file); err != nil {
		t.Fatal(err)
	}
	status, body = c.do("POST", "/api/scenes", compact.Bytes())
	want(t, status, body, http.StatusOK, "")
	var again sceneInfo
	_ = json.Unmarshal(body, &again)
	if again.ID != info.ID {
		t.Errorf("same scene, new ID %s (was %s)", again.ID, info.ID)
	}

	// The stored file reads back as the scene that was sent.
	_, body = c.do("GET", "/api/scenes/"+info.ID+"/scene", nil)
	back, err := scene.Decode(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	orig, _ := scene.Load(canyonFile)
	if experiment.SceneHash(back) != experiment.SceneHash(orig) {
		t.Error("the stored scene differs from the one sent")
	}

	for _, tc := range []struct {
		body, ctype string
		status      int
		code        string
	}{
		{`{"format":"echo-scene"`, "application/json", 400, "bad_scene"},
		{`{"format":"echo-scene","version":1,"name":"x","materials":{},"objects":[],"sources":[],"listeners":[],"extra":1}`, "application/json", 400, "bad_scene"},
		{string(file), "text/plain", 415, "content_type"},
		{strings.Repeat(" ", sceneBytes+1), "application/json", 413, "too_large"},
	} {
		req, _ := http.NewRequest("POST", c.base+"/api/scenes", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", tc.ctype)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		want(t, resp.StatusCode, b, tc.status, tc.code)
	}

	// A scene that compiles with errors is refused with the reason.
	var sc map[string]any
	_ = json.Unmarshal(file, &sc)
	objs := sc["objects"].([]any)
	objs[0].(map[string]any)["material"] = "unobtainium"
	bad, _ := json.Marshal(sc)
	status, body = c.do("POST", "/api/scenes", bad)
	want(t, status, body, http.StatusUnprocessableEntity, "invalid_scene")
	if !strings.Contains(string(body), "unobtainium") {
		t.Errorf("the error does not name the problem: %s", body)
	}

	// Only the two most recently used scenes are kept.
	courtyard := c.upload("../../examples/courtyard.echo.json")
	c.do("GET", "/api/scenes/"+info.ID, nil)
	sc["name"] = "third"
	objs[0].(map[string]any)["material"] = "pavement"
	third, _ := json.Marshal(sc)
	status, body = c.do("POST", "/api/scenes", third)
	want(t, status, body, http.StatusCreated, "")
	status, body = c.do("GET", "/api/scenes/"+courtyard, nil)
	want(t, status, body, http.StatusNotFound, "no_scene")
	status, body = c.do("GET", "/api/scenes/"+info.ID, nil)
	want(t, status, body, http.StatusOK, "")
}

func TestPaths(t *testing.T) {
	c := start(t, Config{})
	id := c.upload(canyonFile)
	sc, _ := scene.Load(canyonFile)
	m, _ := scene.Compile(sc)
	sv, err := acoustics.NewSolver(m, acoustics.DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	direct := report.Paths(m, sv.Paths(sv.Candidates(sc.Sources[0].Position), sc.Listeners[0].Position))
	wantJSON, _ := json.Marshal(direct)

	// By ID, by position, and with defaults spelt out: all the same.
	for _, req := range []string{
		`{"listener":"cafe"}`,
		`{"position":[10,6,1.5]}`,
		`{"source":"busker","listener":"cafe","solver":{"max_order":2,"search":"guided"},"air":{"temperature_c":20}}`,
	} {
		status, body := c.do("POST", "/api/scenes/"+id+"/paths", req)
		want(t, status, body, http.StatusOK, "")
		var got report.PathList
		_ = json.Unmarshal(body, &got)
		gotJSON, _ := json.Marshal(got)
		if !bytes.Equal(gotJSON, wantJSON) {
			t.Errorf("%s: paths differ from the engine's", req)
		}
	}

	// Changing the air changes the answer.
	_, body := c.do("POST", "/api/scenes/"+id+"/paths", `{"listener":"cafe","air":{"temperature_c":0}}`)
	var cold report.PathList
	_ = json.Unmarshal(body, &cold)
	if cold.Paths[0].DelayMS <= direct.Paths[0].DelayMS {
		t.Errorf("sound should arrive later in cold air: %v vs %v ms", cold.Paths[0].DelayMS, direct.Paths[0].DelayMS)
	}

	for req, code := range map[string]string{
		`{"listener":"nobody"}`:                      "bad_listener",
		`{"listener":"cafe","position":[0,0,1]}`:     "bad_listener",
		`{"source":"nobody"}`:                        "bad_source",
		`{"solver":{"max_order":5}}`:                 "bad_settings",
		`{"solver":{"rays":1000000}}`:                "bad_settings",
		`{"solver":{"search":"psychic"}}`:            "bad_settings",
		`{"air":{"relative_humidity":-3}}`:           "bad_settings",
		`{"listener":"cafe","volume":11}`:            "bad_request",
		`{"listener":"cafe"} {"listener":"balcony"}`: "bad_request",
		`{"position":[1,2]}`:                         "bad_request",
	} {
		status, body := c.do("POST", "/api/scenes/"+id+"/paths", req)
		want(t, status, body, http.StatusBadRequest, code)
	}
	status, body := c.do("POST", "/api/scenes/0123/paths", `{}`)
	want(t, status, body, http.StatusNotFound, "no_scene")
}

func TestImpulseAndRender(t *testing.T) {
	c := start(t, Config{MaxAudioSeconds: 2})
	id := c.upload(canyonFile)

	status, body := c.do("POST", "/api/scenes/"+id+"/impulse", `{"listener":"cafe","rate":16000,"format":"float32"}`)
	want(t, status, body, http.StatusOK, "")
	ir, err := dsp.ReadWAV(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if ir.Rate != 16000 || dsp.Peak(ir.Channels[0]) == 0 {
		t.Errorf("impulse at %d Hz with peak %v", ir.Rate, dsp.Peak(ir.Channels[0]))
	}
	// The loudest arrival is the direct path at 117.13 ms.
	if peak := argmax(ir.Channels[0]); peak < 1870 || peak > 1878 {
		t.Errorf("loudest sample at %d, want about 0.11713 s × 16000 = 1874", peak)
	}

	for req, code := range map[string]string{
		`{"rate":4000}`:    "bad_rate",
		`{"format":"mp3"}`: "bad_format",
		`{"listener":"x"}`: "bad_listener",
	} {
		status, body := c.do("POST", "/api/scenes/"+id+"/impulse", req)
		want(t, status, body, http.StatusBadRequest, code)
	}
	// Somewhere sealed off from the source hears nothing.
	status, body = c.do("POST", "/api/scenes/"+id+"/impulse", `{"position":[10,6,1.5],"solver":{"max_length_m":5}}`)
	want(t, status, body, http.StatusUnprocessableEntity, "silent")

	clap := &dsp.Audio{Rate: 48000, Channels: [][]float64{dsp.Clap(48000)}}
	var wav bytes.Buffer
	if err := dsp.WriteWAV(&wav, clap, dsp.PCM16); err != nil {
		t.Fatal(err)
	}
	post := func(query string, b []byte, ctype string) (int, []byte) {
		req, _ := http.NewRequest("POST", c.base+"/api/scenes/"+id+"/render"+query, bytes.NewReader(b))
		req.Header.Set("Content-Type", ctype)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, out
	}
	status, body = post("?listener=balcony&max_order=1", wav.Bytes(), "audio/wav")
	want(t, status, body, http.StatusOK, "")
	wet, err := dsp.ReadWAV(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if wet.Frames() <= clap.Frames() || dsp.Peak(wet.Channels[0]) > 0.99 {
		t.Errorf("rendered %d frames peaking at %v", wet.Frames(), dsp.Peak(wet.Channels[0]))
	}
	status, body = post("", wav.Bytes(), "application/json")
	want(t, status, body, http.StatusUnsupportedMediaType, "content_type")
	status, body = post("?max_order=two", wav.Bytes(), "audio/wav")
	want(t, status, body, http.StatusBadRequest, "bad_settings")
	status, body = post("", []byte("RIFF nonsense"), "audio/wav")
	want(t, status, body, http.StatusBadRequest, "bad_audio")
	long := &dsp.Audio{Rate: 8000, Channels: [][]float64{make([]float64, 8000*3)}}
	wav.Reset()
	_ = dsp.WriteWAV(&wav, long, dsp.PCM16)
	status, body = post("", wav.Bytes(), "audio/wav")
	want(t, status, body, http.StatusRequestEntityTooLarge, "too_long")
}

func argmax(x []float64) int {
	best := 0
	for i, v := range x {
		if v > x[best] {
			best = i
		}
	}
	return best
}

func TestGridJob(t *testing.T) {
	c := start(t, Config{})
	id := c.upload(canyonFile)
	st := c.submit(map[string]any{"kind": "grid", "scene": id, "grid": map[string]any{"step": 4, "height_m": 2}})
	if st.State != Queued && st.State != Running {
		t.Fatalf("new job is %s", st.State)
	}
	events := c.stream(st.ID)
	last := events[len(events)-1]
	if last.name != "done" || last.st.State != Done {
		t.Fatalf("the stream ended with %s/%s", last.name, last.st.State)
	}
	prev := Status{}
	for _, e := range events[:len(events)-1] {
		if e.name != "progress" || e.st.Seq <= prev.Seq || (e.st.Stage == prev.Stage && e.st.Done < prev.Done) {
			t.Fatalf("event %+v after %+v", e, prev)
		}
		prev = e.st
	}
	// A stream opened after the job finished gets just the final status.
	if again := c.stream(st.ID); len(again) != 1 || again[0].name != "done" {
		t.Errorf("late stream: %+v", again)
	}

	status, body := c.do("GET", "/api/jobs/"+st.ID+"/result", nil)
	want(t, status, body, http.StatusOK, "")
	var got report.Field
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	sc, _ := scene.Load(canyonFile)
	m, _ := scene.Compile(sc)
	sv, _ := acoustics.NewSolver(m, acoustics.DefaultOptions())
	b := m.Bounds
	f, err := sim.Run(context.Background(), sv, sc.Sources[0].Position,
		sim.Grid{Min: [2]float64{b.Min.X, b.Min.Y}, Max: [2]float64{b.Max.X, b.Max.Y}, Step: 4, Height: 2}, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	g1, _ := json.Marshal(got)
	g2, _ := json.Marshal(report.Grid(f, "busker"))
	if !bytes.Equal(g1, g2) {
		t.Error("the job's grid differs from one computed directly")
	}

	for name, req := range map[string]map[string]any{
		"no grid":      {"kind": "grid", "scene": id},
		"too many":     {"kind": "grid", "scene": id, "grid": map[string]any{"step": 0.1}},
		"zero step":    {"kind": "grid", "scene": id, "grid": map[string]any{"step": 0}},
		"stray field":  {"kind": "grid", "scene": id, "grid": map[string]any{"step": 4}, "a": "x"},
		"bad key":      {"kind": "grid", "scene": id, "grid": map[string]any{"step": 4}, "key": "a b"},
		"unknown kind": {"kind": "fdtd"},
		"over order":   {"kind": "grid", "scene": id, "grid": map[string]any{"step": 4}, "solver": map[string]any{"max_order": 6}},
	} {
		status, body := c.do("POST", "/api/jobs", req)
		code := "bad_job"
		if name == "bad key" {
			code = "bad_key"
		}
		if status != http.StatusBadRequest || !strings.Contains(string(body), code) {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
	status, body = c.do("POST", "/api/jobs", map[string]any{"kind": "grid", "scene": "feed", "grid": map[string]any{"step": 4}})
	want(t, status, body, http.StatusNotFound, "no_scene")
	status, body = c.do("GET", "/api/jobs/feed", nil)
	want(t, status, body, http.StatusNotFound, "no_job")
}

// slowGrid is fine enough to still be running when the test acts on it.
func slowGrid(id, key string) map[string]any {
	return map[string]any{"kind": "grid", "scene": id, "key": key, "grid": map[string]any{"step": 0.35}}
}

func TestCancelAndReplace(t *testing.T) {
	c := start(t, Config{Running: 1})
	id := c.upload(canyonFile)

	a := c.submit(slowGrid(id, "drag"))
	c.waitFor(a.ID, Running)
	b := c.submit(slowGrid(id, "drag"))
	if st := c.waitFor(a.ID, Cancelled); st.Error != "replaced by job "+b.ID {
		t.Errorf("replaced job says %q", st.Error)
	}
	c.waitFor(b.ID, Running)
	status, body := c.do("DELETE", "/api/jobs/"+b.ID, nil)
	want(t, status, body, http.StatusOK, "")
	if st := c.waitFor(b.ID, Cancelled); st.Error != "cancelled" {
		t.Errorf("cancelled job says %q", st.Error)
	}
	status, body = c.do("GET", "/api/jobs/"+b.ID+"/result", nil)
	want(t, status, body, http.StatusConflict, "cancelled")
	// Cancelling again changes nothing.
	status, body = c.do("DELETE", "/api/jobs/"+b.ID, nil)
	want(t, status, body, http.StatusOK, "")

	// The worker is free again.
	done := c.submit(map[string]any{"kind": "grid", "scene": id, "grid": map[string]any{"step": 20}})
	c.waitFor(done.ID, Done)
}

// TestDragging submits a stream of jobs with one key, as a client would
// while the user drags a listener. Each new job replaces the one before,
// and once the newest is done nothing is left running or waiting.
func TestDragging(t *testing.T) {
	c := start(t, Config{Running: 2, Queued: 4, Kept: 8})
	id := c.upload(canyonFile)
	before := runtime.NumGoroutine()
	var last Status
	for i := range 2000 {
		req := map[string]any{"kind": "grid", "scene": id, "key": "listener", "grid": map[string]any{"step": 2 + float64(i%7)}}
		last = c.submit(req)
	}
	c.waitFor(last.ID, Done)
	_, body := c.do("GET", "/api/jobs", nil)
	var all []Status
	_ = json.Unmarshal(body, &all)
	if len(all) > 8 {
		t.Errorf("%d jobs kept, limit 8", len(all))
	}
	// An older job may have finished before the next one arrived, but
	// none may still be waiting or running once the newest is done.
	for _, st := range all {
		if !st.State.final() {
			t.Errorf("job %s is still %s", st.ID, st.State)
		}
		if st.State == Cancelled && !strings.HasPrefix(st.Error, "replaced by job ") {
			t.Errorf("job %s was cancelled for %q", st.ID, st.Error)
		}
	}
	c.api.Close()
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before {
		t.Errorf("%d goroutines after closing, %d before the jobs", n, before)
	}
}

func TestQueueIsBounded(t *testing.T) {
	c := start(t, Config{Running: 1, Queued: 1})
	release := make(chan struct{})
	block := func(ctx context.Context, _ progressFunc) (output, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return output{}, nil
	}
	running, err := c.api.jobs.submit("test", "", block)
	if err != nil {
		t.Fatal(err)
	}
	c.waitFor(running.st.ID, Running)
	if _, err := c.api.jobs.submit("test", "", block); err != nil {
		t.Fatal(err)
	}
	id := c.upload(canyonFile)
	status, body := c.do("POST", "/api/jobs", map[string]any{"kind": "grid", "scene": id, "grid": map[string]any{"step": 20}})
	want(t, status, body, http.StatusTooManyRequests, "busy")
	close(release)
}

func TestPanicFailsTheJob(t *testing.T) {
	c := start(t, Config{})
	j, err := c.api.jobs.submit("test", "", func(context.Context, progressFunc) (output, error) {
		panic("boom")
	})
	if err != nil {
		t.Fatal(err)
	}
	st := c.waitFor(j.st.ID, Failed)
	if st.Error != "internal error: boom" {
		t.Errorf("error %q", st.Error)
	}
	// The worker survived.
	ok, _ := c.api.jobs.submit("test", "", func(context.Context, progressFunc) (output, error) { return output{}, nil })
	c.waitFor(ok.st.ID, Done)
}

// TestResultIsThereWhenDone asks for each result the moment its job says
// it is done. The output used to be stored just after the final state, so
// a quick client could get an empty 200.
func TestResultIsThereWhenDone(t *testing.T) {
	c := start(t, Config{})
	for i := range 200 {
		want := fmt.Sprintf(`{"n":%d}`, i)
		j, err := c.api.jobs.submit("test", "", func(context.Context, progressFunc) (output, error) {
			return output{body: []byte(want), contentType: "application/json"}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		var id string
		for {
			st, changed := j.status()
			if st.State == Done {
				id = st.ID
				break
			}
			<-changed
		}
		j.mu.Lock()
		got := string(j.out.body)
		j.mu.Unlock()
		if got != want {
			t.Fatalf("job %d is done but has output %q", i, got)
		}
		if i%50 == 0 {
			if status, body := c.do("GET", "/api/jobs/"+id+"/result", nil); status != http.StatusOK || string(body) != want {
				t.Fatalf("job %d: %d %q", i, status, body)
			}
		}
	}
}

func TestCloseEndsStreams(t *testing.T) {
	c := start(t, Config{})
	id := c.upload(canyonFile)
	st := c.submit(slowGrid(id, ""))
	c.waitFor(st.ID, Running)
	var (
		wg     sync.WaitGroup
		events []event
	)
	wg.Go(func() { events = c.stream(st.ID) })
	time.Sleep(50 * time.Millisecond)
	closed := make(chan struct{})
	go func() {
		c.api.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not return")
	}
	wg.Wait()
	if len(events) == 0 {
		t.Fatal("no events")
	}
	if got := c.status(st.ID); got.State != Cancelled || got.Error != errClosed.Error() {
		t.Errorf("after Close the job is %s: %q", got.State, got.Error)
	}
	status, body := c.do("POST", "/api/jobs", map[string]any{"kind": "grid", "scene": id, "grid": map[string]any{"step": 20}})
	want(t, status, body, http.StatusServiceUnavailable, "closing")
}

func smallExperiment(t *testing.T) json.RawMessage {
	t.Helper()
	e, err := experiment.Load("../../examples/cafe-screen.experiment.json")
	if err != nil {
		t.Fatal(err)
	}
	e.Settings.Grid = &sim.Grid{Min: [2]float64{-20, -10}, Max: [2]float64{20, 10}, Step: 5, Height: 1.5}
	e.Results = nil
	var buf bytes.Buffer
	if err := experiment.Encode(&buf, e); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExperimentJobs(t *testing.T) {
	c := start(t, Config{})
	e := smallExperiment(t)

	st := c.submit(map[string]any{"kind": "experiment", "experiment": e})
	events := c.stream(st.ID)
	if last := events[len(events)-1]; last.name != "done" {
		t.Fatalf("ended with %+v", last)
	}
	// A stream sends the newest status each time it wakes, so a variant
	// that finishes between two wakes may never be seen; macOS CI showed
	// that. The experiment package's tests check every variant reports.
	// Here every stage seen must be a variant, and some must be seen.
	variants := map[string]bool{"": true, "as built": true, "glass screen": true, "taller screen": true}
	seen := 0
	for _, ev := range events {
		if !variants[ev.st.Stage] {
			t.Errorf("progress for a stage %q that is not a variant", ev.st.Stage)
		}
		if ev.st.Stage != "" {
			seen++
		}
	}
	if seen == 0 {
		t.Error("no progress from any variant")
	}
	req, _ := http.NewRequest("GET", c.base+"/api/jobs/"+st.ID+"/result", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if cd := resp.Header.Get("Content-Disposition"); cd != `attachment; filename="would-a-glass-screen-shelter-the-cafe.experiment.json"` {
		t.Errorf("Content-Disposition %q", cd)
	}
	saved, err := experiment.Decode(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if saved.Results == nil || len(saved.Results.Variants) != 3 {
		t.Fatal("the export has no results")
	}
	rep, err := experiment.Check(context.Background(), saved)
	if err != nil || !rep.OK() {
		t.Errorf("the exported experiment does not reproduce: %v %v", err, rep.Problems)
	}

	cmp := c.submit(map[string]any{"kind": "compare", "experiment": e, "b": "taller screen"})
	c.waitFor(cmp.ID, Done)
	_, body = c.do("GET", "/api/jobs/"+cmp.ID+"/result", nil)
	var got report.Comparison
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.A != "as built" || got.B != "taller screen" || got.Listeners[0].ID != "cafe" || got.Grid == nil {
		t.Errorf("comparison %+v", got)
	}
	if a, b := *got.Listeners[0].OverallA, *got.Listeners[0].OverallB; !(b < a-3) {
		t.Errorf("the screen should take well over 3 dB off at the cafe: %.1f → %.1f dB", a, b)
	}

	for name, req := range map[string]map[string]any{
		"bad variant":   {"kind": "compare", "experiment": e, "a": "nope"},
		"with itself":   {"kind": "compare", "experiment": e, "a": "as built", "b": "as built"},
		"a on run":      {"kind": "experiment", "experiment": e, "a": "as built"},
		"scene on run":  {"kind": "experiment", "experiment": e, "scene": "abc"},
		"solver on run": {"kind": "experiment", "experiment": e, "solver": map[string]any{"max_order": 1}},
		"no experiment": {"kind": "experiment"},
		"broken":        {"kind": "experiment", "experiment": map[string]any{"format": "echo-experiment"}},
	} {
		status, body := c.do("POST", "/api/jobs", req)
		if status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
}

func TestFileName(t *testing.T) {
	for in, want := range map[string]string{
		"Would a glass screen shelter the cafe?": "would-a-glass-screen-shelter-the-cafe",
		"../../etc/passwd":                       "etc-passwd",
		`"; rm -rf /`:                            "rm-rf",
		"":                                       "experiment",
		"Café Ø":                                 "caf",
		strings.Repeat("ab ", 40):                strings.TrimSuffix(strings.Repeat("ab-", 16), "-"),
	} {
		if got := fileName(in); got != want {
			t.Errorf("fileName(%q) = %q, want %q", in, got, want)
		}
	}
}

func ExampleCheckAddr() {
	fmt.Println(CheckAddr("127.0.0.1:8321"))
	fmt.Println(CheckAddr("0.0.0.0:8321"))
	// Output:
	// <nil>
	// 0.0.0.0:8321 is not a loopback address; use 127.0.0.1 or localhost
}

func TestLevelMap(t *testing.T) {
	c := start(t, Config{})
	id := c.upload(canyonFile)
	st := c.submit(map[string]any{"kind": "grid", "scene": id, "grid": map[string]any{"step": 4}})
	status, body := c.do("GET", "/api/jobs/"+st.ID+"/map.png", nil)
	if status != http.StatusOK && status != http.StatusConflict {
		t.Fatalf("map of an unfinished job: %d %s", status, body)
	}
	c.waitFor(st.ID, Done)
	_, body = c.do("GET", "/api/jobs/"+st.ID+"/result", nil)
	var f report.Field
	if err := json.Unmarshal(body, &f); err != nil {
		t.Fatal(err)
	}
	decode := func(query string) *image.NRGBA {
		t.Helper()
		status, body := c.do("GET", "/api/jobs/"+st.ID+"/map.png"+query, nil)
		want(t, status, body, http.StatusOK, "")
		img, err := png.Decode(bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		n, ok := img.(*image.NRGBA)
		if !ok {
			n = image.NewNRGBA(img.Bounds())
			for y := range img.Bounds().Dy() {
				for x := range img.Bounds().Dx() {
					n.Set(x, y, img.At(x, y))
				}
			}
		}
		return n
	}
	light := decode("")
	if b := light.Bounds(); b.Dx() != f.NX || b.Dy() != f.NY {
		t.Fatalf("map is %v for a %d×%d grid", b, f.NX, f.NY)
	}
	// Cells no path reaches are see-through, every other cell is opaque,
	// and louder cells are darker on the light scale.
	quiet, loud := -1, -1
	for k, l := range f.LevelDB {
		i, j := k%f.NX, k/f.NX
		a := light.NRGBAAt(i, f.NY-1-j).A
		if (l == nil) != (a == 0) {
			t.Fatalf("cell %d,%d: level %v, alpha %d", i, j, l, a)
		}
		if l == nil {
			continue
		}
		if quiet < 0 || *l < *f.LevelDB[quiet] {
			quiet = k
		}
		if loud < 0 || *l > *f.LevelDB[loud] {
			loud = k
		}
	}
	lum := func(img *image.NRGBA, k int) int {
		p := img.NRGBAAt(k%f.NX, f.NY-1-k/f.NX)
		return int(p.R) + int(p.G) + int(p.B)
	}
	if lum(light, loud) >= lum(light, quiet) {
		t.Error("the loudest cell is not darker than the quietest on the light scale")
	}
	if dark := decode("?theme=dark&lo=-70&hi=-10"); lum(dark, loud) <= lum(dark, quiet) {
		t.Error("the loudest cell is not lighter than the quietest on the dark scale")
	}
	for query, code := range map[string]string{
		"?theme=sepia":    "bad_theme",
		"?lo=-10&hi=-20":  "bad_range",
		"?lo=quiet":       "bad_range",
		"?hi=NaN":         "bad_range",
		"?lo=-1e9&hi=-10": "bad_range",
	} {
		status, body := c.do("GET", "/api/jobs/"+st.ID+"/map.png"+query, nil)
		want(t, status, body, http.StatusBadRequest, code)
	}
	ex := c.submit(map[string]any{"kind": "experiment", "experiment": smallExperiment(t)})
	c.waitFor(ex.ID, Done)
	status, body = c.do("GET", "/api/jobs/"+ex.ID+"/map.png", nil)
	want(t, status, body, http.StatusNotFound, "no_map")
}

func TestListen(t *testing.T) {
	c := start(t, Config{})
	id := c.upload(canyonFile)
	get := func(body string) (*dsp.Audio, float64) {
		t.Helper()
		req, _ := http.NewRequest("POST", c.base+"/api/scenes/"+id+"/listen", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d", body, resp.StatusCode)
		}
		a, err := dsp.ReadWAV(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		g, err := strconv.ParseFloat(resp.Header.Get("Echo-Gain-dB"), 64)
		if err != nil {
			t.Fatalf("gain header %q", resp.Header.Get("Echo-Gain-dB"))
		}
		return a, g
	}
	dry, dryGain := get(`{"dry":true}`)
	near, nearGain := get(`{"listener":"cafe"}`)
	far, farGain := get(`{"position":[80,45,1.5]}`)
	for _, a := range []*dsp.Audio{dry, near, far} {
		if a.Rate != 48000 || math.Abs(dsp.Peak(a.Channels[0])-listenPeak) > 1e-3 {
			t.Errorf("clip at %d Hz peaking at %v, want 48000 Hz and %v", a.Rate, dsp.Peak(a.Channels[0]), listenPeak)
		}
	}
	if near.Frames() <= dry.Frames() {
		t.Error("the clap heard in the street is no longer than the dry clap")
	}
	// The garage shadow is much quieter than the café, so it needs more
	// gain; the dry clap needs about none.
	if !(farGain > nearGain+10 && nearGain > dryGain+20) {
		t.Errorf("gains: dry %.1f, café %.1f, behind the garage %.1f dB", dryGain, nearGain, farGain)
	}
	status, body := c.do("POST", "/api/scenes/"+id+"/listen", `{"position":[10,6,1.5],"solver":{"max_length_m":5}}`)
	want(t, status, body, http.StatusUnprocessableEntity, "silent")
	status, body = c.do("POST", "/api/scenes/"+id+"/listen", `{"listener":"cafe","position":[1,2,3]}`)
	want(t, status, body, http.StatusBadRequest, "bad_listener")
}

// A scene with sources but no geometry is allowed: everything hears only
// the direct path.
func TestEmptyScene(t *testing.T) {
	c := start(t, Config{})
	status, body := c.do("POST", "/api/scenes", `{"format":"echo-scene","version":1,"objects":[],
		"sources":[{"id":"s","position":[0,0,1]}],"listeners":[{"id":"l","position":[10,0,1]}]}`)
	want(t, status, body, http.StatusCreated, "")
	var info struct {
		ID  string          `json:"id"`
		Min json.RawMessage `json:"min"`
		Max json.RawMessage `json:"max"`
	}
	if err := json.Unmarshal(body, &info); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if string(info.Min) != "null" || string(info.Max) != "null" {
		t.Errorf("bounds of an empty scene: %s", body)
	}
	status, body = c.do("POST", "/api/scenes/"+info.ID+"/paths", `{"listener":"l"}`)
	want(t, status, body, http.StatusOK, "")
	var pl report.PathList
	_ = json.Unmarshal(body, &pl)
	if len(pl.Paths) != 1 || pl.Paths[0].Order != 0 {
		t.Errorf("paths in an empty scene: %s", body)
	}
	status, body = c.do("POST", "/api/jobs", map[string]any{"kind": "grid", "scene": info.ID, "grid": map[string]any{"step": 1}})
	want(t, status, body, http.StatusBadRequest, "bad_job")
}

// TestWriteJSONCannotEncode checks that a value JSON cannot hold gives a
// 500 with an error body, not a 200 with nothing after it.
func TestWriteJSONCannotEncode(t *testing.T) {
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, map[string]float64{"level": math.Inf(-1)})
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"internal"`) {
		t.Errorf("status %d, body %q", rec.Code, rec.Body.String())
	}
}

package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/not0aag/echo-lab/sim"
)

// State is where a job is in its life.
type State string

const (
	Queued    State = "queued"
	Running   State = "running"
	Done      State = "done"
	Failed    State = "failed"
	Cancelled State = "cancelled"
)

// final reports whether a job in this state will not change again.
func (s State) final() bool { return s == Done || s == Failed || s == Cancelled }

// Status is a job as a client sees it.
type Status struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Key   string `json:"key,omitempty"`
	State State  `json:"state"`
	// Stage names the part being worked on, such as a variant.
	Stage string `json:"stage,omitempty"`
	// Done of Total units of the current stage are finished. For a grid
	// the unit is a row.
	Done  int `json:"done"`
	Total int `json:"total"`
	// Error says why a job failed or was cancelled.
	Error    string     `json:"error,omitempty"`
	Created  time.Time  `json:"created"`
	Started  *time.Time `json:"started,omitempty"`
	Finished *time.Time `json:"finished,omitempty"`
	// Seq goes up by one with every change, so a client can tell a
	// repeated status from a new one.
	Seq uint64 `json:"seq"`
}

// output is what a finished job produced.
type output struct {
	body        []byte
	contentType string
	filename    string     // for Content-Disposition, if the result is a file to save
	field       *sim.Field // a grid job's levels, for its map
}

type progressFunc func(stage string, done, total int)

type work func(ctx context.Context, progress progressFunc) (output, error)

type job struct {
	work   work
	ctx    context.Context
	cancel context.CancelCauseFunc

	mu      sync.Mutex
	st      Status
	out     output
	changed chan struct{} // closed and replaced on every change
}

// status returns the job's status and a channel that is closed at its
// next change.
func (j *job) status() (Status, <-chan struct{}) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.st, j.changed
}

func (j *job) update(f func(*Status)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	f(&j.st)
	j.st.Seq++
	close(j.changed)
	j.changed = make(chan struct{})
}

// finish stores the output and the final state under one lock, so anyone
// who sees the final state also sees the output.
func (j *job) finish(state State, msg string, out output) {
	now := time.Now().UTC()
	j.update(func(st *Status) {
		j.out = out
		st.State, st.Error, st.Finished = state, msg, &now
		// The closure holds the job's inputs, a whole decoded scene for
		// an experiment, which a finished job has no more use for. Only
		// the goroutine running the job, or one holding the pool's lock
		// while the job is still queued, gets here, so this does not race
		// with the worker's read of it.
		j.work = nil
	})
}

var (
	errBusy     = errors.New("too many jobs are waiting; cancel one or try again later")
	errClosed   = errors.New("the server is shutting down")
	errCanceled = errors.New("cancelled")
)

// jobs runs jobs on a fixed number of workers, in the order they were
// submitted, with a bounded queue and a bounded memory of past jobs.
type jobs struct {
	mu      sync.Mutex
	cond    *sync.Cond // signalled when pending grows or the pool closes
	pending []*job
	all     map[string]*job
	order   []*job // oldest first
	queued  int
	kept    int
	closed  bool
	quit    chan struct{}
	wg      sync.WaitGroup
}

func newJobs(running, queued, kept int) *jobs {
	m := &jobs{all: map[string]*job{}, queued: queued, kept: kept, quit: make(chan struct{})}
	m.cond = sync.NewCond(&m.mu)
	for range running {
		m.wg.Go(m.worker)
	}
	return m
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	return hex.EncodeToString(b[:])
}

// submit queues a job. Any unfinished job with the same non-empty key is
// cancelled first, so it never runs or stops running.
func (m *jobs) submit(kind, key string, w work) (*job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, errClosed
	}
	id := newID()
	// Work out whether there will be room before cancelling anything, so
	// a refused job does not also stop the one it was meant to replace.
	// A replaced job that is still queued leaves the queue at once and
	// becomes finished, so it makes room in both.
	var replaced []*job
	freed := 0
	for _, old := range m.order {
		if key != "" && old.st.Key == key {
			if s, _ := old.status(); !s.State.final() {
				replaced = append(replaced, old)
				if slices.Contains(m.pending, old) {
					freed++
				}
			}
		}
	}
	if len(m.pending)-freed >= m.queued {
		return nil, errBusy
	}
	if len(m.order) >= m.kept && freed == 0 && !slices.ContainsFunc(m.order, func(j *job) bool { s, _ := j.status(); return s.State.final() }) {
		return nil, errBusy
	}
	for _, old := range replaced {
		m.stopLocked(old, fmt.Errorf("replaced by job %s", id))
	}
	for len(m.order) >= m.kept {
		i := slices.IndexFunc(m.order, func(j *job) bool { s, _ := j.status(); return s.State.final() })
		if i < 0 {
			return nil, errBusy
		}
		delete(m.all, m.order[i].st.ID)
		m.order = slices.Delete(m.order, i, i+1)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	j := &job{work: w, ctx: ctx, cancel: cancel, changed: make(chan struct{}),
		st: Status{ID: id, Kind: kind, Key: key, State: Queued, Created: time.Now().UTC()}}
	m.all[id] = j
	m.order = append(m.order, j)
	m.pending = append(m.pending, j)
	m.cond.Signal()
	return j, nil
}

func (m *jobs) get(id string) (*job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.all[id]
	return j, ok
}

func (m *jobs) list() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(m.order))
	for _, j := range m.order {
		s, _ := j.status()
		out = append(out, s)
	}
	return out
}

// stop cancels a job. A queued job is taken off the queue at once; a
// running one stops at its next cancellation check.
func (m *jobs) stop(j *job, cause error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopLocked(j, cause)
}

func (m *jobs) stopLocked(j *job, cause error) {
	j.cancel(cause)
	if i := slices.Index(m.pending, j); i >= 0 {
		m.pending = slices.Delete(m.pending, i, i+1)
		j.finish(Cancelled, cause.Error(), output{})
	}
}

func (m *jobs) worker() {
	for {
		m.mu.Lock()
		for len(m.pending) == 0 && !m.closed {
			m.cond.Wait()
		}
		if m.closed {
			m.mu.Unlock()
			return
		}
		j := m.pending[0]
		m.pending = m.pending[1:]
		now := time.Now().UTC()
		j.update(func(st *Status) { st.State, st.Started = Running, &now })
		m.mu.Unlock()
		m.run(j)
	}
}

func (m *jobs) run(j *job) {
	defer func() {
		if p := recover(); p != nil {
			// A bug in the engine fails the job, not the server.
			j.finish(Failed, fmt.Sprintf("internal error: %v", p), output{})
			j.cancel(nil)
		}
	}()
	progress := func(stage string, done, total int) {
		j.update(func(st *Status) { st.Stage, st.Done, st.Total = stage, done, total })
	}
	out, err := j.work(j.ctx, progress)
	switch {
	case j.ctx.Err() != nil:
		j.finish(Cancelled, context.Cause(j.ctx).Error(), output{})
	case err != nil:
		j.finish(Failed, err.Error(), output{})
	default:
		j.finish(Done, "", out)
	}
	j.cancel(nil) // release the context
}

// close cancels everything, wakes the workers and every event stream, and
// waits for running jobs to return.
func (m *jobs) close() {
	m.mu.Lock()
	if !m.closed {
		m.closed = true
		for _, j := range m.order {
			if s, _ := j.status(); !s.State.final() {
				m.stopLocked(j, errClosed)
			}
		}
		close(m.quit)
		m.cond.Broadcast()
	}
	m.mu.Unlock()
	m.wg.Wait()
}

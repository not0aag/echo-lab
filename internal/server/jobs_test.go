package server

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRefusedReplacementLeavesTheOldJob(t *testing.T) {
	m := newJobs(1, 1, 10)
	defer m.close()
	release := make(chan struct{})
	block := func(ctx context.Context, _ progressFunc) (output, error) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return output{}, nil
	}
	a, err := m.submit("grid", "k", block)
	if err != nil {
		t.Fatal(err)
	}
	for s, _ := a.status(); s.State != Running; s, _ = a.status() {
		time.Sleep(time.Millisecond)
	}
	if _, err := m.submit("grid", "", block); err != nil { // fills the queue
		t.Fatal(err)
	}
	if _, err := m.submit("grid", "k", block); !errors.Is(err, errBusy) {
		t.Fatalf("a full queue took a job: %v", err)
	}
	if s, _ := a.status(); s.State != Running {
		t.Errorf("the refused job stopped the one it would have replaced: %s %q", s.State, s.Error)
	}

	// A replacement for a queued job takes its place in the queue.
	m2 := newJobs(1, 1, 10)
	defer m2.close()
	c, err := m2.submit("grid", "", block)
	if err != nil {
		t.Fatal(err)
	}
	for s, _ := c.status(); s.State != Running; s, _ = c.status() {
		time.Sleep(time.Millisecond)
	}
	b, err := m2.submit("grid", "k", block)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m2.submit("grid", "k", block); err != nil {
		t.Fatalf("replacing a queued job: %v", err)
	}
	if s, _ := b.status(); s.State != Cancelled {
		t.Errorf("the replaced job is %s", s.State)
	}
	close(release)
}

func TestFinishedJobDropsItsWork(t *testing.T) {
	m := newJobs(1, 1, 10)
	defer m.close()
	j, err := m.submit("grid", "", func(context.Context, progressFunc) (output, error) { return output{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	for s, ch := j.status(); !s.State.final(); s, ch = j.status() {
		<-ch
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.work != nil {
		t.Error("a finished job still holds its work")
	}
}

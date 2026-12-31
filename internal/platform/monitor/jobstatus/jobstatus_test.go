package jobstatus

import (
	"errors"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newReg() (*Registry, *fakeClock) {
	clk := &fakeClock{t: time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)}
	return NewRegistry(clk), clk
}

func find(t *testing.T, r *Registry, name string) Job {
	t.Helper()
	for _, j := range r.Snapshot() {
		if j.Name == name {
			return j
		}
	}
	t.Fatalf("job %q not in snapshot", name)
	return Job{}
}

func TestRegistry_RegisteredJobShowsBeforeItRuns(t *testing.T) {
	r, _ := newReg()
	r.Register("b")
	r.Register("a")
	got := r.Snapshot()
	if len(got) != 2 || got[0].Name != "a" || got[1].Name != "b" {
		t.Fatalf("snapshot = %+v, want a then b", got)
	}
	if got[0].Runs != 0 || !got[0].StartedAt.IsZero() {
		t.Fatalf("job ran before Start: %+v", got[0])
	}
}

func TestRegistry_StartFinishRecordsDurationAndRuns(t *testing.T) {
	r, clk := newReg()
	r.Start("sync")
	if j := find(t, r, "sync"); !j.Running {
		t.Fatal("job not running after Start")
	}
	clk.Advance(3 * time.Second)
	r.Finish("sync", nil)
	j := find(t, r, "sync")
	if j.Running || j.Runs != 1 || j.Duration != 3*time.Second || j.LastError != "" {
		t.Fatalf("job = %+v", j)
	}
}

func TestRegistry_ErrorIsKeptUntilNextSuccess(t *testing.T) {
	r, clk := newReg()
	r.Start("sync")
	r.Finish("sync", errors.New("pokeapi down"))
	j := find(t, r, "sync")
	if j.LastError != "pokeapi down" || j.LastErrorAt.IsZero() {
		t.Fatalf("job = %+v", j)
	}
	clk.Advance(time.Minute)
	r.Start("sync")
	r.Finish("sync", nil)
	j = find(t, r, "sync")
	if j.LastError != "" {
		t.Fatalf("LastError = %q after a success, want empty", j.LastError)
	}
	if j.LastErrorAt.IsZero() {
		t.Fatal("LastErrorAt should remember when it last failed")
	}
}

func TestRegistry_SetNextIn(t *testing.T) {
	r, clk := newReg()
	r.SetNextIn("cleanup", time.Hour)
	if got, want := find(t, r, "cleanup").NextRun, clk.Now().Add(time.Hour); !got.Equal(want) {
		t.Fatalf("NextRun = %v, want %v", got, want)
	}
}

func TestRegistry_NilIsNoop(t *testing.T) {
	var r *Registry
	r.Register("x")
	r.Start("x")
	r.Finish("x", errors.New("e"))
	r.SetNext("x", time.Now())
	r.SetNextIn("x", time.Second)
	if r.Snapshot() != nil {
		t.Fatal("nil registry returned a snapshot")
	}
}

func TestRegistry_ConcurrentUseIsSafe(t *testing.T) {
	r, _ := newReg()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				r.Start("j")
				r.Finish("j", nil)
				r.Snapshot()
			}
		}()
	}
	wg.Wait()
	if got := find(t, r, "j").Runs; got != 800 {
		t.Fatalf("Runs = %d, want 800", got)
	}
}

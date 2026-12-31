// Package jobstatus is an in-memory registry of background job runs for the
// /admin dashboard (docs/design.md §8b). Nothing is persisted: a restart resets it.
//
// Every method is safe on a nil *Registry (it does nothing), so a job built
// without a registry (most tests) needs no special case.
package jobstatus

import (
	"sort"
	"sync"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
)

// Job is the state of one background job.
type Job struct {
	Name        string
	Runs        int64
	Running     bool
	StartedAt   time.Time     // start of the latest run (zero = never ran)
	FinishedAt  time.Time     // end of the latest finished run (zero = none yet)
	Duration    time.Duration // duration of the latest finished run
	LastError   string        // error of the latest finished run ("" = it succeeded)
	LastErrorAt time.Time     // when LastError was recorded (zero = never failed)
	NextRun     time.Time     // zero = unknown
}

// Registry holds the jobs by name.
//
// Bảng trạng thái cho trang Overview: các job ghi vào, dashboard đọc ra, nên cần mutex.
type Registry struct {
	clk  clock.Clock
	mu   sync.Mutex
	jobs map[string]*Job
}

// NewRegistry returns an empty registry timed by clk.
func NewRegistry(clk clock.Clock) *Registry {
	return &Registry{clk: clk, jobs: map[string]*Job{}}
}

func (r *Registry) job(name string) *Job {
	j := r.jobs[name]
	if j == nil {
		j = &Job{Name: name}
		r.jobs[name] = j
	}
	return j
}

// Register lists a job that has not run yet, so the dashboard shows it.
func (r *Registry) Register(name string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.job(name)
}

// Start marks a run of name as started.
func (r *Registry) Start(name string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.job(name)
	j.Running, j.StartedAt = true, r.clk.Now()
}

// Finish marks the current run of name as finished; err (may be nil) is
// remembered as the latest error. The latest error is cleared by the next
// successful run.
func (r *Registry) Finish(name string, err error) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.job(name)
	now := r.clk.Now()
	j.Running, j.FinishedAt, j.Runs = false, now, j.Runs+1
	if !j.StartedAt.IsZero() {
		j.Duration = now.Sub(j.StartedAt)
	}
	if err != nil {
		j.LastError, j.LastErrorAt = err.Error(), now
	} else {
		j.LastError = ""
	}
}

// SetNext records when name is expected to run next.
func (r *Registry) SetNext(name string, at time.Time) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.job(name).NextRun = at
}

// SetNextIn records that name is expected to run again after d.
func (r *Registry) SetNextIn(name string, d time.Duration) {
	if r == nil {
		return
	}
	r.SetNext(name, r.clk.Now().Add(d))
}

// Snapshot returns a copy of every job, sorted by name.
func (r *Registry) Snapshot() []Job {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Job, 0, len(r.jobs))
	for _, j := range r.jobs {
		out = append(out, *j)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

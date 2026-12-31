package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type slowJob struct{ stopped *atomic.Int32 }

func (j slowJob) Run(ctx context.Context) {
	<-ctx.Done()
	time.Sleep(20 * time.Millisecond)
	j.stopped.Add(1)
}

func TestJobGroup_StopWaitsForEveryJob(t *testing.T) {
	var stopped atomic.Int32
	runJobs(t.Context(), []job{slowJob{&stopped}, slowJob{&stopped}, slowJob{&stopped}}).stop()
	if n := stopped.Load(); n != 3 {
		t.Fatalf("stop returned with %d of 3 jobs finished", n)
	}
}

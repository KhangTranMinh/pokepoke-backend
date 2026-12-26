package form

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func TestOnceRuns_ARepeatWaitsForTheFirstRun(t *testing.T) {
	var o OnceRuns
	release, entered := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _, _ = o.Do(context.Background(), "k", func() (any, error) { close(entered); <-release; return 7, nil })
	}()
	<-entered
	if _, ok := o.Result("k"); ok || !o.Started("k") {
		t.Error("a running run has no result yet")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := o.Do(cancelled, "k", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled wait: %v", err)
	}
	close(release)
	res, first, err := o.Do(context.Background(), "k", nil)
	wg.Wait()
	if res != 7 || first || err != nil {
		t.Errorf("repeat: %v %v %v", res, first, err)
	}
}

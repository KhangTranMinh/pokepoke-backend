package journey

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
)

// FunnelResult is a funnel and how it was made.
type FunnelResult struct {
	Computed
	*Funnel
}

// Funnel counts who did the steps in order, step 1 inside the range and the
// others within window of it (they may fall after the range).
func (s *Service) Funnel(ctx context.Context, f Filter, steps []string, window time.Duration) (FunnelResult, error) {
	if len(steps) < FunnelMinSteps || len(steps) > FunnelMaxSteps {
		return FunnelResult{}, fmt.Errorf("a funnel has %d to %d steps, not %d", FunnelMinSteps, FunnelMaxSteps, len(steps))
	}
	key := strings.Join(append([]string{"funnel", f.From, f.To, f.Platform, f.Data, window.String()}, steps...), "|")
	v, err := s.cachedOr(ctx, key, func(ctx context.Context) (any, error) {
		since, until := f.Bounds()
		var names []string
		for _, st := range steps {
			if n := eventName(st); !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
		evs, c, err := s.load(ctx, f, since, min(until+window.Milliseconds(), s.clk.Now().Add(events.MaxFuture).UnixMilli()+1), names)
		if err != nil {
			return nil, err
		}
		return FunnelResult{Computed: c, Funnel: buildFunnel(evs, steps, window, until, f.Platform)}, nil
	})
	if err != nil {
		return FunnelResult{}, err
	}
	return v.(FunnelResult), nil
}

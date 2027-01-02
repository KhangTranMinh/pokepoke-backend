package journey

import (
	"context"
	"strconv"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
)

// FlowResult is a flow diagram and how it was made.
type FlowResult struct {
	Computed
	*Flow
}

// Flow follows the visits of the range that contain anchor.
func (s *Service) Flow(ctx context.Context, f Filter, anchor string, reverse bool) (FlowResult, error) {
	key := strings.Join([]string{"flow", f.From, f.To, f.Platform, f.Data, anchor, strconv.FormatBool(reverse)}, "|")
	v, err := s.cachedOr(ctx, key, func(ctx context.Context) (any, error) {
		since, until := f.Bounds()
		evs, c, err := s.load(ctx, f, since, until, events.Names())
		if err != nil {
			return nil, err
		}
		return FlowResult{Computed: c, Flow: buildFlow(evs, anchor, reverse, f.Platform)}, nil
	})
	if err != nil {
		return FlowResult{}, err
	}
	return v.(FlowResult), nil
}

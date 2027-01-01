package campaign

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// SegmentUsage names the campaigns that keep a segment from being deleted
// (segment.WithUsage). Ended ones do not.
func SegmentUsage(ctx context.Context, tx *sql.Tx, id int64) ([]string, error) {
	names, err := sqlc.New(tx).CampaignNamesUsingSegment(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("campaigns using segment: %w", err)
	}
	for i, n := range names {
		names[i] = "campaign “" + strings.TrimSpace(n) + "”"
	}
	return names, nil
}

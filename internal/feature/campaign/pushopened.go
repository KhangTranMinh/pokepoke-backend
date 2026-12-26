package campaign

// App báo push_opened với messageId (api.md §15.3, §21.4): ghi lên tin push của đúng user đó (B43 đếm mở), và bỏ
// bản in-app cùng lần gửi nếu chưa hiện, để không hiện lại đúng tin vừa bấm.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// PushOpened runs inside the transaction that stores the event. A message that
// is not userID's is ignored. after, when not nil, is for after the commit.
func (s *Service) PushOpened(ctx context.Context, tx *sql.Tx, userID, messageID string) (func(), error) {
	q := sqlc.New(tx)
	m, err := q.GetPushMessage(ctx, sqlc.GetPushMessageParams{ID: messageID, UserID: userID})
	if errors.Is(err, sql.ErrNoRows) || err == nil && m.ClickedAt != 0 {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("opened push: %w", err)
	}
	now := millis(s.clk.Now())
	if _, err := q.MarkMessageClicked(ctx, sqlc.MarkMessageClickedParams{ID: messageID, At: now}); err != nil {
		return nil, fmt.Errorf("mark opened: %w", err)
	}
	if err := q.CancelEntryChannel(ctx, sqlc.CancelEntryChannelParams{EntryID: m.EntryID, Channel: channelInApp, Reason: ReasonOpenedPush, At: now}); err != nil {
		return nil, fmt.Errorf("cancel in-app: %w", err)
	}
	return func() { s.refresh(ctx, userID) }, nil
}

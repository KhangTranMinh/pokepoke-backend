package campaign

// "Gửi thử" cho tài khoản test. Tin thử không tính vào số liệu, không cần chiến dịch đang chạy.

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/google/uuid"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db/sqlc"
)

// SendTest sends the campaign's message to a test account now, on the channels
// asked for (of those the campaign has).
func (s *Service) SendTest(ctx context.Context, id int64, userID string, inApp, push bool) error {
	now := millis(s.clk.Now())
	err := s.store.InTx(ctx, func(tx *sql.Tx) error {
		q := sqlc.New(tx)
		c, err := getRow(ctx, q, id)
		if err != nil {
			return err
		}
		if state, err := q.GetCrmState(ctx); err != nil {
			return err
		} else if state.Stopped != 0 {
			return ErrStopped
		}
		if !inApp && !push || inApp && c.ChannelInapp == 0 || push && c.ChannelPush == 0 {
			return ErrChannel
		}
		if err := testUser(ctx, q, userID); err != nil {
			return err
		}
		if push {
			devices, err := q.ListPushDevices(ctx, sqlc.ListPushDevicesParams{UserID: userID, Now: now})
			if err != nil {
				return fmt.Errorf("list devices: %w", err)
			}
			if len(devices) == 0 {
				return ErrNoDevice
			}
		}
		occurrence, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("generate occurrence: %w", err)
		}
		entry, err := q.InsertEntry(ctx, sqlc.InsertEntryParams{CampaignID: id, UserID: userID, Occurrence: "test:" + occurrence.String(),
			OccurredAt: now, DueAt: now, State: StateSent, Test: 1, DecidedAt: now, CreatedAt: now})
		if err != nil {
			return fmt.Errorf("insert test entry: %w", err)
		}
		return insertMessages(ctx, q, inApp, push, newMessage{entry, id, userID, true, now, now + c.ExpirySeconds*1000})
	})
	if err != nil {
		return fmt.Errorf("send test: %w", err)
	}
	s.refresh(ctx, userID)
	return nil
}

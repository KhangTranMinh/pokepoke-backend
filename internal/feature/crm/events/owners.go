package events

// Luật gắn user (api.md §15.1), áp cho cả sự kiện app gửi và sự kiện server ghi:
//   - biết user (Bearer / hành động của user) -> gắn vào sự kiện, và vào các sự kiện CHƯA có user của cùng
//     phiên sử dụng + cùng bản cài;
//   - không biết -> lấy user mà phiên + bản cài đó đã thuộc về (nếu có đúng một);
//   - user đã gắn không bao giờ bị đổi.

import (
	"context"
	"database/sql"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// owners answers whom the events of a session belong to, inside one transaction.
type owners struct {
	tx             *sql.Tx
	installationID string
	userID         string // the caller, "" = anonymous
	cache          map[string]string
}

func newOwners(tx *sql.Tx, installationID, userID string) *owners {
	return &owners{tx: tx, installationID: installationID, userID: userID, cache: map[string]string{}}
}

// of is the user of a new event of sessionID: the caller, else the user the
// session of this installation already belongs to.
func (o *owners) of(ctx context.Context, sessionID string) (string, error) {
	if o.userID != "" || o.installationID == "" || sessionID == "" {
		return o.userID, nil
	}
	if u, ok := o.cache[sessionID]; ok {
		return u, nil
	}
	u, err := db.SessionEventUserTx(ctx, o.tx, o.installationID, sessionID)
	if err != nil {
		return "", err
	}
	o.cache[sessionID] = u
	return u, nil
}

// attribute gives the caller to the events of sessionID that have no user.
func (o *owners) attribute(ctx context.Context, sessionID string) error {
	if o.userID == "" || o.installationID == "" || sessionID == "" {
		return nil
	}
	_, err := db.AttributeSessionEventsTx(ctx, o.tx, o.userID, o.installationID, sessionID)
	return err
}

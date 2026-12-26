// Package seed đưa dữ liệu mẫu vào database của test, mỗi file một chủ đề.
package seed

import (
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// FlagUser is the account made by Ash.
const FlagUser = "0190d0f2-0000-7000-8000-000000000001"

// Ash adds the account of Ash.
func Ash(t *testing.T, e *server.Env) {
	t.Helper()
	if err := e.DB.CreateUser(t.Context(), db.NewUser{ID: FlagUser, Email: "ash.ketchum@example.com", DisplayName: "Ash", CreatedAt: e.Clk.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
}

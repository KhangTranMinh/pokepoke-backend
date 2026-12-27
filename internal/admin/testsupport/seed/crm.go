package seed

import (
	"database/sql"
	"strconv"
	"testing"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Events puts n events of the last 30 days into the database: visits of 10
// events, 1,000 accounts and their installations.
func Events(t *testing.T, e *server.Env, n int) {
	t.Helper()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`WITH RECURSIVE i(n) AS (SELECT 0 UNION ALL SELECT n + 1 FROM i WHERE n < 999)
INSERT INTO users (id, email, display_name, created_at)
SELECT printf('0190c000-0000-7000-8000-%012d', n), printf('u%d@example.com', n), 'U', 1 FROM i`, nil},
		{`WITH RECURSIVE i(n) AS (SELECT 0 UNION ALL SELECT n + 1 FROM i WHERE n < 999)
INSERT INTO client_installations (installation_id, platform, flavor, app_version, build_number, os_version, device_model, locale, push_enabled, user_id, first_seen_at, last_seen_at)
SELECT printf('inst%04d-aaaa-bbbb-cccc-dddddddddddd', n), 'android', 'dev', '1', 1, '15', 'p', 'vi', 1, printf('0190c000-0000-7000-8000-%012d', n), 1, 1 FROM i`, nil},
		{`WITH RECURSIVE i(n) AS (SELECT 0 UNION ALL SELECT n + 1 FROM i WHERE n < ? - 1)
INSERT INTO events (id, user_id, installation_id, session_id, seq, name, source, properties, occurred_at, received_at)
SELECT printf('event%07d-aaaa-bbbb-cccc-dddddddd', n),
  printf('0190c000-0000-7000-8000-%012d', (n / 10) % 1000),
  printf('inst%04d-aaaa-bbbb-cccc-dddddddddddd', (n / 10) % 1000),
  printf('sess%07d-aaaa-bbbb-cccc-ddddddddd', n / 10), n % 10 + 1,
  CASE n % 10 WHEN 0 THEN 'app_opened' WHEN 3 THEN 'cart_added' WHEN 9 THEN 'reward_redeemed' ELSE 'screen_viewed' END, 'client',
  CASE WHEN n % 10 IN (0, 3, 9) THEN '{}' ELSE printf('{"screen":"%s"}', CASE (n / 7) % 7 WHEN 0 THEN 'home' WHEN 1 THEN 'rewards' WHEN 2 THEN 'cart' WHEN 3 THEN 'quiz' WHEN 4 THEN 'chatbot' WHEN 5 THEN 'details' ELSE 'profile' END) END,
  ? - (n / 10) * ? - (10 - n % 10) * 1000, 1
FROM i`, []any{n, e.Clk.Now().UnixMilli(), (29 * 24 * time.Hour).Milliseconds() / int64(n/10)}},
	} {
		if _, err := e.DB.Write.ExecContext(t.Context(), q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
}

// JourneyUser is the account made by Journey.
const JourneyUser = "0190c000-0000-7000-8000-000000000001"

// Journey makes one account with a visit on the day of the fake clock.
func Journey(t *testing.T, e *server.Env) {
	t.Helper()
	if err := e.DB.CreateUser(t.Context(), db.NewUser{ID: JourneyUser, Email: "walker@example.com", DisplayName: "Walker", CreatedAt: e.Clk.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	steps := [][2]string{{"app_opened", "{}"}, {"screen_viewed", `{"screen":"rewards"}`}, {"screen_viewed", `{"screen":"rewards"}`},
		{"cart_added", `{"rewardId":1,"price":10}`}, {"screen_viewed", `{"screen":"cart"}`}}
	err := e.DB.InTx(t.Context(), func(tx *sql.Tx) error {
		for i, s := range steps {
			at := e.Clk.Now().Add(time.Duration(i-10) * time.Minute).UnixMilli()
			if _, err := db.InsertEventTx(t.Context(), tx, db.Event{ID: "e" + strconv.Itoa(i), UserID: JourneyUser, InstallationID: "inst-1",
				SessionID: "sess-1", Seq: int64(i + 1), Name: s[0], Source: "client", Properties: s[1], OccurredAt: at, ReceivedAt: at}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.DB.UpsertInstallation(t.Context(), db.Installation{ID: "inst-1", Platform: "android", Flavor: "dev", AppVersion: "1.5.0",
		BuildNumber: 1, OSVersion: "15", DeviceModel: "Pixel 9", Locale: "vi", PushEnabled: true, UserID: JourneyUser}, e.Clk.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
}

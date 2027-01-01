package segment

// Ghép SQL. Mọi chuỗi ở đây là hằng viết sẵn; thứ người vận hành chọn / gõ chỉ đi vào args. Điều kiện nhìn một
// dòng của `users u`. Thiết bị: "bản cài gần nhất" (last_seen_at) cho nền tảng, phiên bản, ngôn ngữ.

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/release/appconfig"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/clock"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// pushReachable is the ONE place that says which account can receive a push: a
// real account with a registered device token, on an installation whose latest
// heartbeat does not say notifications are off (or that it is not Android).
// Demo accounts never; iOS registers no token. The push job asks the same of
// each device (query ListPushDevices).
const pushReachable = `(u.demo = 0 AND EXISTS (SELECT 1 FROM device_tokens k WHERE k.user_id = u.id
  AND NOT EXISTS (SELECT 1 FROM client_installations p WHERE p.installation_id = k.installation_id
    AND (p.push_enabled = 0 OR p.platform <> 'android'))))`

// PushMeaning is pushReachable in words, shown next to the number.
const PushMeaning = "real accounts with a registered Android device that has not turned notifications off. " +
	"iOS has no push, demo accounts never get one."

// latestDevice reads one column of the installation seen last.
func latestDevice(column string) string {
	return "COALESCE((SELECT d." + column + " FROM client_installations d WHERE d.user_id = u.id" +
		" ORDER BY d.last_seen_at DESC, d.installation_id LIMIT 1), '')"
}

type builder struct {
	sql      strings.Builder
	args     []any
	now      time.Time
	versions []string // the app versions that exist
}

func (b *builder) write(s string, args ...any) {
	b.sql.WriteString(s)
	b.args = append(b.args, args...)
}

// compile turns d into a filter evaluated at now. It refuses an invalid d.
func compile(d Definition, now time.Time, versions []string) (db.SegmentFilter, error) {
	if err := d.Validate(); err != nil {
		return db.SegmentFilter{}, err
	}
	b := &builder{now: now, versions: versions}
	if err := b.node(d.Root); err != nil {
		return db.SegmentFilter{}, err
	}
	return db.SegmentFilter{Where: b.sql.String(), Args: b.args}, nil
}

func (b *builder) node(n Node) error {
	if !n.IsGroup() {
		return b.condition(n)
	}
	join := " AND "
	if n.Match == MatchAny {
		join = " OR "
	}
	b.write("(")
	for i, item := range n.Items {
		if i > 0 {
			b.write(join)
		}
		if err := b.node(item); err != nil {
			return err
		}
	}
	b.write(")")
	return nil
}

func not(yes bool) string {
	if yes {
		return "NOT "
	}
	return ""
}

func (b *builder) condition(n Node) error {
	switch n.Type {
	case TypePlan:
		// A running plan, as payment.Service.CurrentPlan reads it.
		b.write(not((n.Value == PlanNone) != (n.Op == OpIsNot)))
		b.write("EXISTS (SELECT 1 FROM subscriptions s WHERE s.user_id = u.id AND s.status <> ?"+
			" AND NOT (s.status = ? AND s.period_end <= ?)", payment.SubscriptionExpired, payment.SubscriptionCanceled, b.now.UnixMilli())
		if n.Value != PlanNone {
			b.write(" AND s.plan_id = ?", n.Value)
		}
		b.write(")")
	case TypeCredit:
		op := map[string]string{OpAtLeast: ">=", OpAtMost: "<=", OpExactly: "="}[n.Op]
		b.write("EXISTS (SELECT 1 FROM credit_accounts c WHERE c.user_id = u.id AND c.balance "+op+" ?)", n.Number)
	case TypePlatform:
		b.write(latestDevice("platform")+equals(n.Op)+"?", n.Value)
	case TypeLanguage:
		b.write("substr(lower("+latestDevice("locale")+"), 1, 2)"+equals(n.Op)+"?", n.Value)
	case TypeAppVersion:
		// Versions do not sort as text: pick the existing ones that qualify.
		want, _ := appconfig.ParseVersion(n.Value) // validated
		match := []string{}
		for _, s := range b.versions {
			v, ok := appconfig.ParseVersion(s)
			if !ok {
				continue
			}
			c := v.Compare(want)
			if n.Op == OpAtLeast && c >= 0 || n.Op == OpBelow && c < 0 || n.Op == OpExactly && c == 0 {
				match = append(match, s)
			}
		}
		list, err := json.Marshal(match)
		if err != nil {
			return fmt.Errorf("app versions: %w", err)
		}
		b.write(latestDevice("app_version")+" IN (SELECT value FROM json_each(?))", string(list))
	case TypeRegistered:
		switch n.Op {
		case OpOnOrAfter, OpBefore:
			day, err := time.ParseInLocation(dayLayout, n.Value, clock.Vietnam)
			if err != nil {
				return fmt.Errorf("registration date: %w", err)
			}
			op := ">="
			if n.Op == OpBefore {
				op = "<"
			}
			b.write("u.created_at "+op+" ?", day.UnixMilli())
		case OpWithinDays:
			b.write("u.created_at >= ?", b.daysAgo(n.Number))
		default:
			b.write("u.created_at < ?", b.daysAgo(n.Number))
		}
	case TypeDid:
		b.event(n, n.Times)
	case TypeNotDone:
		b.write("NOT ")
		b.event(n, 1)
	default:
		return fmt.Errorf("unknown condition %q", n.Type) // Validate has refused it
	}
	return nil
}

func equals(op string) string {
	if op == OpIsNot {
		return " <> "
	}
	return " = "
}

func (b *builder) daysAgo(days int) int64 {
	return b.now.Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
}

// event is "at least times events of the step in the last n.Days days". The
// OFFSET stops reading at the event that decides it. Index events_user_name.
func (b *builder) event(n Node, times int) {
	name, key, detail := journey.StepEvent(n.Event)
	b.write("EXISTS (SELECT 1 FROM events e WHERE e.user_id = u.id AND e.name = ? AND e.occurred_at >= ?", name, b.daysAgo(n.Days))
	switch key {
	case "screen":
		b.write(" AND json_extract(e.properties, '$.screen') = ?", detail)
	case "kind":
		b.write(" AND json_extract(e.properties, '$.kind') = ?", detail)
	}
	b.write(" LIMIT 1 OFFSET ?)", times-1)
}

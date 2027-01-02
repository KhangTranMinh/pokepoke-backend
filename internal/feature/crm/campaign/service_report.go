package campaign

// Báo cáo một chiến dịch. Luật (docs/design.md §13.8):
//   - đơn vị là NGƯỜI. Một người vào nhiều lần được tính một lần, theo lần quyết định 'sent' / 'control' đầu tiên
//     (nhóm đối chứng cố định theo user nên không đổi nhóm);
//   - chuyển đổi = sự kiện đích trong [decided_at, decided_at + 24 giờ], cùng mốc cho cả hai nhóm;
//   - nhóm "gửi" gồm mọi người được chọn gửi, nhận được hay không (intention to treat): nhóm đối chứng được rút
//     trước giờ yên lặng, giới hạn và tin bị bỏ;
//   - người chưa đủ 24 giờ, và người có quyết định cũ hơn thời hạn giữ sự kiện, không vào tỉ lệ;
//   - bỏ tin thử, tài khoản test (không bao giờ vào đối chứng) và tài khoản giả.

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

const (
	// ConversionWindow is how long after the decision the goal counts.
	ConversionWindow = 24 * time.Hour
	// MinGroup is the smallest group whose rate means something.
	MinGroup = 100
)

// Group is the people assigned to one side.
type Group struct {
	People    int64
	Measured  int64 // whose 24 hours are over and whose events are still kept
	Converted int64 // of the measured ones
	Open      int64 // 24 hours not over yet
	Expired   int64 // decided before the events that are kept
}

// Count is people with one reason.
type Count struct {
	Reason string
	People int64
}

// Channel is what happened on one channel to the people of the sent group.
type Channel struct {
	Made      int64 // a message was made for them
	Delivered int64 // in-app: shown; push: accepted by FCM
	Acted     int64 // in-app: clicked; push: opened
	Unknown   int64 // push: nobody knows whether FCM got it
	Waiting   int64
	Lost      []Count // never delivered, by reason
	// ActedMeasured and ActedConverted are the goal among those who acted.
	ActedMeasured, ActedConverted int64
}

// Report is the numbers of one campaign, in people.
type Report struct {
	Campaign      Campaign
	Eligible      int64 // = Sent + Control + Waiting + Blocked
	Sent, Control Group
	Waiting       int64 // not decided yet
	Blocked       int64
	BlockedBy     []Count
	InApp, Push   Channel
}

// Report counts one campaign, or ErrNotFound.
func (s *Service) Report(ctx context.Context, id int64) (Report, error) {
	c, err := s.Get(ctx, id)
	if err != nil {
		return Report{}, err
	}
	now := s.clk.Now()
	q := db.CampaignReportQuery{CampaignID: id, Window: ConversionWindow.Milliseconds(), Now: millis(now), Cutoff: millis(now.Add(-events.Retention))}
	if c.Goal != "" {
		q.Name, q.Key, q.Detail = journey.StepEvent(c.Goal)
	}
	rows, err := s.store.CampaignReport(ctx, q)
	if err != nil {
		return Report{}, fmt.Errorf("report: %w", err)
	}
	r := Report{Campaign: c}
	for _, row := range rows {
		switch row.Section {
		case channelInApp:
			r.InApp.add(row)
		case channelPush:
			r.Push.add(row)
		default:
			r.addPeople(row)
		}
	}
	for _, list := range [][]Count{r.BlockedBy, r.InApp.Lost, r.Push.Lost} {
		slices.SortStableFunc(list, func(a, b Count) int { return int(b.People - a.People) })
	}
	return r, nil
}

func (r *Report) addPeople(row db.CampaignReportRow) {
	r.Eligible += row.People
	g := Group{row.People, row.Measured, row.Converted, row.StillOpen, row.BeyondEventsRetention}
	switch row.Key {
	case StateSent:
		r.Sent = g
	case StateControl:
		r.Control = g
	case StateWaiting:
		r.Waiting = row.People
	default:
		r.Blocked += row.People
		r.BlockedBy = append(r.BlockedBy, Count{row.Reason, row.People})
	}
}

func (c *Channel) add(row db.CampaignReportRow) {
	c.Made += row.People
	switch row.Key {
	case "acted":
		c.Acted += row.People
		c.Delivered += row.People
		c.ActedMeasured, c.ActedConverted = row.Measured, row.Converted
	case "shown":
		c.Delivered += row.People
	case "unknown":
		c.Unknown += row.People
	case "waiting":
		c.Waiting += row.People
	default:
		c.Lost = append(c.Lost, Count{row.Reason, row.People})
	}
}

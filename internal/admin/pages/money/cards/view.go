package cards

// Một thẻ và một dòng lịch sử thẻ như trang hiển thị.

import (
	"fmt"
	"strings"
	"time"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/format"
	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/sharedui/widget"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

type cardView struct {
	db.VirtualCard
	Number, Expiry, Result string
}

var cardResults = map[payment.Behaviour]string{
	payment.BehaviourSuccess:         "Succeeds while the balance lasts",
	payment.BehaviourDeclined:        "Always declined",
	payment.BehaviourExpired:         "Card expired",
	payment.BehaviourOTP:             "Asks for the one-time code",
	payment.BehaviourSlow:            "Slow: succeeds after about 10 seconds",
	payment.BehaviourRenewalDeclined: "First payment succeeds, renewals are declined",
}

func newCardView(c db.VirtualCard) cardView {
	v := cardView{VirtualCard: c, Expiry: fmt.Sprintf("%02d/%02d", c.ExpiryMonth, c.ExpiryYear%100), Result: cardResults[payment.Behaviour(c.Behaviour)]}
	var groups []string
	for n := c.Number; n != ""; {
		k := min(4, len(n))
		groups, n = append(groups, n[:k]), n[k:]
	}
	v.Number = strings.Join(groups, " ")
	return v
}

type cardLine struct {
	db.VirtualCardEntry
	At       time.Time
	What     string
	User     string // masked email
	State    widget.Pill
	Declined bool
}

func newCardLine(e db.VirtualCardEntry) cardLine {
	l := cardLine{VirtualCardEntry: e, At: format.MsTime(e.CreatedAt), State: widget.Pill{Tone: "ok", Text: "succeeded"}}
	switch e.Kind {
	case payment.KindOpening:
		l.What = "Initial balance"
	case payment.KindTopUp:
		l.What = "Top up by " + e.Actor
	case payment.KindReset:
		l.What = "Balance set back by " + e.Actor
	case payment.KindRefund:
		l.What = "Refund " + e.Product
		l.State = widget.Pill{Tone: "info", Text: "refund"}
	case payment.KindCharge:
		l.What = "Payment " + e.Product
		if e.Renewal {
			l.What = "Renewal " + e.Product
		}
	}
	if e.Email != "" {
		l.User = format.MaskEmail(e.Email)
	}
	if e.Status == string(payment.StatusDeclined) {
		l.Declined, l.State = true, widget.Pill{Tone: "bad", Text: e.FailureCode}
	}
	return l
}

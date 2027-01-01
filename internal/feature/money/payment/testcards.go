package payment

// Chọn thẻ thử trên trang /pay: hộp thoại liệt kê thẻ ảo, bấm một thẻ (?card=<id>) thì server vẽ lại trang với form đã
// điền; bước OTP cũng điền sẵn mã. Không JavaScript: hộp thoại là thuộc tính popover của HTML. Prod không có.

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/httpx"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/text"
)

// TestCards lists the cards the page offers to fill in (implemented by *VirtualGateway).
type TestCards interface {
	Cards(ctx context.Context) ([]db.VirtualCard, error)
}

// testCard is a card as the page shows it and types it into the form.
type testCard struct {
	ID                                 int64
	Last4, Number, Holder, Expiry, CVV string
	Result, Balance                    string
}

func newTestCard(c db.VirtualCard, t pageText) testCard {
	number := c.Number
	for i := len(number) - 4; i > 0; i -= 4 {
		number = number[:i] + " " + number[i:]
	}
	return testCard{
		ID: c.ID, Last4: c.Last4(), Number: number, Holder: c.Holder, CVV: c.CVV,
		Expiry: fmt.Sprintf("%02d/%02d", c.ExpiryMonth, c.ExpiryYear%100),
		Result: t.CardResults[Behaviour(c.Behaviour)], Balance: text.VND(c.Balance),
	}
}

// offerCards adds the cards to the card form, the one asked for typed in, and
// the code to the code form. The page works without them, so a failure is only logged.
func (pg *PayPage) offerCards(r *http.Request, p db.Payment, d *pageData) {
	if pg.cards == nil || (d.View != viewCard && d.View != viewCode) {
		return
	}
	cards, err := pg.cards.Cards(r.Context())
	if err != nil {
		pg.log.ErrorContext(r.Context(), "payment page: test cards failed", "requestId", httpx.RequestIDFrom(r.Context()), "error", err)
		return
	}
	picked := r.URL.Query().Get("card")
	for _, c := range cards {
		if d.View == viewCode {
			if c.ID == p.CardID {
				d.Code = c.OTP
			}
			continue
		}
		v := newTestCard(c, d.T)
		d.Cards = append(d.Cards, v)
		if strconv.FormatInt(c.ID, 10) == picked {
			d.Picked = v
		}
	}
}

package seed

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/admin/testsupport/server"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
)

// Dialogs puts one item on every list that opens items in a dialog.
func Dialogs(t *testing.T, e *server.Env, c *http.Cookie) {
	t.Helper()
	Ash(t, e)
	Catalog(t, e)
	Plan(t, e)
	Sale(t, e, SaleA, payment.TransactionSucceeded)
	e.Cfg.Log.Info("hello", "requestId", "req-1")
	token := e.CSRF(t, c)

	bulk := url.Values{"csrf": {token}, "count": {"2"}}
	bulk.Set("nonce", e.Nonce(t, c, "/admin/operations/quizzes/bulk", bulk))
	e.Send(t, c, "/admin/operations/quizzes/bulk/apply", bulk, http.StatusSeeOther)

	reward := url.Values{"csrf": {token}, "card": {"base1-4"}, "name": {"Charizard"}, "rarity": {"rare"}, "price": {"300"}, "stock": {"3"}}
	reward.Set("nonce", e.Nonce(t, c, "/admin/operations/rewards", reward))
	e.Send(t, c, "/admin/operations/rewards/apply", reward, http.StatusSeeOther)

	segment := server.SegForm(c, "review")
	segment.Set("nonce", e.Nonce(t, c, "/admin/crm/segments", segment))
	body, _ := e.Send(t, c, "/admin/crm/segments", segment, http.StatusOK)
	e.Send(t, c, "/admin/crm/segments/apply", server.FormOf(t, body, "/admin/crm/segments/apply"), http.StatusSeeOther)

	body, _ = e.Send(t, c, "/admin/crm/campaigns", server.CampaignFields(c), http.StatusOK)
	e.Send(t, c, "/admin/crm/campaigns/apply", server.FormOf(t, body, "/admin/crm/campaigns/apply"), http.StatusSeeOther)
}

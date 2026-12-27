package payment_test

// Quyền lợi của gói, chạy với gói mua thật (không fake): quiz, kho quà và appearance hỏi *payment.Service.

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/events"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/quiz"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/explore/rewards"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/user/appearance"
	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

var (
	_ quiz.Entitlements    = (*payment.Service)(nil)
	_ rewards.Entitlements = (*payment.Service)(nil)
	_ appearance.Plans     = (*payment.Service)(nil)
)

func (e *env) exec(query string, args ...any) {
	e.t.Helper()
	if _, err := e.db.Write.ExecContext(e.t.Context(), query, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) cancelPlan(user string) {
	e.t.Helper()
	if _, err := e.svc.CancelSubscription(e.t.Context(), user); err != nil {
		e.t.Fatal(err)
	}
}

// endPlan cancels and passes the end of the period, without the renewal job.
func (e *env) endPlan(user string) {
	e.t.Helper()
	e.cancelPlan(user)
	e.at("2027-02-20T08:00:00Z")
}

func (e *env) quizService() *quiz.Service {
	return quiz.NewService(e.db, e.credits, events.NewService(e.db, e.clk), e.svc, nil,
		quiz.Config{DailyLimit: 10, Credit: 10, RetryCredit: 5}, e.clk, slog.New(slog.DiscardHandler))
}

// addQuiz stores a quiz whose options are 4n+1 (right) to 4n+4.
func (e *env) addQuiz(id int64) (right int64, wrong []int64) {
	e.t.Helper()
	e.exec("INSERT OR IGNORE INTO pokemon (id, name, position, updated_at) VALUES (25, 'pikachu', 0, 1)")
	e.exec("INSERT INTO quizzes (id, pokemon_id, silhouette, enabled, created_at, updated_at) VALUES (?, 25, ?, 1, 1, 1)", id, id)
	first := id*4 + 1
	for i := range int64(4) {
		e.exec("INSERT INTO quiz_options (id, quiz_id, name, correct) VALUES (?, ?, ?, ?)", first+i, id, first+i, i == 0)
	}
	return first, []int64{first + 1, first + 2, first + 3}
}

func TestBenefits_QuizRetriesAreFixedAtTheFirstAnswer(t *testing.T) {
	e := newPlanEnv(t, "u1")
	q := e.quizService()
	answer := func(quizID, option int64) quiz.Outcome {
		t.Helper()
		out, err := q.Answer(t.Context(), "u1", quizID, option)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	// Free: one choice, and a plan bought afterwards does not reopen it.
	right1, wrong1 := e.addQuiz(1)
	if out := answer(1, wrong1[0]); out.Result != quiz.ResultWrong || out.AttemptsLeft != 0 {
		t.Fatalf("free: %+v", out)
	}
	e.subscribe("u1", "monthly", cardOK)
	if _, err := q.Answer(t.Context(), "u1", 1, right1); !errors.Is(err, quiz.ErrAlreadyAnswered) {
		t.Fatal(err)
	}

	// Monthly: one retry, paid 5.
	right2, wrong2 := e.addQuiz(2)
	right3, wrong3 := e.addQuiz(3)
	list, err := q.Random(t.Context(), "u1", 10)
	if err != nil || len(list.Items) != 2 || list.Items[0].AttemptsLeft != 2 {
		t.Fatalf("%+v %v", list, err)
	}
	if out := answer(2, wrong2[0]); out.Result != quiz.ResultWrongRetry || out.AttemptsLeft != 1 {
		t.Fatalf("monthly: %+v", out)
	}
	// The plan ends between two answers: the started quiz keeps its retry, the
	// next one has none.
	e.endPlan("u1")
	before := e.balance("u1")
	if out := answer(2, right2); out.Result != quiz.ResultCorrect || out.CreditEarned != 5 || out.CreditBalance != before+5 {
		t.Fatalf("retry: %+v", out)
	}
	if out := answer(3, wrong3[0]); out.Result != quiz.ResultWrong {
		t.Fatalf("after the end: %+v, right was %d", out, right3)
	}

	// Yearly: two retries, the third try still pays 5.
	e.subscribe("u1", "yearly", cardOK)
	right4, wrong4 := e.addQuiz(4)
	answer(4, wrong4[0])
	if out := answer(4, wrong4[1]); out.Result != quiz.ResultWrongRetry || out.AttemptsLeft != 1 {
		t.Fatalf("yearly: %+v", out)
	}
	if out := answer(4, right4); out.Result != quiz.ResultCorrect || out.CreditEarned != 5 {
		t.Fatalf("third try: %+v", out)
	}
}

func TestBenefits_RewardDiscountAndPriceChanged(t *testing.T) {
	e := newPlanEnv(t, "u1")
	shop := rewards.NewService(e.db, e.credits, events.NewService(e.db, e.clk), e.svc, nil, nil, "https://x.test/images", e.clk,
		slog.New(slog.DiscardHandler))
	for _, id := range []int64{1, 2} {
		e.exec(`INSERT INTO rewards (id, card_id, card_set, card_image, image_file, name, rarity, price, stock, enabled, created_at, updated_at)
			VALUES (?, ?, 's', 'i', ?, 'c', 'rare', 9, 5, 1, 1, 1)`, id, id, id)
	}
	ctx := context.Background()
	prices := func(percent int, final int64) {
		t.Helper()
		list, err := shop.List(ctx, "u1")
		if err != nil || list.DiscountPercent != percent || list.Items[0].FinalPrice != final || list.Items[0].Price != 9 {
			t.Fatalf("list %+v %v", list, err)
		}
		cart, err := shop.Cart(ctx, "u1")
		if err != nil || cart.DiscountPercent != percent || cart.TotalFinalPrice != final || cart.Items[0].Reward.FinalPrice != final {
			t.Fatalf("cart %+v %v", cart, err)
		}
	}
	changed := func(press string, price int64) {
		t.Helper()
		balance := e.balance("u1")
		_, err := shop.Checkout(ctx, "u1", press, []rewards.Line{{RewardID: 1, FinalPrice: price}})
		var refused *rewards.RefusedError
		if !errors.As(err, &refused) || refused.Reason != rewards.ReasonPriceChanged || e.balance("u1") != balance {
			t.Fatal("want price_changed", err)
		}
	}
	if _, err := shop.AddToCart(ctx, "u1", 1); err != nil {
		t.Fatal(err)
	}
	prices(0, 9)

	e.subscribe("u1", "monthly", cardOK) // bought while the cart is open
	changed("a", 9)
	prices(5, 8) // 9 * 95 / 100 = 8.55, rounded down

	e.endPlan("u1") // ends while the cart is open
	changed("a", 8)
	prices(0, 9)

	e.subscribe("u1", "yearly", cardOK)
	prices(10, 8)
	order, err := shop.Checkout(ctx, "u1", "a", []rewards.Line{{RewardID: 1, FinalPrice: 8}})
	if err != nil || order.TotalFinalPrice != 8 {
		t.Fatal(order, err)
	}
	if n := e.count("SELECT COUNT(*) FROM events WHERE name = 'reward_redeemed' AND properties LIKE '%\"price\":8%'"); n != 1 {
		t.Fatal("event price", n)
	}

	// The same press after the plan is gone: the same order, nothing paid again.
	e.cancelPlan("u1")
	e.at("2028-03-01T00:00:00Z")
	balance := e.balance("u1")
	again, err := shop.Checkout(ctx, "u1", "a", []rewards.Line{{RewardID: 1, FinalPrice: 9}})
	if err != nil || again.OrderID != order.OrderID || again.TotalFinalPrice != 8 || again.Items[0].FinalPrice != 8 || e.balance("u1") != balance {
		t.Fatal(again, err)
	}
}

func TestBenefits_AppearanceComesBackWithThePlan(t *testing.T) {
	e := newPlanEnv(t, "u1")
	looks := appearance.NewService(e.db, e.svc, "https://x.test/images", e.clk)
	chosen := db.Appearance{FrameID: "basic", ThemeID: "fire", IconID: "water"}
	var need *appearance.PlanRequiredError
	if _, err := looks.Put(t.Context(), "u1", chosen); !errors.As(err, &need) || need.Plan != "monthly" {
		t.Fatal(err)
	}
	effective := func(theme bool) {
		t.Helper()
		v, err := looks.Get(t.Context(), "u1")
		if err != nil || v.Selected.ThemeID == nil || *v.Selected.ThemeID != "fire" || (v.Effective.ThemeID != nil) != theme ||
			(v.Effective.FrameID != nil) != theme || (v.Effective.IconID != nil) != theme {
			t.Fatalf("%+v %v", v, err)
		}
	}
	e.subscribe("u1", "monthly", cardOK)
	if _, err := looks.Put(t.Context(), "u1", chosen); err != nil {
		t.Fatal(err)
	}
	effective(true)
	e.cancelPlan("u1")
	effective(true) // canceled still runs to the end of its period
	e.at("2027-02-20T08:00:00Z")
	effective(false)
	e.subscribe("u1", "yearly", cardOK)
	effective(true)
}

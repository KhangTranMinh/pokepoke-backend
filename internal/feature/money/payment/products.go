package payment

// Gói nạp, gói subscription và quyền lợi là hằng số trong code, không phải bảng (design.md §13.2): ít đổi,
// có test. Giá và số credit được chép vào thanh toán lúc tạo, nên đổi giá không đụng thanh toán đang chờ.

// CreditPack is a top up that is sold (api.md §19.1).
type CreditPack struct {
	ID       string `json:"id"`
	Credits  int64  `json:"credits"`
	PriceVND int64  `json:"priceVnd"`
}

// Plan is a subscription.
type Plan struct {
	ID       string `json:"id"`
	Period   string `json:"period"`
	PriceVND int64  `json:"priceVnd"`
}

// PlanValues is what one benefit gives per plan: 0 = none, -1 = everything.
type PlanValues struct {
	Free    int `json:"free"`
	Monthly int `json:"monthly"`
	Yearly  int `json:"yearly"`
}

// Benefit is one line of the plan comparison.
type Benefit struct {
	Key       string     `json:"key"`
	Platforms []string   `json:"platforms"`
	Values    PlanValues `json:"values"`
}

var (
	creditPacks = []CreditPack{
		{ID: "credit_100", Credits: 100, PriceVND: 10_000},
		{ID: "credit_300", Credits: 300, PriceVND: 25_000},
		{ID: "credit_1000", Credits: 1000, PriceVND: 70_000},
	}
	plans = []Plan{
		{ID: PlanMonthly, Period: periodMonth, PriceVND: 99_000},
		{ID: PlanYearly, Period: periodYear, PriceVND: 990_000},
	}
	both     = []string{"android", "ios"}
	benefits = []Benefit{
		{Key: "reward_discount_percent", Platforms: both, Values: PlanValues{0, 5, 10}},
		{Key: "quiz_retries", Platforms: both, Values: PlanValues{0, 1, 2}},
		{Key: "avatar_frames", Platforms: both, Values: PlanValues{0, 1, -1}},
		{Key: "themes", Platforms: both, Values: PlanValues{0, 3, -1}},
		{Key: "app_icons", Platforms: []string{"ios"}, Values: PlanValues{0, 2, -1}},
	}
)

// Catalog is the body of GET /v1/payments/products.
type Catalog struct {
	CreditPacks []CreditPack `json:"creditPacks"`
	Plans       []Plan       `json:"plans"`
	Benefits    []Benefit    `json:"benefits"`
}

// StoreCatalog lists what is on sale: a kind that is switched off is an empty
// list, and the benefits belong to the plans (api.md §13.4).
func StoreCatalog(topup, subscription bool) Catalog {
	c := Catalog{CreditPacks: []CreditPack{}, Plans: []Plan{}, Benefits: []Benefit{}}
	if topup {
		c.CreditPacks = creditPacks
	}
	if subscription {
		c.Plans, c.Benefits = plans, benefits
	}
	return c
}

func creditPack(id string) (CreditPack, bool) {
	for _, p := range creditPacks {
		if p.ID == id {
			return p, true
		}
	}
	return CreditPack{}, false
}

func planByID(id string) (Plan, bool) {
	for _, p := range plans {
		if p.ID == id {
			return p, true
		}
	}
	return Plan{}, false
}

func isPlan(id string) bool {
	_, ok := planByID(id)
	return ok
}

// product is what a payment of id is for: its kind, price and credits.
func product(id string) (kind string, priceVND, credits int64, ok bool) {
	if c, ok := creditPack(id); ok {
		return KindTopUpPurchase, c.PriceVND, c.Credits, true
	}
	if p, ok := planByID(id); ok {
		return KindSubscriptionPurchase, p.PriceVND, 0, true
	}
	return "", 0, 0, false
}

// PlanEntitlements is what the benefits table gives planID; all 0 for no plan.
func PlanEntitlements(planID string) Entitlements {
	value := func(key string) int {
		for _, b := range benefits {
			if b.Key != key {
				continue
			}
			switch planID {
			case PlanMonthly:
				return b.Values.Monthly
			case PlanYearly:
				return b.Values.Yearly
			}
			return b.Values.Free
		}
		return 0
	}
	return Entitlements{RewardDiscountPercent: value("reward_discount_percent"), QuizRetries: value("quiz_retries")}
}

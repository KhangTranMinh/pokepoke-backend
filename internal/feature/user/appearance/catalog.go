package appearance

import "github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"

// Nguồn duy nhất của id khung / giao diện / icon và gói mở khóa chúng (design.md §13.2: hằng số, không phải
// bảng). Màu và hình nằm trong app. Bảng quyền lợi của GET /v1/payments/products phải đếm khớp (có test).
// Không xóa id đã phát hành: app và lựa chọn đã lưu còn dùng nó.

// Option is a frame, theme or icon and the smallest plan that unlocks it.
type Option struct {
	ID           string `json:"id"`
	RequiredPlan string `json:"requiredPlan"`
}

// Options is everything that can be chosen (api.md §20.1).
type Options struct {
	Frames []Option `json:"frames"`
	Themes []Option `json:"themes"`
	Icons  []Option `json:"icons"`
}

var catalog = Options{
	Frames: []Option{{"basic", payment.PlanMonthly}, {"gold", payment.PlanYearly}},
	Themes: []Option{
		{"fire", payment.PlanMonthly}, {"water", payment.PlanMonthly}, {"grass", payment.PlanMonthly},
		{"electric", payment.PlanYearly}, {"psychic", payment.PlanYearly}, {"dragon", payment.PlanYearly},
	},
	Icons: []Option{ // iOS only; Android keeps the value and shows nothing
		{"fire", payment.PlanMonthly}, {"water", payment.PlanMonthly},
		{"electric", payment.PlanYearly}, {"dragon", payment.PlanYearly},
	},
}

// rank orders the plans: a bigger one unlocks all of the smaller ones.
func rank(plan string) int {
	switch plan {
	case payment.PlanMonthly:
		return 1
	case payment.PlanYearly:
		return 2
	}
	return 0
}

// requiredPlan of id in options; ok is false for an unknown id.
func requiredPlan(options []Option, id string) (string, bool) {
	for _, o := range options {
		if o.ID == id {
			return o.RequiredPlan, true
		}
	}
	return "", false
}

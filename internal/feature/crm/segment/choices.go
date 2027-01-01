package segment

// Các loại điều kiện, phép so và giá trị để chọn trên form.

import (
	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/money/payment"
)

// Choice is a value of a condition and its words.
type Choice struct{ Value, Label string }

// Types lists the condition types in the order they are offered.
func Types() []Choice {
	return []Choice{
		{TypePlan, "Plan"}, {TypeCredit, "Credit balance"}, {TypePlatform, "Platform"}, {TypeAppVersion, "App version"},
		{TypeLanguage, "Language"}, {TypeRegistered, "Registration date"}, {TypeDid, "Has done"}, {TypeNotDone, "Has not done"},
	}
}

// Ops lists the operators of a type; did and not_done have none.
func Ops(typ string) []Choice {
	switch typ {
	case TypePlan, TypePlatform, TypeLanguage:
		return []Choice{{OpIs, "is"}, {OpIsNot, "is not"}}
	case TypeCredit:
		return []Choice{{OpAtLeast, "at least"}, {OpAtMost, "at most"}, {OpExactly, "exactly"}}
	case TypeAppVersion:
		return []Choice{{OpAtLeast, "at least"}, {OpBelow, "below"}, {OpExactly, "exactly"}}
	case TypeRegistered:
		return []Choice{{OpWithinDays, "in the last N days"}, {OpOlderDays, "more than N days ago"}, {OpOnOrAfter, "on or after the date"}, {OpBefore, "before the date"}}
	}
	return nil
}

// Values lists the fixed values of a type, nil when the value is typed.
func Values(typ string) []Choice {
	switch typ {
	case TypePlan:
		return []Choice{{PlanNone, "no plan"}, {payment.PlanMonthly, "monthly"}, {payment.PlanYearly, "yearly"}}
	case TypePlatform:
		return []Choice{{"android", "Android"}, {"ios", "iOS"}}
	case TypeLanguage:
		return []Choice{{"vi", "Vietnamese"}, {"en", "English"}}
	}
	return nil
}

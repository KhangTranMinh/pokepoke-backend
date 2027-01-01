package segment

import (
	"fmt"
	"strings"

	"github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"
)

// Describe is n in words.
func Describe(n Node) string {
	if n.IsGroup() {
		parts := make([]string, len(n.Items))
		for i, item := range n.Items {
			parts[i] = Describe(item)
			if item.IsGroup() {
				parts[i] = "(" + parts[i] + ")"
			}
		}
		join := " AND "
		if n.Match == MatchAny {
			join = " OR "
		}
		return strings.Join(parts, join)
	}
	word := func(list []Choice, v string) string {
		for _, c := range list {
			if c.Value == v {
				return c.Label
			}
		}
		return v
	}
	switch n.Type {
	case TypePlan, TypePlatform, TypeLanguage:
		return fmt.Sprintf("%s %s %s", strings.ToLower(word(Types(), n.Type)), word(Ops(n.Type), n.Op), word(Values(n.Type), n.Value))
	case TypeCredit:
		return fmt.Sprintf("credit %s %d", word(Ops(n.Type), n.Op), n.Number)
	case TypeAppVersion:
		return fmt.Sprintf("app version %s %s", word(Ops(n.Type), n.Op), n.Value)
	case TypeRegistered:
		switch n.Op {
		case OpWithinDays:
			return fmt.Sprintf("registered in the last %d days", n.Number)
		case OpOlderDays:
			return fmt.Sprintf("registered more than %d days ago", n.Number)
		case OpBefore:
			return "registered before " + n.Value
		}
		return "registered on or after " + n.Value
	case TypeDid:
		return fmt.Sprintf("did %s at least %d× in %d days", journey.Label(n.Event), n.Times, n.Days)
	case TypeNotDone:
		return fmt.Sprintf("did not do %s in %d days", journey.Label(n.Event), n.Days)
	}
	return "unknown condition"
}

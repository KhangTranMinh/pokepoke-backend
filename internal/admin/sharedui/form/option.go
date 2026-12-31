package form

import "github.com/KhangTranMinh/pokepoke-backend/internal/feature/crm/journey"

// Option is a choice of a select.
type Option struct {
	Value, Label string
	Selected     bool
}

// Choices makes options of value / label pairs.
func Choices(selected string, pairs ...[2]string) []Option {
	out := make([]Option, len(pairs))
	for i, p := range pairs {
		out[i] = Option{Value: p[0], Label: p[1], Selected: p[0] == selected}
	}
	return out
}

// StepOptions lists the journey steps; empty, when not "", is a first choice
// of no step.
func StepOptions(selected string, empty string) []Option {
	var out []Option
	if empty != "" {
		out = append(out, Option{Label: empty, Selected: selected == ""})
	}
	for _, s := range journey.Steps() {
		out = append(out, Option{Value: s, Label: journey.Label(s), Selected: s == selected})
	}
	return out
}

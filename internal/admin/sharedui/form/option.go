package form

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

// Labelled makes options of values, each with its label; empty, when not "", is
// a first choice of no value.
func Labelled(selected, empty string, values []string, label func(string) string) []Option {
	var out []Option
	if empty != "" {
		out = append(out, Option{Label: empty, Selected: selected == ""})
	}
	for _, v := range values {
		out = append(out, Option{Value: v, Label: label(v), Selected: v == selected})
	}
	return out
}

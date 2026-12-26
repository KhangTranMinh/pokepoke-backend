package widget

// Change is one changed field: what it was and what it becomes.
type Change struct {
	Name, Old, New string
}

// Switch reports whether the change turns something on or off; the "changes"
// template draws such values as pills.
func (c Change) Switch() bool {
	onOff := func(v string) bool { return v == "on" || v == "off" }
	return onOff(c.Old) && onOff(c.New)
}

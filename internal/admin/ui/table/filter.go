package table

// Filter is one link of a row of list filters.
type Filter struct {
	Name, URL string
	Active    bool
}

// OneOf returns v when it is one of allowed, else "".
func OneOf(v string, allowed ...string) string {
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	return ""
}

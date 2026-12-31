// Package text writes values the way both the apps and the web pages show them.
package text

import (
	"strconv"
	"time"
)

// ISOLayout is a time in the JSON of the API: ISO-8601 UTC, whole seconds.
const ISOLayout = "2006-01-02T15:04:05Z"

// ISOTime writes t for the JSON of the API.
func ISOTime(t time.Time) string { return t.UTC().Format(ISOLayout) }

// ISOMillis is ISOTime of epoch milliseconds, as the database keeps them.
func ISOMillis(ms int64) string { return ISOTime(time.UnixMilli(ms)) }

// VND writes whole VND grouped: -99.000đ.
func VND(n int64) string {
	sign, s := "", strconv.FormatInt(n, 10)
	if s[0] == '-' {
		sign, s = "-", s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return sign + s + "đ"
}

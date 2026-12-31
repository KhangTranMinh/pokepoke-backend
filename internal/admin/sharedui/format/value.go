package format

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Bytes formats a size with binary units.
func Bytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	f, i := float64(n)/unit, 0
	for f >= unit && i < 3 {
		f /= unit
		i++
	}
	return fmt.Sprintf("%.1f %ciB", f, "KMGT"[i])
}

// MaskEmail keeps the first character and the domain: a***@example.com.
func MaskEmail(email string) string {
	at := strings.LastIndexByte(email, '@')
	if at <= 0 {
		return "***"
	}
	_, size := utf8.DecodeRuneInString(email)
	return email[:size] + "***" + email[at:]
}

// ShortID is enough of a UUID to tell rows apart.
func ShortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

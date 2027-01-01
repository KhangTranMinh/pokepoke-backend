package config

// Đọc từng biến môi trường và gom lỗi.

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// envReader reads variables and collects every problem.
type envReader struct {
	getenv func(string) string
	errs   []error
}

func (r *envReader) get(key string) string { return strings.TrimSpace(r.getenv(key)) }

func (r *envReader) fail(format string, a ...any) { r.errs = append(r.errs, fmt.Errorf(format, a...)) }

// boolean reads an optional true / false.
func (r *envReader) boolean(key string, def bool) bool {
	v := r.get(key)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		r.fail("%s=%q is invalid, expected true or false", key, v)
	}
	return b
}

// wholeNumber reads an optional number from 0 to limit.
func (r *envReader) wholeNumber(key string, def, limit int64) int64 {
	v := r.get(key)
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 || n > limit {
		r.fail("%s=%q is invalid, expected a whole number from 0 to %d", key, v, limit)
	}
	return n
}

// parseHTTPURL accepts only http(s)://host...
func parseHTTPURL(v string) (*url.URL, bool) {
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, false
	}
	return u, true
}

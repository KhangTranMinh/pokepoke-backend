package appconfig

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
)

// maxVersionLen bounds a version string (it comes from a request header).
const maxVersionLen = 64

// versionPattern is MAJOR.MINOR.PATCH with an optional "-suffix" / "+build".
var versionPattern = regexp.MustCompile(`^(\d{1,9})\.(\d{1,9})\.(\d{1,9})([-+][0-9A-Za-z][0-9A-Za-z.+-]*)?$`)

// Version is the numeric triple of an app version. A suffix or build metadata
// is accepted by the parser and ignored: 1.6.0-beta equals 1.6.0.
type Version struct{ Major, Minor, Patch int }

// ParseVersion parses MAJOR.MINOR.PATCH[-suffix|+build].
func ParseVersion(s string) (Version, bool) {
	if len(s) > maxVersionLen {
		return Version{}, false
	}
	m := versionPattern.FindStringSubmatch(s)
	if m == nil {
		return Version{}, false
	}
	var n [3]int
	for i := range n {
		var err error
		if n[i], err = strconv.Atoi(m[i+1]); err != nil {
			return Version{}, false
		}
	}
	return Version{n[0], n[1], n[2]}, true
}

// Compare returns -1, 0 or +1 as v is older than, equal to or newer than o.
//
// cmp.Or trả giá trị khác 0 đầu tiên: so major, bằng nhau thì minor, rồi patch (như compareBy nhiều khóa).
func (v Version) Compare(o Version) int {
	return cmp.Or(cmp.Compare(v.Major, o.Major), cmp.Compare(v.Minor, o.Minor), cmp.Compare(v.Patch, o.Patch))
}

// String is the numeric triple.
func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) }

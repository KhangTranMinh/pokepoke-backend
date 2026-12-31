// Package clock abstracts the time source so services never call time.Now
// directly and tests can control time.
package clock

import "time"

// Clock returns the current time.
//
// Interface trong Go được thỏa ngầm: kiểu nào có đủ hàm là dùng được, không cần viết `implements`.
// Nhờ đó test truyền vào đồng hồ giả để thử "15 phút sau token hết hạn" mà không phải chờ thật.
type Clock interface {
	Now() time.Time
}

// RealClock is the real clock.
type RealClock struct{}

// Now returns the current time.
func (RealClock) Now() time.Time { return time.Now() }

// Vietnam is the time zone of the daily rules (docs/design.md §13.3). A fixed
// offset: the binary carries no time zone database.
var Vietnam = time.FixedZone("ICT", 7*3600)

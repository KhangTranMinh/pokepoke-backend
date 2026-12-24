//go:build linux || darwin

package machine

import "syscall"

// diskUsage returns the size and the space available to unprivileged users of
// the filesystem holding dir (0, 0 when unknown).
//
// Dòng //go:build đầu file chọn file theo hệ điều hành lúc biên dịch, giống expect / actual của KMP.
func diskUsage(dir string) (total, free uint64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil || st.Bsize <= 0 {
		return 0, 0
	}
	size := uint64(st.Bsize)
	return st.Blocks * size, st.Bavail * size
}

// Package machine reads the health of the host for the /admin dashboard
// (docs/design.md §8b): the Go process, system memory, the disk of the database
// and the status file the prod backup script writes. Read-only; a value that
// cannot be read is left zero.
package machine

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Info is one reading. Sizes are bytes; 0 means unknown.
type Info struct {
	HeapInUse, Sys uint64 // Go runtime
	Goroutines     int
	NumGC          uint32
	RSS            uint64 // resident memory of the process (Linux)

	MemTotal, MemAvailable uint64 // whole machine (Linux)
	DiskTotal, DiskFree    uint64 // filesystem of the database; free for unprivileged users

	Backup Backup
}

// Reader reads the state of the real machine.
//
// /proc là thư mục ảo của Linux chứa số liệu hệ thống. Chạy local trên Mac không có, nên các số đó hiện "không rõ".
type Reader struct {
	DBPath           string
	BackupStatusFile string // "" = not configured
	ProcDir          string // default /proc
}

// Read takes a reading.
func (s Reader) Read() Info {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	in := Info{HeapInUse: ms.HeapInuse, Sys: ms.Sys, Goroutines: runtime.NumGoroutine(), NumGC: ms.NumGC}

	proc := s.ProcDir
	if proc == "" {
		proc = "/proc"
	}
	if v, err := os.ReadFile(filepath.Join(proc, "self", "status")); err == nil { //nolint:gosec // proc is /proc (a temp dir in tests)
		in.RSS = kilobytes(string(v), "VmRSS")
	}
	if v, err := os.ReadFile(filepath.Join(proc, "meminfo")); err == nil { //nolint:gosec // proc is /proc (a temp dir in tests)
		in.MemTotal, in.MemAvailable = kilobytes(string(v), "MemTotal"), kilobytes(string(v), "MemAvailable")
	}
	if s.DBPath != "" {
		in.DiskTotal, in.DiskFree = diskUsage(filepath.Dir(s.DBPath))
	}
	in.Backup = readBackup(s.BackupStatusFile)
	return in
}

// kilobytes reads a "Key:   123 kB" line of a /proc file, in bytes.
func kilobytes(text, key string) uint64 {
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		rest, ok := strings.CutPrefix(sc.Text(), key+":")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) != 2 || f[1] != "kB" {
			return 0
		}
		n, err := strconv.ParseUint(f[0], 10, 64)
		if err != nil {
			return 0
		}
		return n * 1024
	}
	return 0
}

// maxStatusBytes bounds the status file, which is a few hundred bytes.
const maxStatusBytes = 4 << 10

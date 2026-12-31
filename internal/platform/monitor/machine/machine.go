// Package machine reads the health of the host for the /admin dashboard
// (docs/design.md §8b): the Go process, system memory, the disk of the database
// and the status file the prod backup script writes. Read-only; a value that
// cannot be read is left zero.
package machine

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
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

// Backup is the latest successful backup, from the status file.
type Backup struct {
	Configured bool // BACKUP_STATUS_FILE is set
	Error      string
	File       string
	SizeBytes  int64
	FinishedAt time.Time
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

func readBackup(path string) Backup {
	if path == "" {
		return Backup{}
	}
	b := Backup{Configured: true}
	st, err := parseStatus(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		b.Error = "No status file yet: no backup has succeeded since the script was updated."
	case err != nil:
		b.Error = "The status file cannot be used: " + err.Error()
	default:
		b.File, b.SizeBytes, b.FinishedAt = st.File, st.SizeBytes, time.Unix(st.FinishedAtEpoch, 0).UTC()
	}
	return b
}

type statusFile struct {
	File            string `json:"file"`
	SizeBytes       int64  `json:"sizeBytes"`
	FinishedAtEpoch int64  `json:"finishedAtEpoch"`
	Integrity       string `json:"integrity"`
}

func parseStatus(path string) (statusFile, error) {
	var st statusFile
	info, err := os.Stat(path)
	if err != nil {
		return st, fmt.Errorf("stat: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > maxStatusBytes {
		return st, errors.New("not a small regular file")
	}
	raw, err := os.ReadFile(path) //nolint:gosec // the path comes from the operator's configuration
	if err != nil {
		return st, fmt.Errorf("read: %w", err)
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return st, errors.New("invalid JSON")
	}
	if st.File == "" || st.SizeBytes <= 0 || st.FinishedAtEpoch <= 0 {
		return st, errors.New("fields are missing")
	}
	if st.Integrity != "ok" {
		return st, errors.New("integrity is not ok")
	}
	return st, nil
}

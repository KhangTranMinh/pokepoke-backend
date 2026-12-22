package machine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	procStatus = "Name:\tpokepoke\nVmPeak:\t  200000 kB\nVmRSS:\t   48128 kB\nThreads:\t9\n"
	meminfo    = "MemTotal:         983040 kB\nMemFree:          100000 kB\nMemAvailable:     491520 kB\n"
)

func write(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSystem_ReadsProcDiskAndGoRuntime(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "proc", "self", "status"), procStatus)
	write(t, filepath.Join(dir, "proc", "meminfo"), meminfo)
	in := System{DBPath: filepath.Join(dir, "x.db"), ProcDir: filepath.Join(dir, "proc")}.Read()
	if in.RSS != 48128*1024 || in.MemTotal != 983040*1024 || in.MemAvailable != 491520*1024 {
		t.Errorf("memory: %+v", in)
	}
	if in.DiskTotal == 0 || in.DiskFree > in.DiskTotal || in.Sys == 0 || in.HeapInUse == 0 || in.Goroutines == 0 {
		t.Errorf("disk / runtime: %+v", in)
	}
	if in.Backup.Configured {
		t.Error("backup configured without a file")
	}
}

func TestSystem_UnknownWithoutProc(t *testing.T) {
	in := System{ProcDir: filepath.Join(t.TempDir(), "none")}.Read()
	if in.RSS != 0 || in.MemTotal != 0 || in.MemAvailable != 0 || in.DiskTotal != 0 {
		t.Errorf("%+v", in)
	}
}

func TestKilobytes_RejectsUnexpectedFormats(t *testing.T) {
	for _, text := range []string{"", "VmRSS: many kB", "VmRSS: 12", "VmRSS: 12 MB", "Other: 1 kB"} {
		if n := kilobytes(text, "VmRSS"); n != 0 {
			t.Errorf("%q = %d", text, n)
		}
	}
}

func TestReadBackup(t *testing.T) {
	const good = `{"file":"prod-2026-12-22.db.gz","sizeBytes":1234,"finishedAt":"2026-12-22T03:00:05Z","finishedAtEpoch":1797908405,"integrity":"ok"}`
	dir := t.TempDir()
	cases := []struct{ name, content, wantErr string }{
		{"valid", good, ""},
		{"invalid JSON", "{", "invalid JSON"},
		{"missing fields", `{"integrity":"ok"}`, "fields are missing"},
		{"integrity failed", strings.Replace(good, `"ok"`, `"broken"`, 1), "integrity is not ok"},
		{"too large", good + strings.Repeat(" ", maxStatusBytes), "not a small regular file"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := readBackup(write(t, filepath.Join(dir, tc.name), tc.content))
			if !b.Configured || (tc.wantErr == "") != (b.Error == "") || !strings.Contains(b.Error, tc.wantErr) {
				t.Fatalf("%+v", b)
			}
			if tc.wantErr == "" && (b.File != "prod-2026-12-22.db.gz" || b.SizeBytes != 1234 || !b.FinishedAt.Equal(time.Unix(1797908405, 0))) {
				t.Errorf("%+v", b)
			}
		})
	}
	t.Run("missing file", func(t *testing.T) {
		if b := readBackup(filepath.Join(dir, "absent")); !b.Configured || !strings.Contains(b.Error, "No status file yet") {
			t.Errorf("%+v", b)
		}
	})
	t.Run("directory", func(t *testing.T) {
		if b := readBackup(dir); b.Error == "" {
			t.Errorf("%+v", b)
		}
	})
}

package machine

// Bản backup gần nhất, đọc từ file trạng thái do script backup ghi.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// Backup is the latest successful backup, from the status file.
type Backup struct {
	Configured bool // BACKUP_STATUS_FILE is set
	Error      string
	File       string
	SizeBytes  int64
	FinishedAt time.Time
}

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

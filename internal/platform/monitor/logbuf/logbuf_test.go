package logbuf

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

func newLogger(buf *Buffer, out *bytes.Buffer, level slog.Level) *slog.Logger {
	return slog.New(NewHandler(slog.NewJSONHandler(out, &slog.HandlerOptions{Level: level}), buf))
}

func TestBuffer_KeepsOnlyTheNewestNLinesNewestFirst(t *testing.T) {
	buf := NewBuffer(3)
	l := newLogger(buf, &bytes.Buffer{}, slog.LevelInfo)
	for i := 1; i <= 5; i++ {
		l.Info(fmt.Sprintf("line %d", i))
	}
	got := buf.Entries(Filter{})
	if len(got) != 3 || buf.Len() != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	for i, want := range []string{"line 5", "line 4", "line 3"} {
		if got[i].Message != want {
			t.Fatalf("entries[%d] = %q, want %q", i, got[i].Message, want)
		}
	}
	if got[0].ID != 5 || got[2].ID != 3 {
		t.Fatalf("ids = %d..%d, want 5..3", got[0].ID, got[2].ID)
	}
}

func TestBuffer_DefaultCapacityIs2000(t *testing.T) {
	buf := NewBuffer(0)
	l := newLogger(buf, &bytes.Buffer{}, slog.LevelInfo)
	for i := range DefaultCapacity + 10 {
		l.Info("x", "i", i)
	}
	if buf.Len() != 2000 {
		t.Fatalf("Len = %d, want 2000", buf.Len())
	}
}

func TestHandler_StillWritesToInnerHandler(t *testing.T) {
	var out bytes.Buffer
	newLogger(NewBuffer(5), &out, slog.LevelInfo).Info("hello", "k", "v")
	if !strings.Contains(out.String(), `"msg":"hello"`) || !strings.Contains(out.String(), `"k":"v"`) {
		t.Fatalf("inner output = %q", out.String())
	}
}

func TestHandler_RespectsInnerLevel(t *testing.T) {
	buf := NewBuffer(5)
	l := newLogger(buf, &bytes.Buffer{}, slog.LevelWarn)
	l.Info("dropped")
	l.Warn("kept")
	if got := buf.Entries(Filter{}); len(got) != 1 || got[0].Message != "kept" {
		t.Fatalf("entries = %+v", got)
	}
}

func TestHandler_WithAttrsAndGroupAreCaptured(t *testing.T) {
	buf := NewBuffer(5)
	l := newLogger(buf, &bytes.Buffer{}, slog.LevelInfo).With("env", "dev").WithGroup("g")
	l.Info("m", "a", 1)
	e := buf.Entries(Filter{})[0]
	if !strings.Contains(e.JSON, `"env":"dev"`) || !strings.Contains(e.JSON, `"g":{"a":1}`) {
		t.Fatalf("json = %s", e.JSON)
	}
}

func TestBuffer_FilterByLevelRequestIDAndText(t *testing.T) {
	buf := NewBuffer(10)
	l := newLogger(buf, &bytes.Buffer{}, slog.LevelDebug)
	l.Debug("d")
	l.Info("request", "requestId", "r1", "path", "/v1/pokemon")
	l.Warn("careful", "requestId", "r2")
	l.Error("boom", "requestId", "r1")
	tests := []struct {
		name string
		f    Filter
		want []string
	}{
		{"all", Filter{}, []string{"boom", "careful", "request", "d"}},
		{"warn and above", Filter{MinLevel: "WARN"}, []string{"boom", "careful"}},
		{"error only", Filter{MinLevel: "error"}, []string{"boom"}},
		{"request id", Filter{RequestID: "r1"}, []string{"boom", "request"}},
		{"substring is case-insensitive", Filter{Contains: "/V1/POKEMON"}, []string{"request"}},
		{"combined", Filter{MinLevel: "ERROR", RequestID: "r2"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, e := range buf.Entries(tt.f) {
				got = append(got, e.Message)
			}
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestBuffer_GetByID(t *testing.T) {
	buf := NewBuffer(2)
	l := newLogger(buf, &bytes.Buffer{}, slog.LevelInfo)
	l.Info("one")
	l.Info("two")
	l.Info("three")
	if _, ok := buf.Get(1); ok {
		t.Fatal("evicted entry still found")
	}
	e, ok := buf.Get(3)
	if !ok || e.Message != "three" || e.Level != "INFO" || e.Time.IsZero() {
		t.Fatalf("Get(3) = %+v, %v", e, ok)
	}
}

func TestBuffer_ConcurrentLoggingIsSafe(t *testing.T) {
	buf := NewBuffer(50)
	l := newLogger(buf, &bytes.Buffer{}, slog.LevelInfo)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				l.Info("x")
				buf.Entries(Filter{})
			}
		}()
	}
	wg.Wait()
	if buf.Len() != 50 {
		t.Fatalf("Len = %d, want 50", buf.Len())
	}
}

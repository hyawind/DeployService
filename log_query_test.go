package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTailFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tail.log")
	for _, suffix := range []string{"", "\n"} {
		first := strings.Repeat("a", 40000)
		if err := os.WriteFile(path, []byte(first+"\nsecond\nthird"+suffix), 0600); err != nil {
			t.Fatal(err)
		}
		for lines, want := range map[int]string{1: "third" + suffix, 2: "second\nthird" + suffix, 50000: first + "\nsecond\nthird" + suffix} {
			if got, err := tailFile(path, lines); err != nil || got != want {
				t.Fatalf("tailFile(%d): got %d bytes, want %d bytes, err=%v", lines, len(got), len(want), err)
			}
		}
	}
}

func TestLogQuery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "example.log")
	content := "2026-01-01 23:59:59 old\n2026-01-02 00:00:00 error\n  at example\n2026-01-02 01:00:00 next\n2026-01-03 00:00:00 end"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query, body string
		status      int
	}{
		{"mode=range&start=2&end=3", "2026-01-02 00:00:00 error\n  at example\n", 200},
		{"mode=date&date=2026-01-02&start=2&end=10", "  at example\n2026-01-02 01:00:00 next\n", 200},
		{"mode=range&start=5&end=5", "2026-01-03 00:00:00 end", 200},
		{"mode=download", content, 200},
		{"mode=count", "5", 200},
		{"mode=count&date=2026-01-02", "3", 200},
		{"mode=count&date=2026-01-04", "0", 200},
		{"mode=range&start=1&end=1001", content, 200},
		{"mode=date&date=2026-01-02&start=1&end=1001", "2026-01-02 00:00:00 error\n  at example\n2026-01-02 01:00:00 next\n", 200},
		{"mode=range&start=3&end=2", "", 400},
		{"mode=date&date=2026-02-31&start=1&end=1", "", 400},
	} {
		t.Run(tc.query, func(t *testing.T) {
			res := httptest.NewRecorder()
			serveLogQuery(res, httptest.NewRequest("GET", "/?"+tc.query, nil), path, dir)
			if res.Code != tc.status || (tc.status == 200 && res.Body.String() != tc.body) {
				t.Fatalf("got status %d and body %q", res.Code, res.Body.String())
			}
			if tc.query == "mode=download" && !strings.HasPrefix(res.Header().Get("Content-Disposition"), "attachment;") {
				t.Fatal("download response must be an attachment")
			}
		})
	}
}

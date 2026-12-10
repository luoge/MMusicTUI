package debug

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoggerWritesFileAndKeepsRecentLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "debug.log")
	logger, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		logger.Logf("line-%d", i)
	}
	lines := logger.Lines(3)
	if len(lines) != 3 || !strings.Contains(lines[0], "line-2") || !strings.Contains(lines[2], "line-4") {
		t.Fatalf("unexpected ring buffer: %v", lines)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "line-0") {
		t.Fatal("log file missing first line")
	}
}

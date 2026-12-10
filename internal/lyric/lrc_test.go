package lyric

import (
	"testing"
	"time"
)

func TestParseBilingualLRC(t *testing.T) {
	raw := `[ar:Test]
[ti:Song]
[00:00.00]Intro
[00:01.50]Hello
[00:01.50]你好
[00:03.00]World`
	got := Parse(raw)
	if len(got.Lines) != 3 {
		t.Fatalf("expected 3 lyric lines, got %d", len(got.Lines))
	}
	if got.Lines[1].Text != "Hello" || got.Lines[1].Translation != "你好" {
		t.Fatalf("unexpected bilingual line: %+v", got.Lines[1])
	}
	if idx := got.IndexAt(2 * time.Second); idx != 1 {
		t.Fatalf("expected active index 1 at 2s, got %d", idx)
	}
}

package wave

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
)

// makeTone writes a short sine sweep so peak extraction has something real to
// decode without touching the network.
func makeTone(t *testing.T) string {
	t.Helper()
	if !Available() {
		t.Skip("ffmpeg not installed")
	}
	path := filepath.Join(t.TempDir(), "tone.wav")
	cmd := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=3",
		"-ac", "1", "-ar", "8000", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	return path
}

func TestFramesFromLocalFile(t *testing.T) {
	path := makeTone(t)
	peaks, err := Frames(context.Background(), path, 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(peaks) == 0 {
		t.Fatal("no frames returned")
	}
	// 3 seconds at FrameRate frames per second.
	if want := 3 * FrameRate; len(peaks) < want-3 || len(peaks) > want+3 {
		t.Fatalf("expected about %d frames, got %d", want, len(peaks))
	}
	nonZero := 0
	for _, p := range peaks {
		if p < 0 || p > 1 {
			t.Fatalf("peak out of range: %f", p)
		}
		if p > 0.01 {
			nonZero++
		}
	}
	if nonZero == 0 {
		t.Fatal("all peaks are silent")
	}
}

func TestBarsResamples(t *testing.T) {
	peaks := []float64{0, 0.2, 0.5, 0.75, 1}
	bars := Bars(peaks, 10)
	if len(bars) != 10 {
		t.Fatalf("expected 10 bars, got %d", len(bars))
	}
	if bars[0] != levels[0] {
		t.Fatalf("first bar should be the lowest level, got %q", bars[0])
	}
	if bars[len(bars)-1] != levels[len(levels)-1] {
		t.Fatalf("last bar should be the highest level, got %q", bars[len(bars)-1])
	}
	if empty := Bars(nil, 4); len(empty) != 4 || empty[0] != levels[0] {
		t.Fatalf("empty peaks should render flat bars, got %q", string(empty))
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	want := []float64{0.1, 0.5, 1}
	got, err := Decode(Encode(want))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("length mismatch: %d vs %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("value %d mismatch: %f vs %f", i, got[i], want[i])
		}
	}
}

// TestBars2 校验两行波形的高度映射：静音两行皆空，满幅两行都是 █。
func TestBars2(t *testing.T) {
	rows := Bars2([]float64{0, 0.25, 0.5, 0.75, 1}, 5)
	if len(rows) != 2 {
		t.Fatalf("期望两行，实际 %d", len(rows))
	}
	for i := range rows {
		if len(rows[i]) != 5 {
			t.Fatalf("第 %d 行宽度为 %d，期望 5", i, len(rows[i]))
		}
	}
	if rows[0][0] != ' ' || rows[1][0] != ' ' {
		t.Fatalf("静音列应为空，实际 %q / %q", rows[0][0], rows[1][0])
	}
	if rows[1][4] != '█' || rows[0][4] != '█' {
		t.Fatalf("满幅列两行都应是 █，实际 %q / %q", rows[0][4], rows[1][4])
	}
	if rows[0][2] != ' ' {
		t.Fatalf("半幅时上行应为空，实际 %q", rows[0][2])
	}
	if rows[1][2] != '█' {
		t.Fatalf("半幅时下行应满格，实际 %q", rows[1][2])
	}
}

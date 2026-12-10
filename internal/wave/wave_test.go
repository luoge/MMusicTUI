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

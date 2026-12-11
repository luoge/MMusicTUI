package player

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestMPVIPCPlayback(t *testing.T) {
	if _, err := exec.LookPath("mpv"); err != nil {
		t.Skip("mpv not installed")
	}
	dir := t.TempDir()
	socket := filepath.Join(dir, "mpv.sock")
	logPath := filepath.Join(dir, "mpv.log")

	p, err := Start(socket, logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	if err := p.SetVolume(30); err != nil {
		t.Fatal(err)
	}
	if err := p.LoadURL("av://lavfi:sine=frequency=440:duration=3"); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		pos, dur := p.Position()
		if pos > 0 && dur > 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	data, _ := os.ReadFile(logPath)
	t.Fatalf("mpv did not report playback position; log: %s", string(data))
}

// TestAudioInfoReportsBitrate 用真实编码文件验证 mpv 能报出实测码率。
// PCM 16bit / 44.1kHz / 单声道 = 705 kbps，据此判断读到的值不是瞎猜。
func TestAudioInfoReportsBitrate(t *testing.T) {
	for _, bin := range []string{"mpv", "ffmpeg"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not installed", bin)
		}
	}
	dir := t.TempDir()
	track := filepath.Join(dir, "tone.wav")
	gen := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=3",
		"-ac", "1", "-ar", "44100", track)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}

	p, err := Start(filepath.Join(dir, "mpv.sock"), filepath.Join(dir, "mpv.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.LoadURL(track); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if kbps, codec, ok := p.AudioInfo(); ok {
			if kbps < 650 || kbps > 760 {
				t.Fatalf("PCM 16bit/44.1k 单声道应为 ~705kbps，实际 %d", kbps)
			}
			if codec != "pcm_s16le" {
				t.Fatalf("编码名不符: %s", codec)
			}
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("mpv 未在 5 秒内报出音频码率")
}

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

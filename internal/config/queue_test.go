package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"music-tui/internal/music"
)

func sampleState() QueueState {
	return QueueState{
		Songs: []music.Song{
			{
				ID: "001", Source: music.SourceQQ, Title: "第一首", Artist: "歌手",
				Album: "专辑", Duration: 3 * time.Minute,
				Extra: map[string]string{"songmid": "001", "media_mid": "m001"},
			},
			{ID: "002", Source: music.SourceQQ, Title: "第二首", Artist: "歌手", Duration: 4 * time.Minute},
		},
		Cursor:  1,
		Current: "qq:002",
		Volume:  65,
	}
}

func TestQueueStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "queue.json")
	store := NewQueueStore(path)

	if state := store.Load(); len(state.Songs) != 0 {
		t.Fatalf("missing file should load empty state, got %+v", state)
	}

	want := sampleState()
	if err := store.Save(want); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows 不暴露 Unix 权限位，这项只在类 Unix 上有意义。
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("queue file must be 0600, got %o", perm)
		}
	}

	got := store.Load()
	if len(got.Songs) != len(want.Songs) {
		t.Fatalf("song count mismatch: %d vs %d", len(got.Songs), len(want.Songs))
	}
	if got.Songs[0].Title != "第一首" || got.Songs[0].Duration != 3*time.Minute {
		t.Fatalf("song not preserved: %+v", got.Songs[0])
	}
	if got.Songs[0].Extra["media_mid"] != "m001" {
		t.Fatalf("extra fields not preserved: %+v", got.Songs[0].Extra)
	}
	if got.Cursor != 1 || got.Current != "qq:002" || got.Volume != 65 {
		t.Fatalf("playback state not preserved: %+v", got)
	}
}

func TestQueueStoreToleratesCorruptFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "queue.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if state := NewQueueStore(path).Load(); len(state.Songs) != 0 {
		t.Fatalf("corrupt file should load empty state, got %+v", state)
	}
}

package kuwo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"music-tui/internal/config"
	"music-tui/internal/music"
)

func liveProvider(t *testing.T) *Provider {
	t.Helper()
	if os.Getenv("MUSIC_TUI_LIVE") != "1" {
		t.Skip("set MUSIC_TUI_LIVE=1 to run live Kuwo checks")
	}
	store, err := config.NewCookieStore(filepath.Join(t.TempDir(), "cookies.json"))
	if err != nil {
		t.Fatal(err)
	}
	p := New(store)
	p.SetLogger(func(line string) { t.Log(line) })
	return p
}

func TestLiveKuwoSearch(t *testing.T) {
	p := liveProvider(t)
	songs, err := p.Search(context.Background(), "陈粒 小半", music.SearchSongs, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(songs) == 0 {
		t.Fatal("no songs")
	}
	for _, s := range songs {
		if s.Source != music.SourceKuwo {
			t.Fatalf("wrong source: %s", s.Source)
		}
		if s.ID == "" || s.Title == "" {
			t.Fatalf("incomplete song: %+v", s)
		}
	}
	t.Logf("first=%+v cover=%s", songs[0], songs[0].CoverURL)
}

func TestLiveKuwoAudioURL(t *testing.T) {
	p := liveProvider(t)
	songs, err := p.Search(context.Background(), "陈粒 小半", music.SearchSongs, 5)
	if err != nil || len(songs) == 0 {
		t.Fatalf("search: %v", err)
	}
	ok := 0
	for _, s := range songs {
		url, err := p.AudioURL(context.Background(), s, music.QualityAuto)
		if err != nil {
			t.Logf("%s failed: %v", s.Title, err)
			continue
		}
		if !strings.HasPrefix(url, "http") {
			t.Fatalf("unexpected url %q", url)
		}
		t.Logf("%s -> %.80s", s.Title, url)
		ok++
	}
	if ok == 0 {
		t.Fatal("no playable url resolved")
	}
}

func TestLiveKuwoLyrics(t *testing.T) {
	p := liveProvider(t)
	songs, err := p.Search(context.Background(), "陈粒 小半", music.SearchSongs, 3)
	if err != nil || len(songs) == 0 {
		t.Fatalf("search: %v", err)
	}
	found := false
	for _, s := range songs {
		lyrics, err := p.Lyrics(context.Background(), s)
		if err != nil {
			t.Logf("%s lyric failed: %v", s.Title, err)
			continue
		}
		if len(lyrics.Lines) == 0 {
			continue
		}
		t.Logf("%s lines=%d first=%q", s.Title, len(lyrics.Lines), lyrics.Lines[0].Text)
		if !strings.Contains(lyrics.Raw, "[00:") {
			t.Fatalf("lyrics lost timestamps: %.120s", lyrics.Raw)
		}
		found = true
		break
	}
	if !found {
		t.Fatal("no lyrics could be decoded")
	}
}

// TestLiveKuwoFullTrack guards the "mobile app only" prompt-audio regression:
// the resolved stream must be close to the real track length.
func TestLiveKuwoFullTrack(t *testing.T) {
	p := liveProvider(t)
	songs, err := p.Search(context.Background(), "十年 陈奕迅", music.SearchSongs, 5)
	if err != nil || len(songs) == 0 {
		t.Fatalf("search: %v", err)
	}
	song := songs[0]
	t.Logf("song=%s artist=%s duration=%s", song.Title, song.Artist, song.Duration)

	url, err := p.AudioURL(context.Background(), song, music.QualityAuto)
	if err != nil {
		t.Fatalf("audio: %v", err)
	}
	t.Logf("url=%.100s", url)

	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed, cannot verify duration")
	}
	out, err := exec.Command("ffprobe", "-v", "error",
		"-show_entries", "format=duration", "-of", "default=nw=1:nk=1",
		"-headers", "Referer: https://www.kuwo.cn/\r\n", url).Output()
	if err != nil {
		t.Fatalf("ffprobe: %v", err)
	}
	seconds, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil {
		t.Fatalf("parse duration %q: %v", out, err)
	}
	t.Logf("decoded duration=%.1fs", seconds)
	if seconds < 60 {
		t.Fatalf("got a %.1fs clip, expected a full track", seconds)
	}
}

// TestLiveKuwoAudioStream 校验解析结果同时带出音质档位与码率。
func TestLiveKuwoAudioStream(t *testing.T) {
	p := liveProvider(t)
	songs, err := p.Search(context.Background(), "十年 陈奕迅", music.SearchSongs, 5)
	if err != nil || len(songs) == 0 {
		t.Fatalf("search: %v", err)
	}
	stream, err := p.AudioStream(context.Background(), songs[0], music.QualityAuto)
	if err != nil {
		t.Fatalf("audio stream: %v", err)
	}
	t.Logf("tier=%s badge=%q bitrate=%d lossless=%v format=%s",
		stream.Tier, stream.Badge(), stream.Bitrate, stream.Lossless, stream.Format)
	if stream.Bitrate == 0 && !stream.Lossless {
		t.Fatalf("有损流应带码率: %+v", stream)
	}
	if stream.Badge() == "" {
		t.Fatalf("320K 流应归入 HQ: %+v", stream)
	}
	if !strings.HasPrefix(stream.URL, "http") {
		t.Fatalf("地址不合法: %q", stream.URL)
	}
}

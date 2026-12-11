package qq

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"music-tui/internal/config"
	"music-tui/internal/music"
)

// TestLiveSearch is opt-in: MUSIC_TUI_LIVE=1 go test ./internal/music/qq -run TestLiveSearch
func TestLiveSearch(t *testing.T) {
	if os.Getenv("MUSIC_TUI_LIVE") != "1" {
		t.Skip("set MUSIC_TUI_LIVE=1 to run live QQ Music API checks")
	}
	client := newAPIClient()

	songs, err := client.search(context.Background(), "周杰伦", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(songs) == 0 {
		t.Fatal("live song search returned no songs")
	}
	foundOriginal := false
	for _, song := range songs {
		if strings.Contains(song.Artist, "周杰伦") {
			foundOriginal = true
		}
	}
	if !foundOriginal {
		t.Fatalf("live search did not return original artist: %+v", songs)
	}

	byArtist, err := client.search(context.Background(), "林俊杰", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(byArtist) == 0 {
		t.Fatal("live artist search returned no songs")
	}
}

// TestLiveCreateWXLogin is opt-in and only verifies QR creation, not scanning.
func TestLiveCreateWXLogin(t *testing.T) {
	if os.Getenv("MUSIC_TUI_LIVE") != "1" {
		t.Skip("set MUSIC_TUI_LIVE=1 to run live QQ Music API checks")
	}
	client := newAPIClient()
	session, err := client.createWXLogin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(session.QRImage) == 0 || !bytes.HasPrefix(session.QRImage, []byte("\x89PNG")) && !bytes.HasPrefix(session.QRImage, []byte("\xff\xd8")) {
		t.Fatalf("unexpected qr image bytes: %x", session.QRImage[:min(8, len(session.QRImage))])
	}
	if !strings.Contains(session.Key, "type=wx") {
		t.Fatalf("unexpected session key: %s", session.Key)
	}
}

// TestLivePoll verifies the 15-second long-poll endpoint can be read.
func TestLivePoll(t *testing.T) {
	if os.Getenv("MUSIC_TUI_LIVE") != "1" {
		t.Skip("set MUSIC_TUI_LIVE=1 to run live QQ Music API checks")
	}
	client := newAPIClient()
	client.SetLogger(func(line string) { t.Log(line) })
	session, err := client.createWXLogin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.checkWXLogin(context.Background(), session.Key)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != music.LoginWaiting && result.Status != music.LoginScanned {
		t.Fatalf("unexpected live poll status %s: %s", result.Status, result.Message)
	}
}

// TestLiveAudioURL verifies that a saved login can resolve a free song URL.
// The 陈粒 case pins the bug where media_mid was used to build filenames and
// every free track answered 101404.
func TestLiveAudioURL(t *testing.T) {
	if os.Getenv("MUSIC_TUI_LIVE") != "1" {
		t.Skip("set MUSIC_TUI_LIVE=1 to run live QQ Music API checks")
	}
	client := newAPIClient()
	client.SetLogger(func(line string) { t.Log(line) })
	store, err := config.NewCookieStore(filepath.Join(os.Getenv("HOME"), "Library", "Application Support", "music-tui", "cookies.json"))
	if err != nil {
		t.Fatal(err)
	}
	cookie := store.Get("qq")
	if cookie == "" {
		t.Skip("no saved qq cookie")
	}

	for _, keyword := range []string{"晴天", "陈粒"} {
		songs, err := client.search(context.Background(), keyword, 10)
		if err != nil {
			t.Fatal(err)
		}
		resolved := 0
		for _, song := range songs {
			if song.IsVIP {
				continue
			}
			url, err := client.audioURL(context.Background(), song, music.QualityAuto, cookie)
			if err != nil {
				t.Logf("%s / %s failed: %v", keyword, song.Title, err)
				continue
			}
			if url == "" {
				t.Fatalf("%s resolved empty url", song.Title)
			}
			resolved++
		}
		if resolved == 0 {
			t.Fatalf("no free song URL could be resolved for %q", keyword)
		}
	}
}

// TestLiveLyrics guards the lyric regression: every song used to show
// "暂无歌词" because music-lib's encrypted payload never decoded.
func TestLiveLyrics(t *testing.T) {
	if os.Getenv("MUSIC_TUI_LIVE") != "1" {
		t.Skip("set MUSIC_TUI_LIVE=1 to run live QQ Music API checks")
	}
	client := newAPIClient()
	songs, err := client.search(context.Background(), "陈粒 小半", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(songs) == 0 {
		t.Fatal("no songs")
	}
	lrc, _, err := client.lyricText(context.Background(), songs[0].Extra["songmid"], "")
	if err != nil {
		t.Fatalf("lyric fetch: %v", err)
	}
	if !strings.Contains(lrc, "[00:") || !strings.Contains(lrc, "[ti:") {
		t.Fatalf("lyric does not look like LRC: %.200s", lrc)
	}
	t.Logf("lrc bytes=%d head=%.80s", len(lrc), strings.ReplaceAll(lrc, "\n", " | "))
}

// TestLiveLyricSearch verifies the candidate list used by the C shortcut.
func TestLiveLyricSearch(t *testing.T) {
	if os.Getenv("MUSIC_TUI_LIVE") != "1" {
		t.Skip("set MUSIC_TUI_LIVE=1 to run live QQ Music API checks")
	}
	client := newAPIClient()
	cands, err := client.searchLyrics(context.Background(), "小半 陈粒", 6)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) == 0 {
		t.Fatal("no lyric candidates")
	}
	for _, c := range cands {
		if c.ID == "" || c.Title == "" {
			t.Fatalf("incomplete candidate: %+v", c)
		}
	}
	t.Logf("candidates=%d first=%+v", len(cands), cands[0])
	lrc, _, err := client.lyricText(context.Background(), cands[0].ID, "")
	if err != nil {
		t.Fatalf("candidate lyric fetch: %v", err)
	}
	if !strings.Contains(lrc, "[00:") {
		t.Fatalf("candidate lyric missing timestamps")
	}
}

// TestLiveAudioStreamTier 验证解析结果如实带出实际命中档位。
// 未登录/非会员请求无损会拿到 104003，最终落到 OGG 或 MP3，
// 界面必须显示降级后的真实档位而不是用户请求的 Auto。
func TestLiveAudioStreamTier(t *testing.T) {
	if os.Getenv("MUSIC_TUI_LIVE") != "1" {
		t.Skip("set MUSIC_TUI_LIVE=1 to run live QQ Music API checks")
	}
	client := newAPIClient()
	client.SetLogger(func(line string) { t.Log(line) })
	store, err := config.NewCookieStore(filepath.Join(os.Getenv("HOME"), "Library", "Application Support", "music-tui", "cookies.json"))
	if err != nil {
		t.Fatal(err)
	}
	cookie := store.Get("qq")
	if cookie == "" {
		t.Skip("no saved qq cookie")
	}

	songs, err := client.search(context.Background(), "陈粒", 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, song := range songs {
		if song.IsVIP {
			continue
		}
		stream, err := client.audioStream(context.Background(), song, music.QualityAuto, cookie)
		if err != nil {
			continue
		}
		t.Logf("%s → tier=%s badge=%q bitrate=%d lossless=%v format=%s",
			song.Title, stream.Tier, stream.Badge(), stream.Bitrate, stream.Lossless, stream.Format)
		if stream.Lossless && stream.Badge() != "SQ" {
			t.Fatalf("无损流应归入 SQ: %+v", stream)
		}
		if !stream.Lossless && stream.Bitrate == 0 {
			t.Fatalf("有损流应带码率: %+v", stream)
		}
		if stream.Lossless && stream.Format != "flac" {
			t.Fatalf("无损档位格式不符: %+v", stream)
		}
		return
	}
	t.Fatal("no free song could be resolved")
}

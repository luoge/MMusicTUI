package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"music-tui/internal/config"
	"music-tui/internal/cover"
	"music-tui/internal/debug"
	liblyric "music-tui/internal/lyric"
	"music-tui/internal/music"
	musickuwo "music-tui/internal/music/kuwo"
	locallib "music-tui/internal/music/local"
	musicqq "music-tui/internal/music/qq"
	"music-tui/internal/wave"

	"github.com/charmbracelet/bubbles/textinput"
)

var ansiPattern = regexp.MustCompile("\x1b\\[[0-9;]*m")

// TestVisualLayoutDump prints the rendered UI with ANSI stripped so layout
// regressions can be eyeballed. Opt-in: MUSIC_TUI_ZZ=1 go test ./internal/app -run TestVisualLayoutDump -v
func TestVisualLayoutDump(t *testing.T) {
	if os.Getenv("MUSIC_TUI_ZZ") != "1" {
		t.Skip("visual only")
	}
	store, _ := config.NewCookieStore(filepath.Join(t.TempDir(), "cookies.json"))
	provider := musicqq.New(store)
	registry := music.NewRegistry()
	_ = registry.Register(provider)

	songs := []music.Song{
		{ID: "001", Source: music.SourceQQ, Title: "小半", Artist: "陈粒", Album: "小梦大半", Duration: 4*time.Minute + 57*time.Second},
		{ID: "002", Source: music.SourceQQ, Title: "Unstoppable", Artist: "Sia", Album: "This Is Acting", Duration: 3*time.Minute + 37*time.Second},
		{ID: "003", Source: music.SourceQQ, Title: "滚滚红尘", Artist: "陈淑桦", Album: "生生世世", Duration: 4*time.Minute + 21*time.Second},
		{ID: "004", Source: music.SourceQQ, Title: "Gentle Years", Artist: "Dr.yyds", Album: "Midnight", Duration: 4*time.Minute + 4*time.Second},
	}
	lyrics := liblyric.Build(
		"[00:00.00]小半 - 陈粒\n[00:01.00]不敢回看\n[00:05.00]左顾右盼不自然的暗自喜欢\n[00:09.00]偷偷搭讪总没完地坐立难安\n[00:13.00]试探说晚安\n[00:17.00]多空泛又心酸\n[00:21.00]低头呢喃\n[00:25.00]对你的偏爱太过于明目张胆\n",
		"[00:01.00]Dare not look back\n[00:05.00]Glancing around, restless\n[00:09.00]Chatting up, never ending\n",
	)
	lyrics.Origin = "自动匹配"

	peaks := make([]float64, 80)
	for i := range peaks {
		peaks[i] = float64((i*37)%100) / 100
	}

	m := &Model{
		registry:    registry,
		provider:    provider,
		search:      textinput.New(),
		queue:       songs,
		queueCursor: 1,
		focus:       focusQueue,
		current:     &songs[0],
		lyrics:      lyrics,
		position:    6 * time.Second,
		duration:    songs[0].Duration,
		volume:      85,
		status:      "正在播放 · F000 · flac",
		coverData:   mustPNG(t),
		waveFrames:  peaks,
		waveRate:    wave.FrameRate,
	}
	for _, size := range [][2]int{{120, 44}, {84, 28}} {
		m.width, m.height = size[0], size[1]
		m.renderCover()
		t.Logf("=== %dx%d cover=%v", size[0], size[1], m.coverArtSize)
		t.Logf("\n%s", ansiPattern.ReplaceAllString(m.View(), ""))
	}
}

// TestVisualLayoutLive renders a frame using real QQ data: cover art, lyric
// sheet and decoded waveform. Opt-in, needs a saved login.
func TestVisualLayoutLive(t *testing.T) {
	if os.Getenv("MUSIC_TUI_LIVE") != "1" {
		t.Skip("set MUSIC_TUI_LIVE=1 to render a live frame")
	}
	store, err := config.NewCookieStore(filepath.Join(os.Getenv("HOME"), "Library", "Application Support", "music-tui", "cookies.json"))
	if err != nil {
		t.Fatal(err)
	}
	if store.Get("qq") == "" {
		t.Skip("no saved qq cookie")
	}
	provider := musicqq.New(store)
	registry := music.NewRegistry()
	if err := registry.Register(provider); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	songs, err := provider.Search(ctx, "陈粒 小半", music.SearchSongs, 5)
	if err != nil || len(songs) == 0 {
		t.Fatalf("search: %v", err)
	}
	song := songs[0]
	lyrics, err := provider.Lyrics(ctx, song)
	if err != nil {
		t.Fatalf("lyrics: %v", err)
	}

	var coverData []byte
	if data, err := cover.Fetch(ctx, song.CoverURL); err == nil {
		coverData = data
		if art, err := cover.Decode(data, 20, 10); err == nil {
			distinct := map[string]bool{}
			for i := 0; i+2 < len(art.RGB); i += 3 {
				distinct[fmt.Sprintf("%d,%d,%d", art.RGB[i], art.RGB[i+1], art.RGB[i+2])] = true
			}
			t.Logf("cover bytes=%d cells=20x10 distinct_colors=%d", len(data), len(distinct))
			if len(distinct) < 20 {
				t.Fatalf("cover rendered with only %d colors, looks blank", len(distinct))
			}
		}
	} else {
		t.Logf("cover fetch failed: %v", err)
	}

	var peaks []float64
	if url, err := provider.AudioURL(ctx, song, music.QualityAuto); err == nil {
		peaks, err = wave.Frames(ctx, url, 900)
		if err != nil {
			t.Logf("wave failed: %v", err)
		}
	}

	m := &Model{
		registry:    registry,
		provider:    provider,
		search:      textinput.New(),
		queue:       songs,
		queueCursor: 0,
		focus:       focusQueue,
		current:     &songs[0],
		lyrics:      lyrics,
		playing:     true,
		position:    45 * time.Second,
		duration:    song.Duration,
		volume:      85,
		status:      "正在播放",
		coverData:   coverData,
		waveFrames:  peaks,
		waveRate:    wave.FrameRate,
	}
	m.width, m.height = 120, 44
	m.renderCover()
	t.Logf("lyric lines=%d origin=%s peaks=%d", len(lyrics.Lines), lyrics.Origin, len(peaks))
	t.Logf("\n%s", ansiPattern.ReplaceAllString(m.View(), ""))
}

// TestVisualLayoutLiveKuwo renders a frame from Kuwo data end to end:
// search -> lyrics -> cover -> waveform.
func TestVisualLayoutLiveKuwo(t *testing.T) {
	if os.Getenv("MUSIC_TUI_LIVE") != "1" {
		t.Skip("set MUSIC_TUI_LIVE=1 to render a live Kuwo frame")
	}
	store, err := config.NewCookieStore(filepath.Join(t.TempDir(), "cookies.json"))
	if err != nil {
		t.Fatal(err)
	}
	provider := musickuwo.New(store)
	provider.SetLogger(func(line string) { t.Log(line) })
	registry := music.NewRegistry()
	if err := registry.Register(provider); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	songs, err := provider.Search(ctx, "陈粒 小半", music.SearchSongs, 5)
	if err != nil || len(songs) == 0 {
		t.Fatalf("search: %v", err)
	}
	song := songs[0]
	lyrics, err := provider.Lyrics(ctx, song)
	if err != nil {
		t.Fatalf("lyrics: %v", err)
	}

	var coverData []byte
	if song.CoverURL != "" {
		if data, err := cover.Fetch(ctx, song.CoverURL); err == nil {
			coverData = data
			t.Logf("kuwo cover bytes=%d", len(data))
		} else {
			t.Logf("kuwo cover fetch failed: %v", err)
		}
	}

	var frames []float64
	url, err := provider.AudioURL(ctx, song, music.QualityAuto)
	if err != nil {
		t.Fatalf("audio: %v", err)
	}
	frames, err = wave.Frames(ctx, url, 900)
	if err != nil {
		t.Fatalf("wave: %v", err)
	}

	m := &Model{
		registry:    registry,
		provider:    provider,
		source:      music.SourceKuwo,
		providers:   map[music.Source]music.Provider{music.SourceKuwo: provider},
		search:      textinput.New(),
		queue:       songs,
		focus:       focusQueue,
		queueCursor: 0,
		current:     &songs[0],
		lyrics:      lyrics,
		playing:     true,
		position:    45 * time.Second,
		duration:    song.Duration,
		volume:      80,
		status:      "酷我音乐 · 免登录",
		coverData:   coverData,
		waveFrames:  frames,
		waveRate:    wave.FrameRate,
	}
	m.width, m.height = 120, 44
	m.renderCover()
	t.Logf("audio url ok, lyrics=%d frames=%d", len(lyrics.Lines), len(frames))
	t.Logf("\n%s", ansiPattern.ReplaceAllString(m.View(), ""))
}

// TestLiveLocalCoverFallback 用真实酷我接口验证本地曲目的封面兜底。
func TestLiveLocalCoverFallback(t *testing.T) {
	if os.Getenv("MUSIC_TUI_LIVE") != "1" {
		t.Skip("set MUSIC_TUI_LIVE=1 to hit the Kuwo endpoints")
	}
	dir := t.TempDir()
	store, err := config.NewCookieStore(filepath.Join(dir, "cookies.json"))
	if err != nil {
		t.Fatal(err)
	}
	kuwo := musickuwo.New(store)
	localProvider := locallib.New()
	logger, err := debug.New(filepath.Join(dir, "debug.log"))
	if err != nil {
		t.Fatal(err)
	}

	m := &Model{
		providers: map[music.Source]music.Provider{
			music.SourceKuwo:  kuwo,
			music.SourceLocal: localProvider,
		},
		coverStore: &config.BlobStore{Dir: filepath.Join(dir, "covers")},
		debugLog:   logger,
	}

	song := music.Song{
		ID: "live-local-1", Source: music.SourceLocal, Title: "小半", Artist: "陈粒",
		Extra: map[string]string{"path": filepath.Join(dir, "missing.mp3")},
	}
	result, ok := m.coverCmd(song)().(coverMsg)
	if !ok {
		t.Fatal("期望 coverMsg")
	}
	if result.err != nil {
		t.Fatalf("封面兜底失败: %v", result.err)
	}
	if len(result.data) < 2000 {
		t.Fatalf("封面数据过小: %d bytes", len(result.data))
	}
	t.Logf("封面字节数=%d", len(result.data))
}

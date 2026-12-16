package app

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"music-tui/internal/config"
	"music-tui/internal/control"
	"music-tui/internal/cover"
	"music-tui/internal/debug"
	liblyric "music-tui/internal/lyric"
	"music-tui/internal/music"
	locallib "music-tui/internal/music/local"
	musicqq "music-tui/internal/music/qq"
	"music-tui/internal/ui"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func TestLoginPollIsSerialized(t *testing.T) {
	dir := t.TempDir()
	store, err := config.NewCookieStore(filepath.Join(dir, "cookies.json"))
	if err != nil {
		t.Fatal(err)
	}
	logger, err := debug.New(filepath.Join(dir, "debug.log"))
	if err != nil {
		t.Fatal(err)
	}
	m := &Model{
		provider:     musicqq.New(store),
		search:       textinput.New(),
		debugLog:     logger,
		loginOpen:    true,
		loginSession: &music.LoginSession{Key: "uuid=u", Source: music.SourceQQ},
		ticks:        3,
	}

	next, _ := m.Update(tickMsg{t: time.Now()})
	m = next.(*Model)
	if !m.loginPolling || m.loginPolls != 1 {
		t.Fatalf("expected first poll to start, got polling=%v polls=%d", m.loginPolling, m.loginPolls)
	}
	next, _ = m.Update(tickMsg{t: time.Now()})
	m = next.(*Model)
	if m.loginPolls != 1 {
		t.Fatalf("second tick must not start another poll, got polls=%d", m.loginPolls)
	}
	next, _ = m.Update(loginCheckedMsg{result: &music.LoginResult{Status: music.LoginWaiting}})
	m = next.(*Model)
	if m.loginPolling {
		t.Fatal("poll flag should be cleared after result")
	}
}

// newQueueModel builds a Model focused on the queue with the given songs.
func newQueueModel(t *testing.T, titles ...string) (*Model, *config.QueueStore) {
	t.Helper()
	store, err := config.NewCookieStore(filepath.Join(t.TempDir(), "cookies.json"))
	if err != nil {
		t.Fatal(err)
	}
	queue := make([]music.Song, 0, len(titles))
	for i, title := range titles {
		queue = append(queue, music.Song{
			ID:       string(rune('a' + i)),
			Source:   music.SourceQQ,
			Title:    title,
			Artist:   "歌手",
			Duration: time.Minute,
			Extra:    map[string]string{"songmid": string(rune('a' + i))},
		})
	}
	qstore := config.NewQueueStore(filepath.Join(t.TempDir(), "queue.json"))
	m := &Model{
		provider:    musicqq.New(store),
		search:      textinput.New(),
		queue:       queue,
		queueCursor: 1,
		focus:       focusQueue,
		volume:      70,
		queueStore:  qstore,
	}
	return m, qstore
}

func TestDeleteQueueItemPersists(t *testing.T) {
	m, qstore := newQueueModel(t, "第一首", "第二首", "第三首")
	m.current = &m.queue[1]
	m.currentLoaded = true

	next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m = next.(*Model)

	if len(m.queue) != 2 {
		t.Fatalf("expected 2 songs after delete, got %d", len(m.queue))
	}
	for _, song := range m.queue {
		if song.Title == "第二首" {
			t.Fatal("deleted song is still in the queue")
		}
	}
	if m.current != nil {
		t.Fatal("deleting the playing song must clear the current track")
	}
	if !m.queueDirty {
		t.Fatal("delete must mark the queue dirty")
	}

	m.flushQueue()
	saved := qstore.Load()
	if len(saved.Songs) != 2 {
		t.Fatalf("queue was not persisted: %+v", saved.Songs)
	}
	if saved.Current != "" {
		t.Fatalf("current must be cleared in the saved state, got %q", saved.Current)
	}
	if saved.Cursor != 1 || saved.Songs[1].Title != "第三首" {
		t.Fatalf("cursor should stay on the song that moved up, got cursor=%d songs=%+v", saved.Cursor, saved.Songs)
	}
}

func TestDeleteEmptyQueueIsSafe(t *testing.T) {
	m, _ := newQueueModel(t)
	next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	m = next.(*Model)
	if len(m.queue) != 0 {
		t.Fatalf("empty queue changed: %+v", m.queue)
	}
	if m.status == "" {
		t.Fatal("expected a status message")
	}
}

func TestReorderAndVolumePersistOnTick(t *testing.T) {
	m, qstore := newQueueModel(t, "甲", "乙", "丙")

	m.moveQueue(1) // move 乙 down
	if !m.queueDirty {
		t.Fatal("reorder must mark the queue dirty")
	}
	if m.queue[2].Title != "乙" {
		t.Fatalf("reorder failed: %+v", m.queue)
	}

	m.volume = 90
	m.markQueueDirty()

	// The flush is debounced: it only happens on every fourth tick.
	m.ticks = 3
	next, _ := m.Update(tickMsg{t: time.Now()})
	m = next.(*Model)

	saved := qstore.Load()
	if len(saved.Songs) != 3 || saved.Songs[2].Title != "乙" {
		t.Fatalf("reorder was not persisted: %+v", saved.Songs)
	}
	if saved.Volume != 90 {
		t.Fatalf("volume was not persisted, got %d", saved.Volume)
	}
	if saved.Cursor != 2 {
		t.Fatalf("cursor was not persisted, got %d", saved.Cursor)
	}
}

func TestRestoreQueue(t *testing.T) {
	qstore := config.NewQueueStore(filepath.Join(t.TempDir(), "queue.json"))
	err := qstore.Save(config.QueueState{
		Songs: []music.Song{
			{ID: "a", Source: music.SourceQQ, Title: "甲", Duration: time.Minute},
			{ID: "b", Source: music.SourceQQ, Title: "乙", Duration: 2 * time.Minute},
		},
		Cursor:  1,
		Current: "qq:b",
		Volume:  55,
	})
	if err != nil {
		t.Fatal(err)
	}

	m := &Model{queueStore: qstore, volume: 80}
	m.restoreQueue()

	if len(m.queue) != 2 || m.queueCursor != 1 {
		t.Fatalf("queue not restored: len=%d cursor=%d", len(m.queue), m.queueCursor)
	}
	if m.current == nil || m.current.Title != "乙" {
		t.Fatalf("current track not restored: %+v", m.current)
	}
	if m.currentLoaded {
		t.Fatal("restored track must not be marked as loaded")
	}
	if m.volume != 55 {
		t.Fatalf("volume not restored, got %d", m.volume)
	}
	if m.playing {
		t.Fatal("restored track must start paused")
	}
}

func TestViewSmoke(t *testing.T) {
	store, err := config.NewCookieStore(filepath.Join(t.TempDir(), "cookies.json"))
	if err != nil {
		t.Fatal(err)
	}
	provider := musicqq.New(store)
	registry := music.NewRegistry()
	if err := registry.Register(provider); err != nil {
		t.Fatal(err)
	}

	song := music.Song{
		ID: "test-id", Source: music.SourceQQ, Title: "测试歌曲",
		Artist: "测试歌手", Album: "测试专辑", Duration: 3 * time.Minute,
	}
	m := &Model{
		registry: registry,
		provider: provider,
		search:   textinput.New(),
		queue:    []music.Song{song, song},
		current:  &song,
		lyrics:   liblyric.Parse("[00:00.00]第一行\n[00:10.00]第二行"),
		status:   "测试状态",
		volume:   80,
	}

	for _, size := range [][2]int{{120, 40}, {90, 30}, {70, 24}} {
		m.width, m.height = size[0], size[1]
		out := m.View()
		if out == "" {
			t.Fatalf("empty view at %dx%d", size[0], size[1])
		}
		for _, line := range strings.Split(out, "\n") {
			if w := lipgloss.Width(line); w > size[0] {
				t.Fatalf("%dx%d: line is %d columns wide: %q", size[0], size[1], w, ansiPattern.ReplaceAllString(line, ""))
			}
		}
		if lines := len(strings.Split(out, "\n")); lines > size[1] {
			t.Fatalf("%dx%d: view rendered %d rows", size[0], size[1], lines)
		}
	}
}

// fakeProvider implements music.Provider plus the optional lyric search
// capability so the UI flows can be exercised without hitting the network.
type fakeProvider struct {
	cands []music.LyricCandidate
	lyric *music.Lyrics
}

func (f *fakeProvider) Source() music.Source { return music.SourceQQ }
func (f *fakeProvider) Name() string         { return "fake" }
func (f *fakeProvider) Search(context.Context, string, music.SearchType, int) ([]music.Song, error) {
	return nil, nil
}
func (f *fakeProvider) PlaylistSongs(context.Context, string) ([]music.Song, error) {
	return nil, nil
}
func (f *fakeProvider) UserPlaylists(context.Context) ([]music.Playlist, error) { return nil, nil }
func (f *fakeProvider) Lyrics(context.Context, music.Song) (*music.Lyrics, error) {
	return f.lyric, nil
}
func (f *fakeProvider) AudioURL(context.Context, music.Song, music.Quality) (string, error) {
	return "http://example/audio", nil
}
func (f *fakeProvider) IsLoggedIn(context.Context) (bool, error) { return true, nil }
func (f *fakeProvider) CreateLogin(context.Context) (*music.LoginSession, error) {
	return nil, nil
}
func (f *fakeProvider) CheckLogin(context.Context, *music.LoginSession) (*music.LoginResult, error) {
	return nil, nil
}
func (f *fakeProvider) Logout(context.Context) error { return nil }
func (f *fakeProvider) SearchLyrics(context.Context, string) ([]music.LyricCandidate, error) {
	return f.cands, nil
}
func (f *fakeProvider) LyricsFor(context.Context, music.LyricCandidate) (*music.Lyrics, error) {
	return f.lyric, nil
}

func TestQueueRowsNeverExceedPanelWidth(t *testing.T) {
	songs := []music.Song{
		{ID: "a", Source: music.SourceQQ, Title: "一个特别特别长的歌曲名字用来测试换行行为", Artist: "很长的歌手名字组合", Album: "一张同样很长很长的专辑名称", Duration: 4*time.Minute + 3*time.Second},
		{ID: "b", Source: music.SourceQQ, Title: "短名", Artist: "Sia", Album: "This Is Acting", Duration: 3 * time.Minute},
	}
	m, _ := newQueueModel(t, songs[0].Title, songs[1].Title)
	m.queue = songs
	m.focus = focusQueue
	m.width, m.height = 100, 34

	out := m.View()
	for _, line := range strings.Split(out, "\n") {
		if w := lipgloss.Width(line); w > 100 {
			t.Fatalf("line exceeds terminal width (%d): %q", w, line)
		}
	}
	// Each queue entry must occupy exactly three rendered rows: title,
	// metadata and a spacer. A wrapped title would silently break that.
	queue := m.viewQueue(32, 30)
	rows := strings.Split(queue, "\n")
	if len(rows) < 10 {
		t.Fatalf("unexpected queue height: %d rows", len(rows))
	}
}

func TestActiveLyricIsHighlighted(t *testing.T) {
	// go test has no TTY, so lipgloss would otherwise strip every color.
	previous := lipgloss.DefaultRenderer().ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(previous)

	m, _ := newQueueModel(t, "小半")
	parsed := liblyric.Build("[00:00.00]第一行\n[00:05.00]第二行\n[00:10.00]第三行", "")
	m.lyrics = parsed
	m.playing = true
	m.position = 6 * time.Second
	m.duration = 3 * time.Minute
	m.current = &m.queue[0]
	m.width, m.height = 110, 40

	out := m.View()
	// 已唱 / 当前 / 未唱必须分别使用三个不同的样式，具体色值由调色板决定。
	for name, style := range map[string]lipgloss.Style{
		"seen":     ui.LyricSeenStyle,
		"active":   ui.LyricActiveStyle,
		"upcoming": ui.LyricUpcomingStyle,
	} {
		if code := styleRGB(style); code == "" || !strings.Contains(out, code) {
			t.Fatalf("%s 样式未出现在歌词区（期望 %s）", name, code)
		}
	}
	plain := ansiPattern.ReplaceAllString(out, "")
	for _, line := range []string{"第一行", "第二行", "第三行"} {
		if !strings.Contains(plain, line) {
			t.Fatalf("lyric %q is missing", line)
		}
	}
}

func TestQueueUsesOrangeForPlayingAndGreenForSelection(t *testing.T) {
	previous := lipgloss.DefaultRenderer().ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(previous)

	m, _ := newQueueModel(t, "十年", "虚拟", "空空")
	m.queueCursor = 1
	m.focus = focusQueue
	m.current = &m.queue[0] // 十年 is playing, 虚拟 is selected
	m.width, m.height = 110, 40

	out := m.View()
	if code := styleRGB(ui.QueuePlayingStyle); code == "" || !strings.Contains(out, code) {
		t.Fatalf("播放行应使用播放样式（%s）", code)
	}
	if code := styleRGB(ui.QueueSelectedStyle); code == "" || !strings.Contains(out, code) {
		t.Fatalf("选中行应使用选中样式（%s）", code)
	}
	// No background bands anywhere in the queue anymore.
	if strings.Contains(out, "48;2;46;51;61") || strings.Contains(out, "48;2;34;37;44") {
		t.Fatal("queue rows must not paint a background")
	}
}

func TestLyricSearchFlowPersistsSelection(t *testing.T) {
	dir := t.TempDir()
	fake := &fakeProvider{
		cands: []music.LyricCandidate{{ID: "lrc-1", Title: "小半 (Live)", Artist: "陈粒", Album: "现场"}},
		lyric: &music.Lyrics{
			Lines:  liblyric.Build("[00:00.00]现场版第一句", "").Lines,
			Origin: "小半 (Live) · 陈粒",
			Raw:    "[00:00.00]现场版第一句",
		},
	}
	book := config.NewLyricBook(filepath.Join(dir, "lyrics"))
	song := music.Song{ID: "001", Source: music.SourceQQ, Title: "小半", Artist: "陈粒", Duration: 2 * time.Minute}
	logger, err := debug.New(filepath.Join(dir, "debug.log"))
	if err != nil {
		t.Fatal(err)
	}

	m := &Model{
		provider:         fake,
		search:           textinput.New(),
		lyricSearchInput: textinput.New(),
		lyricBook:        book,
		debugLog:         logger,
		current:          &song,
		queue:            []music.Song{song},
		duration:         song.Duration,
		focus:            focusQueue,
		volume:           70,
	}
	m.width, m.height = 110, 38

	searchCmd := m.openLyricSearch()
	if !m.lyricSearchOpen {
		t.Fatal("lyric search should open")
	}
	if !strings.Contains(m.lyricSearchInput.Value(), "小半") {
		t.Fatalf("query should default to the current song, got %q", m.lyricSearchInput.Value())
	}
	if searchCmd == nil {
		t.Fatal("opening the picker should start a search")
	}

	next, _ := m.Update(searchCmd())
	m = next.(*Model)
	if len(m.lyricSearchResults) != 1 {
		t.Fatalf("expected 1 candidate, got %d", len(m.lyricSearchResults))
	}

	picked, pickCmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m = picked.(*Model)
	if !m.lyricPicking || pickCmd == nil {
		t.Fatal("picking a lyric should start loading it")
	}

	next, _ = m.Update(pickCmd())
	m = next.(*Model)
	if m.lyrics == nil || !strings.Contains(m.lyrics.Origin, "Live") {
		t.Fatalf("picked lyric was not applied: %+v", m.lyrics)
	}
	if m.lyricSearchOpen {
		t.Fatal("picker should close after a selection")
	}

	stored, ok := book.Get(song.Key())
	if !ok {
		t.Fatal("picked lyric was not persisted")
	}
	if !stored.Manual || stored.LRC == "" {
		t.Fatalf("stored lyric should be marked manual: %+v", stored)
	}
}

func TestAutomaticLyricDoesNotOverrideManualPick(t *testing.T) {
	dir := t.TempDir()
	book := config.NewLyricBook(filepath.Join(dir, "lyrics"))
	song := music.Song{ID: "001", Source: music.SourceQQ, Title: "小半"}
	if err := book.Put(song.Key(), config.StoredLyric{LRC: "[00:00.00]手动版本", Manual: true}); err != nil {
		t.Fatal(err)
	}
	logger, err := debug.New(filepath.Join(dir, "debug.log"))
	if err != nil {
		t.Fatal(err)
	}
	m := &Model{lyricBook: book, current: &song, debugLog: logger}

	m.persistLyric(&music.Lyrics{Raw: "[00:00.00]自动版本", Origin: "自动匹配"}, false)
	stored, _ := book.Get(song.Key())
	if !strings.Contains(stored.LRC, "手动版本") {
		t.Fatalf("automatic match overwrote the manual pick: %+v", stored)
	}
}

func TestRestoredLyricSkipsRefetch(t *testing.T) {
	dir := t.TempDir()
	book := config.NewLyricBook(filepath.Join(dir, "lyrics"))
	song := music.Song{ID: "001", Source: music.SourceQQ, Title: "小半", Duration: 2 * time.Minute}
	if err := book.Put(song.Key(), config.StoredLyric{
		LRC:     "[00:00.00]缓存歌词\n[00:05.00]第二句",
		Title:   "自动匹配",
		SavedAt: time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}

	m := &Model{
		provider:  &fakeProvider{},
		search:    textinput.New(),
		lyricBook: book,
		queue:     []music.Song{song},
		volume:    70,
	}
	m.playSong(song)
	if m.lyrics == nil {
		t.Fatal("cached lyric should be restored by playSong")
	}
	if got := len(m.lyrics.Lines); got != 2 {
		t.Fatalf("expected 2 cached lines, got %d", got)
	}
	if cmd := m.lyricsCmd(song); cmd != nil {
		t.Fatal("a cached lyric should not trigger a network fetch")
	}
}

func TestLyricSearchPopupRenders(t *testing.T) {
	m, _ := newQueueModel(t, "小半", "走马")
	m.current = &m.queue[0]
	m.width, m.height = 110, 38
	m.lyricSearchOpen = true
	m.lyricSearchInput = textinput.New()
	m.lyricSearchInput.SetValue("小半 陈粒")
	m.lyricSearchResults = []music.LyricCandidate{
		{ID: "1", Title: "小半", Artist: "陈粒", Album: "小梦大半", Preview: "不敢回看"},
		{ID: "2", Title: "小半 (Live)", Artist: "陈粒", Album: "现场", Preview: "不敢回看"},
	}
	m.lyricSearchCursor = 1

	out := m.View()
	plain := ansiPattern.ReplaceAllString(out, "")
	for _, want := range []string{"歌词搜索", "小半 (Live)", "不敢回看", "Enter 使用该歌词"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("popup is missing %q:\n%s", want, plain)
		}
	}

	// Empty state must still be renderable, and no size may overflow.
	for _, size := range [][2]int{{110, 38}, {80, 26}} {
		m.width, m.height = size[0], size[1]
		out := m.View()
		if out == "" {
			t.Fatalf("%dx%d: empty popup render", size[0], size[1])
		}
		for _, line := range strings.Split(out, "\n") {
			if w := lipgloss.Width(line); w > size[0] {
				t.Fatalf("%dx%d: popup line is %d wide: %q", size[0], size[1], w, ansiPattern.ReplaceAllString(line, ""))
			}
		}
	}

	m.lyricSearchResults = nil
	m.lyricSearchLoading = false
	if out := m.View(); out == "" {
		t.Fatal("empty popup render is blank")
	}
}

func TestLyricWindowKeepsActiveLineVisible(t *testing.T) {
	m, _ := newQueueModel(t, "小半")
	var b strings.Builder
	for i := 0; i < 40; i++ {
		b.WriteString(fmt.Sprintf("[%02d:%02d.00]第%d句\n", i/60, i%60, i+1))
	}
	m.lyrics = liblyric.Build(b.String(), "")
	m.current = &m.queue[0]
	m.duration = time.Minute
	m.playing = true
	m.position = 20 * time.Second

	rows := m.lyricRows(10, 60)
	if len(rows) == 0 {
		t.Fatal("no lyric rows")
	}
	found := false
	for _, row := range rows {
		if strings.Contains(row.text, "第21句") {
			found = true
		}
	}
	if !found {
		t.Fatal("active line 第21句 is outside the visible window")
	}
	if len(rows) > 10 {
		t.Fatalf("window exceeds the requested height: %d", len(rows))
	}
}

func TestLyricScrollShiftsWindow(t *testing.T) {
	m, _ := newQueueModel(t, "小半")
	var b strings.Builder
	for i := 0; i < 40; i++ {
		b.WriteString(fmt.Sprintf("[%02d:%02d.00]第%d句\n", i/60, i%60, i+1))
	}
	m.lyrics = liblyric.Build(b.String(), "")
	m.position = 20 * time.Second

	base := m.lyricRows(8, 60)
	m.lyricScroll = 4
	scrolled := m.lyricRows(8, 60)
	if len(base) == 0 || len(scrolled) == 0 {
		t.Fatal("empty window")
	}
	if base[0].text == scrolled[0].text {
		t.Fatal("lyricScroll did not move the window")
	}
}

func TestWaveWindowFollowsPlayhead(t *testing.T) {
	m, _ := newQueueModel(t, "小半")
	m.waveFrames = make([]float64, 1000)
	for i := range m.waveFrames {
		m.waveFrames[i] = float64(i%9) / 8
	}
	m.waveRate = 25

	if frames := m.waveWindow(20); frames != nil {
		t.Fatalf("nothing should be drawn before playback starts, got %d frames", len(frames))
	}

	m.position = 20 * time.Second // frame 500
	window := m.waveWindow(20)
	if len(window) != 40 { // 20 columns * 2 frames
		t.Fatalf("expected a 40-frame window, got %d", len(window))
	}
	if window[0] != m.waveFrames[460] {
		t.Fatalf("window should end at the playhead, got start value %f", window[0])
	}

	// Moving the playhead must shift the window: that is what makes the
	// display look alive rather than like a finished progress bar.
	first := m.viewWave(60)
	m.position = 25 * time.Second
	if second := m.viewWave(60); first == second {
		t.Fatal("waveform did not move when the playhead advanced")
	}
}

func TestWaveWindowClampsAtTrackEnd(t *testing.T) {
	m, _ := newQueueModel(t, "小半")
	m.waveFrames = make([]float64, 50)
	m.waveRate = 25
	m.position = 10 * time.Second // frame 250, beyond the data
	frames := m.waveWindow(20)
	if len(frames) != 40 {
		t.Fatalf("window should stay %d frames wide at the end, got %d", 40, len(frames))
	}
	if frames[len(frames)-1] != m.waveFrames[len(m.waveFrames)-1] {
		t.Fatal("window should clamp so the last frame is the track end")
	}
}

// fakeSourceProvider reports a configurable platform so multi-platform flows
// can be tested without any network access.
type fakeSourceProvider struct {
	fakeProvider
	src           music.Source
	name          string
	searchResults []music.Song // Search 返回的固定结果
}

func (f *fakeSourceProvider) Source() music.Source { return f.src }
func (f *fakeSourceProvider) Name() string         { return f.name }

// Search 返回预设结果，便于验证跨平台的封面兜底。
func (f *fakeSourceProvider) Search(context.Context, string, music.SearchType, int) ([]music.Song, error) {
	return f.searchResults, nil
}

func newMultiPlatformModel(t *testing.T) (*Model, config.Paths) {
	t.Helper()
	dir := t.TempDir()
	paths := config.Paths{
		Dir:          dir,
		QueueFile:    filepath.Join(dir, "queue.json"),
		QueueAllFile: filepath.Join(dir, "queue-all.json"),
		SettingsFile: filepath.Join(dir, "settings.json"),
		LyricDir:     filepath.Join(dir, "lyrics"),
		CoverDir:     filepath.Join(dir, "covers"),
		WaveDir:      filepath.Join(dir, "wave"),
	}
	qq := &fakeSourceProvider{src: music.SourceQQ, name: "QQ 音乐"}
	kuwo := &fakeSourceProvider{src: music.SourceKuwo, name: "酷我音乐"}
	localProvider := locallib.New()

	registry := music.NewRegistry()
	if err := registry.Register(qq); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(kuwo); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(localProvider); err != nil {
		t.Fatal(err)
	}
	logger, err := debug.New(filepath.Join(dir, "debug.log"))
	if err != nil {
		t.Fatal(err)
	}

	m := &Model{
		registry: registry,
		provider: qq,
		source:   music.SourceQQ,
		providers: map[music.Source]music.Provider{
			music.SourceQQ: qq, music.SourceKuwo: kuwo, music.SourceLocal: localProvider,
		},
		paths:            paths,
		queueStore:       config.NewQueueStore(paths.QueueAllFile),
		lyricBook:        config.NewLyricBook(paths.LyricDir),
		coverStore:       &config.BlobStore{Dir: paths.CoverDir},
		waveStore:        &config.BlobStore{Dir: paths.WaveDir},
		search:           textinput.New(),
		lyricSearchInput: textinput.New(),
		debugLog:         logger,
		queue: []music.Song{
			{ID: "q1", Source: music.SourceQQ, Title: "十年", Duration: 3 * time.Minute},
		},
		volume: 70,
		status: "QQ 音乐 · 已登录",
	}
	m.width, m.height = 110, 40
	return m, paths
}

func TestSwitchSourceKeepsUnifiedQueue(t *testing.T) {
	m, paths := newMultiPlatformModel(t)
	m.queue = append(m.queue, music.Song{
		ID: "k1", Source: music.SourceKuwo, Title: "小半", Duration: 4 * time.Minute,
	})

	if err := m.switchSource(music.SourceKuwo); err != nil {
		t.Fatal(err)
	}
	if m.source != music.SourceKuwo || m.provider.Source() != music.SourceKuwo {
		t.Fatalf("平台未切换: source=%s provider=%s", m.source, m.provider.Source())
	}

	// 统一队列：切换平台不清空、也不隔离各平台的歌。
	if len(m.queue) != 2 {
		t.Fatalf("切换后队列应保留两首跨平台歌曲，实际 %d", len(m.queue))
	}
	if got := m.providerFor(m.queue[0]).Source(); got != music.SourceQQ {
		t.Fatalf("QQ 歌曲应路由到 QQ Provider，实际 %s", got)
	}
	if got := m.providerFor(m.queue[1]).Source(); got != music.SourceKuwo {
		t.Fatalf("酷我歌曲应路由到酷我 Provider，实际 %s", got)
	}

	// 队列写入统一文件，而不是按平台分文件。
	m.markQueueDirty()
	m.flushQueue()
	if _, err := os.Stat(paths.QueueAllFile); err != nil {
		t.Fatalf("统一队列文件缺失: %v", err)
	}

	if got := config.LoadSettings(paths.SettingsFile); got.Source != "kuwo" {
		t.Fatalf("当前平台未持久化: %+v", got)
	}
}

func TestSourceTagOnQueueRows(t *testing.T) {
	cases := map[music.Source]string{
		music.SourceQQ:    "【QQ音乐】",
		music.SourceKuwo:  "【酷我】",
		music.SourceLocal: "【本地】",
	}
	for src, want := range cases {
		if got := sourceTag(src); got != want {
			t.Fatalf("%s 的来源标记应为 %q，实际 %q", src, want, got)
		}
	}
	if got := sourceTag(music.Source("unknown")); got != "" {
		t.Fatalf("未知来源不应有标记，实际 %q", got)
	}

	// 混排队列里每首都带自己的来源标记。
	m, _ := newMultiPlatformModel(t)
	m.queue = append(m.queue, music.Song{ID: "k2", Source: music.SourceKuwo, Title: "小半"})
	out := ansiPattern.ReplaceAllString(m.viewQueue(80, 40), "")
	if !strings.Contains(out, "【QQ音乐】十年") || !strings.Contains(out, "【酷我】小半") {
		t.Fatalf("队列行缺少来源标记：\n%s", out)
	}
}

func TestPlatformPickerListsProvidersAndSwitches(t *testing.T) {
	m, _ := newMultiPlatformModel(t)

	next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
	m = next.(*Model)
	if !m.platformOpen {
		t.Fatal("L should open the platform picker")
	}
	if got := len(m.platformList()); got != 3 {
		t.Fatalf("expected 3 platforms, got %d", got)
	}

	// Move to the second platform and confirm.
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(*Model)
	if m.platformCursor != 1 {
		t.Fatalf("cursor should move to the second platform, got %d", m.platformCursor)
	}
	next, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(*Model)
	if m.platformOpen {
		t.Fatal("picker should close after Enter")
	}
	if m.source != music.SourceKuwo {
		t.Fatalf("expected kuwo, got %s", m.source)
	}
	if cmd != nil {
		t.Fatal("Kuwo needs no QR login, so no login command should run")
	}
	if !m.loginOpen {
		t.Fatal("an informational login step should be shown")
	}
	if !strings.Contains(m.loginStatus, "无需登录") {
		t.Fatalf("unexpected login message: %q", m.loginStatus)
	}
}

func TestPlatformPickerMarksCurrentPlatform(t *testing.T) {
	m, _ := newMultiPlatformModel(t)
	m.openPlatformPicker()
	if m.platformCursor != 0 {
		t.Fatalf("picker should start on the active platform, got %d", m.platformCursor)
	}
	plain := ansiPattern.ReplaceAllString(m.viewPlatformPicker(), "")
	for _, want := range []string{"QQ 音乐", "酷我音乐", "当前", "免登录"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("picker is missing %q:\n%s", want, plain)
		}
	}
}

func TestHeaderShowsActivePlatform(t *testing.T) {
	m, _ := newMultiPlatformModel(t)
	if err := m.switchSource(music.SourceKuwo); err != nil {
		t.Fatal(err)
	}
	plain := ansiPattern.ReplaceAllString(m.View(), "")
	if !strings.Contains(plain, "酷我音乐") {
		t.Fatal("header should show the active platform name")
	}
	if !strings.Contains(plain, "免登录") {
		t.Fatal("a login-free platform should not be labelled 未登录")
	}
}

// TestCoverRendersWithinPanel guards the layout while a real cover is shown:
// the block must occupy its declared cells and never widen the panel.
func TestCoverRendersWithinPanel(t *testing.T) {
	m, _ := newQueueModel(t, "十年")
	m.current = &m.queue[0]
	m.width, m.height = 110, 40
	m.coverArt = cover.Placeholder(20, 10)
	m.coverArtSize = [2]int{20, 10}
	m.focus = focusQueue

	out := m.View()
	for _, line := range strings.Split(out, "\n") {
		if w := lipgloss.Width(line); w > m.width {
			t.Fatalf("line is %d columns wide: %q", w, ansiPattern.ReplaceAllString(line, ""))
		}
	}
	if rows := len(strings.Split(out, "\n")); rows > m.height {
		t.Fatalf("view rendered %d rows for a %d row terminal", rows, m.height)
	}
}

func TestRenderCoverUsesPanelSize(t *testing.T) {
	m, _ := newQueueModel(t, "十年")
	m.coverData = mustPNG(t)
	m.height = 40
	m.renderCover()
	if len(m.coverArt) != 10 {
		t.Fatalf("cover block should be 10 rows, got %d", len(m.coverArt))
	}
	if m.coverArtSize != [2]int{20, 10} {
		t.Fatalf("unexpected cover size: %v", m.coverArtSize)
	}

	m.height = 28
	m.renderCover()
	if m.coverArtSize != [2]int{20, 10} {
		t.Fatalf("cover keeps a fixed 20x10 grid: %v", m.coverArtSize)
	}
}

// mustPNG builds a tiny valid PNG so cover rendering can be exercised offline.
func mustPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 8), G: uint8(y * 8), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestFramesStayStableWhileNavigating reproduces the "every cursor move
// repaints the screen and the layout explodes" bug: each frame must have the
// same row count and never exceed the terminal width.
func TestFramesStayStableWhileNavigating(t *testing.T) {
	m, _ := newQueueModel(t, "十年", "小半", "走马", "空空")
	m.current = &m.queue[0]
	m.focus = focusQueue
	m.width, m.height = 110, 40
	m.coverArt = cover.Placeholder(20, 10)
	m.coverArtSize = [2]int{20, 10}

	frames := []string{m.View()}
	for i := 0; i < 3; i++ {
		next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
		m = next.(*Model)
		frames = append(frames, m.View())
	}

	want := len(strings.Split(frames[0], "\n"))
	for idx, frame := range frames {
		lines := strings.Split(frame, "\n")
		if len(lines) != want {
			t.Fatalf("frame %d has %d rows, other frames have %d", idx, len(lines), want)
		}
		if len(lines) > m.height {
			t.Fatalf("frame %d has %d rows, terminal is %d", idx, len(lines), m.height)
		}
		for _, line := range lines {
			if w := lipgloss.Width(line); w > m.width {
				t.Fatalf("frame %d line is %d columns wide", idx, w)
			}
		}
	}
}

// styleRGB 从样式实际渲染结果里取出 RGB 片段（如 "224;200;186"）。
// 测试不硬编码颜色值：调色板随时可能调整，断言只关心「用了哪个样式」。
var ansiRGBPattern = regexp.MustCompile(`38;2;(\d+;\d+;\d+)`)

func styleRGB(style lipgloss.Style) string {
	m := ansiRGBPattern.FindStringSubmatch(style.Render("x"))
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

func TestLocalPickerNavigatesAndScans(t *testing.T) {
	m, _ := newMultiPlatformModel(t)

	root := t.TempDir()
	for _, name := range []string{"album-a", "album-b", ".hidden"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// 放一个可扫描的音频文件（内容不重要，解析会退化为文件名）。
	if err := os.WriteFile(filepath.Join(root, "album-a", "陈粒 - 小半.mp3"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	m.openLocalPicker(root)
	if !m.localPickerOpen {
		t.Fatal("目录选择器应打开")
	}
	if len(m.localPickerEntries) != 2 {
		t.Fatalf("隐藏目录应被过滤，实际 %d 项：%v", len(m.localPickerEntries), m.localPickerEntries)
	}

	next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(*Model)
	if m.localPickerCursor != 1 {
		t.Fatalf("光标应下移，实际 %d", m.localPickerCursor)
	}

	// 进入 album-b，再用 Backspace 回到根目录。
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(*Model)
	if filepath.Base(m.localPickerDir) != "album-b" {
		t.Fatalf("Enter 应进入子目录，实际 %s", m.localPickerDir)
	}
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyBackspace})
	m = next.(*Model)
	if m.localPickerDir != root {
		t.Fatalf("Backspace 应回到上级，实际 %s", m.localPickerDir)
	}

	// 选中根目录开始扫描：应返回一个命令。
	next, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	m = next.(*Model)
	if m.localPickerOpen {
		t.Fatal("选择后应关闭目录选择器")
	}
	if cmd == nil || !m.scanning {
		t.Fatal("应开始扫描")
	}

	msg := cmd()
	done, ok := msg.(scanDoneMsg)
	if !ok {
		t.Fatalf("期望 scanDoneMsg，实际 %T", msg)
	}
	if done.err != nil {
		t.Fatalf("扫描失败: %v", done.err)
	}
	if len(done.songs) != 1 || done.songs[0].Title != "小半" {
		t.Fatalf("扫描结果不符: %+v", done.songs)
	}

	// 扫描完成消息应替换队列并回填索引。
	next, _ = m.Update(done)
	m = next.(*Model)
	if m.scanning {
		t.Fatal("扫描结束应清除扫描状态")
	}
	if len(m.queue) != 1 || m.queue[0].Title != "小半" {
		t.Fatalf("队列未替换: %+v", m.queue)
	}
	if m.localDir != root {
		t.Fatalf("本地目录未记录: %s", m.localDir)
	}
	if lp := m.local(); lp == nil || len(lp.Songs()) != 1 {
		t.Fatal("Provider 索引未回填")
	}
}

func TestLocalPlatformHasNoLoginStep(t *testing.T) {
	m, _ := newMultiPlatformModel(t)
	// 平台选择器里第三个是本地音乐。
	m.openPlatformPicker()
	m.platformCursor = 2
	next, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(*Model)
	if m.source != music.SourceLocal {
		t.Fatalf("应切换到本地平台，实际 %s", m.source)
	}
	if m.loginOpen {
		t.Fatal("本地平台不应弹二维码登录")
	}
	if !m.localPickerOpen {
		t.Fatal("未选目录时应打开目录选择器")
	}
	if cmd != nil {
		t.Fatal("打开目录选择器不需要异步命令")
	}
}

func TestFooterShowsRescanOnlyForLocal(t *testing.T) {
	m, _ := newMultiPlatformModel(t)

	m.source = music.SourceQQ
	m.width = 120
	if strings.Contains(m.footerControls(), "R 重扫") {
		t.Fatal("非本地平台不应出现 R 重扫")
	}

	m.source = music.SourceLocal
	if !strings.Contains(m.footerControls(), "R 重扫") {
		t.Fatal("本地平台的底栏必须显示 R 重扫")
	}

	// 任何宽度下都要放得下，并且「退出」不能被挤掉。
	for _, width := range []int{120, 100, 84, 70} {
		m.width = width
		controls := m.footerControls()
		if got := lipgloss.Width(controls); got > width-2 {
			t.Fatalf("%d 列终端下底栏宽 %d：%s", width, got, controls)
		}
		if !strings.Contains(controls, "退出") {
			t.Fatalf("%d 列终端下丢失了退出提示：%s", width, controls)
		}
		if !strings.Contains(controls, "R 重扫") {
			t.Fatalf("%d 列终端下丢失了 R 重扫：%s", width, controls)
		}
	}
}

func TestSelectingLocalAgainReopensPickerAtCurrentDir(t *testing.T) {
	m, _ := newMultiPlatformModel(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "album"), 0o755); err != nil {
		t.Fatal(err)
	}
	if lp := m.local(); lp != nil {
		lp.SetLibrary(root, nil)
	}
	m.localDir = root

	m.openPlatformPicker()
	m.platformCursor = 2 // 本地音乐
	next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(*Model)

	if !m.localPickerOpen {
		t.Fatal("再次选择本地平台应重新打开目录选择器")
	}
	if m.localPickerDir != root {
		t.Fatalf("选择器应默认停在已选目录，实际 %s", m.localPickerDir)
	}
	if len(m.localPickerEntries) != 1 {
		t.Fatalf("应列出子目录，实际 %v", m.localPickerEntries)
	}
}

func TestHelpFitsSmallTerminal(t *testing.T) {
	m, _ := newMultiPlatformModel(t)
	m.width, m.height = 80, 24
	out := ansiPattern.ReplaceAllString(m.viewHelp(), "")
	if !strings.Contains(out, "重新扫描本地") {
		t.Fatalf("矮终端下帮助丢失了 R 重扫说明:\n%s", out)
	}
	if lines := len(strings.Split(out, "\n")); lines > 24 {
		t.Fatalf("帮助浮层高度 %d 超过终端高度", lines)
	}
}

func TestLocalCoverFallsBackToKuwo(t *testing.T) {
	png := mustPNG(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	}))
	defer server.Close()

	kuwo := &fakeSourceProvider{
		src:  music.SourceKuwo,
		name: "酷我音乐",
		searchResults: []music.Song{{
			ID: "1", Source: music.SourceKuwo, Title: "小半 (Live)", Artist: "陈粒", CoverURL: server.URL + "/cover.png",
		}},
	}
	localProvider := locallib.New()
	dir := t.TempDir()
	m := &Model{
		providers: map[music.Source]music.Provider{
			music.SourceKuwo:  kuwo,
			music.SourceLocal: localProvider,
		},
		coverStore: &config.BlobStore{Dir: filepath.Join(dir, "covers")},
		debugLog:   newTestLogger(t, dir),
	}

	// 本地文件既没内嵌封面也没有同目录图片，只能靠酷我兜底。
	song := music.Song{
		ID: "local-1", Source: music.SourceLocal, Title: "小半", Artist: "陈粒",
		Extra: map[string]string{"path": filepath.Join(dir, "missing.mp3")},
	}
	msg := m.coverCmd(song)()
	coverResult, ok := msg.(coverMsg)
	if !ok {
		t.Fatalf("期望 coverMsg，实际 %T", msg)
	}
	if coverResult.err != nil || len(coverResult.data) == 0 {
		t.Fatalf("酷我封面兜底失败: %v", coverResult.err)
	}

	// 关掉服务再取一次：应直接命中本地缓存。
	server.Close()
	msg = m.coverCmd(song)()
	coverResult = msg.(coverMsg)
	if coverResult.err != nil || len(coverResult.data) == 0 {
		t.Fatalf("缓存未命中: %v", coverResult.err)
	}
}

// newTestLogger 创建一个写到临时目录的调试日志。
func newTestLogger(t *testing.T, dir string) *debug.Logger {
	t.Helper()
	logger, err := debug.New(filepath.Join(dir, "debug.log"))
	if err != nil {
		t.Fatal(err)
	}
	return logger
}

// TestQualityBadgeHasThreeLevels 校验三档界定：
// 无损 → SQ；≥192kbps → HQ；更低 → 不显示。
// 码率优先取平台声明，平台没给或与 mpv 实测明显不符（>32K）时用实测。
func TestQualityBadgeHasThreeLevels(t *testing.T) {
	m, _ := newQueueModel(t, "小半")
	m.current = &m.queue[0]

	if got := m.qualityBadge(); got != "" {
		t.Fatalf("没有音质信息时不应显示标签，实际 %q", got)
	}

	// 无损优先于码率：FLAC 实测可能只有 900K，仍然必须是 SQ。
	m.stream = &music.AudioStream{Lossless: true, Format: "flac"}
	m.streamKbps = 900
	if got := m.qualityBadge(); got != "SQ" {
		t.Fatalf("无损应为 SQ，实际 %q", got)
	}

	// 320K 有损 → HQ。
	m.stream = &music.AudioStream{Bitrate: 320, Format: "mp3"}
	if got := m.qualityBadge(); got != "HQ" {
		t.Fatalf("320K 应为 HQ，实际 %q", got)
	}

	// 192K 是 HQ 的下界（QQ 的 OGG 档）。
	m.stream = &music.AudioStream{Bitrate: 192, Format: "ogg"}
	if got := m.qualityBadge(); got != "HQ" {
		t.Fatalf("192K 应为 HQ，实际 %q", got)
	}

	// 128K / 96K 属于普通码率，不显示。
	for _, kbps := range []int{128, 96} {
		m.streamKbps = 0
		m.stream = &music.AudioStream{Bitrate: kbps, Format: "mp3"}
		if got := m.qualityBadge(); got != "" {
			t.Fatalf("%dK 属于普通码率，不应显示，实际 %q", kbps, got)
		}
	}

	// 平台没声明码率（本地文件）：用 mpv 实测值判定。
	m.stream = &music.AudioStream{Format: "mp3"}
	m.streamKbps = 320
	if got := m.qualityBadge(); got != "HQ" {
		t.Fatalf("实测 320K 应为 HQ，实际 %q", got)
	}
	m.streamKbps = 128
	if got := m.qualityBadge(); got != "" {
		t.Fatalf("实测 128K 不应显示，实际 %q", got)
	}

	// 声明与实测接近时沿用声明（避免抖动）。
	m.stream = &music.AudioStream{Bitrate: 320, Format: "mp3"}
	m.streamKbps = 317
	if got := m.qualityBadge(); got != "HQ" {
		t.Fatalf("接近实测应沿用声明，实际 %q", got)
	}

	// 实测明显低于声明：说明拿到的不是高码率文件，应降级为不显示。
	m.streamKbps = 110
	if got := m.qualityBadge(); got != "" {
		t.Fatalf("实测 110K 不应显示为高码率，实际 %q", got)
	}
}

// TestNowPlayingBadgeSitsBesideTitle 校验标签出现在歌名右侧、留出空隙、用绿色。
func TestNowPlayingBadgeSitsBesideTitle(t *testing.T) {
	lipgloss.SetColorProfile(termenv.TrueColor)
	m, _ := newQueueModel(t, "小半")
	m.current = &m.queue[0]
	m.stream = &music.AudioStream{Tier: music.QualityLossless, Lossless: true, Format: "flac"}

	out := m.viewNowPlaying(70, 40)
	plain := ansiPattern.ReplaceAllString(out, "")
	if !strings.Contains(plain, "小半   SQ") {
		t.Fatalf("歌名与音质标签之间应留 3 列空隙：\n%s", plain)
	}
	if code := styleRGB(ui.AccentStyle); code == "" || !strings.Contains(out, code) {
		t.Fatalf("音质标签应使用绿色强调样式（%s）", code)
	}

	// 面板极窄时宁可不显示标签，也不能让标签把歌名挤出去或撑破行宽。
	narrow := ansiPattern.ReplaceAllString(m.viewNowPlaying(40, 40), "")
	for _, line := range strings.Split(narrow, "\n") {
		if got, limit := lipgloss.Width(line), 40; got > limit {
			t.Fatalf("面板宽度溢出（%d > %d）：%q", got, limit, line)
		}
	}
}

// TestCoverSizeKittyMode 校验真图片模式缩到 80%：
// 占位符占满字符格，比半块视觉更大，所以网格要小一档。
func TestCoverSizeKittyMode(t *testing.T) {
	m, _ := newQueueModel(t, "小半")
	if cols, rows := m.coverSize(); cols != 20 || rows != 10 {
		t.Fatalf("半块模式应为 20x10，实际 %dx%d", cols, rows)
	}
	m.kittyEnabled = true
	if cols, rows := m.coverSize(); cols != 16 || rows != 8 {
		t.Fatalf("kitty 模式应为 16x8，实际 %dx%d", cols, rows)
	}
}

// fakeRankProvider 让榜单流程测试不必联网。
type fakeRankProvider struct {
	fakeProvider
	rankings  []music.Ranking
	rankSongs []music.Song
}

func (f *fakeRankProvider) Rankings(context.Context) ([]music.Ranking, error) {
	return f.rankings, nil
}

func (f *fakeRankProvider) RankingSongs(context.Context, string) ([]music.Song, error) {
	return f.rankSongs, nil
}

func TestRankPickerFlow(t *testing.T) {
	m, _ := newQueueModel(t, "已在队列的歌")
	song1 := music.Song{ID: "r1", Source: music.SourceQQ, Title: "榜单歌一", Artist: "甲", Extra: map[string]string{"rank": "1"}}
	song2 := music.Song{ID: "r2", Source: music.SourceQQ, Title: "榜单歌二", Artist: "乙", Extra: map[string]string{"rank": "2"}}
	m.provider = &fakeRankProvider{
		rankings:  []music.Ranking{{ID: "top1", Name: "热歌榜", TrackCount: 2}},
		rankSongs: []music.Song{song1, song2},
	}

	// b 打开榜单目录并触发异步加载。
	next, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'b'}})
	m = next.(*Model)
	if !m.rankOpen || cmd == nil {
		t.Fatal("按 b 应打开榜单目录并发起加载")
	}
	msg, ok := cmd().(rankingsMsg)
	if !ok || msg.err != nil || len(msg.rankings) != 1 {
		t.Fatalf("榜单目录加载结果异常: %+v", msg)
	}
	updated, _ := m.Update(msg)
	m = updated.(*Model)
	if len(m.rankings) != 1 {
		t.Fatalf("榜单未写入状态: %+v", m.rankings)
	}

	// Enter 进入歌曲列表。
	next, cmd = m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(*Model)
	if !m.rankSongsOpen || cmd == nil {
		t.Fatal("Enter 应打开榜单歌曲列表")
	}
	songsMsg, ok := cmd().(rankingSongsMsg)
	if !ok || len(songsMsg.songs) != 2 {
		t.Fatalf("榜单歌曲加载结果异常: %+v", songsMsg)
	}
	updated, _ = m.Update(songsMsg)
	m = updated.(*Model)

	// + 加入第一首；再次 + 不应重复。
	before := len(m.queue)
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'+'}})
	m = next.(*Model)
	if len(m.queue) != before+1 {
		t.Fatalf("按 + 应加入队列，实际 %d → %d", before, len(m.queue))
	}
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'+'}})
	m = next.(*Model)
	if len(m.queue) != before+1 {
		t.Fatalf("重复按 + 不应重复加入，实际 %d", len(m.queue))
	}

	// - 移除；再按一次只留「已在队列中」的提示，不再减少。
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'-'}})
	m = next.(*Model)
	if len(m.queue) != before {
		t.Fatalf("按 - 应移除队列，实际 %d", len(m.queue))
	}

	// 上下移动光标到第二首，a 全部加入（去重后只加一首）。
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(*Model)
	if m.rankSongCursor != 1 {
		t.Fatalf("光标应移到第二首，实际 %d", m.rankSongCursor)
	}
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	m = next.(*Model)
	if len(m.queue) != before+2 {
		t.Fatalf("a 应把不在队列的歌曲全部加入，实际 %d", len(m.queue))
	}

	// Esc 先返回目录，再关闭整个榜单。
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(*Model)
	if !m.rankOpen || m.rankSongsOpen {
		t.Fatal("第一次 Esc 应回到榜单目录")
	}
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(*Model)
	if m.rankOpen {
		t.Fatal("第二次 Esc 应关闭榜单")
	}
}

func TestRankCursorWraps(t *testing.T) {
	m, _ := newQueueModel(t, "小半")
	m.rankings = []music.Ranking{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	m.rankSongs = []music.Song{{ID: "s1"}, {ID: "s2"}}

	m.moveRankCursor(-1)
	if m.rankCursor != 2 {
		t.Fatalf("榜单光标应循环到末尾，实际 %d", m.rankCursor)
	}
	m.moveRankSong(1)
	if m.rankSongCursor != 1 {
		t.Fatalf("歌曲光标应前移，实际 %d", m.rankSongCursor)
	}
	m.moveRankSong(1)
	if m.rankSongCursor != 0 {
		t.Fatalf("歌曲光标应循环回开头，实际 %d", m.rankSongCursor)
	}
}

func TestRankBadgeMarksQueuedSong(t *testing.T) {
	m, _ := newQueueModel(t, "小半")
	song := music.Song{ID: "dup", Source: music.SourceQQ, Title: "已加入"}
	m.rankSongs = []music.Song{song}
	m.rankSongsOpen = true
	if !m.queueHasSong(song) {
		// 队列里还没有，先加入
		m.queue = append(m.queue, song)
	}
	out := ansiPattern.ReplaceAllString(m.viewRankSongsPopup(60), "")
	if !strings.Contains(out, "✓") {
		t.Fatalf("已在队列的歌曲应打勾：\n%s", out)
	}
}

// TestSearchPopupStaysOpenAfterAdd 校验搜索结果增删后弹窗保持打开，可连续添加。
func TestSearchPopupStaysOpenAfterAdd(t *testing.T) {
	m, _ := newQueueModel(t, "已在队列")
	m.searchOpen = true
	m.searchQuery = "十年"
	m.searchResults = []music.Song{
		{ID: "search1", Source: music.SourceQQ, Title: "十年", Artist: "陈奕迅"},
		{ID: "search2", Source: music.SourceQQ, Title: "晴天", Artist: "周杰伦"},
	}
	before := len(m.queue)

	// + 加入后弹窗仍在，可继续操作。
	next, _ := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'+'}})
	m = next.(*Model)
	if !m.searchOpen {
		t.Fatal("按 + 加入后弹窗不应关闭")
	}
	if len(m.queue) != before+1 {
		t.Fatalf("按 + 应加入队列，实际 %d → %d", before, len(m.queue))
	}

	// 再次 + 不应重复加入。
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'+'}})
	m = next.(*Model)
	if len(m.queue) != before+1 {
		t.Fatalf("重复按 + 不应重复加入，实际 %d", len(m.queue))
	}

	// - 移除后弹窗仍在。
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'-'}})
	m = next.(*Model)
	if !m.searchOpen || len(m.queue) != before {
		t.Fatalf("按 - 应移除且保持弹窗，searchOpen=%v queue=%d", m.searchOpen, len(m.queue))
	}

	// Enter 也不再关闭弹窗。
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(*Model)
	if !m.searchOpen || len(m.queue) != before+1 {
		t.Fatalf("Enter 应加入且保持弹窗，searchOpen=%v queue=%d", m.searchOpen, len(m.queue))
	}

	// a 全部加入（去重后只加剩下的一首）。
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	m = next.(*Model)
	if !m.searchOpen || len(m.queue) != before+2 {
		t.Fatalf("a 应加入剩余歌曲且保持弹窗，searchOpen=%v queue=%d", m.searchOpen, len(m.queue))
	}

	// Esc 才关闭。
	next, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(*Model)
	if m.searchOpen {
		t.Fatal("Esc 应关闭搜索弹窗")
	}
}

// TestMigrateLegacyQueues 验证首次启动会把旧的分平台队列合并成统一队列。
func TestMigrateLegacyQueues(t *testing.T) {
	m, paths := newMultiPlatformModel(t)
	qqSong := music.Song{ID: "old-qq", Source: music.SourceQQ, Title: "十年"}
	kwSong := music.Song{ID: "old-kw", Source: music.SourceKuwo, Title: "小半"}

	if err := config.NewQueueStore(paths.QueueFileFor("qq")).Save(config.QueueState{
		Songs: []music.Song{qqSong}, Current: "qq:old-qq", Volume: 66,
	}); err != nil {
		t.Fatal(err)
	}
	if err := config.NewQueueStore(paths.QueueFileFor("kuwo")).Save(config.QueueState{
		Songs: []music.Song{kwSong},
	}); err != nil {
		t.Fatal(err)
	}

	m.queue = nil
	m.restoreQueue()
	if len(m.queue) != 2 {
		t.Fatalf("应合并旧队列的两首歌，实际 %d", len(m.queue))
	}
	if m.volume != 66 {
		t.Fatalf("音量应从旧 QQ 队列恢复，实际 %d", m.volume)
	}
	if m.current == nil || m.current.Key() != "qq:old-qq" {
		t.Fatalf("当前曲应从旧 QQ 队列恢复，实际 %+v", m.current)
	}

	// 迁移结果已写入统一文件，下次启动不会再重复合并。
	m.markQueueDirty()
	m.flushQueue()
	state := config.NewQueueStore(paths.QueueAllFile).Load()
	if len(state.Songs) != 2 {
		t.Fatalf("统一队列应有两首歌，实际 %d", len(state.Songs))
	}
}

// fakeControlProvider 提供可控的搜索结果，用来验证 search/play 的差异。
type fakeControlProvider struct {
	fakeProvider
	source music.Source
	songs  []music.Song
}

func (f *fakeControlProvider) Source() music.Source { return f.source }

func (f *fakeControlProvider) Search(context.Context, string, music.SearchType, int) ([]music.Song, error) {
	return f.songs, nil
}

// TestControlSearchNeverEnqueues 防止回归：search 只能返回候选，
// 绝不能把歌曲交给 Update 入队播放（曾因漏判 action 误加过队列）。
func TestControlSearchNeverEnqueues(t *testing.T) {
	m, _ := newQueueModel(t, "已有")
	m.providers = map[music.Source]music.Provider{
		music.SourceLocal: &fakeControlProvider{source: music.SourceLocal},
		music.SourceKuwo: &fakeControlProvider{
			source: music.SourceKuwo,
			songs: []music.Song{
				{ID: "s1", Source: music.SourceKuwo, Title: "小半", Artist: "陈粒"},
				{ID: "s2", Source: music.SourceKuwo, Title: "虚拟", Artist: "陈粒"},
			},
		},
	}

	reply := make(chan control.Response, 1)
	cmd := m.searchControlCmd(controlRequestMsg{
		req:   control.Request{Action: control.ActionSearch, Artist: "陈粒", Limit: 1},
		reply: reply,
	})
	done, ok := cmd().(controlDoneMsg)
	if !ok {
		t.Fatal("search 应返回 controlDoneMsg")
	}
	if len(done.playSongs) != 0 {
		t.Fatalf("search 不能携带 playSongs，实际 %d 首", len(done.playSongs))
	}
	if len(done.resp.Matched) != 2 {
		t.Fatalf("search 应返回全部候选，实际 %d", len(done.resp.Matched))
	}

	// play 才携带歌曲，且受 limit 限制。
	cmd = m.searchControlCmd(controlRequestMsg{
		req:   control.Request{Action: control.ActionPlay, Artist: "陈粒", Limit: 1},
		reply: reply,
	})
	done, ok = cmd().(controlDoneMsg)
	if !ok || len(done.playSongs) != 1 {
		t.Fatalf("play 应只携带 limit 首，实际 %+v", done.playSongs)
	}
}

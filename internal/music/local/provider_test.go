package local

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	liblyric "music-tui/internal/lyric"
	"music-tui/internal/music"
)

func TestParseFileName(t *testing.T) {
	cases := []struct {
		path   string
		title  string
		artist string
	}{
		{"/music/陈粒 - 小半.mp3", "小半", "陈粒"},
		{"/music/01. 陈奕迅 - 十年.flac", "十年", "陈奕迅"},
		{"/music/01 - 周杰伦 - 晴天.m4a", "晴天", "周杰伦"},
		{"/music/只有歌名.mp3", "只有歌名", ""},
		{"/music/07. 无歌手.ogg", "无歌手", ""},
	}
	for _, c := range cases {
		title, artist := parseFileName(c.path)
		if title != c.title || artist != c.artist {
			t.Fatalf("%s: got (%q,%q), want (%q,%q)", c.path, title, artist, c.title, c.artist)
		}
	}
}

func TestPathIDIsStableAndUnique(t *testing.T) {
	a := pathID("album/song.mp3")
	if a != pathID("album/song.mp3") {
		t.Fatal("同一路径必须得到相同 ID")
	}
	if a == pathID("album/other.mp3") {
		t.Fatal("不同路径必须得到不同 ID")
	}
	if len(a) != 16 {
		t.Fatalf("ID 长度应为 16，实际 %d", len(a))
	}
}

// makeLibrary 造一个临时的「音乐库」：两个音频文件 + 一个隐藏目录 + 一个非音频文件。
func makeLibrary(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	mustWrite := func(rel string, data []byte) {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("陈粒 - 小半.mp3", []byte("not really audio"))
	mustWrite("专辑/陈奕迅 - 十年.flac", []byte("not really audio"))
	mustWrite(".hidden/secret.mp3", []byte("should be skipped"))
	mustWrite("readme.txt", []byte("not audio"))
	return root
}

func TestScanDirCollectsSupportedFiles(t *testing.T) {
	root := makeLibrary(t)
	var progress []ScanProgress
	songs, err := ScanDir(context.Background(), root, func(p ScanProgress) {
		progress = append(progress, p)
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(songs) != 2 {
		t.Fatalf("应扫描到 2 首，实际 %d：%+v", len(songs), songs)
	}
	// 结果按相对路径排序，保证队列稳定。
	if songs[0].Extra["rel"] > songs[1].Extra["rel"] {
		t.Fatalf("结果未排序: %v", []string{songs[0].Extra["rel"], songs[1].Extra["rel"]})
	}
	for _, song := range songs {
		if song.Source != music.SourceLocal {
			t.Fatalf("平台标识错误: %s", song.Source)
		}
		if song.Title == "" {
			t.Fatal("歌名不应为空")
		}
		if song.Extra["path"] == "" || song.Extra["rel"] == "" {
			t.Fatalf("缺少路径信息: %+v", song.Extra)
		}
		if song.Key() != "local:"+song.ID {
			t.Fatalf("键格式错误: %s", song.Key())
		}
	}
	if len(progress) == 0 || progress[len(progress)-1].Scanned != 2 {
		t.Fatalf("进度回调不完整: %+v", progress)
	}
}

func TestScanDirRejectsBadPath(t *testing.T) {
	if _, err := ScanDir(context.Background(), filepath.Join(t.TempDir(), "missing"), nil); err == nil {
		t.Fatal("不存在的目录应报错")
	}
}

func TestProviderSearchAndAudioURL(t *testing.T) {
	root := makeLibrary(t)
	songs, err := ScanDir(context.Background(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := New()
	p.SetLibrary(root, songs)

	// 歌手搜索应命中《小半》。
	hits, err := p.Search(context.Background(), "陈粒", music.SearchSongs, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Title != "小半" {
		t.Fatalf("搜索结果不符: %+v", hits)
	}

	// limit 生效。
	if hits, _ := p.Search(context.Background(), "陈", music.SearchSongs, 1); len(hits) != 1 {
		t.Fatalf("limit 未生效: %d", len(hits))
	}

	url, err := p.AudioURL(context.Background(), songs[0], music.QualityAuto)
	if err != nil {
		t.Fatal(err)
	}
	if url != songs[0].Extra["path"] {
		t.Fatalf("本地文件应直接返回路径，got %s", url)
	}

	if !mustLoggedIn(t, p) {
		t.Fatal("选择目录后 IsLoggedIn 应为 true")
	}
}

func mustLoggedIn(t *testing.T, p *Provider) bool {
	t.Helper()
	ok, err := p.IsLoggedIn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestLyricsReadsSidecarLRC(t *testing.T) {
	root := makeLibrary(t)
	songs, err := ScanDir(context.Background(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	var target music.Song
	for _, s := range songs {
		if s.Title == "小半" {
			target = s
		}
	}
	if target.ID == "" {
		t.Fatal("未找到目标曲目")
	}

	// 先确认三级来源都拿不到时会报错（测试里禁用在线兜底，避免联网）。
	p := New()
	p.online = func(context.Context, string, string) (*music.Lyrics, string, error) {
		return nil, "", errNoLyric
	}
	if _, err := p.Lyrics(context.Background(), target); err == nil {
		t.Fatal("没有 .lrc 时应返回错误")
	}

	// 写入同名 .lrc 后应能解析出带时间戳的歌词。
	lrcPath := filepath.Join(root, "陈粒 - 小半.lrc")
	if err := os.WriteFile(lrcPath, []byte("[00:01.00]第一句\n[00:05.00]第二句\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lyrics, err := p.Lyrics(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	if len(lyrics.Lines) != 2 {
		t.Fatalf("歌词行数不符: %d", len(lyrics.Lines))
	}
	if lyrics.Origin != "本地 LRC" {
		t.Fatalf("来源标注错误: %s", lyrics.Origin)
	}
}

func TestFindLocalCover(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.mp3")
	if err := os.WriteFile(audio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findLocalCover(audio); got != "" {
		t.Fatalf("没有封面文件时应返回空，got %s", got)
	}
	coverPath := filepath.Join(dir, "cover.jpg")
	if err := os.WriteFile(coverPath, []byte("img"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := findLocalCover(audio); got != "file://"+coverPath {
		t.Fatalf("封面路径错误: %s", got)
	}
}

// TestScanRealAudioCreatesDuration 用 ffmpeg 生成一段真实音频，
// 验证扫描能通过 ffprobe 拿到时长（没有 ffmpeg 时跳过）。
func TestScanRealAudioCreatesDuration(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	root := t.TempDir()
	track := filepath.Join(root, "陈粒 - 小半.wav")
	cmd := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-ac", "1", "-ar", "8000", track)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}

	songs, err := ScanDir(context.Background(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(songs) != 1 {
		t.Fatalf("应扫描到 1 首，实际 %d", len(songs))
	}
	song := songs[0]
	if song.Title != "小半" || song.Artist != "陈粒" {
		t.Fatalf("文件名解析错误: %q / %q", song.Title, song.Artist)
	}
	if song.Duration < 1500*time.Millisecond || song.Duration > 2500*time.Millisecond {
		t.Fatalf("时长解析异常: %v", song.Duration)
	}
}

// errNoLyric 用于测试里禁用在线歌词兜底。
var errNoLyric = errors.New("no online lyric")

func TestTitlesMatch(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"小半", "小半", true},
		{"小半 (Live)", "小半", true},
		{"【小半】", "小半", true},
		{"小半", "走马", false},
		{"", "小半", false},
	}
	for _, c := range cases {
		if got := TitlesMatch(c.a, c.b); got != c.want {
			t.Fatalf("TitlesMatch(%q,%q)=%v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestLyricsFallsBackToOnline(t *testing.T) {
	root := makeLibrary(t)
	songs, err := ScanDir(context.Background(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	var target music.Song
	for _, s := range songs {
		if s.Title == "小半" {
			target = s
		}
	}

	p := New()
	p.online = func(_ context.Context, title, artist string) (*music.Lyrics, string, error) {
		if title != "小半" || artist != "陈粒" {
			t.Fatalf("在线兜底收到的参数不对: %q %q", title, artist)
		}
		return liblyric.Build("[00:01.00]在线第一句", ""), "陈粒", nil
	}
	lyrics, err := p.Lyrics(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	if len(lyrics.Lines) != 1 || !strings.HasPrefix(lyrics.Origin, "酷我匹配") {
		t.Fatalf("在线兜底结果不符: %+v", lyrics)
	}
}

// TestLiveLocalLyricsFallback 验证本地无歌词时会去酷我匹配（需要联网）。
func TestLiveLocalLyricsFallback(t *testing.T) {
	if os.Getenv("MUSIC_TUI_LIVE") != "1" {
		t.Skip("set MUSIC_TUI_LIVE=1 to hit the Kuwo lyric endpoint")
	}
	root := t.TempDir()
	track := filepath.Join(root, "陈粒 - 小半.wav")
	cmd := exec.Command("ffmpeg", "-v", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1",
		"-ac", "1", "-ar", "8000", track)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	songs, err := ScanDir(context.Background(), root, nil)
	if err != nil || len(songs) == 0 {
		t.Fatalf("scan: %v", err)
	}
	lyrics, err := New().Lyrics(context.Background(), songs[0])
	if err != nil {
		t.Fatalf("在线匹配失败: %v", err)
	}
	if len(lyrics.Lines) == 0 || !strings.HasPrefix(lyrics.Origin, "酷我匹配") {
		t.Fatalf("兜底结果不符: origin=%s lines=%d", lyrics.Origin, len(lyrics.Lines))
	}
	t.Logf("origin=%s lines=%d first=%q", lyrics.Origin, len(lyrics.Lines), lyrics.Lines[0].Text)
}

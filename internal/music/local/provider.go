// Package local 实现本地音乐库平台：扫描目录、读取标签、按需提供播放地址。
//
// 本地曲目没有远端 ID，因此用「相对路径的 sha1」作为稳定主键，
// 这样队列、歌词缓存、封面缓存都无需为本地文件另做一套机制。
package local

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	liblyric "music-tui/internal/lyric"
	"music-tui/internal/music"

	"github.com/dhowden/tag"
	kwlib "github.com/guohuiyuan/music-lib/kuwo"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// supportedExt 是扫描时认可的音频扩展名。mpv/ffmpeg 能解码的格式都在这里，
// ape/wma 的标签可能读不出来，但依然可以播放（退化为文件名解析）。
var supportedExt = map[string]bool{
	".mp3": true, ".flac": true, ".m4a": true, ".m4b": true,
	".aac": true, ".ogg": true, ".oga": true, ".opus": true,
	".wav": true, ".wma": true, ".ape": true, ".aiff": true, ".aif": true,
}

// localCoverNames 是同目录封面的候选文件名，命中第一个即可。
var localCoverNames = []string{"cover.jpg", "cover.jpeg", "cover.png", "folder.jpg", "folder.png", "front.jpg", "album.jpg"}

// ScanProgress 是一次扫描的进度快照，用于界面显示进度条/当前文件。
type ScanProgress struct {
	Scanned int    // 已处理文件数
	Total   int    // 待处理文件总数
	Current string // 当前正在解析的文件名
}

// lyricFetcher 定义在线歌词来源的签名，抽成字段便于测试替换。
type lyricFetcher func(ctx context.Context, title, artist string) (*music.Lyrics, string, error)

// Provider 是本地音乐库的 Provider 实现。
type Provider struct {
	mu     sync.RWMutex
	dir    string       // 音乐库根目录
	songs  []music.Song // 扫描得到的曲目索引
	online lyricFetcher // 在线歌词兜底，nil 时使用酷我
}

// New 创建一个空的本地 Provider，扫描完成后通过 SetLibrary 填充索引。
func New() *Provider { return &Provider{} }

// Source 返回平台标识 local。
func (p *Provider) Source() music.Source { return music.SourceLocal }

// Name 返回展示名「本地音乐」。
func (p *Provider) Name() string { return "本地音乐" }

// SetLibrary 替换当前音乐库（目录 + 曲目列表），由扫描完成后的回调调用。
func (p *Provider) SetLibrary(dir string, songs []music.Song) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dir = dir
	p.songs = songs
}

// Dir 返回当前音乐库根目录，未选择目录时为空串。
func (p *Provider) Dir() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.dir
}

// Songs 返回一份曲目索引的副本，供界面或搜索使用。
func (p *Provider) Songs() []music.Song {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]music.Song, len(p.songs))
	copy(out, p.songs)
	return out
}

// Search 在本地索引里做不区分大小写的子串匹配，支持歌名/歌手/专辑。
// 本地库没有网络搜索，limit <= 0 时返回全部命中项。
func (p *Provider) Search(ctx context.Context, query string, typ music.SearchType, limit int) ([]music.Song, error) {
	if typ != music.SearchSongs {
		return nil, music.ErrUnsupported
	}
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil, fmt.Errorf("empty search keyword")
	}
	p.mu.RLock()
	defer p.mu.RUnlock()

	out := make([]music.Song, 0, 16)
	for _, song := range p.songs {
		if limit > 0 && len(out) >= limit {
			break
		}
		haystack := strings.ToLower(song.Title + " " + song.Artist + " " + song.Album)
		if strings.Contains(haystack, query) {
			out = append(out, song)
		}
	}
	return out, nil
}

// AudioURL 对本地文件直接返回绝对路径，mpv 可以直接播放。
func (p *Provider) AudioURL(ctx context.Context, song music.Song, quality music.Quality) (string, error) {
	stream, err := p.AudioStream(ctx, song, quality)
	if err != nil {
		return "", err
	}
	return stream.URL, nil
}

// AudioStream 返回本地文件路径，并按扩展名判断是否无损。
// 本地文件没有「平台声明码率」，码率由播放器解码时实测后补上。
func (p *Provider) AudioStream(ctx context.Context, song music.Song, quality music.Quality) (*music.AudioStream, error) {
	path := strings.TrimSpace(song.Extra["path"])
	if path == "" {
		return nil, fmt.Errorf("本地曲目缺少文件路径")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("文件不可读: %w", err)
	}
	format := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	stream := &music.AudioStream{URL: path, Tier: quality, Format: format}
	switch format {
	case "flac", "ape", "wav", "aiff", "aif", "alac", "wv":
		// 无损容器：格式本身已经说明问题，不必等播放器实测。
		stream.Tier = music.QualityLossless
		stream.Lossless = true
	}
	return stream, nil
}

// Lyrics 按优先级取歌词：
//  1. 音频同目录的同名 .lrc（本地库最常见、也最准确）；
//  2. 音频文件内嵌歌词（ID3 USLT / FLAC LYRICS），仅当含时间戳时可用；
//  3. 用「歌名 + 歌手」到酷我搜一份并沿用其时间轴。
//
// 结果由上层写入本地缓存，因此同一首歌只会走一次网络。
func (p *Provider) Lyrics(ctx context.Context, song music.Song) (*music.Lyrics, error) {
	path := strings.TrimSpace(song.Extra["path"])
	if path == "" {
		return nil, fmt.Errorf("本地曲目缺少文件路径")
	}

	if lyrics, ok := readSidecarLyrics(path); ok {
		return lyrics, nil
	}
	if lrc, ok := readEmbeddedLyrics(path); ok {
		lyrics := liblyric.Build(lrc, "")
		lyrics.Raw = lrc
		lyrics.Origin = "内嵌歌词"
		return lyrics, nil
	}
	online := p.online
	if online == nil {
		online = fetchOnlineLyric
	}
	if lyrics, origin, err := online(ctx, song.Title, song.Artist); err == nil {
		lyrics.Origin = "酷我匹配 · " + origin
		return lyrics, nil
	}
	return nil, fmt.Errorf("该歌曲没有找到歌词")
}

// CoverData 提取音频文件内嵌的封面图片（ID3 APIC / FLAC PICTURE）。
func (p *Provider) CoverData(song music.Song) ([]byte, error) {
	path := strings.TrimSpace(song.Extra["path"])
	if path == "" {
		return nil, fmt.Errorf("本地曲目缺少文件路径")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	meta, err := tag.ReadFrom(f)
	if err != nil {
		return nil, err
	}
	picture := meta.Picture()
	if picture == nil || len(picture.Data) == 0 {
		return nil, fmt.Errorf("该文件没有内嵌封面")
	}
	return picture.Data, nil
}

// readSidecarLyrics 读取与音频同名的 .lrc 文件。
func readSidecarLyrics(path string) (*music.Lyrics, bool) {
	base := strings.TrimSuffix(path, filepath.Ext(path))
	for _, candidate := range []string{base + ".lrc", base + ".LRC"} {
		data, err := os.ReadFile(candidate)
		if err != nil {
			continue
		}
		text := decodeText(data)
		if strings.TrimSpace(text) == "" {
			continue
		}
		lyrics := liblyric.Build(text, "")
		lyrics.Raw = text
		lyrics.Origin = "本地 LRC"
		return lyrics, true
	}
	return nil, false
}

// readEmbeddedLyrics 读取标签里的歌词；没有时间戳的纯文本无法滚动，直接放弃。
func readEmbeddedLyrics(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	meta, err := tag.ReadFrom(f)
	if err != nil {
		return "", false
	}
	text := strings.TrimSpace(meta.Lyrics())
	if text == "" || !strings.Contains(text, "[00:") {
		return "", false
	}
	return text, true
}

// fetchOnlineLyric 用「歌名 + 歌手」到酷我搜索，取前几条里标题对得上的结果。
// 匹配前会规范化标题，避免把同名翻唱的时间轴套到原唱上。
func fetchOnlineLyric(ctx context.Context, title, artist string) (*music.Lyrics, string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, "", fmt.Errorf("缺少歌名，无法匹配歌词")
	}
	query := strings.TrimSpace(title + " " + artist)
	client := kwlib.New("")
	candidates, err := client.Search(query)
	if err != nil {
		return nil, "", err
	}

	for i, candidate := range candidates {
		if i >= 3 {
			break
		}
		if !TitlesMatch(candidate.Name, title) {
			continue
		}
		lrc, err := client.GetLyrics(&candidate)
		if err != nil || !strings.Contains(lrc, "[00:") {
			continue
		}
		lyrics := liblyric.Build(lrc, "")
		lyrics.Raw = lrc
		return lyrics, strings.TrimSpace(candidate.Artist), nil
	}
	return nil, "", fmt.Errorf("酷我没有匹配到歌词")
}

// TitlesMatch 判断两个歌名是否指向同一首（忽略大小写、空格与常见标点）。
// 供其它包做跨平台匹配时复用（例如本地曲目到酷我找封面）。
func TitlesMatch(a, b string) bool {
	na, nb := normalizeTitle(a), normalizeTitle(b)
	if na == "" || nb == "" {
		return false
	}
	return strings.Contains(na, nb) || strings.Contains(nb, na)
}

// normalizeTitle 去掉空格与常见标点，便于做包含判断。
func normalizeTitle(s string) string {
	s = strings.ToLower(s)
	replacer := strings.NewReplacer(
		" ", "", "\t", "", "(", "", ")", "", "[", "", "]", "",
		"（", "", "）", "", "【", "", "】", "", "-", "", "_", "", ".", "", "·", "",
	)
	return replacer.Replace(s)
}

// SearchLyrics 本地库暂不支持歌词搜索，返回不支持让 UI 降级。
func (p *Provider) SearchLyrics(ctx context.Context, keyword string) ([]music.LyricCandidate, error) {
	return nil, music.ErrUnsupported
}

// LyricsFor 本地库暂不支持按候选加载歌词。
func (p *Provider) LyricsFor(ctx context.Context, cand music.LyricCandidate) (*music.Lyrics, error) {
	return nil, music.ErrUnsupported
}

// PlaylistSongs 本地库没有歌单概念。
func (p *Provider) PlaylistSongs(ctx context.Context, id string) ([]music.Song, error) {
	return nil, music.ErrUnsupported
}

// UserPlaylists 本地库没有个人歌单。
func (p *Provider) UserPlaylists(ctx context.Context) ([]music.Playlist, error) {
	return nil, music.ErrUnsupported
}

// IsLoggedIn 用「是否已选择音乐目录」代替登录状态。
func (p *Provider) IsLoggedIn(ctx context.Context) (bool, error) {
	return p.Dir() != "", nil
}

// CreateLogin 本地平台不需要登录，UI 会用目录选择器代替。
func (p *Provider) CreateLogin(ctx context.Context) (*music.LoginSession, error) {
	return nil, music.ErrUnsupported
}

// CheckLogin 本地平台没有扫码流程。
func (p *Provider) CheckLogin(ctx context.Context, session *music.LoginSession) (*music.LoginResult, error) {
	return nil, music.ErrUnsupported
}

// Logout 清空当前音乐库。
func (p *Provider) Logout(ctx context.Context) error {
	p.SetLibrary("", nil)
	return nil
}

// ScanDir 递归扫描目录，返回解析好的曲目列表。
// onProgress 会在处理每个文件前后被调用，可以为 nil（例如测试里）。
func ScanDir(ctx context.Context, root string, onProgress func(ScanProgress)) ([]music.Song, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil, fmt.Errorf("未指定音乐目录")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("目录不可用: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s 不是目录", abs)
	}

	// 第一步：收集所有候选文件。目录遍历很快，进度以文件解析为准。
	files := make([]string, 0, 256)
	err = filepath.WalkDir(abs, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			// 单个目录读不了就跳过，不影响整库扫描。
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			// 跳过隐藏目录与常见的系统目录，避免扫到 .git / node_modules 里。
			// 隐藏判断按平台区分：Unix 看前导点，Windows 还要看文件属性。
			if path != abs && (isHiddenEntry(name, d) || name == "node_modules" || name == "@eaDir") {
				return filepath.SkipDir
			}
			return nil
		}
		if isHiddenEntry(name, d) {
			return nil
		}
		if supportedExt[strings.ToLower(filepath.Ext(name))] {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)

	// 第二步：并发解析标签与时长。worker 数量固定，避免大量小文件打满 CPU/IO。
	total := len(files)
	if onProgress != nil {
		onProgress(ScanProgress{Scanned: 0, Total: total})
	}

	const workers = 8
	var (
		mu      sync.Mutex
		results = make([]music.Song, 0, total)
		scanned int
		wg      sync.WaitGroup
	)
	index := make(chan int)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range index {
				if ctx.Err() != nil {
					return
				}
				path := files[i]
				song := parseFile(ctx, abs, path)
				mu.Lock()
				results = append(results, song)
				scanned++
				progress := ScanProgress{Scanned: scanned, Total: total, Current: filepath.Base(path)}
				mu.Unlock()
				if onProgress != nil {
					onProgress(progress)
				}
			}
		}()
	}
	for i := range files {
		select {
		case <-ctx.Done():
		case index <- i:
		}
	}
	close(index)
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// 并发返回的顺序是乱的，按相对路径重新排序，保证队列稳定。
	sort.Slice(results, func(i, j int) bool {
		return results[i].Extra["rel"] < results[j].Extra["rel"]
	})
	return results, nil
}

// parseFile 解析单个音频文件：标签 → 文件名兜底，再补时长与封面路径。
func parseFile(ctx context.Context, root, path string) music.Song {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		rel = filepath.Base(path)
	}

	song := music.Song{
		ID:       pathID(rel),
		Source:   music.SourceLocal,
		CoverURL: findLocalCover(path),
		Extra: map[string]string{
			"path":   path,
			"rel":    rel,
			"format": strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), "."),
		},
	}

	// 标签优先；读不出来就走文件名解析。
	title, artist, album := "", "", ""
	if meta, err := readTags(path); err == nil {
		title, artist, album = meta.title, meta.artist, meta.album
	}
	if title == "" && artist == "" {
		title, artist = parseFileName(path)
	}
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}

	song.Title = title
	song.Artist = artist
	song.Album = album
	song.Duration = probeDuration(ctx, path)
	return song
}

type tagMeta struct{ title, artist, album string }

// readTags 读取内嵌标签。dhowden/tag 支持 mp3(id3v1/v2)、flac、m4a、ogg，
// 其他格式返回错误，由调用方回退到文件名解析。
func readTags(path string) (tagMeta, error) {
	f, err := os.Open(path)
	if err != nil {
		return tagMeta{}, err
	}
	defer f.Close()
	raw, err := tag.ReadFrom(f)
	if err != nil {
		return tagMeta{}, err
	}
	return tagMeta{
		title:  strings.TrimSpace(raw.Title()),
		artist: strings.TrimSpace(raw.Artist()),
		album:  strings.TrimSpace(raw.Album()),
	}, nil
}

// parseFileName 从文件名推断歌名与歌手，支持：
//   - "歌手 - 歌名"
//   - "01. 歌手 - 歌名"
//   - "01 - 歌手 - 歌名"
func parseFileName(path string) (title, artist string) {
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	name = strings.TrimSpace(name)

	// 去掉开头的音轨号，如 "01." / "01 -" / "01_"
	if idx := strings.IndexAny(name, ".-_ "); idx > 0 {
		prefix := name[:idx]
		if _, err := strconv.Atoi(prefix); err == nil {
			rest := strings.TrimLeft(name[idx:], ".-_ ")
			if rest != "" {
				name = rest
			}
		}
	}

	parts := strings.SplitN(name, " - ", 2)
	if len(parts) == 2 {
		artist = strings.TrimSpace(parts[0])
		title = strings.TrimSpace(parts[1])
		if artist != "" && title != "" {
			return title, artist
		}
	}
	return name, ""
}

// findLocalCover 在音频同目录里找常见封面文件，命中则返回 file:// 地址。
func findLocalCover(path string) string {
	dir := filepath.Dir(path)
	for _, name := range localCoverNames {
		candidate := filepath.Join(dir, name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return "file://" + candidate
		}
	}
	return ""
}

// probeDuration 用 ffprobe 读取时长；没装 ffprobe 或解析失败时返回 0，
// 界面会显示 --:--，播放后由 mpv 补上真实时长。
func probeDuration(ctx context.Context, path string) time.Duration {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return 0
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(probeCtx, "ffprobe", "-v", "error",
		"-show_entries", "format=duration", "-of", "default=nw=1:nk=1", path).Output()
	if err != nil {
		return 0
	}
	seconds, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || seconds <= 0 {
		return 0
	}
	return time.Duration(seconds * float64(time.Second))
}

// pathID 用相对路径的 sha1 生成稳定 ID：文件改名或移动会被视为新曲目。
func pathID(rel string) string {
	sum := sha1.Sum([]byte(rel))
	return hex.EncodeToString(sum[:])[:16]
}

// decodeText 处理本地 LRC 的常见编码：优先按 UTF-8，带 BOM 的去掉 BOM，
// 解码失败再按 GB18030 重新解（大量老歌词文件是 GBK 编码）。
func decodeText(data []byte) string {
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		return string(data[3:])
	}
	if utf8.Valid(data) {
		return string(data)
	}
	if decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(data); err == nil {
		return string(decoded)
	}
	return string(data)
}

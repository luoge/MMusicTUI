// Package kuwo 是酷我音乐对 music.Provider 契约的实现。
//
// 酷我的公开网页接口在搜索、播放、歌词上都不需要账号，很适合作为开箱即用的平台：
// 大部分曲目即使没有 VIP 也能拿到 128k/320k 的 mp3。
// 歌词是老式 zlib+XOR 格式，解码复杂度高，因此复用 music-lib 里已验证的实现。
package kuwo

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"music-tui/internal/config"
	liblyric "music-tui/internal/lyric"
	"music-tui/internal/music"

	kwlib "github.com/guohuiyuan/music-lib/kuwo"
	musiclib "github.com/guohuiyuan/music-lib/model"
)

const (
	defaultSearchURL = "https://www.kuwo.cn/search/searchMusicBykeyWord"
	// 只有 mobi 的签名接口才会返回真正的曲目。
	// antiserver/convert_url3 对版权受限的歌返回的是 11 秒的
	// 「请安装酷我手机客户端」提示音，因此只留作最后兜底。
	defaultMobiURL    = "https://mobi.kuwo.cn/mobi.s"
	defaultAudioURL   = "http://antiserver.kuwo.cn/anti.s"
	artistPictureBase = "https://img4.kuwo.cn/star/starheads/"
	albumPictureBase  = "https://img1.kuwo.cn/star/albumcover/"
)

// Provider 把酷我的接口适配成应用统一的 Provider 契约。
type Provider struct {
	store *config.CookieStore
	http  *http.Client

	searchURL string
	mobiURL   string
	audioURL  string

	mu     sync.RWMutex
	client *kwlib.Kuwo
	log    func(string)
}

// New 创建酷我 Provider。酷我大多数接口免登录，Cookie 只在需要个性化时才用到。
func New(store *config.CookieStore) *Provider {
	p := &Provider{
		store:     store,
		http:      &http.Client{Timeout: 15 * time.Second},
		searchURL: defaultSearchURL,
		mobiURL:   defaultMobiURL,
		audioURL:  defaultAudioURL,
	}
	p.refreshClient()
	return p
}

// Source 返回平台标识 kuwo。
func (p *Provider) Source() music.Source { return music.SourceKuwo }

// Name 返回展示名「酷我音乐」。
func (p *Provider) Name() string { return "酷我音乐" }

// SetLogger 注入调试日志回调。
func (p *Provider) SetLogger(fn func(string)) {
	p.mu.Lock()
	p.log = fn
	p.mu.Unlock()
}

// logf 是内部日志封装：没有注入 logger 时静默丢弃。
func (p *Provider) logf(format string, args ...any) {
	p.mu.RLock()
	fn := p.log
	p.mu.RUnlock()
	if fn != nil {
		fn(fmt.Sprintf(format, args...))
	}
}

// refreshClient 在 Cookie 变化后重建底层歌词客户端。
func (p *Provider) refreshClient() {
	p.mu.Lock()
	p.client = kwlib.New(p.store.Get("kuwo"))
	p.mu.Unlock()
}

// snapshot 取一份底层客户端引用。
func (p *Provider) snapshot() *kwlib.Kuwo {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.client
}

type searchResponse struct {
	Total   string     `json:"TOTAL"`
	AbsList []kuwoSong `json:"abslist"`
}

type kuwoSong struct {
	RID       string `json:"DC_TARGETID"`
	MusicRID  string `json:"MUSICRID"`
	Name      string `json:"NAME"`
	SongName  string `json:"SONGNAME"`
	Artist    string `json:"ARTIST"`
	FArtist   string `json:"FARTIST"`
	Album     string `json:"ALBUM"`
	AlbumID   string `json:"ALBUMID"`
	Duration  string `json:"DURATION"`
	Pay       string `json:"PAY"`
	AlbumPic  string `json:"web_albumpic_short"`
	ArtistPic string `json:"web_artistpic_short"`
	Online    string `json:"ONLINE"`
	Formats   string `json:"FORMATS"`
}

// Search 调用酷我网页搜索接口，返回标准 JSON（旧的 r.s 接口是单引号伪 JSON，不能用）。
func (p *Provider) Search(ctx context.Context, query string, typ music.SearchType, limit int) ([]music.Song, error) {
	if typ != music.SearchSongs {
		return nil, music.ErrUnsupported
	}
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("empty search keyword")
	}
	if limit <= 0 {
		limit = 20
	}

	params := url.Values{}
	params.Set("vipver", "1")
	params.Set("client", "kt")
	params.Set("ft", "music")
	params.Set("cluster", "0")
	params.Set("strategy", "2012")
	params.Set("encoding", "utf8")
	params.Set("rformat", "json")
	params.Set("mobi", "1")
	params.Set("issubtitle", "1")
	params.Set("show_copyright_off", "1")
	params.Set("pn", "0")
	params.Set("rn", strconv.Itoa(limit))
	params.Set("all", query)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.searchURL+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)")
	req.Header.Set("Referer", "https://www.kuwo.cn/")
	if cookie := p.store.Get("kuwo"); cookie != "" {
		req.Header.Set("Cookie", cookie)
	}

	resp, err := p.http.Do(req)
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("kuwo search http status %d", resp.StatusCode)
	}
	var body searchResponse
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("decode kuwo search: %w", err)
	}

	songs := make([]music.Song, 0, len(body.AbsList))
	for _, item := range body.AbsList {
		rid := strings.TrimSpace(item.RID)
		if rid == "" {
			rid = strings.TrimPrefix(strings.TrimSpace(item.MusicRID), "MUSIC_")
		}
		if rid == "" {
			continue
		}
		title := firstNonEmpty(item.Name, item.SongName)
		secs, _ := strconv.Atoi(strings.TrimSpace(item.Duration))
		songs = append(songs, music.Song{
			ID:       rid,
			Source:   music.SourceKuwo,
			Title:    strings.TrimSpace(title),
			Artist:   cleanArtist(firstNonEmpty(item.Artist, item.FArtist)),
			Album:    strings.TrimSpace(item.Album),
			Duration: time.Duration(secs) * time.Second,
			CoverURL: kuwoCover(item),
			IsVIP:    strings.TrimSpace(item.Pay) != "0" && item.Pay != "",
			Extra: map[string]string{
				"rid":      rid,
				"album_id": strings.TrimSpace(item.AlbumID),
				"formats":  strings.TrimSpace(item.Formats),
			},
		})
	}
	p.logf("kuwo search keyword=%q results=%d", query, len(songs))
	return songs, nil
}

// kuwoCover 选择封面：优先专辑图（把 120 尺寸换成 500 更清晰），
// 没有专辑图时退回歌手头像，两者都没有则返回空串由 UI 显示占位。
func kuwoCover(item kuwoSong) string {
	if pic := strings.TrimPrefix(strings.TrimSpace(item.AlbumPic), "/"); pic != "" {
		// 缩略图路径以尺寸开头（如 120/12/28/x.jpg），
		// 换成 500 尺寸后足够面板显示清晰。
		if strings.HasPrefix(pic, "120/") {
			pic = "500/" + strings.TrimPrefix(pic, "120/")
		} else {
			pic = strings.Replace(pic, "/120/", "/500/", 1)
		}
		return albumPictureBase + pic
	}
	if pic := strings.TrimPrefix(strings.TrimSpace(item.ArtistPic), "/"); pic != "" {
		return artistPictureBase + pic
	}
	return ""
}

type audioResponse struct {
	Code int    `json:"code"`
	URL  string `json:"url"`
	Msg  string `json:"msg"`
}

// AudioURL 解析播放地址，供只需要 URL 的调用方使用。
func (p *Provider) AudioURL(ctx context.Context, song music.Song, quality music.Quality) (string, error) {
	stream, err := p.AudioStream(ctx, song, quality)
	if err != nil {
		return "", err
	}
	return stream.URL, nil
}

// AudioStream 解析播放地址，并报告实际命中的码率档位。
// 必须优先用 mobi 的签名接口：convert_url3 对版权歌只返回 11 秒的
// 「请安装手机客户端」提示音，因此这里还会用返回时长做校验。
func (p *Provider) AudioStream(ctx context.Context, song music.Song, quality music.Quality) (*music.AudioStream, error) {
	rid := strings.TrimSpace(song.Extra["rid"])
	if rid == "" {
		rid = song.ID
	}
	if rid == "" {
		return nil, fmt.Errorf("kuwo song id is empty")
	}

	sawClip := false
	for _, br := range bitratesFor(quality) {
		url, seconds, err := p.signedURL(ctx, rid, br)
		if err != nil {
			p.logf("kuwo mobi rid=%s br=%s err=%v", rid, br, err)
			continue
		}
		if url == "" {
			continue
		}
		// 剔除提示音与试听片段：它们的时长明显短于正式曲目。
		if song.Duration > 0 && seconds > 0 && seconds < int(song.Duration.Seconds())-10 {
			p.logf("kuwo mobi rid=%s br=%s rejected %ds vs expected %ds", rid, br, seconds, int(song.Duration.Seconds()))
			sawClip = true
			continue
		}
		p.logf("kuwo audio rid=%s br=%s duration=%ds ok", rid, br, seconds)
		stream := describeBitrate(br, quality)
		stream.URL = url
		return stream, nil
	}

	// 如果每一档拿到的都是提示音，兜底接口也只可能返回同一段录音，
	// 所以这里直接报版权受限，而不是把提示音播给用户。
	if sawClip {
		return nil, fmt.Errorf("该歌曲在酷我仅提供移动端提示音，换一首或换平台试试")
	}

	// 兜底：仅在签名接口整体不可用时才走旧接口。
	if url, err := p.unsignedURL(ctx, rid); err == nil && url != "" {
		p.logf("kuwo audio rid=%s fell back to convert_url3", rid)
		// 旧接口不说码率，只回落到请求档位，具体质量交给播放器实测。
		return &music.AudioStream{URL: url, Tier: quality}, nil
	}
	return nil, fmt.Errorf("酷我没有返回可播放地址")
}

// describeBitrate 把酷我的 br 标识翻译成码率与是否无损。
// 2000k/普通 flac 都是无损，320k/128k 是对应码率的有损流；
// 界面只呈现 SQ/HQ/不显示三档，这里不保留平台的营销名称。
func describeBitrate(br string, requested music.Quality) *music.AudioStream {
	stream := &music.AudioStream{Tier: requested}
	switch br {
	case "2000kflac":
		stream.Tier = music.QualityHiRes
		stream.Bitrate = 2000
		stream.Lossless = true
		stream.Format = "flac"
	case "flac":
		stream.Tier = music.QualityLossless
		stream.Lossless = true
		stream.Format = "flac"
	case "320kmp3":
		stream.Tier = music.QualityHigh
		stream.Bitrate = 320
		stream.Format = "mp3"
	case "128kmp3":
		stream.Tier = music.QualityStandard
		stream.Bitrate = 128
		stream.Format = "mp3"
	}
	return stream
}

// signedURL 请求 mobi 签名接口，返回真实 CDN 地址与该资源的实际时长。
// 随机 user 参数是必须的，否则会被识别为爬虫。
func (p *Provider) signedURL(ctx context.Context, rid, br string) (string, int, error) {
	user := fmt.Sprintf("C_APK_guanwang_%d%d", time.Now().UnixNano(), rand.Intn(1000000))
	params := url.Values{}
	params.Set("f", "web")
	params.Set("source", "kwplayercar_ar_6.0.0.9_B_jiakong_vh.apk")
	params.Set("from", "PC")
	params.Set("type", "convert_url_with_sign")
	params.Set("br", br)
	params.Set("rid", rid)
	params.Set("user", user)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.mobiURL+"?"+params.Encode(), nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://www.kuwo.cn/")
	if cookie := p.store.Get("kuwo"); cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return "", 0, err
	}
	raw, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return "", 0, err
	}

	var parsed struct {
		Code int `json:"code"`
		Data struct {
			URL      string `json:"url"`
			Duration int    `json:"duration"`
			Bitrate  int    `json:"bitrate"`
			Format   string `json:"format"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", 0, fmt.Errorf("decode kuwo mobi: %w", err)
	}
	if parsed.Code != 200 || strings.TrimSpace(parsed.Data.URL) == "" {
		return "", 0, fmt.Errorf("kuwo mobi code %d", parsed.Code)
	}
	return parsed.Data.URL, parsed.Data.Duration, nil
}

// unsignedURL 是旧接口兜底，仅在签名接口整体不可用时使用。
func (p *Provider) unsignedURL(ctx context.Context, rid string) (string, error) {
	params := url.Values{}
	params.Set("type", "convert_url3")
	params.Set("rid", "MUSIC_"+rid)
	params.Set("format", "mp3")
	params.Set("response", "url")

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.audioURL+"?"+params.Encode(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://www.kuwo.cn/")
	resp, err := p.http.Do(req)
	if err != nil {
		return "", err
	}
	raw, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return "", err
	}

	var parsed audioResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		if text := strings.TrimSpace(string(raw)); strings.HasPrefix(text, "http") {
			return text, nil
		}
		return "", err
	}
	if parsed.URL != "" && (parsed.Code == 200 || parsed.Code == 0) {
		return parsed.URL, nil
	}
	return "", fmt.Errorf("kuwo convert_url3 code %d", parsed.Code)
}

// bitratesFor 按目标音质给出码率尝试顺序，从高到低逐档降级。
func bitratesFor(quality music.Quality) []string {
	switch quality {
	case music.QualityStandard:
		return []string{"128kmp3", "320kmp3", "flac"}
	case music.QualityHigh, music.QualityHigher:
		return []string{"320kmp3", "128kmp3", "flac"}
	case music.QualityLossless:
		return []string{"flac", "2000kflac", "320kmp3"}
	case music.QualityHiRes:
		return []string{"2000kflac", "flac", "320kmp3"}
	default:
		return []string{"320kmp3", "128kmp3", "flac", "2000kflac"}
	}
}

// Lyrics 复用 music-lib 的老歌词解码器（newlyric 是 zlib+XOR+GB18030）。
func (p *Provider) Lyrics(ctx context.Context, song music.Song) (*music.Lyrics, error) {
	raw, err := p.snapshot().GetLyrics(toModel(song))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("该歌曲没有歌词")
	}
	lyrics := liblyric.Parse(raw)
	lyrics.Raw = raw
	lyrics.Origin = "自动匹配"
	return lyrics, nil
}

// SearchLyrics 酷我没有独立歌词搜索，用歌曲搜索代替，选中后再取该曲歌词。
func (p *Provider) SearchLyrics(ctx context.Context, keyword string) ([]music.LyricCandidate, error) {
	songs, err := p.Search(ctx, keyword, music.SearchSongs, 10)
	if err != nil {
		return nil, err
	}
	out := make([]music.LyricCandidate, 0, len(songs))
	for _, s := range songs {
		out = append(out, music.LyricCandidate{
			ID:     s.ID,
			Title:  s.Title,
			Artist: s.Artist,
			Album:  s.Album,
		})
	}
	return out, nil
}

// LyricsFor 加载指定候选歌曲的歌词。
func (p *Provider) LyricsFor(ctx context.Context, cand music.LyricCandidate) (*music.Lyrics, error) {
	raw, err := p.snapshot().GetLyrics(&musiclib.Song{
		ID:     cand.ID,
		Source: "kuwo",
		Name:   cand.Title,
		Artist: cand.Artist,
		Album:  cand.Album,
		Extra:  map[string]string{"rid": cand.ID},
	})
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("该歌词没有内容")
	}
	lyrics := liblyric.Parse(raw)
	lyrics.Raw = raw
	lyrics.Origin = cand.Title
	if cand.Artist != "" {
		lyrics.Origin += " · " + cand.Artist
	}
	return lyrics, nil
}

// PlaylistSongs 拉取酷我歌单内的歌曲。
func (p *Provider) PlaylistSongs(ctx context.Context, id string) ([]music.Song, error) {
	results, err := p.snapshot().GetPlaylistSongs(id)
	if err != nil {
		return nil, err
	}
	songs := make([]music.Song, 0, len(results))
	for _, item := range results {
		songs = append(songs, fromModel(item))
	}
	return songs, nil
}

// UserPlaylists 酷我未实现个人歌单，返回不支持。
func (p *Provider) UserPlaylists(ctx context.Context) ([]music.Playlist, error) {
	return nil, music.ErrUnsupported
}

// Rankings 返回酷我榜单目录（榜单菜单来自官网 SSR 数据，无需登录）。
func (p *Provider) Rankings(ctx context.Context) ([]music.Ranking, error) {
	lists, err := kwlib.GetTopLists()
	if err != nil {
		return nil, err
	}
	out := make([]music.Ranking, 0, len(lists))
	for _, l := range lists {
		out = append(out, music.Ranking{
			ID: l.ID, Name: l.Name, Description: l.Description, TrackCount: l.TrackCount,
		})
	}
	return out, nil
}

// RankingSongs 返回指定榜单的歌曲，名次与升降位保留在 Extra。
func (p *Provider) RankingSongs(ctx context.Context, id string) ([]music.Song, error) {
	songs, err := kwlib.GetTopListSongs(id)
	if err != nil {
		return nil, err
	}
	out := make([]music.Song, 0, len(songs))
	for _, s := range songs {
		out = append(out, fromLibSong(s))
	}
	return out, nil
}

// fromLibSong 把 music-lib 的歌曲转成项目模型；rid 优先作为 ID，
// 保证榜单歌曲能直接复用现有的播放地址解析链路。
func fromLibSong(s musiclib.Song) music.Song {
	extra := make(map[string]string, len(s.Extra))
	for k, v := range s.Extra {
		extra[k] = v
	}
	id := s.ID
	if rid := extra["rid"]; rid != "" {
		id = rid
	}
	return music.Song{
		ID:       id,
		Source:   music.SourceKuwo,
		Title:    strings.TrimSpace(s.Name),
		Artist:   cleanArtist(s.Artist),
		Album:    s.Album,
		Duration: time.Duration(s.Duration) * time.Second,
		CoverURL: s.Cover,
		IsVIP:    s.IsVIP,
		Extra:    extra,
	}
}

// IsLoggedIn 仅表示是否存有酷我 Cookie；酷我匿名也能播放，不影响使用。
func (p *Provider) IsLoggedIn(ctx context.Context) (bool, error) {
	return strings.TrimSpace(p.store.Get("kuwo")) != "", nil
}

// CreateLogin 酷我无需账号，返回不支持，由 UI 展示「免登录」说明。
func (p *Provider) CreateLogin(ctx context.Context) (*music.LoginSession, error) {
	return nil, music.ErrUnsupported
}

// CheckLogin 酷我没有扫码流程，返回不支持。
func (p *Provider) CheckLogin(ctx context.Context, session *music.LoginSession) (*music.LoginResult, error) {
	return nil, music.ErrUnsupported
}

// Logout 清除酷我 Cookie。
func (p *Provider) Logout(ctx context.Context) error {
	if err := p.store.Set("kuwo", ""); err != nil {
		return err
	}
	p.refreshClient()
	return nil
}

// fromModel 把 music-lib 的歌曲模型转换成项目内模型。
func fromModel(s musiclib.Song) music.Song {
	extra := make(map[string]string, len(s.Extra))
	for k, v := range s.Extra {
		extra[k] = v
	}
	if extra["rid"] == "" {
		extra["rid"] = s.ID
	}
	return music.Song{
		ID:       s.ID,
		Source:   music.SourceKuwo,
		Title:    s.Name,
		Artist:   s.Artist,
		Album:    s.Album,
		Duration: time.Duration(s.Duration) * time.Second,
		CoverURL: s.Cover,
		IsVIP:    s.IsVIP,
		Extra:    extra,
	}
}

// toModel 把项目内模型转换成 music-lib 结构（歌词接口需要 rid）。
func toModel(s music.Song) *musiclib.Song {
	extra := make(map[string]string, len(s.Extra))
	for k, v := range s.Extra {
		extra[k] = v
	}
	rid := firstNonEmpty(extra["rid"], s.ID)
	extra["rid"] = rid
	return &musiclib.Song{
		ID:       rid,
		Name:     s.Title,
		Artist:   s.Artist,
		Album:    s.Album,
		Duration: int(s.Duration.Seconds()),
		Source:   "kuwo",
		Cover:    s.CoverURL,
		Extra:    extra,
	}
}

// cleanArtist 去掉酷我偶尔加在歌手名前的连字符。
func cleanArtist(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "-")
	return strings.TrimSpace(raw)
}

// firstNonEmpty 返回第一个非空白的字符串。
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

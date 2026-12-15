// Package qq 是 QQ 音乐对 music.Provider 契约的实现。
package qq

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"music-tui/internal/config"
	liblyric "music-tui/internal/lyric"
	"music-tui/internal/music"

	musiclib "github.com/guohuiyuan/music-lib/model"
	qqlib "github.com/guohuiyuan/music-lib/qq"
)

// Provider 把 QQ 音乐的接口适配成应用统一的 Provider：
// 搜索与登录用自研直连客户端，歌单等次要能力复用 music-lib。
type Provider struct {
	store  *config.CookieStore
	api    *apiClient
	mu     sync.RWMutex
	client *qqlib.QQ
}

// New 创建 QQ 音乐 Provider，并初始化持有当前 Cookie 的底层客户端。
func New(store *config.CookieStore) *Provider {
	p := &Provider{store: store, api: newAPIClient()}
	p.refreshClient()
	return p
}

// Source 返回平台标识 qq。
func (p *Provider) Source() music.Source { return music.SourceQQ }

// Name 返回展示名「QQ 音乐」。
func (p *Provider) Name() string { return "QQ 音乐" }

// SetLogger 注入调试日志回调，API 层的请求细节会写进 debug.log。
func (p *Provider) SetLogger(fn func(string)) { p.api.SetLogger(fn) }

// refreshClient 在登录态变化后重建底层客户端，使其使用最新 Cookie。
func (p *Provider) refreshClient() {
	p.mu.Lock()
	p.client = qqlib.New(p.store.Get("qq"))
	p.mu.Unlock()
}

// snapshot 取一份底层客户端引用，避免并发读写互相干扰。
func (p *Provider) snapshot() *qqlib.QQ {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.client
}

// Search 只支持歌曲搜索，走直接 HTTP 客户端（client_search_cp 接口）。
func (p *Provider) Search(ctx context.Context, query string, typ music.SearchType, limit int) ([]music.Song, error) {
	if typ != music.SearchSongs {
		return nil, music.ErrUnsupported
	}
	return p.api.search(ctx, query, limit)
}

// PlaylistSongs 拉取歌单内的歌曲列表。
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

// UserPlaylists 拉取当前账号的歌单列表。
func (p *Provider) UserPlaylists(ctx context.Context) ([]music.Playlist, error) {
	results, err := p.snapshot().GetUserPlaylists(1, 30)
	if err != nil {
		return nil, err
	}
	playlists := make([]music.Playlist, 0, len(results))
	for _, item := range results {
		playlists = append(playlists, music.Playlist{
			ID:          item.ID,
			Source:      music.SourceQQ,
			Name:        item.Name,
			CoverURL:    item.Cover,
			Creator:     item.Creator,
			Description: item.Description,
			TrackCount:  item.TrackCount,
			Link:        item.Link,
		})
	}
	return playlists, nil
}

// Lyrics 读取明文 LRC 并合并翻译。
// 不走 music-lib 的 PlayLyricInfo，因为它返回的是解不出来的 qrc 加密体。
func (p *Provider) Lyrics(ctx context.Context, song music.Song) (*music.Lyrics, error) {
	mid := strings.TrimSpace(song.Extra["songmid"])
	if mid == "" {
		mid = song.ID
	}
	lrc, translation, err := p.api.lyricText(ctx, mid, p.store.Get("qq"))
	if err != nil {
		return nil, err
	}
	return buildLyrics(lrc, translation, "自动匹配"), nil
}

// SearchLyrics 用 songmid 搜索候选歌词（实现可选的 LyricProvider 能力）。
func (p *Provider) SearchLyrics(ctx context.Context, keyword string) ([]music.LyricCandidate, error) {
	return p.api.searchLyrics(ctx, keyword, 10)
}

// LyricsFor 按用户选中的候选加载那一份歌词，用于修正自动匹配错误。
func (p *Provider) LyricsFor(ctx context.Context, cand music.LyricCandidate) (*music.Lyrics, error) {
	lrc, translation, err := p.api.lyricText(ctx, cand.ID, p.store.Get("qq"))
	if err != nil {
		return nil, err
	}
	origin := cand.Title
	if cand.Artist != "" {
		origin += " · " + cand.Artist
	}
	return buildLyrics(lrc, translation, origin), nil
}

// buildLyrics 组装歌词：解析 LRC、合并翻译表，并记录来源与原始文本（供缓存）。
func buildLyrics(lrc, translation, origin string) *music.Lyrics {
	lyrics := liblyric.Build(lrc, translation)
	lyrics.Origin = origin
	lyrics.Raw = lrc
	lyrics.RawTranslation = translation
	return lyrics
}

// AudioURL 通过 vkey 接口解析播放地址，需要 uin 与 g_tk 签名，见 api.go。
func (p *Provider) AudioURL(ctx context.Context, song music.Song, quality music.Quality) (string, error) {
	return p.api.audioURL(ctx, song, quality, p.store.Get("qq"))
}

// AudioStream 解析播放地址，并报告实际拿到的音质档位（非会员会被降级）。
func (p *Provider) AudioStream(ctx context.Context, song music.Song, quality music.Quality) (*music.AudioStream, error) {
	return p.api.audioStream(ctx, song, quality, p.store.Get("qq"))
}

// Rankings 返回 QQ 音乐榜单目录（无需登录）。
func (p *Provider) Rankings(ctx context.Context) ([]music.Ranking, error) {
	lists, err := qqlib.GetTopLists()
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

// RankingSongs 返回指定榜单的歌曲，名次保留在 Extra["rank"]。
func (p *Provider) RankingSongs(ctx context.Context, id string) ([]music.Song, error) {
	songs, err := qqlib.GetTopListSongs(id)
	if err != nil {
		return nil, err
	}
	out := make([]music.Song, 0, len(songs))
	for _, s := range songs {
		out = append(out, fromLibSong(s))
	}
	return out, nil
}

// fromLibSong 把 music-lib 的歌曲转成项目模型；songmid 优先作为 ID，
// 保证榜单歌曲能直接复用现有的播放地址解析链路。
func fromLibSong(s musiclib.Song) music.Song {
	extra := make(map[string]string, len(s.Extra))
	for k, v := range s.Extra {
		extra[k] = v
	}
	id := s.ID
	if mid := extra["songmid"]; mid != "" {
		id = mid
	}
	return music.Song{
		ID:       id,
		Source:   music.SourceQQ,
		Title:    s.Name,
		Artist:   s.Artist,
		Album:    s.Album,
		Duration: time.Duration(s.Duration) * time.Second,
		CoverURL: s.Cover,
		IsVIP:    s.IsVIP,
		Extra:    extra,
	}
}

// IsLoggedIn 通过 Cookie 里是否存在音乐 key 判断登录态。
func (p *Provider) IsLoggedIn(ctx context.Context) (bool, error) {
	cookie := p.store.Get("qq")
	if cookie == "" {
		return false, nil
	}
	lower := strings.ToLower(cookie)
	for _, key := range []string{"qm_keyst", "qqmusic_key", "musickey"} {
		if strings.Contains(lower, key+"=") {
			return true, nil
		}
	}
	return false, nil
}

// CreateLogin 创建微信扫码登录会话（QQ 音乐授权二维码）。
func (p *Provider) CreateLogin(ctx context.Context) (*music.LoginSession, error) {
	return p.api.createWXLogin(ctx)
}

// CheckLogin 轮询扫码状态；成功时把 Cookie 落盘并刷新客户端。
func (p *Provider) CheckLogin(ctx context.Context, session *music.LoginSession) (*music.LoginResult, error) {
	if session == nil || session.Key == "" {
		return nil, fmt.Errorf("missing login session")
	}
	result, err := p.api.checkWXLogin(ctx, session.Key)
	if err != nil {
		return nil, err
	}
	if result.Status == music.LoginSuccess {
		cookie := strings.TrimSpace(result.Cookie)
		if cookie == "" {
			result.Status = music.LoginFailed
			result.Message = "登录成功但未返回 Cookie，请重试"
			return result, nil
		}
		if err := p.store.Set("qq", cookie); err != nil {
			return nil, fmt.Errorf("save qq cookie: %w", err)
		}
		p.refreshClient()
		result.Cookie = cookie
	}
	return result, nil
}

// Logout 清除 QQ 音乐 Cookie 并重建客户端。
func (p *Provider) Logout(ctx context.Context) error {
	if err := p.store.Set("qq", ""); err != nil {
		return err
	}
	p.refreshClient()
	return nil
}

// fromModel 把 music-lib 的歌曲模型转换成项目内的统一模型。
func fromModel(s musiclib.Song) music.Song {
	extra := make(map[string]string, len(s.Extra))
	for k, v := range s.Extra {
		extra[k] = v
	}
	return music.Song{
		ID:       s.ID,
		Source:   music.Source(s.Source),
		Title:    s.Name,
		Artist:   s.Artist,
		Album:    s.Album,
		Duration: time.Duration(s.Duration) * time.Second,
		CoverURL: s.Cover,
		IsVIP:    s.IsVIP,
		Extra:    extra,
	}
}

// toModel 把项目内的歌曲模型转换成 music-lib 需要的结构（补齐 songmid）。
func toModel(s music.Song) *musiclib.Song {
	extra := make(map[string]string, len(s.Extra))
	for k, v := range s.Extra {
		extra[k] = v
	}
	if extra["songmid"] == "" {
		extra["songmid"] = s.ID
	}
	return &musiclib.Song{
		ID:       s.ID,
		Name:     s.Title,
		Artist:   s.Artist,
		Album:    s.Album,
		Duration: int(s.Duration.Seconds()),
		Source:   "qq",
		Cover:    s.CoverURL,
		Extra:    extra,
	}
}

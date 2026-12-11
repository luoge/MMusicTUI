package qq

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"music-tui/internal/music"
)

const (
	defaultSearchURL    = "https://c.y.qq.com/soso/fcgi-bin/client_search_cp"
	defaultLyricURL     = "https://c.y.qq.com/lyric/fcgi-bin/fcg_query_lyric_new.fcg"
	defaultWXQRPageURL  = "https://open.weixin.qq.com/connect/qrconnect"
	defaultWXQRCodeBase = "https://open.weixin.qq.com/connect/qrcode"
	defaultWXCheckURL   = "https://long.open.weixin.qq.com/connect/l/qrconnect"
	defaultCGIURL       = "https://u.y.qq.com/cgi-bin/musicu.fcg"
	wxAppID             = "wx48db31d50e334801"
	wxRedirectURI       = "https://y.qq.com/portal/wx_redirect.html?login_type=2&surl=https://y.qq.com/"
)

// QQ 音乐 vkey 接口里需要我们处理的结果码。
const (
	vkeyNeedPay = 104003 // track requires VIP or a separate purchase
	vkeyMissing = 101404 // this filename does not exist for the song
)

var wxUUIDPattern = regexp.MustCompile(`(?:connect/l/qrconnect\?uuid=|window\.QRLogin\.uuid\s*=\s*"|/connect/qrcode/)([A-Za-z0-9_-]+)`)
var wxErrCodePattern = regexp.MustCompile(`wx_errcode\s*=\s*'?(\d+)`)
var wxCodePattern = regexp.MustCompile(`wx_code\s*=\s*["']([^"']*)["']`)

// apiClient 封装 QQ 音乐的所有直连 HTTP 请求。
// 接口地址都放在字段里，测试时可以整体指向 httptest 服务。
type apiClient struct {
	http         *http.Client
	checkClient  *http.Client
	searchURL    string
	lyricURL     string
	wxQRPageURL  string
	wxQRCodeBase string
	wxCheckURL   string
	cgiURL       string
	log          func(string)
}

// newAPIClient 创建 QQ 音乐的直连 HTTP 客户端。
// 所有接口地址都放在结构体字段里，测试时可以整体指向 httptest 服务。
func newAPIClient() *apiClient {
	return &apiClient{
		http:         &http.Client{Timeout: 15 * time.Second},
		checkClient:  &http.Client{Timeout: 40 * time.Second},
		searchURL:    defaultSearchURL,
		lyricURL:     defaultLyricURL,
		wxQRPageURL:  defaultWXQRPageURL,
		wxQRCodeBase: defaultWXQRCodeBase,
		wxCheckURL:   defaultWXCheckURL,
		cgiURL:       defaultCGIURL,
	}
}

// SetLogger 注入调试日志回调。
func (c *apiClient) SetLogger(fn func(string)) { c.log = fn }

// logf 是内部日志封装：未注入 logger 时静默丢弃。
func (c *apiClient) logf(format string, args ...any) {
	if c == nil || c.log == nil {
		return
	}
	c.log(fmt.Sprintf(format, args...))
}

// lyricText 拉取明文 LRC 与独立翻译表。
// 关键点是 nobase64=1：否则接口返回 base64，翻译还要额外拼装；
// 也不能用 music-lib 的 PlayLyricInfo，那是解不出来的 qrc 加密体。
func (c *apiClient) lyricText(ctx context.Context, songmid, cookie string) (lrc, translation string, err error) {
	songmid = strings.TrimSpace(songmid)
	if songmid == "" {
		return "", "", fmt.Errorf("qq lyric missing songmid")
	}
	params := url.Values{}
	params.Set("songmid", songmid)
	params.Set("format", "json")
	params.Set("nobase64", "1")
	params.Set("g_tk", "5381")
	params.Set("loginUin", "0")
	params.Set("hostUin", "0")
	params.Set("platform", "yqq.json")
	params.Set("needNewCode", "0")

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.lyricURL+"?"+params.Encode(), nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://y.qq.com/portal/player.html")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", "", err
	}
	raw, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return "", "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("qq lyric http status %d", resp.StatusCode)
	}

	var parsed struct {
		Code    int    `json:"code"`
		SubCode int    `json:"subcode"`
		Lyric   string `json:"lyric"`
		Trans   string `json:"trans"`
		RetCode int    `json:"retcode"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", "", fmt.Errorf("decode qq lyric response: %w", err)
	}
	c.logf("lyric songmid=%s code=%d subcode=%d lyric_len=%d trans_len=%d",
		songmid, parsed.Code, parsed.SubCode, len(parsed.Lyric), len(parsed.Trans))
	if parsed.Lyric == "" {
		if parsed.Code != 0 || parsed.SubCode != 0 {
			return "", "", fmt.Errorf("qq lyric api code %d/%d", parsed.Code, parsed.SubCode)
		}
		return "", "", fmt.Errorf("该歌曲没有歌词")
	}
	return decodeLyricField(parsed.Lyric), decodeLyricField(parsed.Trans), nil
}

// decodeLyricField 兜底处理：某些后端即使传了 nobase64=1 仍返回 base64，
// 这里通过是否含时间戳标记判断并解码。
func decodeLyricField(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.Contains(raw, "[") || strings.Contains(raw, "\n") {
		return raw
	}
	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return raw
	}
	text := string(decoded)
	if !strings.Contains(text, "[") && !strings.Contains(text, "\n") {
		return raw
	}
	return text
}

// searchLyrics 用 LITE 搜索接口的 search_type=7 搜索歌词候选。
// 返回的 content 是没有时间戳的纯文本，选中后还要用 mid 再取一次 LRC。
func (c *apiClient) searchLyrics(ctx context.Context, keyword string, limit int) ([]music.LyricCandidate, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, fmt.Errorf("empty lyric keyword")
	}
	if limit <= 0 {
		limit = 10
	}
	payload := map[string]any{
		"comm": map[string]any{
			"ct": 11, "cv": "1003006", "format": "json", "platform": "yqq.json",
		},
		"req": map[string]any{
			"method": "DoSearchForQQMusicLite",
			"module": "music.search.SearchCgiService",
			"param": map[string]any{
				"query": keyword, "search_type": 7, "num_per_page": limit, "page_num": 1,
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cgiURL, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://y.qq.com/portal/player.html")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Req struct {
			Code int `json:"code"`
			Data struct {
				Body struct {
					Songs []struct {
						MID     string `json:"mid"`
						Title   string `json:"title"`
						Name    string `json:"name"`
						Content string `json:"content"`
						Singer  []struct {
							Name string `json:"name"`
						} `json:"singer"`
						Album struct {
							Name string `json:"name"`
						} `json:"album"`
					} `json:"item_song"`
				} `json:"body"`
			} `json:"data"`
		} `json:"req"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("decode qq lyric search: %w", err)
	}
	if parsed.Req.Code != 0 {
		return nil, fmt.Errorf("qq lyric search code %d", parsed.Req.Code)
	}

	out := make([]music.LyricCandidate, 0, len(parsed.Req.Data.Body.Songs))
	for _, item := range parsed.Req.Data.Body.Songs {
		mid := strings.TrimSpace(item.MID)
		if mid == "" {
			continue
		}
		artists := make([]string, 0, len(item.Singer))
		for _, singer := range item.Singer {
			if name := strings.TrimSpace(singer.Name); name != "" {
				artists = append(artists, name)
			}
		}
		title := strings.TrimSpace(item.Title)
		if title == "" {
			title = strings.TrimSpace(item.Name)
		}
		out = append(out, music.LyricCandidate{
			ID:      mid,
			Title:   title,
			Artist:  strings.Join(artists, "、"),
			Album:   strings.TrimSpace(item.Album.Name),
			Preview: firstLyricLine(item.Content),
		})
	}
	c.logf("lyric search keyword=%q candidates=%d", keyword, len(out))
	return out, nil
}

// firstLyricLine 从纯文本歌词里挑一句当预览，跳过「歌名 - 歌手」和制作人信息。
// 注意接口会把换行转义成字面量 \n，两种形式都要处理。
func firstLyricLine(content string) string {
	content = strings.ReplaceAll(content, `\n`, "\n")
	lines := strings.Split(strings.ReplaceAll(content, "\r", ""), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "词") || strings.HasPrefix(line, "曲") ||
			strings.HasPrefix(line, "编曲") || strings.HasPrefix(line, "作词") || strings.HasPrefix(line, "作曲") ||
			strings.HasPrefix(line, "制作人") || strings.HasPrefix(line, "和音") || strings.HasPrefix(line, "吉他") {
			continue
		}
		if strings.Contains(line, " - ") && len([]rune(line)) < 40 {
			continue
		}
		return runeTruncate(line, 24)
	}
	return ""
}

// runeTruncate 按字符数截断，避免把中文切成乱码（区别于按字节截断）。
func runeTruncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max-1]) + "…"
}

type searchResponse struct {
	Code int `json:"code"`
	Data struct {
		Song struct {
			List []searchSong `json:"list"`
		} `json:"song"`
	} `json:"data"`
}

type searchSong struct {
	SongID    int64  `json:"songid"`
	SongMID   string `json:"songmid"`
	SongName  string `json:"songname"`
	AlbumName string `json:"albumname"`
	AlbumMID  string `json:"albummid"`
	Interval  int    `json:"interval"`
	MediaMID  string `json:"media_mid"`
	Singer    []struct {
		Name string `json:"name"`
		Mid  string `json:"mid"`
	} `json:"singer"`
	Pay struct {
		PayPlay     int `json:"payplay"`
		PayDownload int `json:"paydownload"`
	} `json:"pay"`
}

// search 调用 client_search_cp 搜索歌曲。
// 旧接口 search_for_qq_cp 会返回翻唱且歌手名搜索为空，已废弃。
func (c *apiClient) search(ctx context.Context, keyword string, limit int) ([]music.Song, error) {
	if strings.TrimSpace(keyword) == "" {
		return nil, fmt.Errorf("empty search keyword")
	}
	if limit <= 0 {
		limit = 20
	}
	params := url.Values{}
	params.Set("p", "1")
	params.Set("n", strconv.Itoa(limit))
	params.Set("w", keyword)
	params.Set("format", "json")

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.searchURL+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://y.qq.com/")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("qq search http status %d", resp.StatusCode)
	}
	var body searchResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("decode qq search response: %w", err)
	}
	if body.Code != 0 {
		return nil, fmt.Errorf("qq search api code %d", body.Code)
	}

	songs := make([]music.Song, 0, len(body.Data.Song.List))
	for _, item := range body.Data.Song.List {
		if item.SongMID == "" {
			continue
		}
		artists := make([]string, 0, len(item.Singer))
		for _, singer := range item.Singer {
			if strings.TrimSpace(singer.Name) != "" {
				artists = append(artists, strings.TrimSpace(singer.Name))
			}
		}
		extra := map[string]string{
			"songmid":   item.SongMID,
			"song_id":   strconv.FormatInt(item.SongID, 10),
			"media_mid": item.MediaMID,
			"album_mid": item.AlbumMID,
		}
		songs = append(songs, music.Song{
			ID:       item.SongMID,
			Source:   music.SourceQQ,
			Title:    strings.TrimSpace(item.SongName),
			Artist:   strings.Join(artists, "、"),
			Album:    strings.TrimSpace(item.AlbumName),
			Duration: time.Duration(item.Interval) * time.Second,
			CoverURL: fmt.Sprintf("https://y.gtimg.cn/music/photo_new/T002R300x300M000%s.jpg", item.AlbumMID),
			IsVIP:    item.Pay.PayPlay == 1,
			Extra:    extra,
		})
	}
	return songs, nil
}

type fileCandidate struct {
	prefix string
	ext    string
}

// 候选按音质从高到低排列。QQ 会对批量里的每个 filename 逐条返回 result，
// 非会员在无损档位只会拿到 104003，于是自然落到下一档，
// 而不是整个请求直接失败。
var (
	autoCandidates = []fileCandidate{
		{prefix: "F000", ext: "flac"},
		{prefix: "Q000", ext: "flac"},
		{prefix: "M800", ext: "mp3"},
		{prefix: "O801", ext: "ogg"},
		{prefix: "M500", ext: "mp3"},
		{prefix: "C400", ext: "m4a"},
	}
	standardCandidates = []fileCandidate{
		{prefix: "M500", ext: "mp3"},
		{prefix: "C400", ext: "m4a"},
	}
	highCandidates = []fileCandidate{
		{prefix: "M800", ext: "mp3"},
		{prefix: "M500", ext: "mp3"},
		{prefix: "C400", ext: "m4a"},
	}
	losslessCandidates = []fileCandidate{
		{prefix: "F000", ext: "flac"},
		{prefix: "M800", ext: "mp3"},
		{prefix: "M500", ext: "mp3"},
	}
	hiresCandidates = []fileCandidate{
		{prefix: "AI00", ext: "flac"},
		{prefix: "F000", ext: "flac"},
		{prefix: "M800", ext: "mp3"},
	}
)

// candidatesFor 返回某个音质档位下要尝试的文件前缀，按品质从高到低排列。
func candidatesFor(quality music.Quality) []fileCandidate {
	switch quality {
	case music.QualityStandard:
		return standardCandidates
	case music.QualityHigher, music.QualityHigh:
		return highCandidates
	case music.QualityLossless:
		return losslessCandidates
	case music.QualityHiRes:
		return hiresCandidates
	default:
		return autoCandidates
	}
}

// vkeyEntry 是向 QQ 请求解析的一个文件名及其对应 ID。
type vkeyEntry struct {
	mid      string
	filename string
}

// buildEntries 把音质档位与歌曲 ID 组合成 vkey 候选列表。
// 文件名只认 songmid；media_mid 是另一种录制品，绝大多数直接 101404，放最后兜底。
func buildEntries(song music.Song, candidates []fileCandidate) []vkeyEntry {
	mids := make([]string, 0, 2)
	seen := map[string]bool{}
	for _, mid := range []string{song.Extra["songmid"], song.ID, song.Extra["media_mid"]} {
		mid = strings.TrimSpace(mid)
		if mid == "" || seen[mid] {
			continue
		}
		seen[mid] = true
		mids = append(mids, mid)
	}

	entries := make([]vkeyEntry, 0, len(candidates)*len(mids))
	for _, candidate := range candidates {
		for _, mid := range mids {
			entries = append(entries, vkeyEntry{mid: mid, filename: candidate.prefix + mid + "." + candidate.ext})
		}
	}
	return entries
}

// describeFile 把 QQ 的文件名前缀翻译成码率与是否无损。
// 前缀就是码率档位：F000/Q000/AI00 是 FLAC 无损，M800 是 320K MP3，
// O801 是 OGG，M500 是 128K MP3，C400 是 m4a(AAC)。
// 非会员请求无损时服务端会自然降到 MP3，这里如实反映实际拿到的档位，
// 而不是回显用户请求的档位；界面的三档标识由 AudioStream.Badge 统一决定。
func describeFile(filename string, requested music.Quality) *music.AudioStream {
	stream := &music.AudioStream{Tier: requested, Format: strings.TrimPrefix(strings.ToLower(filepath.Ext(filename)), ".")}
	if len(filename) < 4 {
		return stream
	}
	switch filename[:4] {
	case "Q000", "AI00":
		// 臻品母带 / AI 母带：同样是 FLAC，QQ 客户端归入 SQ 档。
		stream.Tier = music.QualityHiRes
		stream.Lossless = true
		stream.Format = "flac"
	case "F000":
		stream.Tier = music.QualityLossless
		stream.Lossless = true
		stream.Format = "flac"
	case "M800":
		stream.Tier = music.QualityHigh
		stream.Bitrate = 320
		stream.Format = "mp3"
	case "O801":
		stream.Tier = music.QualityHigh
		stream.Bitrate = 192
		stream.Format = "ogg"
	case "M500":
		stream.Tier = music.QualityStandard
		stream.Bitrate = 128
		stream.Format = "mp3"
	case "C400":
		stream.Tier = music.QualityStandard
		stream.Bitrate = 96
		stream.Format = "m4a"
	}
	return stream
}

// audioURL 解析可播放地址，供只需要 URL 的调用方使用。
func (c *apiClient) audioURL(ctx context.Context, song music.Song, quality music.Quality, cookie string) (string, error) {
	stream, err := c.audioStream(ctx, song, quality, cookie)
	if err != nil {
		return "", err
	}
	return stream.URL, nil
}

// audioStream 解析可播放地址，并把「实际拿到的文件前缀」翻译成音质标注。
// 一次请求提交所有候选（品质降序 × songmid/media_mid），取第一个非空 purl。
// 必须带上 Cookie，否则服务端按匿名处理，返回的 purl 里 uin 为空会被 CDN 拒绝。
func (c *apiClient) audioStream(ctx context.Context, song music.Song, quality music.Quality, cookie string) (*music.AudioStream, error) {
	values := parseCookies(cookie)
	uin := firstNonEmpty(values, "uin", "musicid", "uid")
	if uin == "" {
		uin = "0"
	}
	key := firstNonEmpty(values, "qm_keyst", "qqmusic_key", "musickey")
	gTK := int(hash33(key, 5381) & 0x7fffffff)

	entries := buildEntries(song, candidatesFor(quality))
	if len(entries) == 0 {
		return nil, fmt.Errorf("qq song id is empty")
	}

	filenames := make([]string, 0, len(entries))
	mids := make([]string, 0, len(entries))
	for _, entry := range entries {
		filenames = append(filenames, entry.filename)
		mids = append(mids, entry.mid)
	}

	guid := randomGUID()
	c.logf("vkey start song=%s uin=%s guid=%s filenames=%d", song.Key(), uin, guid, len(filenames))
	payload := map[string]any{
		"comm": map[string]any{
			"cv":          4747474,
			"ct":          24,
			"format":      "json",
			"inCharset":   "utf-8",
			"outCharset":  "utf-8",
			"notice":      0,
			"platform":    "yqq.json",
			"needNewCode": 1,
			"uin":         toInt(uin),
			"g_tk":        gTK,
		},
		"req_1": map[string]any{
			"module": "music.vkey.GetVkey",
			"method": "UrlGetVkey",
			"param": map[string]any{
				"guid":      guid,
				"songmid":   mids,
				"songtype":  repeatInt(0, len(filenames)),
				"uin":       uin,
				"loginflag": 1,
				"platform":  "20",
				"filename":  filenames,
				"ctx":       0,
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cgiURL, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "http://y.qq.com")
	// 不带 Cookie 时 QQ 会按匿名处理，返回的 purl 里 uin 为空，
	// CDN 侧会直接拒绝播放。
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("qq vkey http status %d", resp.StatusCode)
	}

	var parsed struct {
		Req1 struct {
			Code int `json:"code"`
			Data struct {
				RetCode    int    `json:"retcode"`
				Msg        string `json:"msg"`
				MidURLInfo []struct {
					Filename string `json:"filename"`
					Purl     string `json:"purl"`
					Result   int    `json:"result"`
					ErrType  string `json:"errtype"`
				} `json:"midurlinfo"`
			} `json:"data"`
		} `json:"req_1"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("decode qq vkey response: %w", err)
	}
	c.logf("vkey response code=%d ret=%d msg=%s infos=%d", parsed.Req1.Code, parsed.Req1.Data.RetCode, parsed.Req1.Data.Msg, len(parsed.Req1.Data.MidURLInfo))
	if parsed.Req1.Code != 0 {
		return nil, fmt.Errorf("qq vkey api code %d: %s", parsed.Req1.Code, parsed.Req1.Data.Msg)
	}

	needPay := false
	missing := 0
	for i, info := range parsed.Req1.Data.MidURLInfo {
		c.logf("vkey info %d filename=%s result=%d purl=%t", i, info.Filename, info.Result, info.Purl != "")
		switch info.Result {
		case vkeyNeedPay:
			needPay = true
		case vkeyMissing:
			missing++
		}
		if strings.TrimSpace(info.Purl) == "" {
			continue
		}
		url := info.Purl
		if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
			url = "https://ws.stream.qqmusic.qq.com/" + strings.TrimPrefix(url, "/")
		}
		c.logf("vkey resolved tier=%d filename=%s", i, info.Filename)
		stream := describeFile(info.Filename, quality)
		stream.URL = url
		return stream, nil
	}

	c.logf("vkey no purl for song=%s missing=%d/%d needPay=%v", song.Key(), missing, len(parsed.Req1.Data.MidURLInfo), needPay)
	if needPay {
		return nil, music.ErrVIPRequired
	}
	if parsed.Req1.Data.RetCode != 0 {
		return nil, fmt.Errorf("qq vkey retcode %d: %s", parsed.Req1.Data.RetCode, parsed.Req1.Data.Msg)
	}
	if missing == len(parsed.Req1.Data.MidURLInfo) {
		return nil, fmt.Errorf("该歌曲暂时没有可用的音频文件")
	}
	return nil, fmt.Errorf("qq vkey 未找到可播放音频")
}

// parseCookies 把 Cookie 字符串解析成键值表。
func parseCookies(raw string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(raw, ";") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) == 2 && strings.TrimSpace(kv[0]) != "" {
			out[strings.TrimSpace(kv[0])] = strings.TrimSpace(kv[1])
		}
	}
	return out
}

// firstNonEmpty 按键顺序返回第一个非空值（如 uin/musicid/uid 的兼容查找）。
func firstNonEmpty(values map[string]string, keys ...string) string {
	for _, key := range keys {
		if v := strings.TrimSpace(values[key]); v != "" {
			return v
		}
	}
	return ""
}

// repeatInt 生成 n 个相同整数的切片，用于 vkey 的 songtype 数组。
func repeatInt(value int, n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = value
	}
	return out
}

// toInt 把字符串转成 int，失败返回 0。
func toInt(raw string) int {
	v, _ := strconv.Atoi(raw)
	return v
}

// randomGUID 生成 32 位十六进制 GUID；用短数字会被 QQ 判定为非法设备（104009）。
func randomGUID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return hex.EncodeToString([]byte(fmt.Sprintf("%d", time.Now().UnixNano())))
	}
	return hex.EncodeToString(buf)
}

// hash33 是 QQ 系接口的 g_tk 算法（33 进制滚动哈希）。
func hash33(s string, h uint32) uint32 {
	for _, c := range s {
		h += (h << 5) + uint32(c)
	}
	return h & 0x7fffffff
}

// createWXLogin 创建微信授权二维码，走 QQ 音乐的开放平台通道。
// 通用 QQ ptlogin 二维码会跳到 QQ 手机主页，所以不用那条路。
func (c *apiClient) createWXLogin(ctx context.Context) (*music.LoginSession, error) {
	state := fmt.Sprintf("music-tui-%d", time.Now().UnixNano())
	params := url.Values{}
	params.Set("appid", wxAppID)
	params.Set("redirect_uri", wxRedirectURI)
	params.Set("response_type", "code")
	params.Set("scope", "snsapi_login")
	params.Set("state", state)
	params.Set("href", "https://y.qq.com/mediastyle/music_v17/src/css/popup_wechat.css#wechat_redirect")

	pageURL := c.wxQRPageURL + "?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://y.qq.com/")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	c.logf("qr page status=%d bytes=%d url=%s", resp.StatusCode, len(body), pageURL)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("qq wx qr page http status %d", resp.StatusCode)
	}
	uuid := parseWXUUID(string(body))
	if uuid == "" {
		c.logf("qr page missing uuid, head=%s", truncate(string(body), 200))
		return nil, fmt.Errorf("qq wx qr page missing uuid")
	}
	c.logf("qr uuid=%s", uuid)

	imageURL := strings.TrimRight(c.wxQRCodeBase, "/") + "/" + url.PathEscape(uuid)
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, imageURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://open.weixin.qq.com/connect/qrconnect")
	resp, err = c.http.Do(req)
	if err != nil {
		return nil, err
	}
	image, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	c.logf("qr image status=%d bytes=%d", resp.StatusCode, len(image))
	if resp.StatusCode != http.StatusOK || len(image) == 0 {
		return nil, fmt.Errorf("qq wx qr image http status %d", resp.StatusCode)
	}

	key := url.Values{}
	key.Set("type", "wx")
	key.Set("uuid", uuid)
	key.Set("state", state)
	return &music.LoginSession{
		Source:    music.SourceQQ,
		Key:       key.Encode(),
		QRImage:   image,
		URL:       pageURL,
		ExpiresAt: time.Now().Add(5 * time.Minute),
	}, nil
}

// checkWXLogin 长轮询微信扫码状态，405 时用 code 换取 Cookie。
// 该接口约 15 秒才返回一次，必须串行轮询，否则旧结果会覆盖新结果。
func (c *apiClient) checkWXLogin(ctx context.Context, key string) (*music.LoginResult, error) {
	values, err := url.ParseQuery(key)
	if err != nil {
		return nil, err
	}
	uuid := strings.TrimSpace(values.Get("uuid"))
	if uuid == "" {
		return nil, fmt.Errorf("qq wx login session missing uuid")
	}

	params := url.Values{}
	params.Set("uuid", uuid)
	params.Set("_", strconv.FormatInt(time.Now().UnixMilli(), 10))
	url := c.wxCheckURL + "?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://open.weixin.qq.com/connect/qrconnect")
	client := c.checkClient
	if client == nil {
		client = c.http
	}
	c.logf("poll start uuid=%s url=%s", uuid, url)
	resp, err := client.Do(req)
	if err != nil {
		c.logf("poll error uuid=%s err=%v", uuid, err)
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	c.logf("poll response status=%d body=%s", resp.StatusCode, truncate(string(body), 300))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("qq wx check http status %d", resp.StatusCode)
	}

	result := &music.LoginResult{}
	codeMatch := wxErrCodePattern.FindStringSubmatch(string(body))
	if len(codeMatch) < 2 {
		return nil, fmt.Errorf("qq wx check response missing errcode: %s", truncate(string(body), 300))
	}
	c.logf("poll code=%s", codeMatch[1])
	switch codeMatch[1] {
	case "405":
		codeMatch := wxCodePattern.FindStringSubmatch(string(body))
		if len(codeMatch) < 2 || codeMatch[1] == "" {
			result.Status = music.LoginFailed
			result.Message = "微信授权 code 缺失"
			return result, nil
		}
		c.logf("wx auth code len=%d, exchanging", len(codeMatch[1]))
		cookie, err := c.exchangeWXCode(ctx, values.Get("state"), codeMatch[1])
		if err != nil {
			c.logf("exchange error=%v", err)
			result.Status = music.LoginFailed
			result.Message = err.Error()
			return result, nil
		}
		c.logf("exchange ok cookie_len=%d", len(cookie))
		result.Status = music.LoginSuccess
		result.Cookie = cookie
	case "402":
		result.Status, result.Message = music.LoginExpired, "二维码已过期"
	case "404":
		result.Status, result.Message = music.LoginScanned, "已扫码，请在微信中确认"
	case "408":
		result.Status, result.Message = music.LoginWaiting, "等待扫码"
	default:
		result.Status, result.Message = music.LoginFailed, "微信登录失败: "+codeMatch[1]
	}
	return result, nil
}

// exchangeWXCode 用微信授权码换取 QQ 音乐 Cookie（qm_keyst/uin/openid 等）。
func (c *apiClient) exchangeWXCode(ctx context.Context, state, wxCode string) (string, error) {
	payload := map[string]any{
		"comm": map[string]any{
			"tmeAppID":     "qqmusic",
			"tmeLoginType": 1,
			"g_tk":         5381,
			"platform":     "yqq",
			"ct":           24,
			"cv":           0,
		},
		"req": map[string]any{
			"module": "music.login.LoginServer",
			"method": "Login",
			"param": map[string]string{
				"strAppid": wxAppID,
				"code":     wxCode,
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cgiURL, strings.NewReader(string(body)))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", wxRedirectURI)
	req.Header.Set("Origin", "https://y.qq.com")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	raw, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("qq wx exchange http status %d", resp.StatusCode)
	}

	var parsed struct {
		Code int `json:"code"`
		Req  struct {
			Code int                    `json:"code"`
			Data map[string]interface{} `json:"data"`
		} `json:"req"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("decode qq wx exchange response: %w", err)
	}
	if parsed.Code != 0 || parsed.Req.Code != 0 {
		return "", fmt.Errorf("qq wx exchange api code %d/%d", parsed.Code, parsed.Req.Code)
	}

	cookies := map[string]string{}
	for _, c := range resp.Cookies() {
		if strings.TrimSpace(c.Name) != "" && strings.TrimSpace(c.Value) != "" {
			cookies[c.Name] = c.Value
		}
	}
	data := parsed.Req.Data
	setFirst(cookies, "musicid", data, "musicid", "musicId", "userid", "user_id", "uin")
	key := firstString(data, "musickey", "music_key", "qqmusic_key", "qm_keyst", "strMusicKey")
	if key != "" {
		cookies["qm_keyst"] = key
		cookies["qqmusic_key"] = key
		cookies["musickey"] = key
	}
	setFirst(cookies, "refresh_key", data, "refresh_key", "refreshKey")
	setFirst(cookies, "refresh_token", data, "refresh_token", "refreshToken")
	setFirst(cookies, "openid", data, "openid", "openId", "wxopenid", "strOpenid")
	if cookies["uin"] == "" {
		cookies["uin"] = cookies["musicid"]
	}
	if cookies["qm_keyst"] == "" {
		return "", fmt.Errorf("qq wx exchange missing qm_keyst")
	}
	if state != "" {
		cookies["state"] = state
	}
	return joinCookies(cookies), nil
}

// parseWXUUID 从二维码页面 HTML 里提取登录用的 uuid。
func parseWXUUID(raw string) string {
	m := wxUUIDPattern.FindStringSubmatch(raw)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

// truncate 按字节截断日志文本，并去掉换行，避免刷屏。
func truncate(raw string, max int) string {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), "\n", " ")
	if len(raw) <= max {
		return raw
	}
	return raw[:max] + "..."
}

// firstString 从 map 里按候选键取第一个非零字符串值（兼容数字/字符串两种 JSON 类型）。
func firstString(data map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		switch v := data[key].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case float64:
			if v > 0 {
				return strconv.FormatInt(int64(v), 10)
			}
		case json.Number:
			if s := v.String(); s != "" && s != "0" {
				return s
			}
		}
	}
	return ""
}

// setFirst 是 firstString 的写入版：取到值就写进目标 map。
func setFirst(target map[string]string, name string, data map[string]interface{}, keys ...string) {
	if v := firstString(data, keys...); v != "" {
		target[name] = v
	}
}

// joinCookies 把 Cookie map 拼回标准 Cookie 头字符串（按键排序，保证稳定）。
func joinCookies(cookies map[string]string) string {
	keys := make([]string, 0, len(cookies))
	for k, v := range cookies {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+cookies[k])
	}
	return strings.Join(parts, "; ")
}

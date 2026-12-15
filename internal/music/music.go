// Package music 定义整套播放器与平台之间的抽象契约。
// 每个音乐平台都实现成 Provider，UI 只依赖这些接口，不直接接触任何平台 SDK。
package music

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Source 标识一个音乐平台。新增平台只需要加一个常量 + 一个 Provider 实现，
// 应用层代码不用改动。
type Source string

const (
	SourceQQ    Source = "qq"
	SourceKuwo  Source = "kuwo"
	SourceLocal Source = "local"
)

// String 返回平台标识字符串，便于日志与文件名使用。
func (s Source) String() string { return string(s) }

// SearchType 表示用户想搜的是歌曲、歌单还是专辑。
type SearchType string

const (
	SearchSongs    SearchType = "song"
	SearchPlaylist SearchType = "playlist"
	SearchAlbum    SearchType = "album"
)

// Quality 是跨平台统一的音质档位，各 Provider 自行映射到自己平台的码率。
type Quality string

const (
	QualityAuto     Quality = "auto"
	QualityStandard Quality = "standard"
	QualityHigher   Quality = "higher"
	QualityHigh     Quality = "high"
	QualityLossless Quality = "lossless"
	QualityHiRes    Quality = "hires"
)

// AudioStream 描述一次实际解析到的音频流：地址 + 实际音质。
// 各平台对音质的营销叫法差别很大（QQ 的 SQ/HQ、酷我的无损/Hi-Res），
// 界面只呈现统一的三档（见 Badge），平台细节交给日志。
type AudioStream struct {
	URL      string  // 可播放地址
	Tier     Quality // 实际拿到的档位（可能低于请求档位：非会员会自然降级）
	Bitrate  int     // 平台声明的码率（kbps），0 表示未知
	Lossless bool    // 是否无损（flac/wav/ape 等）
	Format   string  // mp3 / flac / m4a / ogg / wav …
}

// HQBitrateThreshold 是「高码率」的下界（kbps）。
// 192 是常见的分水岭：128/96 属于普通码率，192 及以上（含 OGG）算高码率。
const HQBitrateThreshold = 192

// Badge 返回统一的三档音质标识，全平台共用同一套措辞：
//   - "SQ"：无损
//   - "HQ"：高码率（≥ HQBitrateThreshold）
//   - ""：普通码率，界面不显示
func (a *AudioStream) Badge() string {
	if a == nil {
		return ""
	}
	if a.Lossless {
		return "SQ"
	}
	if a.Bitrate >= HQBitrateThreshold {
		return "HQ"
	}
	return ""
}

// StreamProvider 是可选能力：能报告「实际解析到什么音质」的平台实现它。
// UI 通过类型断言调用，未实现的平台退回 AudioURL，只显示歌名不带音质。
type StreamProvider interface {
	AudioStream(ctx context.Context, song Song, quality Quality) (*AudioStream, error)
}

// Song 是队列、播放器与歌词面板共用的统一歌曲模型。
type Song struct {
	ID       string            // 平台内唯一 ID（QQ 是 songmid，酷我是 rid）
	Source   Source            // 所属平台
	Title    string            // 歌名
	Artist   string            // 歌手（多位用顿号连接）
	Album    string            // 专辑名
	Duration time.Duration     // 时长
	CoverURL string            // 封面地址，可能为空
	IsVIP    bool              // 平台是否标记为付费/会员专享（仅用于提示，不阻止播放）
	Extra    map[string]string // 平台私有字段（songmid / media_mid / rid 等）
}

// Key 返回全平台唯一的歌曲键（平台:ID），队列、缓存、歌词都以它为主键。
func (s Song) Key() string {
	return fmt.Sprintf("%s:%s", s.Source, s.ID)
}

// ArtistLine 生成「歌手 / 专辑」这一行展示文本，缺字段时自动降级。
func (s Song) ArtistLine() string {
	parts := make([]string, 0, 2)
	if s.Artist != "" {
		parts = append(parts, s.Artist)
	}
	if s.Album != "" && s.Album != s.Artist {
		parts = append(parts, s.Album)
	}
	if len(parts) == 0 {
		return "未知歌手"
	}
	return strings.Join(parts, " / ")
}

// FormatDuration 把时长格式化成 mm:ss，未知时长显示 --:--。
func FormatDuration(d time.Duration) string {
	if d <= 0 {
		return "--:--"
	}
	total := int(d.Seconds())
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}

// Playlist 是统一后的歌单/专辑模型。
type Playlist struct {
	ID          string
	Source      Source
	Name        string
	CoverURL    string
	Creator     string
	Description string
	TrackCount  int
	Link        string
}

// LyricLine 是一行带时间戳的歌词。
// 当平台返回双语歌词时，Translation 保存同一时间戳下的第二行（即译文）。
type LyricLine struct {
	At          time.Duration
	Text        string
	Translation string
}

// Lyrics 是一份带时间戳的歌词表。
type Lyrics struct {
	Lines []LyricLine
	// Origin describes where the sheet came from ("自动匹配" or the picked
	// 的来源（「自动匹配」或用户选中的标题），界面据此显示当前用的是哪一份。
	// Origin 记录歌词来源（「自动匹配」或用户选中的歌词标题），界面据此显示当前用的是哪一份。
	Origin string
	// Raw 保留原始 LRC 文本，便于直接写入本地缓存，下次启动无需联网。
	Raw            string
	RawTranslation string
}

// LyricCandidate 是歌词搜索返回的一条候选。ID 是平台侧的句柄，
// 用它才能取到带时间戳的正式歌词。
type LyricCandidate struct {
	ID      string
	Title   string
	Artist  string
	Album   string
	Preview string
}

// Ranking 是榜单目录里的一项（如「热歌榜」「飙升榜」）。
type Ranking struct {
	ID          string
	Name        string
	Description string
	TrackCount  int
}

// RankProvider 是可选能力：提供平台榜单目录与榜单内歌曲。
// UI 用类型断言调用，未实现的平台（如本地音乐）不会显示入口。
type RankProvider interface {
	Rankings(ctx context.Context) ([]Ranking, error)
	RankingSongs(ctx context.Context, id string) ([]Song, error)
}

// LyricProvider 是可选能力：支持歌词搜索与手动指定歌词的平台实现它。
// UI 通过类型断言调用，不支持的平台自动降级。
type LyricProvider interface {
	SearchLyrics(ctx context.Context, keyword string) ([]LyricCandidate, error)
	LyricsFor(ctx context.Context, cand LyricCandidate) (*Lyrics, error)
}

// IndexAt 返回时间 t 对应的歌词行下标；t 早于第一行时返回 -1。
func (l *Lyrics) IndexAt(t time.Duration) int {
	if l == nil || len(l.Lines) == 0 {
		return -1
	}
	idx := -1
	for i, line := range l.Lines {
		if line.At <= t {
			idx = i
			continue
		}
		break
	}
	return idx
}

// LoginStatus 描述扫码登录的生命周期，各平台共用。
type LoginStatus string

const (
	LoginWaiting LoginStatus = "waiting"
	LoginScanned LoginStatus = "scanned"
	LoginSuccess LoginStatus = "success"
	LoginExpired LoginStatus = "expired"
	LoginFailed  LoginStatus = "failed"
)

// LoginSession 保存展示二维码与轮询状态所需的全部信息。
type LoginSession struct {
	Source    Source
	Key       string
	QRImage   []byte
	URL       string
	ExpiresAt time.Time
}

// LoginResult 是一次扫码轮询的结果。
type LoginResult struct {
	Status  LoginStatus
	Message string
	Cookie  string
}

// Provider 是完整的平台契约。新增平台 = 实现本接口 + 在注册表里登记，
// UI 层不需要任何改动。
type Provider interface {
	Source() Source
	Name() string

	Search(ctx context.Context, query string, typ SearchType, limit int) ([]Song, error)
	PlaylistSongs(ctx context.Context, id string) ([]Song, error)
	UserPlaylists(ctx context.Context) ([]Playlist, error)
	Lyrics(ctx context.Context, song Song) (*Lyrics, error)
	AudioURL(ctx context.Context, song Song, quality Quality) (string, error)

	IsLoggedIn(ctx context.Context) (bool, error)
	CreateLogin(ctx context.Context) (*LoginSession, error)
	CheckLogin(ctx context.Context, session *LoginSession) (*LoginResult, error)
	Logout(ctx context.Context) error
}

// ErrUnsupported 表示该平台暂未实现这项能力（如歌单、扫码登录）。
var ErrUnsupported = fmt.Errorf("provider capability not supported")

// ErrVIPRequired 表示该曲目需要付费订阅或单独购买。
var ErrVIPRequired = fmt.Errorf("该歌曲需要 VIP 或付费购买")

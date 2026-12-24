// Package app 把平台注册表、mpv 播放器与 Bubble Tea 界面组装成一个可运行的应用。
package app

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"music-tui/internal/config"
	"music-tui/internal/control"
	"music-tui/internal/cover"
	"music-tui/internal/debug"
	liblyric "music-tui/internal/lyric"
	"music-tui/internal/mcpserver"
	"music-tui/internal/music"
	musickuwo "music-tui/internal/music/kuwo"
	locallib "music-tui/internal/music/local"
	musicqq "music-tui/internal/music/qq"
	"music-tui/internal/player"
	usersettings "music-tui/internal/settings"
	"music-tui/internal/ui"
	"music-tui/internal/wave"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// focusArea 表示键盘焦点落在哪个区域。
type focusArea int

const (
	focusSearch focusArea = iota
	focusQueue
	focusLyrics
)

// Model 是 Bubble Tea 的根模型，持有界面状态、队列、当前曲目与所有异步消息的处理逻辑。
type Model struct {
	// —— 平台与运行时 ——
	registry  *music.Registry                 // 所有已注册平台的注册表
	provider  music.Provider                  // 当前正在使用的平台实现
	source    music.Source                    // 当前平台标识（qq / kuwo）
	providers map[music.Source]music.Provider // 按标识索引的平台实现，切换时用
	player    *player.Player                  // mpv 播放器（IPC 控制）
	paths     config.Paths                    // 本地目录与文件路径
	prog      *tea.Program                    // Bubble Tea 程序句柄，用于从 goroutine 发送事件

	// —— 终端尺寸 ——
	width  int // 终端列数
	height int // 终端行数

	// —— 搜索框与搜索结果 ——
	search        textinput.Model // 搜索输入框
	searchFocused bool            // 光标是否在搜索框内
	searchOpen    bool            // 搜索结果弹窗是否打开
	searchLoading bool            // 搜索请求是否在途
	searchResults []music.Song    // 当前搜索结果
	searchCursor  int             // 结果列表光标
	searchQuery   string          // 当前结果对应的关键词
	searchErr     string          // 搜索错误信息

	// —— 榜单（两级浮层：目录 + 歌曲）——
	rankOpen         bool            // 榜单目录浮层
	rankings         []music.Ranking // 榜单目录
	rankCursor       int             // 目录光标
	rankLoading      bool            // 目录请求在途
	rankErr          string          // 目录错误
	rankSongsOpen    bool            // 榜单歌曲浮层
	rankSongs        []music.Song    // 当前榜单歌曲
	rankSongCursor   int             // 歌曲光标
	rankSongsLoading bool            // 歌曲请求在途
	currentRanking   *music.Ranking  // 当前榜单

	// —— 队列 ——
	queue       []music.Song // 当前平台的播放队列
	queueCursor int          // 队列光标位置
	focus       focusArea    // 焦点区域：搜索框 / 队列 / 歌词
	lyricScroll int          // 歌词在自动滚动基础上的手动偏移

	// —— 持久化 ——
	queueStore    *config.QueueStore // 当前平台的队列存档
	lyricBook     *config.LyricBook  // 按歌曲缓存的歌词
	coverStore    *config.BlobStore  // 封面字节缓存
	waveStore     *config.BlobStore  // 波形包络缓存
	queueDirty    bool               // 队列有改动、等待去抖落盘
	currentLoaded bool               // 当前曲目的音频是否已加载（恢复的曲目为 false）

	// —— 当前播放 ——
	current  *music.Song   // 正在播放/选中的曲目
	lyrics   *music.Lyrics // 当前曲目的歌词
	lyricErr string        // 歌词加载失败原因

	// —— 当前音频音质 ——
	stream       *music.AudioStream // 平台解析出的音质信息（可能为 nil）
	streamKbps   int                // mpv 实测码率，补充平台未声明的部分
	streamProbed string             // 已经实测过的曲目 key，避免重复查询
	playing      bool               // 是否正在播放（用于切换暂停图标与 tick 频率）
	position     time.Duration      // 播放位置
	duration     time.Duration      // 总时长
	volume       int                // 音量 0~100
	shuffle      bool               // 随机播放开关
	status       string             // 底栏那行状态提示
	mcpURL       string             // 内置 MCP HTTP 端点地址，空表示未启用

	// —— 封面 ——
	coverArt     []string // 已渲染好的 ANSI 封面行（半块或 kitty 占位符）
	coverData    []byte   // 封面原始字节（窗口变化时据此重新渲染）
	kittyEnabled bool     // 终端支持 kitty Unicode placeholder 时走真图片路径
	kittyHint    string   // tmux passthrough 的处理结果，展示在顶部状态栏
	coverArtSize [2]int   // 当前封面网格尺寸（列、行）
	coverFor     string   // coverArt 对应的歌曲键

	// —— 示波器 ——
	waveFrames []float64 // 整曲 RMS 包络（25 帧/秒）
	waveRate   int       // 包络帧率
	waveFor    string    // waveFrames 对应的歌曲键

	// —— 歌词搜索 ——
	lyricSearchOpen    bool                   // 弹窗是否打开
	lyricSearchInput   textinput.Model        // 关键词输入框
	lyricSearchQuery   string                 // 当前结果对应的关键词
	lyricSearchResults []music.LyricCandidate // 候选歌词
	lyricSearchCursor  int                    // 候选光标
	lyricSearchLoading bool                   // 搜索请求是否在途
	lyricSearchErr     string                 // 搜索错误信息
	lyricPicking       bool                   // 正在加载选中的歌词

	// —— 平台选择 ——
	platformOpen   bool // 平台选择弹窗是否打开
	platformCursor int  // 平台光标

	// —— 本地音乐 ——
	localDir           string   // 当前音乐库根目录（为空表示还没选过）
	localPickerOpen    bool     // 目录选择器是否打开
	localPickerDir     string   // 选择器当前所在目录
	localPickerEntries []string // 当前目录下的子目录
	localPickerCursor  int      // 目录光标
	localPickerErr     string   // 读取目录失败的原因
	scanning           bool     // 是否正在扫描
	scanScanned        int      // 已扫描文件数
	scanTotal          int      // 待扫描文件总数
	scanCurrent        string   // 当前正在解析的文件名

	// —— 登录 ——
	loginSession *music.LoginSession // 扫码会话（含二维码与过期时间）
	loginOpen    bool                // 登录浮层是否打开
	loginQR      string              // 渲染好的二维码字符块
	loginStatus  string              // 登录状态文案
	loginPolls   int                 // 已发起的轮询次数（调试用）
	loginPolling bool                // 是否有轮询在途（保证串行）

	// —— 调试与帮助 ——
	debugLog  *debug.Logger // 调试日志
	debugOpen bool          // 日志浮层是否打开
	helpOpen  bool          // 帮助浮层是否打开
	ticks     int           // tick 计数，用于去抖与轮询节流
}

// searchMsg 携带一次歌曲搜索的结果。
type searchMsg struct {
	query string
	songs []music.Song
	err   error
}

// lyricsMsg 携带某首歌的歌词拉取结果。
type lyricsMsg struct {
	key    string
	lyrics *music.Lyrics
	err    error
}

// rankingsMsg 携带榜单目录的异步加载结果。
type rankingsMsg struct {
	rankings []music.Ranking
	err      error
}

// rankingSongsMsg 携带某个榜单的歌曲列表，id 用于丢弃过期响应。
type rankingSongsMsg struct {
	id    string
	songs []music.Song
	err   error
}

// audioMsg 携带音频地址解析结果（key 用于丢弃过期的响应）。
type audioMsg struct {
	key    string
	url    string
	stream *music.AudioStream // 平台解析出的音质，未实现 StreamProvider 时为 nil
	err    error
}

// loginCreatedMsg 携带扫码会话创建结果。
type loginCreatedMsg struct {
	session *music.LoginSession
	err     error
}

// loginCheckedMsg 携带一次扫码轮询的结果。
type loginCheckedMsg struct {
	result *music.LoginResult
	err    error
}

// scanProgressMsg 是本地目录扫描的进度快照。
type scanProgressMsg struct {
	scanned int
	total   int
	current string
}

// scanDoneMsg 表示本地目录扫描结束。
type scanDoneMsg struct {
	dir   string
	songs []music.Song
	err   error
}

// tickMsg 是定时刷新信号，驱动进度、示波器与轮询。
type tickMsg struct{ t time.Time }

// mpvEventMsg 把 mpv 的 IPC 事件包装成 tea.Msg。
type mpvEventMsg struct{ event player.Event }

// coverMsg 携带封面原始字节，渲染交给 Model 按当前尺寸完成。
type coverMsg struct {
	key  string
	data []byte
	err  error
}

// waveMsg 携带整曲波形包络（帧率 + 数据）。
type waveMsg struct {
	key    string
	frames []float64
	rate   int
	err    error
}

// lyricSearchMsg 携带歌词搜索的候选列表。
type lyricSearchMsg struct {
	query string
	cands []music.LyricCandidate
	err   error
}

// lyricPickedMsg 携带用户选中的那份歌词。
type lyricPickedMsg struct {
	song   string
	lyrics *music.Lyrics
	err    error
}

// Run 是应用入口：解析本地路径、加载 Cookie、初始化日志、注册所有音乐平台、
// 启动 mpv，然后进入 Bubble Tea 主循环，退出时落盘队列与偏好设置。
func Run() error {
	// Windows 控制台默认不是 UTF-8，先切代码页再渲染界面。
	enableUTF8Console()

	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	store, err := config.NewCookieStore(paths.CookieFile)
	if err != nil {
		return err
	}

	logger, err := debug.New(paths.DebugLogFile)
	if err != nil {
		return err
	}
	logger.Logf("app start, cookie=%s", paths.CookieFile)
	logger.Logf("terminal: TERM_PROGRAM=%s version=%s tmux=%s kitty-images=%v",
		os.Getenv("TERM_PROGRAM"), os.Getenv("TERM_PROGRAM_VERSION"),
		os.Getenv("TMUX"), cover.KittySupported())

	qqProvider := musicqq.New(store)
	qqProvider.SetLogger(func(line string) { logger.Logf("%s", line) })
	kuwoProvider := musickuwo.New(store)
	kuwoProvider.SetLogger(func(line string) { logger.Logf("%s", line) })
	localProvider := locallib.New()
	registry := music.NewRegistry()
	if err := registry.Register(qqProvider); err != nil {
		return err
	}
	if err := registry.Register(kuwoProvider); err != nil {
		return err
	}
	if err := registry.Register(localProvider); err != nil {
		return err
	}

	// 首次运行时在用户级路径放一份带注释的配置模板，
	// 让用户一眼看到有哪些可配置项（已存在的文件不会被覆盖）。
	if path, err := usersettings.WriteUserTemplate(); err == nil {
		logger.Logf("config file: %s", path)
	}

	// 读取用户可编辑的配置文件（系统级 → 用户级 → 环境变量）。
	cfg, _, err := usersettings.Load()
	if err != nil {
		logger.Logf("config load failed, using defaults: %v", err)
		cfg = usersettings.Defaults()
	}
	logger.Logf("config: mcp=%v port=%d host=%s", cfg.IsMCPEnabled(), cfg.MCPPort, cfg.MCPHost)

	// 当前平台取上次退出时保存的选择；若该平台已不存在则回退到第一个注册的平台。
	settings := config.LoadSettings(paths.SettingsFile)
	active, ok := registry.Get(music.Source(settings.Source))
	if !ok {
		active, _ = registry.Default()
	}
	if active == nil {
		return fmt.Errorf("no music provider available")
	}

	loggedIn, _ := active.IsLoggedIn(context.Background())
	status := active.Name() + " · 未登录，按 L 登录"
	if loggedIn {
		status = active.Name() + " · 已登录"
	}

	p, err := player.Start(paths.MPVEndpoint, paths.MPVLogFile)
	if err != nil {
		return err
	}

	providers := make(map[music.Source]music.Provider)
	for _, candidate := range registry.All() {
		providers[candidate.Source()] = candidate
	}

	kittyEnabled := cover.KittySupported()
	kittyHint := cover.KittyHint()

	m := &Model{
		registry:         registry,
		provider:         active,
		source:           active.Source(),
		providers:        providers,
		player:           p,
		paths:            paths,
		kittyEnabled:     kittyEnabled,
		kittyHint:        kittyHint,
		search:           textinput.New(),
		lyricSearchInput: textinput.New(),
		searchFocused:    true,
		focus:            focusSearch,
		volume:           80,
		status:           status,
		debugLog:         logger,
		queueStore:       config.NewQueueStore(paths.QueueAllFile),
		lyricBook:        config.NewLyricBook(paths.LyricDir),
		coverStore:       &config.BlobStore{Dir: paths.CoverDir},
		waveStore:        &config.BlobStore{Dir: paths.WaveDir},
	}
	m.search.Placeholder = "搜索歌曲、歌手或粘贴分享链接"
	m.search.Prompt = ""
	m.search.CharLimit = 200
	m.lyricSearchInput.Placeholder = "歌名 歌手"
	m.lyricSearchInput.Prompt = "  "
	m.lyricSearchInput.CharLimit = 120
	m.lyricSearchInput.Width = 46
	m.restoreQueue()
	m.syncLocalLibrary()

	// 提示必须在 NewProgram 之前写入：Bubble Tea 拿到的是 model 的副本。
	if kittyHint != "" {
		m.status = kittyHint
	}

	prog := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	m.prog = prog

	// 控制端点只做运行时控制；启动失败不影响 TUI 本身。
	endpoint := control.Endpoint(paths.Dir)
	if cfg.ControlSocket != "" {
		endpoint = cfg.ControlSocket
	}
	if closer, err := m.startControl(endpoint, prog); err != nil {
		logger.Logf("control endpoint disabled: %v", err)
	} else {
		defer closer.Close()
		logger.Logf("control endpoint: %s", endpoint)
	}

	// 内置 MCP HTTP server：AI 客户端填一个 URL 就能控制播放器，
	// 不需要额外跑 mcp 进程。启动失败只提示，不影响 TUI。
	if cfg.IsMCPEnabled() {
		closer, err := m.startMCP(cfg, prog)
		if err != nil {
			logger.Logf("mcp endpoint disabled: %v", err)
			m.status = "MCP 端点启动失败: " + err.Error()
		} else {
			defer closer.Close()
			if hs, ok := closer.(*mcpserver.HTTPServer); ok {
				url := mcpEndpointURL(hs.Addr())
				m.mcpURL = url
				logger.Logf("mcp endpoint: %s", url)
				rememberMCPEndpoint(portFromAddr(hs.Addr()))
			}
		}
	}

	go func() {
		for ev := range p.Events() {
			prog.Send(mpvEventMsg{event: ev})
		}
	}()

	_, err = prog.Run()

	// 终端图片不随进程自动消失，显式删除避免退出后留下残影。
	if kittyEnabled {
		seq := cover.KittyDelete()
		if cover.KittyNeedsTmuxWrap() {
			seq = cover.WrapTmux(seq)
		}
		_, _ = os.Stdout.Write([]byte(seq))
	}

	m.flushQueue()
	m.saveSettings()
	_ = p.Close()
	return err
}

// Init 由 Bubble Tea 调用，返回首个 tick 命令，驱动进度刷新与登录轮询。
func (m *Model) Init() tea.Cmd {
	return m.tickCmd()
}

// Update 是消息分发中心：窗口尺寸、定时 tick、搜索结果、歌词、封面、波形、
// 登录轮询结果以及键盘输入都在这里被路由到对应的处理逻辑。
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	// 终端尺寸变化：记录新尺寸，并让封面按新网格重新渲染。
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.search.Width = maxInt(10, minInt(60, m.width-24))
		m.renderCover()
		return m, nil

	// 本地目录扫描进度：更新进度条数据。
	case scanProgressMsg:
		m.scanning = true
		m.scanScanned = msg.scanned
		m.scanTotal = msg.total
		m.scanCurrent = msg.current
		return m, nil

	// 本地目录扫描完成：写入索引、替换队列并落盘。
	case scanDoneMsg:
		m.scanning = false
		if msg.err != nil {
			m.status = "扫描失败: " + msg.err.Error()
			return m, nil
		}
		if lp := m.local(); lp != nil {
			lp.SetLibrary(msg.dir, msg.songs)
		}
		m.localDir = msg.dir
		m.queue = msg.songs
		m.queueCursor = 0
		m.current = nil
		m.currentLoaded = false
		m.lyrics = nil
		m.coverArt = nil
		m.coverData = nil
		m.waveFrames = nil
		m.stream = nil
		m.streamKbps = 0
		m.streamProbed = ""
		m.position = 0
		m.duration = 0
		m.markQueueDirty()
		m.flushQueue()
		m.saveSettings()
		m.status = fmt.Sprintf("本地音乐 · 已扫描 %d 首", len(msg.songs))
		return m, nil

	// 定时 tick：刷新播放进度、去抖落盘队列、驱动扫码轮询。
	case tickMsg:
		m.ticks++
		if m.player != nil {
			pos, dur := m.player.Position()
			m.position = time.Duration(pos * float64(time.Second))
			if dur > 0 {
				m.duration = time.Duration(dur * float64(time.Second))
			}
		}
		// 队列写入做去抖：每 4 个 tick 落盘一次，避免长按 j/k 时反复写磁盘。
		if m.queueDirty && m.ticks%4 == 0 {
			m.flushQueue()
		}
		// 平台没声明码率的（本地文件、酷我旧接口）用 mpv 实测补全。
		// 每 4 个 tick 试一次，拿到就停，避免每帧都查 IPC。
		if m.player != nil && m.currentLoaded && m.current != nil &&
			m.streamProbed != m.current.Key() && m.ticks%4 == 0 {
			if kbps, _, ok := m.player.AudioInfo(); ok {
				m.streamKbps = kbps
				m.streamProbed = m.current.Key()
			}
		}
		// 微信扫码状态是长轮询（约 15 秒才返回）。同一时刻只允许一个请求在途，
		// 否则旧的「等待扫码」响应会覆盖新的「登录成功」响应。
		if m.loginOpen && !m.loginPolling && m.loginSession != nil && m.ticks%4 == 0 {
			m.loginPolling = true
			m.loginPolls++
			m.debugLog.Logf("login poll #%d scheduled", m.loginPolls)
			return m, tea.Batch(m.tickCmd(), m.checkLoginCmd())
		}
		return m, m.tickCmd()

	// 外部控制请求：搜索/播放走异步，状态与控制立即处理。
	case controlRequestMsg:
		if msg.req.Action == control.ActionSearch || msg.req.Action == control.ActionPlay {
			return m, m.searchControlCmd(msg)
		}
		resp, cmd := m.handleImmediateControl(msg.req)
		msg.reply <- resp
		return m, cmd

	// 异步控制处理完成：play 需要入队并切歌，然后写回执。
	case controlDoneMsg:
		var next tea.Cmd
		if len(msg.playSongs) > 0 {
			before := len(m.queue)
			next = m.enqueueAndPlay(msg.playSongs)
			msg.resp.Queued = len(m.queue) - before
			if m.current != nil {
				match := control.NewMatch(*m.current)
				msg.resp.Playing = &match
			}
		}
		msg.reply <- msg.resp
		return m, next

	// 榜单目录加载完成。
	case rankingsMsg:
		m.rankLoading = false
		if msg.err != nil {
			m.rankErr = msg.err.Error()
			m.status = "榜单加载失败: " + msg.err.Error()
			return m, nil
		}
		m.rankings = msg.rankings
		m.rankCursor = 0
		m.rankErr = ""
		m.status = fmt.Sprintf("已加载 %d 个榜单", len(m.rankings))
		return m, nil

	// 榜单歌曲加载完成；切了榜单的旧响应直接丢弃。
	case rankingSongsMsg:
		m.rankSongsLoading = false
		if m.currentRanking == nil || m.currentRanking.ID != msg.id {
			return m, nil
		}
		if msg.err != nil {
			m.status = "榜单歌曲加载失败: " + msg.err.Error()
			return m, nil
		}
		m.rankSongs = msg.songs
		m.rankSongCursor = 0
		m.status = fmt.Sprintf("%s · %d 首", m.currentRanking.Name, len(m.rankSongs))
		return m, nil

	// 歌曲搜索结果返回。
	case searchMsg:
		m.searchLoading = false
		if msg.query != m.searchQuery {
			return m, nil
		}
		m.searchErr = ""
		if msg.err != nil {
			m.searchErr = msg.err.Error()
			m.status = "搜索失败: " + msg.err.Error()
			return m, nil
		}
		m.searchResults = msg.songs
		m.searchCursor = 0
		m.searchOpen = len(msg.songs) > 0
		m.status = fmt.Sprintf("找到 %d 首歌曲，Enter 加入队列", len(msg.songs))
		return m, nil

	// 歌词拉取结果返回：成功则使用并写入本地缓存。
	case lyricsMsg:
		if m.current == nil || msg.key != m.current.Key() {
			return m, nil
		}
		if msg.err == nil && msg.lyrics != nil {
			m.lyrics = msg.lyrics
			m.persistLyric(msg.lyrics, false)
			return m, nil
		}
		if msg.err != nil {
			m.lyricErr = msg.err.Error()
			m.debugLog.Logf("lyrics error=%v", msg.err)
		}
		return m, nil

	// 封面字节返回：缓存原始图片并渲染成 ANSI 块。
	case coverMsg:
		if m.current == nil || msg.key != m.current.Key() {
			return m, nil
		}
		if msg.err == nil && len(msg.data) > 0 {
			m.coverData = msg.data
			m.coverFor = msg.key
			m.renderCover()
		}
		return m, nil

	// 波形包络返回：供示波器按播放位置取窗口。
	case waveMsg:
		if m.current == nil || msg.key != m.current.Key() {
			return m, nil
		}
		if msg.err == nil {
			m.waveFrames = msg.frames
			m.waveRate = msg.rate
			m.waveFor = msg.key
		} else {
			m.debugLog.Logf("wave error=%v", msg.err)
		}
		return m, nil

	// 歌词候选搜索返回。
	case lyricSearchMsg:
		if msg.query != m.lyricSearchQuery {
			return m, nil
		}
		m.lyricSearchLoading = false
		if msg.err != nil {
			m.lyricSearchErr = msg.err.Error()
			return m, nil
		}
		m.lyricSearchErr = ""
		m.lyricSearchResults = msg.cands
		m.lyricSearchCursor = 0
		m.status = fmt.Sprintf("找到 %d 份歌词，Enter 使用", len(msg.cands))
		return m, nil

	// 用户选中的那份歌词加载完成：应用并标记为手动选择。
	case lyricPickedMsg:
		m.lyricPicking = false
		if msg.err != nil {
			m.status = "歌词加载失败: " + msg.err.Error()
			return m, nil
		}
		if m.current == nil || msg.song != m.current.Key() {
			return m, nil
		}
		m.lyrics = msg.lyrics
		m.persistLyric(msg.lyrics, true)
		m.closeLyricSearch()
		m.status = "已切换歌词: " + msg.lyrics.Origin
		return m, nil

	// 音频地址解析完成：交给 mpv 加载，并触发波形生成。
	case audioMsg:
		if m.current == nil || msg.key != m.current.Key() {
			return m, nil
		}
		if msg.err != nil {
			m.currentLoaded = false
			if errors.Is(msg.err, music.ErrVIPRequired) {
				m.status = fmt.Sprintf("%s 需要 VIP 或付费购买 · 按 N 跳过", m.current.Title)
			} else {
				m.status = "播放失败: " + msg.err.Error()
			}
			return m, nil
		}
		if err := m.player.LoadURL(msg.url); err != nil {
			m.currentLoaded = false
			m.status = "mpv 加载失败: " + err.Error()
			return m, nil
		}
		m.currentLoaded = true
		m.stream = msg.stream
		m.streamKbps = 0
		m.streamProbed = ""
		_ = m.player.SetVolume(m.volume)
		if !m.playing {
			_ = m.player.SetPause(true)
		}
		// if badge := m.qualityBadge(); badge != "" {
		// 	m.status = "正在播放 · " + badge
		// } else {
		// 	m.status = "正在播放"
		// }
		m.status = "正在播放"
		if m.current != nil && m.waveFor != m.current.Key() {
			return m, m.waveCmd(*m.current, msg.url)
		}
		return m, nil

	// 扫码会话创建完成：渲染二维码。
	case loginCreatedMsg:
		m.loginPolling = false
		if msg.err != nil {
			m.status = "创建登录失败: " + msg.err.Error()
			m.debugLog.Logf("login create error=%v", msg.err)
			m.loginOpen = false
			return m, nil
		}
		m.loginSession = msg.session
		m.loginStatus = "等待扫码"
		m.debugLog.Logf("login session created, key=%s", msg.session.Key)
		qr, err := ui.RenderQR(msg.session.QRImage, 64)
		if err != nil {
			m.status = "二维码渲染失败: " + err.Error()
			m.loginOpen = false
			return m, nil
		}
		m.loginQR = qr
		return m, nil

	// 一次扫码轮询的结果：按状态更新界面或落盘 Cookie。
	case loginCheckedMsg:
		m.loginPolling = false
		if msg.err != nil {
			m.loginStatus = "轮询失败: " + msg.err.Error()
			m.debugLog.Logf("login poll error=%v", msg.err)
			return m, nil
		}
		if msg.result == nil {
			m.debugLog.Logf("login poll returned nil result")
			return m, nil
		}
		m.debugLog.Logf("login poll result status=%s message=%s", msg.result.Status, msg.result.Message)
		switch msg.result.Status {
		case music.LoginSuccess:
			m.loginOpen = false
			m.loginSession = nil
			m.status = "QQ 音乐登录成功"
		case music.LoginExpired:
			m.loginOpen = false
			m.loginSession = nil
			m.status = "二维码已过期，按 L 重试"
		case music.LoginFailed:
			m.loginStatus = "登录失败: " + msg.result.Message
		default:
			m.loginStatus = msg.result.Message
			if m.loginStatus == "" {
				m.loginStatus = string(msg.result.Status)
			}
		}
		return m, nil

	// mpv 事件：播放到结尾时自动切下一首。
	case mpvEventMsg:
		if msg.event.Name == "end-file" && msg.event.Raw["reason"] == "eof" {
			return m, m.nextCmd()
		}
		return m, nil

	// 键盘输入统一交给 handleKey 处理。
	case tea.KeyMsg:
		return m.handleKey(msg)
	}

	var cmd tea.Cmd
	m.search, cmd = m.search.Update(msg)
	return m, cmd
}

// handleKey 处理所有键盘输入，优先级从高到低为：
// 全局快捷键 → 帮助/平台/登录/歌词搜索/搜索弹窗 → 搜索框输入 → 播放与队列控制。
func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// Ctrl+C 是全局退出键，即使光标在搜索框里也生效。
	if key == "ctrl+c" {
		return m, tea.Quit
	}
	// Ctrl+D 在任何界面下都能开关调试日志浮层。
	if key == "ctrl+d" {
		m.debugOpen = !m.debugOpen
		return m, nil
	}

	// —— 帮助浮层：任意键关闭 ——
	if m.helpOpen {
		if key == "esc" || key == "?" {
			m.helpOpen = false
		}
		return m, nil
	}

	// —— 平台选择弹窗：上下选平台，Enter 进入并走该平台的登录步骤 ——
	if m.platformOpen {
		// —— 非输入态：播放控制、队列操作、平台与歌词入口 ——
		switch key {
		case "esc":
			m.platformOpen = false
			return m, nil
		case "up":
			m.movePlatform(-1)
			return m, nil
		case "down":
			m.movePlatform(1)
			return m, nil
		case "enter":
			list := m.platformList()
			if len(list) == 0 {
				m.platformOpen = false
				return m, nil
			}
			chosen := list[m.platformCursor]
			m.platformOpen = false
			if err := m.switchSource(chosen.Source()); err != nil {
				m.status = "切换失败: " + err.Error()
				return m, nil
			}
			if chosen.Source() == music.SourceLocal {
				// 本地平台没有账号，每次选择都打开目录选择器，并默认停在
				// 上次选过的目录：直接空格等于重扫，也可以换到别的目录。
				start := ""
				if lp := m.local(); lp != nil {
					start = lp.Dir()
				}
				if start == "" {
					start = m.localDir
				}
				m.openLocalPicker(start)
				m.saveSettings()
				return m, nil
			}
			if chosen.Source() == music.SourceQQ {
				if logged, _ := chosen.IsLoggedIn(context.Background()); logged {
					m.status = chosen.Name() + " · 已登录"
					m.saveSettings()
					return m, nil
				}
				return m, m.startLoginCmd()
			}
			// 无需账号的平台（如酷我）不显示二维码，改为展示一段说明。
			m.loginOpen = true
			m.loginSession = nil
			m.loginQR = ""
			m.loginStatus = chosen.Name() + " 无需登录，可直接搜索播放"
			m.saveSettings()
			return m, nil
		}
		return m, nil
	}

	// —— 目录选择器：上下移动、Enter 进入、Backspace 返回上级、空格选中当前目录 ——
	if m.localPickerOpen {
		switch key {
		case "esc":
			m.localPickerOpen = false
			return m, nil
		case "up":
			m.moveLocalCursor(-1)
			return m, nil
		case "down":
			m.moveLocalCursor(1)
			return m, nil
		case "backspace", "left", "h":
			parent := filepath.Dir(m.localPickerDir)
			if parent != m.localPickerDir {
				m.localPickerDir = parent
				m.loadLocalEntries()
			}
			return m, nil
		case "enter":
			if len(m.localPickerEntries) == 0 {
				// 没有子目录时，Enter 等同于选中当前目录。
				m.localPickerOpen = false
				return m, m.scanCmd(m.localPickerDir)
			}
			m.localPickerDir = m.localPickerEntries[m.localPickerCursor]
			m.loadLocalEntries()
			return m, nil
		case " ", "s", "S":
			dir := m.localPickerDir
			m.localPickerOpen = false
			return m, m.scanCmd(dir)
		}
		return m, nil
	}

	// —— 登录浮层：Esc 取消 ——
	if m.loginOpen {
		// —— 非输入态：播放控制、队列操作、平台与歌词入口 ——
		switch key {
		case "esc", "q", "ctrl+c":
			m.loginOpen = false
			m.loginSession = nil
		}
		return m, nil
	}

	// —— 歌词搜索弹窗：输入关键词、上下选候选、Enter 应用 ——
	if m.lyricSearchOpen {
		// —— 非输入态：播放控制、队列操作、平台与歌词入口 ——
		switch key {
		case "esc":
			m.closeLyricSearch()
			return m, nil
		case "up":
			m.moveLyricCursor(-1)
			return m, nil
		case "down":
			m.moveLyricCursor(1)
			return m, nil
		case "enter":
			query := strings.TrimSpace(m.lyricSearchInput.Value())
			if query == "" {
				m.status = "请输入歌词关键词"
				return m, nil
			}
			if query != m.lyricSearchQuery || len(m.lyricSearchResults) == 0 {
				m.lyricSearchQuery = query
				m.lyricSearchLoading = true
				m.lyricSearchErr = ""
				return m, m.lyricSearchCmd()
			}
			if m.lyricPicking {
				return m, nil
			}
			m.lyricPicking = true
			m.status = "加载歌词..."
			return m, m.lyricPickCmd(m.lyricSearchResults[m.lyricSearchCursor])
		}
		var cmd tea.Cmd
		m.lyricSearchInput, cmd = m.lyricSearchInput.Update(msg)
		return m, cmd
	}

	// —— 搜索结果弹窗：上下选歌，+/Enter 加入，- 移除，增删后保持弹窗打开 ——
	if m.searchOpen {
		switch key {
		case "esc":
			m.searchOpen = false
			return m, nil
		case "up", "k":
			m.moveSearch(-1)
			return m, nil
		case "down", "j":
			m.moveSearch(1)
			return m, nil
		case "enter", "+", "=":
			if len(m.searchResults) == 0 || m.searchCursor >= len(m.searchResults) {
				return m, nil
			}
			song := m.searchResults[m.searchCursor]
			if m.queueHasSong(song) {
				m.status = "已在队列中: " + song.Title
				return m, nil
			}
			m.queue = append(m.queue, song)
			m.markQueueDirty()
			m.status = "已加入队列: " + song.Title
			return m, nil
		case "-", "_":
			if len(m.searchResults) == 0 || m.searchCursor >= len(m.searchResults) {
				return m, nil
			}
			song := m.searchResults[m.searchCursor]
			m.removeQueueKey(song.Key())
			m.status = "已从队列移除: " + song.Title
			return m, nil
		case "a":
			added := 0
			for _, song := range m.searchResults {
				if m.queueHasSong(song) {
					continue
				}
				m.queue = append(m.queue, song)
				added++
			}
			if added > 0 {
				m.markQueueDirty()
			}
			m.status = fmt.Sprintf("已加入 %d 首歌曲", added)
			return m, nil
		}
	}

	// —— 榜单歌曲浮层：上下选歌，+ 加入，- 移除，a 全部加入 ——
	if m.rankSongsOpen {
		switch key {
		case "esc":
			m.rankSongsOpen = false
			m.rankSongs = nil
			m.currentRanking = nil
			return m, nil
		case "up", "k":
			m.moveRankSong(-1)
			return m, nil
		case "down", "j":
			m.moveRankSong(1)
			return m, nil
		case "+", "=":
			if len(m.rankSongs) == 0 || m.rankSongCursor >= len(m.rankSongs) {
				return m, nil
			}
			song := m.rankSongs[m.rankSongCursor]
			if m.queueHasSong(song) {
				m.status = "已在队列中: " + song.Title
				return m, nil
			}
			m.queue = append(m.queue, song)
			m.markQueueDirty()
			m.status = "已加入队列: " + song.Title
			return m, nil
		case "-", "_":
			if len(m.rankSongs) == 0 || m.rankSongCursor >= len(m.rankSongs) {
				return m, nil
			}
			song := m.rankSongs[m.rankSongCursor]
			m.removeQueueKey(song.Key())
			m.status = "已从队列移除: " + song.Title
			return m, nil
		case "a":
			added := 0
			for _, song := range m.rankSongs {
				if m.queueHasSong(song) {
					continue
				}
				m.queue = append(m.queue, song)
				added++
			}
			if added > 0 {
				m.markQueueDirty()
			}
			m.status = fmt.Sprintf("已加入 %d 首歌曲", added)
			return m, nil
		}
		return m, nil
	}

	// —— 榜单目录浮层：上下选榜单，Enter 进入歌曲列表 ——
	if m.rankOpen {
		switch key {
		case "esc":
			m.rankOpen = false
			return m, nil
		case "up", "k":
			m.moveRankCursor(-1)
			return m, nil
		case "down", "j":
			m.moveRankCursor(1)
			return m, nil
		case "enter":
			if len(m.rankings) == 0 || m.rankCursor >= len(m.rankings) {
				return m, nil
			}
			ranking := m.rankings[m.rankCursor]
			m.currentRanking = &ranking
			m.rankSongsOpen = true
			m.rankSongs = nil
			m.rankSongsLoading = true
			m.rankSongCursor = 0
			m.status = "加载榜单: " + ranking.Name
			return m, m.rankingSongsCmd(ranking.ID)
		}
		return m, nil
	}

	// —— 搜索框输入态：Enter 提交搜索，Esc/Tab 离开 ——
	if m.searchFocused {
		// —— 非输入态：播放控制、队列操作、平台与歌词入口 ——
		switch key {
		case "enter":
			m.searchFocused = false
			m.focus = focusQueue
			return m, m.submitSearchCmd()
		case "esc":
			m.searchFocused = false
			m.focus = focusQueue
			return m, nil
		case "tab":
			m.setFocus(focusQueue)
			return m, nil
		}
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(msg)
		return m, cmd
	}

	// —— 非输入态：播放控制、队列操作、平台与歌词入口 ——
	switch key {
	case "q", "ctrl+c":
		m.flushQueue()
		return m, tea.Quit
	case "tab":
		m.setFocus(m.focus + 1)
		return m, nil
	case "/":
		m.searchFocused = true
		m.setFocus(focusSearch)
		return m, nil
	case "?":
		m.helpOpen = true
		return m, nil
	case "c", "C":
		return m, m.openLyricSearch()
	case "b", "B":
		// 榜单是可选能力，本地音乐等平台不显示入口。
		if _, ok := m.provider.(music.RankProvider); !ok {
			m.status = "当前平台不支持榜单"
			return m, nil
		}
		m.rankOpen = true
		m.rankings = nil
		m.rankCursor = 0
		m.rankErr = ""
		m.rankLoading = true
		m.status = "正在加载榜单..."
		return m, m.rankingsCmd()
	case "l", "L":
		m.openPlatformPicker()
		return m, nil
	case "r", "R":
		// 仅本地平台有「重扫目录」的语义。
		if m.source == music.SourceLocal {
			if m.localDir == "" {
				m.openLocalPicker("")
				return m, nil
			}
			return m, m.scanCmd(m.localDir)
		}
		return m, nil
	case "s", "S":
		m.shuffle = !m.shuffle
		if m.shuffle {
			m.status = "随机播放已开启"
		} else {
			m.status = "随机播放已关闭"
		}
		return m, nil
	case "+", "=":
		m.volume = minInt(100, m.volume+5)
		_ = m.player.SetVolume(m.volume)
		m.markQueueDirty()
		m.status = fmt.Sprintf("音量 %d%%", m.volume)
		return m, nil
	case "-", "_":
		m.volume = maxInt(0, m.volume-5)
		_ = m.player.SetVolume(m.volume)
		m.markQueueDirty()
		m.status = fmt.Sprintf("音量 %d%%", m.volume)
		return m, nil
	case " ":
		if m.current == nil {
			if len(m.queue) == 0 {
				m.status = "队列为空，按 / 搜索歌曲"
				return m, nil
			}
			return m, m.playSong(m.queue[m.queueCursor])
		}
		// 从上次会话恢复的曲目还没有加载音频，此时按空格应该去解析地址，
		// 而不是切换成「暂停」。
		if !m.currentLoaded {
			return m, m.playSong(*m.current)
		}
		m.playing = !m.playing
		_ = m.player.SetPause(!m.playing)
		return m, nil
	case "n", "right":
		return m, m.nextCmd()
	case "p", "left":
		return m, m.prevCmd()
	case "up", "k":
		if m.focus == focusQueue {
			m.moveQueueCursor(-1)
		} else {
			m.lyricScroll = maxInt(0, m.lyricScroll-1)
		}
		return m, nil
	case "down", "j":
		if m.focus == focusQueue {
			m.moveQueueCursor(1)
		} else {
			m.lyricScroll++
		}
		return m, nil
	case "enter":
		if m.focus == focusQueue && len(m.queue) > 0 {
			return m, m.playSong(m.queue[m.queueCursor])
		}
		return m, nil
	case "K", "ctrl+k":
		m.moveQueue(-1)
		return m, nil
	case "J", "ctrl+j":
		m.moveQueue(1)
		return m, nil
	case "d", "D", "delete", "backspace":
		m.deleteQueueItem()
		return m, nil
	}
	return m, nil
}

// setFocus 在「搜索框 → 队列 → 歌词」三块之间轮转焦点，越界时环绕。
func (m *Model) setFocus(next focusArea) {
	for int(next) > 2 {
		next -= 3
	}
	for int(next) < 0 {
		next += 3
	}
	m.focus = next
	m.searchFocused = next == focusSearch
	if next == focusSearch {
		_ = m.search.Focus()
	} else {
		m.search.Blur()
	}
}

// moveSearch 移动搜索结果弹窗里的光标，首尾循环。
func (m *Model) moveSearch(delta int) {
	if len(m.searchResults) == 0 {
		return
	}
	m.searchCursor += delta
	if m.searchCursor < 0 {
		m.searchCursor = len(m.searchResults) - 1
	}
	if m.searchCursor >= len(m.searchResults) {
		m.searchCursor = 0
	}
}

// moveQueueCursor 移动队列光标，到边界时停住而不是循环，避免误操作。
func (m *Model) moveQueueCursor(delta int) {
	if len(m.queue) == 0 {
		return
	}
	m.queueCursor += delta
	if m.queueCursor < 0 {
		m.queueCursor = 0
	}
	if m.queueCursor >= len(m.queue) {
		m.queueCursor = len(m.queue) - 1
	}
	m.markQueueDirty()
}

// moveQueue 调整队列顺序（K/J）。移动后标记待落盘，由 tick 去抖写入。
func (m *Model) moveQueue(delta int) {
	if len(m.queue) < 2 {
		return
	}
	i, j := m.queueCursor, m.queueCursor+delta
	if j < 0 || j >= len(m.queue) {
		return
	}
	m.queue[i], m.queue[j] = m.queue[j], m.queue[i]
	m.queueCursor = j
	m.markQueueDirty()
	m.status = "已调整队列顺序"
}

// deleteQueueItem 删除光标处的歌曲；如果删的正是当前播放曲，会同时停止 mpv 并清空状态。
func (m *Model) deleteQueueItem() {
	if len(m.queue) == 0 {
		m.status = "队列为空，没有可删除的歌曲"
		return
	}
	removed := m.queue[m.queueCursor]
	if m.current != nil && m.current.Key() == removed.Key() {
		if m.player != nil {
			_ = m.player.Stop()
		}
		m.current = nil
		m.currentLoaded = false
		m.playing = false
	}
	m.queue = append(m.queue[:m.queueCursor], m.queue[m.queueCursor+1:]...)
	if m.queueCursor >= len(m.queue) && len(m.queue) > 0 {
		m.queueCursor = len(m.queue) - 1
	}
	m.markQueueDirty()
	m.status = fmt.Sprintf("已从队列移除: %s（剩余 %d 首）", removed.Title, len(m.queue))
}

// migrateLegacyQueues 把旧的分平台队列合并成一份统一队列。
// 按 Key 去重；当前曲与音量取 QQ 旧队列的值（升级前 QQ 是默认平台）。
func (m *Model) migrateLegacyQueues() config.QueueState {
	var merged config.QueueState
	seen := make(map[string]bool)
	for _, src := range []music.Source{music.SourceQQ, music.SourceKuwo, music.SourceLocal} {
		state := config.NewQueueStore(m.paths.QueueFileFor(string(src))).Load()
		for _, song := range state.Songs {
			if seen[song.Key()] {
				continue
			}
			seen[song.Key()] = true
			merged.Songs = append(merged.Songs, song)
		}
		if src == music.SourceQQ {
			merged.Current = state.Current
			merged.Cursor = state.Cursor
		}
		if state.Volume > 0 {
			merged.Volume = state.Volume
		}
	}
	return merged
}

// restoreQueue 启动时从该平台自己的队列文件恢复列表、光标与上次播放的曲目；
// 恢复的曲目不会自动播放，必须再按空格才会重新解析地址。
func (m *Model) restoreQueue() {
	if m.queueStore == nil {
		return
	}
	state := m.queueStore.Load()
	// 首次使用统一队列时，把旧的分平台队列合并进来；
	// 文件已存在但为空说明用户主动清空，此时不再迁移。
	if !m.queueStore.Exists() {
		state = m.migrateLegacyQueues()
		if len(state.Songs) > 0 {
			_ = m.queueStore.Save(state)
		}
	}
	if len(state.Songs) == 0 {
		return
	}
	m.queue = state.Songs
	if state.Cursor >= 0 && state.Cursor < len(m.queue) {
		m.queueCursor = state.Cursor
	}
	if state.Volume > 0 {
		m.volume = state.Volume
	}
	for i := range m.queue {
		if m.queue[i].Key() != state.Current {
			continue
		}
		m.current = &m.queue[i]
		m.duration = m.queue[i].Duration
		m.currentLoaded = false
		m.playing = false
		m.status = fmt.Sprintf("已恢复队列 %d 首 · 空格继续播放 %s", len(m.queue), m.queue[i].Title)
		return
	}
	m.status = fmt.Sprintf("已恢复队列 %d 首 · Enter 播放", len(m.queue))
}

// markQueueDirty 标记队列已改动，等待 tick 去抖落盘（避免连按方向键狂写磁盘）。
func (m *Model) markQueueDirty() { m.queueDirty = true }

// flushQueue 立刻把队列、光标、当前曲与音量写入磁盘；退出前会强制调用一次。
func (m *Model) flushQueue() {
	if m.queueStore == nil || !m.queueDirty {
		return
	}
	current := ""
	if m.current != nil {
		current = m.current.Key()
	}
	state := config.QueueState{
		Songs:   m.queue,
		Cursor:  m.queueCursor,
		Current: current,
		Volume:  m.volume,
	}
	if err := m.queueStore.Save(state); err != nil {
		if m.debugLog != nil {
			m.debugLog.Logf("queue save error=%v", err)
		}
		return
	}
	m.queueDirty = false
}

// View 组装整屏画面：顶部标题条、搜索框、主体（队列 + 竖线 + 播放面板）、底栏，
// 最后按状态把帮助、平台选择、登录、日志等浮层叠加到最上层。
func (m *Model) View() string {
	if m.width == 0 || m.height == 0 {
		return "正在初始化终端..."
	}

	header := m.viewHeader()
	search := m.viewSearch()
	body := m.viewBody()
	footer := m.viewFooter()
	// 标题与搜索框各占两行（内容行 + 空行），让顶部留白更舒展。
	base := lipgloss.JoinVertical(lipgloss.Left, header, "", search, "", body, footer)

	if m.helpOpen {
		base = ui.PlaceOverlay(base, m.viewHelp())
	}
	if m.localPickerOpen {
		base = ui.PlaceOverlay(base, m.viewLocalPicker())
	}
	if m.scanning {
		base = ui.PlaceOverlay(base, m.viewScanProgress())
	}
	if m.platformOpen {
		base = ui.PlaceOverlay(base, m.viewPlatformPicker())
	}
	if m.loginOpen {
		base = ui.PlaceOverlay(base, m.viewLogin())
	}
	if m.debugOpen {
		base = ui.PlaceOverlay(base, m.viewDebug())
	}
	return base
}

// syncLocalLibrary 让本地 Provider 的索引与当前队列/目录保持一致：
// 从队列文件恢复的曲目要回填给 Provider，搜索才能命中。
func (m *Model) syncLocalLibrary() {
	lp := m.local()
	if lp == nil {
		return
	}
	if m.localDir == "" {
		m.localDir = lp.Dir()
	}
	if lp.Dir() == "" && m.localDir != "" {
		lp.SetLibrary(m.localDir, m.queue)
	}
}

// local 返回本地音乐 Provider（未注册时返回 nil）。
func (m *Model) local() *locallib.Provider {
	if p, ok := m.providers[music.SourceLocal].(*locallib.Provider); ok {
		return p
	}
	return nil
}

// openLocalPicker 打开目录选择器；start 为空时优先用上次的目录，再退到用户主目录。
func (m *Model) openLocalPicker(start string) {
	if strings.TrimSpace(start) == "" {
		start = m.localDir
	}
	if strings.TrimSpace(start) == "" {
		start, _ = os.UserHomeDir()
	}
	m.localPickerDir = start
	m.localPickerOpen = true
	m.loadLocalEntries()
}

// loadLocalEntries 读取选择器当前目录下的子目录（隐藏目录不显示）。
func (m *Model) loadLocalEntries() {
	entries, err := os.ReadDir(m.localPickerDir)
	if err != nil {
		m.localPickerErr = err.Error()
		m.localPickerEntries = nil
		return
	}
	dirs := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		dirs = append(dirs, filepath.Join(m.localPickerDir, entry.Name()))
	}
	sort.Strings(dirs)
	m.localPickerEntries = dirs
	m.localPickerCursor = 0
	m.localPickerErr = ""
}

// moveLocalCursor 移动目录光标，首尾循环。
func (m *Model) moveLocalCursor(delta int) {
	if len(m.localPickerEntries) == 0 {
		return
	}
	m.localPickerCursor += delta
	if m.localPickerCursor < 0 {
		m.localPickerCursor = len(m.localPickerEntries) - 1
	}
	if m.localPickerCursor >= len(m.localPickerEntries) {
		m.localPickerCursor = 0
	}
}

// scanCmd 异步扫描本地目录，并把进度通过 tea.Program 回传，扫描完成后返回 scanDoneMsg。
func (m *Model) scanCmd(dir string) tea.Cmd {
	prog := m.prog
	m.scanning = true
	m.scanScanned = 0
	m.scanTotal = 0
	m.scanCurrent = ""
	m.status = "正在扫描本地目录..."
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		songs, err := locallib.ScanDir(ctx, dir, func(p locallib.ScanProgress) {
			if prog == nil {
				return
			}
			// 每 5 个文件上报一次即可，避免上千条进度消息把事件循环刷爆。
			if p.Scanned != p.Total && p.Scanned%5 != 0 {
				return
			}
			prog.Send(scanProgressMsg{scanned: p.Scanned, total: p.Total, current: p.Current})
		})
		return scanDoneMsg{dir: dir, songs: songs, err: err}
	}
}

// platformList 按注册顺序返回所有平台实现，用于登录弹窗与平台切换。
func (m *Model) platformList() []music.Provider {
	if m.registry == nil {
		return nil
	}
	return m.registry.All()
}

// openPlatformPicker 打开平台选择弹窗，并把光标定位到当前正在使用的平台。
func (m *Model) openPlatformPicker() {
	m.platformOpen = true
	for i, p := range m.platformList() {
		if p.Source() == m.source {
			m.platformCursor = i
		}
	}
}

// movePlatform 移动平台选择光标，首尾循环。
func (m *Model) movePlatform(delta int) {
	list := m.platformList()
	if len(list) == 0 {
		return
	}
	m.platformCursor += delta
	if m.platformCursor < 0 {
		m.platformCursor = len(list) - 1
	}
	if m.platformCursor >= len(list) {
		m.platformCursor = 0
	}
}

// switchSource 切换音乐平台：先落盘当前队列并停止播放，
// 再把队列存储换成该平台的文件、清空当前曲目相关状态，最后恢复该平台自己的队列。
func (m *Model) switchSource(src music.Source) error {
	if src == m.source {
		return nil
	}
	target, ok := m.providers[src]
	if !ok || target == nil {
		return fmt.Errorf("平台不可用: %s", src)
	}
	m.flushQueue()
	if m.player != nil {
		_ = m.player.Stop()
	}

	m.source = src
	m.provider = target
	// 队列已是跨平台统一存档，切平台只换搜索/榜单来源，不动队列内容。
	m.current = nil
	m.currentLoaded = false
	m.playing = false
	m.position = 0
	m.duration = 0
	m.lyrics = nil
	m.lyricErr = ""
	m.coverArt = nil
	m.coverData = nil
	m.coverArtSize = [2]int{}
	m.waveFrames = nil
	m.waveFor = ""
	m.stream = nil
	m.streamKbps = 0
	m.streamProbed = ""
	m.searchResults = nil
	m.searchOpen = false
	m.lyricSearchResults = nil
	m.lyricSearchOpen = false
	// 榜单数据属于上一个平台，切换后必须清掉，避免显示错的歌。
	m.rankOpen = false
	m.rankSongsOpen = false
	m.rankings = nil
	m.rankSongs = nil
	m.currentRanking = nil
	m.rankErr = ""

	m.restoreQueue()
	m.syncLocalLibrary()
	m.status = target.Name() + " · 已切换"
	if len(m.queue) > 0 {
		m.status += fmt.Sprintf(" · 队列 %d 首", len(m.queue))
	}
	m.saveSettings()
	return nil
}

// saveSettings 记录当前平台，下次启动时直接恢复到该平台。
func (m *Model) saveSettings() {
	if m.paths.SettingsFile == "" {
		return
	}
	settings := config.Settings{Source: string(m.source), LocalDir: m.localDir}
	if err := config.SaveSettings(m.paths.SettingsFile, settings); err != nil && m.debugLog != nil {
		m.debugLog.Logf("settings save error=%v", err)
	}
}

// viewHeader 渲染顶部品牌条：左侧 logo、中间当前平台与登录状态、右侧运行环境。
func (m *Model) viewHeader() string {
	label := "MUSIC"
	if m.provider != nil {
		label = m.provider.Name()
	}
	state := "未登录"
	if logged, _ := m.provider.IsLoggedIn(context.Background()); logged {
		state = "CONNECTED"
	}
	switch m.source {
	case music.SourceQQ:
		// 保持上面的登录态文案
	case music.SourceLocal:
		// 本地平台关心的是库大小，而不是登录。
		state = fmt.Sprintf("%d 首", len(m.queue))
	default:
		// 酷我匿名也能播放，标「免登录」避免误导。
		state = "免登录"
	}
	status := label + " · " + state
	left := ui.BrandStyle.Render("♪ MUSIC-TUI")
	center := ui.MutedStyle.Render(status)
	rightText := runtime.GOOS + " · mpv"
	if m.kittyEnabled {
		rightText += " · IMG"
	}
	if m.mcpURL != "" {
		// MCP 端点开着时提示端口，用户在 AI 客户端里要填这个地址。
		rightText += " · MCP:" + mcpPortText(m.mcpURL)
	}
	right := ui.MutedStyle.Render(rightText)
	if m.kittyHint != "" {
		right = ui.WarnStyle.Render("⚠ " + ui.Truncate(m.kittyHint, 34))
	}
	gap := maxInt(1, m.width-lipgloss.Width(left)-lipgloss.Width(center)-lipgloss.Width(right)-6)
	return ui.HeaderStyle.Width(m.width).Render(
		left + strings.Repeat(" ", gap/2) + center + strings.Repeat(" ", gap-gap/2) + " " + right,
	)
}

// viewSearch 渲染搜索输入行：左侧标签与输入框，右侧固定的快捷键提示。
func (m *Model) viewSearch() string {
	label := "  Search"
	if m.searchFocused {
		label = ui.AccentStyle.Render("▸ Search")
	} else {
		label = ui.MutedStyle.Render(label)
	}
	input := m.search.View()
	if m.searchLoading {
		input += ui.MutedStyle.Render("  搜索中...")
	}
	if m.searchErr != "" {
		input += ui.ErrorStyle.Render("  " + ui.Truncate(m.searchErr, 20))
	}
	line := label + " " + input
	hint := ui.MutedStyle.Render("/ 搜索  Tab 切换")
	gap := maxInt(1, m.width-lipgloss.Width(line)-lipgloss.Width(hint)-4)
	return ui.SearchStyle.Width(m.width).Render(line + strings.Repeat(" ", gap) + hint)
}

// viewBody 计算主体区域尺寸并拼装左侧队列、中间竖线、右侧播放面板，
// 之后再把搜索结果 / 歌词搜索浮层盖在主体上。
func (m *Model) viewBody() string {
	// header/search 各占两行，footer 四行，再留一行余量给终端滚动。
	bodyHeight := maxInt(8, m.height-9)
	queueWidth := minInt(40, maxInt(24, m.width*30/100))
	if m.width < 96 {
		queueWidth = minInt(34, maxInt(20, m.width*34/100))
	}
	// 中间用一列竖线分隔，因此右侧宽度要把这一列扣掉。
	lyricWidth := maxInt(22, m.width-queueWidth-1)

	left := m.viewQueue(queueWidth, bodyHeight)
	right := m.viewNowPlaying(lyricWidth, bodyHeight)
	body := lipgloss.JoinHorizontal(lipgloss.Top, left, m.viewDivider(bodyHeight), right)

	if m.rankOpen {
		popup := m.viewRankPopup(minInt(lyricWidth-4, 72))
		body = ui.PlaceOverlay(body, popup)
	}
	if m.rankSongsOpen {
		popup := m.viewRankSongsPopup(minInt(lyricWidth-4, 72))
		body = ui.PlaceOverlay(body, popup)
	}
	if m.searchOpen {
		popup := m.viewSearchPopup(minInt(lyricWidth-4, 72))
		body = ui.PlaceOverlay(body, popup)
	}
	if m.lyricSearchOpen {
		popup := m.viewLyricSearchPopup(minInt(lyricWidth-2, 78))
		body = ui.PlaceOverlay(body, popup)
	}
	return body
}

// viewDivider 生成两块面板之间的竖线列，高度与内容区一致。
func (m *Model) viewDivider(height int) string {
	cell := ui.DividerStyle.Render("│")
	lines := make([]string, maxInt(1, height))
	for i := range lines {
		lines[i] = cell
	}
	return strings.Join(lines, "\n")
}

// sourceTag 在队列歌名前标注平台来源；统一队列里同一首歌可能来自任意平台。
func sourceTag(src music.Source) string {
	switch src {
	case music.SourceQQ:
		return "【QQ音乐】"
	case music.SourceKuwo:
		return "【酷我】"
	case music.SourceLocal:
		return "【本地】"
	}
	return ""
}

// viewQueue 渲染左侧队列面板，版面分三块：
//  1. 表头：「队列」标题 + 数量 + 分隔线；
//  2. 列表：每首歌占三行（歌名 / 歌手·专辑 / 空行），随光标滚动；
//  3. 空态：队列为空时的一行提示。
//
// 面板与右侧共用 (1,2) 内边距，保证两侧文字基线对齐。
func (m *Model) viewQueue(width, height int) string {
	// 内容宽度要把左右内边距扣掉（lipgloss 的 Width 含 padding，算多了会回绕）。
	innerWidth := maxInt(8, width-4)
	// 每个条目自身还有 1 列 padding，正文再窄 2 列。
	contentWidth := maxInt(6, innerWidth-2)

	var sb strings.Builder

	// —— 表头：标题 + 数量 + 分隔线 ——
	count := ui.MutedStyle.Render(fmt.Sprintf("%d 首", len(m.queue)))
	head := ui.SectionLabelStyle.Render("队列") + "  " + count
	sb.WriteString(ui.PadRight(head, innerWidth))
	sb.WriteString("\n")
	sb.WriteString(ui.MutedStyle.Render(strings.Repeat("─", innerWidth)))
	sb.WriteString("\n")

	// —— 可见范围：按剩余高度算出能放几首，光标移出视口时整体滚动 ——
	perItem := 3
	visible := maxInt(1, (height-2-2)/perItem)
	start := 0
	if m.queueCursor >= visible {
		start = m.queueCursor - visible + 1
	}
	end := minInt(len(m.queue), start+visible)

	for i := start; i < end; i++ {
		song := m.queue[i]
		// 光标行始终显示绿色竖线，焦点不在队列时也能看出 Enter 会作用在哪。
		selected := i == m.queueCursor
		playing := m.current != nil && m.current.Key() == song.Key()

		// —— 状态标记：选中优先用绿色竖线，播放中用橙色 ——
		marker, markerStyle := " ", ui.QueueMarkerPlaying
		switch {
		case selected:
			marker, markerStyle = "▍", ui.QueueMarkerSelected
		case playing:
			marker, markerStyle = "▍", ui.QueueMarkerPlaying
		}

		// —— 歌名配色：播放中橙色，其次选中绿色，否则普通近白 ——
		titleStyle := ui.QueueTitleStyle
		switch {
		case playing:
			titleStyle = ui.QueuePlayingStyle
		case selected:
			titleStyle = ui.QueueSelectedStyle
		}

		// —— 第一行：竖线 + 歌名（左） + 时长（右对齐） ——
		dur := music.FormatDuration(song.Duration)
		titleWidth := maxInt(4, contentWidth-8)
		title := ui.Truncate(sourceTag(song.Source)+song.Title, titleWidth)
		gap := maxInt(1, contentWidth-2-lipgloss.Width(title)-lipgloss.Width(dur))
		row1 := markerStyle.Render(marker) + " " +
			titleStyle.Render(title) + strings.Repeat(" ", gap) +
			ui.QueueTimeStyle.Render(dur)

		// —— 第二行：歌手（紫） + 专辑（深灰），空间不够时只留歌手 ——
		artist := ui.QueueArtistStyle.Render(ui.Truncate(song.Artist, maxInt(3, contentWidth-6)))
		row2 := "  " + artist
		if song.Album != "" && song.Album != song.Artist {
			room := contentWidth - 2 - lipgloss.Width(artist) - 3
			if room > 4 {
				row2 += ui.MutedStyle.Render(" · ") + ui.QueueAlbumStyle.Render(ui.Truncate(song.Album, room))
			}
		}

		// —— 输出条目：条目块宽度含 padding，等于 innerWidth ——
		sb.WriteString(ui.QueueItemStyle.Width(innerWidth).Render(row1 + "\n" + row2))
		sb.WriteString("\n")
		// 曲目之间留一个空行，视觉上不挤在一起（最后一条不需要）。
		if i != end-1 {
			sb.WriteString("\n")
		}
	}

	// —— 空态 ——
	if len(m.queue) == 0 {
		sb.WriteString(ui.MutedStyle.Render("队列为空，按 / 搜索歌曲"))
		sb.WriteString("\n")
	}

	return ui.PanelStyle.Width(width).Height(height).Render(ui.PanelPadStyle.Width(width).Render(sb.String()))
}

// qualityBadge 返回歌名旁的三档音质标识：SQ（无损）、HQ（高码率）、空（普通）。
// 无损由容器/平台声明决定；码率优先用平台声明，平台没给或与 mpv 实测
// 明显不符（差 32K 以上）时以实测为准。
func (m *Model) qualityBadge() string {
	if m.stream == nil {
		return ""
	}
	effective := *m.stream
	if m.streamKbps > 0 && (effective.Bitrate == 0 || absInt(effective.Bitrate-m.streamKbps) > 32) {
		effective.Bitrate = m.streamKbps
	}
	return effective.Badge()
}

// viewNowPlaying 渲染右侧播放面板，自上而下四块：
//  1. 封面 + 歌名/歌手/专辑/时长；
//  2. 分隔线；
//  3. 歌词区（三态着色、双倍行距，随播放滚动）；
//  4. 底部实时示波器。
func (m *Model) viewNowPlaying(width, height int) string {
	innerWidth := maxInt(12, width-4)
	innerHeight := maxInt(4, height-2)

	coverCols, coverRows := m.coverSize()
	// 封面块需要足够的垂直空间，右侧还要留出能读的元信息宽度。
	showCover := innerHeight >= coverRows+4 && innerWidth >= coverCols+24

	// —— 顶部：左侧封面块，右侧歌名/歌手/专辑/时长 ——
	var header string
	if m.current == nil {
		header = ui.MutedStyle.Render("暂无播放歌曲")
	} else {
		coverLines := m.coverArt
		if len(coverLines) == 0 {
			coverLines = cover.Placeholder(coverCols, coverRows)
		}
		infoWidth := innerWidth - coverCols - 2
		album := m.current.Album
		if album == "" {
			album = "未知专辑"
		}
		total := music.FormatDuration(m.current.Duration)
		if m.duration > 0 {
			total = music.FormatDuration(m.duration)
		}
		meta := total
		if m.lyrics != nil && m.lyrics.Origin != "" {
			meta += "  ·  " + m.lyrics.Origin
		} else {
			meta += "  ·  歌词匹配中"
		}
		// 歌名右侧留出 3 列空隙再放音质标签；空间不够就整块省掉，
		// 宁可少一个标签也不能把歌名挤掉。
		const badgeGap = 3
		badge := m.qualityBadge()
		titleWidth := infoWidth
		if badge != "" {
			if reserve := lipgloss.Width(badge) + badgeGap; infoWidth >= reserve+8 {
				titleWidth = infoWidth - reserve
			} else {
				badge = ""
			}
		}
		titleLine := ui.TitleStyle.Render(ui.Truncate(m.current.Title, titleWidth))
		if badge != "" {
			titleLine += strings.Repeat(" ", badgeGap) + ui.AccentStyle.Render(badge)
		}
		// 四行文字之间各插一个空行，总高度 7 行，与 14×7 的封面块等高对齐。
		info := strings.Join([]string{
			titleLine,
			"",
			ui.PurpleStyle.Render(ui.Truncate(m.current.Artist, infoWidth)),
			"",
			ui.QueueAlbumStyle.Render(ui.Truncate(album, infoWidth)),
			"",
			ui.MutedStyle.Render(ui.Truncate(meta, infoWidth)),
		}, "\n")

		if showCover {
			header = lipgloss.JoinHorizontal(lipgloss.Top,
				strings.Join(coverLines, "\n"), "  ", info)
		} else {
			header = info
		}
	}

	// —— 计算歌词区与示波器可用的行数 ——
	// 头部实际占：标签 1 行 + 留白 1 行 + 封面/信息块 7 行。
	headerRows := coverRows + 2
	showWave := innerHeight >= 20 && len(m.waveFrames) > 0
	waveRows := 0
	if showWave {
		waveRows = 3 // separator + 两行波形
	}
	lyricRows := innerHeight - headerRows - 2 - waveRows
	if lyricRows < 0 {
		lyricRows = 0
	}

	var sb strings.Builder
	// 「正在播放」下一行留白，使封面块顶部与左侧队列第一首歌的行对齐：
	// 左侧内容为「标题(0) / 分隔线(1) / 第一首歌(2)」，右侧为「标签(0) / 空(1) / 封面(2)」。
	sb.WriteString(ui.SectionLabelStyle.Render("正在播放"))
	sb.WriteString("\n\n")
	sb.WriteString(header)
	sb.WriteString("\n")
	sb.WriteString(ui.MutedStyle.Render(strings.Repeat("─", innerWidth)))
	sb.WriteString("\n")

	rows := m.lyricRows(lyricRows, innerWidth)
	if len(rows) == 0 {
		// 只有实现了歌词搜索的平台才提示按 C，否则用户按了也没反应。
		_, canSearch := m.provider.(music.LyricProvider)
		hint := "暂无歌词"
		if canSearch {
			hint = "暂无歌词 · 按 C 搜索歌词"
			if m.lyricErr != "" {
				hint = "歌词加载失败 · 按 C 换一份"
			}
		}
		sb.WriteString(ui.MutedStyle.Render(hint))
		sb.WriteString("\n")
	} else {
		for _, row := range rows {
			sb.WriteString(row.text)
			sb.WriteString("\n")
		}
		// 歌词行数不足时补空行，让示波器始终贴住面板底部。
		for i := len(rows); i < lyricRows; i++ {
			sb.WriteString("\n")
		}
	}

	if showWave {
		sb.WriteString(ui.MutedStyle.Render(strings.Repeat("─", innerWidth)))
		sb.WriteString("\n")
		sb.WriteString(m.viewWave(innerWidth))
	}

	return ui.PanelStyle.Width(width).Height(height).Render(ui.NowPlayingStyle.Render(sb.String()))
}

// lyricRows 计算当前可见的歌词行：每句后跟一个空行形成双倍行距，
// 当前行上下各多留一行，并按「已唱/当前/未唱」三种状态着色。
func (m *Model) lyricRows(rows, width int) []lyricRow {
	if m.lyrics == nil || len(m.lyrics.Lines) == 0 || rows <= 0 {
		return nil
	}
	active := m.lyrics.IndexAt(m.position)
	limit := maxInt(8, width)

	var flat []lyricRow
	activeIdx := -1
	for i, line := range m.lyrics.Lines {
		textStyle, transStyle := ui.LyricUpcomingStyle, ui.LyricUpcomingTranslationStyle
		switch {
		case i == active:
			textStyle, transStyle = ui.LyricActiveStyle, ui.LyricActiveStyle
		case i < active:
			textStyle, transStyle = ui.LyricSeenStyle, ui.LyricTranslationStyle
		}
		// if i == active && len(flat) > 0 && flat[len(flat)-1].text != "" {
		// 	// 当前行上下各多留一个空行，让它成为整屏最突出的一块——
		// 	// 字符终端无法真正放大字号，这是最接近「加大」的做法。
		// 	flat = append(flat, lyricRow{text: ""})
		// }
		if i == active {
			activeIdx = len(flat)
		}
		flat = append(flat, lyricRow{text: textStyle.Render(ui.Truncate(line.Text, limit))})
		if line.Translation != "" {
			flat = append(flat, lyricRow{text: transStyle.Render(ui.Truncate(line.Translation, limit))})
		}
		flat = append(flat, lyricRow{text: ""})
		// if i == active {
		// 	flat = append(flat, lyricRow{text: ""})
		// }
	}
	if activeIdx < 0 {
		activeIdx = 0
	}
	start := activeIdx - rows/3 + m.lyricScroll
	if start < 0 {
		start = 0
	}
	if start > len(flat)-1 {
		start = maxInt(0, len(flat)-1)
	}
	end := minInt(len(flat), start+rows)
	window := flat[start:end]
	// 窗口顶部的空行只会浪费一行并显得断层，直接丢弃。
	for len(window) > 1 && window[0].text == "" {
		window = window[1:]
	}
	return window
}

// viewWave 画实时示波器：取播放头之前的一小段包络，在当前窗口内重新归一化，
// 因此安静段落也会满幅跳动，而不是一条贴底的直线。
func (m *Model) viewWave(width int) string {
	cols := maxInt(10, width-7)
	frames := m.waveWindow(cols)
	if len(frames) > 0 {
		// 按「当前窗口内」的最大值归一化，安静段落也能占满高度、
		// 波形持续跳动，而不是贴着底边不动。
		peak := 0.0
		for _, v := range frames {
			if v > peak {
				peak = v
			}
		}
		if peak > 0.02 {
			scaled := make([]float64, len(frames))
			for i, v := range frames {
				scaled[i] = v / peak
			}
			frames = scaled
		}
	}
	bars := wave.Bars2(frames, cols)
	label := ui.SectionLabelStyle.Render("AUDIO") + " "
	pad := strings.Repeat(" ", lipgloss.Width("AUDIO")+1)
	if len(bars[0]) == 0 {
		return label + ui.MutedStyle.Render(strings.Repeat("·", cols)) + "\n" + pad
	}
	return label + ui.WarnStyle.Render(string(bars[0])) + "\n" +
		pad + ui.WarnStyle.Render(string(bars[1]))
}

// waveWindow 按播放位置截取最近若干帧包络，每列约对应两帧以保证滚动平滑。
func (m *Model) waveWindow(cols int) []float64 {
	if len(m.waveFrames) == 0 || m.waveRate <= 0 {
		return nil
	}
	// 每列约取两帧，滚动够平滑又不会糊成一片。
	window := cols * 2
	now := int(m.position.Seconds() * float64(m.waveRate))
	if now <= 0 {
		return nil
	}
	if now > len(m.waveFrames) {
		now = len(m.waveFrames)
	}
	start := now - window
	if start < 0 {
		start = 0
	}
	if start >= now {
		return nil
	}
	return m.waveFrames[start:now]
}

// lyricRow 是歌词区里已经渲染好的一行（可能为空行）。
type lyricRow struct{ text string }

// viewSearchPopup 渲染搜索结果弹窗：歌曲列表 + 操作提示。
func (m *Model) viewSearchPopup(width int) string {
	var sb strings.Builder
	sb.WriteString(ui.TitleStyle.Render("搜索结果 · ") + ui.MutedStyle.Render(m.searchQuery))
	sb.WriteString("\n")
	if m.searchErr != "" {
		sb.WriteString(ui.ErrorStyle.Render(m.searchErr))
		return ui.OverlayStyle.Width(width).Render(sb.String())
	}
	if len(m.searchResults) == 0 {
		sb.WriteString(ui.MutedStyle.Render("没有找到歌曲"))
		return ui.OverlayStyle.Width(width).Render(sb.String())
	}
	for i, song := range m.searchResults {
		prefix := "  "
		if i == m.searchCursor {
			prefix = ui.QueueMarkerSelected.Render("▸ ")
		}
		queued := "  "
		if m.queueHasSong(song) {
			queued = ui.AccentStyle.Render("✓ ")
		}
		line := fmt.Sprintf("%s%s%s  %s  %s", prefix, queued,
			ui.Truncate(song.Title, 28),
			ui.MutedStyle.Render(ui.Truncate(song.ArtistLine(), 24)),
			ui.MutedStyle.Render(music.FormatDuration(song.Duration)))
		sb.WriteString(line)
		sb.WriteString("\n")
	}
	sb.WriteString("\n")
	sb.WriteString(ui.MutedStyle.Render("↑/↓ 选择  + 加入  - 移除  a 全部加入  Esc 关闭"))
	return ui.OverlayStyle.Width(width).Render(sb.String())
}

// viewLyricSearchPopup 渲染歌词搜索弹窗：输入框、候选列表（含预览）与操作提示。
func (m *Model) viewLyricSearchPopup(width int) string {
	var sb strings.Builder
	sb.WriteString(ui.TitleStyle.Render("歌词搜索"))
	if m.lyricSearchQuery != "" {
		sb.WriteString(ui.MutedStyle.Render("  " + m.lyricSearchQuery))
	}
	sb.WriteString("\n")
	sb.WriteString(ui.MutedStyle.Render(m.lyricSearchInput.View()))
	sb.WriteString("\n\n")

	switch {
	case m.lyricSearchLoading:
		sb.WriteString(ui.MutedStyle.Render("搜索中..."))
	case m.lyricSearchErr != "":
		sb.WriteString(ui.ErrorStyle.Render(m.lyricSearchErr))
	case len(m.lyricSearchResults) == 0:
		sb.WriteString(ui.MutedStyle.Render("输入关键词后按 Enter 搜索（默认使用当前歌曲）"))
	default:
		for i, cand := range m.lyricSearchResults {
			prefix := "  "
			if i == m.lyricSearchCursor {
				prefix = ui.QueueMarkerSelected.Render("▸ ")
			}
			line := prefix + ui.QueueTitleStyle.Render(ui.Truncate(cand.Title, 26))
			if cand.Artist != "" {
				line += "  " + ui.QueueArtistStyle.Render(ui.Truncate(cand.Artist, 20))
			}
			sb.WriteString(line)
			sb.WriteString("\n")
			meta := strings.TrimSpace(cand.Album)
			if cand.Preview != "" {
				if meta != "" {
					meta += "  ·  "
				}
				meta += cand.Preview
			}
			if meta != "" {
				sb.WriteString("  " + ui.QueueAlbumStyle.Render(ui.Truncate(meta, 60)))
				sb.WriteString("\n")
			}
		}
	}
	sb.WriteString("\n")
	sb.WriteString(ui.MutedStyle.Render("↑/↓ 选择  Enter 使用该歌词  Esc 关闭"))
	return ui.OverlayStyle.Width(width).Render(sb.String())
}

// footerControls 按当前平台与终端宽度挑选一组合适的快捷键提示。
// 本地平台会多出「R 重扫」；宽度不够时逐级降级，保证「退出」始终可见。
func (m *Model) footerControls() string {
	const (
		wide    = "[PREV]  [PLAY/PAUSE]  [NEXT]  [+/- 音量]  [K/J 排序]  [D 删除]  [C 歌词]  [S 随机]  [L 登录/平台]  [? 帮助]  [Q 退出]"
		narrow  = "[空格 播放]  [N/P 切歌]  [K/J 排序]  [D 删除]  [C 歌词]  [L 平台]  [? 帮助]  [Q 退出]"
		compact = "[空格] [N/P] [K/J] [D] [C] [L] [?] [Q 退出]"
	)

	// 按宽度从大到小准备候选：能放下最详细的那一档就优先用它。
	pool := []string{wide, narrow, compact}
	// 榜单是可选能力，只有 QQ / 酷我这类平台才显示入口。
	if _, canRank := m.provider.(music.RankProvider); canRank {
		pool = []string{
			strings.Replace(wide, "  [C 歌词]", "  [B 榜单]  [C 歌词]", 1),
			strings.Replace(narrow, "  [C 歌词]", "  [B 榜单]  [C 歌词]", 1),
			strings.Replace(compact, "[C] [L]", "[B] [C] [L]", 1),
		}
	}
	if m.source == music.SourceLocal {
		pool = []string{
			strings.Replace(wide, "  [C 歌词]", "  [R 重扫]  [C 歌词]", 1),
			strings.Replace(narrow, "  [C 歌词]", "  [R 重扫]  [C 歌词]", 1),
			"[空格] [N/P] [K/J] [D] [R 重扫] [C] [L] [?] [Q 退出]",
		}
	}

	limit := maxInt(20, m.width-2)
	best := ""
	for _, candidate := range pool {
		if lipgloss.Width(candidate) <= limit {
			if best == "" || lipgloss.Width(candidate) > lipgloss.Width(best) {
				best = candidate
			}
		}
	}
	if best != "" {
		return best
	}
	// 全都放不下：返回最窄的一档，交给调用方截断。
	shortest := pool[0]
	for _, candidate := range pool {
		if lipgloss.Width(candidate) < lipgloss.Width(shortest) {
			shortest = candidate
		}
	}
	return shortest
}

// viewFooter 渲染底栏四行：当前曲目、播放状态与进度条、快捷键提示、状态消息。
func (m *Model) viewFooter() string {
	var sb strings.Builder
	if m.current != nil {
		sb.WriteString(ui.TitleStyle.Render(ui.Truncate(m.current.Title, 30)))
		sb.WriteString(" ")
		sb.WriteString(ui.PurpleStyle.Render(ui.Truncate(m.current.ArtistLine(), 40)))
	} else {
		sb.WriteString(ui.MutedStyle.Render("准备就绪 · 按 / 搜索音乐"))
	}
	sb.WriteString("\n")

	state := "PAUSED"
	if m.playing {
		state = ui.AccentStyle.Render("PLAYING")
	}
	ratio := float64(0)
	if m.duration > 0 {
		ratio = float64(m.position) / float64(m.duration)
	}
	barWidth := maxInt(10, m.width-52)
	line := fmt.Sprintf("%s  %s / %s  %s  %d%%",
		state,
		music.FormatDuration(m.position),
		music.FormatDuration(m.duration),
		ui.AccentStyle.Render(ui.ProgressBar(ratio, barWidth)),
		m.volume)
	sb.WriteString(line)
	sb.WriteString("\n")

	controls := m.footerControls()
	if m.shuffle {
		controls = strings.Replace(controls, "[S 随机]", ui.AccentStyle.Render("[S 随机 ON]"), 1)
	}
	sb.WriteString(ui.MutedStyle.Render(ui.Truncate(controls, m.width-2)))
	sb.WriteString("\n")
	sb.WriteString(ui.WarnStyle.Render(ui.Truncate(m.status, m.width-2)))
	return ui.FooterStyle.Render(sb.String())
}

// viewLocalPicker 渲染目录选择器：显示当前路径与子目录列表。
func (m *Model) viewLocalPicker() string {
	var sb strings.Builder
	sb.WriteString(ui.TitleStyle.Render("选择音乐目录"))
	sb.WriteString("\n\n")
	sb.WriteString(ui.MutedStyle.Render(ui.Truncate(m.localPickerDir, 60)))
	sb.WriteString("\n\n")

	switch {
	case m.localPickerErr != "":
		sb.WriteString(ui.ErrorStyle.Render(m.localPickerErr))
		sb.WriteString("\n")
	case len(m.localPickerEntries) == 0:
		sb.WriteString(ui.MutedStyle.Render("（没有子目录，按空格选择当前目录）"))
		sb.WriteString("\n")
	default:
		// 最多显示 10 行，光标移出时整体滚动。
		const maxRows = 10
		start := 0
		if m.localPickerCursor >= maxRows {
			start = m.localPickerCursor - maxRows + 1
		}
		end := minInt(len(m.localPickerEntries), start+maxRows)
		for i := start; i < end; i++ {
			name := filepath.Base(m.localPickerEntries[i])
			if i == m.localPickerCursor {
				sb.WriteString(ui.QueueMarkerSelected.Render("▸ ") + ui.QueueSelectedStyle.Render(name))
			} else {
				sb.WriteString("  " + ui.QueueTitleStyle.Render(name))
			}
			sb.WriteString("\n")
		}
	}

	sb.WriteString("\n")
	sb.WriteString(ui.MutedStyle.Render("↑/↓ 移动  Enter 进入  Backspace 上级  空格 选中当前目录  Esc 取消"))
	return ui.OverlayStyle.Render(sb.String())
}

// viewScanProgress 渲染扫描进度浮层（进度条 + 计数 + 当前文件）。
func (m *Model) viewScanProgress() string {
	var sb strings.Builder
	sb.WriteString(ui.TitleStyle.Render("正在扫描音乐"))
	sb.WriteString("\n\n")
	if m.scanTotal > 0 {
		ratio := float64(m.scanScanned) / float64(m.scanTotal)
		sb.WriteString(ui.WarnStyle.Render(ui.ProgressBar(ratio, 40)))
		sb.WriteString("\n")
		sb.WriteString(ui.MutedStyle.Render(fmt.Sprintf("%d / %d", m.scanScanned, m.scanTotal)))
	} else {
		sb.WriteString(ui.MutedStyle.Render("正在收集文件..."))
	}
	if m.scanCurrent != "" {
		sb.WriteString("\n")
		sb.WriteString(ui.MutedStyle.Render(ui.Truncate(m.scanCurrent, 44)))
	}
	sb.WriteString("\n\n")
	sb.WriteString(ui.MutedStyle.Render("首次扫描需要解析标签与时长，请稍候"))
	return ui.OverlayStyle.Render(sb.String())
}

// viewRankPopup 渲染榜单目录浮层。
func (m *Model) viewRankPopup(width int) string {
	var sb strings.Builder
	sb.WriteString(ui.TitleStyle.Render("音乐榜单"))
	sb.WriteString("\n\n")
	switch {
	case m.rankLoading:
		sb.WriteString(ui.MutedStyle.Render("正在加载榜单..."))
	case m.rankErr != "":
		sb.WriteString(ui.ErrorStyle.Render(m.rankErr))
	case len(m.rankings) == 0:
		sb.WriteString(ui.MutedStyle.Render("暂无榜单"))
	default:
		const maxRows = 12
		start := 0
		if m.rankCursor >= maxRows {
			start = m.rankCursor - maxRows + 1
		}
		end := minInt(len(m.rankings), start+maxRows)
		for i := start; i < end; i++ {
			r := m.rankings[i]
			line := fmt.Sprintf("%2d. %s", i+1, ui.Truncate(r.Name, 28))
			if r.TrackCount > 0 {
				line += fmt.Sprintf("  (%d 首)", r.TrackCount)
			}
			if i == m.rankCursor {
				sb.WriteString(ui.QueueMarkerSelected.Render("▸ ") + ui.QueueSelectedStyle.Render(line))
			} else {
				sb.WriteString("  " + ui.QueueTitleStyle.Render(line))
			}
			sb.WriteString("\n")
		}
	}
	sb.WriteString("\n")
	sb.WriteString(ui.MutedStyle.Render("↑/↓ 移动  Enter 查看歌曲  Esc 关闭"))
	return ui.OverlayStyle.Width(width).Render(sb.String())
}

// viewRankSongsPopup 渲染当前榜单的歌曲列表。
// 已在队列里的曲目打 ✓，避免重复添加。
func (m *Model) viewRankSongsPopup(width int) string {
	var sb strings.Builder
	name := "榜单歌曲"
	if m.currentRanking != nil {
		name = m.currentRanking.Name
	}
	sb.WriteString(ui.TitleStyle.Render(ui.Truncate(name, 36)))
	sb.WriteString("\n\n")
	switch {
	case m.rankSongsLoading:
		sb.WriteString(ui.MutedStyle.Render("正在加载歌曲..."))
	case len(m.rankSongs) == 0:
		sb.WriteString(ui.MutedStyle.Render("暂无歌曲"))
	default:
		const maxRows = 14
		start := 0
		if m.rankSongCursor >= maxRows {
			start = m.rankSongCursor - maxRows + 1
		}
		end := minInt(len(m.rankSongs), start+maxRows)
		for i := start; i < end; i++ {
			song := m.rankSongs[i]
			// 名直接用榜单顺序：QQ 的 Extra["rank"] 是服务端指标
			// （飙升榜会出现 157586 这种值），不是榜内名次。
			rank := strconv.Itoa(i + 1)
			mark := "  "
			if m.queueHasSong(song) {
				mark = "✓ "
			}
			line := fmt.Sprintf("%3s. %s  %s", rank,
				ui.Truncate(song.Title, 24), ui.Truncate(song.Artist, 16))
			if song.IsVIP {
				line += " VIP"
			}
			if i == m.rankSongCursor {
				sb.WriteString(ui.QueueMarkerSelected.Render(mark) + ui.QueueSelectedStyle.Render(line))
			} else {
				sb.WriteString(ui.MutedStyle.Render(mark) + ui.QueueTitleStyle.Render(line))
			}
			sb.WriteString("\n")
		}
	}
	sb.WriteString("\n")
	sb.WriteString(ui.MutedStyle.Render("↑/↓ 移动  + 加入  - 移除  a 全部加入  Esc 返回"))
	return ui.OverlayStyle.Width(width).Render(sb.String())
}

// viewPlatformPicker 渲染平台选择弹窗，标注每个平台是已登录还是免登录。
func (m *Model) viewPlatformPicker() string {
	var sb strings.Builder
	sb.WriteString(ui.TitleStyle.Render("选择音乐平台"))
	sb.WriteString("\n\n")
	for i, p := range m.platformList() {
		marker := "  "
		if i == m.platformCursor {
			marker = ui.QueueMarkerSelected.Render("▸ ")
		}
		state := "需登录"
		switch p.Source() {
		case music.SourceLocal:
			if lp, ok := p.(*locallib.Provider); ok && lp.Dir() != "" {
				state = fmt.Sprintf("已选目录 · %d 首", len(lp.Songs()))
			} else {
				state = "需选择目录"
			}
		case music.SourceQQ:
			if logged, _ := p.IsLoggedIn(context.Background()); logged {
				state = "已登录"
			}
		default:
			state = "免登录"
		}
		current := ""
		if p.Source() == m.source {
			current = ui.MutedStyle.Render("  · 当前")
		}
		name := p.Name()
		if i == m.platformCursor {
			name = ui.QueueSelectedStyle.Render(name)
		} else {
			name = ui.QueueTitleStyle.Render(name)
		}
		sb.WriteString(marker + ui.PadRight(name, 12) + " " + ui.MutedStyle.Render(state) + current)
		sb.WriteString("\n")
	}
	sb.WriteString("\n")
	sb.WriteString(ui.MutedStyle.Render("↑/↓ 选择  Enter 进入该平台并登录  Esc 关闭"))
	return ui.OverlayStyle.Render(sb.String())
}

// viewLogin 渲染登录浮层：有扫码会话时显示二维码，否则显示当前平台的登录说明。
func (m *Model) viewLogin() string {
	var sb strings.Builder
	if m.loginSession == nil && m.loginQR == "" {
		sb.WriteString(ui.TitleStyle.Render("登录"))
		sb.WriteString("\n\n")
		sb.WriteString(ui.WarnStyle.Render(m.loginStatus))
		sb.WriteString("\n\n")
		sb.WriteString(ui.MutedStyle.Render("Esc 关闭"))
		return ui.OverlayStyle.Render(sb.String())
	}
	sb.WriteString(ui.TitleStyle.Render("QQ 音乐 · 微信扫码登录"))
	sb.WriteString("\n\n")
	if m.loginQR != "" {
		sb.WriteString(m.loginQR)
	} else {
		sb.WriteString(ui.MutedStyle.Render("正在生成二维码..."))
	}
	sb.WriteString("\n")
	sb.WriteString(ui.MutedStyle.Render("请使用微信扫码，授权登录 QQ 音乐"))
	sb.WriteString("\n")
	pollHint := ""
	if m.loginPolling {
		pollHint = " · 轮询中"
	}
	sb.WriteString(ui.WarnStyle.Render("状态: " + m.loginStatus + pollHint))
	sb.WriteString("\n")
	sb.WriteString(ui.MutedStyle.Render("Esc 取消 · Ctrl+D 查看日志"))
	return ui.OverlayStyle.Render(sb.String())
}

// viewHelp 渲染快捷键帮助浮层。
func (m *Model) viewHelp() string {
	lines := []string{
		"快捷键",
		"",
		"/              聚焦搜索框",
		"Enter          搜索 / 播放选中歌曲 / 加入队列",
		"Tab            切换搜索框、队列、歌词",
		"↑/↓ 或 j/k     移动队列选择 / 滚动歌词",
		"K/J 或 Ctrl+↑↓ 调整队列顺序",
		"c              搜索 / 切换歌词",
		"d / Delete     从队列移除选中歌曲",
		"Space          播放 / 暂停（恢复的歌曲首次播放会重新解析）",
		"n / p          下一首 / 上一首",
		"+ / -          音量（榜单浮层内为 加入 / 移除 队列）",
		"b              音乐榜单（QQ 音乐 / 酷我音乐）：↑↓ 选择，Enter 进入歌曲，+/- 增删队列",
		"s              随机播放",
		"l              选择平台 / 登录（本地平台会要求选目录）",
		"r              重新扫描本地音乐目录（当前平台为本地时，底栏也会显示）",
		"?              显示 / 关闭帮助",
		"Ctrl+D         显示 / 关闭调试日志",
		"q / Ctrl+C     退出",
		"",
		"队列与音量会自动保存，下次启动自动恢复。",
	}
	// 终端较矮时先去掉空行、再去掉末尾说明，保证每条快捷键都能看到。
	limit := maxInt(8, m.height-6)
	if len(lines) > limit {
		compact := make([]string, 0, len(lines))
		for _, line := range lines {
			if line != "" {
				compact = append(compact, line)
			}
		}
		lines = compact
	}
	if len(lines) > limit {
		lines = lines[:limit]
	}
	return ui.OverlayStyle.Render(strings.Join(lines, "\n"))
}

// viewDebug 渲染调试日志浮层，显示最近若干条日志与日志文件路径。
func (m *Model) viewDebug() string {
	lines := []string{"调试日志 (Ctrl+D 关闭)", ""}
	if m.debugLog == nil {
		lines = append(lines, "日志未初始化")
	} else {
		latest := m.debugLog.Lines(14)
		if len(latest) == 0 {
			lines = append(lines, "暂无日志")
		}
		for _, line := range latest {
			lines = append(lines, ui.Truncate(line, maxInt(20, m.width-12)))
		}
	}
	lines = append(lines, "", "文件: "+m.paths.DebugLogFile)
	return ui.OverlayStyle.Render(strings.Join(lines, "\n"))
}

// submitSearchCmd 发起一次歌曲搜索（异步执行，结果通过 searchMsg 回到 Update）。
func (m *Model) submitSearchCmd() tea.Cmd {
	query := strings.TrimSpace(m.search.Value())
	if query == "" {
		m.status = "请输入搜索关键词"
		return nil
	}
	m.searchQuery = query
	m.searchLoading = true
	m.searchOpen = true
	m.searchErr = ""
	m.status = "搜索中..."
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		songs, err := m.provider.Search(ctx, query, music.SearchSongs, 20)
		return searchMsg{query: query, songs: songs, err: err}
	}
}

// enqueueAndPlay 把曲目追加到队列末尾（原有歌曲一首不删），
// 然后切到本次新加入的第一首播放。已经是队列里的曲目会被跳过。
func (m *Model) enqueueAndPlay(songs []music.Song) tea.Cmd {
	if len(songs) == 0 {
		return nil
	}
	var firstNew *music.Song
	for _, song := range songs {
		if m.queueHasSong(song) {
			continue
		}
		m.queue = append(m.queue, song)
		if firstNew == nil {
			copied := song
			firstNew = &copied
		}
	}
	if firstNew == nil {
		return nil
	}
	m.markQueueDirty()
	for i := range m.queue {
		if m.queue[i].Key() != firstNew.Key() {
			continue
		}
		m.queueCursor = i
		return m.playSong(m.queue[i])
	}
	return nil
}

// playSong 开始播放一首歌：重置当前曲目相关状态，优先读取本地歌词缓存，
// 然后并发地解析音频地址、拉取歌词、获取封面。
func (m *Model) playSong(song music.Song) tea.Cmd {
	m.current = &song
	m.currentLoaded = false
	m.lyrics = nil
	m.lyricErr = ""
	m.coverArt = nil
	m.coverData = nil
	m.coverArtSize = [2]int{}
	m.waveFrames = nil
	m.lyricScroll = 0
	m.stream = nil
	m.streamKbps = 0
	m.streamProbed = ""
	m.position = 0
	m.duration = song.Duration
	m.playing = true
	m.status = "解析音频地址..."
	m.markQueueDirty()

	// 之前存过的歌词立即使用，避免已缓存的歌在面板上闪一下「暂无歌词」。
	if stored, ok := m.lyricBook.Get(song.Key()); ok {
		m.lyrics = lyricFromStored(stored)
	}
	return tea.Batch(m.audioCmd(song), m.lyricsCmd(song), m.coverCmd(song))
}

// lyricFromStored 用本地缓存的原始 LRC 重建歌词对象，手动选择的会额外标注。
func lyricFromStored(stored config.StoredLyric) *music.Lyrics {
	lyrics := liblyric.Build(stored.LRC, stored.Translation)
	lyrics.Raw = stored.LRC
	lyrics.RawTranslation = stored.Translation
	lyrics.Origin = stored.Title
	if stored.Manual {
		lyrics.Origin = strings.TrimSpace(lyrics.Origin + " · 手动")
	}
	return lyrics
}

// persistLyric 把歌词写入本地缓存；自动匹配的结果不会覆盖用户手动选择的版本。
func (m *Model) persistLyric(lyrics *music.Lyrics, manual bool) {
	if m.current == nil || m.lyricBook == nil || lyrics == nil || lyrics.Raw == "" {
		return
	}
	if existing, ok := m.lyricBook.Get(m.current.Key()); ok && existing.Manual && !manual {
		return
	}
	stored := config.StoredLyric{
		LRC:         lyrics.Raw,
		Translation: lyrics.RawTranslation,
		Title:       lyrics.Origin,
		Manual:      manual,
		SavedAt:     time.Now().Unix(),
	}
	if err := m.lyricBook.Put(m.current.Key(), stored); err != nil {
		m.debugLog.Logf("lyric save error=%v", err)
	}
}

// providerFor 按歌曲来源选 Provider。统一队列允许混排平台，
// 播歌/歌词都必须用这首歌自己的平台解析，而不是当前选中的平台。
func (m *Model) providerFor(song music.Song) music.Provider {
	if song.Source == music.SourceLocal {
		if lp := m.local(); lp != nil {
			return lp
		}
	}
	if p := m.providers[song.Source]; p != nil {
		return p
	}
	return m.provider
}

// audioCmd 异步解析音频地址，结果通过 audioMsg 回到 Update。
// 支持 StreamProvider 的平台会顺带报出实际音质档位（非会员会自然降级），
// 其余平台退回 AudioURL，界面只显示歌名。
func (m *Model) audioCmd(song music.Song) tea.Cmd {
	key := song.Key()
	provider := m.providerFor(song)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if sp, ok := provider.(music.StreamProvider); ok {
			stream, err := sp.AudioStream(ctx, song, music.QualityAuto)
			if err != nil {
				return audioMsg{key: key, err: err}
			}
			return audioMsg{key: key, url: stream.URL, stream: stream}
		}
		url, err := provider.AudioURL(ctx, song, music.QualityAuto)
		return audioMsg{key: key, url: url, err: err}
	}
}

// rankingsCmd 异步拉取榜单目录；只有实现了 RankProvider 的平台才会调用。
func (m *Model) rankingsCmd() tea.Cmd {
	rp, ok := m.provider.(music.RankProvider)
	if !ok {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		lists, err := rp.Rankings(ctx)
		return rankingsMsg{rankings: lists, err: err}
	}
}

// rankingSongsCmd 异步拉取某个榜单的歌曲。
func (m *Model) rankingSongsCmd(id string) tea.Cmd {
	rp, ok := m.provider.(music.RankProvider)
	if !ok {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		songs, err := rp.RankingSongs(ctx, id)
		return rankingSongsMsg{id: id, songs: songs, err: err}
	}
}

// moveRankCursor 在榜单目录里循环移动光标。
func (m *Model) moveRankCursor(delta int) {
	if len(m.rankings) == 0 {
		return
	}
	m.rankCursor += delta
	if m.rankCursor < 0 {
		m.rankCursor = len(m.rankings) - 1
	}
	if m.rankCursor >= len(m.rankings) {
		m.rankCursor = 0
	}
}

// moveRankSong 在当前榜单歌曲里循环移动光标。
func (m *Model) moveRankSong(delta int) {
	if len(m.rankSongs) == 0 {
		return
	}
	m.rankSongCursor += delta
	if m.rankSongCursor < 0 {
		m.rankSongCursor = len(m.rankSongs) - 1
	}
	if m.rankSongCursor >= len(m.rankSongs) {
		m.rankSongCursor = 0
	}
}

// queueHasSong 判断曲目是否已在队列里（按平台:ID 去重）。
func (m *Model) queueHasSong(song music.Song) bool {
	for _, queued := range m.queue {
		if queued.Key() == song.Key() {
			return true
		}
	}
	return false
}

// removeQueueKey 从队列移除指定曲目；正在播放的会同时停掉。
func (m *Model) removeQueueKey(key string) {
	for i, song := range m.queue {
		if song.Key() != key {
			continue
		}
		m.queue = append(m.queue[:i], m.queue[i+1:]...)
		if m.queueCursor >= len(m.queue) {
			m.queueCursor = maxInt(0, len(m.queue)-1)
		}
		if m.current != nil && m.current.Key() == key && m.player != nil {
			m.current = nil
			m.currentLoaded = false
			_ = m.player.Stop()
		}
		m.markQueueDirty()
		return
	}
}

// lyricsCmd 异步拉取歌词；如果启动时已经从缓存恢复，则不再请求网络。
func (m *Model) lyricsCmd(song music.Song) tea.Cmd {
	key := song.Key()
	if m.lyrics != nil {
		// 已经用本地缓存恢复过歌词，无需再请求。
		return nil
	}
	provider := m.providerFor(song)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		lyrics, err := provider.Lyrics(ctx, song)
		return lyricsMsg{key: key, lyrics: lyrics, err: err}
	}
}

// coverCmd 异步获取封面字节（优先读本地缓存，未命中再下载）。
func (m *Model) coverCmd(song music.Song) tea.Cmd {
	key := song.Key()
	url := song.CoverURL
	store := m.coverStore

	// 本地曲目优先用文件内嵌封面，它比同目录图片更贴合这首歌。
	var embedded func() ([]byte, error)
	if lp := m.local(); lp != nil && song.Source == music.SourceLocal {
		target := song
		embedded = func() ([]byte, error) { return lp.CoverData(target) }
	}

	// 本地曲目最后一档兜底：到酷我搜同名歌曲，借用它的专辑封面。
	var onlineFallback func() string
	if song.Source == music.SourceLocal {
		if kuwoProvider, ok := m.providers[music.SourceKuwo]; ok && kuwoProvider != nil {
			target := song
			onlineFallback = func() string {
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				query := strings.TrimSpace(target.Title + " " + target.Artist)
				results, err := kuwoProvider.Search(ctx, query, music.SearchSongs, 5)
				if err != nil {
					return ""
				}
				for _, candidate := range results {
					if candidate.CoverURL == "" {
						continue
					}
					// 标题对不上就跳过，避免用翻唱的封面。
					if locallib.TitlesMatch(candidate.Title, target.Title) {
						return candidate.CoverURL
					}
				}
				return ""
			}
		}
	}

	// fetch 统一处理「取回字节并写入缓存」。
	save := func(data []byte) tea.Msg {
		if store != nil {
			_ = store.Write(key, data)
		}
		return coverMsg{key: key, data: data}
	}

	return func() tea.Msg {
		// 1) 本地缓存
		if store != nil {
			if data, ok := store.Read(key); ok {
				return coverMsg{key: key, data: data}
			}
		}
		// 2) 文件内嵌封面
		if embedded != nil {
			if data, err := embedded(); err == nil && len(data) > 0 {
				return save(data)
			}
		}
		// 3) 平台给的地址（本地是同目录图片，其它平台是专辑图）
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if strings.TrimSpace(url) != "" {
			if data, err := cover.Fetch(ctx, url); err == nil && len(data) > 0 {
				return save(data)
			}
		}
		// 4) 本地曲目再向酷我要一张封面
		if onlineFallback != nil {
			if remote := onlineFallback(); remote != "" {
				if data, err := cover.Fetch(ctx, remote); err == nil && len(data) > 0 {
					return save(data)
				}
			}
		}
		if strings.TrimSpace(url) == "" {
			return coverMsg{key: key, err: fmt.Errorf("no cover url")}
		}
		return coverMsg{key: key, err: fmt.Errorf("cover fetch failed")}
	}
}

// coverSize 返回封面占用的字符格尺寸。20×10 个字符格等于 20×20 像素，
// 比 14×14 多一倍细节，宽度仍比最初的 28 列窄；配合 Lanczos3 缩放，
// 小尺寸下也能保留轮廓而不是色块拼图。
func (m *Model) coverSize() (int, int) {
	if m.kittyEnabled {
		// 真图片占据每个字符格的完整像素区域，视觉上比半块大一圈；
		// 缩到 80% 后与歌名那行更协调。
		return 16, 8
	}
	return 20, 10
}

// renderCover 用缓存的图片字节重新渲染 ANSI 封面块，窗口尺寸变化时会重新执行。
func (m *Model) renderCover() {
	if len(m.coverData) == 0 {
		m.coverArt = nil
		return
	}
	cols, rows := m.coverSize()
	if m.kittyEnabled {
		// 先删掉终端里的旧图，再传新图；序列直接写 stdout，
		// 不经过 View()，避免每次重绘都重新传输几十 KB。
		seq := cover.KittyDelete() + cover.KittyTransmit(m.coverData, cols, rows)
		if cover.KittyNeedsTmuxWrap() {
			seq = cover.WrapTmux(seq)
		}
		if seq != "" {
			if m.debugLog != nil {
				m.debugLog.Logf("kitty transmit cols=%d rows=%d bytes=%d tmux=%v",
					cols, rows, len(seq), cover.KittyNeedsTmuxWrap())
			}
			_, _ = os.Stdout.Write([]byte(seq))
		}
		// 占位符是普通文本：Bubble Tea 的重绘和光标定位都不需要特殊处理。
		m.coverArt = cover.KittyPlaceholders(cols, rows)
		m.coverArtSize = [2]int{cols, rows}
		return
	}
	art, err := cover.Decode(m.coverData, cols, rows)
	if err != nil {
		m.coverArt = nil
		return
	}
	m.coverArt = cover.Render(art)
	m.coverArtSize = [2]int{cols, rows}
}

// waveCmd 异步生成或读取波形包络；缓存键带版本号，避免旧格式数据被误用。
func (m *Model) waveCmd(song music.Song, audioURL string) tea.Cmd {
	key := song.Key()
	// 缓存键带版本号：旧版本在这里存的是整曲粗略峰值，
	// 不能被误当成新的逐帧包络读取。
	cacheKey := key + "|frames-v3"
	store := m.waveStore
	return func() tea.Msg {
		if store != nil {
			if data, ok := store.Read(cacheKey); ok {
				if frames, err := wave.Decode(data); err == nil {
					return waveMsg{key: key, frames: frames, rate: wave.FrameRate}
				}
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		frames, err := wave.Frames(ctx, audioURL, 900)
		if err != nil {
			return waveMsg{key: key, err: err}
		}
		if store != nil {
			_ = store.Write(cacheKey, wave.Encode(frames))
		}
		return waveMsg{key: key, frames: frames, rate: wave.FrameRate}
	}
}

// openLyricSearch 打开歌词搜索弹窗，默认把「歌名 + 歌手」填进输入框并立即搜索。
func (m *Model) openLyricSearch() tea.Cmd {
	if _, ok := m.provider.(music.LyricProvider); !ok {
		m.status = "当前平台不支持歌词搜索"
		return nil
	}
	if m.current == nil {
		m.status = "先播放一首歌再搜索歌词"
		return nil
	}
	m.lyricSearchOpen = true
	m.lyricSearchErr = ""
	m.lyricSearchResults = nil
	m.lyricSearchCursor = 0
	m.lyricPicking = false
	query := strings.TrimSpace(m.current.Title + " " + m.current.Artist)
	m.lyricSearchInput.SetValue(query)
	m.search.Blur()
	_ = m.lyricSearchInput.Focus()
	m.lyricSearchQuery = query
	m.lyricSearchLoading = true
	m.status = "搜索歌词..."
	return m.lyricSearchCmd()
}

// closeLyricSearch 关闭歌词搜索弹窗，并把焦点交回搜索框。
func (m *Model) closeLyricSearch() {
	m.lyricSearchOpen = false
	m.lyricSearchInput.Blur()
	if m.focus == focusSearch {
		_ = m.search.Focus()
	}
}

// lyricSearchCmd 异步搜索歌词候选。
func (m *Model) lyricSearchCmd() tea.Cmd {
	searcher, ok := m.provider.(music.LyricProvider)
	if !ok {
		return nil
	}
	query := m.lyricSearchQuery
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cands, err := searcher.SearchLyrics(ctx, query)
		return lyricSearchMsg{query: query, cands: cands, err: err}
	}
}

// lyricPickCmd 异步加载用户选中的那份歌词，成功后写入本地缓存。
func (m *Model) lyricPickCmd(cand music.LyricCandidate) tea.Cmd {
	searcher, ok := m.provider.(music.LyricProvider)
	if !ok || m.current == nil {
		return nil
	}
	key := m.current.Key()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		lyrics, err := searcher.LyricsFor(ctx, cand)
		return lyricPickedMsg{song: key, lyrics: lyrics, err: err}
	}
}

// moveLyricCursor 移动歌词候选光标，首尾循环。
func (m *Model) moveLyricCursor(delta int) {
	if len(m.lyricSearchResults) == 0 {
		return
	}
	m.lyricSearchCursor += delta
	if m.lyricSearchCursor < 0 {
		m.lyricSearchCursor = len(m.lyricSearchResults) - 1
	}
	if m.lyricSearchCursor >= len(m.lyricSearchResults) {
		m.lyricSearchCursor = 0
	}
}

// nextCmd 切到下一首；随机模式开启时随机挑选。
func (m *Model) nextCmd() tea.Cmd {
	if len(m.queue) == 0 {
		m.status = "队列为空，按 / 搜索歌曲"
		return nil
	}
	if m.shuffle && len(m.queue) > 1 {
		m.queueCursor = rand.Intn(len(m.queue))
	} else {
		m.queueCursor = (m.queueCursor + 1) % len(m.queue)
	}
	return m.playSong(m.queue[m.queueCursor])
}

// prevCmd 切到上一首。
func (m *Model) prevCmd() tea.Cmd {
	if len(m.queue) == 0 {
		return nil
	}
	m.queueCursor = (m.queueCursor - 1 + len(m.queue)) % len(m.queue)
	return m.playSong(m.queue[m.queueCursor])
}

// startLoginCmd 打开登录浮层并异步创建扫码会话。
func (m *Model) startLoginCmd() tea.Cmd {
	m.loginOpen = true
	m.loginStatus = "正在生成二维码..."
	m.loginQR = ""
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		session, err := m.provider.CreateLogin(ctx)
		return loginCreatedMsg{session: session, err: err}
	}
}

// checkLoginCmd 轮询扫码状态；二维码过期时直接返回过期结果，不再请求接口。
func (m *Model) checkLoginCmd() tea.Cmd {
	if m.loginSession == nil {
		return nil
	}
	if time.Now().After(m.loginSession.ExpiresAt) {
		return func() tea.Msg {
			return loginCheckedMsg{result: &music.LoginResult{Status: music.LoginExpired, Message: "二维码已过期"}}
		}
	}
	session := m.loginSession
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		result, err := m.provider.CheckLogin(ctx, session)
		return loginCheckedMsg{result: result, err: err}
	}
}

// tickCmd 生成下一次 tick：播放中 120ms（示波器要够流畅），暂停或空闲时退到 300ms 省资源。
func (m *Model) tickCmd() tea.Cmd {
	interval := 300 * time.Millisecond
	if m.playing {
		interval = 120 * time.Millisecond
	}
	return tea.Tick(interval, func(t time.Time) tea.Msg {
		return tickMsg{t: t}
	})
}

// maxInt 返回两个整数中的较大值。
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// minInt 返回两个整数中的较小值。
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// absInt 返回整数的绝对值（用于比较声明码率与实测码率的差值）。
func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

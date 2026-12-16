// Package settings 负责读取用户可编辑的配置文件。
//
// 格式统一为 INI 风格（section + key = value），只是扩展名按平台区分：
// Windows 用 config.ini，macOS/Linux 用 mmusic.conf。
// 解析器自己实现，不引入第三方依赖。
//
// 加载顺序（后者覆盖前者）：
//
//	系统级  →  用户级  →  环境变量  →  命令行参数
//
// 系统级路径：Windows 为 %ProgramData%\MMusicTUI\config.ini，
// macOS/Linux 为 /etc/mmusic.conf（若不可读则静默跳过）。
// 用户级路径：Windows 为 %AppData%\MMusicTUI\config.ini，
// macOS/Linux 为 ~/.config/mmusic.conf。
package settings

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Config 是所有可配置项。零值表示未设置，由 Resolve 决定最终值。
type Config struct {
	// MCPEnabled 控制是否在播放器进程内启动 MCP HTTP server。
	MCPEnabled *bool
	// MCPPort 是 MCP HTTP server 监听的端口，0 表示自动挑选。
	MCPPort int
	// MCPHost 是监听地址，默认只监听本机。
	MCPHost string
	// MPVPath 是 mpv 可执行文件路径，空表示从 PATH 查找。
	MPVPath string
	// AudioOutput 是传给 mpv 的 --ao 值，空表示不设置。
	AudioOutput string
	// ControlSocket 是控制通道地址，空表示用默认位置。
	ControlSocket string
}

// Defaults 是内置默认值。
func Defaults() Config {
	enabled := true
	return Config{
		MCPEnabled: &enabled,
		MCPPort:    7777,
		MCPHost:    "127.0.0.1",
	}
}

// File 是解析后的键值集合，保留原始大小写无关的匹配。
type File struct {
	values map[string]string
	order  []string
}

// NewFile 返回空的文件集合。
func NewFile() *File {
	return &File{values: map[string]string{}}
}

// Get 返回键对应的值，键大小写不敏感；不存在返回空串。
func (f *File) Get(key string) string {
	if f == nil {
		return ""
	}
	return f.values[strings.ToLower(strings.TrimSpace(key))]
}

// Set 写入一个键，键会被规范成小写。
func (f *File) Set(key, value string) {
	if f == nil {
		return
	}
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return
	}
	if _, ok := f.values[k]; !ok {
		f.order = append(f.order, k)
	}
	f.values[k] = strings.TrimSpace(value)
}

// Has 判断键是否存在。Get 无法区分「不存在」和「值为空」，需要时用这个。
func (f *File) Has(key string) bool {
	if f == nil {
		return false
	}
	_, ok := f.values[strings.ToLower(strings.TrimSpace(key))]
	return ok
}

// Keys 返回所有出现过的键（按写入顺序）。
func (f *File) Keys() []string {
	if f == nil {
		return nil
	}
	return f.order
}

// Parse 解析 INI 风格文本。section 用 [name] 标注，
// 键名会带上 section 前缀（section.key）；无 section 的键直接用原名。
// 注释以 # 或 ; 开头。支持 key = value、key: value、key=value。
func Parse(text string) *File {
	f := NewFile()
	scanner := bufio.NewScanner(strings.NewReader(text))
	section := ""
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		key, value, ok := splitKeyValue(line)
		if !ok {
			continue
		}
		if section != "" {
			key = section + "." + key
		}
		f.Set(key, value)
	}
	return f
}

// splitKeyValue 在第一个 = 或 : 处切分，兼容 "key = value" 与 "key: value"。
func splitKeyValue(line string) (key, value string, ok bool) {
	idx := -1
	for i := 0; i < len(line); i++ {
		if line[i] == '=' || line[i] == ':' {
			idx = i
			break
		}
	}
	if idx <= 0 {
		return "", "", false
	}
	key = strings.TrimSpace(line[:idx])
	value = strings.TrimSpace(line[idx+1:])
	// 去掉行尾注释，但不要动引号内的内容。
	value = stripInlineComment(value)
	// 去掉成对引号。
	if len(value) >= 2 {
		if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
			value = value[1 : len(value)-1]
		}
	}
	if key == "" {
		return "", "", false
	}
	return key, value, true
}

// stripInlineComment 去掉不在引号内的行尾注释。
// 只有当 # 或 ; 出现在值开头，或前面是空白时才当作注释，
// 这样 "path = C:\Program Files\mpv # 播放器" 里的路径不会被截断，
// 而 "port = 7777 # 默认端口" 仍能正确剥离注释。
func stripInlineComment(value string) string {
	inQuote := byte(0)
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case inQuote != 0:
			if c == inQuote {
				inQuote = 0
			}
		case c == '"' || c == '\'':
			inQuote = c
		case c == '#' || c == ';':
			if i == 0 || value[i-1] == ' ' || value[i-1] == '\t' {
				return strings.TrimSpace(value[:i])
			}
		}
	}
	return value
}

// SystemPath 返回系统级配置文件路径；无法确定时返回空串。
func SystemPath() string {
	switch runtime.GOOS {
	case "windows":
		dir := os.Getenv("ProgramData")
		if dir == "" {
			return ""
		}
		return filepath.Join(dir, "MMusicTUI", "config.ini")
	case "darwin", "linux":
		return "/etc/mmusic.conf"
	default:
		return ""
	}
}

// UserPath 返回用户级配置文件路径；无法确定时返回空串。
// macOS 与 Linux 一致走 XDG 风格（~/.config/mmusic.conf），
// 便于同一份配置在不同系统间复用。
func UserPath() string {
	switch runtime.GOOS {
	case "windows":
		dir := os.Getenv("AppData")
		if dir == "" {
			return ""
		}
		return filepath.Join(dir, "MMusicTUI", "config.ini")
	case "darwin", "linux":
		dir := os.Getenv("XDG_CONFIG_HOME")
		if dir == "" {
			home, err := os.UserHomeDir()
			if err != nil || home == "" {
				return ""
			}
			dir = filepath.Join(home, ".config")
		}
		return filepath.Join(dir, "mmusic.conf")
	default:
		return ""
	}
}

// LoadFile 读取并解析一个配置文件；文件不存在或读不了时返回空集合。
func LoadFile(path string) *File {
	f := NewFile()
	if path == "" {
		return f
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return f
	}
	return Parse(string(data))
}

// Load 按分层顺序加载配置：系统级 → 用户级 → 环境变量。
// 环境变量名见各 Env 常量。
func Load() (Config, *File, error) {
	cfg := Defaults()
	merged := NewFile()

	for _, p := range []string{SystemPath(), UserPath()} {
		f := LoadFile(p)
		for _, k := range f.Keys() {
			merged.Set(k, f.Get(k))
		}
	}

	applyFile(&cfg, merged)
	applyEnv(&cfg)
	return cfg, merged, nil
}

// applyFile 用配置文件里的值覆盖默认配置。
func applyFile(cfg *Config, f *File) {
	if f == nil {
		return
	}
	if v := f.Get("mcp.enabled"); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			cfg.MCPEnabled = &b
		}
	}
	if v := f.Get("mcp.port"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 65535 {
			cfg.MCPPort = n
		}
	}
	if v := f.Get("mcp.host"); v != "" {
		cfg.MCPHost = v
	}
	if v := f.Get("mpv.path"); v != "" {
		cfg.MPVPath = v
	}
	if v := f.Get("audio.output"); v != "" {
		cfg.AudioOutput = v
	}
	if v := f.Get("control.socket"); v != "" {
		cfg.ControlSocket = v
	}
}

// 环境变量名。
const (
	EnvMCPEnabled = "MUSIC_TUI_MCP"
	EnvMCPPort    = "MUSIC_TUI_MCP_PORT"
	EnvMCPHost    = "MUSIC_TUI_MCP_HOST"
	EnvMPVPath    = "MUSIC_TUI_MPV"
	EnvAudioOut   = "MUSIC_TUI_AO"
	EnvEndpoint   = "MUSIC_TUI_ENDPOINT"
)

// applyEnv 用环境变量覆盖配置。
func applyEnv(cfg *Config) {
	if v := strings.TrimSpace(os.Getenv(EnvMCPEnabled)); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			cfg.MCPEnabled = &b
		}
	}
	if v := strings.TrimSpace(os.Getenv(EnvMCPPort)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 65535 {
			cfg.MCPPort = n
		}
	}
	if v := strings.TrimSpace(os.Getenv(EnvMCPHost)); v != "" {
		cfg.MCPHost = v
	}
	if v := strings.TrimSpace(os.Getenv(EnvMPVPath)); v != "" {
		cfg.MPVPath = v
	}
	if v := strings.TrimSpace(os.Getenv(EnvAudioOut)); v != "" {
		cfg.AudioOutput = v
	}
	if v := strings.TrimSpace(os.Getenv(EnvEndpoint)); v != "" {
		cfg.ControlSocket = v
	}
}

// IsMCPEnabled 返回最终是否启用内置 MCP server。
func (c Config) IsMCPEnabled() bool {
	if c.MCPEnabled == nil {
		return true
	}
	return *c.MCPEnabled
}

// WriteUserTemplate 在用户级配置路径写入一份带注释的模板。
// 已存在的文件不会被覆盖，避免冲掉用户已有配置。
func WriteUserTemplate() (string, error) {
	path := UserPath()
	if path == "" {
		return "", os.ErrNotExist
	}
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(Template), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// UpdateUser 读出用户级配置文件，交给 mutate 修改后写回。
// 文件不存在时以模板为基础，保留注释说明。
// mutate 返回 error 时放弃写入。
func UpdateUser(mutate func(f *File) error) error {
	path := UserPath()
	if path == "" {
		return os.ErrNotExist
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	var f *File
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		f = Parse(string(data))
	case errors.Is(err, os.ErrNotExist):
		f = Parse(Template)
	default:
		return err
	}

	if err := mutate(f); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(f.RenderTemplate()), 0o600)
}

// RenderTemplate 以内置模板为骨架渲染配置文件。
// 模板里的注释说明原样保留，只把值换成当前的，
// 模板里没有的键与 section 追加在后面。
// 用户拿到手的配置文件始终带说明，不用猜每个选项是干什么的。
func (f *File) RenderTemplate() string {
	if f == nil {
		return ""
	}

	known := map[string]bool{}
	for _, key := range templateKeys {
		known[key] = true
	}

	lines := strings.Split(Template, "\n")
	section := ""
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			section = strings.ToLower(strings.TrimSpace(trimmed[1 : len(trimmed)-1]))
			continue
		}
		key, _, ok := splitKeyValue(trimmed)
		if !ok || section == "" {
			continue
		}
		full := section + "." + key
		if !f.Has(full) {
			// 文件里没这个键，保留模板原样。
			continue
		}
		value := f.Get(full)
		if value == "" {
			continue
		}
		// 值和模板一致就不用改，保留原来的注释上下文。
		if templateValue(full) == value {
			continue
		}
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		lines[i] = indent + key + " = " + value
	}

	var b strings.Builder
	b.WriteString(strings.Join(lines, "\n"))
	if !strings.HasSuffix(b.String(), "\n") {
		b.WriteString("\n")
	}

	// 模板里没有的键与 section 补在后面，避免用户的手写项丢失。
	bySection := map[string][]string{}
	var order []string
	for _, key := range f.Keys() {
		if known[key] {
			continue
		}
		sec := sectionOf(key)
		if _, ok := bySection[sec]; !ok {
			order = append(order, sec)
		}
		bySection[sec] = append(bySection[sec], key)
	}
	if len(order) > 0 {
		b.WriteString("\n# 以下是模板之外的自定义项\n")
		for _, sec := range order {
			if sec != "" {
				b.WriteString("[" + sec + "]\n")
			}
			for _, key := range bySection[sec] {
				b.WriteString(localName(key) + " = " + f.Get(key) + "\n")
			}
		}
	}
	return b.String()
}

// templateKeys 是模板里出现过的全部键。
var templateKeys = []string{
	"mcp.enabled", "mcp.port", "mcp.host",
	"mpv.path", "audio.output", "control.socket",
}

// templateValue 返回模板里某个键的默认值。
func templateValue(key string) string {
	return templateParsed.Get(key)
}

// templateParsed 是模板的解析结果，避免每次都重新解析。
var templateParsed = Parse(Template)

// sectionOf 返回键所属的 section；没有点号时返回空串。
func sectionOf(key string) string {
	if idx := strings.LastIndex(key, "."); idx > 0 {
		return key[:idx]
	}
	return ""
}

// localName 返回去掉 section 前缀后的键名。
func localName(key string) string {
	if idx := strings.LastIndex(key, "."); idx > 0 && idx < len(key)-1 {
		return key[idx+1:]
	}
	return key
}

// Template 是配置文件的模板内容。
const Template = `# MMusicTUI 配置文件
#
# 本文件是可选的，删掉也能正常运行（会用默认值）。
# 修改后重启播放器生效。

[mcp]
# 是否在播放器进程内启动 MCP HTTP server，让 AI 客户端直接控制播放器。
# 设为 false 则只保留命令行方式。
enabled = true

# MCP HTTP server 监听的端口。设为 0 表示自动挑选一个空闲端口。
port = 7777

# 监听地址。默认只允许本机访问，改动有安全风险。
host = 127.0.0.1

[mpv]
# mpv 可执行文件的完整路径。留空则从 PATH 里找。
path =

[audio]
# 传给 mpv 的 --ao 参数。留空表示用系统默认。
# 无音频设备的环境可以设成 null。
output =

[control]
# 控制通道（CLI 与 MCP 共用）的地址。留空则用默认位置。
socket =
`

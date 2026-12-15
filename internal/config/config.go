// Package config 负责本地持久化：Cookie、队列、偏好设置以及 IPC 端点与日志路径。
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	appDirName     = "music-tui"
	cookieFileName = "cookies.json"
	queueFileName  = "queue.json"
)

// Paths 汇总应用用到的所有文件系统位置。
type Paths struct {
	Dir          string // 应用数据根目录
	CookieFile   string // 各平台 Cookie（0600 JSON）
	QueueFile    string // QQ 平台的旧队列文件（兼容保留）
	QueueAllFile string // 跨平台统一队列（当前使用）
	SettingsFile string // 偏好设置（当前平台等）
	LyricDir     string // 歌词缓存目录
	CoverDir     string // 封面缓存目录
	WaveDir      string // 波形缓存目录
	MPVEndpoint  string // mpv IPC 端点：Unix socket 文件，或 Windows 命名管道
	MPVLogFile   string // mpv 自身日志
	DebugLogFile string // 应用调试日志
}

// ResolvePaths 定位应用数据目录（macOS 下为 ~/Library/Application Support/music-tui），
// 创建目录及其 lyrics/covers/wave 子目录，并返回所有用到的文件路径。
func ResolvePaths() (Paths, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return Paths{}, fmt.Errorf("resolve user config dir: %w", err)
	}
	dir := filepath.Join(base, appDirName)
	subdirs := []string{"lyrics", "covers", "wave"}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Paths{}, fmt.Errorf("create config dir: %w", err)
	}
	for _, sub := range subdirs {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return Paths{}, fmt.Errorf("create cache dir %s: %w", sub, err)
		}
	}
	// mpv 的 JSON IPC 在 Unix 上是 socket 文件，在 Windows 上只能是命名管道。
	// 管道名带上 PID，避免多个实例互相抢占同一条管道。
	endpoint := filepath.Join(dir, "mpv.sock")
	if runtime.GOOS == "windows" {
		endpoint = fmt.Sprintf(`\\.\pipe\music-tui-%d`, os.Getpid())
	}

	return Paths{
		Dir:          dir,
		CookieFile:   filepath.Join(dir, cookieFileName),
		QueueFile:    filepath.Join(dir, queueFileName),
		QueueAllFile: filepath.Join(dir, "queue-all.json"),
		SettingsFile: filepath.Join(dir, "settings.json"),
		LyricDir:     filepath.Join(dir, "lyrics"),
		CoverDir:     filepath.Join(dir, "covers"),
		WaveDir:      filepath.Join(dir, "wave"),
		MPVEndpoint:  endpoint,
		MPVLogFile:   filepath.Join(dir, "mpv.log"),
		DebugLogFile: filepath.Join(dir, "debug.log"),
	}, nil
}

// replaceFile 原子替换目标文件。
// Windows 上杀毒软件或索引服务可能短暂占用目标文件，让 Rename 返回
// sharing violation；Unix 上同名覆盖是原子操作，重试只在出错时发生。
func replaceFile(tmp, target string) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if err = os.Rename(tmp, target); err == nil {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return err
}

// CookieStore 用一个权限 0600 的 JSON 文件保存各平台的 Cookie。
type CookieStore struct {
	mu      sync.RWMutex
	path    string
	cookies map[string]string
}

// NewCookieStore 从磁盘加载各平台的 Cookie（JSON）。
// 文件不存在时视为空仓库而不是错误；读取后会把权限收紧到 0600。
func NewCookieStore(path string) (*CookieStore, error) {
	s := &CookieStore{path: path, cookies: make(map[string]string)}
	data, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(data, &s.cookies); err != nil {
			return nil, fmt.Errorf("parse cookie file %s: %w", path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read cookie file %s: %w", path, err)
	}
	// 收紧旧版本或其他工具创建时留下的宽松权限。
	_ = os.Chmod(path, 0o600)
	return s, nil
}

// Get 返回某个平台的原始 Cookie 字符串，未登录时返回空串。
func (s *CookieStore) Get(source string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cookies[strings.ToLower(strings.TrimSpace(source))]
}

// Has 判断某平台是否已保存非空 Cookie。
func (s *CookieStore) Has(source string) bool {
	return strings.TrimSpace(s.Get(source)) != ""
}

// Set 更新某平台的 Cookie 并原子落盘；cookie 为空表示清除该平台登录态。
func (s *CookieStore) Set(source, cookie string) error {
	source = strings.ToLower(strings.TrimSpace(source))
	if source == "" {
		return fmt.Errorf("empty cookie source")
	}
	s.mu.Lock()
	if strings.TrimSpace(cookie) == "" {
		delete(s.cookies, source)
	} else {
		s.cookies[source] = cookie
	}
	s.mu.Unlock()
	return s.save()
}

// Sources 返回已保存 Cookie 的平台名列表（按字典序）。
func (s *CookieStore) Sources() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.cookies))
	for k := range s.cookies {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// save 是内部方法：先写临时文件再 rename，保证不会写坏已有 Cookie，权限固定 0600。
func (s *CookieStore) save() error {
	s.mu.RLock()
	data, err := json.MarshalIndent(s.cookies, "", "  ")
	s.mu.RUnlock()
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write cookie file: %w", err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return fmt.Errorf("chmod cookie file: %w", err)
	}
	if err := replaceFile(tmp, s.path); err != nil {
		return fmt.Errorf("replace cookie file: %w", err)
	}
	return nil
}

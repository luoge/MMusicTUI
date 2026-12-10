// Package debug 提供一个只追加的小日志，并维护内存环形缓冲。
// 登录与接口的诊断信息写到这里，排查问题时不用离开 TUI。
package debug

import (
	"fmt"
	"os"
	"sync"
	"time"
)

const maxLines = 200

// Logger 把带时间戳的日志写入文件，同时在内存里保留最近若干条供界面展示。
type Logger struct {
	mu    sync.Mutex
	path  string
	lines []string
}

// New 创建调试日志：同时写入文件与内存环形缓冲，供 TUI 里的日志浮层读取。
func New(path string) (*Logger, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	_ = f.Close()
	return &Logger{path: path, lines: make([]string, 0, maxLines)}, nil
}

// Logf 写一条带时间戳的日志；不打印 Cookie 等敏感信息由调用方负责。
func (l *Logger) Logf(format string, args ...any) {
	if l == nil {
		return
	}
	line := fmt.Sprintf("%s %s", time.Now().Format("15:04:05.000"), fmt.Sprintf(format, args...))
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
	if len(l.lines) > maxLines {
		l.lines = append([]string(nil), l.lines[len(l.lines)-maxLines:]...)
	}
	if f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		_, _ = fmt.Fprintln(f, line)
		_ = f.Close()
	}
}

// Lines 返回最近 n 条日志，用于界面里的日志浮层。
func (l *Logger) Lines(n int) []string {
	if l == nil || n <= 0 {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if n > len(l.lines) {
		n = len(l.lines)
	}
	return append([]string(nil), l.lines[len(l.lines)-n:]...)
}

package control

import (
	"path/filepath"
	"runtime"
)

// Endpoint 返回控制通道地址。
// Unix 用数据目录里的固定 socket 文件；Windows 用固定命名管道，
// 这样 CLI 不需要知道 TUI 的 PID 就能找到它。
func Endpoint(configDir string) string {
	if runtime.GOOS == "windows" {
		return `\\.\pipe\music-tui-control`
	}
	return filepath.Join(configDir, "control.sock")
}

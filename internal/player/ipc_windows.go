//go:build windows

package player

import (
	"fmt"
	"io"
	"time"

	"github.com/Microsoft/go-winio"
)

// executableName 显式指定 mpv.exe。
// Go 的 LookPath 按 PATHEXT 顺序（.COM 在 .EXE 之前）解析，会先选中
// mpv.com —— 那是控制台版本，会去抢 TUI 所在的控制台；mpv.exe 是
// GUI 子系统、无控制台，正是我们要的。
func executableName() string { return "mpv.exe" }

// prepareEndpoint 在 Windows 上什么都不做。
// mpv 用的是命名管道（\\.\pipe\...），它随进程消失，不存在“残留文件”；
// 而 os.Remove 对管道路径会返回错误，反而会让启动直接失败。
func prepareEndpoint(string) error { return nil }

// dialEndpoint 连接 mpv 的命名管道。
// 必须走 overlapped I/O（go-winio），不能用 os.OpenFile：
// Windows 的同步管道句柄上，一个阻塞在 ReadFile 的读循环会让同一句柄的
// WriteFile 一起卡住，第一帧命令都发不出去（CI 上表现为测试超时）。
func dialEndpoint(endpoint string, timeout time.Duration) (io.ReadWriteCloser, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		// 单次最多等 200ms，剩下的交给外层循环：
		// 管道还没建好时要快速重试，已存在但忙时才需要小睡。
		attempt := 200 * time.Millisecond
		if left := time.Until(deadline); left < attempt {
			attempt = left
		}
		conn, err := winio.DialPipe(endpoint, &attempt)
		if err == nil {
			return conn, nil
		}
		lastErr = err
		time.Sleep(50 * time.Millisecond)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("timeout waiting for named pipe")
	}
	return nil, lastErr
}

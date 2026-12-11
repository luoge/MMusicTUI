//go:build windows

package player

import (
	"fmt"
	"io"
	"os"
	"time"
)

// prepareEndpoint 在 Windows 上什么都不做。
// mpv 用的是命名管道（\\.\pipe\...），它随进程消失，不存在“残留文件”；
// 而 os.Remove 对管道路径会返回错误，反而会让启动直接失败。
func prepareEndpoint(string) error { return nil }

// dialEndpoint 连接 mpv 的命名管道。
// 管道在 mpv 就绪之前并不存在，打开失败要重试而不是立刻放弃。
func dialEndpoint(endpoint string, timeout time.Duration) (io.ReadWriteCloser, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		f, err := os.OpenFile(endpoint, os.O_RDWR, 0)
		if err == nil {
			return f, nil
		}
		lastErr = err
		time.Sleep(50 * time.Millisecond)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("timeout waiting for named pipe")
	}
	return nil, lastErr
}

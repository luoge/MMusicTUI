//go:build !windows

package player

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"time"
)

// executableName 返回 mpv 的可执行文件名。
// Unix 上就是一个 PATH 里的 mpv。
func executableName() string { return "mpv" }

// prepareEndpoint 清掉上次异常退出留下的 socket 文件。
// mpv 启动时才会 bind，残留文件会让新实例无法监听同一路径。
func prepareEndpoint(endpoint string) error {
	if err := os.Remove(endpoint); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove stale mpv socket: %w", err)
	}
	return nil
}

// dialEndpoint 连接 mpv 的 Unix domain socket。
// mpv 创建 socket 文件需要几十毫秒，所以这里要重试到超时为止，
// 而不是一次失败就放弃。
func dialEndpoint(endpoint string, timeout time.Duration) (io.ReadWriteCloser, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("unix", endpoint, 200*time.Millisecond)
		if err == nil {
			return conn, nil
		}
		lastErr = err
		time.Sleep(50 * time.Millisecond)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("timeout waiting for unix socket")
	}
	return nil, lastErr
}

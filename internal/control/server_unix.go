//go:build !windows

package control

import (
	"errors"
	"net"
	"os"
	"time"
)

// Listen 在 Unix domain socket 上监听控制请求，权限收紧到只有当前用户可访问。
// 旧进程残留的 socket 文件先清掉，避免 bind 失败。
func Listen(endpoint string) (net.Listener, error) {
	if err := os.Remove(endpoint); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", endpoint)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(endpoint, 0o600)
	return listener, nil
}

// Dial 连接控制端点，带超时。
func Dial(endpoint string, timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout("unix", endpoint, timeout)
}

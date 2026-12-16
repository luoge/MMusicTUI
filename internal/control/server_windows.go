//go:build windows

package control

import (
	"net"
	"time"

	"github.com/Microsoft/go-winio"
)

// Listen 在 Windows 命名管道上监听控制请求。
func Listen(endpoint string) (net.Listener, error) {
	return winio.ListenPipe(endpoint, nil)
}

// Dial 连接命名管道，带超时；go-winio 用 overlapped I/O，读写可以并发。
func Dial(endpoint string, timeout time.Duration) (net.Conn, error) {
	return winio.DialPipe(endpoint, &timeout)
}

package mcpserver

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/mark3labs/mcp-go/server"
)

// HTTPServer 是在播放器进程内运行的 MCP HTTP server。
type HTTPServer struct {
	srv      *server.StreamableHTTPServer
	http     *http.Server
	listener net.Listener
	addr     string
	path     string
}

// StartHTTP 在 addr 上启动 MCP HTTP server。
// 端口为 0 时由系统分配；端口被占用时自动向后找一个空闲端口，
// 保证「端口固定」这个期望在多数情况下成立，又不会因此启动失败。
// 返回的 server 上带有实际监听地址，调用方应把它展示给用户。
func StartHTTP(d Dispatcher, addr string, path string) (*HTTPServer, error) {
	if path == "" {
		path = "/mcp"
	}
	listener, finalAddr, err := listenWithFallback(addr)
	if err != nil {
		return nil, err
	}

	s := server.NewMCPServer("music-tui", "0.1.0")
	// 复用同一套工具定义，避免 stdio 与 HTTP 两套实现漂移。
	registerTools(s, d)

	mcpSrv := server.NewStreamableHTTPServer(s,
		server.WithEndpointPath(path),
		// 无状态模式：不维护会话，客户端重连即可用，适合本地单用户场景。
		server.WithStateLess(true),
	)

	mux := http.NewServeMux()
	mux.Handle(path, mcpSrv)

	httpSrv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	hs := &HTTPServer{srv: mcpSrv, http: httpSrv, listener: listener, addr: finalAddr, path: path}

	go func() {
		// Serve 返回 ErrServerClosed 属于正常退出路径，忽略即可。
		_ = httpSrv.Serve(listener)
	}()
	return hs, nil
}

// Addr 返回实际监听地址，形如 127.0.0.1:7777。
func (h *HTTPServer) Addr() string { return h.addr }

// URL 返回 MCP 端点的完整 URL。
func (h *HTTPServer) URL() string {
	return fmt.Sprintf("http://%s%s", h.addr, h.path)
}

// Close 关闭 server 与监听器。
func (h *HTTPServer) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := h.http.Shutdown(ctx)
	if h.listener != nil {
		_ = h.listener.Close()
	}
	return err
}

// listenWithFallback 监听 addr；端口被占用时向后顺延最多 20 个端口。
func listenWithFallback(addr string) (net.Listener, string, error) {
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, "", fmt.Errorf("解析监听地址 %q 失败: %w", addr, err)
	}
	basePort := 0
	if _, err := fmt.Sscanf(portText, "%d", &basePort); err != nil {
		return nil, "", fmt.Errorf("解析端口 %q 失败: %w", portText, err)
	}

	var lastErr error
	for i := 0; i < 20; i++ {
		tryPort := basePort + i
		if tryPort > 65535 {
			break
		}
		l, err := net.Listen("tcp", net.JoinHostPort(host, fmt.Sprint(tryPort)))
		if err == nil {
			return l, l.Addr().String(), nil
		}
		lastErr = err
	}
	return nil, "", fmt.Errorf("端口 %d 附近的范围都不可用: %w", basePort, lastErr)
}

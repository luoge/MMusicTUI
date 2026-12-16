package app

import (
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"music-tui/internal/control"
	"music-tui/internal/mcpserver"
	"music-tui/internal/settings"
)

// startMCP 在播放器进程内启动 MCP HTTP server，
// 让 AI 客户端通过一个 URL 直接控制播放器，不需要额外进程。
// 返回的 closer 在退出时关闭；启动失败只记录日志，不影响 TUI。
func (m *Model) startMCP(cfg settings.Config, prog *tea.Program) (io.Closer, error) {
	host := cfg.MCPHost
	if host == "" {
		host = "127.0.0.1"
	}
	addr := fmt.Sprintf("%s:%d", host, cfg.MCPPort)

	dispatcher := mcpserver.DispatcherFunc(func(ctx context.Context, req control.Request) (control.Response, error) {
		return dispatchToLoop(prog, req)
	})

	srv, err := mcpserver.StartHTTP(dispatcher, addr, "/mcp")
	if err != nil {
		return nil, err
	}
	return srv, nil
}

// mcpEndpointURL 由监听地址拼出 MCP 端点 URL。
func mcpEndpointURL(addr string) string {
	return "http://" + addr + "/mcp"
}

// portFromAddr 从监听地址里取出端口号。
func portFromAddr(addr string) int {
	_, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return 0
	}
	return port
}

// mcpPortText 从 MCP URL 里取出端口，用于状态栏展示。
func mcpPortText(url string) string {
	addr := strings.TrimPrefix(strings.TrimPrefix(url, "http://"), "https://")
	// 先去掉路径部分，否则 SplitHostPort 会把 "7777/mcp" 整段当成端口。
	if idx := strings.IndexByte(addr, '/'); idx >= 0 {
		addr = addr[:idx]
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	return port
}

// rememberMCPEndpoint 把实际监听的端口写回用户级配置文件，
// 这样端口冲突换过之后，下次启动会直接用同一个端口，
// AI 客户端里的 URL 也不用改。
func rememberMCPEndpoint(port int) {
	if port <= 0 {
		return
	}
	if err := settings.UpdateUser(func(f *settings.File) error {
		f.Set("mcp.port", strconv.Itoa(port))
		return nil
	}); err != nil {
		// 写不回去不影响运行，下次启动重新探测即可。
		return
	}
}

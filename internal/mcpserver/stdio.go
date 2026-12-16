package mcpserver

import (
	"context"
	"fmt"
	"os"

	"github.com/mark3labs/mcp-go/server"

	"music-tui/internal/config"
	"music-tui/internal/control"
	"music-tui/internal/settings"
)

// ServeStdio 用 stdio 传输运行 MCP server。
// 这是给「AI 客户端要求 stdio」的场景准备的备用形态；
// 播放器内置的 HTTP 端点（StartHTTP）更省事，不需要额外进程。
func ServeStdio() error {
	endpoint := os.Getenv(settings.EnvEndpoint)
	if endpoint == "" {
		cfg, _, err := settings.Load()
		if err == nil && cfg.ControlSocket != "" {
			endpoint = cfg.ControlSocket
		} else {
			paths, err := config.ResolvePaths()
			if err != nil {
				return fmt.Errorf("无法定位配置目录: %w", err)
			}
			endpoint = control.Endpoint(paths.Dir)
		}
	}

	dispatcher := DispatcherFunc(func(ctx context.Context, req control.Request) (control.Response, error) {
		return control.Call(endpoint, req)
	})

	return server.ServeStdio(NewMCPServer(dispatcher))
}

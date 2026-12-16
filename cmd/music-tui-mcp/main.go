// music-tui-mcp 是 music-tui 的 stdio MCP server。
//
// 主程序已内置该功能（music-tui mcp），这个独立入口保留是为了
// 兼容「客户端按 command 拉起子进程」的 MCP 配置方式。
package main

import (
	"fmt"
	"os"

	"music-tui/internal/mcpserver"
)

func main() {
	if err := mcpserver.ServeStdio(); err != nil {
		fmt.Fprintln(os.Stderr, "music-tui-mcp:", err)
		os.Exit(1)
	}
}

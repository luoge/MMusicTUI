// Package main 是 music-tui 的单一入口。
//
// 一个可执行文件覆盖全部用法：
//
//	music-tui              启动播放器界面
//	music-tui ctl ...      命令行控制运行中的播放器
//	music-tui mcp          以 stdio 方式运行 MCP server
//	music-tui version      显示版本号
//
// 播放器进程内还内置了 MCP HTTP 端点（默认 http://127.0.0.1:7777/mcp），
// AI 客户端填这个 URL 就能直接控制，不需要另外起 mcp 进程。
package main

import (
	"fmt"
	"os"

	"music-tui/internal/app"
	"music-tui/internal/cli"
	"music-tui/internal/mcpserver"
)

// version 是程序版本号，由编译器在构建时通过 -ldflags 设置。
var version string

func main() {
	os.Exit(run(os.Args[1:]))
}

// run 解析子命令并分发，返回进程退出码。
func run(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "ctl":
			return cli.RunCtl(args[1:])
		case "mcp":
			if err := mcpserver.ServeStdio(); err != nil {
				fmt.Fprintln(os.Stderr, "music-tui mcp:", err)
				return 1
			}
			return 0
		case "version", "--version", "-v":
			if version == "" {
				fmt.Println("music-tui (dev)")
			} else {
				fmt.Println("music-tui " + version)
			}
			return 0
		case "help", "--help", "-h":
			cli.Usage(os.Stdout)
			return 0
		}
	}

	if err := app.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "music-tui:", err)
		return 1
	}
	return 0
}

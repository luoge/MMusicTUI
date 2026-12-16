// music-tui-ctl 是 music-tui 的命令行控制端。
//
// 主程序已内置该功能（music-tui ctl ...），这个独立入口保留是为了
// 兼容已有的调用方式与 MCP 客户端配置。
package main

import (
	"os"

	"music-tui/internal/cli"
)

func main() {
	os.Exit(cli.RunCtl(os.Args[1:]))
}

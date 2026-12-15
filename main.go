package main

import (
	"fmt"
	"os"

	"music-tui/internal/app"
)

// version 是程序版本号，由编译器在构建时通过 -ldflags 设置。
var version string
// main 是程序入口：启动 TUI，出错时打印到 stderr 并以非零码退出。
func main() {
	if err := app.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "music-tui:", err)
		os.Exit(1)
	}
}

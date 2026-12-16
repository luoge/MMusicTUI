// Package cli 实现 music-tui 的命令行控制端。
//
// 同一个可执行文件既当播放器（TUI），也当 CLI 与 MCP server：
//
//	music-tui                 启动播放器界面
//	music-tui ctl <子命令>     命令行控制
//	music-tui mcp             MCP server（stdio）
//
// 这样分发时只需要一个文件，AI 客户端既能用内置 HTTP 端点，
// 也能按需拉起 stdio 版。
package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"music-tui/internal/config"
	"music-tui/internal/control"
	"music-tui/internal/settings"
)

// stdout / stderr 做成变量，方便测试替换。
var (
	stdout io.Writer = os.Stdout
	stderr io.Writer = os.Stderr
)

// Usage 打印命令行用法。
func Usage(w io.Writer) {
	fmt.Fprintln(w, `用法:
  music-tui                        启动播放器界面
  music-tui ctl <子命令> [参数]      命令行控制运行中的播放器
  music-tui mcp                    以 stdio 方式运行 MCP server
  music-tui version                 显示版本号

ctl 子命令:
  search [--artist 歌手] [--title 歌名] [--source auto|local|kuwo] [关键词]
  play   [--artist 歌手] [--title 歌名] [--source auto|local|kuwo] [--limit 10] [关键词]
  status
  control next|prev|pause|resume|clear|volume [数值]

search 只返回候选，不改队列、不播放；play 会加入队列并播放新加入的第一首。`)
}

// endpoint 返回控制通道地址：环境变量优先，其次用户配置，最后用默认位置。
func endpoint() (string, error) {
	if custom := strings.TrimSpace(os.Getenv(settings.EnvEndpoint)); custom != "" {
		return custom, nil
	}
	cfg, _, err := settings.Load()
	if err == nil && cfg.ControlSocket != "" {
		return cfg.ControlSocket, nil
	}
	paths, err := config.ResolvePaths()
	if err != nil {
		return "", fmt.Errorf("无法定位配置目录: %w", err)
	}
	return control.Endpoint(paths.Dir), nil
}

// output 输出结构化 JSON，便于 AI 工具解析。
func output(resp control.Response) {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(resp)
}

// fail 打印错误信息并返回退出码 2。
func fail(format string, args ...any) int {
	fmt.Fprintf(stderr, "music-tui ctl: "+format+"\n", args...)
	return 2
}

// RunCtl 执行 ctl 子命令，返回进程退出码。
func RunCtl(args []string) int {
	if len(args) == 0 {
		Usage(stderr)
		return 2
	}

	action := strings.ToLower(args[0])
	var req control.Request

	switch action {
	case "search", "play":
		req.Action = control.ActionSearch
		if action == "play" {
			req.Action = control.ActionPlay
		}
		flags := flag.NewFlagSet(action, flag.ContinueOnError)
		flags.SetOutput(stderr)
		flags.StringVar(&req.Artist, "artist", "", "歌手名")
		flags.StringVar(&req.Title, "title", "", "歌名")
		flags.StringVar(&req.Source, "source", "auto", "来源：auto/local/kuwo")
		flags.IntVar(&req.Limit, "limit", 10, "加入队列的最大歌曲数")
		if err := flags.Parse(args[1:]); err != nil {
			return 2
		}
		positional := strings.TrimSpace(strings.Join(flags.Args(), " "))
		req.Query = positional
		if req.Query == "" && req.Artist == "" && req.Title == "" {
			return fail("search/play 需要关键词、--artist 或 --title")
		}

	case "status":
		req.Action = control.ActionStatus
		if len(args) != 1 {
			return fail("status 不接受参数")
		}

	case "control":
		req.Action = control.ActionControl
		if len(args) < 2 {
			return fail("control 需要子命令")
		}
		req.Command = strings.ToLower(args[1])
		if req.Command == "volume" {
			if len(args) != 3 {
				return fail("volume 需要一个 0~100 的数值")
			}
			if _, err := fmt.Sscanf(args[2], "%d", &req.Value); err != nil {
				return fail("volume 参数不是数字: %s", args[2])
			}
		} else if len(args) != 2 {
			return fail("未知参数: %s", strings.Join(args[2:], " "))
		}

	case "help", "-h", "--help":
		Usage(stdout)
		return 0

	default:
		Usage(stderr)
		return 2
	}

	ep, err := endpoint()
	if err != nil {
		output(control.ErrorResponse(req.Action, err.Error()))
		return 1
	}

	resp, err := control.Call(ep, req)
	if err != nil {
		// 连接失败时仍输出结构化 JSON，方便 AI 工具解析。
		output(control.ErrorResponse(req.Action, err.Error()))
		return 1
	}
	output(resp)
	if !resp.OK {
		return 1
	}
	return 0
}

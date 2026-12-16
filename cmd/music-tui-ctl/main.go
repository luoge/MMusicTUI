// music-tui-ctl 是音乐播放器的命令行控制端。
// 它不直接操作播放器，而是通过本地控制通道向运行中的 TUI 发请求，
// 因此任何 AI 工具、脚本或 shell 都能用同一套命令点歌。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"music-tui/internal/config"
	"music-tui/internal/control"
)

func usage() {
	fmt.Fprintln(os.Stderr, `用法:
  music-tui-ctl search [--artist 歌手] [--title 歌名] [--source auto|local|kuwo] [关键词]
  music-tui-ctl play   [--artist 歌手] [--title 歌名] [--source auto|local|kuwo] [--limit 10] [关键词]
  music-tui-ctl status
  music-tui-ctl control next|prev|pause|resume|clear|volume [数值]

search 只返回候选，不改队列、不播放；play 会加入队列并播放新加入的第一首。`)
}

func endpoint() string {
	if custom := strings.TrimSpace(os.Getenv("MUSIC_TUI_ENDPOINT")); custom != "" {
		return custom
	}
	paths, err := config.ResolvePaths()
	if err != nil {
		fmt.Fprintln(os.Stderr, "music-tui-ctl: 无法定位配置目录:", err)
		os.Exit(2)
	}
	return control.Endpoint(paths.Dir)
}

func output(resp control.Response) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(resp)
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "music-tui-ctl: "+format+"\n", args...)
	os.Exit(2)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	action := strings.ToLower(os.Args[1])
	var req control.Request

	switch action {
	case "search", "play":
		req.Action = control.ActionSearch
		if action == "play" {
			req.Action = control.ActionPlay
		}
		flags := flag.NewFlagSet(action, flag.ContinueOnError)
		flags.StringVar(&req.Artist, "artist", "", "歌手名")
		flags.StringVar(&req.Title, "title", "", "歌名")
		flags.StringVar(&req.Source, "source", "auto", "来源：auto/local/kuwo")
		flags.IntVar(&req.Limit, "limit", 10, "加入队列的最大歌曲数")
		if err := flags.Parse(os.Args[2:]); err != nil {
			os.Exit(2)
		}
		positional := strings.TrimSpace(strings.Join(flags.Args(), " "))
		req.Query = positional
		if req.Query == "" && req.Artist == "" && req.Title == "" {
			fail("search/play 需要关键词、--artist 或 --title")
		}

	case "status":
		req.Action = control.ActionStatus
		if len(os.Args) != 2 {
			fail("status 不接受参数")
		}

	case "control":
		req.Action = control.ActionControl
		if len(os.Args) < 3 {
			fail("control 需要子命令")
		}
		req.Command = strings.ToLower(os.Args[2])
		if req.Command == "volume" {
			if len(os.Args) != 4 {
				fail("volume 需要一个 0~100 的数值")
			}
			if _, err := fmt.Sscanf(os.Args[3], "%d", &req.Value); err != nil {
				fail("volume 参数不是数字: %s", os.Args[3])
			}
		} else if len(os.Args) != 3 {
			fail("未知参数: %s", strings.Join(os.Args[3:], " "))
		}

	case "help", "-h", "--help":
		usage()
		return

	default:
		usage()
		os.Exit(2)
	}

	resp, err := control.Call(endpoint(), req)
	if err != nil {
		// 连接失败时仍输出结构化 JSON，方便 AI 工具解析。
		output(control.ErrorResponse(req.Action, err.Error()))
		os.Exit(1)
	}
	output(resp)
	if !resp.OK {
		os.Exit(1)
	}
}

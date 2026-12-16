// music-tui-mcp 把音乐播放器暴露成 MCP 工具（stdio 传输）。
// 它与 CLI 共用 internal/control 协议，只是把请求换成工具调用。
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"music-tui/internal/config"
	"music-tui/internal/control"
)

var endpoint string

func main() {
	paths, err := config.ResolvePaths()
	if err != nil {
		fmt.Fprintln(os.Stderr, "music-tui-mcp: 无法定位配置目录:", err)
		os.Exit(1)
	}
	endpoint = os.Getenv("MUSIC_TUI_ENDPOINT")
	if endpoint == "" {
		endpoint = control.Endpoint(paths.Dir)
	}

	s := server.NewMCPServer("music-tui", "0.1.0")

	s.AddTool(mcp.NewTool("music_status",
		mcp.WithDescription("查询音乐播放器当前状态：正在播放的歌、队列数量、平台、暂停状态、音量与进度。"),
	), statusTool)

	s.AddTool(mcp.NewTool("music_search",
		mcp.WithDescription("只搜索歌曲候选，不加入队列、不播放。返回匹配到的歌曲列表供你决定。默认先查本地库，再查酷我。"),
		mcp.WithString("artist", mcp.Description("歌手名")),
		mcp.WithString("title", mcp.Description("歌名")),
		mcp.WithString("query", mcp.Description("自由关键词，可与歌手/歌名同时给")),
		mcp.WithString("source", mcp.Description("auto/local/kuwo，默认 auto")),
	), searchTool)

	s.AddTool(mcp.NewTool("music_play",
		mcp.WithDescription("搜索并播放歌曲。新歌追加到队列末尾（原队列保留），播放新加入的第一首。只给歌手时默认添加前 10 首。"),
		mcp.WithString("artist", mcp.Description("歌手名")),
		mcp.WithString("title", mcp.Description("歌名；给出时只添加这一首")),
		mcp.WithString("query", mcp.Description("自由关键词")),
		mcp.WithString("source", mcp.Description("auto/local/kuwo，默认 auto")),
		mcp.WithNumber("limit", mcp.Description("最多添加几首，默认 10")),
	), playTool)

	s.AddTool(mcp.NewTool("music_control",
		mcp.WithDescription("播放控制：下一首、上一首、暂停、继续、清空队列、设置音量。"),
		mcp.WithString("command", mcp.Required(), mcp.Enum("next", "prev", "pause", "resume", "clear", "volume")),
		mcp.WithNumber("value", mcp.Description("音量值 0~100，仅 volume 命令需要")),
	), controlTool)

	if err := server.ServeStdio(s); err != nil {
		fmt.Fprintln(os.Stderr, "music-tui-mcp:", err)
		os.Exit(1)
	}
}

func optString(req mcp.CallToolRequest, key string) string {
	args := req.GetArguments()
	if value, ok := args[key]; ok {
		if text, ok := value.(string); ok {
			return text
		}
	}
	return ""
}

func optInt(req mcp.CallToolRequest, key string, fallback int) int {
	args := req.GetArguments()
	if value, ok := args[key]; ok {
		switch n := value.(type) {
		case float64:
			return int(n)
		case int:
			return n
		}
	}
	return fallback
}

func call(req control.Request) (*mcp.CallToolResult, error) {
	resp, err := control.Call(endpoint, req)
	if err != nil {
		return mcp.NewToolResultText(fmt.Sprintf(`{"ok":false,"error":%q}`, err.Error())), nil
	}
	return mcp.NewToolResultJSON(resp)
}

func statusTool(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return call(control.Request{Action: control.ActionStatus})
}

func searchTool(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return call(control.Request{
		Action: control.ActionSearch,
		Artist: optString(req, "artist"),
		Title:  optString(req, "title"),
		Query:  optString(req, "query"),
		Source: optString(req, "source"),
	})
}

func playTool(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return call(control.Request{
		Action: control.ActionPlay,
		Artist: optString(req, "artist"),
		Title:  optString(req, "title"),
		Query:  optString(req, "query"),
		Source: optString(req, "source"),
		Limit:  optInt(req, "limit", 10),
	})
}

func controlTool(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return call(control.Request{
		Action:  control.ActionControl,
		Command: optString(req, "command"),
		Value:   optInt(req, "value", 0),
	})
}

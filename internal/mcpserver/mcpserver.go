// Package mcpserver 把播放器控制能力暴露成 MCP 工具。
//
// 同一份工具定义同时服务于两种传输：
//   - HTTP：跑在播放器进程内部（internal/app 调用 StartHTTP）。
//   - stdio：作为独立进程运行（cmd/music-tui-mcp 调用 ServeStdio）。
//
// 两者共用 control 协议，通过 Dispatcher 与播放器通信。
package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"music-tui/internal/control"
)

// Dispatcher 处理一条控制请求并返回回执。
type Dispatcher interface {
	Dispatch(ctx context.Context, req control.Request) (control.Response, error)
}

// DispatcherFunc 是函数式 Dispatcher。
type DispatcherFunc func(ctx context.Context, req control.Request) (control.Response, error)

// Dispatch 实现 Dispatcher。
func (f DispatcherFunc) Dispatch(ctx context.Context, req control.Request) (control.Response, error) {
	return f(ctx, req)
}

// NewMCPServer 构造带全部工具的 MCP server。
func NewMCPServer(d Dispatcher) *server.MCPServer {
	s := server.NewMCPServer("music-tui", "0.1.0")
	registerTools(s, d)
	return s
}

// registerTools 把四个控制工具注册到 server 上。
// stdio 与 HTTP 两种传输共用这份定义，避免两套实现漂移。
func registerTools(s *server.MCPServer, d Dispatcher) {
	s.AddTool(mcp.NewTool("music_status",
		mcp.WithDescription("查询音乐播放器当前状态：正在播放的歌、队列数量、平台、暂停状态、音量与进度。"),
	), statusTool(d))

	s.AddTool(mcp.NewTool("music_search",
		mcp.WithDescription("只搜索歌曲候选，不加入队列、不播放。返回匹配到的歌曲列表供你决定。默认先查本地库，再查酷我。"),
		mcp.WithString("artist", mcp.Description("歌手名")),
		mcp.WithString("title", mcp.Description("歌名")),
		mcp.WithString("query", mcp.Description("自由关键词，可与歌手/歌名同时给")),
		mcp.WithString("source", mcp.Description("auto/local/kuwo，默认 auto")),
	), searchTool(d))

	s.AddTool(mcp.NewTool("music_play",
		mcp.WithDescription("搜索并播放歌曲。新歌追加到队列末尾（原队列保留），播放新加入的第一首。只给歌手时默认添加前 10 首；给了歌名时只添加这一首。"),
		mcp.WithString("artist", mcp.Description("歌手名")),
		mcp.WithString("title", mcp.Description("歌名；给出时只添加这一首")),
		mcp.WithString("query", mcp.Description("自由关键词")),
		mcp.WithString("source", mcp.Description("auto/local/kuwo，默认 auto")),
		mcp.WithNumber("limit", mcp.Description("最多添加几首，默认 10")),
	), playTool(d))

	s.AddTool(mcp.NewTool("music_control",
		mcp.WithDescription("播放控制：下一首、上一首、暂停、继续、清空队列、设置音量。"),
		mcp.WithString("command", mcp.Required(), mcp.Enum("next", "prev", "pause", "resume", "clear", "volume")),
		mcp.WithNumber("value", mcp.Description("音量值 0~100，仅 volume 命令需要")),
	), controlTool(d))
}

// call 统一处理一次工具调用：构造请求、交给 dispatcher、把结果转成 JSON。
func call(ctx context.Context, d Dispatcher, action control.Action, req control.Request) (*mcp.CallToolResult, error) {
	req.Action = action
	resp, err := d.Dispatch(ctx, req)
	if err != nil {
		return mcp.NewToolResultText(fmt.Sprintf(`{"ok":false,"error":%q}`, err.Error())), nil
	}
	return mcp.NewToolResultJSON(resp)
}

func statusTool(d Dispatcher) func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return call(ctx, d, control.ActionStatus, control.Request{})
	}
}

func searchTool(d Dispatcher) func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		return call(ctx, d, control.ActionSearch, control.Request{
			Artist: optString(args, "artist"),
			Title:  optString(args, "title"),
			Query:  optString(args, "query"),
			Source: optString(args, "source"),
		})
	}
}

func playTool(d Dispatcher) func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		return call(ctx, d, control.ActionPlay, control.Request{
			Artist: optString(args, "artist"),
			Title:  optString(args, "title"),
			Query:  optString(args, "query"),
			Source: optString(args, "source"),
			Limit:  optInt(args, "limit", 10),
		})
	}
}

func controlTool(d Dispatcher) func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		return call(ctx, d, control.ActionControl, control.Request{
			Command: optString(args, "command"),
			Value:   optInt(args, "value", 0),
		})
	}
}

// optString 从工具参数里取字符串。
func optString(args map[string]any, key string) string {
	if v, ok := args[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// optInt 从工具参数里取整数。
func optInt(args map[string]any, key string, fallback int) int {
	if v, ok := args[key]; ok {
		switch n := v.(type) {
		case float64:
			return int(n)
		case int:
			return n
		case json.Number:
			if i, err := n.Int64(); err == nil {
				return int(i)
			}
		}
	}
	return fallback
}

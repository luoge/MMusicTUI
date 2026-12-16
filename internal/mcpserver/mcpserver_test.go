package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"

	"music-tui/internal/control"
)

// recordingDispatcher 记录收到的请求，并返回预设回执。
type recordingDispatcher struct {
	reqs    []control.Request
	resp    control.Response
	err     error
	lastReq control.Request
}

func (d *recordingDispatcher) Dispatch(_ context.Context, req control.Request) (control.Response, error) {
	d.reqs = append(d.reqs, req)
	d.lastReq = req
	if d.err != nil {
		return control.Response{}, d.err
	}
	return d.resp, nil
}

// newTestClient 起一个进程内 MCP client，连上带工具的 server。
func newTestClient(t *testing.T, d Dispatcher) *client.Client {
	t.Helper()
	c, err := client.NewInProcessClient(NewMCPServer(d))
	if err != nil {
		t.Fatalf("创建 MCP client 失败: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := c.Initialize(ctx, mcp.InitializeRequest{}); err != nil {
		t.Fatalf("MCP 初始化失败: %v", err)
	}
	return c
}

// callTool 调用一个工具并返回文本结果。
func callTool(t *testing.T, c *client.Client, name string, args map[string]any) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	req := mcp.CallToolRequest{}
	req.Params.Name = name
	if args != nil {
		req.Params.Arguments = args
	}
	res, err := c.CallTool(ctx, req)
	if err != nil {
		t.Fatalf("调用 %s 失败: %v", name, err)
	}
	return resultText(t, res)
}

// resultText 把工具结果里的文本取出来。
func resultText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if res == nil || len(res.Content) == 0 {
		t.Fatal("工具结果为空")
	}
	tc, ok := res.Content[0].(mcp.TextContent)
	if !ok {
		t.Fatalf("工具结果不是文本: %T", res.Content[0])
	}
	return tc.Text
}

func TestToolsAreRegistered(t *testing.T) {
	c := newTestClient(t, &recordingDispatcher{resp: control.Response{OK: true}})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	list, err := c.ListTools(ctx, mcp.ListToolsRequest{})
	if err != nil {
		t.Fatalf("列出工具失败: %v", err)
	}

	got := map[string]bool{}
	for _, tool := range list.Tools {
		got[tool.Name] = true
	}
	for _, want := range []string{"music_status", "music_search", "music_play", "music_control"} {
		if !got[want] {
			t.Fatalf("工具 %s 没注册，已注册: %v", want, got)
		}
	}
	if len(list.Tools) != 4 {
		t.Fatalf("工具数量 = %d, 期望 4", len(list.Tools))
	}
}

func TestStatusTool(t *testing.T) {
	d := &recordingDispatcher{resp: control.Response{OK: true, Action: control.ActionStatus}}
	c := newTestClient(t, d)

	text := callTool(t, c, "music_status", nil)

	if d.lastReq.Action != control.ActionStatus {
		t.Fatalf("动作 = %q, 期望 status", d.lastReq.Action)
	}
	var resp control.Response
	if err := json.Unmarshal([]byte(text), &resp); err != nil {
		t.Fatalf("结果不是合法 JSON: %v\n%s", err, text)
	}
	if !resp.OK {
		t.Fatalf("回执应该成功: %+v", resp)
	}
}

func TestSearchToolArguments(t *testing.T) {
	d := &recordingDispatcher{resp: control.Response{OK: true, Action: control.ActionSearch}}
	c := newTestClient(t, d)

	callTool(t, c, "music_search", map[string]any{
		"artist": "张学友",
		"title":  "吻别",
		"query":  "吻别 张学友",
		"source": "kuwo",
	})

	req := d.lastReq
	if req.Action != control.ActionSearch {
		t.Fatalf("动作 = %q, 期望 search", req.Action)
	}
	if req.Artist != "张学友" || req.Title != "吻别" || req.Query != "吻别 张学友" || req.Source != "kuwo" {
		t.Fatalf("参数没传对: %+v", req)
	}
}

func TestPlayToolArguments(t *testing.T) {
	d := &recordingDispatcher{resp: control.Response{OK: true, Action: control.ActionPlay}}
	c := newTestClient(t, d)

	callTool(t, c, "music_play", map[string]any{"title": "吻别", "limit": 5})

	if d.lastReq.Action != control.ActionPlay {
		t.Fatalf("动作 = %q, 期望 play", d.lastReq.Action)
	}
	if d.lastReq.Title != "吻别" {
		t.Fatalf("title = %q, 期望 吻别", d.lastReq.Title)
	}
	if d.lastReq.Limit != 5 {
		t.Fatalf("limit = %d, 期望 5", d.lastReq.Limit)
	}
}

// 不给 limit 时默认 10。
func TestPlayToolDefaultLimit(t *testing.T) {
	d := &recordingDispatcher{resp: control.Response{OK: true}}
	c := newTestClient(t, d)

	callTool(t, c, "music_play", map[string]any{"artist": "张学友"})

	if d.lastReq.Limit != 10 {
		t.Fatalf("limit = %d, 期望默认 10", d.lastReq.Limit)
	}
}

func TestControlToolArguments(t *testing.T) {
	d := &recordingDispatcher{resp: control.Response{OK: true, Action: control.ActionControl}}
	c := newTestClient(t, d)

	callTool(t, c, "music_control", map[string]any{"command": "volume", "value": 30})

	if d.lastReq.Action != control.ActionControl {
		t.Fatalf("动作 = %q, 期望 control", d.lastReq.Action)
	}
	if d.lastReq.Command != "volume" || d.lastReq.Value != 30 {
		t.Fatalf("控制参数不对: %+v", d.lastReq)
	}
}

// dispatcher 报错时，工具要返回失败结果而不是把错误抛给客户端。
func TestToolReportsDispatchError(t *testing.T) {
	d := &recordingDispatcher{err: errors.New("播放器没启动")}
	c := newTestClient(t, d)

	text := callTool(t, c, "music_status", nil)

	if !strings.Contains(text, `"ok":false`) {
		t.Fatalf("结果应该标记失败: %s", text)
	}
	if !strings.Contains(text, "播放器没启动") {
		t.Fatalf("结果应该带上错误信息: %s", text)
	}
}

func TestOptHelpers(t *testing.T) {
	args := map[string]any{
		"s":    "文本",
		"f":    12.9,
		"i":    7,
		"num":  json.Number("42"),
		"null": nil,
	}
	if got := optString(args, "s"); got != "文本" {
		t.Fatalf("optString = %q", got)
	}
	if got := optString(args, "missing"); got != "" {
		t.Fatalf("optString(缺失) = %q", got)
	}
	if got := optString(args, "i"); got != "" {
		t.Fatalf("optString(非字符串) = %q", got)
	}
	if got := optInt(args, "f", 0); got != 12 {
		t.Fatalf("optInt(float64) = %d", got)
	}
	if got := optInt(args, "i", 0); got != 7 {
		t.Fatalf("optInt(int) = %d", got)
	}
	if got := optInt(args, "num", 0); got != 42 {
		t.Fatalf("optInt(json.Number) = %d", got)
	}
	if got := optInt(args, "missing", 99); got != 99 {
		t.Fatalf("optInt(缺失) = %d, 期望兜底值", got)
	}
}

package mcpserver

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"

	"music-tui/internal/control"
)

// 真正跑一个 HTTP 端点，用 MCP 客户端连上去调工具。
// 这条链路与用户在 AI 客户端里填 URL 的场景完全一致。
func TestStartHTTPServesTools(t *testing.T) {
	d := &recordingDispatcher{resp: control.Response{OK: true, Action: control.ActionStatus}}

	hs, err := StartHTTP(d, "127.0.0.1:0", "/mcp")
	if err != nil {
		t.Fatalf("启动 HTTP server 失败: %v", err)
	}
	defer hs.Close()

	if !strings.HasPrefix(hs.URL(), "http://127.0.0.1:") {
		t.Fatalf("URL = %q", hs.URL())
	}
	if !strings.HasSuffix(hs.URL(), "/mcp") {
		t.Fatalf("URL = %q, 应该以 /mcp 结尾", hs.URL())
	}

	c, err := client.NewStreamableHttpClient(hs.URL())
	if err != nil {
		t.Fatalf("创建 HTTP client 失败: %v", err)
	}
	defer c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := c.Initialize(ctx, mcp.InitializeRequest{}); err != nil {
		t.Fatalf("MCP 初始化失败: %v", err)
	}

	list, err := c.ListTools(ctx, mcp.ListToolsRequest{})
	if err != nil {
		t.Fatalf("列出工具失败: %v", err)
	}
	if len(list.Tools) != 4 {
		t.Fatalf("工具数量 = %d, 期望 4", len(list.Tools))
	}

	req := mcp.CallToolRequest{}
	req.Params.Name = "music_status"
	res, err := c.CallTool(ctx, req)
	if err != nil {
		t.Fatalf("调用 music_status 失败: %v", err)
	}
	if text := resultText(t, res); !strings.Contains(text, `"ok":true`) {
		t.Fatalf("结果不对: %s", text)
	}
	if d.lastReq.Action != control.ActionStatus {
		t.Fatalf("动作 = %q, 期望 status", d.lastReq.Action)
	}
}

// 端口被占用时自动顺延，保证「固定端口」在多数情况下成立又不至于启动失败。
func TestStartHTTPPortFallback(t *testing.T) {
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("占用端口失败: %v", err)
	}
	defer blocker.Close()

	_, portText, err := net.SplitHostPort(blocker.Addr().String())
	if err != nil {
		t.Fatalf("解析端口失败: %v", err)
	}
	busyPort, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("端口不是数字: %s", portText)
	}

	hs, err := StartHTTP(&recordingDispatcher{}, fmt.Sprintf("127.0.0.1:%d", busyPort), "/mcp")
	if err != nil {
		t.Fatalf("端口被占用时应该顺延而不是报错: %v", err)
	}
	defer hs.Close()

	_, gotPort, err := net.SplitHostPort(hs.Addr())
	if err != nil {
		t.Fatalf("解析实际地址失败: %v", err)
	}
	if gotPort == portText {
		t.Fatalf("仍然占用了被占用的端口 %s", portText)
	}
	// 顺延到更大的端口即可，不强制恰好是 +1（相邻端口也可能正好被别人占着）。
	gotPortNum, err := strconv.Atoi(gotPort)
	if err != nil {
		t.Fatalf("实际端口不是数字: %s", gotPort)
	}
	if gotPortNum <= busyPort {
		t.Fatalf("实际端口 %d 没有顺延（被占用的是 %d）", gotPortNum, busyPort)
	}
}

func TestStartHTTPInvalidAddr(t *testing.T) {
	if _, err := StartHTTP(&recordingDispatcher{}, "这不是地址", "/mcp"); err == nil {
		t.Fatal("非法地址应该报错")
	}
	if _, err := StartHTTP(&recordingDispatcher{}, "127.0.0.1:abc", "/mcp"); err == nil {
		t.Fatal("非法端口应该报错")
	}
}

// 默认路径为空时用 /mcp。
func TestStartHTTPDefaultPath(t *testing.T) {
	hs, err := StartHTTP(&recordingDispatcher{}, "127.0.0.1:0", "")
	if err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	defer hs.Close()
	if hs.URL() != fmt.Sprintf("http://%s/mcp", hs.Addr()) {
		t.Fatalf("URL = %q", hs.URL())
	}
}

func TestHTTPServerClose(t *testing.T) {
	hs, err := StartHTTP(&recordingDispatcher{}, "127.0.0.1:0", "/mcp")
	if err != nil {
		t.Fatalf("启动失败: %v", err)
	}
	if err := hs.Close(); err != nil {
		t.Fatalf("关闭失败: %v", err)
	}
	// 关闭后端口应该释放掉。Windows 上端口回收可能慢一点，重试几次。
	var l net.Listener
	var listenErr error
	for i := 0; i < 10; i++ {
		l, listenErr = net.Listen("tcp", hs.Addr())
		if listenErr == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if listenErr != nil {
		t.Fatalf("关闭后端口没释放: %v", listenErr)
	}
	_ = l.Close()
}

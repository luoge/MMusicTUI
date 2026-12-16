package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"music-tui/internal/control"
	"music-tui/internal/settings"
)

// fakeControl 启动一个假的控制通道，返回它收到的请求并回一条固定回执。
type fakeControl struct {
	endpoint string
	requests chan control.Request
}

// startFakeControl 起一个测试用控制通道。
// Unix 用临时目录里的 socket 文件，Windows 用带唯一后缀的命名管道。
func startFakeControl(t *testing.T, resp control.Response) *fakeControl {
	t.Helper()

	endpoint := ""
	if runtime.GOOS == "windows" {
		endpoint = `\\.\pipe\music-tui-test-` + strconv.FormatInt(time.Now().UnixNano(), 10)
	} else {
		endpoint = filepath.Join(t.TempDir(), "control.sock")
	}

	listener, err := control.Listen(endpoint)
	if err != nil {
		t.Skipf("无法启动测试用控制通道: %v", err)
	}

	fc := &fakeControl{endpoint: endpoint, requests: make(chan control.Request, 8)}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				var req control.Request
				if err := json.NewDecoder(conn).Decode(&req); err != nil {
					return
				}
				fc.requests <- req
				_ = json.NewEncoder(conn).Encode(resp)
			}()
		}
	}()
	t.Cleanup(func() { _ = listener.Close() })
	return fc
}

// capture 把 stdout / stderr 换成缓冲区，返回恢复函数。
func capture(t *testing.T) (out, errOut *bytes.Buffer, restore func()) {
	t.Helper()
	out = &bytes.Buffer{}
	errOut = &bytes.Buffer{}
	oldOut, oldErr := stdout, stderr
	stdout, stderr = out, errOut
	return out, errOut, func() { stdout, stderr = oldOut, oldErr }
}

func TestRunCtlStatus(t *testing.T) {
	fc := startFakeControl(t, control.Response{OK: true, Action: control.ActionStatus})
	t.Setenv(settings.EnvEndpoint, fc.endpoint)

	out, _, restore := capture(t)
	defer restore()

	if code := RunCtl([]string{"status"}); code != 0 {
		t.Fatalf("RunCtl(status) 退出码 = %d, 期望 0", code)
	}

	var resp control.Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("输出不是合法 JSON: %v\n%s", err, out.String())
	}
	if !resp.OK || resp.Action != control.ActionStatus {
		t.Fatalf("回执不对: %+v", resp)
	}

	select {
	case req := <-fc.requests:
		if req.Action != control.ActionStatus {
			t.Fatalf("请求动作 = %q, 期望 status", req.Action)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("控制通道没有收到请求")
	}
}

func TestRunCtlPlayArgs(t *testing.T) {
	fc := startFakeControl(t, control.Response{OK: true, Action: control.ActionPlay, Queued: 1})
	t.Setenv(settings.EnvEndpoint, fc.endpoint)

	_, _, restore := capture(t)
	defer restore()

	code := RunCtl([]string{"play", "--title", "吻别", "--artist", "张学友", "--source", "kuwo", "--limit", "3"})
	if code != 0 {
		t.Fatalf("RunCtl(play) 退出码 = %d, 期望 0", code)
	}

	select {
	case req := <-fc.requests:
		if req.Action != control.ActionPlay {
			t.Fatalf("请求动作 = %q, 期望 play", req.Action)
		}
		if req.Title != "吻别" || req.Artist != "张学友" {
			t.Fatalf("歌名/歌手没传过去: %+v", req)
		}
		if req.Source != "kuwo" {
			t.Fatalf("source = %q, 期望 kuwo", req.Source)
		}
		if req.Limit != 3 {
			t.Fatalf("limit = %d, 期望 3", req.Limit)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("控制通道没有收到请求")
	}
}

func TestRunCtlControlVolume(t *testing.T) {
	fc := startFakeControl(t, control.Response{OK: true, Action: control.ActionControl})
	t.Setenv(settings.EnvEndpoint, fc.endpoint)

	_, _, restore := capture(t)
	defer restore()

	if code := RunCtl([]string{"control", "volume", "42"}); code != 0 {
		t.Fatalf("RunCtl(control volume) 退出码 = %d, 期望 0", code)
	}

	select {
	case req := <-fc.requests:
		if req.Action != control.ActionControl || req.Command != "volume" || req.Value != 42 {
			t.Fatalf("控制请求不对: %+v", req)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("控制通道没有收到请求")
	}
}

func TestRunCtlUsageExitCodes(t *testing.T) {
	_, _, restore := capture(t)
	defer restore()

	cases := []struct {
		name string
		args []string
		want int
	}{
		{"没有参数", nil, 2},
		{"未知子命令", []string{"dance"}, 2},
		{"help 走 stdout", []string{"help"}, 0},
		{"status 带多余参数", []string{"status", "x"}, 2},
		{"play 缺关键词", []string{"play"}, 2},
		{"control 缺子命令", []string{"control"}, 2},
		{"volume 缺数值", []string{"control", "volume"}, 2},
		{"volume 数值非法", []string{"control", "volume", "abc"}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if code := RunCtl(tc.args); code != tc.want {
				t.Fatalf("退出码 = %d, 期望 %d", code, tc.want)
			}
		})
	}
}

// 播放器没启动时，不能崩，仍要输出结构化 JSON 并返回非零退出码。
func TestRunCtlPlayerNotRunning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 命名管道无法用一个明显不存在的名字来稳定复现")
	}
	t.Setenv(settings.EnvEndpoint, filepath.Join(t.TempDir(), "nonexistent.sock"))

	out, _, restore := capture(t)
	defer restore()

	code := RunCtl([]string{"status"})
	if code != 1 {
		t.Fatalf("退出码 = %d, 期望 1", code)
	}
	var resp control.Response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("输出不是合法 JSON: %v\n%s", err, out.String())
	}
	if resp.OK || resp.Error == "" {
		t.Fatalf("应该返回失败回执: %+v", resp)
	}
}

func TestEndpointPrefersEnv(t *testing.T) {
	t.Setenv(settings.EnvEndpoint, "/tmp/custom.sock")
	ep, err := endpoint()
	if err != nil {
		t.Fatalf("endpoint() 报错: %v", err)
	}
	if ep != "/tmp/custom.sock" {
		t.Fatalf("endpoint() = %q, 期望 /tmp/custom.sock", ep)
	}
}

func TestUsageMentionsSubcommands(t *testing.T) {
	var b bytes.Buffer
	Usage(&b)
	text := b.String()
	for _, want := range []string{"music-tui ctl", "music-tui mcp", "search", "play", "status", "control"} {
		if !strings.Contains(text, want) {
			t.Fatalf("用法里缺少 %q:\n%s", want, text)
		}
	}
}

// stdout / stderr 默认要指向真实标准流，测试结束后不能被改坏。
func TestOutputDefaultsToOsStreams(t *testing.T) {
	if stdout != os.Stdout {
		t.Fatalf("stdout 不是 os.Stdout")
	}
	if stderr != os.Stderr {
		t.Fatalf("stderr 不是 os.Stderr")
	}
}

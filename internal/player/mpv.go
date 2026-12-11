// Package player 通过 mpv 的 JSON IPC 控制一个无窗口的后台播放进程。
// Unix 上走 Unix domain socket，Windows 上走命名管道，差异封装在
// build-tag 的 ipc_*.go 里。
package player

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Event 是从 mpv 转发给 TUI 事件循环的一条 IPC 事件。
type Event struct {
	Name string         // 事件名，如 end-file
	Raw  map[string]any // 原始事件字段（含 reason 等）
}

type rpcRequest struct {
	Command   []any `json:"command"`
	RequestID int   `json:"request_id"`
}

type rpcMessage struct {
	Data      any    `json:"data"`
	Error     string `json:"error"`
	RequestID int    `json:"request_id"`
	Event     string `json:"event"`
	Reason    string `json:"reason"`
	Path      string `json:"path"`
}

// Player 持有一个 mpv 进程及其 IPC 连接。
type Player struct {
	cmd    *exec.Cmd          // mpv 子进程
	conn   io.ReadWriteCloser // IPC 连接（Unix socket 或 Windows 命名管道）
	enc    *json.Encoder      // 命令编码器
	events chan Event         // 推送给 UI 的事件通道

	writeMu sync.Mutex              // 串行化写入，避免多 goroutine 交错
	reqMu   sync.Mutex              // 保护 pending 与 nextID
	nextID  int                     // 请求自增 ID
	pending map[int]chan rpcMessage // 等待回复的请求表

	done chan struct{} // 关闭信号
}

// Start 启动一个无窗口的 mpv 子进程，并通过 IPC 端点建立 JSON 连接。
// mpv 只负责音频输出，所有控制都走 IPC，不依赖它的窗口或界面。
// endpoint 在 Unix 上是 socket 文件，在 Windows 上是 \.\pipe\... 命名管道。
func Start(endpoint, logPath string) (*Player, error) {
	if err := prepareEndpoint(endpoint); err != nil {
		return nil, err
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open mpv log: %w", err)
	}

	args := []string{
		"--idle=yes",
		"--no-video",
		"--force-window=no",
		"--no-terminal",
		"--no-config",
		"--cache=yes",
		"--cache-secs=10",
		"--volume=80",
		"--http-header-fields=Referer: http://y.qq.com,User-Agent: Mozilla/5.0",
		"--input-ipc-server=" + endpoint,
	}
	// 没有音频设备的环境（CI、headless 服务器）可以设 MUSIC_TUI_AO=null，
	// 关掉真实输出但保留解码与 IPC，测试因此能跑完整链路。
	if ao := strings.TrimSpace(os.Getenv("MUSIC_TUI_AO")); ao != "" {
		args = append(args, "--ao="+ao)
	}
	cmd := exec.Command(executableName(), args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("找不到 mpv，请先安装并加入 PATH（macOS: brew install mpv）")
		}
		return nil, fmt.Errorf("start mpv: %w", err)
	}

	conn, err := dialEndpoint(endpoint, 5*time.Second)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = logFile.Close()
		return nil, fmt.Errorf("connect to mpv ipc: %w", err)
	}

	p := &Player{
		cmd:     cmd,
		conn:    conn,
		enc:     json.NewEncoder(conn),
		events:  make(chan Event, 64),
		pending: make(map[int]chan rpcMessage),
		done:    make(chan struct{}),
	}
	go p.readLoop()
	go func() {
		_ = cmd.Wait()
		_ = logFile.Close()
		select {
		case <-p.done:
		default:
			close(p.done)
		}
	}()
	return p, nil
}

// Events 返回 mpv 事件通道（播放结束、文件加载等），由 UI 层消费。
func (p *Player) Events() <-chan Event { return p.events }

// readLoop 持续读取 socket 上的 JSON 行：
// 有 id 的回复交给等待中的调用方，没有 id 的是 mpv 主动推送的事件。
func (p *Player) readLoop() {
	defer close(p.events)
	dec := json.NewDecoder(p.conn)
	for {
		var msg rpcMessage
		if err := dec.Decode(&msg); err != nil {
			return
		}
		if msg.Event != "" {
			raw := map[string]any{}
			if msg.Reason != "" {
				raw["reason"] = msg.Reason
			}
			if msg.Path != "" {
				raw["path"] = msg.Path
			}
			select {
			case p.events <- Event{Name: msg.Event, Raw: raw}:
			default:
			}
			continue
		}
		if msg.RequestID == 0 {
			continue
		}
		p.reqMu.Lock()
		ch := p.pending[msg.RequestID]
		delete(p.pending, msg.RequestID)
		p.reqMu.Unlock()
		if ch != nil {
			select {
			case ch <- msg:
			default:
			}
		}
	}
}

// request 发送一条 IPC 命令并同步等待对应 id 的回复，带超时保护。
func (p *Player) request(command ...any) (any, error) {
	p.reqMu.Lock()
	p.nextID++
	id := p.nextID
	ch := make(chan rpcMessage, 1)
	p.pending[id] = ch
	p.reqMu.Unlock()

	p.writeMu.Lock()
	err := p.enc.Encode(rpcRequest{Command: command, RequestID: id})
	p.writeMu.Unlock()
	if err != nil {
		p.forget(id)
		return nil, fmt.Errorf("write mpv command: %w", err)
	}

	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case msg := <-ch:
		if msg.Error != "" && msg.Error != "success" {
			return nil, fmt.Errorf("mpv command failed: %s", msg.Error)
		}
		return msg.Data, nil
	case <-timer.C:
		p.forget(id)
		return nil, fmt.Errorf("mpv command timeout: %v", command[0])
	case <-p.done:
		p.forget(id)
		return nil, fmt.Errorf("mpv process exited")
	}
}

// forget 清理已超时的请求，避免等待表无限增长。
func (p *Player) forget(id int) {
	p.reqMu.Lock()
	delete(p.pending, id)
	p.reqMu.Unlock()
}

// LoadURL 让 mpv 加载一个流地址（HTTP 或本地文件），替换当前播放内容。
func (p *Player) LoadURL(url string) error {
	_, err := p.request("loadfile", url, "replace")
	return err
}

// SetPause 切换暂停状态。
func (p *Player) SetPause(pause bool) error {
	_, err := p.request("set_property", "pause", pause)
	return err
}

// SetVolume 设置音量（0~100），超出范围会被钳制。
func (p *Player) SetVolume(volume int) error {
	if volume < 0 {
		volume = 0
	}
	if volume > 100 {
		volume = 100
	}
	_, err := p.request("set_property", "volume", volume)
	return err
}

// Seek 跳转到指定秒数（绝对定位）。
func (p *Player) Seek(seconds float64) error {
	if seconds < 0 {
		seconds = 0
	}
	_, err := p.request("seek", seconds, "absolute")
	return err
}

// Stop 停止播放并释放当前文件。
func (p *Player) Stop() error {
	_, err := p.request("stop")
	return err
}

// Position 返回当前播放位置与总时长（秒）。任一取不到时返回 0。
func (p *Player) Position() (float64, float64) {
	pos, err := p.asFloat(p.request("get_property", "time-pos"))
	if err != nil {
		pos = 0
	}
	dur, err := p.asFloat(p.request("get_property", "duration"))
	if err != nil {
		dur = 0
	}
	return pos, dur
}

// AudioInfo 返回 mpv 实测的音频码率（kbps）与编码名。
// 平台自己的音质标注只是「文件前缀」的推断，而这里读的是解码器看到的
// 真实流信息，可以补全本地文件或老接口没声明码率的情况。
// 尚未完成 demux 时返回 ok=false，调用方稍后重试即可。
func (p *Player) AudioInfo() (int, string, bool) {
	rate, err := p.asFloat(p.request("get_property", "audio-bitrate"))
	if err != nil || rate <= 0 {
		return 0, "", false
	}
	codec := ""
	if v, err := p.request("get_property", "audio-codec-name"); err == nil {
		if name, ok := v.(string); ok {
			codec = name
		}
	}
	return int(rate/1000 + 0.5), codec, true
}

// Paused 返回当前是否处于暂停状态。
func (p *Player) Paused() bool {
	v, err := p.asBool(p.request("get_property", "pause"))
	return err == nil && v
}

// asFloat 把 IPC 返回的任意数值类型统一成 float64。
func (p *Player) asFloat(v any, err error) (float64, error) {
	if err != nil {
		return 0, err
	}
	switch x := v.(type) {
	case float64:
		return x, nil
	case int:
		return float64(x), nil
	case json.Number:
		return x.Float64()
	default:
		return 0, fmt.Errorf("unexpected numeric value %T", v)
	}
}

// asBool 把 IPC 返回值转换成布尔值。
func (p *Player) asBool(v any, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("unexpected bool value %T", v)
	}
	return b, nil
}

// Close 关闭 IPC 连接并结束 mpv 进程，退出前必须调用。
func (p *Player) Close() error {
	_ = p.conn.Close()
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	select {
	case <-p.done:
	case <-time.After(2 * time.Second):
	}
	return nil
}

// WaitReady 轮询等待 mpv 完成初始化，避免刚启动就发命令导致失败。
func (p *Player) WaitReady(ctx context.Context) error {
	select {
	case <-p.done:
		return fmt.Errorf("mpv exited")
	case <-ctx.Done():
		return ctx.Err()
	}
}

var _ io.Closer = (*Player)(nil)

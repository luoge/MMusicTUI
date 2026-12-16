package app

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"music-tui/internal/control"
	"music-tui/internal/music"
)

// controlRequestMsg 是 IPC 连接送进 TUI 事件循环的控制请求。
type controlRequestMsg struct {
	req   control.Request
	reply chan control.Response
}

// controlDoneMsg 是异步处理完成后的回执，playSongs 非空时还需要执行入队播放。
type controlDoneMsg struct {
	reply     chan control.Response
	resp      control.Response
	playSongs []music.Song
}

// startControl 启动控制端点；返回的 closer 在退出时关闭。
func (m *Model) startControl(endpoint string, prog *tea.Program) (io.Closer, error) {
	listener, err := control.Listen(endpoint)
	if err != nil {
		return nil, err
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go serveControlConn(conn, prog)
		}
	}()
	return listener, nil
}

// dispatchToLoop 把一条控制请求交给 Bubble Tea 事件循环处理，并等待回执。
// MCP HTTP 端点与本地控制 socket 共用这条路径，
// 保证两种接入方式的行为完全一致（都走同一个 Update 分支）。
func dispatchToLoop(prog *tea.Program, req control.Request) (control.Response, error) {
	reply := make(chan control.Response, 1)
	prog.Send(controlRequestMsg{req: req, reply: reply})
	select {
	case resp := <-reply:
		return resp, nil
	case <-time.After(18 * time.Second):
		return control.ErrorResponse(req.Action, "控制请求超时"), nil
	}
}

// serveControlConn 读取一条请求，交给事件循环，并把回执写回连接。
func serveControlConn(conn net.Conn, prog *tea.Program) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))

	var req control.Request
	if err := json.NewDecoder(conn).Decode(&req); err != nil {
		return
	}
	reply := make(chan control.Response, 1)
	prog.Send(controlRequestMsg{req: req, reply: reply})

	select {
	case resp := <-reply:
		_ = json.NewEncoder(conn).Encode(resp)
	case <-time.After(18 * time.Second):
		_ = json.NewEncoder(conn).Encode(control.ErrorResponse(req.Action, "控制请求超时"))
	}
}

// handleImmediateControl 处理不需要网络的操作（状态与控制），并在需要时返回 tea.Cmd。
func (m *Model) handleImmediateControl(req control.Request) (control.Response, tea.Cmd) {
	resp := control.Response{OK: true, Action: req.Action}
	switch req.Action {
	case control.ActionStatus:
		resp.Status = m.controlStatus()
	case control.ActionControl:
		switch req.Command {
		case "next":
			return resp, m.nextCmd()
		case "prev":
			return resp, m.prevCmd()
		case "pause":
			m.playing = false
			if m.player != nil {
				_ = m.player.SetPause(true)
			}
		case "resume":
			m.playing = true
			if m.player != nil {
				_ = m.player.SetPause(false)
			}
		case "clear":
			if m.player != nil {
				_ = m.player.Stop()
			}
			m.queue = nil
			m.queueCursor = 0
			m.current = nil
			m.currentLoaded = false
			m.markQueueDirty()
		case "volume":
			m.volume = maxInt(0, minInt(100, req.Value))
			if m.player != nil {
				_ = m.player.SetVolume(m.volume)
			}
			m.markQueueDirty()
		default:
			return control.ErrorResponse(req.Action, "未知控制命令: "+req.Command), nil
		}
	default:
		return control.ErrorResponse(req.Action, "未知动作: "+string(req.Action)), nil
	}
	return resp, nil
}

// searchControlCmd 把搜索/播放放到异步 cmd 里，避免网络请求阻塞 UI 事件循环。
func (m *Model) searchControlCmd(msg controlRequestMsg) tea.Cmd {
	providers := m.providers
	limit := msg.req.Limit
	if limit <= 0 {
		limit = 10
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		resolver := &control.Resolver{Providers: providers}
		got, err := resolver.Resolve(ctx, msg.req)
		if err != nil {
			return controlDoneMsg{reply: msg.reply, resp: control.ErrorResponse(msg.req.Action, err.Error())}
		}
		resp := control.Response{
			OK: true, Action: msg.req.Action, Source: got.Source, Warnings: got.Warnings,
		}
		for _, song := range got.Songs {
			resp.Matched = append(resp.Matched, control.NewMatch(song))
		}
		songs := got.Songs
		if len(songs) > limit {
			songs = songs[:limit]
		}
		// search 只返回候选，绝不能把 playSongs 交给 Update，否则会误入队并播放。
		if msg.req.Action == control.ActionSearch {
			return controlDoneMsg{reply: msg.reply, resp: resp}
		}
		return controlDoneMsg{reply: msg.reply, resp: resp, playSongs: songs}
	}
}

// controlStatus 生成当前播放器与队列的状态快照。
func (m *Model) controlStatus() *control.StatusInfo {
	info := &control.StatusInfo{
		Source:     string(m.source),
		QueueCount: len(m.queue),
		Paused:     !m.playing,
		Volume:     m.volume,
	}
	if m.player != nil {
		pos, dur := m.player.Position()
		info.Position, info.Duration = pos, dur
	}
	if m.current != nil {
		match := control.NewMatch(*m.current)
		info.Playing = &match
	}
	return info
}

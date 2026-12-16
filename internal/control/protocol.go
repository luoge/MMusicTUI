// Package control 定义外部 AI 工具控制音乐播放器的协议、解析逻辑与 IPC 通道。
// 命令与返回结构由 CLI 和 MCP server 共用，避免两套语义漂移。
package control

import "music-tui/internal/music"

// Action 是控制请求的动作类型。
type Action string

const (
	ActionSearch  Action = "search"  // 只查候选，不入队、不播放
	ActionPlay    Action = "play"    // 查候选 → 入队 → 播新加入的第一首
	ActionStatus  Action = "status"  // 当前播放与队列状态
	ActionControl Action = "control" // 播放控制：next/prev/pause/resume/clear/volume
)

// Request 是一次控制请求。
type Request struct {
	ID      string `json:"id,omitempty"`      // 请求 ID，用于匹配回执
	Action  Action `json:"action"`            // 动作
	Query   string `json:"query,omitempty"`   // 自由关键词（歌名或歌手）
	Artist  string `json:"artist,omitempty"`  // 歌手名
	Title   string `json:"title,omitempty"`   // 歌名
	Source  string `json:"source,omitempty"`  // auto / local / kuwo（不涉及 QQ）
	Limit   int    `json:"limit,omitempty"`   // 期望加入的歌曲数，play 默认 10
	Command string `json:"command,omitempty"` // control 的子命令
	Value   int    `json:"value,omitempty"`   // control 的参数（如音量）
}

// Match 是一首候选歌，供 AI 确认匹配结果。
type Match struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Source string `json:"source"`
	Key    string `json:"key"`
}

// NewMatch 从统一歌曲模型生成候选。
func NewMatch(song music.Song) Match {
	return Match{
		Title:  song.Title,
		Artist: song.Artist,
		Source: string(song.Source),
		Key:    song.Key(),
	}
}

// StatusInfo 描述播放器与队列当前状态。
type StatusInfo struct {
	Source     string  `json:"source"`
	Playing    *Match  `json:"playing,omitempty"`
	QueueCount int     `json:"queue_count"`
	Paused     bool    `json:"paused"`
	Position   float64 `json:"position"`
	Duration   float64 `json:"duration"`
	Volume     int     `json:"volume"`
}

// Response 是一次控制请求的回执。
type Response struct {
	OK       bool        `json:"ok"`
	Action   Action      `json:"action,omitempty"`
	Source   string      `json:"source,omitempty"`
	Matched  []Match     `json:"matched,omitempty"`
	Queued   int         `json:"queued,omitempty"`
	Playing  *Match      `json:"playing,omitempty"`
	Status   *StatusInfo `json:"status,omitempty"`
	Warnings []string    `json:"warnings,omitempty"`
	Error    string      `json:"error,omitempty"`
}

// ErrorResponse 构造一个失败回执。
func ErrorResponse(action Action, err string) Response {
	return Response{OK: false, Action: action, Error: err}
}

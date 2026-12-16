package control

import (
	"encoding/json"
	"fmt"
	"time"
)

// Call 向运行中的 TUI 发送一次请求并等待回执。
// 连接失败说明播放器未启动；请求最长等 15 秒（酷我搜索 + 播放解析的时间）。
func Call(endpoint string, req Request) (Response, error) {
	if req.ID == "" {
		req.ID = fmt.Sprintf("%d", time.Now().UnixNano())
	}
	conn, err := Dial(endpoint, 2*time.Second)
	if err != nil {
		return Response{}, fmt.Errorf("播放器未启动或控制通道不可用: %w", err)
	}
	defer conn.Close()

	if err := conn.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		return Response{}, err
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return Response{}, fmt.Errorf("发送控制请求失败: %w", err)
	}
	var resp Response
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return Response{}, fmt.Errorf("读取控制回执失败: %w", err)
	}
	if !resp.OK && resp.Error != "" {
		return resp, fmt.Errorf("%s", resp.Error)
	}
	return resp, nil
}

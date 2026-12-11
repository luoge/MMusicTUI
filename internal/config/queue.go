package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"

	"music-tui/internal/music"
)

// QueueState 是跨进程保存的播放队列快照。
type QueueState struct {
	Songs   []music.Song `json:"songs"`
	Cursor  int          `json:"cursor"`
	Current string       `json:"current,omitempty"`
	Volume  int          `json:"volume,omitempty"`
}

// QueueStore 用一个小巧的 0600 JSON 文件保存队列，
// 让排序、添加、删除等改动在重启后依然有效。
type QueueStore struct {
	mu   sync.Mutex
	path string
}

// NewQueueStore 创建队列存档，path 通常是 queue-<平台>.json。
func NewQueueStore(path string) *QueueStore {
	return &QueueStore{path: path}
}

// Load 读取队列快照。文件缺失或损坏时返回空状态，绝不阻塞启动。
func (s *QueueStore) Load() QueueState {
	if s == nil {
		return QueueState{}
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return QueueState{}
	}
	var state QueueState
	if err := json.Unmarshal(data, &state); err != nil {
		return QueueState{}
	}
	return state
}

// Save 原子写入队列快照（歌曲列表、光标、当前曲、音量），权限 0600。
func (s *QueueStore) Save(state QueueState) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode queue state: %w", err)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write queue state: %w", err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return fmt.Errorf("chmod queue state: %w", err)
	}
	if err := replaceFile(tmp, s.path); err != nil {
		return fmt.Errorf("replace queue state: %w", err)
	}
	return nil
}

// Exists 判断队列文件是否已存在。
func (s *QueueStore) Exists() bool {
	if s == nil {
		return false
	}
	_, err := os.Stat(s.path)
	return err == nil || !errors.Is(err, os.ErrNotExist)
}

package config

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// BlobStore 把原始字节（封面、波形）缓存在一个私有目录里。
// 键会先做哈希，避免任意歌曲 ID 直接出现在文件名中。
type BlobStore struct {
	Dir string
}

// Path 把任意 key 映射成缓存文件路径，用 sha1 命名避免非法字符。
func (s *BlobStore) Path(key string) string {
	sum := sha1.Sum([]byte(key))
	return filepath.Join(s.Dir, hex.EncodeToString(sum[:])+".bin")
}

// Read 读取缓存内容，命中返回数据与 true。
func (s *BlobStore) Read(key string) ([]byte, bool) {
	if s == nil || s.Dir == "" {
		return nil, false
	}
	data, err := os.ReadFile(s.Path(key))
	if err != nil {
		return nil, false
	}
	return data, true
}

// Write 原子写入缓存：先创建目录、写临时文件、再 rename。
func (s *BlobStore) Write(key string, data []byte) error {
	if s == nil || s.Dir == "" {
		return nil
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return fmt.Errorf("create cache dir: %w", err)
	}
	target := s.Path(key)
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write cache: %w", err)
	}
	if err := replaceFile(tmp, target); err != nil {
		return fmt.Errorf("replace cache: %w", err)
	}
	return nil
}

// StoredLyric 是某首歌已持久化到本地的一份歌词。
type StoredLyric struct {
	LRC         string `json:"lrc"`
	Translation string `json:"trans,omitempty"`
	Title       string `json:"title,omitempty"`
	ID          string `json:"id,omitempty"`
	Manual      bool   `json:"manual,omitempty"`
	SavedAt     int64  `json:"saved_at,omitempty"`
}

// LyricBook 按歌曲持久化歌词：重启后不必重新拉取，
// 并且用户手动选择的版本优先于之后的自动匹配。
type LyricBook struct {
	mu  sync.Mutex
	dir string
}

// NewLyricBook 创建按歌曲隔离的歌词仓库，目录通常是 <应用目录>/lyrics。
func NewLyricBook(dir string) *LyricBook { return &LyricBook{dir: dir} }

// path 把歌曲 key（如 qq:001xxx）哈希成歌词文件名，避免文件名里出现冒号等字符。
func (b *LyricBook) path(songKey string) string {
	sum := sha1.Sum([]byte(songKey))
	return filepath.Join(b.dir, hex.EncodeToString(sum[:])+".json")
}

// Get 读取某首歌已缓存的歌词；文件缺失或损坏时返回 false，由调用方重新拉取。
func (b *LyricBook) Get(songKey string) (StoredLyric, bool) {
	if b == nil || b.dir == "" || songKey == "" {
		return StoredLyric{}, false
	}
	data, err := os.ReadFile(b.path(songKey))
	if err != nil {
		return StoredLyric{}, false
	}
	var stored StoredLyric
	if err := json.Unmarshal(data, &stored); err != nil || stored.LRC == "" {
		return StoredLyric{}, false
	}
	return stored, true
}

// Put 保存某首歌的歌词（含翻译、来源标题、是否手动选择），原子写入 0600。
func (b *LyricBook) Put(songKey string, stored StoredLyric) error {
	if b == nil || b.dir == "" || songKey == "" {
		return errors.New("lyric book not configured")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		return fmt.Errorf("create lyric dir: %w", err)
	}
	data, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		return fmt.Errorf("encode lyric: %w", err)
	}
	target := b.path(songKey)
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write lyric: %w", err)
	}
	if err := replaceFile(tmp, target); err != nil {
		return fmt.Errorf("replace lyric: %w", err)
	}
	return nil
}

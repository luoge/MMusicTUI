package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Settings 保存需要跨重启保留的少量界面偏好。
type Settings struct {
	// Source 是上次退出时正在使用的平台标识。
	Source string `json:"source,omitempty"`
	// LocalDir 是本地音乐库的根目录，未选择时为空。
	LocalDir string `json:"local_dir,omitempty"`
}

// QueueFileFor 返回某个平台的队列文件路径。QQ 沿用旧文件名 queue.json，
// 这样升级前的队列不会丢失；其余平台使用 queue-<平台>.json。
func (p Paths) QueueFileFor(source string) string {
	if source == "" || source == "qq" {
		return p.QueueFile
	}
	return filepath.Join(p.Dir, "queue-"+source+".json")
}

// LegacyQueueFile 返回多平台改造之前的队列文件路径，仅用于兼容旧数据。
func (p Paths) LegacyQueueFile() string { return p.QueueFile }

// LoadSettings 读取偏好设置（当前平台等）。文件缺失或损坏时返回零值。
func LoadSettings(path string) Settings {
	data, err := os.ReadFile(path)
	if err != nil {
		return Settings{}
	}
	var s Settings
	if err := json.Unmarshal(data, &s); err != nil {
		return Settings{}
	}
	return s
}

// SaveSettings 原子保存偏好设置，权限 0600。
func SaveSettings(path string, s Settings) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("encode settings: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write settings: %w", err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return fmt.Errorf("chmod settings: %w", err)
	}
	if err := replaceFile(tmp, path); err != nil {
		return fmt.Errorf("replace settings: %w", err)
	}
	return nil
}

// QueueExists 判断某平台是否已有队列文件。
func (p Paths) QueueExists(source string) bool {
	_, err := os.Stat(p.QueueFileFor(source))
	return err == nil || !errors.Is(err, os.ErrNotExist)
}

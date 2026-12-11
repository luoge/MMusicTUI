package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestCookieStorePersistsWith0600(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cookies.json")
	store, err := NewCookieStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set("qq", "qm_keyst=abc; uin=123"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows 的权限模型不映射 Unix 位，chmod 0600 不会体现在 Mode().Perm()。
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("expected 0600, got %o", perm)
		}
	}
	reloaded, err := NewCookieStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.Get("qq"); got != "qm_keyst=abc; uin=123" {
		t.Fatalf("unexpected cookie: %q", got)
	}
}

// TestResolvePathsEndpoint 校验 IPC 端点按平台生成：
// Unix 是数据目录里的 socket 文件，Windows 是带 PID 的命名管道。
func TestResolvePathsEndpoint(t *testing.T) {
	paths, err := ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if !strings.HasPrefix(paths.MPVEndpoint, `\\.\pipe\music-tui-`) {
			t.Fatalf("Windows 端点应为命名管道，实际 %q", paths.MPVEndpoint)
		}
		if !strings.Contains(paths.MPVEndpoint, strconv.Itoa(os.Getpid())) {
			t.Fatalf("管道名应带 PID 避免多实例冲突，实际 %q", paths.MPVEndpoint)
		}
		return
	}
	if filepath.Dir(paths.MPVEndpoint) != paths.Dir {
		t.Fatalf("Unix 端点应位于数据目录，实际 %q", paths.MPVEndpoint)
	}
	if filepath.Base(paths.MPVEndpoint) != "mpv.sock" {
		t.Fatalf("Unix 端点文件名不符: %q", paths.MPVEndpoint)
	}
}

// TestReplaceFileOverwrites 验证原子替换能覆盖已存在的目标文件，
// Windows 依赖 MoveFileEx 的 REPLACE_EXISTING 语义，这条必须成立。
func TestReplaceFileOverwrites(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "state.json")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := replaceFile(tmp, target); err != nil {
		t.Fatalf("替换失败: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new" {
		t.Fatalf("目标文件未更新: %q", got)
	}
	if _, err := os.Stat(tmp); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("临时文件应被重命名而不是留下")
	}
}

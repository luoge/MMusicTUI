package settings

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// redirectUserConfig 把用户级配置目录指到临时目录，避免测试动到真实配置。
// 不同平台的路径来源不一样，需要分别设置对应环境变量。
func redirectUserConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("AppData", dir)
	default:
		// Unix 系统一走 XDG 风格路径，两个变量都设上避免受宿主环境影响。
		t.Setenv("XDG_CONFIG_HOME", dir)
		t.Setenv("HOME", dir)
	}
	return UserPath()
}

func TestUpdateUserCreatesFileFromTemplate(t *testing.T) {
	path := redirectUserConfig(t)

	if err := UpdateUser(func(f *File) error {
		f.Set("mcp.port", "9123")
		return nil
	}); err != nil {
		t.Fatalf("UpdateUser 失败: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("配置文件没生成: %v", err)
	}
	f := Parse(string(data))
	if got := f.Get("mcp.port"); got != "9123" {
		t.Fatalf("mcp.port=%q，期望 9123", got)
	}
	// 模板里其他默认值应该还在。
	if got := f.Get("mcp.host"); got != "127.0.0.1" {
		t.Fatalf("mcp.host=%q，期望 127.0.0.1", got)
	}
}

func TestUpdateUserKeepsExistingValues(t *testing.T) {
	path := redirectUserConfig(t)

	existing := "[mcp]\nport = 1111\n\n[mpv]\npath = /opt/mpv\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := UpdateUser(func(f *File) error {
		f.Set("mcp.host", "0.0.0.0")
		return nil
	}); err != nil {
		t.Fatalf("UpdateUser 失败: %v", err)
	}

	f := LoadFile(path)
	if got := f.Get("mcp.port"); got != "1111" {
		t.Fatalf("原有 mcp.port 被改掉了: %q", got)
	}
	if got := f.Get("mpv.path"); got != "/opt/mpv" {
		t.Fatalf("原有 mpv.path 被改掉了: %q", got)
	}
	if got := f.Get("mcp.host"); got != "0.0.0.0" {
		t.Fatalf("新值没写进去: %q", got)
	}
}

func TestUpdateUserAbortsOnMutateError(t *testing.T) {
	path := redirectUserConfig(t)

	original := "[mcp]\nport = 1111\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	boom := errors.New("改不动")
	err := UpdateUser(func(f *File) error {
		f.Set("mcp.port", "2222")
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("应返回 mutate 的错误，实际 %v", err)
	}

	data, _ := os.ReadFile(path)
	if string(data) != original {
		t.Fatalf("mutate 失败时不该写文件，实际内容: %q", data)
	}
}

func TestUpdateUserWritesWithRestrictivePermissions(t *testing.T) {
	path := redirectUserConfig(t)

	if err := UpdateUser(func(f *File) error {
		f.Set("mcp.port", "9123")
		return nil
	}); err != nil {
		t.Fatalf("UpdateUser 失败: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows 的权限模型不映射 Unix 位，chmod 0600 不会体现在 Mode().Perm()。
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("配置文件权限 = %o，期望 600", perm)
		}
	}
}

// RenderTemplate 出来的文本要能被自己重新解析，且值不变。
func TestRenderRoundTrip(t *testing.T) {
	f := Parse(`
[mcp]
enabled = false
port = 8888
host = 192.168.1.10

[mpv]
path = /usr/local/bin/mpv

[audio]
output = null

[control]
socket = /tmp/ctl.sock
`)
	text := f.RenderTemplate()

	back := Parse(text)
	for _, key := range []string{"mcp.enabled", "mcp.port", "mcp.host", "mpv.path", "audio.output", "control.socket"} {
		if got, want := back.Get(key), f.Get(key); got != want {
			t.Fatalf("%s 往返后 = %q，期望 %q\n%s", key, got, want, text)
		}
	}
}

// RenderTemplate 以模板为骨架，section 结构与说明注释都要保留。
func TestRenderUsesSections(t *testing.T) {
	f := NewFile()
	f.Set("mcp.port", "7777")
	text := f.RenderTemplate()

	for _, want := range []string{"[mcp]", "[mpv]", "[audio]", "[control]", "port = 7777"} {
		if !strings.Contains(text, want) {
			t.Fatalf("渲染结果缺少 %q:\n%s", want, text)
		}
	}
}

// 用户拿到的配置文件要带说明注释，改了值也不能把注释弄丢。
func TestRenderTemplateKeepsComments(t *testing.T) {
	f := Parse("[mcp]\nport = 9123\n")
	text := f.RenderTemplate()

	if !strings.Contains(text, "# MCP HTTP server 监听的端口") {
		t.Fatalf("模板注释被弄丢了:\n%s", text)
	}
	if !strings.Contains(text, "port = 9123") {
		t.Fatalf("新值没写进去:\n%s", text)
	}
	// 值和模板一致时，模板原样保留。
	same := Parse(Template).RenderTemplate()
	if !strings.Contains(same, "port = 7777") {
		t.Fatalf("默认值渲染不对:\n%s", same)
	}
	if !strings.Contains(same, "# MCP HTTP server 监听的端口") {
		t.Fatalf("默认值渲染时注释丢了:\n%s", same)
	}
}

// 用户手写的未知配置项不能被回写冲掉。
// 注意 INI 语义：section 头之后的键都归这个 section，直到下一个 section 头。
func TestRenderKeepsUnknownKeys(t *testing.T) {
	f := Parse("[mcp]\nport = 7777\nmycustom = hello\n\n[mysec]\nkey = value\n")
	text := f.RenderTemplate()
	if !strings.Contains(text, "mycustom = hello") {
		t.Fatalf("section 内的未知键被丢了:\n%s", text)
	}
	if !strings.Contains(text, "[mysec]") || !strings.Contains(text, "key = value") {
		t.Fatalf("用户自己加的 section 被丢了:\n%s", text)
	}
	// 重新解析要能读回来。
	back := Parse(text)
	if got := back.Get("mcp.mycustom"); got != "hello" {
		t.Fatalf("mcp.mycustom 往返后 = %q", got)
	}
	if got := back.Get("mysec.key"); got != "value" {
		t.Fatalf("mysec.key 往返后 = %q", got)
	}
}

func TestRenderNilFile(t *testing.T) {
	var f *File
	if got := f.RenderTemplate(); got != "" {
		t.Fatalf("nil 文件应渲染成空串，实际 %q", got)
	}
	if got := f.Get("x"); got != "" {
		t.Fatalf("nil 文件取值应为空串，实际 %q", got)
	}
	if got := f.Keys(); got != nil {
		t.Fatalf("nil 文件键列表应为 nil，实际 %v", got)
	}
}

// 写回后的文件能直接被 Load 读出来。
func TestUpdatedFileIsLoadable(t *testing.T) {
	redirectUserConfig(t)

	if err := UpdateUser(func(f *File) error {
		f.Set("mcp.port", "9123")
		f.Set("mcp.enabled", "false")
		return nil
	}); err != nil {
		t.Fatalf("UpdateUser 失败: %v", err)
	}

	cfg, _, err := Load()
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	if cfg.MCPPort != 9123 {
		t.Fatalf("Load 读到 port=%d，期望 9123", cfg.MCPPort)
	}
	if cfg.IsMCPEnabled() {
		t.Fatal("Load 读到 enabled=true，期望 false")
	}
}

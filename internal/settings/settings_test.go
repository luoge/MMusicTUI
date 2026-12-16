package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseSectionsAndKeys(t *testing.T) {
	f := Parse(`
; 注释行
# 也是注释

[mcp]
enabled = true
port = 7777

[mpv]
path = /usr/local/bin/mpv
`)
	if got := f.Get("mcp.enabled"); got != "true" {
		t.Fatalf("mcp.enabled=%q，期望 true", got)
	}
	if got := f.Get("mcp.port"); got != "7777" {
		t.Fatalf("mcp.port=%q，期望 7777", got)
	}
	if got := f.Get("mpv.path"); got != "/usr/local/bin/mpv" {
		t.Fatalf("mpv.path=%q", got)
	}
	// 键名大小写不敏感。
	if got := f.Get("MCP.Enabled"); got != "true" {
		t.Fatalf("大小写不敏感匹配失败: %q", got)
	}
}

func TestParseValueForms(t *testing.T) {
	f := Parse(`
a = plain
b: colon
c = "quoted value"
d = 'single quoted'
e = trailing # comment
f = has#inside
g =
h = "quoted # not comment"
`)
	cases := map[string]string{
		"a": "plain",
		"b": "colon",
		"c": "quoted value",
		"d": "single quoted",
		// # 前有空白时算注释；紧贴文字时保留（路径里常出现）。
		"e": "trailing",
		"f": "has#inside",
		"g": "",
		"h": "quoted # not comment",
	}
	for k, want := range cases {
		if got := f.Get(k); got != want {
			t.Fatalf("%s=%q，期望 %q", k, got, want)
		}
	}
}

func TestParseSkipsMalformedLines(t *testing.T) {
	f := Parse(`
no separator here
= missing key
ok = value
`)
	if got := f.Get("ok"); got != "value" {
		t.Fatalf("ok=%q", got)
	}
	if len(f.Keys()) != 1 {
		t.Fatalf("应只保留一个有效键，实际 %v", f.Keys())
	}
}

func TestApplyFileOverridesDefaults(t *testing.T) {
	cfg := Defaults()
	applyFile(&cfg, Parse(`
[mcp]
enabled = false
port = 9000
host = 0.0.0.0
`))
	if cfg.IsMCPEnabled() {
		t.Fatal("enabled=false 应关闭 MCP")
	}
	if cfg.MCPPort != 9000 {
		t.Fatalf("port=%d，期望 9000", cfg.MCPPort)
	}
	if cfg.MCPHost != "0.0.0.0" {
		t.Fatalf("host=%q", cfg.MCPHost)
	}
}

func TestApplyFileIgnoresInvalidValues(t *testing.T) {
	cfg := Defaults()
	applyFile(&cfg, Parse(`
[mcp]
port = not-a-number
enabled = not-a-bool
`))
	if cfg.MCPPort != 7777 {
		t.Fatalf("非法端口应保留默认值，实际 %d", cfg.MCPPort)
	}
	if !cfg.IsMCPEnabled() {
		t.Fatal("非法布尔值应保留默认值")
	}
}

func TestApplyEnvOverridesFile(t *testing.T) {
	t.Setenv(EnvMCPPort, "8123")
	t.Setenv(EnvMCPEnabled, "false")
	cfg := Defaults()
	applyFile(&cfg, Parse("[mcp]\nport = 9000\n"))
	applyEnv(&cfg)
	if cfg.MCPPort != 8123 {
		t.Fatalf("环境变量应覆盖文件，实际 %d", cfg.MCPPort)
	}
	if cfg.IsMCPEnabled() {
		t.Fatal("环境变量应覆盖文件")
	}
}

func TestUserAndSystemPathsDiffer(t *testing.T) {
	user := UserPath()
	if user == "" {
		t.Fatal("用户级路径不应为空")
	}
	if filepath.Ext(user) != ".conf" && filepath.Ext(user) != ".ini" {
		t.Fatalf("用户级路径扩展名异常: %s", user)
	}
	sys := SystemPath()
	if sys == user {
		t.Fatalf("系统级与用户级路径不应相同: %s", sys)
	}
}

func TestLoadFileMissingReturnsEmpty(t *testing.T) {
	f := LoadFile(filepath.Join(t.TempDir(), "nope.conf"))
	if f == nil {
		t.Fatal("不应返回 nil")
	}
	if len(f.Keys()) != 0 {
		t.Fatalf("缺失文件应返回空集合，实际 %v", f.Keys())
	}
}

func TestWriteUserTemplateDoesNotOverwrite(t *testing.T) {
	redirectUserConfig(t)

	path, err := WriteUserTemplate()
	if err != nil {
		t.Fatalf("WriteUserTemplate 失败: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("模板没写出来: %v", err)
	}
	if !strings.Contains(string(data), "[mcp]") {
		t.Fatalf("模板内容不对: %q", data)
	}

	// 已存在的文件不会被覆盖。
	custom := "[mcp]\nport = 1234\n"
	if err := os.WriteFile(path, []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteUserTemplate(); err != nil {
		t.Fatalf("WriteUserTemplate 失败: %v", err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != custom {
		t.Fatalf("已有文件不应被改动: %q", data)
	}
}

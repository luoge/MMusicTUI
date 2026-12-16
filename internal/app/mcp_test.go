package app

import "testing"

func TestMCPEndpointURL(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1:7777": "http://127.0.0.1:7777/mcp",
		"0.0.0.0:8080":   "http://0.0.0.0:8080/mcp",
	}
	for addr, want := range cases {
		if got := mcpEndpointURL(addr); got != want {
			t.Fatalf("mcpEndpointURL(%q) = %q，期望 %q", addr, got, want)
		}
	}
}

func TestPortFromAddr(t *testing.T) {
	cases := map[string]int{
		"127.0.0.1:7777":  7777,
		"0.0.0.0:1":       1,
		"127.0.0.1:65535": 65535,
	}
	for addr, want := range cases {
		if got := portFromAddr(addr); got != want {
			t.Fatalf("portFromAddr(%q) = %d，期望 %d", addr, got, want)
		}
	}
	// 解析失败时返回 0，而不是负数或乱码。
	if got := portFromAddr("不是地址"); got != 0 {
		t.Fatalf("portFromAddr(非法地址) = %d，期望 0", got)
	}
}

func TestMCPPortText(t *testing.T) {
	cases := map[string]string{
		"http://127.0.0.1:7777/mcp":  "7777",
		"https://127.0.0.1:9000/mcp": "9000",
	}
	for url, want := range cases {
		if got := mcpPortText(url); got != want {
			t.Fatalf("mcpPortText(%q) = %q，期望 %q", url, got, want)
		}
	}
	if got := mcpPortText("垃圾"); got != "" {
		t.Fatalf("mcpPortText(非法) = %q，期望空串", got)
	}
}

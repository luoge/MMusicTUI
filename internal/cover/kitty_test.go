package cover

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

// 占位符必须被 lipgloss 算成每个字符格恰好 1 列，
// 否则 JoinHorizontal 会把右侧元信息推歪。
func TestKittyPlaceholderWidth(t *testing.T) {
	lines := KittyPlaceholders(20, 10)
	if len(lines) != 10 {
		t.Fatalf("期望 10 行，实际 %d", len(lines))
	}
	for i, line := range lines {
		if got := lipgloss.Width(line); got != 20 {
			t.Fatalf("第 %d 行宽度应为 20，实际 %d：%q", i, got, line)
		}
		if !strings.Contains(line, "\U0010EEEE") {
			t.Fatalf("第 %d 行缺少占位符字符", i)
		}
	}
}

func TestVersionAtLeast(t *testing.T) {
	cases := []struct {
		v          string
		ma, mi, pa int
		want       bool
	}{
		{"3.7.9", 3, 7, 7, true},
		{"3.7.7", 3, 7, 7, true},
		{"3.6.9", 3, 7, 7, false},
		{"2.9.9", 3, 7, 7, false},
		{"3.8", 3, 7, 7, true},
		{"", 3, 7, 7, false},
	}
	for _, c := range cases {
		if got := versionAtLeast(c.v, c.ma, c.mi, c.pa); got != c.want {
			t.Fatalf("versionAtLeast(%q)=%v，期望 %v", c.v, got, c.want)
		}
	}
}

func TestKittyTransmitChunks(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 8), uint8(y * 8), 120, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}

	seq := KittyTransmit(buf.Bytes(), 20, 10)
	if seq == "" {
		t.Fatal("非空图片应生成传输序列")
	}
	if !strings.Contains(seq, "a=T,f=100,U=1") {
		t.Fatal("首块缺少虚拟 placement 参数")
	}
	if !strings.Contains(seq, "c=20,r=10") {
		t.Fatal("未携带目标网格尺寸")
	}
	// 每块都必须以 APC 结束符收尾。
	if count := strings.Count(seq, "\x1b\\"); count < 1 {
		t.Fatalf("缺少 APC 结束符：%q", seq)
	}
	// 仅有一块时必须是 m=0（最后一块）。
	if strings.Contains(seq, "m=1;") {
		t.Fatalf("单块传输不应标记还有后续：%q", seq[:80])
	}
}

func TestWrapTmux(t *testing.T) {
	seq := "\x1b_Ga=d,d=I\x1b\\"
	wrapped := WrapTmux(seq)
	if !strings.HasPrefix(wrapped, "\x1bPtmux;") {
		t.Fatalf("缺少 tmux DCS 前缀：%q", wrapped)
	}
	if !strings.HasSuffix(wrapped, "\x1b\\") {
		t.Fatalf("缺少 DCS 结束符：%q", wrapped)
	}
	// payload 内的 ESC 必须翻倍，否则会被 tmux 当成自己的序列。
	if !strings.Contains(wrapped, "\x1b\x1b_G") {
		t.Fatalf("payload 里的 ESC 没有翻倍：%q", wrapped)
	}
}

// TestKittyHintOutsideTmux 保证不在 tmux 里时不会留下误导性提示。
func TestKittyHintOutsideTmux(t *testing.T) {
	if os.Getenv("TMUX") != "" {
		t.Skip("running inside tmux")
	}
	_ = KittySupported()
	if hint := KittyHint(); hint != "" {
		t.Fatalf("非 tmux 环境不应有提示，实际 %q", hint)
	}
}

// Package cover 的 Kitty 图形协议支持。
// 使用 Unicode placeholder（U+10EEEE）而不是绝对定位：对 Bubble Tea 来说
// 图片就是普通文本，重绘、滚动、切歌都不会造成行定位漂移。
package cover

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"strings"
)

// kittyImageID 固定图片 ID。42 大于 16，避开终端主题可重定义的颜色索引。
const kittyImageID = 42

// kittyHint 记录检测过程中需要告诉用户的 tmux 状态。
var kittyHint string

// KittyHint 返回需要展示给用户的提示，没有时为为空。
func KittyHint() string { return kittyHint }

// KittySupported 判断当前终端能否用 Unicode placeholder 显示图片。
// tmux 必须开启 allow-passthrough，否则转义序列会被 tmux 吃掉；
// 这里会尝试直接帮用户打开（只影响当前 tmux server，不改配置文件），
// 失败时返回 false 并留下可展示的提示。
func KittySupported() bool {
	kittyHint = ""
	if os.Getenv("TMUX") != "" {
		on := false
		if out, err := exec.Command("tmux", "show", "-gv", "allow-passthrough").Output(); err == nil {
			on = strings.TrimSpace(string(out)) == "on"
		}
		if !on {
			if err := exec.Command("tmux", "set", "-g", "allow-passthrough", "on").Run(); err == nil {
				on = true
				kittyHint = "已自动开启 tmux passthrough · 写入 ~/.tmux.conf 可持久化"
			} else {
				kittyHint = "封面降级：请执行 tmux set -g allow-passthrough on"
				return false
			}
		}
	}
	var supported bool
	switch os.Getenv("TERM_PROGRAM") {
	case "kitty", "ghostty":
		supported = true
	case "iTerm.app":
		supported = versionAtLeast(os.Getenv("TERM_PROGRAM_VERSION"), 3, 7, 7)
	default:
		supported = os.Getenv("KITTY_WINDOW_ID") != ""
	}
	if !supported {
		// 终端本身不支持，tmux 开关与否都无关，别留噪音提示。
		kittyHint = ""
	}
	return supported
}

// KittyNeedsTmuxWrap 报告是否需要把协议序列包进 tmux 的 passthrough DCS。
func KittyNeedsTmuxWrap() bool { return os.Getenv("TMUX") != "" }

// versionAtLeast 解析 "3.7.9" 这样的版本号，忽略非数字后缀。
func versionAtLeast(v string, major, minor, patch int) bool {
	var a, b, c int
	n, _ := fmt.Sscanf(v, "%d.%d.%d", &a, &b, &c)
	if n < 2 {
		return false
	}
	if a != major {
		return a > major
	}
	if b != minor {
		return b > minor
	}
	return n >= 3 && c >= patch
}

// KittyDelete 返回删除当前图片数据的协议序列（切歌前调用）。
func KittyDelete() string {
	return fmt.Sprintf("\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", kittyImageID)
}

// KittyTransmit 把图片字节作为 PNG 传给终端，并创建 cols×rows 的虚拟 placement。
// 数据按 4096 字节分块：控制参数只出现在第一块，其余块只带 m=1/0。
func KittyTransmit(data []byte, cols, rows int) string {
	pngData := toPNG(data)
	if len(pngData) == 0 {
		return ""
	}
	payload := base64.StdEncoding.EncodeToString(pngData)
	const chunkSize = 4096
	chunks := (len(payload) + chunkSize - 1) / chunkSize

	var sb strings.Builder
	for off, i := 0, 0; off < len(payload); off, i = off+chunkSize, i+1 {
		end := off + chunkSize
		if end > len(payload) {
			end = len(payload)
		}
		last := i == chunks-1
		if i == 0 {
			m := 1
			if last {
				m = 0
			}
			fmt.Fprintf(&sb, "\x1b_Ga=T,f=100,U=1,i=%d,c=%d,r=%d,q=2,m=%d;", kittyImageID, cols, rows, m)
		} else {
			sb.WriteString("\x1b_Gm=")
			if last {
				sb.WriteString("0;")
			} else {
				sb.WriteString("1;")
			}
		}
		sb.WriteString(payload[off:end])
		sb.WriteString("\x1b\\")
	}
	return sb.String()
}

// KittyPlaceholders 生成 cols×rows 行占位文本。
// 每格是 U+10EEEE + 行/列变音符，前景色携带 image ID。
// 刻意不设背景色：主流实现都只用前景色，避免终端把非默认背景当作
// 不透明底板盖在图片下面。
func KittyPlaceholders(cols, rows int) []string {
	lines := make([]string, rows)
	for r := 0; r < rows; r++ {
		var sb strings.Builder
		for c := 0; c < cols; c++ {
			fmt.Fprintf(&sb, "\x1b[38;5;%dm%c%c%c",
				kittyImageID, 0x10EEEE, rowColumnDiacritics[r], rowColumnDiacritics[c])
		}
		sb.WriteString("\x1b[0m")
		lines[r] = sb.String()
	}
	return lines
}

// WrapTmux 把协议序列包进 tmux 的 DCS passthrough。
// 规则：前缀 ESC P tmux ;，payload 内每个 ESC 翻倍，末尾 ESC \ 收尾。
func WrapTmux(seq string) string {
	if seq == "" {
		return ""
	}
	return "\x1bPtmux;" + strings.ReplaceAll(seq, "\x1b", "\x1b\x1b") + "\x1b\\"
}

// toPNG 把任意可解码图片转成 PNG；本来就是 PNG 的直接返回，避免重复编码。
func toPNG(data []byte) []byte {
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return data
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil
	}
	return buf.Bytes()
}

// rowColumnDiacritics 是 kitty 官方 rowcolumn-diacritics.txt 的码点表，
// 索引即编码的数字值（0 是 U+0305，1 是 U+030D）。
var rowColumnDiacritics = []rune{
	0x0305, 0x030d, 0x030e, 0x0310, 0x0312, 0x033d, 0x033e, 0x033f, 0x0346, 0x034a, 0x034b, 0x034c,
	0x0350, 0x0351, 0x0352, 0x0357, 0x035b, 0x0363, 0x0364, 0x0365, 0x0366, 0x0367, 0x0368, 0x0369,
	0x036a, 0x036b, 0x036c, 0x036d, 0x036e, 0x036f, 0x0483, 0x0484, 0x0485, 0x0486, 0x0487, 0x0592,
	0x0593, 0x0594, 0x0595, 0x0597, 0x0598, 0x0599, 0x059c, 0x059d, 0x059e, 0x059f, 0x05a0, 0x05a1,
	0x05a8, 0x05a9, 0x05ab, 0x05ac, 0x05af, 0x05c4, 0x0610, 0x0611, 0x0612, 0x0613, 0x0614, 0x0615,
	0x0616, 0x0617, 0x0657, 0x0658, 0x0659, 0x065a, 0x065b, 0x065d, 0x065e, 0x06d6, 0x06d7, 0x06d8,
	0x06d9, 0x06da, 0x06db, 0x06dc, 0x06df, 0x06e0, 0x06e1, 0x06e2, 0x06e4, 0x06e7, 0x06e8, 0x06eb,
	0x06ec, 0x0730, 0x0732, 0x0733, 0x0735, 0x0736, 0x073a, 0x073d, 0x073f, 0x0740, 0x0741, 0x0743,
	0x0745, 0x0747, 0x0749, 0x074a, 0x07eb, 0x07ec, 0x07ed, 0x07ee, 0x07ef, 0x07f0, 0x07f1, 0x07f3,
	0x0816, 0x0817, 0x0818, 0x0819, 0x081b, 0x081c, 0x081d, 0x081e, 0x081f, 0x0820, 0x0821, 0x0822,
	0x0823, 0x0825, 0x0826, 0x0827, 0x0829, 0x082a, 0x082b, 0x082c, 0x082d, 0x0951, 0x0953, 0x0954,
	0x0f82, 0x0f83, 0x0f86, 0x0f87, 0x135d, 0x135e, 0x135f, 0x17dd, 0x193a, 0x1a17, 0x1a75, 0x1a76,
	0x1a77, 0x1a78, 0x1a79, 0x1a7a, 0x1a7b, 0x1a7c, 0x1b6b, 0x1b6d, 0x1b6e, 0x1b6f, 0x1b70, 0x1b71,
	0x1b72, 0x1b73, 0x1cd0, 0x1cd1, 0x1cd2, 0x1cda, 0x1cdb, 0x1ce0, 0x1dc0, 0x1dc1, 0x1dc3, 0x1dc4,
	0x1dc5, 0x1dc6, 0x1dc7, 0x1dc8, 0x1dc9, 0x1dcb, 0x1dcc, 0x1dd1, 0x1dd2, 0x1dd3, 0x1dd4, 0x1dd5,
	0x1dd6, 0x1dd7, 0x1dd8, 0x1dd9, 0x1dda, 0x1ddb, 0x1ddc, 0x1ddd, 0x1dde, 0x1ddf, 0x1de0, 0x1de1,
	0x1de2, 0x1de3, 0x1de4, 0x1de5, 0x1de6, 0x1dfe, 0x20d0, 0x20d1, 0x20d4, 0x20d5, 0x20d6, 0x20d7,
	0x20db, 0x20dc, 0x20e1, 0x20e7, 0x20e9, 0x20f0, 0x2cef, 0x2cf0, 0x2cf1, 0x2de0, 0x2de1, 0x2de2,
	0x2de3, 0x2de4, 0x2de5, 0x2de6, 0x2de7, 0x2de8, 0x2de9, 0x2dea, 0x2deb, 0x2dec, 0x2ded, 0x2dee,
	0x2def, 0x2df0, 0x2df1, 0x2df2, 0x2df3, 0x2df4, 0x2df5, 0x2df6, 0x2df7, 0x2df8, 0x2df9, 0x2dfa,
	0x2dfb, 0x2dfc, 0x2dfd, 0x2dfe, 0x2dff, 0xa66f, 0xa67c, 0xa67d, 0xa6f0, 0xa6f1, 0xa8e0, 0xa8e1,
	0xa8e2, 0xa8e3, 0xa8e4, 0xa8e5, 0xa8e6, 0xa8e7, 0xa8e8, 0xa8e9, 0xa8ea, 0xa8eb, 0xa8ec, 0xa8ed,
	0xa8ee, 0xa8ef, 0xa8f0, 0xa8f1, 0xaab0, 0xaab2, 0xaab3, 0xaab7, 0xaab8, 0xaabe, 0xaabf, 0xaac1,
	0xfe20, 0xfe21, 0xfe22, 0xfe23, 0xfe24, 0xfe25, 0xfe26, 0x10a0f, 0x10a38, 0x1d185, 0x1d186, 0x1d187,
	0x1d188, 0x1d189, 0x1d1aa, 0x1d1ab, 0x1d1ac, 0x1d1ad, 0x1d242, 0x1d243, 0x1d244,
}

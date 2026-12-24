package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Palette 沿用参考截图的暗色主题配色。
var (
	ColorBg       = lipgloss.Color("#1B1D22")
	ColorPanel    = lipgloss.Color("#22252C")
	ColorPanelAlt = lipgloss.Color("#2A2E36")
	ColorText     = lipgloss.Color("#E6E6E6")
	ColorMuted    = lipgloss.Color("#8A8F98")
	ColorOrange   = lipgloss.Color("#e0c8ba")
	ColorSeen    = lipgloss.Color("#b0b1af")
	ColorGreen    = lipgloss.Color("#c9daa7")
	Purple        = lipgloss.Color("#dbb0f8")
	ColorError    = lipgloss.Color("#e4bbbb")
)

var (
	TitleStyle  = lipgloss.NewStyle().Bold(true).Foreground(ColorText)
	BrandStyle  = lipgloss.NewStyle().Bold(true).Foreground(Purple)
	MutedStyle  = lipgloss.NewStyle().Foreground(ColorMuted)
	AccentStyle = lipgloss.NewStyle().Foreground(ColorGreen)
	PurpleStyle = lipgloss.NewStyle().Foreground(Purple)
	WarnStyle   = lipgloss.NewStyle().Foreground(ColorOrange)
	ErrorStyle  = lipgloss.NewStyle().Foreground(ColorError)

	// 队列排版：歌名承担视觉重量，歌手与专辑刻意用不同色相，
	// 三行信息不会糊在一起。
	QueueTitleStyle  = lipgloss.NewStyle().Bold(true).Foreground(ColorText)
	QueueArtistStyle = lipgloss.NewStyle().Foreground(Purple)
	QueueAlbumStyle  = lipgloss.NewStyle().Foreground(ColorMuted)
	QueueTimeStyle   = lipgloss.NewStyle().Foreground(ColorMuted)

	// 两种扁平状态，完全不用底色：橙色表示正在播放，绿色表示光标所在行。
	QueuePlayingStyle   = lipgloss.NewStyle().Foreground(ColorOrange).Bold(true)
	QueueSelectedStyle  = lipgloss.NewStyle().Foreground(ColorGreen).Bold(true)
	QueueMarkerPlaying  = lipgloss.NewStyle().Foreground(ColorOrange).Bold(true)
	QueueMarkerSelected = lipgloss.NewStyle().Foreground(ColorGreen).Bold(true)

	QueueItemStyle = lipgloss.NewStyle().Padding(0, 1)

	PanelStyle = lipgloss.NewStyle().Foreground(ColorText)

	// PanelPadStyle 统一左右面板的内边距：上下各 1 行、左右各 2 列，
	// 队列与正在播放两块因此能在同一基线上对齐。
	PanelPadStyle = lipgloss.NewStyle().Padding(1, 2)

	// DividerStyle 是两个面板之间的竖线，刻意用低对比灰避免抢视线。
	DividerStyle = lipgloss.NewStyle().Foreground(ColorPanelAlt)

	HeaderStyle = lipgloss.NewStyle().
			Foreground(ColorText).
			Padding(0, 1)

	SearchStyle = lipgloss.NewStyle().
			Foreground(ColorText).
			Padding(0, 1)

	NowPlayingStyle = lipgloss.NewStyle().Padding(1, 2)

	// 歌词三态：已唱（灰）、未唱（白）、播放头所在行（浅绿）。
	LyricSeenStyle                = lipgloss.NewStyle().Foreground(ColorSeen)
	LyricUpcomingStyle            = lipgloss.NewStyle().Foreground(Purple)
	LyricActiveStyle              = lipgloss.NewStyle().Foreground(ColorGreen).Bold(true)
	LyricTranslationStyle         = lipgloss.NewStyle().Foreground(ColorPanelAlt)
	LyricUpcomingTranslationStyle = lipgloss.NewStyle().Foreground(ColorMuted)
	SectionLabelStyle             = lipgloss.NewStyle().Foreground(ColorOrange).Bold(true)

	FooterStyle = lipgloss.NewStyle().Foreground(ColorText)

	OverlayStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(ColorMuted).
			Padding(1, 2)
)

// Truncate 按终端显示列宽截断字符串（中文按 2 列计算），超长时补省略号。
func Truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= width {
		return s
	}
	if width == 1 {
		return "…"
	}
	var b strings.Builder
	used := 0
	for _, r := range s {
		w := lipgloss.Width(string(r))
		if used+w > width-1 {
			break
		}
		b.WriteRune(r)
		used += w
	}
	return b.String() + "…"
}

// PadRight 把字符串右侧补空格到指定显示宽度，用于表格对齐。
func PadRight(s string, width int) string {
	s = Truncate(s, width)
	return s + strings.Repeat(" ", maxInt(0, width-lipgloss.Width(s)))
}

// maxInt 返回两个整数中的较大值。
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// PlaceOverlay 把一个浮层居中叠加到基础画面之上，用于帮助、登录、搜索结果等弹窗。
func PlaceOverlay(base, overlay string) string {
	lines := strings.Split(base, "\n")
	if len(lines) == 0 {
		return overlay
	}
	baseWidth := 0
	for _, line := range lines {
		if w := lipgloss.Width(line); w > baseWidth {
			baseWidth = w
		}
	}
	oLines := strings.Split(overlay, "\n")
	oWidth := 0
	for _, line := range oLines {
		if w := lipgloss.Width(line); w > oWidth {
			oWidth = w
		}
	}
	left := (baseWidth - oWidth) / 2
	top := (len(lines) - len(oLines)) / 2
	if left < 0 {
		left = 0
	}
	if top < 0 {
		top = 0
	}
	var out []string
	out = append(out, lines[:minInt(top, len(lines))]...)
	for i, line := range oLines {
		idx := top + i
		if idx >= len(lines) {
			out = append(out, line)
			continue
		}
		prefix := strings.Repeat(" ", left)
		suffix := ""
		if w := lipgloss.Width(prefix + line); w < baseWidth {
			suffix = strings.Repeat(" ", baseWidth-w)
		}
		out = append(out, prefix+line+suffix)
	}
	out = append(out, lines[minInt(top+len(oLines), len(lines)):]...)
	return strings.Join(out, "\n")
}

// minInt 返回两个整数中的较小值。
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ProgressBar 用方块字符画一条进度条，ratio 会被钳制到 0~1。
func ProgressBar(ratio float64, width int) string {
	if width <= 0 {
		return ""
	}
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := int(ratio * float64(width))
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

// CenterLine 把一行文本在给定宽度内居中。
func CenterLine(s string, width int) string {
	w := lipgloss.Width(s)
	if w >= width {
		return s
	}
	pad := (width - w) / 2
	return strings.Repeat(" ", pad) + s
}

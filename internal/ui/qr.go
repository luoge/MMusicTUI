package ui

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var (
	qrDark  = lipgloss.Color("#000000")
	qrLight = lipgloss.Color("#FFFFFF")
)

// RenderQR 把二维码图片渲染成终端字符块。
// 做法是先定位暗像素外接框、用游程推断模块边长，再按模块中心采样，
// 这样 470×470 的微信二维码在终端里仍然可扫。
func RenderQR(data []byte, maxWidth int) (string, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("decode qr image: %w", err)
	}
	bounds := img.Bounds()
	if bounds.Dx() == 0 || bounds.Dy() == 0 {
		return "", fmt.Errorf("invalid qr image")
	}

	dark := func(x, y int) bool {
		r, g, b, _ := img.At(x, y).RGBA()
		luma := 0.299*float64(r>>8) + 0.587*float64(g>>8) + 0.114*float64(b>>8)
		return luma < 128
	}

	minX, minY := bounds.Max.X, bounds.Max.Y
	maxX, maxY := bounds.Min.X-1, bounds.Min.Y-1
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if dark(x, y) {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX < minX || maxY < minY {
		return "", fmt.Errorf("qr image has no dark modules")
	}

	module := detectModuleSize(minX, minY, maxX, maxY, dark)
	if module < 1 {
		return "", fmt.Errorf("cannot detect qr module size")
	}
	cols := (maxX - minX + 1) / module
	rows := (maxY - minY + 1) / module
	if cols == 0 || rows == 0 {
		return "", fmt.Errorf("invalid qr module grid %dx%d", cols, rows)
	}

	// 二维码规范要求四周留出两个模块的静区，否则扫码容易失败。
	quiet := 2
	totalCols := cols + quiet*2
	totalRows := rows + quiet*2
	if maxWidth > 0 && totalCols > maxWidth*2 {
		return "", fmt.Errorf("qr grid %d columns is too wide for terminal", totalCols)
	}

	moduleDark := func(col, row int) bool {
		if col < quiet || row < quiet || col >= quiet+cols || row >= quiet+rows {
			return false // white quiet zone
		}
		mx := minX + (col-quiet)*module + module/2
		my := minY + (row-quiet)*module + module/2
		if mx >= bounds.Max.X || my >= bounds.Max.Y {
			return false
		}
		return dark(mx, my)
	}

	var sb strings.Builder
	for row := 0; row < totalRows; row += 2 {
		for col := 0; col < totalCols; col++ {
			top := moduleDark(col, row)
			bottom := row+1 < totalRows && moduleDark(col, row+1)
			fg, bg := qrLight, qrLight
			if top {
				fg = qrDark
			}
			if bottom {
				bg = qrDark
			}
			sb.WriteString(lipgloss.NewStyle().Foreground(fg).Background(bg).Render("▀"))
		}
		sb.WriteString("\n")
	}
	return sb.String(), nil
}

// detectModuleSize 通过扫描连续黑白游程推断二维码模块的像素边长，
// 取所有游程长度的最大值，避免边缘噪声干扰。
func detectModuleSize(minX, minY, maxX, maxY int, dark func(x, y int) bool) int {
	counts := map[int]int{}
	for y := minY; y <= maxY; y++ {
		prev := dark(minX, y)
		run := 0
		for x := minX; x <= maxX; x++ {
			d := dark(x, y)
			if d == prev {
				run++
				continue
			}
			if run >= 2 {
				counts[run]++
			}
			prev, run = d, 1
		}
		if run >= 2 {
			counts[run]++
		}
	}

	best := 0
	for run, count := range counts {
		if count < 8 {
			continue
		}
		if best == 0 || run < best {
			best = run
		}
	}
	if best == 0 {
		width := maxX - minX + 1
		for guess := width / 60; guess >= 1; guess-- {
			if width%guess == 0 {
				return guess
			}
		}
	}
	return best
}

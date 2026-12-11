// Package cover 用 ANSI 真彩色半块字符在终端里绘制专辑封面。
// 不依赖任何图片协议，因此 24 位色终端都能显示。
package cover

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Art 是缩放完成、可直接渲染的像素块：RGB 按行优先存三个字节一个像素。
type Art struct {
	Width  int
	Height int
	RGB    []byte
}

// panelRGB 是透明封面合成时使用的面板底色。
var panelRGB = [3]uint8{0x22, 0x25, 0x2C}

// Decode 把原始图片字节解码并缩放成 cellsW×cellsH 个字符格的封面块。
// 一个字符格由上下两个像素组成（半块字符），所以实际像素是 cellsW×(cellsH*2)。
func Decode(data []byte, cellsW, cellsH int) (*Art, error) {
	if cellsW <= 0 || cellsH <= 0 {
		return nil, fmt.Errorf("cover: invalid cell size %dx%d", cellsW, cellsH)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("cover: decode image: %w", err)
	}
	return Scale(img, cellsW, cellsH), nil
}

// Scale 用 Lanczos3 重采样把图片缩放到目标像素尺寸。
// 平均在线性光空间完成（sRGB→linear→平均→sRGB），避免缩略图整体发暗；
// Lanczos 的负旁瓣能保住边缘，再补一次轻度 unsharp 找回大比例降采样丢掉的细节。
func Scale(img image.Image, cellsW, cellsH int) *Art {
	pixelH := cellsH * 2
	bounds := img.Bounds()
	srcW, srcH := bounds.Dx(), bounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return &Art{Width: cellsW, Height: pixelH, RGB: make([]byte, cellsW*pixelH*3)}
	}

	out := &Art{Width: cellsW, Height: pixelH, RGB: make([]byte, cellsW*pixelH*3)}
	scaleX := float64(srcW) / float64(cellsW)
	scaleY := float64(srcH) / float64(pixelH)
	// 500px 的图缩到 20px 时原始半径会到 75px，卷积性价比太低；
	// 限到源尺寸的一半，视觉上没差别。
	supportX := math.Min(3*scaleX, float64(srcW)/2)
	supportY := math.Min(3*scaleY, float64(srcH)/2)

	for y := 0; y < pixelH; y++ {
		centerY := (float64(y) + 0.5) * scaleY
		y0 := clampInt(int(centerY-supportY), 0, srcH)
		y1 := clampInt(int(centerY+supportY)+1, 0, srcH)
		for x := 0; x < cellsW; x++ {
			centerX := (float64(x) + 0.5) * scaleX
			x0 := clampInt(int(centerX-supportX), 0, srcW)
			x1 := clampInt(int(centerX+supportX)+1, 0, srcW)

			var sumR, sumG, sumB, sumW float64
			for sy := y0; sy < y1; sy++ {
				wy := lanczos3((float64(sy) + 0.5 - centerY) / scaleY)
				if wy == 0 {
					continue
				}
				for sx := x0; sx < x1; sx++ {
					wx := lanczos3((float64(sx) + 0.5 - centerX) / scaleX)
					w := wx * wy
					if w == 0 {
						continue
					}
					r, g, b, a := img.At(bounds.Min.X+sx, bounds.Min.Y+sy).RGBA()
					af := float64(a) / 65535
					// 先按 alpha 合成到终端底色，再在线性光空间加权。
					sumR += w * (srgbToLinear[uint8(r>>8)]*af + srgbToLinear[panelRGB[0]]*(1-af))
					sumG += w * (srgbToLinear[uint8(g>>8)]*af + srgbToLinear[panelRGB[1]]*(1-af))
					sumB += w * (srgbToLinear[uint8(b>>8)]*af + srgbToLinear[panelRGB[2]]*(1-af))
					sumW += w
				}
			}
			if sumW == 0 {
				continue
			}
			i := (y*cellsW + x) * 3
			out.RGB[i] = linearToSRGB(sumR / sumW)
			out.RGB[i+1] = linearToSRGB(sumG / sumW)
			out.RGB[i+2] = linearToSRGB(sumB / sumW)
		}
	}
	sharpen(out)
	return out
}

// lanczos3 是三旁瓣 sinc 窗，x 以源像素为单位。
func lanczos3(x float64) float64 {
	if x == 0 {
		return 1
	}
	if x <= -3 || x >= 3 {
		return 0
	}
	p := math.Pi * x
	return 3 * math.Sin(p) * math.Sin(p/3) / (p * p)
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// sharpen 是 3×3 的 unsharp mask。Lanczos 本身已经补回不少边缘，
// 这里强度比纯盒式降采样时低一档，避免小图上出现光晕。
func sharpen(art *Art) {
	const amount = 0.35
	src := make([]byte, len(art.RGB))
	copy(src, art.RGB)
	w, h := art.Width, art.Height
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			for c := 0; c < 3; c++ {
				center := float64(src[(y*w+x)*3+c])
				sum, n := 0.0, 0.0
				for dy := -1; dy <= 1; dy++ {
					ny := y + dy
					if ny < 0 || ny >= h {
						continue
					}
					for dx := -1; dx <= 1; dx++ {
						nx := x + dx
						if nx < 0 || nx >= w {
							continue
						}
						sum += float64(src[(ny*w+nx)*3+c])
						n++
					}
				}
				blur := sum / n
				v := center + amount*(center-blur)
				if v < 0 {
					v = 0
				}
				if v > 255 {
					v = 255
				}
				art.RGB[(y*w+x)*3+c] = uint8(v)
			}
		}
	}
}

var srgbToLinear [256]float64

// init 预计算 sRGB→线性光的查找表，避免缩放时反复做 pow 运算。
func init() {
	for i := 0; i < 256; i++ {
		c := float64(i) / 255
		if c <= 0.04045 {
			srgbToLinear[i] = c / 12.92
		} else {
			srgbToLinear[i] = math.Pow((c+0.055)/1.055, 2.4)
		}
	}
}

// linearToSRGB 把线性光值转回 sRGB 字节（含 gamma 校正与钳位）。
func linearToSRGB(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	var c float64
	if v <= 0.0031308 {
		c = v * 12.92
	} else {
		c = 1.055*math.Pow(v, 1/2.4) - 0.055
	}
	if c < 0 {
		c = 0
	}
	if c > 1 {
		c = 1
	}
	return uint8(c*255 + 0.5)
}

// Render 把像素块转换成 ANSI 真彩色半块字符行。
// 每个字符用前景色画上半像素、背景色画下半像素（▀），返回 cellsH 行字符串。
func Render(art *Art) []string {
	if art == nil || art.Width <= 0 || art.Height < 2 {
		return nil
	}
	rows := art.Height / 2
	lines := make([]string, 0, rows)
	for row := 0; row < rows; row++ {
		var sb strings.Builder
		for x := 0; x < art.Width; x++ {
			top := (row*2*art.Width + x) * 3
			bottom := ((row*2+1)*art.Width + x) * 3
			sb.WriteString(fmt.Sprintf("\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀",
				art.RGB[top], art.RGB[top+1], art.RGB[top+2],
				art.RGB[bottom], art.RGB[bottom+1], art.RGB[bottom+2]))
		}
		sb.WriteString("\x1b[0m")
		lines = append(lines, sb.String())
	}
	return lines
}

// Placeholder 在封面缺失时生成一块中性色占位，保证排版不塌陷。
func Placeholder(cellsW, cellsH int) []string {
	lines := make([]string, 0, cellsH)
	block := "\x1b[38;2;44;48;58m\x1b[48;2;44;48;58m" + strings.Repeat("▀", cellsW) + "\x1b[0m"
	for i := 0; i < cellsH; i++ {
		lines = append(lines, block)
	}
	return lines
}

// Fetch 读取封面图片字节，限制 8MB 防止异常大图拖垮内存。
// 支持 http(s) 与本地文件（file:// 前缀或绝对路径），后者用于本地音乐库。
func Fetch(ctx context.Context, url string) ([]byte, error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return nil, fmt.Errorf("cover: empty url")
	}
	if strings.HasPrefix(url, "file://") || filepath.IsAbs(url) {
		path := strings.TrimPrefix(url, "file://")
		info, err := os.Stat(path)
		if err != nil {
			return nil, fmt.Errorf("cover: %w", err)
		}
		if info.Size() > 8<<20 {
			return nil, fmt.Errorf("cover: file too large")
		}
		return os.ReadFile(path)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://y.qq.com/")
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cover: http status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("cover: empty body")
	}
	return data, nil
}

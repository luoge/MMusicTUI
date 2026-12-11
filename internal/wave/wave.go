// Package wave 借助 ffmpeg 把音频流解析成紧凑的波形包络。
package wave

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os/exec"
	"strings"
	"time"
)

var levels = []rune("▁▂▃▄▅▆▇█")

// Available 检查系统里是否有 ffmpeg；没有时上层会优雅跳过波形。
func Available() bool {
	_, err := exec.LookPath("ffmpeg")
	return err == nil
}

// FrameRate 是每秒音频切出的包络帧数。
// 25fps 对滚动的示波器足够平滑，缓存体积也很小。
const FrameRate = 25

// Frames 用 ffmpeg 把音频解码成单声道 PCM，再按固定帧率算出整首曲目的 RMS 包络。
// 返回值中每一项是约 40ms（25fps）窗口的响度，播放时据此滑动窗口绘制示波器。
func Frames(ctx context.Context, url string, maxSeconds int) ([]float64, error) {
	if strings.TrimSpace(url) == "" {
		return nil, fmt.Errorf("wave: empty url")
	}
	if maxSeconds <= 0 {
		maxSeconds = 900
	}
	if !Available() {
		return nil, fmt.Errorf("wave: ffmpeg not found")
	}

	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	const sampleRate = 8000
	args := []string{"-v", "error", "-nostdin"}
	// -headers 只对 http 协议生效；对本地文件传入会直接报 Option not found，
	// 因此只在 http(s) 输入时才加。
	if strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://") {
		args = append(args, "-headers", "Referer: http://y.qq.com\r\nUser-Agent: Mozilla/5.0\r\n")
	}
	args = append(args,
		"-i", url,
		"-t", fmt.Sprintf("%d", maxSeconds),
		"-vn", "-ac", "1", "-ar", fmt.Sprintf("%d", sampleRate),
		"-f", "s16le", "-",
	)
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("wave: start ffmpeg: %w", err)
	}

	raw, readErr := io.ReadAll(io.LimitReader(stdout, 96<<20))
	waitErr := cmd.Wait()
	if readErr != nil && len(raw) == 0 {
		return nil, fmt.Errorf("wave: read pcm: %w", readErr)
	}
	if waitErr != nil && len(raw) == 0 {
		return nil, fmt.Errorf("wave: ffmpeg failed: %s", lastLine(stderr.String()))
	}

	samples := len(raw) / 2
	if samples == 0 {
		return nil, fmt.Errorf("wave: no audio decoded")
	}

	frameSamples := sampleRate / FrameRate
	if frameSamples < 1 {
		frameSamples = 1
	}
	count := samples / frameSamples
	frames := make([]float64, 0, count)
	maxRMS := 0.0
	for i := 0; i < count; i++ {
		start := i * frameSamples
		end := start + frameSamples
		if end > samples {
			end = samples
		}
		// RMS 比峰值更贴近听感：流行乐的母带峰值几乎恒定，
		// 按峰值画出来就是一块实心方块。
		sumSquares := 0.0
		for j := start; j < end; j++ {
			v := int16(uint16(raw[j*2]) | uint16(raw[j*2+1])<<8)
			amp := float64(v) / 32768.0
			sumSquares += amp * amp
		}
		rms := math.Sqrt(sumSquares / float64(end-start))
		if rms > maxRMS {
			maxRMS = rms
		}
		frames = append(frames, rms)
	}
	if maxRMS <= 0.0001 {
		return nil, fmt.Errorf("wave: silent audio")
	}
	for i := range frames {
		// 按最响的一帧归一化，再用一个温和的曲线抬升安静段落，
		// 不会把整首歌压成一条等高线。
		v := frames[i] / maxRMS
		frames[i] = math.Pow(v, 0.75)
	}
	return frames, nil
}

// Bars 把包络重采样成 width 列的方块字符，用于单行显示。
// 空数据会返回一排最低电平，保证界面宽度稳定。
func Bars(peaks []float64, width int) []rune {
	if width <= 0 {
		return nil
	}
	out := make([]rune, 0, width)
	if len(peaks) == 0 {
		for i := 0; i < width; i++ {
			out = append(out, levels[0])
		}
		return out
	}
	for i := 0; i < width; i++ {
		start := i * len(peaks) / width
		end := (i + 1) * len(peaks) / width
		if end <= start {
			end = start + 1
		}
		if end > len(peaks) {
			end = len(peaks)
		}
		peak := 0.0
		for j := start; j < end; j++ {
			if peaks[j] > peak {
				peak = peaks[j]
			}
		}
		if peak < 0 {
			peak = 0
		}
		if peak > 1 {
			peak = 1
		}
		idx := int(peak * float64(len(levels)-1))
		if idx < 0 {
			idx = 0
		}
		if idx >= len(levels) {
			idx = len(levels) - 1
		}
		out = append(out, levels[idx])
	}
	return out
}

// Bars2 把包络渲染成两行、共 16 级的柱状波形。
// 单行 8 级的起伏太小，视觉上接近一条平线；两行叠加后动态范围翻倍。
// 返回顺序是 [上行, 下行]，空格表示该列没有达到对应高度。
func Bars2(peaks []float64, width int) [2][]rune {
	top := make([]rune, width)
	bottom := make([]rune, width)
	for i := 0; i < width; i++ {
		top[i], bottom[i] = ' ', ' '
	}
	if width <= 0 || len(peaks) == 0 {
		return [2][]rune{top, bottom}
	}
	for i := 0; i < width; i++ {
		start := i * len(peaks) / width
		end := (i + 1) * len(peaks) / width
		if end <= start {
			end = start + 1
		}
		if end > len(peaks) {
			end = len(peaks)
		}
		peak := 0.0
		for j := start; j < end; j++ {
			if peaks[j] > peak {
				peak = peaks[j]
			}
		}
		level := int(peak*16 + 0.5)
		if level < 0 {
			level = 0
		}
		if level > 16 {
			level = 16
		}
		if level >= 1 {
			idx := level
			if idx > len(levels) {
				idx = len(levels)
			}
			bottom[i] = levels[idx-1]
		}
		if level > len(levels) {
			top[i] = levels[level-len(levels)-1]
		}
	}
	return [2][]rune{top, bottom}
}

// Encode 把包络序列化成 JSON，供本地缓存复用。
func Encode(peaks []float64) []byte {
	data, _ := json.Marshal(peaks)
	return data
}

// Decode 从缓存 JSON 还原包络。
func Decode(data []byte) ([]float64, error) {
	var peaks []float64
	if err := json.Unmarshal(data, &peaks); err != nil {
		return nil, err
	}
	return peaks, nil
}

// lastLine 取多行文本的最后一行，用于把 ffmpeg 的 stderr 压缩成一条错误信息。
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) == 0 {
		return s
	}
	return lines[len(lines)-1]
}

// Package lyric 负责把 LRC 文本解析成带时间戳的歌词行。
package lyric

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"music-tui/internal/music"
)

var tagPattern = regexp.MustCompile(`\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\]`)

// Parse 把 LRC 文本解析成带时间戳的歌词行。
// 同一时间戳出现两行时，第二行会被当成第一行的翻译（常见于双语歌词）。
func Parse(raw string) *music.Lyrics {
	result := &music.Lyrics{}
	if strings.TrimSpace(raw) == "" {
		return result
	}

	type entry struct {
		at   time.Duration
		text string
	}
	var entries []entry

	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		matches := tagPattern.FindAllStringSubmatchIndex(line, -1)
		if len(matches) == 0 {
			continue
		}
		// [ar:...] 这类元信息标签不匹配时间戳正则，会被自动跳过。
		text := line[matches[len(matches)-1][1]:]
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		for _, m := range matches {
			at := parseStamp(line[m[2]:m[3]], line[m[4]:m[5]], line[m[6]:m[7]])
			entries = append(entries, entry{at: at, text: text})
		}
	}

	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].at == entries[j].at {
			return i < j
		}
		return entries[i].at < entries[j].at
	})

	for _, e := range entries {
		if len(result.Lines) > 0 {
			last := &result.Lines[len(result.Lines)-1]
			if last.At == e.at && last.Translation == "" {
				last.Translation = e.text
				continue
			}
		}
		result.Lines = append(result.Lines, music.LyricLine{At: e.at, Text: e.text})
	}
	return result
}

// Build 解析主歌词并把独立的翻译表按时间戳合并进去。
// QQ 音乐的翻译是单独一份 LRC，而不是交错写在主歌词里。
func Build(lrc, translation string) *music.Lyrics {
	result := Parse(lrc)
	if strings.TrimSpace(translation) == "" {
		return result
	}
	byTime := make(map[time.Duration]string)
	for _, line := range Parse(translation).Lines {
		if line.Text != "" {
			byTime[line.At] = line.Text
		}
	}
	for i := range result.Lines {
		if result.Lines[i].Translation != "" {
			continue
		}
		if text, ok := byTime[result.Lines[i].At]; ok {
			result.Lines[i].Translation = text
		}
	}
	return result
}

// parseStamp 把 LRC 的 [分:秒.毫秒] 三段转换成 time.Duration，
// 并兼容 1/2/3 位小数（分别按 100ms/10ms/1ms 处理）。
func parseStamp(min, sec, frac string) time.Duration {
	m, _ := strconv.Atoi(min)
	s, _ := strconv.Atoi(sec)
	f, _ := strconv.Atoi(frac)
	switch len(frac) {
	case 0:
	case 1:
		f *= 100
	case 2:
		f *= 10
	}
	return time.Duration(m)*time.Minute + time.Duration(s)*time.Second + time.Duration(f)*time.Millisecond
}

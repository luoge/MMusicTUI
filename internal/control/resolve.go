package control

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"music-tui/internal/music"
)

// ResolveResult 是双源解析的结果。
type ResolveResult struct {
	Songs    []music.Song
	Source   string // local / kuwo / mixed
	Warnings []string
}

// Resolver 按「本地 → 酷我」顺序查歌并合并去重，本地结果优先保留。
// 这里刻意不涉及 QQ：AI 控制命令只使用本地库与酷我。
type Resolver struct {
	Providers map[music.Source]music.Provider
}

// Resolve 解析一次搜索/播放请求。
func (r *Resolver) Resolve(ctx context.Context, req Request) (*ResolveResult, error) {
	query := strings.TrimSpace(req.Query)
	artist := strings.TrimSpace(req.Artist)
	if query == "" {
		parts := make([]string, 0, 2)
		if title := strings.TrimSpace(req.Title); title != "" {
			parts = append(parts, title)
		}
		if artist != "" {
			parts = append(parts, artist)
		}
		query = strings.Join(parts, " ")
	} else if artist != "" && !containsNormalized(query, artist) {
		// 位置参数与 --artist 同时给出时，把歌手补进搜索词，提高命中精度。
		query = query + " " + artist
	}
	if query == "" {
		return nil, fmt.Errorf("缺少搜索关键词")
	}

	sources := []music.Source{music.SourceLocal, music.SourceKuwo}
	switch strings.ToLower(strings.TrimSpace(req.Source)) {
	case "", "auto":
	case "local":
		sources = []music.Source{music.SourceLocal}
	case "kuwo":
		sources = []music.Source{music.SourceKuwo}
	default:
		return nil, fmt.Errorf("不支持的来源 %q（仅支持 auto/local/kuwo）", req.Source)
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 10
	}
	// 酷我多取一些，保证合并去重后仍有足够的曲目。
	perSourceLimit := limit * 2
	if perSourceLimit < 20 {
		perSourceLimit = 20
	}

	var out []music.Song
	seen := make(map[string]bool)
	used := make(map[music.Source]bool)
	var warnings []string

	for _, src := range sources {
		provider := r.Providers[src]
		if provider == nil {
			warnings = append(warnings, fmt.Sprintf("%s 平台不可用", sourceLabel(src)))
			continue
		}
		songs, err := provider.Search(ctx, query, music.SearchSongs, perSourceLimit)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s 搜索失败: %v", sourceLabel(src), err))
			continue
		}
		for _, song := range songs {
			if !artistMatches(song, req.Artist) {
				continue
			}
			key := songIdentity(song)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, song)
			used[src] = true
		}
	}

	source := "mixed"
	if len(used) == 1 {
		for src := range used {
			source = string(src)
		}
	}

	// 歌名收敛。两种模式：
	//   严格：显式给了 --title。完全相等优先，其次「歌名 + 版本说明」的前缀匹配，
	//         再不行才回退到最相关的一首。这样「播放某某歌」只加入这一首，
	//         而不是把同名的一系列版本都塞进队列。
	//   宽松：play + 自由关键词（没给 --title）。只有当关键词能精确命中歌名时才收敛，
	//         否则按歌手/关键词的搜索结果返回，避免「play 陈粒」这种查歌手的用法被误伤。
	// search 一律保留全部候选，只把完全匹配的排到前面，方便调用方自己挑版本。
	switch {
	case req.Action == ActionSearch:
		if want := strings.TrimSpace(req.Title); want != "" {
			out = sortExactFirst(out, want)
		}
	case strings.TrimSpace(req.Title) != "":
		want := strings.TrimSpace(req.Title)
		filtered, level := filterByTitle(out, want)
		switch {
		case len(filtered) > 0:
			out = filtered
			if level < titleExact {
				warnings = append(warnings, fmt.Sprintf(
					"没有找到歌名完全匹配 %q 的曲目，已按「%s…」前缀匹配到 %d 首", want, want, len(filtered)))
			}
		case len(out) > 0:
			// 一个版本都没匹配上：保守起见只保留最相关的一首，
			// 避免把「吻别的童话」这类无关曲目整批塞进队列。
			warnings = append(warnings, fmt.Sprintf(
				"没有找到歌名匹配 %q 的曲目，已回退到最相关的结果「%s」", want, out[0].Title))
			out = out[:1]
		default:
			warnings = append(warnings, fmt.Sprintf("没有找到歌名匹配 %q 的曲目", want))
		}
	case strings.TrimSpace(req.Query) != "":
		want := strings.TrimSpace(req.Query)
		if filtered, _ := filterByTitle(out, want); len(filtered) > 0 {
			out = filtered
		} else {
			out = sortExactFirst(out, want)
		}
	}

	if len(out) == 0 && len(warnings) == 0 {
		warnings = append(warnings, "没有找到匹配的歌曲")
	}
	return &ResolveResult{Songs: out, Source: source, Warnings: warnings}, nil
}

// 歌名匹配级别。
const (
	titleNoMatch = iota // 不匹配
	titlePrefix         // 歌名以请求歌名开头，后面跟版本说明
	titleExact          // 规范化后完全相等
)

// titleMatchLevel 判断歌曲歌名与请求歌名的匹配级别。
func titleMatchLevel(songTitle, want string) int {
	got := normalize(songTitle)
	w := normalize(want)
	if got == "" || w == "" {
		return titleNoMatch
	}
	if got == w {
		return titleExact
	}
	// 只接受「歌名 + 分隔符 + 版本说明」的前缀形式，
	// 避免「吻别2」「吻别的童话」这类不同的歌被误判成同一首。
	if strings.HasPrefix(got, w) {
		rest := got[len(w):]
		if r, size := utf8.DecodeRuneInString(rest); size > 0 {
			switch r {
			case '(', ' ', '[', '【', '（', '《':
				return titlePrefix
			}
		}
	}
	return titleNoMatch
}

// filterByTitle 按歌名过滤候选：优先完全相等，其次前缀匹配。都不中则返回空。
func filterByTitle(songs []music.Song, want string) ([]music.Song, int) {
	for _, level := range []int{titleExact, titlePrefix} {
		var out []music.Song
		for _, s := range songs {
			if titleMatchLevel(s.Title, want) == level {
				out = append(out, s)
			}
		}
		if len(out) > 0 {
			return out, level
		}
	}
	return nil, titleNoMatch
}

// sortExactFirst 稳定地把歌名完全匹配的候选排到最前，其余保持原顺序。
func sortExactFirst(songs []music.Song, want string) []music.Song {
	var exact, rest []music.Song
	for _, s := range songs {
		if titleMatchLevel(s.Title, want) == titleExact {
			exact = append(exact, s)
		} else {
			rest = append(rest, s)
		}
	}
	return append(exact, rest...)
}

// normalize 做保守规范化：小写、去首尾空白、全角转半角、压缩连续空白。
// 刻意不剥离 (Live)/(伴奏) 这类后缀，避免把不同录音当成同一首歌。
func normalize(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Map(func(r rune) rune {
		if r >= 0xff01 && r <= 0xff5e {
			return r - 0xfee0
		}
		if unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// containsNormalized 判断 haystack 规范化后是否包含 needle（同样规范化）。
func containsNormalized(haystack, needle string) bool {
	n := normalize(needle)
	if n == "" {
		return true
	}
	return strings.Contains(normalize(haystack), n)
}

// songIdentity 生成业务去重键：歌名 + 歌手。
// 跨库 Key（local:<id> / kuwo:<rid>）必然不同，不能用来去重。
func songIdentity(song music.Song) string {
	return normalize(song.Title) + "\x00" + normalize(song.Artist)
}

// artistMatches 在指定歌手时过滤掉翻唱等非目标歌手的曲目。
func artistMatches(song music.Song, artist string) bool {
	want := normalize(artist)
	if want == "" {
		return true
	}
	got := normalize(song.Artist)
	if got == "" {
		return true // 本地曲目可能没有歌手字段
	}
	return strings.Contains(got, want) || strings.Contains(want, got)
}

// sourceLabel 把来源常量换成给用户看的中文名。
func sourceLabel(src music.Source) string {
	switch src {
	case music.SourceLocal:
		return "本地库"
	case music.SourceKuwo:
		return "酷我"
	default:
		return string(src)
	}
}

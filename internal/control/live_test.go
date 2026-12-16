package control

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"music-tui/internal/config"
	"music-tui/internal/music"
	"music-tui/internal/music/kuwo"
)

// TestLiveResolveTitleConvergence 用真实酷我接口验证「play --title 吻别 --artist 张学友」
// 只会解析出正片一首，而不是把 4 个同名版本一起放进队列。
// 需要网络，默认不执行；用 MUSIC_TUI_LIVE=1 go test ./internal/control/ -run TestLiveResolve -v 手动跑。
func TestLiveResolveTitleConvergence(t *testing.T) {
	if os.Getenv("MUSIC_TUI_LIVE") == "" {
		t.Skip("需要网络，设置 MUSIC_TUI_LIVE=1 才会执行")
	}
	store, err := config.NewCookieStore(filepath.Join(t.TempDir(), "cookies.json"))
	if err != nil {
		t.Fatal(err)
	}
	r := &Resolver{Providers: map[music.Source]music.Provider{
		music.SourceKuwo: kuwo.New(store),
	}}

	got, err := r.Resolve(context.Background(), Request{
		Action: ActionPlay, Title: "吻别", Artist: "张学友",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("play 解析到 %d 首，warnings=%v", len(got.Songs), got.Warnings)
	for _, s := range got.Songs {
		t.Logf("  - %s / %s / %s", s.Title, s.Artist, s.Source)
	}
	if len(got.Songs) != 1 {
		t.Fatalf("play 指定歌名应只解析出 1 首，实际 %d: %+v", len(got.Songs), got.Songs)
	}
	if got.Songs[0].Title != "吻别" {
		t.Fatalf("应是正片《吻别》，实际 %q", got.Songs[0].Title)
	}

	searchGot, err := r.Resolve(context.Background(), Request{
		Action: ActionSearch, Title: "吻别", Artist: "张学友",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("search 解析到 %d 首", len(searchGot.Songs))
	for _, s := range searchGot.Songs {
		t.Logf("  - %s / %s", s.Title, s.Artist)
	}
	if len(searchGot.Songs) < 2 {
		t.Fatalf("search 应保留全部候选，实际 %d", len(searchGot.Songs))
	}
	if searchGot.Songs[0].Title != "吻别" {
		t.Fatalf("完全匹配应排最前，实际 %q", searchGot.Songs[0].Title)
	}
}

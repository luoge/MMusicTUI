package control

import (
	"context"
	"errors"
	"strings"
	"testing"

	"music-tui/internal/music"
)

type fakeProvider struct {
	source music.Source
	songs  []music.Song
	err    error
}

func (f *fakeProvider) Source() music.Source { return f.source }
func (f *fakeProvider) Name() string         { return string(f.source) }
func (f *fakeProvider) Search(_ context.Context, _ string, _ music.SearchType, limit int) ([]music.Song, error) {
	if f.err != nil {
		return nil, f.err
	}
	if limit <= 0 || limit > len(f.songs) {
		limit = len(f.songs)
	}
	return f.songs[:limit], nil
}
func (f *fakeProvider) PlaylistSongs(context.Context, string) ([]music.Song, error) { return nil, nil }
func (f *fakeProvider) UserPlaylists(context.Context) ([]music.Playlist, error)     { return nil, nil }
func (f *fakeProvider) Lyrics(context.Context, music.Song) (*music.Lyrics, error)   { return nil, nil }
func (f *fakeProvider) AudioURL(context.Context, music.Song, music.Quality) (string, error) {
	return "", nil
}
func (f *fakeProvider) IsLoggedIn(context.Context) (bool, error) { return false, nil }
func (f *fakeProvider) CreateLogin(context.Context) (*music.LoginSession, error) {
	return nil, nil
}
func (f *fakeProvider) CheckLogin(context.Context, *music.LoginSession) (*music.LoginResult, error) {
	return nil, nil
}
func (f *fakeProvider) Logout(context.Context) error { return nil }

func song(title, artist string, src music.Source) music.Song {
	return music.Song{ID: title, Source: src, Title: title, Artist: artist}
}

func TestResolveMergesLocalAndKuwoWithLocalPriority(t *testing.T) {
	local := song("小半", "陈粒", music.SourceLocal)
	kuwo := &fakeProvider{source: music.SourceKuwo, songs: []music.Song{
		song("小半", "陈粒", music.SourceKuwo), // 与本地重复，应被去掉
		song("奇妙能力歌", "陈粒", music.SourceKuwo),
		song("小半（Live）", "陈粒", music.SourceKuwo), // 版本后缀不同，应保留
	}}
	r := &Resolver{Providers: map[music.Source]music.Provider{
		music.SourceLocal: &fakeProvider{source: music.SourceLocal, songs: []music.Song{local}},
		music.SourceKuwo:  kuwo,
	}}

	got, err := r.Resolve(context.Background(), Request{Artist: "陈粒"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Songs) != 3 {
		t.Fatalf("合并去重后应有 3 首，实际 %d: %+v", len(got.Songs), got.Songs)
	}
	if got.Songs[0].Source != music.SourceLocal {
		t.Fatalf("本地结果应排在最前，实际 %s", got.Songs[0].Source)
	}
	if got.Source != "mixed" {
		t.Fatalf("来源应为 mixed，实际 %s", got.Source)
	}
	if len(got.Warnings) != 0 {
		t.Fatalf("不应有警告: %v", got.Warnings)
	}
}

func TestResolveExplicitSource(t *testing.T) {
	r := &Resolver{Providers: map[music.Source]music.Provider{
		music.SourceLocal: &fakeProvider{source: music.SourceLocal, songs: []music.Song{song("小半", "陈粒", music.SourceLocal)}},
		music.SourceKuwo:  &fakeProvider{source: music.SourceKuwo, songs: []music.Song{song("小半", "陈粒", music.SourceKuwo)}},
	}}
	got, err := r.Resolve(context.Background(), Request{Query: "小半", Source: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Songs) != 1 || got.Songs[0].Source != music.SourceLocal {
		t.Fatalf("显式 local 应只返回本地曲目: %+v", got.Songs)
	}
	if got.Source != "local" {
		t.Fatalf("来源应为 local，实际 %s", got.Source)
	}

	if _, err := r.Resolve(context.Background(), Request{Query: "小半", Source: "qq"}); err == nil {
		t.Fatal("显式 qq 应报错（控制命令不涉及 QQ）")
	}
}

func TestResolveKuwoFailureKeepsLocal(t *testing.T) {
	r := &Resolver{Providers: map[music.Source]music.Provider{
		music.SourceLocal: &fakeProvider{source: music.SourceLocal, songs: []music.Song{song("小半", "陈粒", music.SourceLocal)}},
		music.SourceKuwo:  &fakeProvider{source: music.SourceKuwo, err: errors.New("timeout")},
	}}
	got, err := r.Resolve(context.Background(), Request{Query: "小半"})
	if err != nil {
		t.Fatalf("酷我失败不应让整体失败: %v", err)
	}
	if len(got.Songs) != 1 || got.Songs[0].Source != music.SourceLocal {
		t.Fatalf("应保留本地结果: %+v", got.Songs)
	}
	if len(got.Warnings) == 0 || !strings.Contains(got.Warnings[0], "酷我") {
		t.Fatalf("应记录酷我警告: %v", got.Warnings)
	}
}

func TestResolveArtistFilter(t *testing.T) {
	r := &Resolver{Providers: map[music.Source]music.Provider{
		music.SourceLocal: &fakeProvider{source: music.SourceLocal},
		music.SourceKuwo: &fakeProvider{source: music.SourceKuwo, songs: []music.Song{
			song("小半", "陈粒", music.SourceKuwo),
			song("小半", "网络歌手", music.SourceKuwo),
		}},
	}}
	got, err := r.Resolve(context.Background(), Request{Artist: "陈粒"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Songs) != 1 || got.Songs[0].Artist != "陈粒" {
		t.Fatalf("应过滤掉非目标歌手的曲目: %+v", got.Songs)
	}
}

func TestNormalize(t *testing.T) {
	cases := [][2]string{
		{"  小半  ", "小半"},
		{"小半（ＬＩＶＥ）", "小半(live)"},
		{"ＡＢＣ　ＤＥＦ", "abc def"},
	}
	for _, c := range cases {
		if got := normalize(c[0]); got != c[1] {
			t.Fatalf("normalize(%q)=%q，期望 %q", c[0], got, c[1])
		}
	}
	// 版本后缀不应被吞掉：两个不同录音视为不同曲目。
	if songIdentity(song("小半", "陈粒", music.SourceLocal)) ==
		songIdentity(song("小半 (Live)", "陈粒", music.SourceKuwo)) {
		t.Fatal("保守规范化不应合并不同版本")
	}
}

func TestResolvePlayWithTitlePicksExactVersionOnly(t *testing.T) {
	// 场景：play --title 吻别 --artist 张学友
	// 搜索会返回正片与一堆同名版本，play 只应加入完全匹配的那一首。
	r := &Resolver{Providers: map[music.Source]music.Provider{
		music.SourceLocal: &fakeProvider{source: music.SourceLocal},
		music.SourceKuwo: &fakeProvider{source: music.SourceKuwo, songs: []music.Song{
			song("吻别", "张学友", music.SourceKuwo),
			song("吻别 (3D环绕版)", "张学友", music.SourceKuwo),
			song("吻别 (演唱会版)", "张学友", music.SourceKuwo),
			song("吻别 (DJ萧子枫版)", "张学友", music.SourceKuwo),
		}},
	}}
	got, err := r.Resolve(context.Background(), Request{
		Action: ActionPlay, Title: "吻别", Artist: "张学友",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Songs) != 1 {
		t.Fatalf("play 指定歌名时只应加入 1 首，实际 %d: %+v", len(got.Songs), got.Songs)
	}
	if got.Songs[0].Title != "吻别" {
		t.Fatalf("应选中正片《吻别》，实际 %q", got.Songs[0].Title)
	}
	if len(got.Warnings) != 0 {
		t.Fatalf("精确命中不应有警告: %v", got.Warnings)
	}
}

func TestResolvePlayTitleFallsBackToPrefix(t *testing.T) {
	// 没有正片时，退到「歌名 + 版本说明」的前缀匹配。
	r := &Resolver{Providers: map[music.Source]music.Provider{
		music.SourceLocal: &fakeProvider{source: music.SourceLocal},
		music.SourceKuwo: &fakeProvider{source: music.SourceKuwo, songs: []music.Song{
			song("吻别 (Live)", "张学友", music.SourceKuwo),
			song("吻别的童话", "张学友", music.SourceKuwo),
		}},
	}}
	got, err := r.Resolve(context.Background(), Request{
		Action: ActionPlay, Title: "吻别", Artist: "张学友",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Songs) != 1 || got.Songs[0].Title != "吻别 (Live)" {
		t.Fatalf("应前缀匹配到《吻别 (Live)》: %+v", got.Songs)
	}
	if len(got.Warnings) == 0 || !strings.Contains(got.Warnings[0], "前缀") {
		t.Fatalf("应提示前缀匹配: %v", got.Warnings)
	}
}

func TestResolvePlayTitleKeepsOnlyBestWhenNoTitleMatch(t *testing.T) {
	// 一个版本都没匹配上：只保留最相关的一首，不要整批入队。
	r := &Resolver{Providers: map[music.Source]music.Provider{
		music.SourceLocal: &fakeProvider{source: music.SourceLocal},
		music.SourceKuwo: &fakeProvider{source: music.SourceKuwo, songs: []music.Song{
			song("吻别的童话", "张学友", music.SourceKuwo),
			song("吻别之后", "张学友", music.SourceKuwo),
		}},
	}}
	got, err := r.Resolve(context.Background(), Request{
		Action: ActionPlay, Title: "吻别", Artist: "张学友",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Songs) != 1 {
		t.Fatalf("无匹配时只应保留 1 首，实际 %d: %+v", len(got.Songs), got.Songs)
	}
	if len(got.Warnings) == 0 || !strings.Contains(got.Warnings[0], "回退") {
		t.Fatalf("应提示回退: %v", got.Warnings)
	}
}

func TestResolvePlayArtistOnlyKeepsAllSongs(t *testing.T) {
	// 只给歌手时不该按歌名收敛，「play 陈粒」仍是查这个歌手的歌。
	r := &Resolver{Providers: map[music.Source]music.Provider{
		music.SourceLocal: &fakeProvider{source: music.SourceLocal},
		music.SourceKuwo: &fakeProvider{source: music.SourceKuwo, songs: []music.Song{
			song("小半", "陈粒", music.SourceKuwo),
			song("奇妙能力歌", "陈粒", music.SourceKuwo),
			song("走马", "陈粒", music.SourceKuwo),
		}},
	}}
	got, err := r.Resolve(context.Background(), Request{Action: ActionPlay, Artist: "陈粒"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Songs) != 3 {
		t.Fatalf("只给歌手时应保留全部候选，实际 %d: %+v", len(got.Songs), got.Songs)
	}
}

func TestResolveSearchWithTitleKeepsAllButRanksExactFirst(t *testing.T) {
	// search 要把候选都给调用方看，但完全匹配的排最前。
	r := &Resolver{Providers: map[music.Source]music.Provider{
		music.SourceLocal: &fakeProvider{source: music.SourceLocal},
		music.SourceKuwo: &fakeProvider{source: music.SourceKuwo, songs: []music.Song{
			song("吻别 (演唱会版)", "张学友", music.SourceKuwo),
			song("吻别", "张学友", music.SourceKuwo),
		}},
	}}
	got, err := r.Resolve(context.Background(), Request{
		Action: ActionSearch, Title: "吻别", Artist: "张学友",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Songs) != 2 {
		t.Fatalf("search 应保留全部候选，实际 %d: %+v", len(got.Songs), got.Songs)
	}
	if got.Songs[0].Title != "吻别" {
		t.Fatalf("完全匹配应排最前，实际 %q", got.Songs[0].Title)
	}
}

func TestTitleMatchLevel(t *testing.T) {
	cases := []struct {
		got  string
		want string
		exp  int
	}{
		{"吻别", "吻别", titleExact},
		{"  吻别  ", "吻别", titleExact},
		{"吻别", " 吻别 ", titleExact},
		{"吻别 (Live)", "吻别", titlePrefix},
		{"吻别（Live）", "吻别", titlePrefix},
		{"吻别 现场版", "吻别", titlePrefix},
		{"吻别2", "吻别", titleNoMatch},
		{"吻别的童话", "吻别", titleNoMatch},
		{"情非得已", "吻别", titleNoMatch},
	}
	for _, c := range cases {
		if got := titleMatchLevel(c.got, c.want); got != c.exp {
			t.Fatalf("titleMatchLevel(%q,%q)=%d，期望 %d", c.got, c.want, got, c.exp)
		}
	}
}

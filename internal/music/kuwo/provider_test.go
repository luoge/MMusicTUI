package kuwo

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"music-tui/internal/config"
	"music-tui/internal/music"
)

func newTestProvider(t *testing.T, handler http.Handler) (*Provider, *httptest.Server) {
	t.Helper()
	store, err := config.NewCookieStore(filepath.Join(t.TempDir(), "cookies.json"))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	p := New(store)
	p.http = server.Client()
	p.searchURL = server.URL + "/search"
	p.mobiURL = server.URL + "/mobi"
	p.audioURL = server.URL + "/audio"
	t.Cleanup(server.Close)
	return p, server
}

func TestSearchMapsKuwoFields(t *testing.T) {
	p, _ := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("all") != "小半" || q.Get("rn") != "5" || q.Get("ft") != "music" {
			t.Fatalf("unexpected query: %v", q)
		}
		if got := r.Header.Get("Referer"); !strings.Contains(got, "kuwo.cn") {
			t.Fatalf("missing kuwo referer: %q", got)
		}
		_, _ = w.Write([]byte(`{"abslist":[
			{"DC_TARGETID":"7214800","MUSICRID":"MUSIC_7214800","NAME":"小半","ARTIST":"陈粒","ALBUM":"小梦大半","ALBUMID":"562715","DURATION":"297","PAY":"0","web_albumpic_short":"120/12/28/3566390289.jpg","web_artistpic_short":"120/s4s9/51/234138460.jpg"},
			{"MUSICRID":"MUSIC_191816793","SONGNAME":"小半 (Live)","FARTIST":"陈粒","ALBUM":"现场","DURATION":"305"}
		]}`))
	}))

	songs, err := p.Search(context.Background(), "小半", music.SearchSongs, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(songs) != 2 {
		t.Fatalf("expected 2 songs, got %d", len(songs))
	}

	first := songs[0]
	if first.ID != "7214800" || first.Source != music.SourceKuwo {
		t.Fatalf("wrong identity: %+v", first)
	}
	if first.Title != "小半" || first.Artist != "陈粒" || first.Album != "小梦大半" {
		t.Fatalf("wrong metadata: %+v", first)
	}
	if first.Duration.Seconds() != 297 {
		t.Fatalf("wrong duration: %v", first.Duration)
	}
	if !strings.Contains(first.CoverURL, "/500/") || !strings.HasPrefix(first.CoverURL, "https://") {
		t.Fatalf("cover should be upscaled to 500: %s", first.CoverURL)
	}
	if first.IsVIP {
		t.Fatal("pay=0 must not be marked VIP")
	}
	if first.Key() != "kuwo:7214800" {
		t.Fatalf("wrong key: %s", first.Key())
	}

	// The second entry only carries MUSICRID/SONGNAME and must still work.
	second := songs[1]
	if second.ID != "191816793" || second.Title != "小半 (Live)" || second.Artist != "陈粒" {
		t.Fatalf("fallback fields not mapped: %+v", second)
	}
	if second.CoverURL != "" {
		t.Fatalf("no picture should yield an empty cover, got %q", second.CoverURL)
	}
}

func TestSearchRequiresKeyword(t *testing.T) {
	p, _ := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("no request should be made")
	}))
	if _, err := p.Search(context.Background(), "  ", music.SearchSongs, 3); err == nil {
		t.Fatal("expected an error for an empty keyword")
	}
}

func TestAudioURLUsesSignedMobiEndpoint(t *testing.T) {
	p, _ := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mobi" {
			t.Fatalf("signed endpoint must be tried first, got %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("type") != "convert_url_with_sign" || q.Get("rid") != "80403" || q.Get("br") == "" {
			t.Fatalf("unexpected query: %v", q)
		}
		if q.Get("user") == "" {
			t.Fatal("signed requests need a random user token")
		}
		_, _ = w.Write([]byte(`{"code":200,"data":{"url":"https://kw-er.kuwo.cn/a/b/track.mp3","duration":205,"bitrate":320,"format":"mp3"}}`))
	}))
	song := music.Song{ID: "80403", Source: music.SourceKuwo, Duration: 205 * time.Second}
	url, err := p.AudioURL(context.Background(), song, music.QualityAuto)
	if err != nil {
		t.Fatal(err)
	}
	if url != "https://kw-er.kuwo.cn/a/b/track.mp3" {
		t.Fatalf("unexpected url %q", url)
	}
}

// TestAudioURLRejectsPromptClip pins the regression that made Kuwo play the
// "install our mobile app" voice message instead of the song: the signed API
// reports a much shorter duration for those clips.
func TestAudioURLRejectsPromptClip(t *testing.T) {
	p, _ := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mobi" {
			_, _ = w.Write([]byte(`{"code":200,"data":{"url":"https://kw/prompt.mp3","duration":11,"bitrate":128,"format":"mp3"}}`))
			return
		}
		t.Fatalf("must not fall back once prompt clips were detected, got %s", r.URL.Path)
	}))
	song := music.Song{ID: "80403", Source: music.SourceKuwo, Duration: 205 * time.Second}
	_, err := p.AudioURL(context.Background(), song, music.QualityAuto)
	if err == nil || !strings.Contains(err.Error(), "提示音") {
		t.Fatalf("expected a restriction error, got %v", err)
	}
}

func TestAudioURLFallsBackWhenSignedFails(t *testing.T) {
	p, _ := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mobi":
			_, _ = w.Write([]byte(`{"code":500,"data":{}}`))
		case "/audio":
			_, _ = w.Write([]byte(`{"code":200,"url":"http://kw.example/fallback.mp3"}`))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	song := music.Song{ID: "1", Source: music.SourceKuwo}
	url, err := p.AudioURL(context.Background(), song, music.QualityAuto)
	if err != nil {
		t.Fatal(err)
	}
	if url != "http://kw.example/fallback.mp3" {
		t.Fatalf("unexpected url %q", url)
	}
}

func TestAudioURLReportsFailure(t *testing.T) {
	p, _ := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mobi" {
			_, _ = w.Write([]byte(`{"code":500}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":403,"msg":"no permission","url":""}`))
	}))
	song := music.Song{ID: "1", Source: music.SourceKuwo}
	if _, err := p.AudioURL(context.Background(), song, music.QualityAuto); err == nil {
		t.Fatal("expected an error when kuwo returns no url")
	}
}

func TestBitratesForQuality(t *testing.T) {
	auto := bitratesFor(music.QualityAuto)
	if len(auto) == 0 || auto[0] != "320kmp3" {
		t.Fatalf("auto should start from the best free tier: %v", auto)
	}
	if got := bitratesFor(music.QualityStandard); got[0] != "128kmp3" {
		t.Fatalf("standard should start at 128k: %v", got)
	}
	if got := bitratesFor(music.QualityHiRes); got[0] != "2000kflac" {
		t.Fatalf("hires should start at the highest tier: %v", got)
	}
}

func TestSearchLyricsUsesSongSearch(t *testing.T) {
	p, _ := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"abslist":[
			{"DC_TARGETID":"7214800","NAME":"小半","ARTIST":"陈粒","ALBUM":"小梦大半","DURATION":"297"}
		]}`))
	}))
	cands, err := p.SearchLyrics(context.Background(), "小半")
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 || cands[0].ID != "7214800" || cands[0].Title != "小半" {
		t.Fatalf("unexpected candidates: %+v", cands)
	}
}

func TestProviderMetadata(t *testing.T) {
	p, _ := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	if p.Source() != music.SourceKuwo {
		t.Fatalf("wrong source: %s", p.Source())
	}
	if p.Name() == "" {
		t.Fatal("provider needs a display name")
	}
	logged, err := p.IsLoggedIn(context.Background())
	if err != nil || logged {
		t.Fatalf("fresh provider should be anonymous: %v %v", logged, err)
	}
}

func TestSearchDecodesStrictJSON(t *testing.T) {
	// Guard against the loose single-quote payload the legacy endpoint returns;
	// the https endpoint used here must stay valid JSON.
	var body searchResponse
	if err := json.Unmarshal([]byte(`{"abslist":[{"DC_TARGETID":"1","NAME":"a"}]}`), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.AbsList) != 1 {
		t.Fatalf("unexpected decode: %+v", body)
	}
}

// TestDescribeBitrate 校验酷我 br 标识到码率/无损的映射，
// 以及统一三档标识（无损→SQ、≥192K→HQ、其余不显示）。
func TestDescribeBitrate(t *testing.T) {
	cases := []struct {
		br       string
		bitrate  int
		lossless bool
		format   string
		badge    string
	}{
		{"flac", 0, true, "flac", "SQ"},
		{"2000kflac", 2000, true, "flac", "SQ"},
		{"320kmp3", 320, false, "mp3", "HQ"},
		{"128kmp3", 128, false, "mp3", ""},
		{"unknown", 0, false, "", ""},
	}
	for _, c := range cases {
		got := describeBitrate(c.br, music.QualityAuto)
		if got.Bitrate != c.bitrate || got.Lossless != c.lossless || got.Format != c.format {
			t.Fatalf("%s → %+v，期望 bitrate=%d lossless=%v format=%s",
				c.br, got, c.bitrate, c.lossless, c.format)
		}
		if badge := got.Badge(); badge != c.badge {
			t.Fatalf("%s 的界面标识应为 %q，实际 %q", c.br, c.badge, badge)
		}
	}
}

// TestLiveRankingsConvert 验证真实榜单数据能转成可直接播放的歌曲模型。
func TestLiveRankingsConvert(t *testing.T) {
	if os.Getenv("MUSIC_TUI_LIVE") != "1" {
		t.Skip("set MUSIC_TUI_LIVE=1 to hit the Kuwo toplist endpoints")
	}
	store, err := config.NewCookieStore(filepath.Join(t.TempDir(), "cookies.json"))
	if err != nil {
		t.Fatal(err)
	}
	p := New(store)
	lists, err := p.Rankings(context.Background())
	if err != nil || len(lists) == 0 {
		t.Fatalf("rankings: %v, count=%d", err, len(lists))
	}
	t.Logf("榜单数=%d 首个=%s/%s", len(lists), lists[0].ID, lists[0].Name)

	songs, err := p.RankingSongs(context.Background(), lists[0].ID)
	if err != nil || len(songs) == 0 {
		t.Fatalf("ranking songs: %v, count=%d", err, len(songs))
	}
	first := songs[0]
	if first.ID == "" || first.Title == "" || first.Source != music.SourceKuwo {
		t.Fatalf("歌曲模型不完整: %+v", first)
	}
	if first.Extra["rank"] == "" || first.Extra["rid"] == "" {
		t.Fatalf("缺少名次或 rid: %+v", first.Extra)
	}
	t.Logf("首曲=%s/%s id=%s rank=%s", first.Title, first.Artist, first.ID, first.Extra["rank"])
}

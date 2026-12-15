package qq

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"music-tui/internal/config"
	"music-tui/internal/music"
)

func TestProviderSearchAndLoginPersistCookie(t *testing.T) {
	store, err := config.NewCookieStore(filepath.Join(t.TempDir(), "cookies.json"))
	if err != nil {
		t.Fatal(err)
	}
	provider := New(store)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search":
			_, _ = w.Write([]byte(`{"code":0,"data":{"song":{"list":[{"songid":42,"songmid":"m42","songname":"稻香","singer":[{"name":"周杰伦"}],"interval":223}]}}}`))
		case "/check":
			_, _ = w.Write([]byte("window.wx_errcode=405;window.wx_code='code';"))
		case "/cgi":
			_, _ = w.Write([]byte(`{"code":0,"req":{"code":0,"data":{"musicid":42,"musickey":"k","openid":"o"}}}`))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	provider.api.searchURL = server.URL + "/search"
	provider.api.wxCheckURL = server.URL + "/check"
	provider.api.cgiURL = server.URL + "/cgi"

	songs, err := provider.Search(context.Background(), "周杰伦", music.SearchSongs, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(songs) != 1 || songs[0].Artist != "周杰伦" {
		t.Fatalf("unexpected search result: %+v", songs)
	}

	session := &music.LoginSession{Key: url.Values{"uuid": {"u"}}.Encode()}
	result, err := provider.CheckLogin(context.Background(), session)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != music.LoginSuccess {
		t.Fatalf("unexpected login status %s: %s", result.Status, result.Message)
	}
	loggedIn, err := provider.IsLoggedIn(context.Background())
	if err != nil || !loggedIn {
		t.Fatalf("expected logged in: %v %v", loggedIn, err)
	}
	if got := store.Get("qq"); !strings.Contains(got, "qm_keyst=k") || !strings.Contains(got, "uin=42") {
		t.Fatalf("unexpected stored cookie %q", got)
	}
}

// TestLiveRankingsConvert 验证真实榜单数据能转成可直接播放的歌曲模型。
func TestLiveRankingsConvert(t *testing.T) {
	if os.Getenv("MUSIC_TUI_LIVE") != "1" {
		t.Skip("set MUSIC_TUI_LIVE=1 to hit the QQ toplist endpoints")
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
	if first.ID == "" || first.Title == "" || first.Source != music.SourceQQ {
		t.Fatalf("歌曲模型不完整: %+v", first)
	}
	if first.Extra["rank"] == "" || first.Extra["songmid"] == "" {
		t.Fatalf("缺少名次或 songmid: %+v", first.Extra)
	}
	t.Logf("首曲=%s/%s id=%s rank=%s", first.Title, first.Artist, first.ID, first.Extra["rank"])
}

package qq

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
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

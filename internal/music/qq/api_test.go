package qq

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"music-tui/internal/music"
)

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			if (x+y)%2 == 0 {
				img.SetGray(x, y, color.Gray{Y: 0})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newTestAPI(t *testing.T, handler http.Handler) (*apiClient, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(handler)
	client := newAPIClient()
	client.http = server.Client()
	client.checkClient = server.Client()
	client.searchURL = server.URL + "/search"
	client.wxQRPageURL = server.URL + "/qrconnect"
	client.wxQRCodeBase = server.URL + "/qrcode"
	client.wxCheckURL = server.URL + "/check"
	client.cgiURL = server.URL + "/cgi"
	t.Cleanup(server.Close)
	return client, server
}

func TestSearchUsesCurrentEndpointAndKeepsOriginalArtists(t *testing.T) {
	client, _ := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("w") != "周杰伦" || q.Get("format") != "json" || q.Get("n") != "5" {
			t.Fatalf("unexpected query: %v", q)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"song":{"list":[
			{"songid":718475,"songmid":"mid-original","songname":"发如雪","albumname":"十一月的萧邦","albummid":"album-mid","interval":299,"media_mid":"media-mid","singer":[{"name":"周杰伦","mid":"singer-mid"}],"pay":{"payplay":1}},
			{"songid":999,"songmid":"mid-cover","songname":"发如雪","albumname":"翻唱集","albummid":"cover-album","interval":200,"singer":[{"name":"网络歌手","mid":"x"}],"pay":{"payplay":0}}
		]}}}`))
	}))

	songs, err := client.search(context.Background(), "周杰伦", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(songs) != 2 {
		t.Fatalf("expected 2 songs, got %d", len(songs))
	}
	if songs[0].Title != "发如雪" || songs[0].Artist != "周杰伦" {
		t.Fatalf("unexpected first song: %+v", songs[0])
	}
	if !songs[0].IsVIP {
		t.Fatal("paywalled original should be marked IsVIP instead of being hidden")
	}
	if songs[0].Extra["song_id"] != "718475" || songs[0].Extra["songmid"] != "mid-original" {
		t.Fatalf("unexpected extra: %v", songs[0].Extra)
	}
	if songs[1].Artist != "网络歌手" {
		t.Fatalf("unexpected second artist: %s", songs[1].Artist)
	}
}

func TestSearchArtistKeywordReturnsSongs(t *testing.T) {
	client, _ := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("w"); got != "林俊杰" {
			t.Fatalf("unexpected keyword %q", got)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"song":{"list":[{"songid":1,"songmid":"m1","songname":"江南","singer":[{"name":"林俊杰"}],"interval":260}]}}}`))
	}))

	songs, err := client.search(context.Background(), "林俊杰", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(songs) != 1 || songs[0].Artist != "林俊杰" {
		t.Fatalf("artist search failed: %+v", songs)
	}
}

func TestCreateWXLoginUsesQQMusicWeChatChannel(t *testing.T) {
	pngBytes := testPNG(t)
	client, _ := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/qrconnect":
			if r.URL.Query().Get("appid") != wxAppID {
				t.Fatalf("unexpected wx appid: %s", r.URL.Query().Get("appid"))
			}
			_, _ = w.Write([]byte(`<html>window.QRLogin.uuid = "test-uuid";</html>`))
		case "/qrcode/test-uuid":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))

	session, err := client.createWXLogin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(session.QRImage, pngBytes) {
		t.Fatal("qr image mismatch")
	}
	key, err := url.ParseQuery(session.Key)
	if err != nil || key.Get("uuid") != "test-uuid" || key.Get("type") != "wx" {
		t.Fatalf("unexpected session key %q: %v", session.Key, err)
	}
	if !session.ExpiresAt.After(time.Now()) {
		t.Fatal("session should not be expired")
	}
}

func TestCheckWXLoginStatusMapping(t *testing.T) {
	tests := []struct {
		body   string
		status music.LoginStatus
	}{
		{"window.wx_errcode=408;", music.LoginWaiting},
		{"window.wx_errcode=404;", music.LoginScanned},
		{"window.wx_errcode=402;", music.LoginExpired},
		{"window.wx_errcode=500;", music.LoginFailed},
	}
	for _, tt := range tests {
		client, _ := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(tt.body))
		}))
		key := url.Values{"type": {"wx"}, "uuid": {"u"}}.Encode()
		result, err := client.checkWXLogin(context.Background(), key)
		if err != nil {
			t.Fatal(err)
		}
		if result.Status != tt.status {
			t.Fatalf("body %s: expected %s, got %s", tt.body, tt.status, result.Status)
		}
	}
}

// TestAudioURLUsesSavedUINAndSongMID guards the two things that broke
// playback for ordinary free tracks: the request must use the logged-in uin
// (and send the cookie), and filenames must be built from songmid rather than
// media_mid, which answers 101404 for most songs.
func TestAudioURLUsesSavedUINAndSongMID(t *testing.T) {
	var sawCookie string
	client, _ := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cgi" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		sawCookie = r.Header.Get("Cookie")
		var payload struct {
			Comm struct {
				UIN int `json:"uin"`
				GTK int `json:"g_tk"`
			} `json:"comm"`
			Req1 struct {
				Param struct {
					UIN       string   `json:"uin"`
					GUID      string   `json:"guid"`
					Filenames []string `json:"filename"`
					SongMID   []string `json:"songmid"`
				} `json:"param"`
			} `json:"req_1"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload.Comm.UIN != 12345 || payload.Req1.Param.UIN != "12345" {
			t.Fatalf("vkey must use saved uin, got comm=%d param=%s", payload.Comm.UIN, payload.Req1.Param.UIN)
		}
		if payload.Comm.GTK != int(hash33("key", 5381)&0x7fffffff) {
			t.Fatalf("unexpected g_tk %d", payload.Comm.GTK)
		}
		if decoded, err := hex.DecodeString(payload.Req1.Param.GUID); err != nil || len(decoded) != 16 {
			t.Fatalf("guid must be 32 hex chars, got %q", payload.Req1.Param.GUID)
		}
		if len(payload.Req1.Param.SongMID) != len(payload.Req1.Param.Filenames) {
			t.Fatalf("songmid/filename length mismatch: %d vs %d", len(payload.Req1.Param.SongMID), len(payload.Req1.Param.Filenames))
		}
		if payload.Req1.Param.SongMID[0] != "song-mid" {
			t.Fatalf("songmid must be tried first, got %v", payload.Req1.Param.SongMID)
		}
		if payload.Req1.Param.Filenames[0] != "F000song-mid.flac" {
			t.Fatalf("auto quality must start from the best tier, got %v", payload.Req1.Param.Filenames)
		}
		found := map[string]bool{}
		for _, name := range payload.Req1.Param.Filenames {
			found[name] = true
		}
		for _, want := range []string{"M500song-mid.mp3", "M500media-mid.mp3"} {
			if !found[want] {
				t.Fatalf("missing %s in %v", want, payload.Req1.Param.Filenames)
			}
		}
		_, _ = w.Write([]byte(`{"req_1":{"code":0,"data":{"retcode":0,"midurlinfo":[{"filename":"F000song-mid.flac","result":104003,"purl":""},{"filename":"M500song-mid.mp3","result":0,"purl":"/v1/audio.mp3?vkey=x"}]}}}`))
	}))

	song := music.Song{ID: "song-mid", Extra: map[string]string{"songmid": "song-mid", "media_mid": "media-mid"}}
	url, err := client.audioURL(context.Background(), song, music.QualityAuto, "uin=12345; qm_keyst=key; musickey=key")
	if err != nil {
		t.Fatal(err)
	}
	if url != "https://ws.stream.qqmusic.qq.com/v1/audio.mp3?vkey=x" {
		t.Fatalf("unexpected audio url %q", url)
	}
	if sawCookie == "" {
		t.Fatal("vkey request must send the cookie so QQ resolves the purl for this account")
	}
}

// TestAudioURLReportsVIPRequired turns QQ's per-file 104003 into a message the
// user can act on instead of a generic failure.
func TestAudioURLReportsVIPRequired(t *testing.T) {
	client, _ := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"req_1":{"code":0,"data":{"retcode":0,"msg":"","midurlinfo":[{"filename":"M500m.mp3","result":104003,"purl":""}]}}}`))
	}))
	song := music.Song{ID: "m"}
	_, err := client.audioURL(context.Background(), song, music.QualityAuto, "uin=1; qm_keyst=k")
	if err == nil || !errors.Is(err, music.ErrVIPRequired) {
		t.Fatalf("expected ErrVIPRequired, got %v", err)
	}
}

func TestAudioURLReturnsErrorWhenNoPurl(t *testing.T) {
	client, _ := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"req_1":{"code":0,"data":{"retcode":104003,"msg":"merror","midurlinfo":[{"purl":""}]}}}`))
	}))
	song := music.Song{ID: "m"}
	_, err := client.audioURL(context.Background(), song, music.QualityAuto, "uin=1; qm_keyst=k")
	if err == nil || !strings.Contains(err.Error(), "104003") {
		t.Fatalf("expected retcode error, got %v", err)
	}
}

func TestCheckWXLoginWritesDebugLog(t *testing.T) {
	client, _ := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("window.wx_errcode=404;window.wx_code='';"))
	}))
	var logs []string
	client.SetLogger(func(line string) { logs = append(logs, line) })

	key := url.Values{"uuid": {"u"}, "state": {"s"}}.Encode()
	if _, err := client.checkWXLogin(context.Background(), key); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(logs, "\n")
	for _, want := range []string{"poll start", "poll response", "poll code=404"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("debug log missing %q: %s", want, joined)
		}
	}
}

func TestCheckWXLoginSuccessExchangesCookie(t *testing.T) {
	client, _ := newTestAPI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/check":
			_, _ = w.Write([]byte("window.wx_errcode=405;window.wx_code='auth-code';"))
		case "/cgi":
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			req, _ := payload["req"].(map[string]any)
			param, _ := req["param"].(map[string]any)
			if req["module"] != "music.login.LoginServer" || param["code"] != "auth-code" {
				t.Fatalf("unexpected exchange payload: %v", payload)
			}
			http.SetCookie(w, &http.Cookie{Name: "qm_keyst", Value: "cookie-key"})
			_, _ = w.Write([]byte(`{"code":0,"req":{"code":0,"data":{"musicid":123456,"musickey":"key-from-data","openid":"ox"}}}`))
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))

	key := url.Values{"type": {"wx"}, "uuid": {"u"}}.Encode()
	result, err := client.checkWXLogin(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != music.LoginSuccess {
		t.Fatalf("expected success, got %s (%s)", result.Status, result.Message)
	}
	for _, part := range []string{"qm_keyst=key-from-data", "uin=123456", "openid=ox"} {
		if !strings.Contains(result.Cookie, part) {
			t.Fatalf("cookie %q missing %q", result.Cookie, part)
		}
	}
}

// TestDescribeFileMapsPrefixToQuality 校验文件名前缀到码率/无损的映射。
// 非会员请求无损时 QQ 会返回 M800/M500，必须如实反映降级后的真实档位，
// 再用统一的 Badge 收敛成 SQ / HQ / 不显示三档。
func TestDescribeFileMapsPrefixToQuality(t *testing.T) {
	cases := []struct {
		filename string
		bitrate  int
		lossless bool
		format   string
		tier     music.Quality
		badge    string
	}{
		{"F0000021abc.flac", 0, true, "flac", music.QualityLossless, "SQ"},
		{"Q0000021abc.flac", 0, true, "flac", music.QualityHiRes, "SQ"},
		{"M8000021abc.mp3", 320, false, "mp3", music.QualityHigh, "HQ"},
		{"O8010021abc.ogg", 192, false, "ogg", music.QualityHigh, "HQ"},
		{"M5000021abc.mp3", 128, false, "mp3", music.QualityStandard, ""},
		{"C4000021abc.m4a", 96, false, "m4a", music.QualityStandard, ""},
	}
	for _, c := range cases {
		got := describeFile(c.filename, music.QualityAuto)
		if got.Bitrate != c.bitrate || got.Lossless != c.lossless ||
			got.Format != c.format || got.Tier != c.tier {
			t.Fatalf("%s → %+v，期望 bitrate=%d lossless=%v format=%s tier=%s",
				c.filename, got, c.bitrate, c.lossless, c.format, c.tier)
		}
		if badge := got.Badge(); badge != c.badge {
			t.Fatalf("%s 的界面标识应为 %q，实际 %q", c.filename, c.badge, badge)
		}
	}

	// 未知前缀不应该编造码率，只保留扩展名与请求档位。
	got := describeFile("XXXX0021abc.mp3", music.QualityHigh)
	if got.Bitrate != 0 || got.Tier != music.QualityHigh || got.Format != "mp3" {
		t.Fatalf("未知前缀处理不当: %+v", got)
	}
	if got.Badge() != "" {
		t.Fatalf("未知码率应归入普通档，实际 %q", got.Badge())
	}
}

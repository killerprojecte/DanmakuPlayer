package music

import (
	"context"
	"encoding/json"
	"image"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newTestNeteaseServer(t *testing.T, handler http.HandlerFunc) *neteaseSource {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	n := NewNetease().(*neteaseSource)
	n.musicBase = srv.URL
	n.interfaceBase = srv.URL
	n.eapiBase = srv.URL
	n.pollInterval = 10 * time.Millisecond
	return n
}

func TestNeteaseSearchStreamAndLyrics(t *testing.T) {
	n := newTestNeteaseServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/cloudsearch/pc":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"result": map[string]any{
					"songs": []map[string]any{
						{
							"id":   123456,
							"name": "晴天",
							"ar":   []map[string]string{{"name": "周杰伦"}},
							"al":   map[string]string{"name": "叶惠美", "picUrl": "http://p1.music.126.net/cover.jpg"},
							"dt":   269000,
							"privilege": map[string]int{
								"fee": 0,
								"fl":  320000,
								"pl":  320000,
							},
						},
						{
							"id":   789012,
							"name": "晴天",
							"ar":   []map[string]string{{"name": "翻唱歌手"}},
							"al":   map[string]string{"name": "翻唱", "picUrl": "https://p1.music.126.net/cover2.jpg"},
							"dt":   260000,
							"privilege": map[string]int{
								"fee": 1,
								"fl":  0,
								"pl":  0,
							},
						},
					},
				},
			})
		case "/eapi/song/enhance/player/url/v1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": []map[string]any{
					{
						"url":  "http://m7.music.126.net/123456.flac",
						"code": 200,
						"type": "flac",
					},
				},
			})
		case "/weapi/song/lyric":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"lrc": map[string]string{
					"lyric": "[00:01.00]故事的小黄花\n[00:05.00]从出生那年就飘着\n",
				},
			})
		default:
			http.NotFound(w, r)
		}
	})

	songs, err := n.Search(context.Background(), "晴天 周杰伦")
	if err != nil {
		t.Fatal(err)
	}
	if len(songs) != 2 {
		t.Fatalf("expected 2 songs, got %d", len(songs))
	}
	if songs[0].ID != "123456" || songs[0].Source != SourceIDNetease || songs[0].Extra["playable"] != "1" {
		t.Fatalf("unexpected top search result: %+v", songs[0])
	}
	if songs[0].Cover != "https://p1.music.126.net/cover.jpg" {
		t.Fatalf("expected cover upgraded to https, got %q", songs[0].Cover)
	}

	streamURL, err := n.Stream(context.Background(), songs[0])
	if err != nil {
		t.Fatal(err)
	}
	if streamURL != "https://m7.music.126.net/123456.flac" {
		t.Fatalf("expected https stream url, got %q", streamURL)
	}

	lrc, err := n.Lyrics(context.Background(), songs[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(lrc, "故事的小黄花") {
		t.Fatalf("unexpected lyrics: %q", lrc)
	}
}

func TestNeteaseStreamSkipsTrialAndFallsBackToWeAPI(t *testing.T) {
	n := newTestNeteaseServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/eapi/song/enhance/player/url/v1":
			// Return a 30s trial clip; NeteaseSource must reject it.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": []map[string]any{
					{
						"url":           "http://m7.music.126.net/trial.mp3",
						"code":          200,
						"type":          "mp3",
						"freeTrialInfo": map[string]int{"start": 0, "end": 30},
					},
				},
			})
		case "/weapi/song/enhance/player/url":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"data": []map[string]any{
					{
						"url":  "http://m8.music.126.net/full.mp3",
						"code": 200,
						"type": "mp3",
					},
				},
			})
		}
	})
	url, err := n.Stream(context.Background(), Song{Source: SourceIDNetease, ID: "42"})
	if err != nil {
		t.Fatal(err)
	}
	if url != "https://m8.music.126.net/full.mp3" {
		t.Fatalf("expected fallback weapi full mp3 url, got %q", url)
	}
}

func TestNeteaseQRLoginAndLogout(t *testing.T) {
	var checks atomic.Int32
	n := newTestNeteaseServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login/qrcode/unikey":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "unikey": "test-key-123"})
		case "/api/login/qrcode/client/login":
			switch checks.Add(1) {
			case 1:
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 802})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code":   803,
					"cookie": "MUSIC_U=secret-token; __csrf=csrf-token; ignored=1",
				})
			}
		}
	})

	var states []string
	var gotQR bool
	err := n.Login(context.Background(), func(state string, img image.Image) {
		states = append(states, state)
		if state == "waiting" && img != nil && img.Bounds().Dx() > 0 {
			gotQR = true
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !gotQR {
		t.Fatal("expected QR image during waiting state")
	}
	if !slices.Equal(states, []string{"waiting", "scanned"}) {
		t.Fatalf("unexpected login states: %v", states)
	}
	if !n.LoggedIn() {
		t.Fatal("expected LoggedIn after 803 response")
	}
	if acc := n.currentAccount(); acc == nil || !strings.Contains(acc.cookie, "MUSIC_U=secret-token") || strings.Contains(acc.cookie, "ignored=1") {
		t.Fatalf("unexpected filtered cookie: %+v", acc)
	}
	if err := n.Logout(); err != nil {
		t.Fatal(err)
	}
	if n.LoggedIn() {
		t.Fatal("expected LoggedIn=false after Logout")
	}
}

func TestNeteaseQRLoginTransmitsSessionCookie(t *testing.T) {
	var sawNMTID, sawDesktopUA atomic.Bool
	n := newTestNeteaseServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login/qrcode/unikey":
			http.SetCookie(w, &http.Cookie{Name: "NMTID", Value: "session-nmtid", Path: "/"})
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "unikey": "cookie-key"})
		case "/api/login/qrcode/client/login":
			if c, err := r.Cookie("NMTID"); err == nil && c.Value == "session-nmtid" {
				sawNMTID.Store(true)
			}
			if strings.Contains(r.Header.Get("User-Agent"), "NeteaseMusicDesktop/") {
				sawDesktopUA.Store(true)
			}
			http.SetCookie(w, &http.Cookie{Name: "MUSIC_U", Value: "header-token", Path: "/"})
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 803})
		}
	})

	if err := n.Login(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if !sawNMTID.Load() {
		t.Fatal("expected NMTID cookie from unikey response to be forwarded to client/login")
	}
	if !sawDesktopUA.Load() {
		t.Fatal("expected desktop User-Agent on QR login requests")
	}
	acc := n.currentAccount()
	if acc == nil || !strings.Contains(acc.cookie, "MUSIC_U=header-token") || !strings.Contains(acc.cookie, "NMTID=session-nmtid") {
		t.Fatalf("expected MUSIC_U and NMTID captured from Set-Cookie/CookieJar, got %+v", acc)
	}
}

func TestNeteaseQRLoginReturnsRiskControlError(t *testing.T) {
	n := newTestNeteaseServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login/qrcode/unikey":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "unikey": "risk-key"})
		case "/api/login/qrcode/client/login":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 8821, "message": "需要安全验证"})
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := n.Login(ctx, nil)
	if err == nil {
		t.Fatal("expected error for non-800..803 risk control status code")
	}
	if !strings.Contains(err.Error(), "8821") || !strings.Contains(err.Error(), "需要安全验证") {
		t.Fatalf("expected error to include code and message, got %v", err)
	}
}

func TestNeteaseSearchFallsBackToMusicBase(t *testing.T) {
	srvFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	t.Cleanup(srvFail.Close)
	srvOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/cloudsearch/pc" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 200,
			"result": map[string]any{
				"songs": []map[string]any{
					{
						"id":   999,
						"name": "晴天",
						"ar":   []map[string]string{{"name": "测试歌手"}},
						"al":   map[string]string{"name": "专辑", "picUrl": "https://p1.music.126.net/c.jpg"},
						"dt":   200000,
						"privilege": map[string]int{
							"fee": 0, "fl": 320000, "pl": 320000,
						},
					},
				},
			},
		})
	}))
	t.Cleanup(srvOK.Close)

	n := NewNetease().(*neteaseSource)
	n.interfaceBase = srvFail.URL
	n.musicBase = srvOK.URL
	songs, err := n.Search(context.Background(), "晴天")
	if err != nil {
		t.Fatal(err)
	}
	if len(songs) != 1 || songs[0].ID != "999" {
		t.Fatalf("unexpected songs: %+v", songs)
	}
}



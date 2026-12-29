package music

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/guohuiyuan/music-lib/model"
)

type testQR func() (*model.QRLoginResult, error)

func (testQR) CreateQRLogin() (*model.QRLoginSession, error) {
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		return nil, err
	}
	return &model.QRLoginSession{
		Key: "test", ExpiresAt: time.Now().Add(time.Minute).Unix(),
		ImageURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(img.Bytes()),
	}, nil
}

func (f testQR) CheckQRLogin(string) (*model.QRLoginResult, error) { return f() }

func testLogin(id string) testQR {
	return func() (*model.QRLoginResult, error) {
		return &model.QRLoginResult{Status: model.QRLoginStatusSuccess, Cookies: map[string]string{
			"uin": id, "qm_keyst": "test-music", "p_skey": "test-general", "refresh_token": "test-refresh",
		}}, nil
	}
}

func TestQQLoginStates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := &qqSource{}
		statuses := []model.QRLoginStatus{"waiting", "waiting", "scanned", "expired"}
		var updates []string
		err := q.login(t.Context(), func(state string, code image.Image) {
			if (state == "waiting") != (code != nil) {
				t.Fatal("仅等待扫码时应提供图像")
			}
			updates = append(updates, state)
		}, testQR(func() (*model.QRLoginResult, error) {
			status := statuses[0]
			statuses = statuses[1:]
			return &model.QRLoginResult{Status: status}, nil
		}))
		if err == nil || q.LoggedIn() || !slices.Equal(updates, []string{"waiting", "scanned", "expired"}) {
			t.Fatal("状态回调或过期处理有误")
		}
	})
}

func TestQQLoginCancellation(t *testing.T) {
	for _, action := range []string{"cancel", "logout", "refresh"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q := &qqSource{}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				started, release := make(chan struct{}), make(chan struct{})
				done := make(chan error, 1)
				go func() {
					done <- q.login(ctx, nil, testQR(func() (*model.QRLoginResult, error) {
						close(started)
						<-release
						return testLogin("1")()
					}))
				}()
				<-started
				switch action {
				case "cancel":
					cancel()
				case "logout":
					q.Logout()
				case "refresh":
					if err := q.login(ctx, nil, testLogin("2")); err != nil {
						t.Fatal(err)
					}
				}
				if !errors.Is(<-done, context.Canceled) {
					t.Fatal("未及时取消旧扫码")
				}
				close(release)
				synctest.Wait()
				if action == "refresh" {
					if !q.LoggedIn() || q.currentAccount().uin != "2" {
						t.Fatal("延迟的授权结果覆盖了新账号")
					}
				} else if q.LoggedIn() {
					t.Fatal("取消之后仍应用了授权")
				}
			})
		})
	}
}

func TestQQLoginRejectsInvalidAuthorization(t *testing.T) {
	q := &qqSource{}
	for _, api := range []testQR{
		func() (*model.QRLoginResult, error) { return nil, errors.New("sensitive") },
		func() (*model.QRLoginResult, error) {
			return &model.QRLoginResult{Status: "failed", Message: "sensitive"}, nil
		},
		func() (*model.QRLoginResult, error) {
			return &model.QRLoginResult{Status: "success", Cookies: map[string]string{"uin": "1", "qm_keyst": "sensitive", "skey": "sensitive"}}, nil
		},
	} {
		if err := q.login(t.Context(), nil, api); err == nil || strings.Contains(err.Error(), "sensitive") || q.LoggedIn() {
			t.Fatal("未拒绝无效授权或错误泄漏了登录信息")
		}
	}
}

func TestQQAccountPlayback(t *testing.T) {
	q := NewQQ().(*qqSource)
	if err := q.login(t.Context(), nil, testLogin("o000123")); err != nil || !q.LoggedIn() {
		t.Fatal("有效音乐授权未应用")
	}
	allow, logoutOnCDN := false, false
	q.client.Transport = qqTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "ws.stream.qqmusic.qq.com" {
			if !allow || r.Header.Get("Cookie") != "" {
				t.Fatal("未经许可访问 CDN 或泄漏了登录信息")
			}
			if logoutOnCDN {
				q.Logout()
			}
			frame := "\xff\xfb\x90\x00" + strings.Repeat("\x00", 413)
			return qqResponse(strings.Repeat(frame, 3))
		}
		if r.Header.Get("Cookie") != "uin=o000123; qm_keyst=test-music" || !q.LoggedIn() {
			t.Fatal("搜索或取流请求未使用当前音乐授权，或携带了额外凭据")
		}
		if r.Method == http.MethodGet {
			return qqResponse(`{"data":{"song":{"itemlist":[{"mid":"paid"},{"mid":"free"}]}}}`)
		}
		var rpc struct {
			Comm struct{ Uin string }
			Req  struct {
				Method string
				Param  struct {
					Uin       string
					LoginFlag int
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&rpc); err != nil || rpc.Comm.Uin != "123" {
			t.Fatal("音乐请求账号有误")
		}
		if rpc.Req.Method == "CgiGetTrackInfo" {
			return qqResponse(`{"req":{"data":{"tracks":[
				{"mid":"paid","name":"歌名","pay":{"pay_play":1},"file":{"size_128mp3":7}},
				{"mid":"free","name":"歌名","pay":{"pay_play":0},"file":{"size_128mp3":7}}
			]}}}`)
		}
		if rpc.Req.Method != "UrlGetVkey" || rpc.Req.Param.Uin != "123" || rpc.Req.Param.LoginFlag != 1 {
			t.Fatal("未用当前账号请求播放许可")
		}
		if !allow {
			return qqResponse(`{"req":{"data":{"midurlinfo":[{"result":1,"purl":"M500paid.mp3"}]}}}`)
		}
		return qqResponse(`{"req":{"data":{"midurlinfo":[{"result":0,"purl":"M500paid.mp3"}]}}}`)
	})
	songs, err := q.Search(t.Context(), "歌名")
	if err != nil || len(songs) != 2 || songs[0].ID != "paid" {
		t.Fatal("登录后未保留搜索排序")
	}
	if stream, err := q.Stream(t.Context(), songs[0]); err == nil || stream != "" {
		t.Fatal("忽略了平台拒绝")
	}
	allow = true
	if stream, err := q.Stream(t.Context(), songs[0]); err != nil || stream == "" {
		t.Fatalf("已授权播放失败：%v", err)
	}
	logoutOnCDN = true
	if stream, err := q.Stream(t.Context(), songs[0]); !errors.Is(err, context.Canceled) || stream != "" || q.LoggedIn() {
		t.Fatal("退出时未丢弃在途的取流结果")
	}
	if stream, err := q.Stream(t.Context(), songs[0]); err == nil || stream != "" {
		t.Fatal("游客仍能使用此前的受限搜索结果")
	}
}

// QQ_LIVE_TEST=1 go test ./internal/music -run TestQQLiveLogin -count=1
func TestQQLiveLogin(t *testing.T) {
	if os.Getenv("QQ_LIVE_TEST") != "1" {
		t.Skip("实时验证需访问 QQ 扫码登录")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	q := NewQQ()
	waiting := false
	err := q.Login(ctx, func(state string, code image.Image) {
		waiting = state == "waiting" && code != nil && !code.Bounds().Empty()
		cancel()
	})
	if !waiting || !errors.Is(err, context.Canceled) || q.LoggedIn() {
		t.Fatalf("未成功取码、确认等待扫码状态并取消：%v", err)
	}
}

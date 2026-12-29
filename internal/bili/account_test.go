package bili

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Yuelioi/bpi-go/client"
	"github.com/Yuelioi/bpi-go/live"
	"github.com/Yuelioi/bpi-go/login"
)

type apiTransport func(*http.Request) (*http.Response, error)

func (f apiTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testCore(t *testing.T, reply apiTransport) *client.Client {
	t.Helper()
	c, err := client.NewClient(client.WithHTTPClient(&http.Client{Transport: reply}))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func fixture(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

const (
	challenge = `{"code":0,"data":{"url":"https://account.bilibili.com/login?qrcode_key=sample","qrcode_key":"sample"}}`
	loggedIn  = `{"code":0,"data":{"isLogin":true,"mid":42}}`
)

func TestLoginStates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var a Account
		var states []string
		var polls int
		api := login.NewClient(testCore(t, func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/x/passport-login/web/qrcode/generate":
				return fixture(challenge), nil
			case "/x/passport-login/web/qrcode/poll":
				polls++
				switch polls {
				case 1, 2:
					return fixture(`{"code":0,"data":{"code":86101}}`), nil
				case 3:
					return fixture(`{"code":0,"data":{"code":86090}}`), nil
				default:
					resp := fixture(`{"code":0,"data":{"code":0}}`)
					resp.Header.Add("Set-Cookie", "SESSDATA=sample-session; Secure; HttpOnly")
					return resp, nil
				}
			case "/x/web-interface/nav":
				if _, err := r.Cookie("SESSDATA"); err != nil {
					t.Fatal("未使用本次扫码会话验证身份")
				}
				return fixture(loggedIn), nil
			}
			return nil, errors.New("意外请求")
		}))
		err := a.login(t.Context(), func(state string, img image.Image) {
			if (img != nil) != (state == "waiting") {
				t.Fatal("二维码显示时机错误")
			}
			states = append(states, state)
		}, api)
		if err != nil || !a.LoggedIn() || !slices.Equal(states, []string{"waiting", "scanned"}) {
			t.Fatalf("扫码流程 %v：%v", states, err)
		}
	})
}

func TestLoginSuperseded(t *testing.T) {
	for _, action := range []string{"logout", "rescan"} {
		t.Run(action, func(t *testing.T) {
			var a Account
			stalled, release := make(chan struct{}), make(chan struct{})
			api := login.NewClient(testCore(t, func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/generate") {
					return fixture(challenge), nil
				}
				if strings.HasSuffix(r.URL.Path, "/poll") {
					resp := fixture(`{"code":0,"data":{"code":0}}`)
					resp.Header.Add("Set-Cookie", "SESSDATA=old-sample")
					return resp, nil
				}
				close(stalled)
				<-release
				return fixture(loggedIn), nil
			}))
			done := make(chan error, 1)
			go func() { done <- a.login(t.Context(), nil, api) }()
			select {
			case <-stalled:
			case <-done:
				t.Fatal("未进入验证")
			}
			if action == "logout" {
				if err := a.Logout(); err != nil {
					t.Error(err)
				}
			} else {
				expired := false
				next := login.NewClient(testCore(t, func(r *http.Request) (*http.Response, error) {
					if strings.HasSuffix(r.URL.Path, "/generate") {
						return fixture(challenge), nil
					}
					return fixture(`{"code":0,"data":{"code":86038}}`), nil
				}))
				err := a.login(t.Context(), func(state string, _ image.Image) { expired = state == "expired" }, next)
				if !expired || err == nil {
					t.Error("未报告二维码过期")
				}
			}
			close(release)
			if !errors.Is(<-done, context.Canceled) || a.LoggedIn() {
				t.Fatal("迟到的旧授权不应生效")
			}
		})
	}
}

func TestAuthorizedRoom(t *testing.T) {
	a := Account{session: &grant{UID: 42, Session: "sample-only"}}
	core := testCore(t, func(r *http.Request) (*http.Response, error) {
		if _, err := r.Cookie("SESSDATA"); err != nil {
			t.Fatal("只读 HTTP 请求缺少授权")
		}
		if r.URL.Path == "/x/web-frontend/getbuvid" {
			return fixture(`{"code":0,"data":{"buvid":"sample-device"}}`), nil
		}
		if r.URL.Host == "api.live.bilibili.com" {
			device, err := r.Cookie("buvid3")
			if err != nil || device.Value != "sample-device" {
				t.Fatal("直播请求缺少平台签发的设备信息")
			}
		}
		switch r.URL.Path {
		case "/x/web-interface/nav":
			return fixture(`{"code":0,"data":{"isLogin":true,"mid":42,"wbi_img":{"img_url":"https://example.com/0123456789abcdef0123456789abcdef.png","sub_url":"https://example.com/abcdef0123456789abcdef0123456789.png"}}}`), nil
		case "/room/v1/Room/get_info":
			return fixture(`{"code":0,"data":{"room_id":123}}`), nil
		case "/xlive/web-room/v1/index/getDanmuInfo":
			return fixture(`{"code":0,"data":{"token":"room-only","host_list":[{"host":"test.bilibili.com","wss_port":443}]}}`), nil
		}
		return nil, errors.New("意外请求")
	})
	s, err := a.authorize(t.Context(), core, func(string, error) { t.Fatal("不应切换为游客") })
	if err != nil || s == nil {
		t.Fatal("未能验证本人身份")
	}
	_, auth, err := joinAs(t.Context(), live.NewClient(core), 123, 0, s.UID, s.Buvid)
	var body struct {
		UID, RoomID uint64
		Key         string
		Buvid       string
	}
	if err != nil || json.Unmarshal(auth, &body) != nil || body.Buvid != "sample-device" || body.UID != 42 || body.RoomID != 123 || body.Key != "room-only" || strings.Contains(string(auth), s.Session) {
		t.Fatalf("授权入房信息不符合预期：%v", err)
	}
}

func TestAuthorization(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"valid", loggedIn, "active"},
		{"network", "", "retry"},
		{"restricted", `{"code":-352}`, "retry"},
		{"malformed", `{"code":0,"data":{}}`, "retry"},
		{"mismatch", `{"code":0,"data":{"isLogin":true,"mid":43}}`, "retry"},
		{"expired", `{"code":-101}`, "guest"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := Account{session: &grant{UID: 42, Session: "sample-only", Buvid: "existing-device"}}
			core := testCore(t, func(r *http.Request) (*http.Response, error) {
				if _, err := r.Cookie("SESSDATA"); err != nil {
					t.Fatal("缺少账号授权")
				}
				if tc.body == "" {
					return nil, errors.New("transport failure")
				}
				return fixture(tc.body), nil
			})
			expired := false
			s, err := a.authorize(t.Context(), core, func(state string, err error) {
				expired = state == "expired" && errors.Is(err, errExpired)
			})
			if (err != nil) != (tc.want == "retry") || (s != nil) != (tc.want == "active") || expired != (tc.want == "guest") || a.LoggedIn() == expired || core.HasLoginCookies() == expired {
				t.Fatal("账号验证、过期提示或游客降级与预期不符")
			}
		})
	}
}

// 只确认官方接口返回等待扫码，不显示、保存二维码或扫码参数。
func TestPublicQR(t *testing.T) {
	if os.Getenv("BILI_TEST_QR") != "1" {
		t.Skip("设置 BILI_TEST_QR=1 以验证扫码等待状态")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	var a Account
	waiting := false
	err := a.Login(ctx, func(state string, img image.Image) {
		waiting = state == "waiting" && img != nil && img.Bounds().Dx() > 0
		cancel()
	})
	if !waiting || !errors.Is(err, context.Canceled) || a.LoggedIn() {
		t.Fatalf("未到达等待扫码状态或取消失败：%v", err)
	}
}

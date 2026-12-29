package music

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/guohuiyuan/music-lib/model"
)

func renewableLogin() testQR {
	return func() (*model.QRLoginResult, error) {
		result, err := testLogin("o00123")()
		result.Cookies["refresh_key"] = "test-key"
		result.Cookies["openid"] = "test-openid"
		result.Cookies["wxaccess_token"] = "test-access"
		result.Cookies["qrsig"] = "test-qr"
		return result, err
	}
}

const refreshed = `{"code":0,"req":{"code":0,"data":{"musicid":123,"musickey":"test-new","refresh_key":"new-key","refresh_token":"new-token","needRefreshKeyIn":7200}}}`

func TestQQRefresh(t *testing.T) {
	q := NewQQ().(*qqSource)
	if err := q.login(t.Context(), nil, renewableLogin()); err != nil {
		t.Fatal(err)
	}
	q.client.Transport = qqTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != "POST" || req.URL.Scheme != "https" || req.URL.Host != "u.y.qq.com" || req.URL.RawQuery != "" || req.Header.Get("Cookie") != "uin=o00123; qm_keyst=test-music" {
			t.Fatal("续期请求目标或认证头错误")
		}
		var payload struct {
			Comm struct{ TmeLoginType int }
			Req  struct {
				Module, Method string
				Param          map[string]any
			}
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil || payload.Comm.TmeLoginType != 2 || payload.Req.Module != "music.login.LoginServer" || payload.Req.Method != "Login" {
			t.Fatal("续期请求格式错误")
		}
		p := payload.Req.Param
		if p["loginMode"] != float64(2) || p["musicid"] != float64(123) || p["musickey"] != "test-music" || p["refresh_key"] != "test-key" || p["refresh_token"] != "test-refresh" || p["openid"] != "test-openid" || p["access_token"] != "test-access" {
			t.Fatal("续期参数错误")
		}
		return qqResponse(refreshed)
	})
	previous := q.currentAccount()
	if err := q.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	a := q.currentAccount()
	if !a.sameLogin(previous) || a.sameLogin(previous.grant.account()) {
		t.Fatal("同一次扫码的凭据轮换与重新扫码未正确区分")
	}
	if !strings.Contains(a.cookie, "qm_keyst=test-new") || a.grant.RefreshToken != "new-token" || a.grant.RefreshKey != "new-key" {
		t.Fatal("新授权未生效")
	}
}

func TestQQRefreshErrors(t *testing.T) {
	q := NewQQ().(*qqSource)
	q.client.Transport = qqTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("没有续期授权时不应发送请求")
		return nil, nil
	})
	if !errors.Is(q.Refresh(t.Context()), ErrReLogin) || q.LoggedIn() {
		t.Fatal("游客续期未要求扫码")
	}
	if err := q.login(t.Context(), nil, testLogin("123")); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(q.Refresh(t.Context()), ErrReLogin) || !q.LoggedIn() {
		t.Fatal("缺少续期授权时应提示扫码，但不能清除仍可用的授权")
	}
	if err := q.login(t.Context(), nil, renewableLogin()); err != nil {
		t.Fatal(err)
	}
	original := q.currentAccount()
	for _, response := range []string{"", `{"req":{"code":104604}}`, `{"req":{"data":{"musicid":"999","musickey":"other"}}}`, `{}`} {
		q.client.Transport = qqTransport(func(*http.Request) (*http.Response, error) {
			if response == "" {
				return nil, errors.New("sensitive")
			}
			return qqResponse(response)
		})
		if err := q.Refresh(t.Context()); err == nil || errors.Is(err, ErrReLogin) || strings.Contains(err.Error(), "sensitive") || q.currentAccount() != original {
			t.Fatal("暂时出错、账号不匹配或格式异常时应保留原授权且不泄露错误内容")
		}
	}
	q.client.Transport = qqTransport(func(*http.Request) (*http.Response, error) {
		return qqResponse(`{"req":{"code":104401}}`)
	})
	if !errors.Is(q.Refresh(t.Context()), ErrReLogin) || q.LoggedIn() {
		t.Fatal("未正确处理授权失效")
	}
}

func TestQQMaintain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := NewQQ().(*qqSource)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		reports := make(chan error, 1)
		go q.Maintain(ctx, func(err error) { reports <- err })
		synctest.Wait()
		calls := 0
		q.client.Transport = qqTransport(func(*http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("offline")
			}
			return qqResponse(refreshed)
		})
		if err := q.login(ctx, nil, renewableLogin()); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if err := <-reports; err == nil || !q.LoggedIn() || time.Since(start) != defaultRefreshInterval {
			t.Fatal("首次定时续期未保留网络错误前的授权")
		}
		start = time.Now()
		if err := <-reports; err != nil || time.Since(start) != refreshRetryInterval {
			t.Fatal("未按预期重试")
		}
		start = time.Now()
		if err := <-reports; err != nil || time.Since(start) != 2*time.Hour {
			t.Fatal("未使用服务端新续期时间")
		}
		if err := q.Logout(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(24 * time.Hour)
		if calls != 3 {
			t.Fatal("注销后仍在续期")
		}
	})
}

func TestQQConcurrentRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := NewQQ().(*qqSource)
		if err := q.login(t.Context(), nil, renewableLogin()); err != nil {
			t.Fatal(err)
		}
		started, release := make(chan struct{}), make(chan struct{})
		q.client.Transport = qqTransport(func(*http.Request) (*http.Response, error) {
			close(started)
			<-release
			return qqResponse(refreshed)
		})
		done := make(chan error, 2)
		go func() { done <- q.Refresh(t.Context()) }()
		<-started
		go func() { done <- q.Refresh(t.Context()) }()
		synctest.Wait()
		close(release)
		if <-done != nil || <-done != nil {
			t.Fatal("两个调用未共享续期结果")
		}
	})
}

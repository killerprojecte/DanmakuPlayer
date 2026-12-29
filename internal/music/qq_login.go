package music

import (
	"context"
	"encoding/base64"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strconv"
	"strings"
	"time"

	"github.com/guohuiyuan/music-lib/model"
	"github.com/guohuiyuan/music-lib/qq"
)

type QQSource interface {
	Source
	Login(ctx context.Context, update func(state string, code image.Image)) error
	LoggedIn() bool
	Restore(dir string) error
	Refresh(context.Context) error
	Maintain(ctx context.Context, changed func(error))
	Logout() error
	SetQuality(quality string)
}

// 登录和刷新各用独立实例。CheckQRLogin 成功时会修改接收者的登录状态。
type qqLoginAPI interface {
	CreateQRLogin() (*model.QRLoginSession, error)
	CheckQRLogin(string) (*model.QRLoginResult, error)
}

// 仅从本次扫码的结果里提取 QQ 音乐字段。SDK 有时会用通用 QQ 会话键
// 补齐缺失的音乐键；这种结果不能用于登录，也不能写入本地文件。
func musicAccount(cookies map[string]string) *qqAccount {
	grant := qqGrant{Cookies: make(map[string]string)}
	for _, name := range musicCookieNames {
		if value := cookies[name]; value != "" {
			if value == cookies["p_skey"] || value == cookies["skey"] {
				return nil
			}
			grant.Cookies[name] = value
		}
	}
	// music-lib 将 QQLogin 返回的 access_token 映射为 wxaccess_token。
	if cookies["refresh_key"] != "" && cookies["refresh_token"] != "" {
		grant.RefreshKey = cookies["refresh_key"]
		grant.RefreshToken = cookies["refresh_token"]
		grant.OpenID = cookies["openid"]
		grant.AccessToken = cookies["wxaccess_token"]
		grant.ExpiredAt, _ = strconv.ParseInt(cookies["expired_at"], 10, 64)
		for _, value := range []string{grant.RefreshKey, grant.RefreshToken, grant.OpenID, grant.AccessToken} {
			if value != "" && (value == cookies["p_skey"] || value == cookies["skey"]) {
				return nil
			}
		}
	}
	grant.NextRefresh = time.Now().Add(defaultRefreshInterval)
	return grant.account()
}

func (q *qqSource) currentAccount() *qqAccount {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.account
}

func (q *qqSource) LoggedIn() bool { return q.currentAccount() != nil }

func (q *qqSource) Logout() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopLogin != nil {
		q.stopLogin()
		q.stopLogin = nil
	}
	return q.replaceAccountLocked(nil)
}

func (q *qqSource) Login(ctx context.Context, update func(string, image.Image)) error {
	return q.login(ctx, update, qq.New(""))
}

// SDK 的同步请求不接收 context。取消立即返回；在途请求由 SDK 超时收尾，
// 不触发回调，也不能写入当前账号。SDK 错误可能包含登录链接，不能直接上报。
func loginCall[T any](ctx context.Context, fn func() (*T, error)) *T {
	if ctx.Err() != nil {
		return nil
	}
	done := make(chan *T, 1)
	go func() {
		v, err := fn()
		if err != nil {
			v = nil
		}
		done <- v
	}()
	select {
	case v := <-done:
		return v
	case <-ctx.Done():
		return nil
	}
}

func (q *qqSource) login(ctx context.Context, update func(string, image.Image), api qqLoginAPI) error {
	q.mu.Lock()
	if err := ctx.Err(); err != nil {
		q.mu.Unlock()
		return err
	}
	if q.stopLogin != nil {
		q.stopLogin()
	}
	ctx, cancel := context.WithCancel(ctx)
	q.stopLogin = cancel
	q.mu.Unlock()
	defer cancel()

	session := loginCall(ctx, api.CreateQRLogin)
	if err := ctx.Err(); err != nil {
		return err
	}
	if session == nil || session.Key == "" {
		return errors.New("无法获取 QQ 登录二维码")
	}
	encoded, _ := strings.CutPrefix(session.ImageURL, "data:image/png;base64,")
	code, _, err := image.Decode(base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded)))
	if err != nil {
		return errors.New("QQ 登录二维码无效")
	}
	poll, stop := context.WithDeadline(ctx, time.Unix(session.ExpiresAt, 0))
	defer stop()
	var last model.QRLoginStatus
	for {
		result := loginCall(poll, func() (*model.QRLoginResult, error) { return api.CheckQRLogin(session.Key) })
		if err := ctx.Err(); err != nil {
			return err
		}
		if poll.Err() != nil || (result != nil && result.Status == model.QRLoginStatusExpired) {
			if update != nil {
				update("expired", nil)
			}
			return errors.New("QQ 登录二维码已过期")
		}
		if result == nil {
			return errors.New("无法查询 QQ 扫码状态")
		}
		switch result.Status {
		case model.QRLoginStatusWaiting, model.QRLoginStatusScanned:
			if update != nil && last != result.Status {
				if result.Status == model.QRLoginStatusWaiting {
					update("waiting", code)
				} else {
					update("scanned", nil)
				}
			}
			last = result.Status
		case model.QRLoginStatusSuccess:
			account := musicAccount(result.Cookies)
			if account == nil {
				return errors.New("未获得 QQ 音乐授权")
			}
			q.mu.Lock()
			defer q.mu.Unlock()
			if err := poll.Err(); err != nil {
				return err
			}
			q.stopLogin = nil
			return q.replaceAccountLocked(account)
		default:
			return errors.New("QQ 音乐登录失败，请重新扫码")
		}
		select {
		case <-poll.Done():
		case <-time.After(2 * time.Second):
		}
	}
}

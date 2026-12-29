package bili

import (
	"context"
	"errors"
	"image"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/Yuelioi/bpi-go/client"
	"github.com/Yuelioi/bpi-go/login"
	"github.com/Yuelioi/bpi-go/misc"
	"github.com/skip2/go-qrcode"
)

// Account 的零值使用游客身份。登录、退出和连接可以并发调用，不可复制。
type Account struct {
	mu        sync.Mutex
	dir       string
	session   *grant
	stopLogin context.CancelFunc
}

// 只保留本次扫码签发的只读请求所需字段，不保存二维码、刷新令牌或 CSRF。
type grant struct {
	UID     uint64
	Session string
	Buvid   string `json:",omitempty"`
}

func (s *grant) valid() bool {
	return s.UID > 0 && s.Session != "" &&
		(&http.Cookie{Name: "SESSDATA", Value: s.Session}).Valid() == nil &&
		(&http.Cookie{Name: "buvid3", Value: s.Buvid}).Valid() == nil
}

func (s *grant) cookie() string {
	header := "DedeUserID=" + strconv.FormatUint(s.UID, 10) + "; SESSDATA=" + s.Session
	if s.Buvid != "" {
		header += "; buvid3=" + s.Buvid
	}
	return header
}

// 扫码结果可能只含账号授权。首次连接时由平台初始化缺失的设备信息，
// 后续请求、入房和应用重启均复用同一份，不替换已签发的设备标识。
func (a *Account) initializeDevice(ctx context.Context, core *client.Client, s *grant) (*grant, error) {
	device, err := misc.NewClient(core).Buvid3(ctx)
	if err != nil {
		return nil, requestError("初始化 B 站设备", err)
	}
	next := *s
	next.Buvid = device.Buvid
	if next.Buvid == "" || !next.valid() || core.SetCookie(next.cookie()) != nil {
		return nil, errors.New("B 站未返回有效的设备信息")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if a.session != s {
		return nil, errors.New("B 站账号已切换")
	}
	a.session = &next
	if a.dir != "" && !a.saveDeviceLocked(s, &next) {
		return &next, ErrSessionStore
	}
	return &next, nil
}

func (a *Account) current() *grant {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.session
}

func (a *Account) LoggedIn() bool { return a.current() != nil }

func (a *Account) Logout() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopLogin != nil {
		a.stopLogin()
		a.stopLogin = nil
	}
	return a.replaceLocked(nil)
}

// 每次扫码使用独立 SDK 会话，旧请求的响应不会写到新账号。禁止跟随重定向。
func newClient() (*client.Client, error) {
	return client.NewClient(client.WithHTTPClient(&http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}))
}

func (a *Account) Login(ctx context.Context, update func(state string, img image.Image)) error {
	core, err := newClient()
	if err != nil {
		return errors.New("无法初始化 B 站扫码登录")
	}
	return a.login(ctx, update, login.NewClient(core))
}

func (a *Account) login(ctx context.Context, update func(string, image.Image), api login.Client) error {
	a.mu.Lock()
	if err := ctx.Err(); err != nil {
		a.mu.Unlock()
		return err
	}
	if a.stopLogin != nil {
		a.stopLogin()
	}
	ctx, cancel := context.WithCancel(ctx)
	a.stopLogin = cancel
	a.mu.Unlock()
	defer cancel()

	qr, err := api.GenerateQR(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return errors.New("无法获取 B 站登录二维码")
	}
	u, err := url.Parse(qr.URL)
	if err != nil || u.Scheme != "https" || u.User != nil ||
		(u.Host != "account.bilibili.com" && u.Host != "passport.bilibili.com") ||
		qr.Key == "" || u.Query().Get("qrcode_key") != qr.Key {
		return errors.New("B 站登录二维码链接无效")
	}
	params, err := login.NewQRPollParams(qr.Key)
	if err != nil {
		return errors.New("B 站登录二维码参数无效")
	}
	code, err := qrcode.New(qr.URL, qrcode.Medium)
	if err != nil {
		return errors.New("无法生成 B 站登录二维码")
	}
	img := code.Image(-6)
	poll, stop := context.WithTimeout(ctx, 3*time.Minute)
	defer stop()
	var last string
	for {
		result, err := api.PollQR(poll, params)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if poll.Err() != nil || (err == nil && result.Code == login.QRExpired) {
			if update != nil {
				update("expired", nil)
			}
			return errors.New("B 站登录二维码已过期")
		}
		if err != nil {
			return errors.New("无法查询 B 站扫码状态")
		}
		switch result.Code {
		case login.QRWaiting, login.QRScannedUnconfirmed:
			state, preview := "waiting", img
			if result.Code == login.QRScannedUnconfirmed {
				state, preview = "scanned", nil
			}
			if update != nil && state != last {
				update(state, preview)
			}
			last = state
		case login.QRSuccess:
			// PollQR 已将本次授权响应的 Cookie 写入它自己的 SDK 会话。
			uid, err := verifiedUID(poll, api)
			if poll.Err() != nil {
				return poll.Err()
			}
			s := &grant{UID: uid, Session: result.Cookies["SESSDATA"], Buvid: result.Cookies["buvid3"]}
			if err != nil || !s.valid() {
				return errors.New("未能确认 B 站登录授权")
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			if err := poll.Err(); err != nil {
				return err
			}
			a.stopLogin = nil
			return a.replaceLocked(s)
		default:
			return errors.New("B 站扫码失败，请重新扫码")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-poll.Done():
		case <-time.After(2 * time.Second):
		}
	}
}

var errExpired = errors.New("B 站登录已过期，已切换为游客")

func verifiedUID(ctx context.Context, api login.Client) (uint64, error) {
	nav, err := api.Nav(ctx)
	if err != nil {
		var remote *client.APIError
		if errors.As(err, &remote) && remote.Code == -101 {
			return 0, errExpired
		}
		return 0, requestError("验证 B 站登录状态", err)
	}
	if !nav.IsLogin && nav.MID == nil && nav.WBIImage.ImageURL != "" {
		return 0, errExpired
	}
	if !nav.IsLogin || nav.MID == nil {
		return 0, errors.New("B 站未返回有效的登录身份")
	}
	return nav.MID.Uint64(), nil
}

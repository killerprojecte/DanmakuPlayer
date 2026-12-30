package music

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	neteaseDesktopUA = "Mozilla/5.0 (Windows NT 10.0; WOW64) AppleWebKit/537.36 (KHTML, like Gecko) Safari/537.36 Chrome/91.0.4472.164 NeteaseMusicDesktop/3.0.18.203152"
	neteaseQRExpire  = 5 * time.Minute
)

func (n *neteaseSource) currentAccount() *neteaseAccount {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.account
}

func (n *neteaseSource) LoggedIn() bool {
	return n.currentAccount() != nil
}

func (n *neteaseSource) Logout() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stopLogin != nil {
		n.stopLogin()
		n.stopLogin = nil
	}
	return n.replaceAccountLocked(nil)
}

func (n *neteaseSource) newQRClient() (*http.Client, http.CookieJar) {
	jar, _ := cookiejar.New(nil)
	return &http.Client{
		Timeout:       n.client.Timeout,
		Transport:     n.client.Transport,
		CheckRedirect: n.client.CheckRedirect,
		Jar:           jar,
	}, jar
}

func (n *neteaseSource) postQRForm(ctx context.Context, client *http.Client, endpoint string, form url.Values) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", neteaseDesktopUA)
	req.Header.Set("Referer", "https://music.163.com/")
	req.Header.Set("Origin", "https://music.163.com")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("网易云登录请求失败：HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, nil, err
	}
	return body, resp.Header, nil
}

func (n *neteaseSource) createQRKey(ctx context.Context, client *http.Client) (string, error) {
	form := url.Values{}
	form.Set("type", "3")
	body, _, err := n.postQRForm(ctx, client, n.interfaceBase+"/api/login/qrcode/unikey", form)
	if err != nil {
		return "", err
	}
	var resp struct {
		Code   int    `json:"code"`
		UniKey string `json:"unikey"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("网易云二维码响应解析失败：%w", err)
	}
	if resp.Code != 200 || strings.TrimSpace(resp.UniKey) == "" {
		return "", fmt.Errorf("获取网易云登录二维码失败：code=%d", resp.Code)
	}
	return strings.TrimSpace(resp.UniKey), nil
}

func (n *neteaseSource) checkQRStatus(ctx context.Context, client *http.Client, jar http.CookieJar, key string) (int, string, *neteaseAccount, error) {
	form := url.Values{}
	form.Set("key", key)
	form.Set("type", "3")
	endpoint := n.interfaceBase + "/api/login/qrcode/client/login"
	body, hdr, err := n.postQRForm(ctx, client, endpoint, form)
	if err != nil {
		return 0, "", nil, err
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Cookie  string `json:"cookie"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return 0, "", nil, fmt.Errorf("网易云扫码状态解析失败：%w", err)
	}
	if resp.Code == 803 {
		var jarCookies []*http.Cookie
		if jar != nil {
			if u, err := url.Parse(endpoint); err == nil {
				jarCookies = append(jarCookies, jar.Cookies(u)...)
			}
			if u, err := url.Parse(n.musicBase); err == nil {
				jarCookies = append(jarCookies, jar.Cookies(u)...)
			}
		}
		cookies := parseNeteaseCookies(resp.Cookie, hdr, jarCookies...)
		acc := (neteaseGrant{Cookies: cookies}).account()
		if acc == nil {
			return resp.Code, resp.Message, nil, errors.New("网易云登录未返回有效凭据（缺少 MUSIC_U）")
		}
		return resp.Code, resp.Message, acc, nil
	}
	return resp.Code, strings.TrimSpace(resp.Message), nil, nil
}

func (n *neteaseSource) Login(ctx context.Context, update func(state string, code image.Image)) error {
	loginCtx, cancel := context.WithCancel(ctx)
	n.mu.Lock()
	if n.stopLogin != nil {
		n.stopLogin()
	}
	n.stopLogin = cancel
	n.mu.Unlock()
	defer func() {
		cancel()
		n.mu.Lock()
		n.stopLogin = nil
		n.mu.Unlock()
	}()

	// Use an isolated cookie jar per QR session so cookies issued by /unikey
	// (e.g. NMTID) are sent back to /client/login and collected on 803.
	qrClient, jar := n.newQRClient()
	key, err := n.createQRKey(loginCtx, qrClient)
	if err != nil {
		return err
	}
	loginURL := "https://music.163.com/login?codekey=" + url.QueryEscape(key)
	pngBytes, err := qrcode.Encode(loginURL, qrcode.Medium, 256)
	if err != nil {
		return err
	}
	qrImg, _, err := image.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return err
	}
	if update != nil {
		update("waiting", qrImg)
	}

	pollCtx, stopPoll := context.WithTimeout(loginCtx, neteaseQRExpire)
	defer stopPoll()

	interval := n.pollInterval
	if interval <= 0 {
		interval = 1500 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	scanned := false
	transientErrors := 0
	for {
		select {
		case <-pollCtx.Done():
			if loginCtx.Err() != nil {
				return loginCtx.Err()
			}
			if update != nil {
				update("expired", nil)
			}
			return errors.New("二维码已过期")
		case <-ticker.C:
			code, msg, acc, err := n.checkQRStatus(pollCtx, qrClient, jar, key)
			if err != nil {
				if loginCtx.Err() != nil {
					return loginCtx.Err()
				}
				if errors.Is(pollCtx.Err(), context.DeadlineExceeded) {
					if update != nil {
						update("expired", nil)
					}
					return errors.New("二维码已过期")
				}
				// Retry transient network errors up to 3 consecutive times before aborting.
				if code == 0 && transientErrors < 2 {
					transientErrors++
					continue
				}
				return err
			}
			transientErrors = 0
			switch code {
			case 800:
				if update != nil {
					update("expired", nil)
				}
				return errors.New("二维码已过期")
			case 801:
				// Waiting for scan.
			case 802:
				if !scanned {
					scanned = true
					if update != nil {
						update("scanned", nil)
					}
				}
			case 803:
				n.mu.Lock()
				if loginCtx.Err() != nil {
					n.mu.Unlock()
					return loginCtx.Err()
				}
				storeErr := n.replaceAccountLocked(acc)
				n.mu.Unlock()
				return storeErr
			default:
				// Never silently hang on unknown/risk-control codes (e.g. -462, 8821).
				if msg != "" {
					return fmt.Errorf("网易云扫码异常（%d）：%s", code, msg)
				}
				return fmt.Errorf("网易云扫码异常：code=%d", code)
			}
		}
	}
}

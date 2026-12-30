package music

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"time"
)

const (
	defaultRefreshInterval = 6 * time.Hour
	refreshRetryInterval   = 15 * time.Minute
)

var errRefresh = errors.New("QQ 音乐暂时无法续期，请稍后重试")

// 手动和后台续期共用同一请求，避免并发消费轮换用的凭据。
type refreshCall struct {
	done   chan struct{}
	cancel context.CancelFunc
	err    error
}

func (q *qqSource) Refresh(ctx context.Context) error {
	return q.refresh(ctx, q.currentAccount())
}

func (q *qqSource) refresh(ctx context.Context, account *qqAccount) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	q.mu.Lock()
	if q.account != account {
		q.mu.Unlock()
		return context.Canceled
	}
	if account == nil || account.grant.RefreshKey == "" || account.grant.RefreshToken == "" {
		q.mu.Unlock()
		// 缺少续期授权不代表现有播放授权已失效。
		return ErrReLogin
	}
	if pending := q.refreshing; pending != nil {
		q.mu.Unlock()
		select {
		case <-pending.done:
			return pending.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	call := &refreshCall{done: make(chan struct{}), cancel: cancel}
	q.refreshing = call
	q.mu.Unlock()

	next, err := q.renew(ctx, account)
	q.mu.Lock()
	defer q.mu.Unlock()
	defer close(call.done)
	if q.refreshing != call || q.account != account {
		call.err = context.Canceled
		return call.err
	}
	q.refreshing = nil
	switch {
	case ctx.Err() != nil:
		call.err = ctx.Err()
	case errors.Is(err, ErrReLogin):
		call.err = errors.Join(ErrReLogin, q.replaceAccountLocked(nil))
	case err != nil:
		call.err = errRefresh
	default:
		call.err = q.replaceAccountLocked(next)
	}
	return call.err
}

// QQ 扫码对应 tmeLoginType=2。沿用 QQMusicApi 的 refresh_credential
// 协议，只有续期请求携带刷新令牌，且凭据不放入 URL 或错误信息。
func (q *qqSource) renew(ctx context.Context, account *qqAccount) (*qqAccount, error) {
	g := account.grant
	id := g.Cookies["musicid"]
	if id == "" {
		id = account.uin
	}
	param := map[string]any{
		"loginMode": 2, "musicid": json.Number(id), "musickey": g.Cookies["qm_keyst"],
		"openid": g.OpenID, "access_token": g.AccessToken, "expired_in": g.ExpiredAt,
		"refresh_key": g.RefreshKey, "refresh_token": g.RefreshToken,
	}
	var data struct {
		MusicID      json.Number `json:"musicid"`
		MusicKey     string      `json:"musickey"`
		OpenID       string      `json:"openid"`
		AccessToken  string      `json:"access_token"`
		ExpiredAt    int64       `json:"expired_at"`
		RefreshKey   string      `json:"refresh_key"`
		RefreshToken string      `json:"refresh_token"`
		KeyExpiresIn int64       `json:"keyExpiresIn"`
		RefreshIn    int64       `json:"needRefreshKeyIn"`
	}
	if err := q.rpc(ctx, account, "music.login.LoginServer", "Login", param, &data); err != nil {
		return nil, err
	}
	if data.MusicID.String() != id || data.MusicKey == "" {
		return nil, errRefresh
	}
	g.Cookies = maps.Clone(g.Cookies)
	for _, key := range []string{"qm_keyst", "qqmusic_key", "musickey"} {
		g.Cookies[key] = data.MusicKey
	}
	if data.RefreshKey != "" {
		g.RefreshKey = data.RefreshKey
	}
	if data.RefreshToken != "" {
		g.RefreshToken = data.RefreshToken
	}
	if data.OpenID != "" {
		g.OpenID = data.OpenID
	}
	if data.AccessToken != "" {
		g.AccessToken = data.AccessToken
	}
	if data.ExpiredAt > 0 {
		g.ExpiredAt = data.ExpiredAt
	}
	// 优先采用服务端建议时间；缺省时在有效期的四分之三处续期。
	seconds := data.RefreshIn
	if data.KeyExpiresIn > 0 && (seconds <= 0 || seconds >= data.KeyExpiresIn) {
		seconds = data.KeyExpiresIn - data.KeyExpiresIn/4
	}
	if seconds <= 0 {
		seconds = int64(defaultRefreshInterval / time.Second)
	}
	g.NextRefresh = time.Now().Add(time.Duration(min(max(seconds, 60), 30*86400)) * time.Second)
	next := g.account()
	if next == nil {
		return nil, errRefresh
	}
	next.login = account.login
	return next, nil
}

func (q *qqSource) wakeMaintenanceLocked() {
	if q.reschedule != nil {
		close(q.reschedule)
		q.reschedule = nil
	}
}

func (q *qqSource) Maintain(ctx context.Context, changed func(error)) {
	var retry *qqAccount
	for ctx.Err() == nil {
		q.mu.Lock()
		if q.reschedule == nil {
			q.reschedule = make(chan struct{})
		}
		account, wake := q.account, q.reschedule
		q.mu.Unlock()
		if retry != account {
			retry = nil // 退出、换号或续期成功后，不在定时器中保留旧授权。
		}
		var due <-chan time.Time
		if account != nil {
			// Skip background auto-refresh when no refresh tokens were issued by QR login;
			// missing renewal tokens do not mean the playback cookies are invalid.
			if account.grant.RefreshKey != "" && account.grant.RefreshToken != "" {
				if account != retry {
					due = time.After(time.Until(account.grant.NextRefresh))
				} else {
					due = time.After(refreshRetryInterval)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
			continue
		case <-due:
		}
		err := q.refresh(ctx, account)
		// 无法续期时不要空转；无刷新令牌时只提醒一次，等待下次扫码。
		retry = account
		if ctx.Err() == nil && changed != nil && !errors.Is(err, context.Canceled) {
			changed(err)
		}
	}
}

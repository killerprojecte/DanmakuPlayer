// Package bili receives live chat read-only, as a guest or an authorized viewer.
package bili

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/Yuelioi/bpi-go/client"
	"github.com/Yuelioi/bpi-go/ids"
	"github.com/Yuelioi/bpi-go/live"
	"github.com/Yuelioi/bpi-go/login"
	"github.com/coder/websocket"
)

// Run 阻塞至 ctx 取消。两个回调在调用 Run 的 goroutine 中串行执行。
func Run(ctx context.Context, room int64, status func(state string, err error), message func(user, text string)) {
	var guest Account
	guest.Run(ctx, room, status, func(_ uint64, user, text string) { message(user, text) })
}

// Run 在每次重连时验证已保存的本人授权。只有明确失效才清理并切回游客。
func (a *Account) Run(ctx context.Context, room int64, status func(state string, err error), message func(uid uint64, user, text string)) {
	if ctx.Err() != nil {
		return
	}
	if room <= 0 {
		status("retrying", errors.New("房间号必须为正整数"))
		return
	}
	var core *client.Client
	run(ctx, func(ctx context.Context, attempt int) (string, []byte, error) {
		if core == nil {
			c, err := newClient()
			if err != nil {
				return "", nil, errors.New("无法初始化弹幕客户端")
			}
			core = c
		}
		s, err := a.authorize(ctx, core, status)
		if err != nil {
			return "", nil, err
		}
		if s == nil {
			return joinInfo(ctx, live.NewClient(core), room, attempt)
		}
		return joinAs(ctx, live.NewClient(core), room, attempt, s.UID, s.Buvid)
	}, status, message)
}

func (a *Account) authorize(ctx context.Context, core *client.Client, status func(string, error)) (*grant, error) {
	s := a.current()
	if s == nil {
		core.ClearAccount()
		return nil, nil
	}
	if err := core.SetCookie(s.cookie()); err != nil {
		return nil, ErrSessionStore
	}
	uid, err := verifiedUID(ctx, login.NewClient(core))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if errors.Is(err, errExpired) {
		a.mu.Lock()
		if a.session != s {
			a.mu.Unlock()
			return nil, errors.New("B 站账号已切换")
		}
		storeErr := a.replaceLocked(nil)
		a.mu.Unlock()
		core.ClearAccount()
		status("expired", errors.Join(errExpired, storeErr))
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if uid != s.UID || a.current() != s {
		return nil, errors.New("B 站登录身份不一致")
	}
	if s.Buvid == "" {
		s, err = a.initializeDevice(ctx, core, s)
		if errors.Is(err, ErrSessionStore) {
			status("deviceNotSaved", err)
		} else if err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Restriction 仅向界面提供平台状态码和本地退避时间，不携带响应正文。
type Restriction struct {
	Stage      string
	Code       int
	RetryAfter time.Duration
}

func (e *Restriction) Error() string {
	return fmt.Sprintf("%s：B 站限制请求（%d）", e.Stage, e.Code)
}

func requestError(stage string, err error) error {
	var api *client.APIError
	var httpErr *client.HTTPError
	if errors.As(err, &api) && client.IsRiskControl(err) {
		return &Restriction{Stage: stage, Code: api.Code}
	}
	if errors.As(err, &httpErr) && (client.IsRiskControl(err) || httpErr.StatusCode == http.StatusTooManyRequests) {
		return &Restriction{Stage: stage, Code: httpErr.StatusCode}
	}
	return errors.New(stage + "失败")
}

func run(ctx context.Context, resolve func(context.Context, int) (string, []byte, error), status func(string, error), message func(uint64, string, string)) {
	var recent recentIDs
	delay := time.Second
	cooldown := time.Minute
	onReady := func() {
		delay = time.Second
		cooldown = time.Minute
		status("live", nil)
	}
	onChat := func(m chat) {
		if !recent.duplicate(m.key) {
			message(m.uid, m.user, m.text)
		}
	}
	for attempt := 0; ctx.Err() == nil; attempt++ {
		status("connecting", nil)
		// 房间、导航和弹幕服务器查询共用一个预算，避免每一步都等满超时。
		lookup, cancel := context.WithTimeout(ctx, 10*time.Second)
		url, auth, err := resolve(lookup, attempt)
		cancel()
		if err == nil && ctx.Err() == nil {
			err = listen(ctx, url, auth, onReady, onChat)
		}
		if ctx.Err() != nil {
			return
		}
		// 平台限制不是网络断线，不能按秒重复验证和查询房间。
		wait := delay
		var limit *Restriction
		if errors.As(err, &limit) {
			wait = cooldown
			cooldown = min(15*time.Minute, 2*cooldown)
			limit.RetryAfter = wait
		} else {
			delay = min(30*time.Second, 2*delay)
		}
		status("retrying", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func joinInfo(ctx context.Context, api live.Client, room int64, attempt int) (string, []byte, error) {
	return joinAs(ctx, api, room, attempt, 0, "")
}

func joinAs(ctx context.Context, api live.Client, room int64, attempt int, uid uint64, buvid string) (string, []byte, error) {
	info, err := api.RoomInfo(ctx, live.NewRoomInfoParams(ids.RoomID(room)))
	if err != nil {
		return "", nil, requestError("查询直播间", err)
	}
	if info.RoomID <= 0 {
		return "", nil, errors.New("无效的直播间号")
	}
	d, err := api.DanmuInfo(ctx, live.NewDanmuInfoParams(ids.RoomID(info.RoomID)))
	if err != nil {
		return "", nil, requestError("获取弹幕服务器", err)
	}
	if len(d.Hosts) == 0 || d.Token == "" {
		return "", nil, errors.New("未返回弹幕连接信息")
	}
	h := d.Hosts[attempt%len(d.Hosts)]
	url := fmt.Sprintf("wss://%s:%d/sub", h.Host, h.WSSPort)
	// WebSocket 只使用平台签发的房间连接信息，不转发账号 Cookie。
	join := map[string]any{"uid": uid, "roomid": info.RoomID, "protover": 3, "platform": "web", "type": 2, "key": d.Token}
	if buvid != "" {
		join["buvid"] = buvid
	}
	auth, err := json.Marshal(join)
	return url, auth, err
}

func listen(ctx context.Context, url string, auth []byte, ready func(), message func(chat)) error {
	dial, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(dial, url, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"https://live.bilibili.com"}}})
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(maxSize)
	if err = conn.Write(dial, websocket.MessageBinary, packet(opJoin, auth)); err != nil {
		return err
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	joined := false
	replies := make(chan struct{}, 1)
	handle := func(op uint32, body []byte) error {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		switch op {
		case opJoined:
			var ack struct{ Code *int }
			if json.Unmarshal(body, &ack) != nil || ack.Code == nil {
				return errors.New("弹幕服务器认证响应无效")
			}
			if *ack.Code != 0 {
				return fmt.Errorf("弹幕服务器拒绝连接（%d）", *ack.Code)
			}
			if !joined {
				joined = true
				go heartbeat(ctx, conn.Write, replies, stop)
				ready()
			}
		case opHeartbeatReply:
			if joined && len(body) >= 4 {
				select {
				case replies <- struct{}{}:
				default:
				}
			}
		case opEvent:
			if joined {
				if m, ok := parseChat(body); ok {
					message(m)
				}
			}
		}
		return nil
	}
	for {
		readCtx := ctx
		if !joined {
			readCtx = dial
		}
		_, data, err := conn.Read(readCtx)
		if err != nil {
			if cause := context.Cause(ctx); cause != nil {
				return cause
			}
			return err
		}
		if err = unpack(data, false, handle); err != nil {
			return err
		}
	}
}

func heartbeat(ctx context.Context, write func(context.Context, websocket.MessageType, []byte) error, replies <-chan struct{}, stop context.CancelCauseFunc) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		// 清掉前一轮的额外回复，普通推送也不能替代本轮心跳应答。
		select {
		case <-replies:
		default:
		}
		beat, cancel := context.WithTimeout(ctx, 8*time.Second)
		err := write(beat, websocket.MessageBinary, packet(opHeartbeat, nil))
		if err == nil {
			select {
			case <-replies:
			case <-beat.Done():
				err = fmt.Errorf("弹幕服务器心跳未响应：%w", beat.Err())
			}
		}
		cancel()
		if err != nil {
			stop(err)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type recentIDs struct {
	keys [2048]string
	next int
	seen map[string]bool
}

func (r *recentIDs) duplicate(key string) bool {
	if key == "" {
		return false
	}
	if r.seen[key] {
		return true
	}
	if r.seen == nil {
		r.seen = make(map[string]bool)
	}
	delete(r.seen, r.keys[r.next])
	r.keys[r.next] = key
	r.seen[key] = true
	r.next = (r.next + 1) % len(r.keys)
	return false
}

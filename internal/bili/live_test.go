package bili

import (
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Yuelioi/bpi-go/client"
	"github.com/coder/websocket"
)

// BILI_TEST_ROOM 为可选公开房间号；实际连入接收，只输出汇总计数。
func TestPublicRoom(t *testing.T) {
	if os.Getenv("BILI_TEST_ROOM") == "" {
		t.Skip("需要提供正在开播的 BILI_TEST_ROOM")
	}
	r, err := strconv.ParseInt(os.Getenv("BILI_TEST_ROOM"), 10, 64)
	if err != nil || r <= 0 {
		t.Fatal("房间号无效")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	var joined bool
	var messages, masked int
	Run(ctx, r, func(state string, err error) {
		if state == "live" {
			joined = true
			// 覆盖入房心跳与 30 秒后的下一次心跳，避免只验证入房瞬间。
			time.AfterFunc(40*time.Second, cancel)
		}
		if err != nil {
			t.Errorf("公开房连接中断：%T", err)
			cancel()
		}
	}, func(user, text string) {
		if !joined || text == "" {
			t.Fatal("未连接或收到空弹幕")
		}
		messages++
		if strings.Contains(user, "*") {
			masked++
		}
	})
	t.Logf("收到 %d 条弹幕，原始昵称含星号 %d 条", messages, masked)
	if messages == 0 {
		t.Fatal("未收到新弹幕")
	}
}

func TestReconnectAndDeduplicate(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var connected atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{"live.bilibili.com"}})
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.CloseNow()
		readOp := func(want uint32) bool {
			_, data, err := ws.Read(ctx)
			if err != nil || len(data) < headerSize || binary.BigEndian.Uint32(data[8:]) != want {
				t.Errorf("期望客户端发送操作 %d，收到 %x，错误 %v", want, data, err)
				return false
			}
			return true
		}
		if !readOp(opJoin) {
			return
		}
		if err := ws.Write(ctx, websocket.MessageBinary, packet(opJoined, []byte(`{"code":0}`))); err != nil {
			t.Error(err)
			return
		}
		if !readOp(opHeartbeat) {
			return
		}
		batch := packet(opHeartbeatReply, []byte{0, 0, 0, 1})
		batch = append(batch, packet(opEvent, []byte(event))...)
		if connected.Add(1) == 2 {
			// 同标识的重播只收一次；序号变化、正文不同和标识缺失都不能误删。
			for _, body := range []string{
				strings.Replace(event, ",11]", `,"11"]`, 1),
				strings.Replace(event, ",11]", ",12]", 1),
				strings.Replace(event, "点歌 测试", "碰撞", 1),
				`{"cmd":"DANMU_MSG","info":[[],"匿名"]}`,
				`{"cmd":"DANMU_MSG","info":[[],"匿名",null]}`,
				strings.Replace(event, "点歌 测试", "结束", 1),
			} {
				batch = append(batch, packet(opEvent, []byte(body))...)
			}
		}
		if err := ws.Write(ctx, websocket.MessageBinary, batch); err != nil {
			t.Error(err)
		}
	}))
	defer s.Close()
	var states []string
	var received []string
	run(ctx, func(context.Context, int) (string, []byte, error) {
		return "ws" + strings.TrimPrefix(s.URL, "http"), []byte(`{}`), nil
	}, func(state string, err error) {
		states = append(states, state)
		if (state == "retrying") != (err != nil) {
			t.Errorf("状态 %s 和错误 %v 不匹配", state, err)
		}
	}, func(uid uint64, user, text string) {
		if text == "匿名" && uid != 0 || text != "匿名" && uid != 12 {
			t.Errorf("错误的发送人 ID: %d", uid)
		}
		received = append(received, text)
		if text == "结束" {
			cancel()
		}
	})
	want := []string{"connecting", "live", "retrying", "connecting", "live"}
	wantChat := []string{"点歌 测试", "点歌 测试", "碰撞", "匿名", "匿名", "结束"}
	if !slices.Equal(received, wantChat) || ctx.Err() != context.Canceled || !slices.Equal(states, want) {
		t.Fatalf("收到 %v，状态 %v，退出原因 %v", received, states, ctx.Err())
	}
}

func TestHeartbeatReplyTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancelCause(t.Context())
		defer stop(nil)
		replies := make(chan struct{}, 1)
		start := time.Now()
		var beats []time.Duration
		go heartbeat(ctx, func(context.Context, websocket.MessageType, []byte) error {
			beats = append(beats, time.Since(start))
			if len(beats) == 1 {
				replies <- struct{}{}
			}
			return nil
		}, replies, stop)
		// 第一轮重复应答不能让第二轮未响应的连接继续存活。
		time.Sleep(time.Second)
		replies <- struct{}{}
		select {
		case <-ctx.Done():
			if !errors.Is(context.Cause(ctx), context.DeadlineExceeded) || time.Since(start) != 38*time.Second || !slices.Equal(beats, []time.Duration{0, 30 * time.Second}) {
				t.Fatalf("发送时间 %v，结束 %v，原因 %v", beats, time.Since(start), context.Cause(ctx))
			}
		case <-time.After(40 * time.Second):
			t.Fatal("未获应答仍在等待")
		}
	})
}

func TestRestrictedRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		start := time.Now()
		var attempts, waits []time.Duration
		run(ctx, func(_ context.Context, n int) (string, []byte, error) {
			attempts = append(attempts, time.Since(start))
			if n == 2 {
				cancel()
				return "", nil, ctx.Err()
			}
			return "", nil, requestError("获取弹幕服务器", &client.APIError{Code: -352, Message: "private response"})
		}, func(state string, err error) {
			if state != "retrying" {
				return
			}
			var limit *Restriction
			if !errors.As(err, &limit) || limit.Code != -352 || strings.Contains(err.Error(), "private") {
				t.Fatal("错误类型或脱敏异常")
			}
			waits = append(waits, limit.RetryAfter)
		}, func(uint64, string, string) {})
		if !slices.Equal(attempts, []time.Duration{0, time.Minute, 3 * time.Minute}) || !slices.Equal(waits, []time.Duration{time.Minute, 2 * time.Minute}) {
			t.Fatalf("尝试 %v，提示等待 %v", attempts, waits)
		}
	})
}

func TestLookupTimeoutAndRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		start := time.Now()
		var attempts []time.Duration
		run(ctx, func(lookup context.Context, n int) (string, []byte, error) {
			attempts = append(attempts, time.Since(start))
			switch n {
			case 0:
				return "", nil, errors.New("初始化失败")
			case 1:
				<-lookup.Done()
			default:
				cancel()
			}
			return "", nil, lookup.Err()
		}, func(string, error) {}, func(uint64, string, string) {})
		if !slices.Equal(attempts, []time.Duration{0, time.Second, 13 * time.Second}) {
			t.Fatalf("初始化失败及查询超时后的重试时间 %v", attempts)
		}
	})
}

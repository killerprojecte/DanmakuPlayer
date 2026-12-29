package bili

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// Opt-in smoke test of the same startup path as the controller. Never print
// response bodies, account identifiers, message contents or raw network errors.
func TestRestoredRoom(t *testing.T) {
	room, err := strconv.ParseInt(os.Getenv("BILI_RESTART_ROOM"), 10, 64)
	if err != nil || room <= 0 {
		t.Skip("需指定本人授权的 BILI_RESTART_ROOM")
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal("配置目录不可用")
	}
	var a Account
	if a.Restore(filepath.Join(dir, "DanmakuPlayer")) != nil {
		t.Fatal("授权恢复失败")
	}
	if !a.LoggedIn() {
		t.Fatal("没有保存的授权")
	}
	a.dir = "" // A verification run must not change the application's files.
	t.Log("restored; device initialized:", a.current().Buvid != "")
	for _, name := range []string{"cold", "reconnect"} {
		if !t.Run(name, func(t *testing.T) { checkRestoredRoom(t, &a, room) }) {
			return
		}
	}
}

func checkRestoredRoom(t *testing.T, a *Account, room int64) {
	ctx, cancel := context.WithTimeout(t.Context(), 65*time.Second)
	defer cancel()
	var joined bool
	a.Run(ctx, room, func(state string, err error) {
		if state == "live" {
			joined = true
			t.Log("joined")
			time.AfterFunc(40*time.Second, cancel)
			return
		}
		if err == nil {
			return
		}
		var limit *Restriction
		if errors.As(err, &limit) {
			t.Errorf("%v；重试间隔 %v；保留授权 %t", limit, limit.RetryAfter, a.LoggedIn())
			cancel()
			return
		}
		var stage string
		for _, prefix := range []string{"查询直播间", "获取弹幕服务器", "初始化 B 站设备", "B 站未返回有效的设备信息", "验证 B 站登录状态", "B 站未返回有效的登录身份", "B 站登录身份不一致", "未返回弹幕连接信息", "弹幕服务器拒绝连接", "弹幕服务器心跳未响应"} {
			if strings.HasPrefix(err.Error(), prefix) {
				stage = prefix
				break
			}
		}
		t.Errorf("state=%s stage=%s type=%T timeout=%t ws=%d", state, stage, err, errors.Is(err, context.DeadlineExceeded), websocket.CloseStatus(err))
		cancel()
	}, func(uint64, string, string) {})
	if !joined || !a.LoggedIn() || ctx.Err() != context.Canceled {
		t.Fatal("未完成登录态入房和心跳检查")
	}
}

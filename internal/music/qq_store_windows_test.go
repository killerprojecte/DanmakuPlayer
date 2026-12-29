package music

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestQQSessionDPAPI(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "应用目录")
	restore := func() *qqSource {
		t.Helper()
		q := NewQQ().(*qqSource)
		if err := q.Restore(dir); err != nil {
			t.Fatal(err)
		}
		return q
	}
	q := restore()
	if q.LoggedIn() {
		t.Fatal("空目录不应恢复任何账号")
	}
	if err := q.login(t.Context(), nil, renewableLogin()); err != nil {
		t.Fatal(err)
	}
	blob, err := os.ReadFile(filepath.Join(dir, sessionFile))
	if err != nil || bytes.Contains(blob, []byte("test-")) || bytes.Contains(blob, []byte("o00123")) {
		t.Fatal("未生成受保护的凭据文件")
	}
	data, err := sessionData(blob, false)
	if err != nil || !bytes.Contains(data, []byte("test-refresh")) || bytes.Contains(data, []byte("test-general")) || bytes.Contains(data, []byte("test-qr")) {
		t.Fatal("受保护内容缺少音乐续期授权或包含了通用会话")
	}
	q = restore()
	if !q.LoggedIn() || q.currentAccount().grant.RefreshKey != "test-key" {
		t.Fatal("重启未恢复授权")
	}
	q.client.Transport = qqTransport(func(*http.Request) (*http.Response, error) { return qqResponse(refreshed) })
	if err := q.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	q = restore()
	if q.currentAccount().grant.RefreshKey != "new-key" || q.currentAccount().grant.Cookies["qm_keyst"] != "test-new" {
		t.Fatal("重启未恢复轮换后的授权")
	}
	if err := q.Logout(); err != nil || restore().LoggedIn() {
		t.Fatal("注销后仍可恢复登录")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("注销后遗留凭据或临时文件")
	}
}

func TestQQSessionFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, sessionFile)
	if err := os.WriteFile(path, []byte(`{"Cookies":{"uin":"123","qm_keyst":"test"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	q := NewQQ().(*qqSource)
	if !errors.Is(q.Restore(dir), ErrSessionStore) || q.LoggedIn() {
		t.Fatal("明文文件不能被识别为有效授权")
	}
	if err := q.Logout(); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "occupied"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := q.login(t.Context(), nil, renewableLogin()); !errors.Is(err, ErrSessionStore) || !q.LoggedIn() {
		t.Fatal("写入失败时应提示用户并保留内存中的授权")
	}
	if !errors.Is(q.Logout(), ErrSessionStore) || q.LoggedIn() {
		t.Fatal("无法删除时应报告错误并清除内存中的授权")
	}
}

func TestQQRefreshCannotRestoreOldSession(t *testing.T) {
	for _, action := range []string{"logout", "replace", "expired"} {
		t.Run(action, func(t *testing.T) {
			dir := t.TempDir()
			q := NewQQ().(*qqSource)
			if q.Restore(dir) != nil || q.login(t.Context(), nil, renewableLogin()) != nil {
				t.Fatal("准备合成授权失败")
			}
			started, release := make(chan struct{}), make(chan struct{})
			q.client.Transport = qqTransport(func(*http.Request) (*http.Response, error) {
				close(started)
				<-release
				if action == "expired" {
					return qqResponse(`{"req":{"code":1000}}`)
				}
				return qqResponse(refreshed)
			})
			done := make(chan error, 1)
			go func() { done <- q.Refresh(t.Context()) }()
			<-started
			expected := context.Canceled
			switch action {
			case "logout":
				if err := q.Logout(); err != nil {
					t.Fatal(err)
				}
			case "replace":
				if err := q.login(t.Context(), nil, testLogin("456")); err != nil {
					t.Fatal(err)
				}
			case "expired":
				expected = ErrReLogin
			}
			close(release)
			if err := <-done; !errors.Is(err, expected) {
				t.Fatalf("续期返回错误类型有误：%v", err)
			}
			next := NewQQ().(*qqSource)
			if err := next.Restore(dir); err != nil {
				t.Fatal(err)
			}
			if action == "replace" {
				if !next.LoggedIn() || next.currentAccount().uin != "456" {
					t.Fatal("迟到的刷新覆盖了新账号")
				}
			} else if next.LoggedIn() || q.LoggedIn() {
				t.Fatal("注销或明确失效后仍可恢复授权")
			}
		})
	}
}

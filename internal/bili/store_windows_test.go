package bili

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestDeviceSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	var login Account
	if login.Restore(dir) != nil || login.replaceLocked(&grant{UID: 42, Session: "sample-only"}) != nil {
		t.Fatal("未能创建旧版授权")
	}
	requests := 0
	for i := 0; i < 2; i++ {
		var a Account
		if a.Restore(dir) != nil || !a.LoggedIn() || (a.current().Buvid != "") != (i == 1) {
			t.Fatal("设备信息未按预期恢复")
		}
		core := testCore(t, func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/x/web-interface/nav":
				if i == 1 {
					device, err := r.Cookie("buvid3")
					if err != nil || device.Value != "sample-device" {
						t.Fatal("重启后首次请求没有复用设备信息")
					}
				}
				return fixture(loggedIn), nil
			case "/x/web-frontend/getbuvid":
				requests++
				return fixture(`{"code":0,"data":{"buvid":"sample-device"}}`), nil
			}
			return nil, errors.New("意外请求")
		})
		s, err := a.authorize(t.Context(), core, func(state string, err error) { t.Fatalf("意外状态 %s", state) })
		if err != nil || s == nil || s.Buvid != "sample-device" || requests != 1 {
			t.Fatal("缺失设备信息应只初始化一次")
		}
	}
	blob, err := os.ReadFile(filepath.Join(dir, sessionFile))
	if err != nil || bytes.Contains(blob, []byte("sample-")) {
		t.Fatal("设备信息没有加密保存")
	}
}

func TestAccountDPAPI(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	var a Account
	if err := a.Restore(dir); err != nil || a.LoggedIn() {
		t.Fatal("新目录应为游客")
	}
	for _, marker := range []string{"sample-first-session", "sample-second-session"} {
		s := &grant{UID: 42, Session: marker}
		if err := a.replaceLocked(s); err != nil {
			t.Fatal(err)
		}
		blob, err := os.ReadFile(filepath.Join(dir, sessionFile))
		if err != nil || bytes.Contains(blob, []byte(marker)) {
			t.Fatal("文件缺失或明文泄露")
		}
		var restored Account
		if err := restored.Restore(dir); err != nil || !restored.LoggedIn() || *restored.current() != *s {
			t.Fatal("未恢复最新的授权")
		}
	}
	if err := a.Logout(); err != nil || a.LoggedIn() {
		t.Fatal("退出失败")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("退出后存在残留文件")
	}
	if err := os.WriteFile(filepath.Join(dir, sessionFile), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	var damaged Account
	if !errors.Is(damaged.Restore(dir), ErrSessionStore) || damaged.LoggedIn() {
		t.Fatal("不应接受损坏的授权文件")
	}
}

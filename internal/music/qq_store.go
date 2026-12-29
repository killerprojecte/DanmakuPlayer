package music

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	sessionFile    = "qq-music.dpapi"
	maxSessionSize = 64 << 10
)

var (
	ErrSessionStore  = errors.New("无法安全读取、保存或删除 QQ 音乐登录信息")
	ErrReLogin       = errors.New("请重新扫码授权 QQ 音乐")
	musicCookieNames = []string{"uin", "musicid", "qm_keyst", "qqmusic_key", "musickey", "login_type"}
)

// 续期所需字段与播放用 Cookie 分开。此结构只在 DPAPI 保护后写盘。
type qqGrant struct {
	Cookies                  map[string]string
	RefreshKey, RefreshToken string
	OpenID, AccessToken      string
	ExpiredAt                int64
	NextRefresh              time.Time
}

type qqAccount struct {
	uin, cookie string
	grant       qqGrant
	login       *byte // 同次登录续期不打断搜索与播放；重新扫码生成新标识。
}

func (a *qqAccount) sameLogin(other *qqAccount) bool {
	return a == other || (a != nil && other != nil && a.login == other.login)
}

func (g qqGrant) account() *qqAccount {
	uin := strings.TrimLeft(strings.TrimPrefix(g.Cookies["uin"], "o"), "0")
	if id, err := strconv.ParseUint(uin, 10, 64); err != nil || id == 0 || g.Cookies["qm_keyst"] == "" {
		return nil
	}
	var fields []string
	for _, name := range musicCookieNames {
		if value := g.Cookies[name]; value != "" {
			c := &http.Cookie{Name: name, Value: value}
			if c.Valid() != nil {
				return nil
			}
			fields = append(fields, c.String())
		}
	}
	if len(fields) != len(g.Cookies) {
		return nil
	}
	return &qqAccount{uin: uin, cookie: strings.Join(fields, "; "), grant: g, login: new(byte)}
}

// Restore 只在启动时启用一次，不会探测其他应用或其他目录的凭据。
func (q *qqSource) Restore(dir string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if dir == "" || q.storeDir != "" || q.account != nil || q.stopLogin != nil {
		return ErrSessionStore
	}
	path, err := filepath.Abs(dir)
	if err != nil {
		return ErrSessionStore
	}
	q.storeDir = path
	root, err := os.OpenRoot(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return ErrSessionStore
	}
	defer root.Close()
	file, err := root.Open(sessionFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return ErrSessionStore
	}
	defer file.Close()
	blob, err := io.ReadAll(io.LimitReader(file, maxSessionSize+1))
	if err != nil {
		return ErrSessionStore
	}
	data, err := sessionData(blob, false)
	if err != nil {
		return ErrSessionStore
	}
	defer clear(data)
	var grant qqGrant
	if json.Unmarshal(data, &grant) != nil {
		return ErrSessionStore
	}
	q.account = grant.account()
	if q.account == nil {
		return ErrSessionStore
	}
	q.wakeMaintenanceLocked()
	return nil
}

// 持锁串行提交登录、续期和注销，避免慢写入覆盖较新的登录状态。
func (q *qqSource) replaceAccountLocked(account *qqAccount) error {
	if q.refreshing != nil {
		q.refreshing.cancel()
		q.refreshing = nil
	}
	q.account = account
	q.wakeMaintenanceLocked()
	if q.storeDir == "" {
		return nil
	}
	if account != nil && os.MkdirAll(q.storeDir, 0700) != nil {
		return ErrSessionStore
	}
	root, err := os.OpenRoot(q.storeDir)
	if account == nil && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return ErrSessionStore
	}
	defer root.Close()
	if account == nil {
		if err := root.Remove(sessionFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			return ErrSessionStore
		}
		return nil
	}
	if err := saveGrant(root, account.grant); err != nil {
		// 保留本次进程内的授权，但不能在重启时回退到旧账号。
		_ = root.Remove(sessionFile)
		return ErrSessionStore
	}
	return nil
}

func saveGrant(root *os.Root, grant qqGrant) error {
	data, err := json.Marshal(grant)
	if err != nil {
		return err
	}
	defer clear(data)
	blob, err := sessionData(data, true)
	if err != nil || len(blob) > maxSessionSize {
		return ErrSessionStore
	}
	tmp := sessionFile + "." + rand.Text()
	file, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	if _, err = file.Write(blob); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return root.Rename(tmp, sessionFile)
}

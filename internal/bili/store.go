package bili

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

const (
	sessionFile    = "bilibili.session"
	maxSessionSize = 64 << 10
)

var ErrSessionStore = errors.New("无法安全读取、保存或删除 B 站登录信息")

// Restore 在启动时调用一次。只读取本应用保存的授权，连接时再向平台验证。
func (a *Account) Restore(dir string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if dir == "" || a.dir != "" || a.session != nil || a.stopLogin != nil {
		return ErrSessionStore
	}
	path, err := filepath.Abs(dir)
	if err != nil {
		return ErrSessionStore
	}
	a.dir = path
	root, err := os.OpenRoot(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return ErrSessionStore
	}
	defer root.Close()
	a.session, err = readGrant(root)
	return err
}

func readGrant(root *os.Root) (*grant, error) {
	f, err := root.Open(sessionFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrSessionStore
	}
	defer f.Close()
	blob, err := io.ReadAll(io.LimitReader(f, maxSessionSize+1))
	if err != nil {
		return nil, ErrSessionStore
	}
	data, err := sessionData(blob, false)
	if err != nil {
		return nil, ErrSessionStore
	}
	defer clear(data)
	var s grant
	if json.Unmarshal(data, &s) != nil || !s.valid() {
		return nil, ErrSessionStore
	}
	return &s, nil
}

// 只更新当前授权，不还原已退出的账号；写入失败保留原授权文件。
func (a *Account) saveDeviceLocked(old, next *grant) bool {
	root, err := os.OpenRoot(a.dir)
	if err != nil {
		return false
	}
	defer root.Close()
	saved, err := readGrant(root)
	return err == nil && saved != nil && *saved == *old && saveGrant(root, next) == nil
}

// 持锁串行提交：保存失败仍允许本次进程使用新授权，不能在重启后还原旧账号。
func (a *Account) replaceLocked(s *grant) error {
	a.session = s
	if a.dir == "" {
		return nil
	}
	if s != nil && os.MkdirAll(a.dir, 0700) != nil {
		return ErrSessionStore
	}
	root, err := os.OpenRoot(a.dir)
	if s == nil && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return ErrSessionStore
	}
	defer root.Close()
	if s == nil {
		if err := root.Remove(sessionFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			return ErrSessionStore
		}
		return nil
	}
	if err := saveGrant(root, s); err != nil {
		_ = root.Remove(sessionFile)
		return ErrSessionStore
	}
	return nil
}

func saveGrant(root *os.Root, s *grant) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	defer clear(data)
	blob, err := sessionData(data, true)
	if err != nil || len(blob) > maxSessionSize {
		return ErrSessionStore
	}
	tmp := sessionFile + "." + rand.Text()
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	if _, err = f.Write(blob); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return root.Rename(tmp, sessionFile)
}

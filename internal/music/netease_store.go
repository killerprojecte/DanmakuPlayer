package music

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const neteaseSessionFile = "netease-music.dpapi"

var (
	ErrNeteaseSessionStore = errors.New("无法安全读取、保存或删除网易云音乐登录信息")
	neteaseCookieNames     = []string{"MUSIC_U", "__csrf", "NMTID"}
)

type neteaseGrant struct {
	Cookies map[string]string
}

type neteaseAccount struct {
	cookie string
	grant  neteaseGrant
}

func (g neteaseGrant) account() *neteaseAccount {
	if strings.TrimSpace(g.Cookies["MUSIC_U"]) == "" {
		return nil
	}
	fields := make([]string, 0, len(neteaseCookieNames))
	for _, name := range neteaseCookieNames {
		if value := strings.TrimSpace(g.Cookies[name]); value != "" {
			c := &http.Cookie{Name: name, Value: value}
			if c.Valid() != nil {
				return nil
			}
			fields = append(fields, c.String())
		}
	}
	if len(fields) == 0 || len(fields) != len(g.Cookies) {
		return nil
	}
	return &neteaseAccount{cookie: strings.Join(fields, "; "), grant: g}
}

func parseNeteaseCookies(raw string, header http.Header, extra ...*http.Cookie) map[string]string {
	out := make(map[string]string)
	allowed := map[string]bool{
		"MUSIC_U": true,
		"__csrf":  true,
		"NMTID":   true,
	}
	clean := func(v string) string {
		return strings.Trim(strings.TrimSpace(v), "\"")
	}
	for _, part := range strings.Split(raw, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), clean(v)
		if allowed[k] && v != "" {
			out[k] = v
		}
	}
	if header != nil {
		resp := &http.Response{Header: header}
		for _, c := range resp.Cookies() {
			if allowed[c.Name] && clean(c.Value) != "" {
				out[c.Name] = clean(c.Value)
			}
		}
	}
	for _, c := range extra {
		if c != nil && allowed[c.Name] && clean(c.Value) != "" {
			out[c.Name] = clean(c.Value)
		}
	}
	return out
}

func (n *neteaseSource) Restore(dir string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if dir == "" || n.storeDir != "" || n.account != nil || n.stopLogin != nil {
		return ErrNeteaseSessionStore
	}
	path, err := filepath.Abs(dir)
	if err != nil {
		return ErrNeteaseSessionStore
	}
	n.storeDir = path
	root, err := os.OpenRoot(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return ErrNeteaseSessionStore
	}
	defer root.Close()
	file, err := root.Open(neteaseSessionFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return ErrNeteaseSessionStore
	}
	defer file.Close()
	blob, err := io.ReadAll(io.LimitReader(file, maxSessionSize+1))
	if err != nil {
		return ErrNeteaseSessionStore
	}
	data, err := sessionData(blob, false)
	if err != nil {
		return ErrNeteaseSessionStore
	}
	defer clear(data)
	var grant neteaseGrant
	if json.Unmarshal(data, &grant) != nil {
		return ErrNeteaseSessionStore
	}
	n.account = grant.account()
	if n.account == nil {
		return ErrNeteaseSessionStore
	}
	return nil
}

func (n *neteaseSource) replaceAccountLocked(account *neteaseAccount) error {
	n.account = account
	if n.storeDir == "" {
		return nil
	}
	if account != nil && os.MkdirAll(n.storeDir, 0700) != nil {
		return ErrNeteaseSessionStore
	}
	root, err := os.OpenRoot(n.storeDir)
	if account == nil && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return ErrNeteaseSessionStore
	}
	defer root.Close()
	if account == nil {
		if err := root.Remove(neteaseSessionFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			return ErrNeteaseSessionStore
		}
		return nil
	}
	if err := saveNeteaseGrant(root, account.grant); err != nil {
		_ = root.Remove(neteaseSessionFile)
		return ErrNeteaseSessionStore
	}
	return nil
}

func saveNeteaseGrant(root *os.Root, grant neteaseGrant) error {
	data, err := json.Marshal(grant)
	if err != nil {
		return err
	}
	defer clear(data)
	blob, err := sessionData(data, true)
	if err != nil || len(blob) > maxSessionSize {
		return ErrNeteaseSessionStore
	}
	tmp := neteaseSessionFile + "." + rand.Text()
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
	return root.Rename(tmp, neteaseSessionFile)
}

package main

import (
	"context"
	"errors"
	"image"

	"danmakuplayer/internal/bili"
	"danmakuplayer/internal/music"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
)

// The code and its presentation never enter the shared broadcast frame.
type accountView struct {
	open                         bool
	isBili                       bool
	biliAction                   widget.Clickable
	action, refresh, back, renew widget.Clickable
	cancel                       context.CancelFunc
	updates                      chan loginEvent
	status                       string
	code                         paint.ImageOp
}
type loginEvent struct {
	key   string
	image image.Image
}

func (a *accountView) stop() {
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	a.updates = nil
	a.code = paint.ImageOp{}
	a.open = false
	a.isBili = false
}
func (a *accountView) start(s *studio, isBili bool) {
	a.stop()
	a.isBili = isBili
	ctx, cancel := context.WithCancel(s.ctx)
	updates := make(chan loginEvent, 4)
	a.open = true
	a.cancel = cancel
	a.updates = updates
	a.status = "qqLoading"
	send := func(key string, img image.Image) {
		select {
		case <-ctx.Done():
			return
		case updates <- loginEvent{key, img}:
		}
		s.mu.Lock()
		win := s.controller
		s.mu.Unlock()
		if win != nil {
			win.Invalidate()
		}
	}
	go func() {
		expired := false
		login := s.qq.Login
		if isBili {
			login = s.bili.Login
		}
		err := login(ctx, func(state string, img image.Image) {
			switch state {
			case "waiting":
				send("qqWaiting", img)
			case "scanned":
				send("qqScanned", nil)
			case "expired":
				expired = true
				send("qqExpired", nil)
			}
		})
		if isBili {
			if err == nil {
				s.chatAccountChanged("")
				send("biliSuccess", nil)
			} else if errors.Is(err, bili.ErrSessionStore) && s.bili.LoggedIn() {
				s.chatAccountChanged("qqNotSaved")
				send("qqNotSaved", nil)
			} else if !expired && ctx.Err() == nil {
				send("qqError", nil)
			}
			return
		}
		if err == nil || errors.Is(err, music.ErrSessionStore) {
			s.player.AccountChanged(s.qq.ID())
			s.sessionResult(err)
		}
		if ctx.Err() != nil || expired {
			return
		}
		if errors.Is(err, music.ErrSessionStore) && s.qq.LoggedIn() {
			send("qqNotSaved", nil)
			return
		}
		if err != nil {
			send("qqError", nil)
			return
		}
		send("qqSuccess", nil)
	}()
}
func (v *view) biliRow(g C, f frame, w int) {
	logged := v.s.bili.LoggedIn()
	key, hint := "qqLogin", "biliGuest"
	bg, fg := v.pale, v.purple
	if logged {
		key, hint = "qqLogout", "biliLoggedIn"
		bg, fg = v.paper, v.red
	}
	if f.biliMessage != "" {
		hint = f.biliMessage
	}
	v.text(g, 47, 363, w-212, 24, 13, v.muted, false, f.t(hint))
	if v.button(g, &v.account.biliAction, w-141, 343, 95, 38, 10, bg, fg, "", f.t(key), f.t(key), true) {
		if logged {
			v.account.isBili = true
			v.account.open = true
			v.account.status = "qqLogout"
		} else {
			v.account.start(v.s, true)
		}
	}
}
func (v *view) accountRow(g C, f frame, w int) {
	key, hint := "qqLogin", "sourceHint"
	bg, fg := v.pale, v.purple
	logged := v.s.qq.LoggedIn()
	if logged {
		key, hint = "qqLogout", "qqLoggedIn"
		bg, fg = v.paper, v.red
	}
	if f.sessionMessage != "" {
		hint = f.sessionMessage
	}
	v.text(g, 47, 431, w-386, 24, 13, v.muted, false, f.t(hint))
	v.text(g, w-331, 411, 87, 38, 15, v.navy, true, f.t("qq"))
	if logged {
		label := "qqRenew"
		if f.refreshing {
			label = "qqRenewing"
		} else if hint == "qqAuthExpired" {
			label = "qqRescan"
		}
		if v.button(g, &v.account.renew, w-248, 411, 99, 38, 10, v.pale, v.purple, "", f.t(label), f.t(label), !f.refreshing) {
			if label == "qqRescan" {
				v.account.start(v.s, false)
			} else {
				v.s.renew()
			}
		}
	}
	if v.button(g, &v.account.action, w-141, 411, 95, 38, 10, bg, fg, "", f.t(key), f.t(key), true) {
		if logged {
			v.account.open = true
			v.account.status = "qqLogout"
		} else {
			v.account.start(v.s, false)
		}
	}
}
func (v *view) loginPanel(g C, f frame) {
	a := &v.account
	for len(a.updates) > 0 {
		e := <-a.updates
		a.status = e.key
		a.code = paint.ImageOp{}
		if e.image != nil {
			a.code = paint.NewImageOp(e.image)
			a.code.Filter = paint.FilterNearest
		}
	}
	w, h := size(g)
	x := w / 2
	y := (h-72-430)/2 + 72
	box(g, x-240, y, 480, 430, 20, v.panel)
	title, logout, hint, privacy := "qqTitle", "qqLogout", "qqSignOutHint", "qqPrivacy"
	if a.isBili {
		title, logout, hint, privacy = "biliTitle", "biliLogout", "biliSignOutHint", "biliPrivacy"
	}
	if a.status == "qqLogout" {
		title = logout
	}
	v.center(g, x-200, y+20, 400, 38, 23, v.navy, true, f.t(title))
	back := "cancel"
	if a.status == "biliSuccess" || a.status == "qqSuccess" || a.status == "qqNotSaved" {
		back = "qqReturn"
	}
	if v.button(g, &a.back, w-142, 17, 118, 38, 10, v.paper, v.navy, "", f.t(back), f.t(back), true) {
		a.stop()
		return
	}
	switch a.status {
	case "qqLogout":
		v.icon(g, x-36, y+95, 72, v.purple, "album")
		v.center(g, x-218, y+197, 436, 36, 14, v.navy, false, f.t(hint))
		if v.button(g, &a.refresh, x-75, y+280, 150, 42, 11, v.red, v.panel, "", f.t(logout), f.t(logout), true) {
			if a.isBili {
				msg := ""
				if err := v.s.bili.Logout(); err != nil {
					msg = "biliStoreError"
				}
				v.s.chatAccountChanged(msg)
			} else {
				err := v.s.player.Logout(v.s.qq)
				v.s.sessionResult(err)
			}
			a.stop()
		}
		return
	case "biliSuccess", "qqSuccess", "qqNotSaved", "qqScanned":
		v.icon(g, x-38, y+112, 76, v.green, "album")
		v.center(g, x-215, y+211, 430, 34, 17, v.green, true, f.t(a.status))
		if a.status != "qqScanned" && v.button(g, &a.refresh, x-75, y+285, 150, 42, 11, v.purple, v.panel, "", f.t("qqReturn"), f.t("qqReturn"), true) {
			a.stop()
		}
	case "qqLoading":
		v.center(g, x-190, y+176, 380, 40, 16, v.muted, false, f.t(a.status))
	default:
		if a.status == "qqWaiting" {
			box(g, x-112, y+64, 224, 224, 15, v.subtle)
			box(g, x-111, y+65, 222, 222, 14, white)
			at(g, x-100, y+76, 200, 200, func(g C) { widget.Image{Src: a.code, Fit: widget.Contain, Position: layout.Center}.Layout(g) })
		} else {
			v.icon(g, x-32, y+146, 64, v.muted, "album")
		}
		status := a.status
		if a.isBili && status == "qqWaiting" {
			status = "biliWaiting"
		}
		v.center(g, x-200, y+292, 400, 31, 16, v.navy, true, f.t(status))
		if v.button(g, &a.refresh, x-75, y+332, 150, 38, 10, v.pale, v.purple, "", f.t("qqRefresh"), f.t("qqRefresh"), true) {
			a.start(v.s, a.isBili)
		}
	}
	v.center(g, x-230, y+383, 460, 28, 13, v.muted, false, f.t(privacy))
}

func (s *studio) renew() {
	s.mu.Lock()
	if s.refreshing {
		s.mu.Unlock()
		return
	}
	s.refreshing = true
	epoch := s.accountEpoch
	s.mu.Unlock()
	s.refresh()
	go func() {
		err := s.qq.Refresh(s.ctx)
		s.refreshResult(err, true, epoch)
	}()
}

// A completed scan or logout supersedes pending manual refresh messages.
func (s *studio) sessionResult(err error) {
	key := sessionHint(err, false, s.qq.LoggedIn())
	s.mu.Lock()
	s.accountEpoch++
	s.refreshing = false
	s.sessionMessage = key
	s.mu.Unlock()
	s.refresh()
}

func (s *studio) refreshResult(err error, manual bool, epoch uint64) {
	logged := s.qq.LoggedIn()
	s.mu.Lock()
	if manual && epoch != s.accountEpoch {
		s.mu.Unlock()
		return
	}
	if manual {
		s.refreshing = false
	}
	expired := errors.Is(err, music.ErrReLogin) && !logged
	if !errors.Is(err, context.Canceled) && (logged || expired) {
		s.sessionMessage = sessionHint(err, manual, logged)
	}
	s.mu.Unlock()
	if expired {
		s.player.AccountChanged(s.qq.ID())
	}
	s.refresh()
}

func sessionHint(err error, manual, logged bool) string {
	switch {
	case errors.Is(err, music.ErrSessionStore):
		if logged {
			return "qqNotSaved"
		}
		return "qqStoreError"
	case errors.Is(err, music.ErrReLogin):
		return "qqAuthExpired"
	case err != nil:
		return "qqRenewError"
	case manual:
		return "qqRenewed"
	default:
		return ""
	}
}

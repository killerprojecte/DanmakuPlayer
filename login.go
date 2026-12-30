package main

import (
	"context"
	"errors"
	"image"

	"danmakuplayer/internal/bili"
	"danmakuplayer/internal/music"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
)

type loginTarget int

const (
	loginQQ loginTarget = iota
	loginBili
	loginNetease
)

type sourceRowUI struct {
	up, down        widget.Clickable
	toggle, quality widget.Clickable
	action, renew   widget.Clickable
}

// The code and its presentation never enter the shared broadcast frame.
type accountView struct {
	open           bool
	target         loginTarget
	biliAction     widget.Clickable
	refresh, back  widget.Clickable
	sourceRows     map[string]*sourceRowUI
	cancel         context.CancelFunc
	updates        chan loginEvent
	status, detail string
	code           paint.ImageOp
}

func (a *accountView) row(id string) *sourceRowUI {
	if a.sourceRows == nil {
		a.sourceRows = make(map[string]*sourceRowUI)
	}
	r := a.sourceRows[id]
	if r == nil {
		r = &sourceRowUI{}
		a.sourceRows[id] = r
	}
	return r
}

type loginEvent struct {
	key    string
	detail string
	image  image.Image
}

func (a *accountView) stop() {
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	a.updates = nil
	a.code = paint.ImageOp{}
	a.detail = ""
	a.open = false
	a.target = loginQQ
}

func (a *accountView) start(s *studio, target loginTarget) {
	a.stop()
	a.target = target
	ctx, cancel := context.WithCancel(s.ctx)
	updates := make(chan loginEvent, 4)
	a.open = true
	a.cancel = cancel
	a.updates = updates
	a.status = "qqLoading"
	a.detail = ""
	send := func(key string, img image.Image) {
		select {
		case <-ctx.Done():
			return
		case updates <- loginEvent{key: key, image: img}:
		}
		s.mu.Lock()
		win := s.controller
		s.mu.Unlock()
		if win != nil {
			win.Invalidate()
		}
	}
	sendErr := func(detail string) {
		select {
		case <-ctx.Done():
			return
		case updates <- loginEvent{key: "qqError", detail: detail}:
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
		var login func(context.Context, func(string, image.Image)) error
		switch target {
		case loginBili:
			login = s.bili.Login
		case loginNetease:
			if s.netease == nil {
				send("qqError", nil)
				return
			}
			login = s.netease.Login
		default:
			login = s.qq.Login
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
		switch target {
		case loginBili:
			if err == nil {
				s.chatAccountChanged("")
				send("biliSuccess", nil)
			} else if errors.Is(err, bili.ErrSessionStore) && s.bili.LoggedIn() {
				s.chatAccountChanged("qqNotSaved")
				send("qqNotSaved", nil)
			} else if !expired && ctx.Err() == nil {
				send("qqError", nil)
			}
		case loginNetease:
			if err == nil || errors.Is(err, music.ErrNeteaseSessionStore) {
				s.player.AccountChanged(s.netease.ID())
				s.neteaseSessionResult(err)
			}
			if ctx.Err() != nil || expired {
				return
			}
			if errors.Is(err, music.ErrNeteaseSessionStore) && s.netease.LoggedIn() {
				send("qqNotSaved", nil)
				return
			}
			if err != nil {
				sendErr(err.Error())
				return
			}
			send("neteaseSuccess", nil)
		default:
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
		}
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
			v.account.target = loginBili
			v.account.open = true
			v.account.status = "qqLogout"
		} else {
			v.account.start(v.s, loginBili)
		}
	}
}

// drawSourceBadge renders the embedded official app icon with rounded corners.
func (v *view) drawSourceBadge(g C, x, y, n int, id string) {
	r := max(6, n/4)
	if iconOp, ok := sourceIconOp(id); ok {
		at(g, x, y, n, n, func(g C) {
			defer clip.UniformRRect(image.Rectangle{Max: g.Constraints.Max}, px(g, r)).Push(g.Ops).Pop()
			widget.Image{Src: iconOp, Fit: widget.Cover, Position: layout.Center}.Layout(g)
		})
		return
	}
	box(g, x, y, n, n, r, v.purple)
	pad := max(4, n/5)
	v.icon(g, x+pad, y+pad, n-2*pad, white, "musicNote")
}

func (v *view) toggleSwitch(g C, b *widget.Clickable, x, y int, on, interactable bool) bool {
	clicked := false
	at(g, x, y, 42, 24, func(g C) {
		if !interactable {
			g = g.Disabled()
		}
		if b.Clicked(g) && interactable {
			clicked = true
			g.Execute(op.InvalidateCmd{})
		}
		b.Layout(g, func(g C) D {
			if interactable {
				pointer.CursorPointer.Add(g.Ops)
			}
			c, knob := rgb(0xb9bbce), 3
			if on {
				c, knob = v.purple, 21
			}
			if !interactable {
				c.A = 140
			}
			box(g, 0, 0, 42, 24, 12, c)
			box(g, knob, 3, 18, 18, 9, white)
			return D{Size: g.Constraints.Max}
		})
	})
	return clicked
}

func (v *view) accountRow(g C, f frame, w int) {
	v.text(g, 134, 405, w-184, 22, 12, v.muted, false, f.t("sourceHint"))
	enabledCount := 0
	for _, id := range f.SourceOrder {
		if f.sourceEnabled(id) {
			enabledCount++
		}
	}

	const listTop = 434
	const rowH = 52
	for i, id := range f.SourceOrder {
		ui := v.account.row(id)
		ry := listTop + i*rowH
		if i > 0 {
			box(g, 46, ry, w-92, 1, 0, v.subtle)
		}

		// Priority reorder controls (up / down icon buttons)
		canUp := i > 0
		canDown := i < len(f.SourceOrder)-1
		if v.button(g, &ui.up, 47, ry+5, 22, 20, 5, v.paper, v.navy, "up", "", f.t("sourceUp"), canUp) {
			f.moveSource(id, -1)
			v.s.configure(f.settings, true)
		}
		if v.button(g, &ui.down, 47, ry+27, 22, 20, 5, v.paper, v.navy, "down", "", f.t("sourceDown"), canDown) {
			f.moveSource(id, 1)
			v.s.configure(f.settings, true)
		}

		// Provider brand icon
		v.drawSourceBadge(g, 76, ry+11, 30, id)

		// Provider name & status line
		var nameKey, hintKey string
		var logged bool
		var target loginTarget
		var showRenew bool
		switch id {
		case music.SourceIDQQ:
			nameKey = "qq"
			logged = v.s.qq.LoggedIn()
			target = loginQQ
			hintKey = "qqGuestHint"
			if logged {
				hintKey = "qqLoggedIn"
				showRenew = true
			}
			if f.sessionMessage != "" {
				hintKey = f.sessionMessage
			}
		case music.SourceIDNetease:
			nameKey = "netease"
			logged = v.s.netease != nil && v.s.netease.LoggedIn()
			target = loginNetease
			hintKey = "neteaseGuestHint"
			if logged {
				hintKey = "neteaseLoggedIn"
			}
			if f.neteaseMessage != "" {
				hintKey = f.neteaseMessage
			}
		}

		enabled := f.sourceEnabled(id)
		nameColor := v.navy
		if !enabled {
			nameColor = v.muted
		}
		v.text(g, 114, ry+6, w-490, 21, 14, nameColor, true, f.t(nameKey))
		v.text(g, 114, ry+26, w-490, 19, 11, v.muted, false, f.t(hintKey))

		// Right-side controls: [Refresh?] [Login/Logout] [Per-source Quality] [Toggle]
		toggleX := w - 88
		canToggle := !enabled || enabledCount > 1
		if v.toggleSwitch(g, &ui.toggle, toggleX, ry+14, enabled, canToggle) {
			f.setSourceEnabled(id, !enabled)
			v.s.configure(f.settings, true)
		}

		q := f.sourceQuality(id)
		qLabel := "qualityLosslessShort"
		qBG, qFG := v.pale, v.purple
		if q == music.QualityStandard {
			qLabel = "qualityStandardShort"
			qBG, qFG = v.paper, v.navy
		}
		qX := toggleX - 90
		if v.button(g, &ui.quality, qX, ry+11, 80, 30, 8, qBG, qFG, "", f.t(qLabel), f.t("quality"), true) {
			next := music.QualityStandard
			if q == music.QualityStandard {
				next = music.QualityLossless
			}
			f.setSourceQuality(id, next)
			v.s.configure(f.settings, true)
		}

		accKey := "qqLogin"
		accBG, accFG := v.pale, v.purple
		if logged {
			accKey = "qqLogout"
			accBG, accFG = v.paper, v.red
		}
		accX := qX - 94
		if v.button(g, &ui.action, accX, ry+11, 86, 30, 8, accBG, accFG, "", f.t(accKey), f.t(accKey), true) {
			if logged {
				v.account.target = target
				v.account.open = true
				v.account.status = "qqLogout"
			} else {
				v.account.start(v.s, target)
			}
		}

		if showRenew {
			rLabel := "qqRenew"
			if f.refreshing {
				rLabel = "qqRenewing"
			} else if f.sessionMessage == "qqAuthExpired" {
				rLabel = "qqRescan"
			}
			if v.button(g, &ui.renew, accX-80, ry+11, 72, 30, 8, v.paper, v.purple, "", f.t(rLabel), f.t(rLabel), !f.refreshing) {
				if rLabel == "qqRescan" {
					v.account.start(v.s, loginQQ)
				} else {
					v.s.renew()
				}
			}
		}
	}
}

func (v *view) loginPanel(g C, f frame) {
	a := &v.account
	for len(a.updates) > 0 {
		e := <-a.updates
		a.status = e.key
		a.detail = e.detail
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
	switch a.target {
	case loginBili:
		title, logout, hint, privacy = "biliTitle", "biliLogout", "biliSignOutHint", "biliPrivacy"
	case loginNetease:
		title, logout, hint, privacy = "neteaseTitle", "qqLogout", "neteaseSignOutHint", "qqPrivacy"
	}
	if a.status == "qqLogout" {
		title = logout
	}
	v.center(g, x-200, y+20, 400, 38, 23, v.navy, true, f.t(title))
	back := "cancel"
	if a.status == "biliSuccess" || a.status == "qqSuccess" || a.status == "neteaseSuccess" || a.status == "qqNotSaved" {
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
			switch a.target {
			case loginBili:
				msg := ""
				if err := v.s.bili.Logout(); err != nil {
					msg = "biliStoreError"
				}
				v.s.chatAccountChanged(msg)
			case loginNetease:
				if v.s.netease != nil {
					err := v.s.player.Logout(v.s.netease)
					v.s.neteaseSessionResult(err)
				}
			default:
				err := v.s.player.Logout(v.s.qq)
				v.s.sessionResult(err)
			}
			a.stop()
		}
		return
	case "biliSuccess", "qqSuccess", "neteaseSuccess", "qqNotSaved", "qqScanned":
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
		if status == "qqWaiting" {
			switch a.target {
			case loginBili:
				status = "biliWaiting"
			case loginNetease:
				status = "neteaseWaiting"
			}
		}
		statusText := f.t(status)
		if status == "qqError" && a.detail != "" {
			statusText = a.detail
		}
		v.center(g, x-220, y+290, 440, 52, 14, v.navy, true, statusText)
		if v.button(g, &a.refresh, x-75, y+332, 150, 38, 10, v.pale, v.purple, "", f.t("qqRefresh"), f.t("qqRefresh"), true) {
			a.start(v.s, a.target)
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

func (s *studio) neteaseSessionResult(err error) {
	logged := s.netease != nil && s.netease.LoggedIn()
	key := ""
	if errors.Is(err, music.ErrNeteaseSessionStore) {
		if logged {
			key = "qqNotSaved"
		} else {
			key = "qqStoreError"
		}
	} else if err != nil {
		key = "qqRenewError"
	}
	s.mu.Lock()
	s.neteaseMessage = key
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

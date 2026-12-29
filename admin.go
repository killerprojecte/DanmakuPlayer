package main

import (
	"fmt"
	"image"
	"slices"
	"strings"
	"time"

	"danmakuplayer/internal/music"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

func (v *view) manage(g C, f frame) {
	w, h := size(g)
	paint.Fill(g.Ops, v.paper)
	box(g, 0, 0, w, 72, 0, v.panel)
	gradient(g, 24, 17, 38, 38, 12, purple, rgb(0x9676f5))
	bars(g, 32, 24, white)
	v.text(g, 73, 13, 166, 44, 18, v.navy, true, f.t("brand"))
	if v.editor.open {
		v.text(g, 232, 17, 130, 38, 14, v.muted, false, f.t("styleEditor"))
	} else if w >= 840 {
		v.text(g, 232, 17, 80, 38, 14, v.muted, false, f.t("subtitle"))
	}
	if v.editor.open {
		v.editStyles(g, f)
	} else if v.account.open {
		v.loginPanel(g, f)
	} else if v.settingsOpen {
		v.preferences(g, f)
	} else {
		v.header(g, f)
		at(g, 24, 92, w-48, 174, func(g C) { v.console(g, f) })
		at(g, 24, 284, w-48, h-366, func(g C) { v.requests(g, f) })
		v.outputs(g, f)
	}
	if f.warning != "" {
		box(g, w/2-186, 74, 372, 42, 12, v.navy)
		v.center(g, w/2-180, 74, 360, 42, 14, v.panel, true, f.t(f.warning))
		v.s.mu.Lock()
		until := v.s.until
		v.s.mu.Unlock()
		g.Execute(op.InvalidateCmd{At: until})
	}
}
func (v *view) header(g C, f frame) {
	w, _ := size(g)
	c := v.muted
	label := "disconnect"
	switch f.connection {
	case "offline":
		label = "connect"
	case "live", "polling":
		c = v.green
	case "retrying":
		c = v.red
	default:
		c = v.purple
	}
	box(g, w-518, 33, 7, 7, 4, c)
	if f.connection == "offline" {
		v.text(g, w-504, 16, 151, 40, 13, c, false, f.t(f.connection))
	} else if f.connection == "retrying" && !f.chat.retryAt.IsZero() {
		v.text(g, w-504, 12, 151, 24, 13, c, false, f.t("chatLimited", f.chat.limitCode))
		v.text(g, w-504, 36, 151, 22, 12, v.muted, false, f.t("chatRetryAt", f.chat.retryAt.Format("15:04:05")))
	} else {
		status := f.t(f.connection)
		if f.chat.retries > 0 {
			status = f.t("chatRetryCount", status, f.chat.retries)
		}
		v.text(g, w-504, 12, 151, 24, 13, c, false, status)
		v.text(g, w-504, 36, 151, 22, 12, v.muted, false, f.t("chatCounts", f.chat.received, f.chat.commands))
	}
	v.room.ReadOnly = f.connection != "offline"
	submit := v.field(g, &v.room, w-350, 17, 153, 38, f.t("room"))
	bg, fg := v.purple, v.panel
	if v.room.ReadOnly {
		bg, fg = v.paper, v.navy
	}
	if v.button(g, &v.connect, w-189, 17, 112, 38, 10, bg, fg, "", f.t(label), f.t(label), true) || submit && !v.room.ReadOnly {
		v.s.connect(v.room.Text())
	}
	if v.button(g, &v.settings, w-62, 17, 38, 38, 10, v.paper, v.muted, "settings", "", f.t("settings"), true) {
		v.settingsOpen = true
		v.s.refresh()
	}
}
func (v *view) console(g C, f frame) {
	w, h := size(g)
	gradient(g, 0, 0, w, h, 20, rgb(0x242340), rgb(0x494080))
	v.artwork(g, 20, 20, 134, f.Cover, f.dark)
	status, title, sub := f.trackInfo(true)
	v.statusLine(g, f, admin, true, 176, 20, w-396, status, darkColors.broadcast[0])
	v.text(g, 176, 50, w-428, 39, 25, white, true, title)
	v.text(g, 176, 89, w-428, 27, 14, soft, false, sub)
	v.progress(g, f, 176, 136, w-202, darkColors.broadcast[0])
	active := f.Current.Number != 0
	mode := "pause"
	if f.Paused || !active {
		mode = "resume"
	}
	if v.button(g, &v.togglePlay, w-194, 23, 50, 50, 25, white, navy, mode, "", f.t(mode), active) {
		v.s.player.Pause()
	}
	if v.button(g, &v.next, w-123, 27, 42, 42, 21, ink{R: 255, G: 255, B: 255, A: 29}, white, "next", "", f.t("next"), active) {
		v.s.player.Next()
	}
	vol := &v.volume
	volumeIcon := "volume"
	if vol.Value == 0 {
		volumeIcon = "muted"
	}
	if v.button(g, &v.mute, w-218, 86, 32, 32, 8, ink{}, white, volumeIcon, "", f.t("volume"), true) {
		if vol.Value == 0 {
			vol.Value = v.previous
		} else {
			v.previous = vol.Value
			vol.Value = 0
		}
	}
	at(g, w-177, 84, 108, 36, func(g C) { slider := material.Slider(v.th, vol); slider.Color = lavender; slider.Layout(g) })
	v.center(g, w-66, 86, 48, 32, 12, white, false, fmt.Sprintf("%.0f%%", vol.Value*100))
	if vol.Value != f.settings.Volume {
		f.settings.Volume = vol.Value
		v.s.player.Volume(float64(vol.Value))
		v.s.configure(f.settings, false)
	}
}
func (v *view) requests(g C, f frame) {
	w, h := size(g)
	box(g, 0, 0, w, h, 18, v.panel)
	v.text(g, 22, 17, 94, 40, 19, v.navy, true, f.t("queue"))
	box(g, 114, 25, 55, 25, 13, v.pale)
	v.center(g, 114, 25, 55, 25, 12, v.purple, true, f.t("count", len(f.Queue)))
	x := max(205, w-420)
	submit := v.field(g, &v.query, x, 18, w-x-115, 39, f.t("manual"))
	if v.button(g, &v.add, w-105, 18, 83, 39, 10, v.purple, v.panel, "", f.t("add"), f.t("add"), true) || submit {
		v.s.player.Request(v.s.ctx, "", v.query.Text())
		v.query.SetText("")
		g.Execute(op.InvalidateCmd{})
	}
	box(g, 22, 74, w-44, 1, 0, v.subtle)
	if f.Notice.Key != "" || f.Pending > 0 {
		msg, col := f.notice()
		if f.Pending > 0 && f.Notice.Key == "" {
			msg, col = f.t("pending", f.Pending), v.purple
		}
		h -= 34
		v.center(g, 12, h-1, w-24, 30, 14, col, true, msg)
	}
	if len(f.Queue) == 0 {
		clear(v.rows)
		mid := (h + 74) / 2
		if h >= 210 {
			box(g, w/2-26, mid-58, 52, 52, 18, v.pale)
			v.icon(g, w/2-16, mid-48, 32, v.purple, "queue")
		} else {
			mid -= 24
		}
		v.center(g, 8, mid+2, w-16, 26, 16, v.navy, true, f.t("empty"))
		v.center(g, 8, mid+31, w-16, 23, 13, v.muted, false, f.t("emptyHint"))
		return
	}
	active := make(map[int]*rowButtons, len(f.Queue))
	for _, t := range f.Queue {
		active[t.Number] = v.rows[t.Number]
	}
	v.rows = active
	listHeight := (h - 86) / 60 * 60
	at(g, 14, 78, w-26, listHeight, func(g C) {
		material.List(v.th, &v.list).Layout(g, len(f.Queue), func(g C, i int) D {
			t := f.Queue[i]
			width, _ := size(g)
			b := v.rows[t.Number]
			if b == nil {
				b = &rowButtons{}
				v.rows[t.Number] = b
			}
			v.center(g, 0, 0, 43, 60, 14, v.muted, true, fmt.Sprintf("%02d", i+1))
			v.text(g, 53, 7, width-370, 25, 15, v.navy, true, t.Title)
			v.text(g, 53, 32, width-370, 21, 13, v.muted, false, t.Artist)
			badge := v.makeBadge(g, badgeContent{text: f.user(t.User)}, v.purple, 115)
			badge.draw(g, width-303, (60-badgeHeight)/2)
			v.center(g, width-184, 0, 60, 60, 13, v.muted, false, clock(t.Duration))
			if v.button(g, &b.up, width-114, 13, 34, 34, 9, v.paper, v.muted, "up", "", f.t("up"), i > 0) {
				v.s.player.Edit(t.Number, -1)
			}
			if v.button(g, &b.down, width-76, 13, 34, 34, 9, v.paper, v.muted, "down", "", f.t("down"), i < len(f.Queue)-1) {
				v.s.player.Edit(t.Number, 1)
			}
			if v.button(g, &b.remove, width-38, 13, 34, 34, 9, v.panel, v.red, "remove", "", f.t("remove"), true) {
				v.s.player.Edit(t.Number, 0)
			}
			if i < len(f.Queue)-1 {
				box(g, 8, 59, width-16, 1, 0, v.paper)
			}
			return D{Size: image.Pt(g.Constraints.Max.X, px(g, 60))}
		})
	})
}
func (v *view) outputs(g C, f frame) {
	w, h := size(g)
	y := h - 64
	v.icon(g, 26, y+8, 21, v.muted, "obs")
	v.text(g, 56, y, 110, 38, 14, v.muted, true, f.t("obs"))
	for i, b := range []*widget.Clickable{&v.playerWin, &v.queueWin} {
		k := surface(i + 1)
		key := []string{"playerWindow", "queueWindow"}[i]
		x := 154 + i*140
		bg, fg := v.panel, v.navy
		if f.open[k] {
			bg, fg = v.purple, v.panel
		}
		if v.button(g, b, x, y, 128, 38, 11, bg, fg, "", f.t(key), f.t(key), true) {
			v.s.toggle(k)
		}
	}
	if v.button(g, &v.editor.edit, 434, y, 114, 38, 11, v.pale, v.purple, "", f.t("editStyles"), f.t("editStyles"), true) {
		v.editor.begin(f)
	}
	if v.toggleSetting(g, &v.offscreen, w-176, y, f.t("offscreen"), &f.Offscreen) {
		v.s.configure(f.settings, true)
	}
}

func (v *view) toggleSetting(g C, b *widget.Clickable, x, y int, label string, enabled *bool) bool {
	clicked := false
	at(g, x, y, 155, 38, func(g C) {
		if b.Clicked(g) {
			*enabled = !*enabled
			clicked = true
			g.Execute(op.InvalidateCmd{})
		}
		b.Layout(g, func(g C) D {
			pointer.CursorPointer.Add(g.Ops)
			v.text(g, 4, 0, 99, 38, 14, v.navy, false, label)
			c, knob := rgb(0xb9bbce), 107
			if *enabled {
				c, knob = v.purple, 125
			}
			box(g, 104, 7, 42, 24, 12, c)
			box(g, knob, 10, 18, 18, 9, white)
			return D{Size: g.Constraints.Max}
		})
	})
	return clicked
}
func (v *view) preferences(g C, f frame) {
	w, h := size(g)
	v.text(g, 24, 80, 230, 38, 22, v.navy, true, f.t("settings"))
	box(g, 24, 124, w-48, 386, 17, v.panel)
	for i, k := range []string{"appearance", "prefix", "interval", "biliAccount", "source"} {
		y := 124 + i*68
		v.text(g, 47, y+7, w-370, 28, 15, v.navy, true, f.t(k))
		if i > 0 {
			box(g, 46, y, w-92, 1, 0, v.subtle)
		}
	}
	v.text(g, 47, 159, w-370, 24, 13, v.muted, false, f.t("appearanceHint"))
	for i, mode := range []string{"system", "light", "dark"} {
		bg, fg := v.paper, v.navy
		if mode == f.Appearance {
			bg, fg = v.purple, v.panel
		}
		if v.button(g, &v.appearance[i], w-321+93*i, 139, 87, 37, 10, bg, fg, "", f.t(mode), f.t(mode), true) {
			f.Appearance = mode
			v.s.configure(f.settings, true)
		}
	}
	hint := "prefixHint"
	if v.toggleSetting(g, &v.requesterSkip, w-192, 207, f.t("requesterSkip"), &f.RequesterSkip) {
		v.s.configure(f.settings, true)
	}
	if f.RequesterSkip {
		hint = "prefixSkipHint"
	}
	v.text(g, 47, 227, w-425, 24, 13, v.muted, false, f.t(hint, v.prefix.Text()))
	enter := v.field(g, &v.prefix, w-353, 207, 143, 38, f.t("prefix"))
	v.text(g, 47, 295, w-323, 24, 13, v.muted, false, f.t("intervalHint"))
	if v.button(g, &v.less, w-225, 275, 38, 38, 10, v.pale, v.purple, "less", "", "-", f.Seconds > 3) {
		f.Seconds--
		v.s.configure(f.settings, true)
	}
	v.center(g, w-185, 275, 96, 38, 15, v.navy, true, f.t("seconds", f.Seconds))
	if v.button(g, &v.more, w-87, 275, 38, 38, 10, v.pale, v.purple, "add", "", "+", f.Seconds < 60) {
		f.Seconds++
		v.s.configure(f.settings, true)
	}
	v.biliRow(g, f, w)
	langs := v.s.langs.names
	if len(langs) > 1 && v.button(g, &v.locale, w-221, 82, 197, 34, 10, v.pale, v.purple, "", f.t("language")+"  "+f.t("languageName"), f.t("language"), true) {
		f.Locale = langs[(slices.Index(langs, f.Locale)+1)%len(langs)]
		v.s.configure(f.settings, true)
	}
	v.accountRow(g, f, w)
	box(g, 46, 464, w-92, 1, 0, v.subtle)
	v.text(g, 47, 473, 60, 28, 15, v.navy, true, f.t("quality"))
	v.text(g, 102, 476, w-352, 24, 13, v.muted, false, f.t("qualityHint"))
	for i, q := range []struct {
		value string
		label string
	}{
		{music.QualityLossless, "qualityLossless"},
		{music.QualityStandard, "qualityStandard"},
	} {
		bg, fg := v.paper, v.navy
		if f.Quality == q.value {
			bg, fg = v.purple, v.panel
		}
		if v.button(g, &v.quality[i], w-238+100*i, 471, 92, 32, 9, bg, fg, "", f.t(q.label), f.t(q.label), true) {
			f.Quality = q.value
			v.s.configure(f.settings, true)
		}
	}
	at(g, 29, 517, w-58, h-521, func(g C) { l := material.Body2(v.th, f.t("obsHint")); l.TextSize = 12; l.Color = v.muted; l.Layout(g) })
	if v.button(g, &v.settings, w-124, 17, 100, 38, 10, v.purple, v.panel, "", f.t("back"), f.t("back"), true) || enter {
		prefix := strings.TrimSpace(v.prefix.Text())
		if prefix == "" {
			v.s.warn("prefixEmpty")
			return
		}
		f.Prefix = prefix
		v.settingsOpen = false
		v.s.configure(f.settings, true)
	}
}

func clock(s int) string { return fmt.Sprintf("%02d:%02d", s/60, s%60) }
func (v *view) progress(g C, f frame, x, y, w int, c palette) {
	elapsed := int(f.Elapsed / time.Second)
	duration := f.Current.Duration
	v.text(g, x, y-10, 50, 22, 12, c.detail, false, clock(elapsed))
	v.label(g, x+w-50, y-10, 50, 22, 12, c.detail, false, layout.E, clock(duration))
	track := c.title
	track.A = 54
	box(g, x+49, y, w-98, 4, 2, track)
	if duration > 0 {
		box(g, x+49, y, (w-98)*min(elapsed, duration)/duration, 4, 2, c.accent)
	}
}

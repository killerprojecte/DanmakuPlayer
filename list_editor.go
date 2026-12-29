package main

import (
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"
	"time"

	"danmakuplayer/internal/music"
	"danmakuplayer/internal/player"
	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/widget"
)

const (
	playingFontControl = iota
	lyricFontControl
	listFontControl
	footerHeightControl
	footerFontControl
	intervalControl
)

type styleEditor struct {
	open, dark                bool
	target                    surface
	list                      listStyle
	playing                   playingStyle
	custom                    [3]customPalette
	title                     widget.Editor
	seconds                   int
	edit, save, cancel, reset widget.Clickable
	tabs, modes               [2]widget.Clickable
	layouts                   [3]widget.Clickable
	themes                    [presetCount + 3]widget.Clickable
	fields                    [4]widget.Clickable
	sliders                   [intervalControl + 1]boundedDrag
	numbers                   [intervalControl]widget.Editor
	focusedNumber             *widget.Editor
	share, customize          widget.Clickable
	picker                    paletteEditor
}

func (e *styleEditor) begin(f frame) {
	e.open, e.dark, e.target = true, f.dark, playing
	e.picker.open = false
	e.title.SingleLine = true
	e.title.MaxLen = 28
	e.list, e.playing, e.custom, e.seconds = f.List, f.Playing, f.Custom, f.Seconds
	e.title.SetText(e.list.Title)
	e.focusedNumber = nil
	for i := range e.numbers {
		field := &e.numbers[i]
		field.SingleLine, field.Submit = true, true
		field.Filter, field.MaxLen = "0123456789", 2
		field.InputHint, field.Alignment = key.HintNumeric, text.Middle
	}
	e.syncNumbers()
}

func (e *styleEditor) theme() *int {
	if e.target == playing {
		return &e.playing.Theme
	}
	return &e.list.Theme
}

func (e *styleEditor) apply(cfg settings) settings {
	cfg.List, cfg.Playing, cfg.Custom, cfg.Seconds = e.list, e.playing, e.custom, e.seconds
	return cfg
}

func (e *styleEditor) syncNumbers() {
	for i, size := range []int{e.playing.Font, e.playing.LyricFont, e.list.Font, e.list.FooterHeight, e.list.FooterFont} {
		e.numbers[i].SetText(strconv.Itoa(size))
	}
}

func (v *view) adjust(g C, f frame, index, x, y, w int, label string, value *int, lo, hi int) {
	e := &v.editor
	slider := &e.sliders[index]
	fraction := float32(*value-lo) / float32(hi-lo)
	fraction, moved := slider.slider(g, x+96, y, w-160, f.t(label), v.th.Palette.ContrastBg, fraction, hi-lo)
	if moved {
		*value = lo + int(math.Round(float64(fraction)*float64(hi-lo)))
	}
	v.text(g, x, y, 94, 36, 14, v.navy, false, f.t(label))
	if index == intervalControl {
		v.label(g, x+w-52, y, 52, 36, 14, v.purple, true, layout.E, f.t("seconds", *value))
	} else {
		field := &e.numbers[index]
		if moved && field.Text() != strconv.Itoa(*value) {
			field.SetText(strconv.Itoa(*value))
		}
		submit := v.field(g, field, x+w-52, y+2, 52, 32, "")
		focused := g.Focused(field)
		if focused && e.focusedNumber != field {
			e.focusedNumber = field
			field.SetCaret(field.Len(), 0)
			g.Execute(op.InvalidateCmd{})
		}
		raw := field.Text()
		if n, err := strconv.Atoi(raw); err == nil && (n >= lo || len(raw) == 2 || submit || !focused) {
			*value = max(lo, min(hi, n))
		}
		if submit || !focused {
			if e.focusedNumber == field {
				e.focusedNumber = nil
			}
			if submit {
				g.Execute(key.FocusCmd{})
			}
			if want := strconv.Itoa(*value); raw != want {
				field.SetText(want)
				g.Execute(op.InvalidateCmd{})
			}
		}
	}
}

func (v *view) choice(g C, b *widget.Clickable, x, y, w, h int, label string, selected bool) bool {
	bg, fg := v.paper, v.muted
	if selected {
		bg, fg = v.purple, v.panel
	}
	return v.button(g, b, x, y, w, h, 9, bg, fg, "", label, label, true)
}

func (v *view) editStyles(g C, f frame) {
	w, h := size(g)
	e := &v.editor
	panel := min(402, w/2-18)
	left, top, cw, ch := 42, 140, panel-36, h-162
	box(g, 24, top, panel, ch, 17, v.panel)
	if e.picker.open {
		v.palettePanel(g, f, left, top, cw, ch)
	} else {
		for i, key := range []string{"playing", "queueWindow"} {
			k := surface(i + 1)
			if v.choice(g, &e.tabs[i], 24+116*i, 87, 110, 38, f.t(key), e.target == k) {
				if e.target != k {
					e.syncNumbers()
					e.focusedNumber = nil
				}
				e.target = k
			}
		}
		if v.button(g, &e.reset, w-342, 88, 100, 36, 10, v.panel, v.muted, "", f.t("reset"), f.t("resetWindow"), true) {
			if e.target == playing {
				e.playing = defaultPlayingStyle()
			} else {
				e.list, e.seconds = defaultStyle(), 8
				e.title.SetText("")
			}
			e.syncNumbers()
		}
		if v.button(g, &e.cancel, w-232, 88, 76, 36, 10, v.panel, v.navy, "", f.t("cancel"), f.t("cancel"), true) {
			e.open = false
			return
		}
		save := v.button(g, &e.save, w-146, 88, 122, 36, 10, v.purple, v.panel, "", f.t("save"), f.t("save"), true)
		v.stylePanel(g, f, left, top, cw, ch)
		if save {
			if err := v.s.applyStyle(e.apply(f.settings)); err != nil {
				v.s.warn("saveError")
				return
			}
			e.open = false
			return
		}
	}
	f.settings = e.apply(f.settings)
	if e.picker.open {
		f.Custom[e.picker.slot] = e.picker.draft
		if e.target == playing {
			f.Playing.Theme = presetCount + e.picker.slot
		} else {
			f.List.Theme = presetCount + e.picker.slot
		}
	}
	at(g, panel+40, top, w-panel-64, ch, func(g C) { v.preview(g, f) })
}

func (v *view) stylePanel(g C, f frame, x, top, w, h int) {
	e := &v.editor
	gap := min(25, (h-366)/7)
	if e.target == queue {
		gap = min(22, (h-396)/7)
	}
	y := top + gap + 8
	v.text(g, x, y, 82, 30, 15, v.navy, true, f.t("listTheme"))
	selected := e.theme()
	if *selected >= presetCount {
		if v.button(g, &e.customize, x+w-194, y, 88, 30, 9, v.pale, v.purple, "", f.t("editPalette"), f.t("editPalette"), true) {
			e.openPalette(*selected - presetCount)
		}
	}
	link := "copyToQueue"
	if e.target == queue {
		link = "copyToPlayer"
	}
	if e.list.Theme == e.playing.Theme {
		v.label(g, x+w-98, y, 98, 30, 13, v.muted, false, layout.E, f.t("bothWindows"))
	} else if v.button(g, &e.share, x+w-98, y, 98, 30, 9, v.pale, v.purple, "", f.t(link), f.t(link), true) {
		e.list.Theme, e.playing.Theme = *selected, *selected
	}
	y += 36 + gap/2
	f.Custom, f.dark = e.custom, e.dark
	for i := range e.themes {
		n := (w - 20) / 3
		xx, yy := x+(i%3)*(n+10), y+(i/3)*46
		slot := i - presetCount
		empty := slot >= 0 && e.custom[slot] == (customPalette{})
		if *selected == i {
			box(g, xx-3, yy-3, n+6, 42, 12, v.purple)
			box(g, xx-1, yy-1, n+2, 38, 10, v.panel)
		}
		bg, fg := v.paper, v.muted
		var name string
		if empty {
			name = "+ " + f.t("customSlot", slot+1)
		} else {
			p := f.palette(i)
			bg, fg = p.end, p.title
			if slot < 0 {
				name = f.t(p.name)
			} else {
				name = e.custom[slot].Name
				if name == "" {
					name = f.t("customSlot", slot+1)
				}
			}
		}
		if v.button(g, &e.themes[i], xx, yy, n, 36, 9, bg, fg, "", name, name, true) {
			if empty {
				e.openPalette(slot)
			} else {
				*selected = i
			}
		}
	}
	y += 94 + gap
	box(g, x, y, w, 1, 0, v.subtle)
	y += gap + 7
	if e.target == playing {
		s := &e.playing
		v.text(g, x, y, w, 24, 15, v.navy, true, f.t("layout"))
		n := (w - 14) / 3
		for i, key := range []string{"classic", "vinyl", "typography"} {
			if v.choice(g, &e.layouts[i], x+i*(n+7), y+31, n, 35, f.t(key), s.Layout == i) {
				s.Layout = i
			}
		}
		y += 69 + gap
		v.adjust(g, f, playingFontControl, x, y, w, "fontSize", &s.Font, minFontSize, maxPlayingFont)
		y += 36 + gap/2
		v.adjust(g, f, lyricFontControl, x, y, w, "lyricSize", &s.LyricFont, minFontSize, maxLyricFont)
		y += 36 + gap
		v.text(g, x, y, w, 25, 15, v.navy, true, f.t("show"))
		v.styleFields(g, f, x, y+31, w, []string{"showUser", "showArtist", "showProgress", "showLyric"}, &s.User, &s.Artist, &s.Progress, &s.Lyric)
		return
	}
	s := &e.list
	v.text(g, x, y, 94, 36, 14, v.navy, false, f.t("listTitle"))
	v.field(g, &e.title, x+96, y, w-96, 35, f.t("queue"))
	s.Title = strings.TrimSpace(e.title.Text())
	step := 40 + gap/2
	y += step
	v.adjust(g, f, listFontControl, x, y, w, "fontSize", &s.Font, minFontSize, maxListFont)
	y += step
	v.adjust(g, f, intervalControl, x, y, w, "interval", &e.seconds, 3, 60)
	y += 46 + gap
	v.text(g, x, y, 94, 35, 14, v.navy, false, f.t("show"))
	v.styleFields(g, f, x+96, y, w-96, []string{"showUser", "showArtist", "showFooter"}, &s.User, &s.Artist, &s.Footer)
	if s.Footer {
		y += step
		v.adjust(g, f, footerHeightControl, x, y, w, "footerHeight", &s.FooterHeight, s.minFooterHeight(), maxFooterHeight)
		y += step
		v.adjust(g, f, footerFontControl, x, y, w, "footerFont", &s.FooterFont, minFontSize, maxFooterFont)
		if s.FooterHeight < s.minFooterHeight() {
			s.FooterHeight = s.minFooterHeight()
			e.numbers[footerHeightControl].SetText(strconv.Itoa(s.FooterHeight))
			g.Execute(op.InvalidateCmd{})
		}
	}
}

func (v *view) styleFields(g C, f frame, x, y, w int, labels []string, fields ...*bool) {
	n := (w+7)/len(fields) - 7
	for i, field := range fields {
		if v.choice(g, &v.editor.fields[i], x+i*(n+7), y, n, 35, f.t(labels[i]), *field) {
			*field = !*field
		}
	}
}

func (f *frame) previewData(k surface) string {
	if k == playing && f.Current.Number != 0 {
		return f.t("previewPlaying")
	}
	if k == queue && len(f.Queue) != 0 {
		return f.t("actual")
	}
	f.Notice = player.Notice{}
	artists := strings.Split(f.t("sampleArtists"), "|")
	users := strings.Split(f.t("sampleUsers"), "|")
	for i, title := range strings.Split(f.t("sampleTitles"), "|") {
		t := player.Track{Number: i + 1, Song: music.Song{Title: title, Artist: artists[i%len(artists)]}, User: users[i%len(users)]}
		if k == playing {
			f.Current, f.Ready, f.Paused = t, true, false
			f.Current.Duration, f.Elapsed, f.Lyric = 238, 86*time.Second, f.t("sampleLyric")
			break
		}
		f.Queue = append(f.Queue, t)
	}
	return f.t("sample")
}

func previewSize(source image.Point, w, h int) (int, int, float64) {
	scale := min(1, float64(w)/float64(source.X), float64(h)/float64(source.Y))
	return int(math.Ceil(float64(source.X) * scale)), int(math.Ceil(float64(source.Y) * scale)), scale
}
func (v *view) preview(g C, f frame) {
	w, h := size(g)
	e := &v.editor
	k := e.target
	dim := f.windowSize(k)
	box(g, 0, 0, w, h, 17, v.stage)
	v.text(g, 18, 12, 77, 30, 15, v.navy, true, f.t("preview"))
	v.text(g, 96, 12, w-236, 30, 13, v.muted, false, f.previewData(k))
	for i, mode := range []string{"light", "dark"} {
		if v.choice(g, &e.modes[i], w-136+62*i, 12, 56, 30, f.t(mode), e.dark == (i == 1)) {
			e.dark = i == 1
			if e.picker.open {
				e.picker.focus(e.dark, e.picker.role)
			}
		}
	}
	f.dark = e.dark
	pw, ph, scale := previewSize(dim, w-32, h-122)
	at(g, (w-pw)/2, (h-ph)/2-6, pw, ph, func(g C) {
		defer op.Affine(f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(float32(scale), float32(scale)))).Push(g.Ops).Pop()
		g.Constraints = layout.Exact(image.Pt(px(g, dim.X), px(g, dim.Y)))
		if k == playing {
			v.drawPlaying(g, f, false)
		} else {
			v.drawList(g, f, nil)
		}
	})
	caption := fmt.Sprintf("%d × %d", dim.X, dim.Y)
	if k == queue {
		caption += "   ·   " + f.t("rowsPerPage", f.List.capacity(dim.Y))
	}
	v.center(g, 8, h-59, w-16, 25, 14, v.navy, true, caption)
	v.center(g, 8, h-35, w-16, 23, 13, v.muted, false, f.t("previewSize"))
}

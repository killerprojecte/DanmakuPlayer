package main

import (
	"image"
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

type C = layout.Context
type D = layout.Dimensions
type ink = color.NRGBA

func rgb(v uint32) ink { return ink{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255} }

var (
	paper    = rgb(0xf3f4fa)
	white    = rgb(0xffffff)
	navy     = rgb(0x20213b)
	muted    = rgb(0x71758d)
	subtle   = rgb(0xe6e7f1)
	purple   = rgb(0x6352db)
	lavender = rgb(0xc5b9ff)
	pale     = rgb(0xeeeaff)
	soft     = rgb(0xbdbed8)
	mint     = rgb(0x73edc2)
	green    = rgb(0x127956)
	red      = rgb(0xc74254)
)

type rowButtons struct{ up, down, remove widget.Clickable }
type view struct {
	*colors
	appearance                                         [3]widget.Clickable
	quality                                            [2]widget.Clickable
	s                                                  *studio
	th                                                 *material.Theme
	fonts                                              fontFallback
	room, query, prefix                                widget.Editor
	connect, settings, add, togglePlay, next, mute     widget.Clickable
	playerWin, queueWin, offscreen, locale, less, more widget.Clickable
	volume                                             volumeControl
	list                                               widget.List
	rows                                               map[int]*rowButtons
	icons                                              map[string]*widget.Icon
	settingsOpen                                       bool
	requesterSkip                                      widget.Clickable
	cover                                              paint.ImageOp
	image                                              image.Image
	pages                                              pager
	badge                                              badgeMotion
	editor                                             styleEditor
	account                                            accountView
}

func newView(s *studio, f frame) *view {
	v := &view{s: s, th: material.NewTheme(), rows: map[int]*rowButtons{}, icons: map[string]*widget.Icon{}}
	v.th.Face = "Danmaku UI, " + uiFamily + ", Danmaku Hangul"
	v.setFonts(fontFallback{system: len(uiFonts()) != 2})
	v.applyTheme(f.dark)
	v.th.TextSize = 14
	v.room = widget.Editor{SingleLine: true, Submit: true, Filter: "0123456789", MaxLen: 18}
	v.room.SetText(f.Room)
	v.query = widget.Editor{SingleLine: true, Submit: true, MaxLen: 90}
	v.prefix = widget.Editor{SingleLine: true, Submit: true, MaxLen: 16}
	v.prefix.SetText(f.Prefix)
	v.volume.init(f.settings.Volume)
	v.list.Axis = layout.Vertical
	for name, data := range map[string][]byte{"settings": icons.ActionSettings, "back": icons.NavigationArrowBack, "resume": icons.AVPlayArrow, "pause": icons.AVPause, "next": icons.AVSkipNext, "volume": icons.AVVolumeUp, "muted": icons.AVVolumeOff, "queue": icons.AVQueueMusic, "remove": icons.NavigationClose, "up": icons.NavigationArrowUpward, "down": icons.NavigationArrowDownward, "obs": icons.HardwareDesktopWindows, "add": icons.ContentAdd, "less": icons.ContentRemove, "album": icons.AVAlbum, "musicNote": icons.ImageMusicNote, "requester": icons.SocialPerson, "failure": icons.AlertErrorOutline} {
		v.icons[name], _ = widget.NewIcon(data)
	}
	return v
}

func size(g C) (int, int) {
	k := float64(g.Metric.PxPerDp)
	return int(math.Round(float64(g.Constraints.Max.X) / k)), int(math.Round(float64(g.Constraints.Max.Y) / k))
}
func px(g C, n int) int { return g.Dp(unit.Dp(n)) }
func rect(g C, x, y, w, h int) image.Rectangle {
	return image.Rect(px(g, x), px(g, y), px(g, x+w), px(g, y+h))
}
func box(g C, x, y, w, h, r int, c ink) {
	if w <= 0 || h <= 0 {
		return
	}
	paint.FillShape(g.Ops, c, clip.UniformRRect(rect(g, x, y, w, h), px(g, min(r, w/2, h/2))).Op(g.Ops))
}

const outputRadius = 18

// Use exact pixel bounds, including at fractional DPI. Clip the entire output
// (including the list footer), not just its gradient.
func outputBackground(g C, p palette) clip.Stack {
	r := image.Rectangle{Max: g.Constraints.Max}
	mask := clip.UniformRRect(r, px(g, outputRadius)).Push(g.Ops)
	paint.LinearGradientOp{Stop2: f32.Pt(float32(r.Max.X), float32(r.Max.Y)), Color1: p.start, Color2: p.end}.Add(g.Ops)
	paint.PaintOp{}.Add(g.Ops)
	return mask
}

func gradient(g C, x, y, w, h, r int, a, b ink) {
	rc := rect(g, x, y, w, h)
	defer clip.UniformRRect(rc, px(g, r)).Push(g.Ops).Pop()
	paint.LinearGradientOp{Stop1: f32.Pt(float32(rc.Min.X), float32(rc.Min.Y)), Stop2: f32.Pt(float32(rc.Max.X), float32(rc.Max.Y)), Color1: a, Color2: b}.Add(g.Ops)
	paint.PaintOp{}.Add(g.Ops)
}
func at(g C, x, y, w, h int, draw func(C)) {
	if w <= 0 || h <= 0 {
		return
	}
	r := rect(g, x, y, w, h)
	defer op.Offset(r.Min).Push(g.Ops).Pop()
	defer clip.Rect{Max: r.Size()}.Push(g.Ops).Pop()
	g.Constraints = layout.Exact(r.Size())
	draw(g)
}
func (v *view) label(g C, x, y, w, h, sp int, c ink, bold bool, align layout.Direction, s string) {
	at(g, x, y, w, h, func(g C) {
		l := material.Label(v.textTheme(s), unit.Sp(sp), s)
		l.Color = c
		l.MaxLines = 1
		if bold {
			l.Font.Weight = font.Bold
		}
		align.Layout(g, func(g C) D { g.Constraints.Min.Y = 0; return l.Layout(g) })
	})
}
func (v *view) text(g C, x, y, w, h, sp int, c ink, bold bool, s string) {
	v.label(g, x, y, w, h, sp, c, bold, layout.W, s)
}
func (v *view) center(g C, x, y, w, h, sp int, c ink, bold bool, s string) {
	v.label(g, x, y, w, h, sp, c, bold, layout.Center, s)
}
func (v *view) icon(g C, x, y, n int, c ink, name string) {
	at(g, x, y, n, n, func(g C) { v.icons[name].Layout(g, c) })
}
func (v *view) button(g C, b *widget.Clickable, x, y, w, h, r int, fill, fg ink, icon, label, description string, enabled bool) bool {
	clicked := false
	at(g, x, y, w, h, func(g C) {
		if !enabled {
			g = g.Disabled()
			fg.A = 95
			fill.A /= 2
		}
		clicked = b.Clicked(g)
		b.Layout(g, func(g C) D {
			if enabled {
				pointer.CursorPointer.Add(g.Ops)
			}
			semantic.DescriptionOp(description).Add(g.Ops)
			box(g, 0, 0, w, h, r, fill)
			if b.Pressed() {
				box(g, 0, 0, w, h, r, ink{R: 10, G: 7, B: 40, A: 45})
			} else if b.Hovered() {
				box(g, 0, 0, w, h, r, ink{R: 134, G: 125, B: 210, A: 46})
			}
			if icon != "" {
				n := min(h-10, 22)
				if h > 41 {
					n = 28
				}
				v.icon(g, (w-n)/2, (h-n)/2, n, fg, icon)
			} else {
				v.center(g, 3, 0, w-6, h, 14, fg, true, label)
			}
			return D{Size: g.Constraints.Max}
		})
	})
	if clicked && enabled {
		g.Execute(op.InvalidateCmd{})
	}
	return clicked && enabled
}
func (v *view) field(g C, e *widget.Editor, x, y, w, h int, hint string) bool {
	submit := false
	for {
		ev, ok := e.Update(g)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submit = true
		}
	}
	border := v.subtle
	if g.Focused(e) {
		border = v.purple
	}
	box(g, x, y, w, h, 10, border)
	box(g, x+1, y+1, w-2, h-2, 9, v.panel)
	at(g, x+12, y, w-24, h, func(g C) {
		if e.Len() > 0 {
			v.textTheme(e.Text())
		}
		style := material.Editor(v.textTheme(hint), e, hint)
		style.HintColor = v.muted
		layout.W.Layout(g, func(g C) D { g.Constraints.Min = image.Pt(g.Constraints.Max.X, 0); return style.Layout(g) })
	})
	return submit
}
func (v *view) artwork(g C, x, y, n int, img image.Image, dark bool) {
	if img == nil {
		v.image = nil
		v.cover = paint.ImageOp{}
		bg, fg := rgb(0xe3e3e3), rgb(0x999999)
		if dark {
			bg, fg = rgb(0x424242), rgb(0xa5a5a5)
		}
		box(g, x, y, n, n, n/8, bg)
		pad := n / 4
		v.icon(g, x+pad, y+pad, n-2*pad, fg, "musicNote")
		return
	}
	if v.image != img {
		v.image = img
		v.cover = paint.NewImageOp(img)
	}
	at(g, x, y, n, n, func(g C) {
		defer clip.UniformRRect(image.Rectangle{Max: g.Constraints.Max}, px(g, n/8)).Push(g.Ops).Pop()
		widget.Image{Src: v.cover, Fit: widget.Cover, Position: layout.Center}.Layout(g)
	})
}
func bars(g C, x, y int, c ink) {
	for i, n := range []int{8, 16, 24, 13, 19} {
		box(g, x+5*i, y+(24-n)/2, 3, n, 2, c)
	}
}

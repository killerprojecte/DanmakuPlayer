package main

import (
	"image"
	"math"
	"strings"

	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
)

type paletteEditor struct {
	open                 bool
	slot, role           int
	initial, draft       customPalette
	name, hex            widget.Editor
	done, cancel, revert widget.Clickable
	roles                [6]widget.Clickable
	plane, hue           gesture.Drag
	h, s, v              float64
	planeImage, hueImage paint.ImageOp
	cachedHue            float64
}

func (e *styleEditor) openPalette(slot int) {
	p := &e.picker
	p.open, p.slot, p.initial = true, slot, e.custom[slot]
	if p.initial == (customPalette{}) {
		i := *e.theme()
		if i < presetCount {
			p.initial = customPalette{Light: lightColors.broadcast[i].values(), Dark: darkColors.broadcast[i].values()}
		} else {
			p.initial = e.custom[i-presetCount]
			p.initial.Name = ""
		}
	}
	p.draft = p.initial
	p.name.SingleLine, p.name.MaxLen = true, 6
	p.name.SetText(p.draft.Name)
	p.hex.SingleLine, p.hex.MaxLen = true, 7
	p.hex.Filter = "#0123456789abcdefABCDEF"
	p.focus(e.dark, 4)
}

func (p *paletteEditor) focus(dark bool, role int) {
	p.role = role
	value := p.draft.values(dark)[role]
	p.hex.SetText(value)
	c, _ := parseColor(value)
	p.setColor(c)
}

// Hue is kept when picking a neutral color, so the next drag can restore saturation.
func (p *paletteEditor) setColor(c ink) {
	r, g, b := float64(c.R), float64(c.G), float64(c.B)
	peak := max(r, g, b)
	d := peak - min(r, g, b)
	p.v, p.s = peak/255, 0
	if d == 0 {
		return
	}
	p.s = d / peak
	switch peak {
	case r:
		p.h = math.Mod((g-b)/d+6, 6) / 6
	case g:
		p.h = ((b-r)/d + 2) / 6
	case b:
		p.h = ((r-g)/d + 4) / 6
	}
}

func hsv(h, s, v float64) ink {
	channel := func(offset float64) uint8 {
		k := math.Mod(offset+h*6, 6)
		return uint8(math.Round(255 * v * (1 - s*max(0, min(k, 4-k, 1)))))
	}
	return ink{R: channel(5), G: channel(3), B: channel(1), A: 255}
}

// The two textures depend on hue only; selecting a shade just moves the marker.
func (p *paletteEditor) gradient(hue bool) paint.ImageOp {
	const n = 128
	if hue {
		if p.hueImage.Size().X == 0 {
			img := image.NewRGBA(image.Rect(0, 0, n, 1))
			for x := range n {
				img.Set(x, 0, hsv(float64(x)/(n-1), 1, 1))
			}
			p.hueImage = paint.NewImageOp(img)
		}
		return p.hueImage
	}
	if p.planeImage.Size().X == 0 || p.h != p.cachedHue {
		img := image.NewRGBA(image.Rect(0, 0, n, n))
		for y := range n {
			for x := range n {
				img.Set(x, y, hsv(p.h, float64(x)/(n-1), 1-float64(y)/(n-1)))
			}
		}
		p.planeImage, p.cachedHue = paint.NewImageOp(img), p.h
	}
	return p.planeImage
}

func (p *paletteEditor) colorArea(g C, x, y, w, h int, hue bool) bool {
	changed := false
	at(g, x, y, w, h, func(g C) {
		drag := &p.plane
		if hue {
			drag = &p.hue
		}
		for {
			e, ok := drag.Update(g.Metric, g.Source, gesture.Both)
			if !ok {
				break
			}
			if e.Kind != pointer.Press && e.Kind != pointer.Drag {
				continue
			}
			x := min(1, max(0, float64(e.Position.X)/float64(g.Constraints.Max.X)))
			if hue {
				p.h = x
			} else {
				p.s, p.v = x, 1-min(1, max(0, float64(e.Position.Y)/float64(g.Constraints.Max.Y)))
			}
			changed = true
		}
		pointer.CursorCrosshair.Add(g.Ops)
		drag.Add(g.Ops)
		defer clip.UniformRRect(image.Rectangle{Max: g.Constraints.Max}, px(g, 7)).Push(g.Ops).Pop()
		widget.Image{Src: p.gradient(hue), Fit: widget.Fill}.Layout(g)
		cx, cy := int(p.s*float64(w)), int((1-p.v)*float64(h))
		if hue {
			cx, cy = int(p.h*float64(w)), h/2
		}
		cx, cy = min(w-6, max(6, cx)), min(h-6, max(6, cy))
		box(g, cx-7, cy-7, 14, 14, 7, navy)
		box(g, cx-6, cy-6, 12, 12, 6, white)
		c := hsv(p.h, p.s, p.v)
		if hue {
			c = hsv(p.h, 1, 1)
		}
		box(g, cx-4, cy-4, 8, 8, 4, c)
	})
	return changed
}

func (v *view) palettePanel(g C, f frame, x, top, w, h int) {
	e := &v.editor
	p := &e.picker
	width, _ := size(g)
	key := "playing"
	if e.target == queue {
		key = "queueWindow"
	}
	v.text(g, 24, 86, width-310, 38, 19, v.navy, true, f.t("editColorTitle", f.t(key)))
	if v.button(g, &p.cancel, width-254, 88, 98, 36, 10, v.panel, v.muted, "", f.t("cancelPalette"), f.t("cancelPalette"), true) {
		p.open = false
		return
	}
	gap := min(24, (h-336)/5)
	y := top + gap
	v.text(g, x, y, 80, 34, 14, v.navy, true, f.t("paletteName"))
	v.field(g, &p.name, x+82, y, w-82, 34, f.t("customSlot", p.slot+1))
	p.draft.Name = strings.TrimSpace(p.name.Text())
	y += 34 + gap
	mode := "light"
	if e.dark {
		mode = "dark"
	}
	v.text(g, x, y, 116, 25, 14, v.navy, true, f.t("paletteMode", f.t(mode)))
	if e.playing.Theme == p.slot+presetCount && e.list.Theme == e.playing.Theme {
		v.text(g, x+120, y, w-120, 25, 13, v.muted, false, f.t("sharedPalette"))
	}
	y += 32
	values := p.draft.values(e.dark)
	for i, key := range []string{"bgStart", "bgEnd", "titleColor", "detailColor", "accentColor", "secondaryColor"} {
		n := (w - 14) / 3
		xx, yy := x+(i%3)*(n+7), y+(i/3)*43
		bg, fg := v.paper, v.navy
		if i == p.role {
			bg, fg = v.pale, v.purple
		}
		if v.button(g, &p.roles[i], xx, yy, n, 36, 9, bg, fg, "", "", f.t(key), true) {
			p.focus(e.dark, i)
		}
		c, _ := parseColor(values[i])
		box(g, xx+8, yy+8, 20, 20, 6, v.subtle)
		box(g, xx+9, yy+9, 18, 18, 5, c)
		v.text(g, xx+34, yy, n-36, 36, 13, fg, true, f.t(key))
	}
	y += 79 + gap
	areaH := h - (y - top) - 118 - gap
	changed := p.colorArea(g, x, y, w, areaH, false)
	y += areaH + 10
	if p.colorArea(g, x, y, w, 20, true) || changed {
		p.hex.SetText(hexColor(hsv(p.h, p.s, p.v)))
		g.Execute(op.InvalidateCmd{})
	}
	y += 20 + gap
	v.field(g, &p.hex, x+44, y, w-148, 35, "#RRGGBB")
	if v.button(g, &p.revert, x+w-96, y, 96, 35, 9, v.paper, v.muted, "", f.t("restoreColor"), f.t("restoreColor"), true) {
		values[p.role] = p.initial.values(e.dark)[p.role]
		p.focus(e.dark, p.role)
	}
	c, ok := parseColor(p.hex.Text())
	if ok {
		if c != hsv(p.h, p.s, p.v) {
			p.setColor(c)
			g.Execute(op.InvalidateCmd{})
		}
		values[p.role] = hexColor(c)
	} else {
		c, _ = parseColor(values[p.role])
		v.text(g, x, y+37, w, 24, 13, v.red, false, f.t("invalidHex"))
	}
	box(g, x, y, 35, 35, 9, v.subtle)
	box(g, x+1, y+1, 33, 33, 8, c)
	if v.button(g, &p.done, width-146, 88, 122, 36, 10, v.purple, v.panel, "", f.t("donePalette"), f.t("donePalette"), ok) {
		e.custom[p.slot] = p.draft
		*e.theme() = presetCount + p.slot
		p.open = false
	}
}

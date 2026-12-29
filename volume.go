package main

import (
	"image"
	"math"
	"strconv"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

const volumeFieldRight = 65

// The slider and percentage field share one value. A partial keyboard edit is
// only a draft: typing 100 must not play at 1% and 10% along the way.
type volumeControl struct {
	value, previous     float32
	field               widget.Editor
	editing, ignoreMute bool
	track               boundedDrag
}

func (c *volumeControl) init(value float32) {
	c.value, c.previous = value, .65
	c.field = widget.Editor{SingleLine: true, Submit: true, Filter: "0123456789", MaxLen: 3, InputHint: key.HintNumeric, Alignment: text.Middle}
	c.field.SetText(c.percent())
}

func (c *volumeControl) percent() string {
	return strconv.Itoa(int(math.Round(float64(c.value * 100))))
}

// Gio doesn't move keyboard focus when clicking empty space. Observe presses
// without intercepting clicks intended for other controls.
func (c *volumeControl) watchOutside(g C) {
	if !c.editing {
		return
	}
	defer pointer.PassOp{}.Push(g.Ops).Pop()
	event.Op(g.Ops, &c.editing)
}

func (c *volumeControl) updateEntry(g C, w int) {
	submit := false
	for {
		ev, ok := c.field.Update(g)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submit = true
		}
	}
	focused := g.Focused(&c.field)
	if focused && !c.editing {
		c.field.SetCaret(c.field.Len(), 0)
		c.editing = true
	}
	if !c.editing {
		return
	}
	bounds := rect(g, w-24-volumeFieldRight, 92+87, 52, 30)
	for {
		ev, ok := g.Event(pointer.Filter{Target: &c.editing, Kinds: pointer.Press})
		if !ok {
			break
		}
		if !ev.(pointer.Event).Position.Round().In(bounds) {
			submit = true
		}
	}
	if focused && !submit {
		return
	}
	if n, err := strconv.Atoi(c.field.Text()); err == nil && c.field.Text() != c.percent() {
		if n == 0 && c.value > 0 {
			c.previous = c.value
		}
		c.value = float32(min(100, n)) / 100
	}
	c.editing = false
	if focused {
		g.Execute(key.FocusCmd{})
	}
	g.Execute(op.InvalidateCmd{})
}

func (v *view) volumeControls(g C, f frame, w int) {
	c := &v.volume
	dragging := c.track.dragging
	if value, moved := c.track.slider(g, w-177, 84, 108, f.t("volume"), lavender, c.value, 0); moved {
		c.value = max(.01, value)
		dragging = true
	}
	icon := "volume"
	if c.value == 0 {
		icon = "muted"
	}
	clicked := v.button(g, &v.mute, w-218, 86, 32, 32, 8, ink{}, white, icon, "", f.t("volume"), true)
	if clicked && !dragging && !c.ignoreMute {
		if c.value == 0 {
			c.value = c.previous
		} else {
			c.previous, c.value = c.value, 0
		}
	}
	c.ignoreMute = v.mute.Pressed() && (dragging || c.ignoreMute)
	if !c.editing && c.field.Text() != c.percent() {
		c.field.SetText(c.percent())
	}
	x := w - volumeFieldRight
	border := ink{R: 255, G: 255, B: 255, A: 64}
	if c.editing {
		border = lavender
	}
	box(g, x, 87, 52, 30, 8, border)
	box(g, x+1, 88, 50, 28, 7, rgb(0x3d376a))
	at(g, x+2, 87, 32, 30, func(g C) {
		style := material.Editor(v.th, &c.field, "")
		style.Color, style.SelectionColor, style.TextSize = white, purple, 13
		layout.W.Layout(g, func(g C) D { g.Constraints.Min = image.Pt(g.Constraints.Max.X, 0); return style.Layout(g) })
	})
	v.center(g, x+33, 87, 15, 30, 12, soft, false, "%")
	if c.value != f.settings.Volume {
		// Playback reads the audio controls directly. Neither OBS surface shows volume.
		v.s.player.Volume(float64(c.value))
		v.s.mu.Lock()
		v.s.cfg.Volume = c.value
		v.s.scheduleSaveLocked()
		v.s.mu.Unlock()
	}
}

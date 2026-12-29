package main

import (
	"image"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// Only the pointer that pressed this control owns the drag. Once grabbed,
// a horizontal track needs only X; a color plane still needs both axes.
type boundedDrag struct {
	dragging bool
	id       pointer.ID
}

func (d *boundedDrag) update(g C, horizontal bool) (pos f32.Point, moved bool) {
	event.Op(g.Ops, d)
	for {
		ev, ok := g.Event(pointer.Filter{Target: d, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			return
		}
		e := ev.(pointer.Event)
		switch e.Kind {
		case pointer.Cancel:
			d.dragging = false
			continue
		case pointer.Press:
			if d.dragging || e.Source == pointer.Mouse && e.Buttons != pointer.ButtonPrimary {
				continue
			}
			d.dragging, d.id = true, e.PointerID
			g.Execute(pointer.GrabCmd{Tag: d, ID: e.PointerID})
		case pointer.Drag, pointer.Release:
			if !d.dragging || d.id != e.PointerID {
				continue
			}
			// The router already associates Drag with the original press. A
			// missing button mask on a move isn't a release. Include the last
			// position even if Windows combined several moves with the release.
			if e.Kind == pointer.Release {
				d.dragging = false
			}
		}
		p, size := e.Position, g.Constraints.Max
		if p.X >= 0 && p.X < float32(size.X) && (horizontal || p.Y >= 0 && p.Y < float32(size.Y)) {
			pos, moved = p, true
		}
	}
}

// A slider uses the same local pixel bounds for hit testing and drawing.
// Discrete controls snap the thumb to one of steps+1 values.
func (d *boundedDrag) slider(g C, x, y, width int, label string, color ink, value float32, steps int) (float32, bool) {
	var moved bool
	at(g, x, y, width, 36, func(g C) {
		pointer.CursorPointer.Add(g.Ops)
		semantic.DescriptionOp(label).Add(g.Ops)
		size := g.Constraints.Max
		r, cy := px(g, 6), size.Y/2
		length := float32(size.X - 2*r)
		if p, ok := d.update(g, true); ok {
			moved = true
			value = max(0, min(1, (p.X-float32(r))/length))
			if steps > 0 {
				value = float32(int(value*float32(steps)+.5)) / float32(steps)
			}
		}
		cx := r + int(value*length+.5)
		top := cy - px(g, 2)/2
		paint.FillShape(g.Ops, color, clip.Rect(image.Rect(r, top, cx, top+px(g, 2))).Op())
		inactive := color
		inactive.A = 96
		paint.FillShape(g.Ops, inactive, clip.Rect(image.Rect(cx, top, size.X-r, top+px(g, 2))).Op())
		paint.FillShape(g.Ops, color, clip.Ellipse(image.Rect(cx-r, cy-r, cx+r, cy+r)).Op(g.Ops))
	})
	return value, moved
}

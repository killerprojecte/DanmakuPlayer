package main

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestStyleDrags(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	cfg := langs.load()
	f := frame{settings: cfg, messages: langs.packs[cfg.Locale]}
	v := newView(&studio{cfg: cfg}, f)
	e := &v.editor
	e.begin(f)
	var ops op.Ops
	var r input.Router
	const scale = 1.5
	render := func() {
		ops.Reset()
		v.editStyles(C{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}, Constraints: layout.Exact(image.Pt(3440, 1440)), Now: time.Now()}, f)
		r.Frame(&ops)
	}
	send := func(k pointer.Kind, x, y float32) {
		var buttons pointer.Buttons
		if k != pointer.Release {
			buttons = pointer.ButtonPrimary
		}
		r.Queue(pointer.Event{Kind: k, Source: pointer.Mouse, PointerID: 17, Buttons: buttons, Position: f32.Pt(x*scale, y*scale)})
		render()
	}
	drag := func(name string, y float32, value func() float64) {
		t.Helper()
		send(pointer.Press, 194, y)
		start := value()
		send(pointer.Move, 284, y)
		mid := value()
		if mid <= start {
			t.Fatalf("%s did not follow pointer: %v -> %v", name, start, mid)
		}
		for _, x := range []float32{0, 1500} {
			send(pointer.Move, x, y)
			if value() != mid {
				t.Fatalf("%s jumped on exit: %v -> %v", name, mid, value())
			}
		}
		send(pointer.Move, 194, y)
		if value() != start {
			t.Fatalf("%s did not resume: %v -> %v", name, start, value())
		}
		send(pointer.Release, 0, 0)
		if value() != start {
			t.Fatalf("%s jumped on release", name)
		}
	}
	render()
	drag("title", 484, func() float64 { return float64(e.playing.Font) })
	drag("lyric", 532, func() float64 { return float64(e.playing.LyricFont) })
	e.tabs[1].Click()
	render()
	drag("list", 431, func() float64 { return float64(e.list.Font) })
	drag("interval", 482, func() float64 { return float64(e.seconds) })
	drag("footer height", 601, func() float64 { return float64(e.list.FooterHeight) })
	drag("footer font", 652, func() float64 { return float64(e.list.FooterFont) })
	e.themes[presetCount].Click()
	render()
	render()
	drag("color", 420, func() float64 { return e.picker.s })
	drag("hue", 816, func() float64 { return e.picker.h })
}

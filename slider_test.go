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
	var activeFn func(C)
	render := func() {
		ops.Reset()
		g := C{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}, Constraints: layout.Exact(image.Pt(3440, 1440)), Now: time.Now()}
		activeFn(g)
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
	drag := func(name string, x0, x1, y float32, value func() float64) {
		t.Helper()
		send(pointer.Press, x0, y)
		start := value()
		send(pointer.Move, x1, y)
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
		send(pointer.Move, x0, y)
		if value() != start {
			t.Fatalf("%s did not resume: %v -> %v", name, start, value())
		}
		send(pointer.Release, 0, 0)
		if value() != start {
			t.Fatalf("%s jumped on release", name)
		}
	}

	// Test compact inspector sliders directly (independent of panel vertical padding).
	testSlider := func(name string, idx int, val *int, lo, hi int) {
		t.Helper()
		activeFn = func(g C) {
			v.adjustCompact(g, f, idx, 20, 40, 260, "fontSize", val, lo, hi)
		}
		render()
		drag(name, 95, 195, 56, func() float64 { return float64(*val) })
	}
	testSlider("title", playingFontControl, &e.playing.Font, minFontSize, maxPlayingFont)
	testSlider("lyric", lyricFontControl, &e.playing.LyricFont, minFontSize, maxLyricFont)
	testSlider("list", listFontControl, &e.list.Font, minFontSize, maxListFont)
	testSlider("interval", intervalControl, &e.seconds, 3, 60)
	testSlider("footer height", footerHeightControl, &e.list.FooterHeight, e.list.minFooterHeight(), maxFooterHeight)
	testSlider("footer font", footerFontControl, &e.list.FooterFont, minFontSize, maxFooterFont)

	// Test color picker plane and hue drags inside editStyles.
	activeFn = func(g C) { v.editStyles(g, f) }
	render()
	e.themes[presetCount].Click()
	render()
	render()
	drag("color", 194, 284, 420, func() float64 { return e.picker.s })
	drag("hue", 194, 284, 816, func() float64 { return e.picker.h })
}

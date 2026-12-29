package main

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestStyleEditorRoundTrip(t *testing.T) {
	t.Setenv("AppData", t.TempDir())
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	cfg := langs.load()
	if cfg.Playing != defaultPlayingStyle() || cfg.List != defaultStyle() {
		t.Fatal("default styles changed")
	}
	f := frame{settings: cfg, messages: langs.packs[cfg.Locale]}
	s := &studio{cfg: cfg}
	v := newView(s, f)
	e := &v.editor
	e.begin(f)
	var ops op.Ops
	var r input.Router
	render := func() {
		ops.Reset()
		g := C{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(900, 708)), Now: time.Now()}
		v.editStyles(g, f)
		r.Frame(&ops)
	}
	e.layouts[vinyl].Click()
	e.themes[1].Click()
	e.fields[0].Click()
	render()
	e.themes[presetCount].Click()
	render()
	render()
	p := &e.picker
	if !p.open || p.draft.Dark != darkColors.broadcast[1].values() || p.draft.Light != lightColors.broadcast[1].values() {
		t.Fatal("custom style did not inherit both variants")
	}
	p.name.SetText("青山")
	r.Queue(pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: f32.Pt(120, 410)}, pointer.Event{Kind: pointer.Release, Position: f32.Pt(120, 410)})
	render()
	light := p.draft.Light[4]
	if light == p.initial.Light[4] || light != p.hex.Text() {
		t.Fatal("color picker did not update the light accent", light)
	}
	e.modes[1].Click()
	render()
	p.hex.SetText("#FFa044")
	render()
	p.done.Click()
	render()
	e.share.Click()
	render()
	e.tabs[1].Click()
	e.title.SetText("今晚的歌")
	e.fields[2].Click()
	render()
	if e.target != queue || e.playing.Theme != presetCount || e.list.Theme != presetCount || s.cfg != cfg {
		t.Fatal("draft did not stay isolated across tabs")
	}
	s.cfg.Windows[playing].Width = 692
	e.save.Click()
	render()
	got := langs.load()
	if e.open || got != s.cfg || got.Playing.Layout != vinyl || got.Playing.User || got.List.Footer || got.List.Title != "今晚的歌" || got.Windows[playing].Width != 692 {
		t.Fatalf("unexpected saved draft: %+v", got)
	}
	if got.Custom[0].Name != "青山" || got.Custom[0].Light[4] != light || got.Custom[0].Dark[4] != "#FFA044" || got.Appearance != cfg.Appearance {
		t.Fatal("custom colors or appearance changed after reload", got.Custom[0])
	}
	f.settings = got
	if c, _ := parseColor(light); f.palette(got.Playing.Theme).accent != c {
		t.Fatal("light palette not applied")
	}
	f.dark = true
	if f.palette(got.List.Theme).accent != rgb(0xffa044) {
		t.Fatal("dark palette not applied")
	}
	e.begin(f)
	e.customize.Click()
	render()
	p.hex.SetText("#123456")
	p.cancel.Click()
	render()
	e.cancel.Click()
	render()
	if e.open || e.custom != got.Custom || langs.load() != got {
		t.Fatal("cancel committed a change")
	}

	// A write failure must keep the editor open and preserve the live settings.
	path := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AppData", path)
	e.begin(f)
	e.reset.Click()
	e.save.Click()
	render()
	if !e.open || s.cfg != got || s.warning != "saveError" {
		t.Fatal("failed save changed settings or closed the editor")
	}
}

func TestPreviewAndPaletteDefaults(t *testing.T) {
	if w, h, k := previewSize(image.Pt(900, 180), 300, 270); w != 300 || h != 60 || k != 1.0/3 {
		t.Fatal("width-limited preview", w, h, k)
	}
	if w, h, k := previewSize(image.Pt(370, 860), 300, 430); w != 185 || h != 430 || k != .5 {
		t.Fatal("height-limited preview", w, h, k)
	}
	var cfg settings
	cfg.List.Theme = 3
	cfg.Playing.Theme = -1
	cfg.Custom[0].Dark[2] = "#00ffff"
	cfg.normalizeStyles()
	if cfg.List.Theme != 0 || cfg.Playing.Theme != 0 || cfg.Custom[0] != (customPalette{}) {
		t.Fatal("invalid palette should not be selected")
	}
	var p paletteEditor
	for _, c := range []ink{rgb(0), white, rgb(0x123456), rgb(0xff0090), rgb(0x1fba4a), rgb(0x6352db)} {
		p.setColor(c)
		if got := hsv(p.h, p.s, p.v); got != c {
			t.Fatal(c, got)
		}
	}
	for _, bad := range []string{"#FFF", "GGGGGG", "FFFFFF11"} {
		if _, ok := parseColor(bad); ok {
			t.Fatal(bad)
		}
	}
}

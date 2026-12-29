package main

import (
	"testing"
	"time"

	"danmakuplayer/internal/music"
	"danmakuplayer/internal/player"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestQualitySetting(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	cfg := langs.load()
	if cfg.Quality != music.QualityLossless {
		t.Fatalf("default quality = %q, want %q", cfg.Quality, music.QualityLossless)
	}
	s := &studio{langs: langs, cfg: cfg, qq: music.NewQQ(), player: &player.Player{}}
	v := newView(s, s.snapshot())
	v.settingsOpen = true
	var ops op.Ops
	var r input.Router
	sz := minimumSize[admin]
	render := func() {
		ops.Reset()
		g := C{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(sz), Now: time.Now()}
		v.manage(g, s.snapshot())
		r.Frame(&ops)
	}
	render()
	for _, tc := range []struct {
		x    float32
		want string
	}{
		{float32(sz.X - 92), music.QualityStandard},
		{float32(sz.X - 192), music.QualityLossless},
	} {
		pos := f32.Pt(tc.x, 487)
		r.Queue(
			pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: pos},
			pointer.Event{Kind: pointer.Release, Position: pos},
		)
		render()
		if s.cfg.Quality != tc.want || langs.load().Quality != tc.want {
			t.Fatalf("quality = %q (saved %q), want %q", s.cfg.Quality, langs.load().Quality, tc.want)
		}
	}
}

package main

import (
	"slices"
	"testing"
	"time"

	"danmakuplayer/internal/music"
	"danmakuplayer/internal/player"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestQualityMigrationAndPerSourceList(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}

	// Legacy global Quality must migrate to QQ Music while Netease stays lossless by default.
	legacy := langs.load()
	legacy.Quality = music.QualityStandard
	legacy.SourceQualities = nil
	if err := legacy.save(); err != nil {
		t.Fatal(err)
	}
	migrated := langs.load()
	if migrated.Quality != "" {
		t.Fatalf("expected legacy global quality cleared after migration, got %q", migrated.Quality)
	}
	if migrated.sourceQuality(music.SourceIDQQ) != music.QualityStandard {
		t.Fatalf("expected migrated QQ quality=standard, got %q", migrated.sourceQuality(music.SourceIDQQ))
	}
	if migrated.sourceQuality(music.SourceIDNetease) != music.QualityLossless {
		t.Fatalf("expected default Netease quality=lossless, got %q", migrated.sourceQuality(music.SourceIDNetease))
	}

	// Render settings and verify independent per-source quality, priority reorder and toggle.
	qq := music.NewQQ()
	ne := music.NewNetease()
	reg := music.NewRegistry(qq, ne)
	s := &studio{langs: langs, cfg: migrated, qq: qq, netease: ne, sources: reg, player: &player.Player{}}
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

	// Toggle QQ quality: standard -> lossless without affecting Netease.
	v.account.row(music.SourceIDQQ).quality.Click()
	render()
	if s.cfg.sourceQuality(music.SourceIDQQ) != music.QualityLossless || langs.load().sourceQuality(music.SourceIDQQ) != music.QualityLossless {
		t.Fatalf("expected QQ quality toggled to lossless, got %q", s.cfg.sourceQuality(music.SourceIDQQ))
	}
	if s.cfg.sourceQuality(music.SourceIDNetease) != music.QualityLossless {
		t.Fatalf("expected Netease quality unchanged")
	}

	// Promote Netease above QQ using up button.
	v.account.row(music.SourceIDNetease).up.Click()
	render()
	if !slices.Equal(s.cfg.SourceOrder, []string{music.SourceIDNetease, music.SourceIDQQ}) {
		t.Fatalf("unexpected source order after move up: %v", s.cfg.SourceOrder)
	}

	// Toggle Netease off, then verify QQ cannot be toggled off as the last enabled source.
	v.account.row(music.SourceIDNetease).toggle.Click()
	render()
	if s.cfg.sourceEnabled(music.SourceIDNetease) {
		t.Fatal("expected netease disabled after toggle")
	}
	v.account.row(music.SourceIDQQ).toggle.Click()
	render()
	if !s.cfg.sourceEnabled(music.SourceIDQQ) {
		t.Fatal("last enabled source must not be disabled")
	}
}

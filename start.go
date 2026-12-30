package main

import (
	"context"
	"os"
	"path/filepath"

	"danmakuplayer/internal/music"
	"danmakuplayer/internal/player"
	"gioui.org/app"
)

func main() {
	// Reserve a new class for the controller before Gio registers its first HWND.
	// Legacy OBS sources matched the executable name as their shared window class.
	app.ID = "DanmakuPlayer.Controller"
	langs, err := loadLanguages()
	if err != nil {
		showError(err)
		return
	}
	if os.Getenv(playbackMode) == "1" {
		runPlayback(langs)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := newPlayback()
	s := &studio{ctx: ctx, langs: langs, cfg: langs.load(), connection: "offline"}
	qq := music.NewQQ()
	qq.SetQuality(s.cfg.sourceQuality(music.SourceIDQQ))
	ne := music.NewNetease()
	ne.SetQuality(s.cfg.sourceQuality(music.SourceIDNetease))
	reg := music.NewRegistry(qq, ne)
	reg.Configure(s.cfg.SourceOrder, s.cfg.DisabledSources)
	reg.SetSourceQuality(music.SourceIDQQ, s.cfg.sourceQuality(music.SourceIDQQ))
	reg.SetSourceQuality(music.SourceIDNetease, s.cfg.sourceQuality(music.SourceIDNetease))
	s.qq = qq
	s.netease = ne
	s.sources = reg
	s.systemDark = windowsDark()
	s.playback = p
	s.player = player.New(ctx, reg, p.play, s.refresh, qq, ne)
	s.player.Volume(float64(s.cfg.Volume))
	path, err := settingsPath()
	if err != nil {
		s.sessionResult(music.ErrSessionStore)
		s.neteaseSessionResult(music.ErrNeteaseSessionStore)
	} else {
		if err = qq.Restore(filepath.Dir(path)); err != nil {
			s.sessionResult(err)
		}
		if err = ne.Restore(filepath.Dir(path)); err != nil {
			s.neteaseSessionResult(err)
		}
	}
	if path == "" || s.bili.Restore(filepath.Dir(path)) != nil {
		s.biliMessage = "biliStoreError"
	}
	go p.run(s)
	go s.watchAppearance()
	go qq.Maintain(ctx, func(err error) { s.refreshResult(err, false, 0) })
	go func() {
		s.restoreOutputs()
		s.manageWindow()
		cancel()
		os.Exit(0)
	}()
	app.Main()
}

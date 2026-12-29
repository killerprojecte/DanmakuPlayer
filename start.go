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
	qq.SetQuality(s.cfg.Quality)
	s.qq = qq
	s.systemDark = windowsDark()
	s.playback = p
	s.player = player.New(ctx, qq, p.play, s.refresh, qq)
	s.player.Volume(float64(s.cfg.Volume))
	path, err := settingsPath()
	if err != nil {
		s.sessionResult(music.ErrSessionStore)
	} else if err = qq.Restore(filepath.Dir(path)); err != nil {
		s.sessionResult(err)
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

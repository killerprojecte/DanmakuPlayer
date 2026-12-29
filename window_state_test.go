package main

import (
	"errors"
	"image"
	"os"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestWindowMemory(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AppData", dir)
	// Windows may report a just-deleted settings file as pending deletion.
	// Retry only that cleanup error; leave the final check to t.TempDir.
	t.Cleanup(func() {
		for delay := time.Millisecond; delay <= 64*time.Millisecond; delay *= 2 {
			if !errors.Is(os.RemoveAll(dir), syscall.ERROR_DIR_NOT_EMPTY) {
				return
			}
			time.Sleep(delay)
		}
	})
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	legacy := settings{List: defaultStyle(), Prefix: "点歌", Locale: "zh-CN", Seconds: 8}
	legacy.List.Width, legacy.List.Height = 465, 520
	if err := legacy.save(); err != nil {
		t.Fatal(err)
	}
	cfg := langs.load()
	if cfg.Windows[queue] != (windowState{Width: 465, Height: 520}) || cfg.Windows[playing].Open {
		t.Fatal(cfg.Windows)
	}
	synctest.Test(t, func(t *testing.T) {
		s := &studio{cfg: cfg}
		s.cfg.Windows[queue].Open = true
		s.cfg.Windows[playing].Open = true
		stale := s.cfg
		s.rememberSize(admin, image.Pt(972, 684), true)
		s.rememberSize(playing, image.Pt(691, 218), true)
		s.rememberSize(queue, image.Pt(1010, 663), true)
		s.rememberSize(queue, image.Pt(1920, 1060), false)
		s.rememberSize(playing, image.Point{}, true)
		f := frame{settings: s.cfg, sizes: s.sizes}
		f.open[queue] = true
		if f.windowSize(queue) != image.Pt(1920, 1060) {
			t.Fatal("preview did not track live size")
		}
		s.outputClosed(queue)
		stale.Volume = .25
		s.configure(stale, false)
		time.Sleep(500 * time.Millisecond)
		synctest.Wait()
		got := langs.load()
		want := [3]windowState{{972, 684, false}, {691, 218, true}, {1010, 663, false}}
		if got.Windows != want || got.Volume != .25 {
			t.Fatalf("window persistence: %+v, %v", got.Windows, got.Volume)
		}
		if (frame{settings: got}).windowSize(queue) != image.Pt(1010, 663) {
			t.Fatal("closed preview lost last window size")
		}
		stale.List.Title = "测试歌单"
		if err := s.applyStyle(stale); err != nil {
			t.Fatal(err)
		}
		if next := langs.load(); next.Windows != want || next.List.Title != "测试歌单" {
			t.Fatal("style save reverted window geometry or open state")
		}
	})
}

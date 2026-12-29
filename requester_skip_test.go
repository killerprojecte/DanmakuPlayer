package main

import (
	"context"
	"testing"
	"testing/synctest"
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

func TestRequesterSkipSetting(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	s := &studio{langs: langs, cfg: langs.load(), qq: music.NewQQ(), player: &player.Player{}}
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
	for _, want := range []bool{true, false} {
		pos := f32.Pt(float32(sz.X-68), 226)
		r.Queue(pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: pos}, pointer.Event{Kind: pointer.Release, Position: pos})
		render()
		if s.cfg.RequesterSkip != want || langs.load().RequesterSkip != want || s.cfg.Offscreen {
			t.Fatal("主动切歌开关状态错误", want)
		}
	}
}

type chatSongs struct{}

func (chatSongs) ID() string { return "chat" }
func (chatSongs) Search(_ context.Context, query string) ([]music.Song, error) {
	return []music.Song{{Source: "chat", Title: query}}, nil
}
func (chatSongs) Stream(_ context.Context, song music.Song) (string, error) { return song.Title, nil }
func (chatSongs) Lyrics(_ context.Context, s music.Song) (string, error) {
	if s.Title == "第一首" {
		return "[00:00]<00:00>春<00:02>天<00:03>", nil
	}
	return "", nil
}

func TestRequesterSkip(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		s := &studio{ctx: ctx, langs: langs, cfg: langs.load()}
		s.player = player.New(ctx, chatSongs{}, func(ctx context.Context, _ string, _ func() (bool, float64), progress func(time.Duration)) error {
			progress(time.Second)
			<-ctx.Done()
			return ctx.Err()
		}, s.refresh, chatSongs{})
		if s.cfg.RequesterSkip {
			t.Fatal("主动切歌默认应关闭")
		}
		s.receiveChat(ctx, 12, "听***", "点歌 第一首")
		s.receiveChat(ctx, 23, "听***", "点歌第二首")
		s.player.Request(ctx, "", "主播歌曲")
		s.receiveChat(ctx, 0, "听***", "点歌匿名歌曲")
		check := func(title string) {
			t.Helper()
			synctest.Wait()
			if got := s.player.Snapshot().Current.Title; got != title {
				t.Fatalf("当前 %q，期望 %q", got, title)
			}
		}
		check("第一首")
		s.receiveChat(ctx, 12, "听***", "切歌")
		check("第一首")
		cfg := s.cfg
		cfg.RequesterSkip = true
		s.configure(cfg, true)
		if !langs.load().RequesterSkip {
			t.Fatal("未记住主动切歌设置")
		}
		s.receiveChat(ctx, 23, "听***", "切歌")
		s.receiveChat(ctx, 0, "听***", "切歌")
		s.receiveChat(ctx, 12, "听***", "别切歌")
		s.receiveChat(ctx, 12, "听***", "切歌吧")
		old, disconnect := context.WithCancel(ctx)
		disconnect()
		s.receiveChat(old, 12, "听***", "切歌")
		check("第一首")
		s.player.Pause()
		time.Sleep(time.Second)
		if paused := s.player.Snapshot(); !paused.Paused || paused.SungRunes() != 0.5 {
			t.Fatal("暂停期间歌词未停在音频位置", paused)
		}
		s.receiveChat(ctx, 12, "新昵称", "　切歌 ")
		check("第二首")
		if next := s.player.Snapshot(); next.Paused || next.Lyric != "" || len(next.LyricTiming) != 0 {
			t.Fatal("切歌后残留上一首的歌词或暂停状态", next)
		}
		s.receiveChat(ctx, 12, "听***", "切歌")
		check("第二首")
		s.receiveChat(ctx, 23, "听***", "切歌")
		check("主播歌曲")
		s.receiveChat(ctx, 23, "主播", "切歌")
		check("主播歌曲")
		// Exercise the actual admin button with requester skipping on and off.
		v := newView(s, s.snapshot())
		adminNext := func() {
			var ops op.Ops
			var r input.Router
			v.next.Click()
			v.console(C{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(minimumSize[admin]), Now: time.Now()}, s.snapshot())
		}
		adminNext()
		check("匿名歌曲")
		s.receiveChat(ctx, 0, "听***", "切歌")
		check("匿名歌曲")
		cfg.RequesterSkip = false
		s.configure(cfg, true)
		adminNext()
		check("")
		if s.chat.commands != 3 {
			t.Fatal("切歌不应计入点歌数", s.chat)
		}
	})
}

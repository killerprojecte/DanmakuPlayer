package main

import (
	"context"
	"errors"
	"image"
	"strconv"
	"strings"
	"sync"
	"time"

	"danmakuplayer/internal/bili"
	"danmakuplayer/internal/music"
	"danmakuplayer/internal/player"
	"gioui.org/app"
	"gioui.org/op"
	"gioui.org/unit"
)

type surface int

const (
	admin surface = iota
	playing
	queue
)

type chatStats struct {
	received, commands, retries int
	limitCode                   int
	retryAt                     time.Time
}
type studio struct {
	ctx            context.Context
	langs          languages
	player         *player.Player
	playback       *playbackProcess
	mu             sync.Mutex
	cfg            settings
	controller     *app.Window
	outputs        [3]*broadcastWindow
	sizes          [3]image.Point
	saveTimer      *time.Timer
	exiting        bool
	connection     string
	chat           chatStats
	chatTimer      *time.Timer
	leave          context.CancelFunc
	warning        string
	until          time.Time
	bili           bili.Account
	biliMessage    string
	roomID         int64
	qq             music.QQSource
	netease        music.NeteaseSource
	sources        *music.Registry
	systemDark     bool
	sessionMessage string
	neteaseMessage string
	refreshing     bool
	accountEpoch   uint64
}

func (s *studio) refresh() {
	s.mu.Lock()
	controller, outputs := s.controller, s.outputs
	s.mu.Unlock()
	if s.playback != nil {
		s.playback.refresh()
	}
	if controller != nil {
		controller.Invalidate()
	}
	for _, output := range outputs {
		if output != nil {
			output.invalidate()
		}
	}
}
func (s *studio) warn(key string) {
	s.mu.Lock()
	s.warning = key
	s.until = time.Now().Add(5 * time.Second)
	s.mu.Unlock()
	s.refresh()
}
func (s *studio) configure(cfg settings, save bool) {
	cfg.normalizeSources()
	s.mu.Lock()
	cfg.Windows = s.cfg.Windows
	s.cfg = cfg.cloneSources()
	var err error
	if save {
		err = s.cfg.save()
	}
	s.mu.Unlock()
	if s.sources != nil {
		s.sources.Configure(cfg.SourceOrder, cfg.DisabledSources)
		for _, id := range cfg.SourceOrder {
			s.sources.SetSourceQuality(id, cfg.sourceQuality(id))
		}
	} else if s.qq != nil {
		s.qq.SetQuality(cfg.sourceQuality(music.SourceIDQQ))
	}
	if err != nil {
		s.warn("saveError")
	}
	s.refresh()
}
func (s *studio) connect(room string) {
	s.mu.Lock()
	if s.leave != nil {
		s.leave()
		s.leave = nil
		s.connection = "offline"
		s.mu.Unlock()
		s.refresh()
		return
	}
	id, err := strconv.ParseInt(strings.TrimSpace(room), 10, 64)
	if err != nil || id <= 0 {
		s.mu.Unlock()
		s.warn("invalidRoom")
		return
	}
	s.roomID = id
	s.startChatLocked()
	s.chat = chatStats{}
	cfg := s.cfg
	cfg.Room = room
	s.warning = ""
	s.mu.Unlock()
	s.configure(cfg, true)
}

func (s *studio) startChatLocked() {
	ctx, cancel := context.WithCancel(s.ctx)
	s.leave = cancel
	s.connection = "connecting"
	go s.bili.Run(ctx, s.roomID, func(state string, err error) {
		s.mu.Lock()
		if ctx.Err() == nil {
			if state == "deviceNotSaved" {
				s.biliMessage = "biliDeviceNotSaved"
			} else if state == "expired" {
				s.biliMessage = "biliExpired"
				s.warning = "biliExpired"
				s.until = time.Now().Add(5 * time.Second)
			} else {
				s.connection = state
			}
			if state == "retrying" {
				s.chat.retries++
				s.chat.retryAt = time.Time{}
				var limit *bili.Restriction
				if errors.As(err, &limit) {
					s.chat.limitCode = limit.Code
					s.chat.retryAt = time.Now().Add(limit.RetryAfter)
				}
			}
		}
		s.mu.Unlock()
		s.refresh()
	}, func(uid uint64, user, text string) {
		s.receiveChat(ctx, uid, user, text)
	})
}

func (s *studio) chatAccountChanged(hint string) {
	s.mu.Lock()
	s.biliMessage = hint
	if s.leave != nil {
		s.leave()
		s.startChatLocked()
	}
	s.mu.Unlock()
	s.refresh()
}

func (s *studio) receiveChat(ctx context.Context, uid uint64, user, text string) {
	s.mu.Lock()
	if ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	skip := s.cfg.RequesterSkip && strings.TrimSpace(text) == "切歌"
	var q string
	if !skip {
		q = player.Command(text, s.cfg.Prefix)
	}
	if user == "" {
		user = s.langs.packs[s.cfg.Locale].t("guest")
	}
	s.chat.received++
	if q != "" {
		s.chat.commands++
	}
	// Batch busy-room updates without invalidating either broadcast surface.
	if s.chatTimer == nil {
		s.chatTimer = time.AfterFunc(400*time.Millisecond, func() {
			s.mu.Lock()
			w := s.controller
			s.chatTimer = nil
			s.mu.Unlock()
			if w != nil {
				w.Invalidate()
			}
		})
	}
	s.mu.Unlock()
	if skip {
		s.player.SkipByRequester(ctx, uid)
	} else if q != "" {
		s.player.RequestFrom(ctx, uid, user, q)
	}
}

type frame struct {
	settings
	messages
	player.State
	connection, warning string
	chat                chatStats
	open                [3]bool
	sizes               [3]image.Point
	dark                bool
	sessionMessage      string
	neteaseMessage      string
	biliMessage         string
	refreshing          bool
	previewFailure      bool
}

func (s *studio) snapshot() frame {
	f := frame{State: s.player.Snapshot()}
	s.mu.Lock()
	defer s.mu.Unlock()
	f.settings = s.cfg.cloneSources()
	f.Scenes[playing] = s.cfg.Scenes[playing].clone()
	f.Scenes[queue] = s.cfg.Scenes[queue].clone()
	f.dark = f.settings.darkMode(s.systemDark)
	f.sessionMessage, f.refreshing = s.sessionMessage, s.refreshing
	f.neteaseMessage = s.neteaseMessage
	f.biliMessage = s.biliMessage
	f.messages = s.langs.packs[f.Locale]
	f.connection = s.connection
	f.chat = s.chat
	if time.Now().Before(s.until) {
		f.warning = s.warning
	}
	for k, state := range s.cfg.Windows {
		f.open[k] = state.Open
	}
	f.sizes = s.sizes
	return f
}

func (s *studio) manageWindow() {
	w := new(app.Window)
	f := s.snapshot()
	v := newView(s, f)
	title := f.t("adminTitle")
	sz := f.windowSize(admin)
	minSize := minimumSize[admin]
	w.Option(app.Title(title), app.Size(unit.Dp(sz.X), unit.Dp(sz.Y)), app.MinSize(unit.Dp(minSize.X), unit.Dp(minSize.Y)))
	s.mu.Lock()
	s.controller = w
	s.mu.Unlock()
	var ops op.Ops
	var hwnd uintptr
	var captionSet, captionDark bool
	for {
		switch ev := w.Event().(type) {
		case app.Win32ViewEvent:
			hwnd = ev.HWND
			setWindowIcon(hwnd)
		case app.DestroyEvent:
			s.mu.Lock()
			s.controller = nil
			s.exiting = true
			if s.saveTimer != nil {
				s.saveTimer.Stop()
			}
			err := s.cfg.save()
			s.mu.Unlock()
			if err != nil {
				showError(err)
			}
			if ev.Err != nil {
				showError(ev.Err)
			}
			return
		case app.FrameEvent:
			g := app.NewContext(&ops, ev)
			if hwnd != 0 && normalWindow(hwnd) {
				width, height := size(g)
				s.rememberSize(admin, image.Pt(width, height), true)
			}
			f := s.snapshot()
			v.applyTheme(f.dark)
			if hwnd != 0 && (!captionSet || captionDark != f.dark) {
				titleBar(hwnd, f.dark)
				captionSet, captionDark = true, f.dark
			}
			v.manage(g, f)
			if !f.Notice.Until.IsZero() {
				g.Execute(op.InvalidateCmd{At: f.Notice.Until})
			}
			ev.Frame(g.Ops)
			if next := f.t("adminTitle"); next != title {
				title = next
				w.Option(app.Title(title))
			}
		}
	}
}

package main

import (
	"bytes"
	"context"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"danmakuplayer/internal/audio"
	"danmakuplayer/internal/player"
)

// OBS follows the process owning the selected HWND. Keep the playback window
// and audio device together even when the controller closes/reopens the view.
// Only inherited pipes carry playback data; no listening socket or URL in argv.
const playbackMode = "DANMAKUPLAYER_PLAYBACK"

var emptySceneJSON = []byte("{}")

// Gob flattens pointers and omits zero fields. Keep the scene's JSON encoding
// so explicit overrides like X=0 and Hidden=false remain distinct from nil.
func (s sceneOverride) GobEncode() ([]byte, error) {
	if s.Appearance == "" && len(s.Order) == 0 && len(s.Layers) == 0 {
		return emptySceneJSON, nil
	}
	return json.Marshal(s)
}

func (s *sceneOverride) GobDecode(data []byte) error {
	if len(data) == 0 || len(data) == 2 && data[0] == '{' && data[1] == '}' {
		*s = sceneOverride{}
		return nil
	}
	*s = sceneOverride{}
	return json.Unmarshal(data, s)
}

type playbackFrame struct {
	Locale, Prefix             string
	Window                     windowState
	Offscreen, Dark            bool
	Style                      playingStyle
	Scene                      sceneOverride
	Custom                     [3]customPalette
	Number, Duration           int
	Title, Artist, User, Lyric string
	LyricTiming                []player.LyricPoint
	Ready, Paused              bool
	Elapsed                    time.Duration
	Notice, Failure            player.Notice
	CoverChanged               bool
	Cover                      *image.RGBA
}
type audioControls struct {
	Paused bool
	Volume float64
}
type playbackCommand struct {
	Frame    *playbackFrame
	URL      string
	Offset   time.Duration
	Controls *audioControls
	Stop     bool
}
type playbackEvent struct {
	Ready, Closed, MoveFailed bool
	Size                      image.Point
	Normal                    bool
	Elapsed                   time.Duration
	Done, Failed              bool
}

// Only run owns the child and current stream. A child dying is not a song
// completion: keep this request until the replacement finishes or we skip it.
type playbackProcess struct {
	wake     chan struct{}
	ready    chan struct{}
	done     chan struct{}
	requests chan *playRequest
	launch   func(context.Context) (*exec.Cmd, error)
}

type playRequest struct {
	ctx      context.Context
	url      string
	controls func() (bool, float64)
	progress func(time.Duration)
	result   chan error
	offset   time.Duration
}

func newPlayback() *playbackProcess {
	return &playbackProcess{wake: make(chan struct{}, 1), ready: make(chan struct{}), done: make(chan struct{}), requests: make(chan *playRequest), launch: playbackCommandForChild}
}

func playbackCommandForChild(ctx context.Context) (*exec.Cmd, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, exe)
	cmd.Env = append(os.Environ(), playbackMode+"=1")
	return cmd, nil
}

// Discard stderr after classifying a crash; neither stack arguments nor
// signed music URLs belong in a diagnostic file.
type crashReport struct{ kind string }

func (r *crashReport) Write(data []byte) (int, error) {
	if r.kind == "" && (bytes.Contains(data, []byte("panic:")) || bytes.Contains(data, []byte("fatal error:"))) {
		r.kind = "runtime"
	}
	if r.kind == "runtime" {
		for _, name := range []string{"internal/audio", "go-mp3", "mewkiz/flac", "ebitengine/oto", "gioui.org", "main.(*broadcastWindow)", "main.(*view)", "main.runPlayback"} {
			if bytes.Contains(data, []byte(name)) {
				r.kind = name
				break
			}
		}
	}
	return len(data), nil
}

func recordPlaybackExit(stage string, code int, kind string) {
	path, err := settingsPath()
	if err != nil {
		return
	}
	dir := filepath.Dir(path)
	if os.MkdirAll(dir, 0700) != nil {
		return
	}
	// Keep only the most recent failure.
	line := fmt.Sprintf("%s stage=%s exit=%d component=%s\n", time.Now().Format(time.RFC3339), stage, code, kind)
	_ = os.WriteFile(filepath.Join(dir, "playback-exit.log"), []byte(line), 0600)
}
func (p *playbackProcess) refresh() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *playbackProcess) run(s *studio) {
	defer close(p.done)
	var active *playRequest
	failures := 0
	for s.ctx.Err() == nil {
		started := time.Now()
		stage, code, kind := p.serve(s, &active)
		if s.ctx.Err() != nil {
			return
		}
		recordPlaybackExit(stage, code, kind)
		if time.Since(started) > 30*time.Second {
			failures = 0
		}
		failures++
		if failures == 1 {
			continue
		}
		if failures == 3 {
			s.warn("playbackLost")
		}
		// Avoid a tight spawn loop when a device or binary is unavailable.
		delay := time.Second << min(failures-2, 5)
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (p *playbackProcess) serve(s *studio, active **playRequest) (string, int, string) {
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	cmd, err := p.launch(ctx)
	if err != nil {
		return "launch", -1, ""
	}
	var report crashReport
	cmd.Stderr = &report
	in, err := cmd.StdinPipe()
	if err != nil {
		return "stdin", -1, ""
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "stdout", -1, ""
	}
	if cmd.Start() != nil {
		return "start", -1, ""
	}
	events := make(chan playbackEvent, 8)
	var readErr error
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer close(events)
		dec := gob.NewDecoder(out)
		for {
			var e playbackEvent
			if readErr = dec.Decode(&e); readErr != nil {
				return
			}
			select {
			case events <- e:
			case <-ctx.Done():
				return
			}
		}
	}()
	stage := p.exchange(s, active, gob.NewEncoder(in), events)
	in.Close()
	if stage != "exit" || !errors.Is(readErr, io.EOF) {
		if stage == "exit" {
			stage = "decode"
		}
		cancel()
	}
	<-readDone
	_ = cmd.Wait()
	return stage, cmd.ProcessState.ExitCode(), report.kind
}

func (p *playbackProcess) exchange(s *studio, active **playRequest, enc *gob.Encoder, events <-chan playbackEvent) string {
	var cover image.Image
	var last audioControls
	var ready, playingAudio, stopping bool
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	p.refresh()
	for {
		var requests <-chan *playRequest
		var skip <-chan struct{}
		var update <-chan time.Time
		song := *active
		if song == nil {
			requests = p.requests
		} else if !stopping {
			skip = song.ctx.Done()
			if ready && !playingAudio && song.ctx.Err() == nil {
				last.Paused, last.Volume = song.controls()
				if enc.Encode(playbackCommand{URL: song.url, Offset: song.offset, Controls: &last}) != nil {
					return "stream"
				}
				playingAudio = true
			}
			if playingAudio {
				update = tick.C
			}
		}
		select {
		case <-s.ctx.Done():
			return "shutdown"
		case req := <-requests:
			*active = req
		case <-skip:
			if !playingAudio {
				song.result <- song.ctx.Err()
				*active = nil
				continue
			}
			if enc.Encode(playbackCommand{Stop: true}) != nil {
				return "stop"
			}
			stopping = true
		case <-update:
			paused, volume := song.controls()
			if c := (audioControls{paused, volume}); c != last {
				if enc.Encode(playbackCommand{Controls: &c}) != nil {
					return "controls"
				}
				last = c
			}
		case <-p.wake:
			f := s.snapshot()
			t := f.Current
			state := playbackFrame{
				Locale: f.Locale, Prefix: f.Prefix, Window: f.Windows[playing], Offscreen: f.Offscreen,
				Dark: f.windowDark(playing), Style: f.Playing, Scene: f.Scenes[playing].clone(), Custom: f.Custom,
				Number: t.Number, Duration: t.Duration, Title: t.Title, Artist: t.Artist, User: t.User,
				Lyric: f.Lyric, LyricTiming: f.LyricTiming, Ready: f.Ready, Paused: f.Paused,
				Elapsed: f.Elapsed, Notice: f.Notice, Failure: f.Failure,
			}
			if !state.Window.Open {
				f.Cover = nil
			}
			if f.Cover != cover {
				cover = f.Cover
				state.CoverChanged = true
				if cover != nil {
					r := cover.Bounds()
					state.Cover = image.NewRGBA(image.Rectangle{Max: r.Size()})
					draw.Draw(state.Cover, state.Cover.Bounds(), cover, r.Min, draw.Src)
				}
			}
			if enc.Encode(playbackCommand{Frame: &state}) != nil {
				return "frame"
			}
		case e, ok := <-events:
			if !ok {
				return "exit"
			}
			switch {
			case e.Ready:
				ready = true
				select {
				case <-p.ready:
				default:
					close(p.ready)
				}
			case e.Closed:
				s.outputClosed(playing)
			case e.MoveFailed:
				s.warn("moveFailed")
			case e.Size.X != 0:
				s.rememberSize(playing, e.Size, e.Normal)
			case !playingAudio:
				// No stream is attached to this child yet.
			case e.Done:
				err := song.ctx.Err()
				if err == nil && e.Failed {
					err = errors.New("音频播放失败")
				}
				song.result <- err
				*active = nil
				playingAudio, stopping = false, false
			case !stopping && song.ctx.Err() == nil:
				song.offset = e.Elapsed
				song.progress(e.Elapsed)
			}
		}
	}
}

func (p *playbackProcess) play(ctx context.Context, url string, controls func() (bool, float64), progress func(time.Duration)) error {
	song := &playRequest{ctx: ctx, url: url, controls: controls, progress: progress, result: make(chan error, 1)}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.done:
		return io.ErrClosedPipe
	case p.requests <- song:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.done:
		return io.ErrClosedPipe
	case err := <-song.result:
		return err
	}
}

// The playback process has no access to controller state, login UI or settings files.
type playbackHost struct {
	mu       sync.Mutex
	current  frame
	controls audioControls
	window   *broadcastWindow
	enc      *gob.Encoder
}

func (h *playbackHost) snapshot() frame {
	h.mu.Lock()
	defer h.mu.Unlock()
	f := h.current
	if time.Now().After(f.Notice.Until) {
		f.Notice = player.Notice{}
	}
	return f
}
func (h *playbackHost) rememberSize(_ surface, size image.Point, normal bool) {
	h.enc.Encode(playbackEvent{Size: size, Normal: normal})
}
func (h *playbackHost) outputClosed(_ surface) {
	h.mu.Lock()
	h.window = nil
	h.current.Windows[playing].Open = false
	h.mu.Unlock()
	h.enc.Encode(playbackEvent{Closed: true})
}
func (h *playbackHost) warn(_ string) { h.enc.Encode(playbackEvent{MoveFailed: true}) }
func (h *playbackHost) update(l languages, state playbackFrame) {
	h.mu.Lock()
	f := &h.current
	f.Locale, f.Prefix, f.dark, f.Offscreen = state.Locale, state.Prefix, state.Dark, state.Offscreen
	f.messages = l.packs[f.Locale]
	f.Windows[playing] = state.Window
	f.Playing, f.Custom = state.Style, state.Custom
	f.Scenes[playing] = state.Scene.clone()
	f.Current.Number, f.Current.Duration = state.Number, state.Duration
	f.Current.Title, f.Current.Artist, f.Current.User = state.Title, state.Artist, state.User
	f.Lyric, f.Ready, f.Paused, f.Elapsed = state.Lyric, state.Ready, state.Paused, state.Elapsed
	f.LyricTiming = state.LyricTiming
	f.Notice, f.Failure = state.Notice, state.Failure
	if state.CoverChanged {
		f.Cover = nil
		if state.Cover != nil {
			f.Cover = state.Cover
		}
	}
	b := h.window
	create := b == nil && state.Window.Open
	if create {
		b = &broadcastWindow{s: h, kind: playing, ready: make(chan struct{})}
		h.window = b
	}
	h.mu.Unlock()
	if create {
		go b.run()
		<-b.ready
	} else if b != nil {
		b.invalidate()
	}
}
func runPlayback(l languages) {
	h := &playbackHost{enc: gob.NewEncoder(os.Stdout)}
	dec := gob.NewDecoder(os.Stdin)
	var stop context.CancelFunc
	first := true
	for {
		var cmd playbackCommand
		if err := dec.Decode(&cmd); err != nil {
			if !errors.Is(err, io.EOF) {
				// Distinguish damaged commands from normal controller shutdown.
				os.Exit(3)
			}
			return
		}
		if cmd.Frame != nil {
			h.update(l, *cmd.Frame)
			if first {
				first = false
				h.enc.Encode(playbackEvent{Ready: true})
			}
			continue
		}
		if cmd.Controls != nil {
			h.mu.Lock()
			h.controls = *cmd.Controls
			h.mu.Unlock()
		}
		if cmd.Stop && stop != nil {
			stop()
		}
		if cmd.URL != "" {
			ctx, cancel := context.WithCancel(context.Background())
			stop = cancel
			go func() {
				defer cancel()
				err := audio.PlayFrom(ctx, cmd.URL, cmd.Offset, func() (bool, float64) { h.mu.Lock(); defer h.mu.Unlock(); return h.controls.Paused, h.controls.Volume }, func(d time.Duration) {
					h.mu.Lock()
					h.current.Elapsed = d
					h.mu.Unlock()
					h.enc.Encode(playbackEvent{Elapsed: d})
				})
				h.enc.Encode(playbackEvent{Done: true, Failed: err != nil})
			}()
		}
	}
}

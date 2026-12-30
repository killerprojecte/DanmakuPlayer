package main

import (
	"image"
	"time"
)

// Persist client sizes in dp. A maximized window is a preview size only;
// restoring it must not overwrite the last size chosen by dragging a border.
type windowState struct {
	Width, Height int
	Open          bool `json:",omitempty"`
}

var minimumSize = [3]image.Point{admin: {X: 750, Y: 560}, playing: {X: 336, Y: 146}, queue: {X: 260, Y: 172}}

func (cfg *settings) normalizeWindows() {
	defaults := [3]image.Point{admin: {X: 900, Y: 708}, playing: {X: 520, Y: 180}, queue: {X: cfg.List.Width, Y: cfg.List.Height}}
	for k, sz := range defaults {
		w := &cfg.Windows[k]
		if w.Width < minimumSize[k].X || w.Width > 16384 {
			w.Width = sz.X
		}
		if w.Height < minimumSize[k].Y || w.Height > 16384 {
			w.Height = sz.Y
		}
	}
}

func (f frame) windowSize(k surface) image.Point {
	if sz := f.sizes[k]; f.open[k] && sz.X > 0 && sz.Y > 0 {
		return sz
	}
	state := f.Windows[k]
	return image.Pt(state.Width, state.Height)
}

func (s *studio) rememberSize(k surface, size image.Point, normal bool) {
	if size.X < minimumSize[k].X || size.Y < minimumSize[k].Y {
		return
	}
	s.mu.Lock()
	if s.exiting || s.sizes[k] == size && !normal {
		s.mu.Unlock()
		return
	}
	changed := s.sizes[k] != size
	s.sizes[k] = size
	state := &s.cfg.Windows[k]
	if normal && (state.Width != size.X || state.Height != size.Y) {
		state.Width, state.Height = size.X, size.Y
		s.scheduleSaveLocked()
	}
	controller := s.controller
	s.mu.Unlock()
	if changed && k != admin && controller != nil {
		controller.Invalidate()
	}
}

// Coalesce border dragging. Every writer takes mu and writes the latest state;
// the controller flushes synchronously on exit even if this timer hasn't fired.
func (s *studio) scheduleSaveLocked() {
	const delay = 300 * time.Millisecond
	if s.saveTimer != nil {
		s.saveTimer.Reset(delay)
		return
	}
	s.saveTimer = time.AfterFunc(delay, func() {
		s.mu.Lock()
		var err error
		if !s.exiting {
			err = s.cfg.save()
		}
		s.mu.Unlock()
		if err != nil {
			s.warn("saveError")
		}
	})
}

func (s *studio) applyStyle(draft settings) error {
	s.mu.Lock()
	next := s.cfg
	next.Playing, next.List, next.Custom, next.Seconds = draft.Playing, draft.List, draft.Custom, draft.Seconds
	next.Scenes[playing] = draft.Scenes[playing].clone()
	next.Scenes[queue] = draft.Scenes[queue].clone()
	err := next.save()
	if err == nil {
		s.cfg = next
	}
	s.mu.Unlock()
	if err == nil {
		s.refresh()
	}
	return err
}

func (s *studio) restoreOutputs() {
	select {
	case <-s.playback.ready:
	case <-s.ctx.Done():
		return
	case <-time.After(3 * time.Second):
		// A slow or restarting playback process must not block the controller.
	}
	s.mu.Lock()
	open := s.cfg.Windows[queue].Open
	s.mu.Unlock()
	if open {
		<-s.openOutput(queue)
	}
}

func (s *studio) openOutput(k surface) <-chan struct{} {
	b := &broadcastWindow{s: s, kind: k, ready: make(chan struct{})}
	s.mu.Lock()
	s.outputs[k] = b
	if !s.cfg.Windows[k].Open {
		s.cfg.Windows[k].Open = true
		s.scheduleSaveLocked()
	}
	s.mu.Unlock()
	go b.run()
	s.refresh()
	return b.ready
}

func (s *studio) toggle(k surface) {
	s.mu.Lock()
	if k == playing || s.outputs[k] != nil {
		s.cfg.Windows[k].Open = !s.cfg.Windows[k].Open
		s.scheduleSaveLocked()
		s.mu.Unlock()
		s.refresh()
		return
	}
	s.mu.Unlock()
	s.openOutput(k)
}

func (s *studio) outputClosed(k surface) {
	s.mu.Lock()
	s.outputs[k] = nil
	s.sizes[k] = image.Point{}
	if !s.exiting {
		s.cfg.Windows[k].Open = false
		s.scheduleSaveLocked()
	}
	s.mu.Unlock()
	s.refresh()
}

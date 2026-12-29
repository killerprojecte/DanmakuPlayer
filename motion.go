package main

import (
	"math"
	"time"

	"gioui.org/op"
)

// Drive the meter from the playback clock: a stalled stream cannot animate ahead.
func playingBars(g C, x, y int, f frame, p palette) {
	if !f.Ready || f.Paused {
		bars(g, x, y, p.detail)
		return
	}
	for i := range 5 {
		phase := f.Elapsed.Seconds()*7 + float64(i)*1.3
		height := int(14 + 7*math.Sin(phase) + 3*math.Sin(phase*1.7))
		box(g, x+i*5, y+(24-height)/2, 3, height, 2, p.accent)
	}
	g.Execute(op.InvalidateCmd{At: g.Now.Add(time.Second / 15)})
}

const (
	badgeOut = 120 * time.Millisecond
	badgeIn  = 180 * time.Millisecond
)

type badgeMotion struct {
	from, to badgeContent
	changed  time.Time
}

type badgePose struct {
	content  badgeContent
	alpha    float32
	dy       int
	moving   bool
	progress float32
}

func smooth(t float32) float32 {
	t = min(1, max(0, t))
	return t * t * (3 - 2*t)
}

// The old badge disappears before the new one enters the same slot. Keep the
// duration independent of playback, so paused and idle windows animate too.
func (m *badgeMotion) advance(now time.Time, target badgeContent, showUser bool) badgePose {
	if m.changed.IsZero() {
		m.to, m.changed = target, now.Add(-badgeIn)
	}
	if m.to != target {
		m.from, m.to, m.changed = m.to, target, now
	}
	if !showUser && !m.from.failure {
		m.from = badgeContent{} // privacy changes must not fade the old name out
	}
	var out, in time.Duration
	if m.from.text != "" {
		out = badgeOut
	}
	if m.to.text != "" {
		in = badgeIn
	}
	elapsed := now.Sub(m.changed)
	if elapsed >= out+in {
		m.from = badgeContent{}
		return badgePose{content: target, alpha: 1}
	}
	p := badgePose{moving: true, progress: smooth(float32(elapsed) / float32(out+in))}
	if elapsed < out {
		p.content = m.from
		p.alpha = 1 - smooth(float32(elapsed)/float32(out))
		p.dy = -int(math.Round(5 * float64(1-p.alpha)))
	} else {
		p.content = m.to
		p.alpha = smooth(float32(elapsed-out) / float32(in))
		p.dy = int(math.Round(5 * float64(1-p.alpha)))
	}
	return p
}

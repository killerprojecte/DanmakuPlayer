package main

import (
	"time"

	"gioui.org/layout"
	"gioui.org/op/clip"
)

func (f frame) user(s string) string {
	if s == "" {
		return f.t("host")
	}
	return s
}
func (f frame) trackInfo(artist bool) (string, string, string) {
	t := f.Current
	if t.Number == 0 {
		return f.t("idle"), f.t("idleTitle"), f.t("instruction", f.Prefix)
	}
	status := "playing"
	if f.Paused {
		status = "paused"
	} else if !f.Ready {
		status = "buffering"
	}
	if !artist {
		t.Artist = ""
	}
	return f.t(status), t.Title, t.Artist
}
func (f frame) notice() (string, ink) {
	n := f.Notice
	c := lightColors.red
	if f.dark {
		c = darkColors.red
	}
	if n.Key == "accepted" {
		c = lightColors.green
		if f.dark {
			c = darkColors.green
		}
	}
	return f.t(n.Key, f.user(n.User), n.Title), c
}

const (
	classic = iota
	vinyl
	typography
)

const maxPlayingFont = 36
const maxLyricFont = 24

type playingStyle struct {
	Theme, Layout, Font, LyricFont int
	Artist, User, Progress, Lyric  bool
}

func defaultPlayingStyle() playingStyle {
	return playingStyle{Font: 26, LyricFont: 17, Artist: true, User: true, Progress: true, Lyric: true}
}

func (s *playingStyle) normalize() {
	if *s == (playingStyle{}) {
		*s = defaultPlayingStyle()
	}
	if s.Layout < classic || s.Layout > typography {
		s.Layout = classic
	}
	s.Font = max(minFontSize, min(maxPlayingFont, s.Font))
	s.LyricFont = max(minFontSize, min(maxLyricFont, s.LyricFont))
}

func (v *view) onAir(g C, f frame) {
	v.drawPlaying(g, f, true)
}

func (v *view) drawPlaying(g C, f frame, live bool) {
	w, h := size(g)
	s := f.Playing
	p := f.palette(s.Theme)
	defer outputBackground(g, p).Pop()
	status, title, detail := f.trackInfo(s.Artist)
	if f.Current.Number == 0 && s.Lyric {
		detail = ""
	}
	bottom := h - 6
	if s.Lyric {
		line, c := f.Lyric, p.title
		if line == "" {
			line, c = f.t("instruction", f.Prefix), p.secondary
		}
		if f.Lyric == "" && f.Notice.Key == "accepted" && s.User && f.Failure.Key == "" {
			line, _ = f.notice()
			c = p.accent
		}
		lh := s.LyricFont + 12
		bottom -= lh
		if f.Lyric != "" && len(f.LyricTiming) > 1 {
			at(g, 12, bottom, w-24, lh, func(g C) {
				v.karaoke(g, f.Lyric, s.LyricFont, f.SungRunes(), p)
			})
		} else {
			v.center(g, 12, bottom, w-24, lh, s.LyricFont, c, true, line)
		}
	}
	if s.Progress {
		bottom -= 25
		v.progress(g, f, 16, bottom+11, w-32, p)
	}

	pad := min(12, bottom/12)
	n := min(bottom-pad*2, w/4, 174)
	x, width, align := 16, w-32, layout.W
	switch s.Layout {
	case classic:
		v.artwork(g, x, (bottom-n)/2, n, f.Cover, f.dark)
		x += n + 16
		width -= n + 16
	case vinyl:
		v.record(g, f, w-n-16, (bottom-n)/2, n, p)
		width -= n + 16
	case typography:
		align = layout.Center
	}
	detailH := 0
	if detail != "" {
		detailH = 22
	}
	// Keep a small top inset for the badge even at minimum window height.
	titleH := min(s.Font+14, bottom-26-detailH-4)
	gap := min(12, max(0, (bottom-26-titleH-detailH-4)/4))
	y := (bottom - 26 - titleH - detailH - gap) / 2
	if detailH > 0 {
		y -= gap / 2
	}
	v.statusLine(g, f, playing, live, x, y, width, status, p)
	y += 26 + gap
	v.label(g, x, y, width, titleH, min(s.Font, titleH-5), p.title, true, align, title)
	if detailH > 0 {
		v.label(g, x, y+titleH+gap, width, detailH, min(14, s.Font), p.detail, false, align, detail)
	}
}

func (v *view) record(g C, f frame, x, y, n int, p palette) {
	box(g, x, y, n, n, n/2, rgb(0x201f2e))
	groove := white
	groove.A = 36
	for i := 3; i < n/5; i += 5 {
		box(g, x+i, y+i, n-2*i, n-2*i, n/2, groove)
		box(g, x+i+1, y+i+1, n-2*i-2, n-2*i-2, n/2, rgb(0x201f2e))
	}
	i := n / 5
	box(g, x+i-2, y+i-2, n-2*i+4, n-2*i+4, n/2, p.accent)
	defer clip.Ellipse(rect(g, x+i, y+i, n-2*i, n-2*i)).Push(g.Ops).Pop()
	v.artwork(g, x+i, y+i, n-2*i, f.Cover, f.dark)
}

type pager struct {
	index, step, capacity, seconds int
	next                           time.Time
}

func (p *pager) page(now time.Time, n, total, seconds int) (from, to, pages int) {
	pages = max(1, (total+n-1)/n)
	if p.capacity != n || p.seconds != seconds || pages == 1 || p.index >= pages {
		*p = pager{capacity: n, seconds: seconds, step: 1}
	}
	if pages > 1 {
		if !p.next.IsZero() && !now.Before(p.next) {
			if p.index == 0 {
				p.step = 1
			} else if p.index == pages-1 {
				p.step = -1
			}
			p.index += p.step
			p.next = time.Time{}
		}
		if p.next.IsZero() {
			p.next = now.Add(time.Duration(seconds) * time.Second)
		}
	}
	return p.index * n, min(total, (p.index+1)*n), pages
}

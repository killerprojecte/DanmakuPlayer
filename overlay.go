package main

import (
	"time"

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
	v.drawPlayingScene(g, f, live, nil)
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

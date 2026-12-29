package main

import (
	"fmt"

	"gioui.org/layout"
	"gioui.org/op"
)

type listStyle struct {
	Title                      string
	Width, Height, Font, Theme int
	User, Artist, Footer       bool
}

func defaultStyle() listStyle {
	return listStyle{Width: 370, Height: 410, Font: 16, User: true, Artist: true, Footer: true}
}
func (s *listStyle) normalize() {
	s.Width = max(260, min(s.Width, 900))
	s.Height = max(172, min(s.Height, 1000))
	s.Font = max(14, min(22, s.Font))
}
func (s listStyle) row() int {
	if !s.User && !s.Artist {
		return s.Font + 25
	}
	return 60 + (s.Font-16)*2
}
func (s listStyle) capacity(height int) int {
	if s.Footer {
		height -= 42
	}
	return max(1, (height-54)/s.row())
}

func (v *view) lineup(g C, f frame) {
	v.drawList(g, f, &v.pages)
}

func (v *view) drawList(g C, f frame, pages *pager) {
	w, h := size(g)
	s := f.List
	colors := f.palette(s.Theme)
	title := s.Title
	if title == "" {
		title = f.t("queue")
	}
	defer outputBackground(g, colors).Pop()
	live := pages != nil
	if !live {
		pages = &pager{}
	}
	from, to, count := pages.page(g.Now, s.capacity(h), len(f.Queue), f.Seconds)
	if live && count > 1 {
		g.Execute(op.InvalidateCmd{At: pages.next})
	}
	v.icon(g, 15, 14, 27, colors.accent, "queue")
	v.text(g, 51, 11, w-135, 32, 18, colors.title, true, title)
	right := f.t("count", len(f.Queue))
	page := fmt.Sprintf("%d / %d", pages.index+1, count)
	if !s.Footer && count > 1 {
		right = page
	}
	v.label(g, w-92, 12, 74, 30, 14, colors.accent, true, layout.E, right)
	divider := colors.detail
	divider.A = 34
	box(g, 16, 52, w-32, 1, 0, divider)
	if len(f.Queue) == 0 {
		v.center(g, 10, (h-22)/2, w-20, 30, 16, colors.detail, false, f.t("empty"))
	}
	row := s.row()
	for i := from; i < to; i++ {
		t := f.Queue[i]
		y := 54 + (i-from)*row
		c := colors.secondary
		if i == 0 {
			c = colors.accent
		}
		v.center(g, 8, y, 39, row, 15, c, true, fmt.Sprintf("%02d", i+1))
		width := w - 69
		if s.User {
			badge := v.makeBadge(g, badgeContent{text: f.user(t.User)}, colors.accent, width/2)
			width -= badge.width
			badge.draw(g, 53+width, y+(row-badgeHeight)/2)
			width -= 8
		}
		if !s.Artist || t.Artist == "" {
			v.text(g, 53, y, width, row, s.Font, colors.title, true, t.Title)
		} else {
			v.text(g, 53, y+3, width, row/2, s.Font, colors.title, true, t.Title)
			v.text(g, 53, y+row/2, width, row/2-5, 13+(s.Font-16)/2, colors.detail, false, t.Artist)
		}
		if i+1 < to {
			box(g, 53, y+row-1, w-69, 1, 0, divider)
		}
	}
	if !s.Footer {
		return
	}
	line, c := f.t("instruction", f.Prefix), colors.secondary
	if f.Notice.Key == "accepted" && s.User {
		line, _ = f.notice()
		c = colors.accent
	}
	shade := colors.secondary
	shade.A = 24
	box(g, 0, h-42, w, 42, 0, shade)
	v.text(g, 16, h-42, w-85, 42, 13, c, true, line)
	v.label(g, w-72, h-42, 56, 42, 13, colors.detail, false, layout.E, page)
}

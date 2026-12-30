package main

import (
	"fmt"

	"gioui.org/layout"
)

const minFontSize = 8
const maxListFont = 22
const maxFooterHeight = 80
const maxFooterFont = 24
const listHeaderHeight = 54

type listStyle struct {
	Title                      string
	Width, Height, Font, Theme int
	FooterHeight, FooterFont   int
	User, Artist, Footer       bool
}

func defaultStyle() listStyle {
	return listStyle{Width: 370, Height: 410, Font: 16, FooterHeight: 42, FooterFont: 13, User: true, Artist: true, Footer: true}
}
func (s *listStyle) normalize() {
	s.Width = max(260, min(s.Width, 900))
	s.Height = max(172, min(s.Height, 1000))
	s.Font = max(minFontSize, min(maxListFont, s.Font))
	s.FooterFont = max(minFontSize, min(maxFooterFont, s.FooterFont))
	s.FooterHeight = max(s.minFooterHeight(), min(maxFooterHeight, s.FooterHeight))
}
func (s listStyle) row() int {
	// Below the old minimum, reduce padding as well as glyph size. A
	// requester badge fits beside the title without reserving an artist line.
	if s.Font < 14 {
		if s.Artist {
			return 4*s.Font - 4
		}
		return 2*s.Font + 4
	}
	if !s.User && !s.Artist {
		return s.Font + 25
	}
	return 60 + (s.Font-16)*2
}
func (s listStyle) minFooterHeight() int {
	// Leave room for the line box even at the largest text size.
	return max(20, (3*s.FooterFont+1)/2)
}

func (s listStyle) footerHeight(height int) int {
	if !s.Footer {
		return 0
	}
	// A small broadcast window still needs room for one full song.
	return min(s.FooterHeight, max(0, height-listHeaderHeight-s.row()))
}

func (s listStyle) capacity(height int) int {
	return max(1, (height-listHeaderHeight-s.footerHeight(height))/s.row())
}

func (v *view) lineup(g C, f frame) {
	v.drawList(g, f, &v.pages)
}

func (v *view) drawList(g C, f frame, pages *pager) {
	v.drawListScene(g, f, pages, nil)
}

func (v *view) drawQueueRows(g C, f frame, s listStyle, colors palette, divider ink, r dpRect, from, to int) {
	x, top, w, h := r.intBox()
	if len(f.Queue) == 0 {
		v.center(g, x+10, top+(h-30)/2, w-20, 30, 16, colors.detail, false, f.t("empty"))
		return
	}
	row := s.row()
	left, numberSize, artistSize, badgeSize := 53, 15, 13+(s.Font-16)/2, 13
	if s.Font < 14 {
		left = 2*s.Font + 21
		numberSize = s.Font
		artistSize = max(minFontSize, s.Font-2)
		badgeSize = max(minFontSize, s.Font-1)
	}
	for i := from; i < to; i++ {
		t := f.Queue[i]
		y := top + (i-from)*row
		c := colors.secondary
		if i == 0 {
			c = colors.accent
		}
		v.center(g, x+5, y, left-8, row, numberSize, c, true, fmt.Sprintf("%02d", i+1))
		width := w - left - 16
		if s.User {
			badge := v.sizedBadge(g, badgeContent{text: f.user(t.User)}, colors.accent, width/2, badgeSize)
			width -= badge.width
			badge.draw(g, x+left+width, y+(row-badge.height)/2)
			width -= 8
		}
		if !s.Artist || t.Artist == "" {
			v.text(g, x+left, y, width, row, s.Font, colors.title, true, t.Title)
		} else {
			pad := min(3, s.Font-8)
			v.text(g, x+left, y+pad, width, row/2, s.Font, colors.title, true, t.Title)
			v.text(g, x+left, y+row/2, width, row/2-pad-2, artistSize, colors.detail, false, t.Artist)
		}
		if i+1 < to {
			box(g, x+left, y+row-1, w-left-16, 1, 0, divider)
		}
	}
}

func (v *view) drawQueueFooter(g C, f frame, layer resolvedLayer, colors palette, page string) {
	x, y, w, h := layer.Rect.intBox()
	if h <= 0 {
		return
	}
	line, c := f.t("instruction", f.Prefix), colors.secondary
	if f.Notice.Key == "accepted" && f.List.User {
		line, _ = f.notice()
		c = colors.accent
	}
	shade := colors.secondary
	shade.A = 24
	box(g, x, y, w, h, 0, shade)
	// Reserve enough room for all digits of the current page counter.
	pageWidth := max(56, (len(page)+1)*layer.Font*3/5)
	if layer.CustomGeom {
		pageWidth = min(w-32, pageWidth)
	}
	v.text(g, x+16, y, w-pageWidth-40, h, layer.Font, c, true, line)
	v.label(g, x+w-16-pageWidth, y, pageWidth, h, layer.Font, colors.detail, false, layout.E, page)
}

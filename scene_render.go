package main

import (
	"fmt"

	"gioui.org/op"
	"gioui.org/op/clip"
)

// Hits follow paint order, including hidden layers selected from the layer list.
func (l resolvedLayer) addHit(hits *[]layerHit) {
	if hits == nil {
		return
	}
	r := l.Rect
	if l.ID == layerQueueDivider && r.H < 12 {
		r.Y, r.H = r.cy()-6, 12
	}
	*hits = append(*hits, layerHit{ID: l.ID, Rect: r, Visible: l.Visible, Locked: l.Locked, CustomGeom: l.CustomGeom})
}

func sceneBackground(g C, p palette, bg resolvedLayer, hits *[]layerHit) clip.Stack {
	bg.addHit(hits)
	if !bg.Visible {
		p.start = p.end
	}
	return outputBackground(g, p)
}

func (v *view) drawPlayingScene(g C, f frame, live bool, hits *[]layerHit) {
	f.dark = f.windowDark(playing)
	w, h := size(g)
	s, scene := f.Playing, f.Scenes[playing]
	p := f.palette(s.Theme)
	// A layer override can also enable the artist on a template without it.
	artistHidden := scene.Layers[layerArtist].Hidden
	status, title, detail := f.trackInfo(s.Artist || artistHidden != nil && !*artistHidden)
	if f.Current.Number == 0 {
		// Without a lyric line the idle instructions occupy the detail slot.
		if s.Lyric {
			detail = ""
		} else {
			s.Artist = true
		}
	}
	base := defaultPlayingLayers(w, h, s, detail != "")
	layers := resolveLayerMap(base, scene, w, h)
	defer sceneBackground(g, p, layers[layerBg], hits).Pop()

	order := scene.resolvedOrder(playing)
	state, badge := layers[layerStatus], layers[layerBadge]
	// The legacy User switch only hides names. Explicitly hiding the layer
	// suppresses failure badges as well, including the outgoing animation.
	badgeEnabled := badge.Visible || scene.Layers[layerBadge].Hidden == nil
	if live && !badgeEnabled {
		v.badge = badgeMotion{}
	}
	f.Playing.User = badge.Visible
	paired := state.Visible && badgeEnabled && !state.CustomGeom && !badge.CustomGeom &&
		state.Font == 14 && badge.Font == 13 && state.Align == base[layerStatus].Align
	for i := 1; i < len(order); i++ { // Background is always first.
		id := order[i]
		l := layers[id]
		x, y, rw, rh := l.Rect.intBox()
		if id == layerStatus && paired && i+1 < len(order) && order[i+1] == layerBadge {
			statusRect, badgeRect := v.statusLine(g, f, playing, live, x, y, rw, status, p)
			l.Rect = statusRect
			l.addHit(hits)
			if badgeRect.W > 0 {
				badge.Rect = badgeRect
			} else {
				badge.Rect.X = min(statusRect.right()+10, state.Rect.right()-badge.Rect.W)
			}
			badge.addHit(hits)
			i++ // The next layer was drawn and measured along with the status.
			continue
		}
		l.addHit(hits)
		if !l.Visible && !(id == layerBadge && badgeEnabled) {
			continue
		}
		switch id {
		case layerCover, layerVinyl:
			n := min(rw, rh)
			x, y = x+(rw-n)/2, y+(rh-n)/2
			if id == layerCover {
				v.artwork(g, x, y, n, f.Cover, f.dark)
			} else {
				v.record(g, f, x, y, n, p)
			}
		case layerStatus:
			mask := clip.Rect(rect(g, x, y, rw, rh)).Push(g.Ops)
			v.drawStatusLayer(g, f, live, l, status, p)
			mask.Pop()
		case layerBadge:
			pose := v.badgeFrame(g, f, live, badge.Visible)
			b := v.sizedBadge(g, pose.content, p.accent, rw, l.Font)
			mask := clip.Rect(rect(g, x, y, rw, rh)).Push(g.Ops)
			b.drawPose(g, x+(rw-b.width)/2, y+(rh-b.height)/2+pose.dy, pose)
			mask.Pop()
		case layerTitle:
			sp := l.Font
			if !l.CustomGeom {
				sp = min(sp, rh-5)
			}
			v.label(g, x, y, rw, rh, sp, p.title, true, alignToDirection(l.Align), title)
		case layerArtist:
			if detail != "" {
				v.label(g, x, y, rw, rh, l.Font, p.detail, false, alignToDirection(l.Align), detail)
			}
		case layerProgress:
			v.progress(g, f, x, y+rh/2, rw, p)
		case layerLyric:
			v.drawLyricLayer(g, f, l, p)
		}
	}
}

func (v *view) drawLyricLayer(g C, f frame, l resolvedLayer, p palette) {
	x, y, w, h := l.Rect.intBox()
	align := alignToDirection(l.Align)
	if f.Lyric != "" && len(f.LyricTiming) > 1 {
		at(g, x, y, w, h, func(g C) {
			v.karaoke(g, f.Lyric, l.Font, f.SungRunes(), p, align)
		})
		return
	}
	line, c := f.Lyric, p.title
	if line == "" {
		line, c = f.t("instruction", f.Prefix), p.secondary
		if f.Notice.Key == "accepted" && f.Playing.User && f.Failure.Key == "" {
			line, _ = f.notice()
			c = p.accent
		}
	}
	v.label(g, x, y, w, h, l.Font, c, true, align, line)
}

func (v *view) drawListScene(g C, f frame, pages *pager, hits *[]layerHit) {
	f.dark = f.windowDark(queue)
	w, h := size(g)
	s, scene := f.List, f.Scenes[queue]
	colors := f.palette(s.Theme)
	// Row height also determines the maximum footer height in short windows.
	if font := scene.Layers[layerQueueList].Font; font != nil {
		s.Font = clampLayerFont(layerQueueList, *font)
	}
	base := defaultQueueLayers(w, h, s)
	layers := resolveLayerMap(base, scene, w, h)
	defer sceneBackground(g, colors, layers[layerBg], hits).Pop()

	list := layers[layerQueueList]
	_, _, _, lh := list.Rect.intBox()
	capN := max(1, lh/s.row())
	live := pages != nil
	if !live {
		pages = &pager{}
	}
	from, to, count := pages.page(g.Now, capN, len(f.Queue), f.Seconds)
	if live && count > 1 {
		g.Execute(op.InvalidateCmd{At: pages.next})
	}
	page := fmt.Sprintf("%d / %d", pages.index+1, count)
	divider := colors.detail
	divider.A = 34
	for _, id := range scene.resolvedOrder(queue) {
		if id == layerBg {
			continue
		}
		l := layers[id]
		l.addHit(hits)
		if !l.Visible {
			continue
		}
		x, y, rw, rh := l.Rect.intBox()
		switch id {
		case layerQueueIcon:
			v.icon(g, x, y, min(rw, rh), colors.accent, "queue")
		case layerQueueTitle:
			title := s.Title
			if title == "" {
				title = f.t("queue")
			}
			v.label(g, x, y, rw, rh, l.Font, colors.title, true, alignToDirection(l.Align), title)
		case layerQueueCount:
			right := f.t("count", len(f.Queue))
			if !layers[layerQueueFooter].Visible && count > 1 {
				right = page
			}
			v.label(g, x, y, rw, rh, l.Font, colors.accent, true, alignToDirection(l.Align), right)
		case layerQueueDivider:
			box(g, x, y, rw, rh, 0, divider)
		case layerQueueList:
			mask := clip.Rect(rect(g, x, y, rw, rh)).Push(g.Ops)
			v.drawQueueRows(g, f, s, colors, divider, l.Rect, from, to)
			mask.Pop()
		case layerQueueFooter:
			v.drawQueueFooter(g, f, l, colors, page)
		}
	}
}

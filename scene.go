package main

import (
	"maps"
	"math"
	"slices"

	"gioui.org/layout"
)

const (
	appearanceFollow = ""
	appearanceLight  = "light"
	appearanceDark   = "dark"
)

const (
	layerBg       = "bg"
	layerCover    = "cover"
	layerVinyl    = "vinyl"
	layerStatus   = "status"
	layerBadge    = "badge"
	layerTitle    = "title"
	layerArtist   = "artist"
	layerProgress = "progress"
	layerLyric    = "lyric"

	layerQueueIcon    = "q_icon"
	layerQueueTitle   = "q_title"
	layerQueueCount   = "q_count"
	layerQueueDivider = "q_divider"
	layerQueueList    = "q_list"
	layerQueueFooter  = "q_footer"
)

const (
	anchorLeft uint8 = 1 << iota
	anchorCenterX
	anchorRight
	anchorTop
	anchorCenterY
	anchorBottom
	anchorStretchX
	anchorStretchY
)

const (
	anchorHMask = anchorLeft | anchorCenterX | anchorRight | anchorStretchX
	anchorVMask = anchorTop | anchorCenterY | anchorBottom | anchorStretchY
)

const (
	alignLeft uint8 = iota
	alignCenter
	alignRight
)

type layerTF struct {
	Hidden     *bool    `json:"hidden,omitempty"`
	Locked     *bool    `json:"locked,omitempty"`
	X          *float32 `json:"x,omitempty"`
	Y          *float32 `json:"y,omitempty"`
	W          *float32 `json:"w,omitempty"`
	H          *float32 `json:"h,omitempty"`
	RefW       float32  `json:"refW,omitempty"`
	RefH       float32  `json:"refH,omitempty"`
	Anchor     *uint8   `json:"anchor,omitempty"`
	Font       *int     `json:"font,omitempty"`
	Align      *uint8   `json:"align,omitempty"`
	LockAspect *bool    `json:"lockAspect,omitempty"`
}

func (t layerTF) empty() bool {
	return t.Hidden == nil && t.Locked == nil &&
		t.X == nil && t.Y == nil && t.W == nil && t.H == nil &&
		t.Anchor == nil && t.Font == nil && t.Align == nil && t.LockAspect == nil
}

func (t layerTF) hasGeometry() bool {
	return t.X != nil && t.Y != nil && t.W != nil && t.H != nil && t.RefW > 0 && t.RefH > 0
}

type sceneOverride struct {
	Appearance string             `json:"appearance,omitempty"` // "" (follow global) | "light" | "dark"
	Order      []string           `json:"order,omitempty"`      // draw order bottom -> top
	Layers     map[string]layerTF `json:"layers,omitempty"`     // sparse overrides over template defaults
}

func (s sceneOverride) clone() sceneOverride {
	out := sceneOverride{Appearance: s.Appearance}
	if len(s.Order) > 0 {
		out.Order = slices.Clone(s.Order)
	}
	if len(s.Layers) > 0 {
		out.Layers = maps.Clone(s.Layers)
	}
	return out
}

func (s *sceneOverride) ensureLayer(id string) layerTF {
	if s.Layers == nil {
		s.Layers = map[string]layerTF{}
	}
	return s.Layers[id]
}

func (s *sceneOverride) setLayer(id string, tf layerTF) {
	if tf.empty() {
		if s.Layers != nil {
			delete(s.Layers, id)
			if len(s.Layers) == 0 {
				s.Layers = nil
			}
		}
		return
	}
	if s.Layers == nil {
		s.Layers = map[string]layerTF{}
	}
	s.Layers[id] = tf
}

func (s *sceneOverride) normalize(k surface) {
	if s.Appearance != appearanceLight && s.Appearance != appearanceDark {
		s.Appearance = appearanceFollow
	}
	allowed := defaultLayerOrder(k)
	if len(s.Order) > 0 {
		seen := make(map[string]bool, len(allowed))
		var clean []string
		for _, id := range s.Order {
			if slices.Contains(allowed, id) && !seen[id] {
				clean = append(clean, id)
				seen[id] = true
			}
		}
		for _, id := range allowed {
			if !seen[id] {
				clean = append(clean, id)
			}
		}
		// Keep background locked at the bottom draw position.
		if idx := slices.Index(clean, layerBg); idx > 0 {
			clean = slices.Delete(clean, idx, idx+1)
			clean = append([]string{layerBg}, clean...)
		}
		if slices.Equal(clean, allowed) {
			s.Order = nil
		} else {
			s.Order = clean
		}
	}
	if len(s.Layers) > 0 {
		for id, tf := range s.Layers {
			if !slices.Contains(allowed, id) {
				delete(s.Layers, id)
				continue
			}
			if tf.Anchor != nil {
				*tf.Anchor = normalizeAnchor(*tf.Anchor)
			}
			if tf.Align != nil && *tf.Align > alignRight {
				tf.Align = nil
			}
			if tf.Font != nil {
				*tf.Font = clampLayerFont(id, *tf.Font)
			}
			if (tf.X != nil || tf.Y != nil || tf.W != nil || tf.H != nil) && !tf.hasGeometry() {
				tf.X, tf.Y, tf.W, tf.H, tf.RefW, tf.RefH = nil, nil, nil, nil, 0, 0
			}
			if tf.hasGeometry() {
				w := max(float32(1), *tf.W)
				h := max(float32(1), *tf.H)
				tf.W, tf.H = &w, &h
			}
			if tf.empty() {
				delete(s.Layers, id)
			} else {
				s.Layers[id] = tf
			}
		}
		if len(s.Layers) == 0 {
			s.Layers = nil
		}
	}
}

func resolveWindowDark(override string, globalDark bool) bool {
	switch override {
	case appearanceDark:
		return true
	case appearanceLight:
		return false
	default:
		return globalDark
	}
}

func (s settings) surfaceDark(k surface, systemDark bool) bool {
	global := s.darkMode(systemDark)
	if k == admin {
		return global
	}
	return resolveWindowDark(s.Scenes[k].Appearance, global)
}

func (f frame) windowDark(k surface) bool {
	if k == admin {
		return f.dark
	}
	return resolveWindowDark(f.Scenes[k].Appearance, f.dark)
}

var (
	playingDefaultOrder = []string{layerBg, layerCover, layerVinyl, layerStatus, layerBadge, layerTitle, layerArtist, layerProgress, layerLyric}
	queueDefaultOrder   = []string{layerBg, layerQueueIcon, layerQueueTitle, layerQueueCount, layerQueueDivider, layerQueueList, layerQueueFooter}
)

func defaultLayerOrder(k surface) []string {
	if k == playing {
		return playingDefaultOrder
	}
	return queueDefaultOrder
}

func (s sceneOverride) resolvedOrder(k surface) []string {
	base := defaultLayerOrder(k)
	if len(s.Order) == 0 {
		return base
	}
	// Fast path: already normalized order of matching length starting with background.
	if len(s.Order) == len(base) && s.Order[0] == layerBg {
		return s.Order
	}
	seen := make(map[string]bool, len(base))
	out := make([]string, 0, len(base))
	for _, id := range s.Order {
		if slices.Contains(base, id) && !seen[id] {
			out = append(out, id)
			seen[id] = true
		}
	}
	for _, id := range base {
		if !seen[id] {
			out = append(out, id)
		}
	}
	if idx := slices.Index(out, layerBg); idx > 0 {
		out = slices.Delete(out, idx, idx+1)
		out = append([]string{layerBg}, out...)
	}
	return out
}

func layerLabelKey(id string) string {
	switch id {
	case layerBg:
		return "layerBg"
	case layerCover:
		return "layerCover"
	case layerVinyl:
		return "layerVinyl"
	case layerStatus:
		return "layerStatus"
	case layerBadge:
		return "layerBadge"
	case layerTitle:
		return "layerTitle"
	case layerArtist:
		return "layerArtist"
	case layerProgress:
		return "layerProgress"
	case layerLyric:
		return "layerLyric"
	case layerQueueIcon:
		return "layerQueueIcon"
	case layerQueueTitle:
		return "layerQueueTitle"
	case layerQueueCount:
		return "layerQueueCount"
	case layerQueueDivider:
		return "layerQueueDivider"
	case layerQueueList:
		return "layerQueueList"
	case layerQueueFooter:
		return "layerQueueFooter"
	default:
		return id
	}
}

func layerDefaultAnchor(k surface, layoutIdx int, id string) uint8 {
	if k == playing {
		switch id {
		case layerBg:
			return anchorStretchX | anchorStretchY
		case layerCover:
			return anchorLeft | anchorCenterY
		case layerVinyl:
			return anchorRight | anchorCenterY
		case layerStatus, layerTitle, layerArtist:
			if layoutIdx == typography {
				return anchorCenterX | anchorCenterY
			}
			return anchorStretchX | anchorCenterY
		case layerBadge:
			if layoutIdx == typography {
				return anchorCenterX | anchorCenterY
			}
			return anchorLeft | anchorCenterY
		case layerProgress, layerLyric:
			return anchorStretchX | anchorBottom
		}
		return anchorLeft | anchorTop
	}
	switch id {
	case layerBg:
		return anchorStretchX | anchorStretchY
	case layerQueueIcon:
		return anchorLeft | anchorTop
	case layerQueueTitle:
		return anchorStretchX | anchorTop
	case layerQueueCount:
		return anchorRight | anchorTop
	case layerQueueDivider:
		return anchorStretchX | anchorTop
	case layerQueueList:
		return anchorStretchX | anchorStretchY
	case layerQueueFooter:
		return anchorStretchX | anchorBottom
	default:
		return anchorLeft | anchorTop
	}
}

func layerDefaultLockAspect(id string) bool {
	return id == layerCover || id == layerVinyl || id == layerQueueIcon
}

func layerSupportsFont(id string) bool {
	switch id {
	case layerTitle, layerArtist, layerStatus, layerBadge, layerLyric,
		layerQueueTitle, layerQueueCount, layerQueueList, layerQueueFooter:
		return true
	default:
		return false
	}
}

func layerSupportsAlign(id string) bool {
	switch id {
	case layerTitle, layerArtist, layerStatus, layerLyric, layerQueueTitle, layerQueueCount:
		return true
	default:
		return false
	}
}

func layerFontRange(id string) (lo, hi int) {
	switch id {
	case layerTitle:
		return minFontSize, maxPlayingFont
	case layerLyric:
		return minFontSize, maxLyricFont
	case layerQueueList:
		return minFontSize, maxListFont
	case layerQueueFooter:
		return minFontSize, maxFooterFont
	case layerArtist, layerStatus, layerBadge, layerQueueCount:
		return minFontSize, 28
	case layerQueueTitle:
		return minFontSize, 32
	default:
		return minFontSize, 36
	}
}

func clampLayerFont(id string, sp int) int {
	lo, hi := layerFontRange(id)
	return max(lo, min(hi, sp))
}

func layerMinSize(id string) (minW, minH float32) {
	switch id {
	case layerBg:
		return 100, 60
	case layerCover, layerVinyl:
		return 24, 24
	case layerQueueIcon:
		return 14, 14
	case layerQueueDivider:
		return 20, 1
	case layerProgress:
		return 110, 18
	case layerQueueList:
		return 140, 48
	case layerQueueFooter:
		return 120, 20
	case layerBadge:
		return 36, 16
	case layerStatus:
		return 60, 20
	default:
		return 32, 16
	}
}

func normalizeAnchor(a uint8) uint8 {
	h := a & anchorHMask
	if h == 0 {
		h = anchorLeft
	} else {
		// Keep a single horizontal anchor bit.
		switch {
		case h&anchorStretchX != 0:
			h = anchorStretchX
		case h&anchorCenterX != 0:
			h = anchorCenterX
		case h&anchorRight != 0:
			h = anchorRight
		default:
			h = anchorLeft
		}
	}
	v := a & anchorVMask
	if v == 0 {
		v = anchorTop
	} else {
		switch {
		case v&anchorStretchY != 0:
			v = anchorStretchY
		case v&anchorCenterY != 0:
			v = anchorCenterY
		case v&anchorBottom != 0:
			v = anchorBottom
		default:
			v = anchorTop
		}
	}
	return h | v
}

func alignToDirection(a uint8) layout.Direction {
	switch a {
	case alignCenter:
		return layout.Center
	case alignRight:
		return layout.E
	default:
		return layout.W
	}
}

func directionToAlign(d layout.Direction) uint8 {
	switch d {
	case layout.Center:
		return alignCenter
	case layout.E:
		return alignRight
	default:
		return alignLeft
	}
}

type dpRect struct {
	X, Y, W, H float32
}

func (r dpRect) right() float32  { return r.X + r.W }
func (r dpRect) bottom() float32 { return r.Y + r.H }
func (r dpRect) cx() float32     { return r.X + r.W/2 }
func (r dpRect) cy() float32     { return r.Y + r.H/2 }

func (r dpRect) intBox() (x, y, w, h int) {
	return int(math.Round(float64(r.X))), int(math.Round(float64(r.Y))), int(math.Round(float64(r.W))), int(math.Round(float64(r.H)))
}

func (r dpRect) contains(px, py float32) bool {
	return px >= r.X && px <= r.X+r.W && py >= r.Y && py <= r.Y+r.H
}

func projectRect(tf layerTF, curW, curH, minW, minH float32) dpRect {
	x, y, w, h := *tf.X, *tf.Y, *tf.W, *tf.H
	dw := curW - tf.RefW
	dh := curH - tf.RefH
	a := anchorLeft | anchorTop
	if tf.Anchor != nil {
		a = normalizeAnchor(*tf.Anchor)
	}
	switch a & anchorHMask {
	case anchorRight:
		x += dw
	case anchorCenterX:
		x += dw / 2
	case anchorStretchX:
		w = max(minW, w+dw)
	}
	switch a & anchorVMask {
	case anchorBottom:
		y += dh
	case anchorCenterY:
		y += dh / 2
	case anchorStretchY:
		h = max(minH, h+dh)
	}
	return dpRect{X: x, Y: y, W: max(minW, w), H: max(minH, h)}
}

type resolvedLayer struct {
	ID         string
	Rect       dpRect
	Visible    bool
	Locked     bool
	CustomGeom bool
	Anchor     uint8
	Font       int
	Align      uint8
	LockAspect bool
}

type layerHit struct {
	ID         string
	Rect       dpRect
	Visible    bool
	Locked     bool
	CustomGeom bool
}

func ptrBool(v bool) *bool      { return &v }
func ptrF32(v float32) *float32 { return &v }
func ptrU8(v uint8) *uint8      { return &v }
func ptrInt(v int) *int         { return &v }

func (s *sceneOverride) isLocked(id string) bool {
	if s.Layers == nil {
		return false
	}
	tf, ok := s.Layers[id]
	return ok && tf.Locked != nil && *tf.Locked
}

func (s *sceneOverride) setLocked(id string, locked bool) {
	tf := s.ensureLayer(id)
	if locked {
		tf.Locked = ptrBool(true)
	} else {
		tf.Locked = nil
	}
	s.setLayer(id, tf)
}

func (s *sceneOverride) setHidden(id string, hidden bool, templateDefaultVisible bool) {
	tf := s.ensureLayer(id)
	visible := !hidden
	if visible == templateDefaultVisible {
		tf.Hidden = nil
	} else {
		tf.Hidden = ptrBool(hidden)
	}
	s.setLayer(id, tf)
}

func (s *sceneOverride) setRect(id string, r dpRect, refW, refH float32, anchor uint8) {
	tf := s.ensureLayer(id)
	tf.X, tf.Y, tf.W, tf.H = ptrF32(r.X), ptrF32(r.Y), ptrF32(r.W), ptrF32(r.H)
	tf.RefW, tf.RefH = refW, refH
	if tf.Anchor == nil {
		tf.Anchor = ptrU8(normalizeAnchor(anchor))
	}
	s.setLayer(id, tf)
}

func (s *sceneOverride) setAnchor(id string, r dpRect, refW, refH float32, anchor uint8) {
	tf := s.ensureLayer(id)
	tf.Anchor = ptrU8(normalizeAnchor(anchor))
	if !tf.hasGeometry() {
		tf.X, tf.Y, tf.W, tf.H = ptrF32(r.X), ptrF32(r.Y), ptrF32(r.W), ptrF32(r.H)
		tf.RefW, tf.RefH = refW, refH
	}
	s.setLayer(id, tf)
}

func (s *sceneOverride) setFont(id string, sp int) {
	tf := s.ensureLayer(id)
	tf.Font = ptrInt(clampLayerFont(id, sp))
	s.setLayer(id, tf)
}

func (s *sceneOverride) setAlign(id string, a uint8) {
	tf := s.ensureLayer(id)
	if a > alignRight {
		a = alignLeft
	}
	tf.Align = ptrU8(a)
	s.setLayer(id, tf)
}

func (s *sceneOverride) setLockAspect(id string, lock bool) {
	tf := s.ensureLayer(id)
	if lock == layerDefaultLockAspect(id) {
		tf.LockAspect = nil
	} else {
		tf.LockAspect = ptrBool(lock)
	}
	s.setLayer(id, tf)
}

func (s *sceneOverride) resetLayer(id string) {
	if s.Layers != nil {
		delete(s.Layers, id)
		if len(s.Layers) == 0 {
			s.Layers = nil
		}
	}
}

// Reorder helpers operate on draw order (index 0 = background, last = top).
func (s *sceneOverride) moveLayerToIndex(k surface, id string, drawIdx int) {
	if id == layerBg {
		return
	}
	curOrder := s.resolvedOrder(k)
	cur := slices.Index(curOrder, id)
	if cur <= 0 {
		return
	}
	drawIdx = max(1, min(len(curOrder)-1, drawIdx))
	if cur == drawIdx {
		return
	}
	order := slices.Clone(curOrder)
	order = slices.Delete(order, cur, cur+1)
	order = slices.Insert(order, drawIdx, id)
	if slices.Equal(order, defaultLayerOrder(k)) {
		s.Order = nil
	} else {
		s.Order = order
	}
}

func (s *sceneOverride) moveLayerStep(k surface, id string, delta int) {
	order := s.resolvedOrder(k)
	cur := slices.Index(order, id)
	if cur <= 0 {
		return
	}
	s.moveLayerToIndex(k, id, cur+delta)
}

func (s *sceneOverride) moveLayerExtreme(k surface, id string, toTop bool) {
	order := s.resolvedOrder(k)
	if toTop {
		s.moveLayerToIndex(k, id, len(order)-1)
	} else {
		s.moveLayerToIndex(k, id, 1)
	}
}

// defaultPlayingLayers computes the exact baseline geometry of overlay.go.
func defaultPlayingLayers(w, h int, s playingStyle, hasDetail bool) map[string]resolvedLayer {
	bottom := h - 6
	lyricVisible := s.Lyric
	lh := s.LyricFont + 12
	lyricRect := dpRect{X: 12, Y: float32(bottom - lh), W: float32(max(1, w-24)), H: float32(lh)}
	if lyricVisible {
		bottom -= lh
	}
	progressVisible := s.Progress
	progressRect := dpRect{X: 16, Y: float32(bottom - 25), W: float32(max(1, w-32)), H: 22}
	if progressVisible {
		bottom -= 25
	}
	pad := min(12, bottom/12)
	n := max(24, min(bottom-pad*2, w/4, 174))
	x, width, align := 16, w-32, alignLeft
	coverRect := dpRect{X: 16, Y: float32((bottom - n) / 2), W: float32(n), H: float32(n)}
	vinylRect := dpRect{X: float32(w - n - 16), Y: float32((bottom - n) / 2), W: float32(n), H: float32(n)}
	coverVis, vinylVis := false, false
	switch s.Layout {
	case classic:
		coverVis = true
		x += n + 16
		width -= n + 16
	case vinyl:
		vinylVis = true
		width -= n + 16
	case typography:
		align = alignCenter
	}
	detailH := 0
	if hasDetail {
		detailH = 22
	}
	titleH := max(16, min(s.Font+14, bottom-26-detailH-4))
	gap := min(12, max(0, (bottom-26-titleH-detailH-4)/4))
	y := (bottom - 26 - titleH - detailH - gap) / 2
	if detailH > 0 {
		y -= gap / 2
	}
	statusRect := dpRect{X: float32(x), Y: float32(y), W: float32(max(1, width)), H: 26}
	badgeRect := dpRect{X: float32(x + max(0, width-110)), Y: float32(y + 1), W: float32(min(110, max(36, width))), H: badgeHeight}
	if s.Layout == typography {
		badgeRect.X = float32(x + (width-int(badgeRect.W))/2)
	}
	y += 26 + gap
	titleRect := dpRect{X: float32(x), Y: float32(y), W: float32(max(1, width)), H: float32(titleH)}
	artistH := max(22, detailH)
	artistRect := dpRect{X: float32(x), Y: float32(y + titleH + gap), W: float32(max(1, width)), H: float32(artistH)}

	makeRes := func(id string, r dpRect, vis bool, fontSp int, al uint8) resolvedLayer {
		return resolvedLayer{
			ID:         id,
			Rect:       r,
			Visible:    vis,
			Anchor:     layerDefaultAnchor(playing, s.Layout, id),
			Font:       fontSp,
			Align:      al,
			LockAspect: layerDefaultLockAspect(id),
		}
	}
	return map[string]resolvedLayer{
		layerBg:       makeRes(layerBg, dpRect{0, 0, float32(w), float32(h)}, true, 0, alignLeft),
		layerCover:    makeRes(layerCover, coverRect, coverVis, 0, alignLeft),
		layerVinyl:    makeRes(layerVinyl, vinylRect, vinylVis, 0, alignLeft),
		layerStatus:   makeRes(layerStatus, statusRect, true, 14, align),
		layerBadge:    makeRes(layerBadge, badgeRect, s.User, 13, alignLeft),
		layerTitle:    makeRes(layerTitle, titleRect, true, s.Font, align),
		layerArtist:   makeRes(layerArtist, artistRect, s.Artist, min(14, s.Font), align),
		layerProgress: makeRes(layerProgress, progressRect, progressVisible, 12, alignLeft),
		layerLyric:    makeRes(layerLyric, lyricRect, lyricVisible, s.LyricFont, alignCenter),
	}
}

// defaultQueueLayers computes the exact baseline geometry of lineup.go.
func defaultQueueLayers(w, h int, s listStyle) map[string]resolvedLayer {
	footer := s.footerHeight(h)
	listH := max(1, h-listHeaderHeight-footer)
	footerRect := dpRect{X: 0, Y: float32(h - s.FooterHeight), W: float32(w), H: float32(s.FooterHeight)}
	if s.Footer {
		footerRect = dpRect{X: 0, Y: float32(h - footer), W: float32(w), H: float32(footer)}
	}
	makeRes := func(id string, r dpRect, vis bool, fontSp int, al uint8) resolvedLayer {
		return resolvedLayer{
			ID:         id,
			Rect:       r,
			Visible:    vis,
			Anchor:     layerDefaultAnchor(queue, 0, id),
			Font:       fontSp,
			Align:      al,
			LockAspect: layerDefaultLockAspect(id),
		}
	}
	return map[string]resolvedLayer{
		layerBg:           makeRes(layerBg, dpRect{0, 0, float32(w), float32(h)}, true, 0, alignLeft),
		layerQueueIcon:    makeRes(layerQueueIcon, dpRect{15, 14, 27, 27}, true, 0, alignLeft),
		layerQueueTitle:   makeRes(layerQueueTitle, dpRect{51, 11, float32(max(1, w-135)), 32}, true, 18, alignLeft),
		layerQueueCount:   makeRes(layerQueueCount, dpRect{float32(w - 92), 12, 74, 30}, true, 14, alignRight),
		layerQueueDivider: makeRes(layerQueueDivider, dpRect{16, 52, float32(max(1, w-32)), 1}, true, 0, alignLeft),
		layerQueueList:    makeRes(layerQueueList, dpRect{0, listHeaderHeight, float32(w), float32(listH)}, true, s.Font, alignLeft),
		layerQueueFooter:  makeRes(layerQueueFooter, footerRect, s.Footer, s.FooterFont, alignLeft),
	}
}

func resolveLayerMap(base map[string]resolvedLayer, ov sceneOverride, w, h int) map[string]resolvedLayer {
	if len(ov.Layers) == 0 {
		return base
	}
	fw, fh := float32(w), float32(h)
	out := make(map[string]resolvedLayer, len(base))
	for id, res := range base {
		if tf, ok := ov.Layers[id]; ok {
			if tf.Hidden != nil {
				res.Visible = !*tf.Hidden
			}
			if tf.Locked != nil {
				res.Locked = *tf.Locked
			}
			if tf.Anchor != nil {
				res.Anchor = normalizeAnchor(*tf.Anchor)
			}
			if tf.Font != nil {
				res.Font = clampLayerFont(id, *tf.Font)
			}
			if tf.Align != nil && *tf.Align <= alignRight {
				res.Align = *tf.Align
			}
			if tf.LockAspect != nil {
				res.LockAspect = *tf.LockAspect
			}
			if id != layerBg && tf.hasGeometry() {
				minW, minH := layerMinSize(id)
				res.Rect = projectRect(tf, fw, fh, minW, minH)
				res.CustomGeom = true
			}
		}
		out[id] = res
	}
	return out
}

func playingTemplateVisible(id string, layoutIdx int, s playingStyle) bool {
	switch id {
	case layerCover:
		return layoutIdx == classic
	case layerVinyl:
		return layoutIdx == vinyl
	case layerBadge:
		return s.User
	case layerArtist:
		return s.Artist
	case layerProgress:
		return s.Progress
	case layerLyric:
		return s.Lyric
	default:
		return true
	}
}

func queueTemplateVisible(id string, s listStyle) bool {
	if id == layerQueueFooter {
		return s.Footer
	}
	return true
}

func alignRectToCanvas(r dpRect, cw, ch float32, kind string) dpRect {
	switch kind {
	case "centerH":
		r.X = (cw - r.W) / 2
	case "centerV":
		r.Y = (ch - r.H) / 2
	case "left":
		r.X = 0
	case "right":
		r.X = cw - r.W
	case "top":
		r.Y = 0
	case "bottom":
		r.Y = ch - r.H
	case "fillW":
		r.X = 16
		r.W = max(20, cw-32)
	}
	return r
}

type editorSnapshot struct {
	target  surface
	list    listStyle
	playing playingStyle
	custom  [3]customPalette
	scenes  [3]sceneOverride
	seconds int
	title   string
}

func (s editorSnapshot) clone() editorSnapshot {
	s.scenes[playing] = s.scenes[playing].clone()
	s.scenes[queue] = s.scenes[queue].clone()
	return s
}

type editorHistory struct {
	undo []editorSnapshot
	redo []editorSnapshot
}

const maxEditorHistory = 60

func (h *editorHistory) clear() {
	h.undo = nil
	h.redo = nil
}

func (h *editorHistory) push(snap editorSnapshot) {
	h.undo = append(h.undo, snap.clone())
	if len(h.undo) > maxEditorHistory {
		h.undo = slices.Clone(h.undo[len(h.undo)-maxEditorHistory:])
	}
	h.redo = nil
}

func (h *editorHistory) canUndo() bool { return len(h.undo) > 0 }
func (h *editorHistory) canRedo() bool { return len(h.redo) > 0 }

func (h *editorHistory) popUndo(cur editorSnapshot) (editorSnapshot, bool) {
	if len(h.undo) == 0 {
		return cur, false
	}
	prev := h.undo[len(h.undo)-1]
	h.undo = h.undo[:len(h.undo)-1]
	h.redo = append(h.redo, cur.clone())
	return prev.clone(), true
}

func (h *editorHistory) popRedo(cur editorSnapshot) (editorSnapshot, bool) {
	if len(h.redo) == 0 {
		return cur, false
	}
	next := h.redo[len(h.redo)-1]
	h.redo = h.redo[:len(h.redo)-1]
	h.undo = append(h.undo, cur.clone())
	return next.clone(), true
}

func queueEffectiveCapacity(list listStyle, ov sceneOverride, h int) int {
	if tf, ok := ov.Layers[layerQueueList]; ok && tf.Font != nil {
		list.Font = clampLayerFont(layerQueueList, *tf.Font)
	}
	layers := resolveLayerMap(defaultQueueLayers(list.Width, h, list), ov, list.Width, h)
	listLayer := layers[layerQueueList]
	row := list.row()
	if row <= 0 {
		row = 1
	}
	avail := int(math.Round(float64(listLayer.Rect.H)))
	if !listLayer.CustomGeom {
		return list.capacity(h)
	}
	return max(1, avail/row)
}

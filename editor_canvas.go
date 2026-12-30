package main

import (
	"fmt"
	"image"
	"math"
	"strings"
	"time"

	"danmakuplayer/internal/music"
	"danmakuplayer/internal/player"
	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
)

const (
	previewStateSample = iota
	previewStateLive
	previewStateIdle
	previewStateFailure
	previewStateEmpty
)

const (
	dragNone = iota
	dragMoveLayer
	dragResizeLayer
	dragResizeCanvas
)

type snapGuide struct {
	vertical bool
	pos      float32 // canvas dp coordinate
	isCenter bool
}

type canvasGeom struct {
	boxX, boxY     int
	boxW, boxH     int
	frameX, frameY int
	frameW, frameH int
	scale          float64
	srcW, srcH     int
}

func (cg canvasGeom) toCanvas(px, py float32, metric float32) (float32, float32) {
	dpX := px / metric
	dpY := py / metric
	cx := (dpX - float32(cg.frameX)) / float32(cg.scale)
	cy := (dpY - float32(cg.frameY)) / float32(cg.scale)
	return cx, cy
}

func (cg canvasGeom) toLocalRect(r dpRect) (x, y, w, h int) {
	x = cg.frameX + int(math.Round(float64(r.X)*cg.scale))
	y = cg.frameY + int(math.Round(float64(r.Y)*cg.scale))
	w = int(math.Round(float64(r.W) * cg.scale))
	h = int(math.Round(float64(r.H) * cg.scale))
	return
}

// Handle indices: 0=NW, 1=N, 2=NE, 3=E, 4=SE, 5=S, 6=SW, 7=W.
func handlePoints(r dpRect) [8][2]float32 {
	return [8][2]float32{
		{r.X, r.Y},
		{r.cx(), r.Y},
		{r.right(), r.Y},
		{r.right(), r.cy()},
		{r.right(), r.bottom()},
		{r.cx(), r.bottom()},
		{r.X, r.bottom()},
		{r.X, r.cy()},
	}
}

func handleCursor(idx int) pointer.Cursor {
	switch idx {
	case 0, 4:
		return pointer.CursorNorthWestSouthEastResize
	case 2, 6:
		return pointer.CursorNorthEastSouthWestResize
	case 1, 5:
		return pointer.CursorRowResize
	case 3, 7:
		return pointer.CursorColResize
	default:
		return pointer.CursorDefault
	}
}

func (e *styleEditor) effectivePreviewSize(f frame) image.Point {
	if sz := e.previewSizes[e.target]; sz.X > 0 && sz.Y > 0 {
		return sz
	}
	return f.windowSize(e.target)
}

func (e *styleEditor) ensureSampleData(f frame) {
	if e.sampleLocale == f.Locale && len(e.sampleQueue) > 0 {
		return
	}
	e.sampleLocale = f.Locale
	e.sampleLyric = f.t("sampleLyric")
	e.sampleQueue = e.sampleQueue[:0]
	artists := strings.Split(f.t("sampleArtists"), "|")
	users := strings.Split(f.t("sampleUsers"), "|")
	for i, title := range strings.Split(f.t("sampleTitles"), "|") {
		t := player.Track{
			Number: i + 1,
			Song:   music.Song{Title: title, Artist: artists[i%len(artists)]},
			User:   users[i%len(users)],
		}
		if i == 0 {
			t.Duration = 238
			e.samplePlaying = t
		}
		e.sampleQueue = append(e.sampleQueue, t)
	}
}

func (e *styleEditor) applySampleFrame(f *frame, k surface) string {
	e.ensureSampleData(*f)
	f.Notice = player.Notice{}
	if k == playing {
		f.Current, f.Ready, f.Paused = e.samplePlaying, true, false
		f.Elapsed, f.Lyric = 86*time.Second, e.sampleLyric
		return f.t("sample")
	}
	f.Queue = e.sampleQueue
	return f.t("sample")
}

func (e *styleEditor) previewDataForState(f *frame, k surface) string {
	switch e.previewState {
	case previewStateLive:
		if k == playing && f.Current.Number != 0 {
			return f.t("stateLive")
		}
		if k == queue && len(f.Queue) != 0 {
			return f.t("stateLive")
		}
		return e.applySampleFrame(f, k)
	case previewStateIdle:
		if k == playing {
			f.Current.Number = 0
			f.Lyric = ""
			f.LyricTiming = nil
			f.Failure = player.Notice{}
			return f.t("stateIdle")
		}
		f.Queue = nil
		return f.t("stateEmpty")
	case previewStateFailure:
		if k == playing {
			e.applySampleFrame(f, k)
			f.Failure = player.Notice{Key: "notFound", Title: f.Current.Title}
			f.previewFailure = true
			return f.t("stateFailure")
		}
		return e.applySampleFrame(f, k)
	case previewStateEmpty:
		f.Queue = nil
		if k == playing {
			f.Current.Number = 0
			f.Lyric = ""
			f.LyricTiming = nil
		}
		return f.t("stateEmpty")
	default: // previewStateSample
		if k == playing {
			f.Failure = player.Notice{}
		}
		return e.applySampleFrame(f, k)
	}
}

func (e *styleEditor) resolvedLayers(f frame, w, h int) map[string]resolvedLayer {
	if e.target == playing {
		_, _, detail := f.trackInfo(e.playing.Artist)
		if f.Current.Number == 0 && e.playing.Lyric {
			detail = ""
		}
		return resolveLayerMap(defaultPlayingLayers(w, h, e.playing, detail != ""), e.scenes[playing], w, h)
	}
	return resolveLayerMap(defaultQueueLayers(w, h, e.list), e.scenes[queue], w, h)
}

func (e *styleEditor) activeScene() *sceneOverride {
	return &e.scenes[e.target]
}

func (e *styleEditor) hitTestLayer(cx, cy float32, skipLocked bool) string {
	// hits are recorded in draw order (bottom -> top); scan backwards so topmost wins.
	for i := len(e.hits) - 1; i >= 0; i-- {
		h := e.hits[i]
		if h.ID == layerBg {
			continue
		}
		if !h.Visible {
			continue
		}
		if skipLocked && h.Locked {
			continue
		}
		if h.Rect.contains(cx, cy) {
			return h.ID
		}
	}
	return ""
}

func (e *styleEditor) hitTestHandle(cx, cy float32, scale float64) int {
	if e.selected == "" || e.selected == layerBg {
		return -1
	}
	sc := e.activeScene()
	if sc.isLocked(e.selected) {
		return -1
	}
	r, ok := e.selectedRect()
	if !ok {
		return -1
	}
	tol := float32(8.0 / max(0.3, scale))
	pts := handlePoints(r)
	for i, pt := range pts {
		if math.Abs(float64(cx-pt[0])) <= float64(tol) && math.Abs(float64(cy-pt[1])) <= float64(tol) {
			return i
		}
	}
	return -1
}

// hitTestCanvasHandle returns 0..7 (NW, N, NE, E, SE, S, SW, W) for preview window resize grips.
func (e *styleEditor) hitTestCanvasHandle(ptrDpX, ptrDpY float32, cg canvasGeom) int {
	fx, fy := float32(cg.frameX), float32(cg.frameY)
	fw, fh := float32(cg.frameW), float32(cg.frameH)
	// Do not steal clicks from the selected layer or its resize handles.
	cx, cy := (ptrDpX-fx)/float32(cg.scale), (ptrDpY-fy)/float32(cg.scale)
	if r, ok := e.selectedRect(); ok && r.contains(cx, cy) {
		return -1
	}
	const cornerTol = float32(12)
	const edgeTol = float32(8)
	// Corners first (slightly outside-biased so they are easy to grab without hitting inner layers).
	corners := [4][2]float32{
		{fx, fy},
		{fx + fw, fy},
		{fx + fw, fy + fh},
		{fx, fy + fh},
	}
	cornerIdx := [4]int{0, 2, 4, 6}
	for i, c := range corners {
		if float32(math.Abs(float64(ptrDpX-c[0]))) <= cornerTol && float32(math.Abs(float64(ptrDpY-c[1]))) <= cornerTol {
			return cornerIdx[i]
		}
	}
	// Edges: N(1), E(3), S(5), W(7).
	if ptrDpX >= fx+cornerTol && ptrDpX <= fx+fw-cornerTol {
		if float32(math.Abs(float64(ptrDpY-fy))) <= edgeTol {
			return 1
		}
		if float32(math.Abs(float64(ptrDpY-(fy+fh)))) <= edgeTol {
			return 5
		}
	}
	if ptrDpY >= fy+cornerTol && ptrDpY <= fy+fh-cornerTol {
		if float32(math.Abs(float64(ptrDpX-(fx+fw)))) <= edgeTol {
			return 3
		}
		if float32(math.Abs(float64(ptrDpX-fx))) <= edgeTol {
			return 7
		}
	}
	return -1
}

func (e *styleEditor) selectedRect() (dpRect, bool) {
	for _, h := range e.hits {
		if h.ID == e.selected {
			return h.Rect, true
		}
	}
	return dpRect{}, false
}

func (e *styleEditor) selectedRealRect(f frame, w, h int) (dpRect, bool) {
	if e.selected == "" {
		return dpRect{}, false
	}
	layers := e.resolvedLayers(f, w, h)
	res, ok := layers[e.selected]
	if !ok {
		return dpRect{}, false
	}
	return res.Rect, true
}

func snapTolerance(scale float64) float32 {
	if scale <= 0 {
		scale = 1
	}
	// Keep snap pull feel consistent in screen dp (~5dp) across zoom levels.
	return float32(max(2.0, min(8.0, 5.0/max(0.4, scale))))
}

func (e *styleEditor) collectSnapTargets(pf frame, id string, srcW, srcH int) (xs, ys []float32) {
	xs = []float32{0, 16, float32(srcW) / 2, float32(srcW) - 16, float32(srcW)}
	ys = []float32{0, 16, float32(srcH) / 2, float32(srcH) - 16, float32(srcH)}
	layers := e.resolvedLayers(pf, srcW, srcH)
	for lid, l := range layers {
		if lid == id || lid == layerBg || !l.Visible {
			continue
		}
		xs = append(xs, l.Rect.X, l.Rect.cx(), l.Rect.right())
		ys = append(ys, l.Rect.Y, l.Rect.cy(), l.Rect.bottom())
	}
	return xs, ys
}

// snapAxis picks the single closest delta across anchors and targets without mutating r inside the loop.
func snapAxis(anchors, targets []float32, tol float32) (bestDelta, snapPos float32, found bool) {
	bestAbs := tol + 1
	for _, a := range anchors {
		for _, t := range targets {
			d := t - a
			abs := float32(math.Abs(float64(d)))
			if abs <= tol && abs < bestAbs {
				bestAbs = abs
				bestDelta = d
				snapPos = t
				found = true
			}
		}
	}
	return bestDelta, snapPos, found
}

func snapToGrid(v, step float32, tol float32) (float32, bool) {
	if step <= 0 {
		return v, false
	}
	nearest := float32(math.Round(float64(v/step))) * step
	if float32(math.Abs(float64(nearest-v))) <= tol {
		return nearest, true
	}
	return v, false
}

func (e *styleEditor) snapPosition(pf frame, id string, r dpRect, srcW, srcH int, scale float64, disableSnap bool) (dpRect, []snapGuide) {
	if !e.snapEnabled || disableSnap {
		return r, nil
	}
	tol := snapTolerance(scale)
	xs, ys := e.collectSnapTargets(pf, id, srcW, srcH)
	var guides []snapGuide

	// Check semantic targets first (canvas edges, safe margins, centers, other layers).
	if dx, sx, ok := snapAxis([]float32{r.X, r.cx(), r.right()}, xs, tol); ok {
		r.X += dx
		guides = append(guides, snapGuide{vertical: true, pos: sx, isCenter: sx == float32(srcW)/2})
	} else if e.showGrid {
		// Gentle 10dp grid step only when no semantic target matched.
		if gx, ok := snapToGrid(r.X, 10, min(tol, 3.5)); ok {
			r.X = gx
		}
	}

	if dy, sy, ok := snapAxis([]float32{r.Y, r.cy(), r.bottom()}, ys, tol); ok {
		r.Y += dy
		guides = append(guides, snapGuide{vertical: false, pos: sy, isCenter: sy == float32(srcH)/2})
	} else if e.showGrid {
		if gy, ok := snapToGrid(r.Y, 10, min(tol, 3.5)); ok {
			r.Y = gy
		}
	}
	return r, guides
}

func (e *styleEditor) applyDragResize(pf frame, id string, handle int, start dpRect, dx, dy float32, minW, minH float32, lockAspect bool, srcW, srcH int, scale float64, disableSnap bool) (dpRect, []snapGuide) {
	r := start
	switch handle {
	case 0: // NW
		r.X += dx
		r.Y += dy
		r.W -= dx
		r.H -= dy
	case 1: // N
		r.Y += dy
		r.H -= dy
	case 2: // NE
		r.Y += dy
		r.W += dx
		r.H -= dy
	case 3: // E
		r.W += dx
	case 4: // SE
		r.W += dx
		r.H += dy
	case 5: // S
		r.H += dy
	case 6: // SW
		r.X += dx
		r.W -= dx
		r.H += dy
	case 7: // W
		r.X += dx
		r.W -= dx
	}
	if r.W < minW {
		if handle == 0 || handle == 6 || handle == 7 {
			r.X -= minW - r.W
		}
		r.W = minW
	}
	if r.H < minH {
		if handle == 0 || handle == 1 || handle == 2 {
			r.Y -= minH - r.H
		}
		r.H = minH
	}
	var guides []snapGuide
	if e.snapEnabled && !disableSnap {
		tol := snapTolerance(scale)
		xs, ys := e.collectSnapTargets(pf, id, srcW, srcH)
		moveRight := handle == 2 || handle == 3 || handle == 4
		moveLeft := handle == 0 || handle == 6 || handle == 7
		moveBottom := handle == 4 || handle == 5 || handle == 6
		moveTop := handle == 0 || handle == 1 || handle == 2

		var snapX, snapY bool
		var dxSnap, posX, dySnap, posY float32
		if moveRight {
			dxSnap, posX, snapX = snapAxis([]float32{r.right()}, xs, tol)
			if snapX && r.W+dxSnap < minW {
				snapX = false
			}
		} else if moveLeft {
			dxSnap, posX, snapX = snapAxis([]float32{r.X}, xs, tol)
			if snapX && r.W-dxSnap < minW {
				snapX = false
			}
		}
		if moveBottom {
			dySnap, posY, snapY = snapAxis([]float32{r.bottom()}, ys, tol)
			if snapY && r.H+dySnap < minH {
				snapY = false
			}
		} else if moveTop {
			dySnap, posY, snapY = snapAxis([]float32{r.Y}, ys, tol)
			if snapY && r.H-dySnap < minH {
				snapY = false
			}
		}

		// When aspect ratio is locked, apply only the closer axis snap so ratio stays exact.
		if lockAspect && snapX && snapY {
			if math.Abs(float64(dxSnap)) <= math.Abs(float64(dySnap)) {
				snapY = false
			} else {
				snapX = false
			}
		}
		if snapX {
			if moveRight {
				r.W += dxSnap
			} else if moveLeft {
				r.X += dxSnap
				r.W -= dxSnap
			}
			guides = append(guides, snapGuide{vertical: true, pos: posX, isCenter: posX == float32(srcW)/2})
		}
		if snapY {
			if moveBottom {
				r.H += dySnap
			} else if moveTop {
				r.Y += dySnap
				r.H -= dySnap
			}
			guides = append(guides, snapGuide{vertical: false, pos: posY, isCenter: posY == float32(srcH)/2})
		}
	}
	if lockAspect && start.H > 0 {
		aspect := start.W / start.H
		if handle == 1 || handle == 5 {
			newW := max(minW, r.H*aspect)
			r.X += (r.W - newW) / 2
			r.W = newW
		} else {
			newH := max(minH, r.W/aspect)
			if handle == 0 || handle == 2 {
				r.Y += r.H - newH
			}
			r.H = newH
		}
	}
	return r, guides
}

func (v *view) canvasArea(g C, f frame, x, y, w, h int) {
	e := &v.editor
	k := e.target
	dim := e.effectivePreviewSize(f)
	box(g, x, y, w, h, 16, v.stage)

	// Compute fit scale and apply user zoom. While dragging the canvas frame,
	// keep the scale stable so pointer movement tracks 1:1 without oscillation;
	// only shrink smoothly if the resized window would exceed the viewport.
	baseW, baseH := max(1, w-48), max(1, h-92)
	_, _, fitScale := previewSize(dim, baseW, baseH)
	if e.zoom <= 0 {
		e.zoom = 1
	}
	scale := fitScale * e.zoom
	if e.dragKind == dragResizeCanvas && e.dragStartScale > 0 {
		scale = min(e.dragStartScale, fitScale)
	}
	pw := int(math.Ceil(float64(dim.X) * scale))
	ph := int(math.Ceil(float64(dim.Y) * scale))
	fx := x + (w-pw)/2
	fy := y + (h-38-ph)/2

	cg := canvasGeom{boxX: x, boxY: y, boxW: w, boxH: h, frameX: fx, frameY: fy, frameW: pw, frameH: ph, scale: scale, srcW: dim.X, srcH: dim.Y}
	e.lastGeom = cg

	// Prepare preview frame using window-specific appearance.
	pf := f
	pf.settings = e.apply(f.settings)
	previewDark := pf.windowDark(k)
	pf.dark = previewDark
	if e.scenes[k].Appearance == appearanceFollow {
		pf.dark = e.dark
	}
	if e.picker.open {
		pf.Custom[e.picker.slot] = e.picker.draft
		if k == playing {
			pf.Playing.Theme = presetCount + e.picker.slot
		} else {
			pf.List.Theme = presetCount + e.picker.slot
		}
	}
	e.previewDataForState(&pf, k)

	// Render live preview window via the exact same scene renderer used by broadcast windows.
	e.hits = e.hits[:0]
	at(g, x, y, w, h-40, func(g C) {
		lx, ly := fx-x, fy-y
		// Subtle drop shadow around preview window frame.
		box(g, lx-1, ly-1, pw+2, ph+2, int(math.Round(float64(outputRadius)*scale))+1, ink{R: 15, G: 18, B: 40, A: 32})
		at(g, lx, ly, pw, ph, func(g C) {
			defer op.Affine(f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(float32(scale), float32(scale)))).Push(g.Ops).Pop()
			g.Constraints = layout.Exact(image.Pt(px(g, dim.X), px(g, dim.Y)))
			if k == playing {
				v.drawPlayingScene(g, pf, false, &e.hits)
			} else {
				v.drawListScene(g, pf, nil, &e.hits)
			}
		})

		// Optional alignment grid overlay (subtle 20dp grid + highlighted center cross + 16dp safe margin).
		if e.showGrid {
			gridCol := ink{R: 110, G: 118, B: 180, A: 24}
			for gx := 20; gx < dim.X; gx += 20 {
				sx := lx + int(math.Round(float64(gx)*scale))
				box(g, sx, ly, 1, ph, 0, gridCol)
			}
			for gy := 20; gy < dim.Y; gy += 20 {
				sy := ly + int(math.Round(float64(gy)*scale))
				box(g, lx, sy, pw, 1, 0, gridCol)
			}
			centerCol := ink{R: 99, G: 82, B: 219, A: 72}
			box(g, lx+pw/2, ly, 1, ph, 0, centerCol)
			box(g, lx, ly+ph/2, pw, 1, 0, centerCol)
			safeCol := ink{R: 99, G: 82, B: 219, A: 55}
			if dim.X > 32 && dim.Y > 32 {
				sr := dpRect{16, 16, float32(dim.X - 32), float32(dim.Y - 32)}
				strokeRect(g, lx+int(math.Round(float64(sr.X)*scale)), ly+int(math.Round(float64(sr.Y)*scale)),
					int(math.Round(float64(sr.W)*scale)), int(math.Round(float64(sr.H)*scale)), 1, safeCol)
			}
		}

		// Handle pointer interaction across the whole canvas viewport.
		v.updateCanvasInput(g, f, x, y, w, h-40, cg, pf)

		// Draw smart snap guides (purple for canvas center, rose for edge/layer alignment).
		for _, guide := range e.guides {
			gc := rgb(0xff4d7d)
			if guide.isCenter {
				gc = v.purple
			}
			if guide.vertical {
				gx := lx + int(math.Round(float64(guide.pos)*scale))
				box(g, gx, ly-8, 1, ph+16, 0, gc)
			} else {
				gy := ly + int(math.Round(float64(guide.pos)*scale))
				box(g, lx-8, gy, pw+16, 1, 0, gc)
			}
		}

		// Draw hover outline (if different from selected).
		if e.hovered != "" && e.hovered != e.selected && e.hovered != layerBg {
			for _, hit := range e.hits {
				if hit.ID == e.hovered {
					hx, hy, hw, hh := cg.toLocalRect(hit.Rect)
					strokeRect(g, hx-x, hy-y, hw, hh, 1, ink{R: 99, G: 82, B: 219, A: 140})
					break
				}
			}
		}

		// Draw selection box and 8 resize handles.
		if e.selected != "" && e.selected != layerBg {
			if hit, ok := e.findHit(e.selected); ok {
				sx, sy, sw, sh := cg.toLocalRect(hit.Rect)
				sx -= x
				sy -= y
				selColor := v.purple
				if hit.Locked {
					selColor = v.muted
				}
				if !hit.Visible {
					// Hidden layer placeholder tint.
					box(g, sx, sy, sw, sh, 2, ink{R: 99, G: 82, B: 219, A: 26})
				}
				strokeRect(g, sx, sy, sw, sh, 2, selColor)
				if !hit.Locked {
					pts := handlePoints(hit.Rect)
					for _, pt := range pts {
						hx := lx + int(math.Round(float64(pt[0])*scale))
						hy := ly + int(math.Round(float64(pt[1])*scale))
						box(g, hx-4, hy-4, 8, 8, 4, v.purple)
						box(g, hx-3, hy-3, 6, 6, 3, white)
					}
				}
				// Drag readout bubble.
				if e.dragKind == dragMoveLayer || e.dragKind == dragResizeLayer {
					rr := hit.Rect
					if realR, ok := e.selectedRealRect(pf, dim.X, dim.Y); ok {
						rr = realR
					}
					info := fmt.Sprintf("%.0f, %.0f  %.0f×%.0f", rr.X, rr.Y, rr.W, rr.H)
					bw := max(96, len(info)*7+16)
					bx := min(w-bw-4, max(4, sx))
					by := sy - 26
					if by < 4 {
						by = sy + sh + 6
					}
					box(g, bx, by, bw, 22, 6, v.navy)
					v.center(g, bx, by, bw, 22, 11, v.panel, true, info)
				}
			}
		}

		// Draw clear preview-window corner & edge resize grips (highlighted while resizing canvas).
		gripCol := ink{R: 110, G: 114, B: 145, A: 165}
		if e.dragKind == dragResizeCanvas {
			gripCol = v.purple
			strokeRect(g, lx-1, ly-1, pw+2, ph+2, 1, v.purple)
		}
		// Subtle edge pill bars on all 4 sides
		box(g, lx+pw/2-14, ly-3, 28, 3, 2, gripCol)
		box(g, lx+pw/2-14, ly+ph, 28, 3, 2, gripCol)
		box(g, lx-3, ly+ph/2-14, 3, 28, 2, gripCol)
		box(g, lx+pw, ly+ph/2-14, 3, 28, 2, gripCol)
		// Corner L-brackets / squares
		for _, pt := range [4][2]int{{lx, ly}, {lx + pw, ly}, {lx + pw, ly + ph}, {lx, ly + ph}} {
			box(g, pt[0]-4, pt[1]-4, 8, 8, 2, v.panel)
			box(g, pt[0]-3, pt[1]-3, 6, 6, 1, gripCol)
		}
		// Live canvas size bubble during canvas resize
		if e.dragKind == dragResizeCanvas {
			info := fmt.Sprintf("%d × %d dp", dim.X, dim.Y)
			bw := max(96, len(info)*7+18)
			bx := max(4, min(w-bw-4, lx+(pw-bw)/2))
			by := ly - 30
			if by < 4 {
				by = ly + ph + 8
			}
			box(g, bx, by, bw, 22, 6, v.navy)
			v.center(g, bx, by, bw, 22, 11, v.panel, true, info)
		}
	})

	// Canvas footer status bar.
	by := y + h - 38
	caption := fmt.Sprintf("%d × %d dp", dim.X, dim.Y)
	if k == queue {
		caption += "   ·   " + f.t("rowsPerPage", queueEffectiveCapacity(e.list, e.scenes[queue], dim.Y))
	}
	v.text(g, x+14, by, max(120, w-200), 30, 12, v.navy, true, caption)

	// Zoom controls at bottom-right.
	zoomLabel := fmt.Sprintf("%d%%", int(math.Round(scale*100)))
	if v.button(g, &e.zoomOut, x+w-166, by+2, 28, 26, 7, v.panel, v.navy, "less", "", "-", e.zoom > 0.5) {
		e.zoom = max(0.5, e.zoom-0.25)
	}
	v.center(g, x+w-136, by+2, 46, 26, 11, v.navy, true, zoomLabel)
	if v.button(g, &e.zoomIn, x+w-88, by+2, 28, 26, 7, v.panel, v.navy, "add", "", "+", e.zoom < 2.0) {
		e.zoom = min(2.0, e.zoom+0.25)
	}
	if v.button(g, &e.zoomFit, x+w-56, by+2, 44, 26, 7, v.pale, v.purple, "", f.t("fitCanvas"), f.t("fitCanvas"), true) {
		e.zoom = 1
		e.previewSizes[e.target] = image.Point{}
	}
}

func (e *styleEditor) findHit(id string) (layerHit, bool) {
	for _, h := range e.hits {
		if h.ID == id {
			return h, true
		}
	}
	return layerHit{}, false
}

func (v *view) updateCanvasInput(g C, f frame, boxX, boxY, boxW, boxH int, cg canvasGeom, pf frame) {
	e := &v.editor
	event.Op(g.Ops, &e.canvasTag)

	// Handle keyboard arrows & Undo/Redo while editor is open and no text field is focused.
	for {
		ev, ok := g.Event(
			pointer.Filter{
				Target: &e.canvasTag,
				Kinds:  pointer.Press | pointer.Drag | pointer.Release | pointer.Move | pointer.Leave | pointer.Cancel | pointer.Scroll,
			},
		)
		if !ok {
			break
		}
		pe := ev.(pointer.Event)
		ptrDpX := pe.Position.X/g.Metric.PxPerDp + float32(boxX)
		ptrDpY := pe.Position.Y/g.Metric.PxPerDp + float32(boxY)
		cx, cy := cg.toCanvas(pe.Position.X+float32(boxX)*g.Metric.PxPerDp, pe.Position.Y+float32(boxY)*g.Metric.PxPerDp, g.Metric.PxPerDp)
		switch pe.Kind {
		case pointer.Leave:
			if e.dragKind == dragNone && (e.hovered != "" || e.hoverCursor != pointer.CursorDefault) {
				e.hovered = ""
				e.hoverCursor = pointer.CursorDefault
				g.Execute(op.InvalidateCmd{})
			}
		case pointer.Scroll:
			if pe.Scroll.Y != 0 {
				if pe.Scroll.Y < 0 {
					e.zoom = min(2.0, e.zoom+0.1)
				} else {
					e.zoom = max(0.5, e.zoom-0.1)
				}
				g.Execute(op.InvalidateCmd{})
			}
		case pointer.Move:
			if e.dragKind != dragNone {
				continue
			}
			prevHover, prevCursor := e.hovered, e.hoverCursor
			if hIdx := e.hitTestHandle(cx, cy, cg.scale); hIdx >= 0 {
				e.hoverCursor = handleCursor(hIdx)
				e.hovered = ""
			} else if cIdx := e.hitTestCanvasHandle(ptrDpX, ptrDpY, cg); cIdx >= 0 {
				e.hoverCursor = handleCursor(cIdx)
				e.hovered = ""
			} else {
				id := e.hitTestLayer(cx, cy, true)
				e.hovered = id
				if id != "" {
					e.hoverCursor = pointer.CursorGrab
				} else {
					e.hoverCursor = pointer.CursorDefault
				}
			}
			if e.hovered != prevHover || e.hoverCursor != prevCursor {
				g.Execute(op.InvalidateCmd{})
			}
		case pointer.Press:
			if e.menu.open {
				e.menu.open = false
			}
			// Right-click opens context menu.
			if pe.Source == pointer.Mouse && pe.Buttons == pointer.ButtonSecondary {
				hitID := e.hitTestLayer(cx, cy, false)
				if hitID != "" {
					e.selected = hitID
				}
				e.openContextMenu(hitID, ptrDpX, ptrDpY, 1, false)
				g.Execute(op.InvalidateCmd{})
				continue
			}
			if pe.Source == pointer.Mouse && pe.Buttons != pointer.ButtonPrimary {
				continue
			}
			e.dragID = pe.PointerID
			e.dragStartX, e.dragStartY = cx, cy
			e.dragStartPtrX, e.dragStartPtrY = ptrDpX, ptrDpY
			e.dragStartScale = cg.scale
			e.guides = nil
			e.dragDirty = false

			if hIdx := e.hitTestHandle(cx, cy, cg.scale); hIdx >= 0 {
				if r, ok := e.selectedRealRect(pf, cg.srcW, cg.srcH); ok {
					e.dragKind = dragResizeLayer
					e.dragHandle = hIdx
					e.dragStartRect = r
					e.dragSnapshot = e.snapshot()
					e.hoverCursor = handleCursor(hIdx)
					g.Execute(pointer.GrabCmd{Tag: &e.canvasTag, ID: pe.PointerID})
				}
				continue
			}
			if cIdx := e.hitTestCanvasHandle(ptrDpX, ptrDpY, cg); cIdx >= 0 {
				e.dragKind = dragResizeCanvas
				e.dragHandle = cIdx
				e.dragStartSize = image.Pt(cg.srcW, cg.srcH)
				e.hoverCursor = handleCursor(cIdx)
				g.Execute(pointer.GrabCmd{Tag: &e.canvasTag, ID: pe.PointerID})
				continue
			}
			hitID := e.hitTestLayer(cx, cy, true)
			e.selected = hitID
			if hitID != "" {
				if r, ok := e.selectedRealRect(pf, cg.srcW, cg.srcH); ok {
					e.dragKind = dragMoveLayer
					e.dragStartRect = r
					e.dragSnapshot = e.snapshot()
					e.hoverCursor = pointer.CursorGrabbing
					g.Execute(pointer.GrabCmd{Tag: &e.canvasTag, ID: pe.PointerID})
				}
			} else {
				e.dragKind = dragNone
			}
			g.Execute(op.InvalidateCmd{})
		case pointer.Drag:
			if e.dragKind == dragNone || pe.PointerID != e.dragID {
				continue
			}
			// Always compute drag delta in screen-dp relative to drag start to prevent feedback jitter.
			s := max(0.1, e.dragStartScale)
			dx := (ptrDpX - e.dragStartPtrX) / float32(s)
			dy := (ptrDpY - e.dragStartPtrY) / float32(s)
			disableSnap := pe.Modifiers.Contain(key.ModAlt)
			switch e.dragKind {
			case dragMoveLayer:
				if e.selected == "" {
					continue
				}
				e.hoverCursor = pointer.CursorGrabbing
				nr := e.dragStartRect
				nr.X += dx
				nr.Y += dy
				snapped, guides := e.snapPosition(pf, e.selected, nr, cg.srcW, cg.srcH, cg.scale, disableSnap)
				e.guides = guides
				anchor := e.layerAnchor(pf, e.selected, cg.srcW, cg.srcH)
				e.activeScene().setRect(e.selected, snapped, float32(cg.srcW), float32(cg.srcH), anchor)
				e.syncLegacyFromScene()
				e.dragDirty = true
			case dragResizeLayer:
				if e.selected == "" {
					continue
				}
				minW, minH := layerMinSize(e.selected)
				lockAspect := e.layerLockAspect(pf, e.selected, cg.srcW, cg.srcH)
				nr, guides := e.applyDragResize(pf, e.selected, e.dragHandle, e.dragStartRect, dx, dy, minW, minH, lockAspect, cg.srcW, cg.srcH, cg.scale, disableSnap)
				e.guides = guides
				anchor := e.layerAnchor(pf, e.selected, cg.srcW, cg.srcH)
				e.activeScene().setRect(e.selected, nr, float32(cg.srcW), float32(cg.srcH), anchor)
				e.syncLegacyFromScene()
				e.dragDirty = true
			case dragResizeCanvas:
				dw := int(math.Round(float64(dx)))
				dh := int(math.Round(float64(dy)))
				nw, nh := e.dragStartSize.X, e.dragStartSize.Y
				// Preview stays centered: changing width by 2*dw moves the dragged edge 1:1 with the pointer.
				switch e.dragHandle {
				case 0: // NW
					nw -= dw * 2
					nh -= dh * 2
				case 1: // N
					nh -= dh * 2
				case 2: // NE
					nw += dw * 2
					nh -= dh * 2
				case 3: // E
					nw += dw * 2
				case 4: // SE
					nw += dw * 2
					nh += dh * 2
				case 5: // S
					nh += dh * 2
				case 6: // SW
					nw -= dw * 2
					nh += dh * 2
				case 7: // W
					nw -= dw * 2
				}
				minSz := minimumSize[e.target]
				nw = max(minSz.X, min(1200, nw))
				nh = max(minSz.Y, min(900, nh))
				e.previewSizes[e.target] = image.Pt(nw, nh)
				e.dragDirty = true
			}
			g.Execute(op.InvalidateCmd{})
		case pointer.Release, pointer.Cancel:
			if e.dragKind != dragNone && pe.PointerID == e.dragID {
				if e.dragDirty && (e.dragKind == dragMoveLayer || e.dragKind == dragResizeLayer) {
					e.history.push(e.dragSnapshot)
				}
				e.dragKind = dragNone
				e.dragDirty = false
				e.dragStartScale = 0
				e.guides = nil
				e.hoverCursor = pointer.CursorDefault
				g.Execute(op.InvalidateCmd{})
			}
		}
	}

	if e.hoverCursor != pointer.CursorDefault {
		e.hoverCursor.Add(g.Ops)
	}
}

func strokeRect(g C, x, y, w, h, t int, c ink) {
	if w <= 0 || h <= 0 || t <= 0 {
		return
	}
	box(g, x, y, w, t, 0, c)
	box(g, x, y+h-t, w, t, 0, c)
	box(g, x, y, t, h, 0, c)
	box(g, x+w-t, y, t, h, 0, c)
}

func (e *styleEditor) layerAnchor(f frame, id string, w, h int) uint8 {
	sc := e.activeScene()
	if tf, ok := sc.Layers[id]; ok && tf.Anchor != nil {
		return normalizeAnchor(*tf.Anchor)
	}
	if e.target == playing {
		return layerDefaultAnchor(playing, e.playing.Layout, id)
	}
	return layerDefaultAnchor(queue, 0, id)
}

func (e *styleEditor) layerLockAspect(f frame, id string, w, h int) bool {
	sc := e.activeScene()
	if tf, ok := sc.Layers[id]; ok && tf.LockAspect != nil {
		return *tf.LockAspect
	}
	return layerDefaultLockAspect(id)
}

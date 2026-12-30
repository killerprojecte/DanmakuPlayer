package main

import (
	"image"
	"math"
	"strconv"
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
	"gioui.org/text"
	"gioui.org/widget"
)

const (
	playingFontControl = iota
	lyricFontControl
	listFontControl
	footerHeightControl
	footerFontControl
	intervalControl
	customFontControl
)

type styleEditor struct {
	open, dark                bool
	target                    surface
	list                      listStyle
	playing                   playingStyle
	custom                    [3]customPalette
	scenes                    [3]sceneOverride
	title                     widget.Editor
	seconds                   int
	edit, save, cancel, reset widget.Clickable
	tabs, modes               [2]widget.Clickable
	layouts                   [3]widget.Clickable
	themes                    [presetCount + 3]widget.Clickable
	fields                    [4]widget.Clickable
	sliders                   [customFontControl + 1]boundedDrag
	numbers                   [intervalControl]widget.Editor
	focusedNumber             *widget.Editor
	share, customize          widget.Clickable
	picker                    paletteEditor

	// New layer-based editor state
	selected         string
	hovered          string
	showGrid         bool
	snapEnabled      bool
	previewState     int
	zoom             float64
	previewSizes     [3]image.Point
	sideTab          int // 0=layers, 1=inspector (used in narrow mode)
	sideTabBtns      [2]widget.Clickable
	winAppear        [3]widget.Clickable
	tplBtns          [3]widget.Clickable
	undoBtn, redoBtn widget.Clickable
	gridBtn, snapBtn widget.Clickable
	stateBtn         widget.Clickable
	zoomOut, zoomIn  widget.Clickable
	zoomFit          widget.Clickable
	deselectBtn      widget.Clickable
	propVisBtn       widget.Clickable
	propLockBtn      widget.Clickable
	aspectBtn        widget.Clickable
	resetLayerBtn    widget.Clickable
	stretchBtns      [2]widget.Clickable
	anchorBtns       [9]widget.Clickable
	alignBtns        [3]widget.Clickable
	geomFields       [4]widget.Editor
	geomFieldFocused *widget.Editor
	layerUI          map[string]*layerRowUI
	menu             contextMenuState
	history          editorHistory

	// Canvas interaction state
	canvasTag      byte
	keyTag         byte
	hits           []layerHit
	lastGeom       canvasGeom
	guides         []snapGuide
	hoverCursor    pointer.Cursor
	dragKind       int
	dragHandle     int
	dragID         pointer.ID
	dragStartX     float32
	dragStartY     float32
	dragStartPtrX  float32
	dragStartPtrY  float32
	dragStartScale float64
	dragStartRect  dpRect
	dragStartSize  image.Point
	dragDirty      bool
	dragSnapshot   editorSnapshot

	// Cached sample preview tracks (rebuilt only when locale changes)
	sampleLocale  string
	samplePlaying player.Track
	sampleQueue   []player.Track
	sampleLyric   string
}

func (e *styleEditor) begin(f frame) {
	e.open, e.dark, e.target = true, f.windowDark(playing), playing
	e.picker.open = false
	e.title.SingleLine = true
	e.title.MaxLen = 28
	e.list, e.playing, e.custom, e.seconds = f.List, f.Playing, f.Custom, f.Seconds
	e.scenes[playing] = f.Scenes[playing].clone()
	e.scenes[queue] = f.Scenes[queue].clone()
	e.title.SetText(e.list.Title)
	e.focusedNumber = nil
	e.geomFieldFocused = nil
	e.selected = ""
	e.hovered = ""
	e.showGrid = false
	e.snapEnabled = true
	e.previewState = previewStateSample
	e.zoom = 1
	e.previewSizes = [3]image.Point{}
	e.menu.open = false
	e.dragKind = dragNone
	e.dragDirty = false
	e.guides = nil
	e.hits = nil
	e.history.clear()
	e.sideTab = 0
	for i := range e.numbers {
		field := &e.numbers[i]
		field.SingleLine, field.Submit = true, true
		field.Filter, field.MaxLen = "0123456789", 2
		field.InputHint, field.Alignment = key.HintNumeric, text.Middle
	}
	e.syncNumbers()
}

func (e *styleEditor) snapshot() editorSnapshot {
	return editorSnapshot{
		target:  e.target,
		list:    e.list,
		playing: e.playing,
		custom:  e.custom,
		scenes:  [3]sceneOverride{e.scenes[0].clone(), e.scenes[1].clone(), e.scenes[2].clone()},
		seconds: e.seconds,
		title:   e.title.Text(),
	}
}

func (e *styleEditor) restore(snap editorSnapshot) {
	e.target = snap.target
	e.list = snap.list
	e.playing = snap.playing
	e.custom = snap.custom
	e.scenes[playing] = snap.scenes[playing].clone()
	e.scenes[queue] = snap.scenes[queue].clone()
	e.seconds = snap.seconds
	e.title.SetText(snap.title)
	e.focusedNumber = nil
	e.geomFieldFocused = nil
	e.syncNumbers()
}

func (e *styleEditor) pushHistory() {
	e.history.push(e.snapshot())
}

func (e *styleEditor) undo() {
	if snap, ok := e.history.popUndo(e.snapshot()); ok {
		e.restore(snap)
	}
}

func (e *styleEditor) redo() {
	if snap, ok := e.history.popRedo(e.snapshot()); ok {
		e.restore(snap)
	}
}

func (e *styleEditor) theme() *int {
	if e.target == playing {
		return &e.playing.Theme
	}
	return &e.list.Theme
}

func (e *styleEditor) previewDark(f frame) bool {
	return resolveWindowDark(e.scenes[e.target].Appearance, e.dark)
}

func (e *styleEditor) apply(cfg settings) settings {
	cfg.List, cfg.Playing, cfg.Custom, cfg.Seconds = e.list, e.playing, e.custom, e.seconds
	cfg.Scenes[playing] = e.scenes[playing].clone()
	cfg.Scenes[queue] = e.scenes[queue].clone()
	cfg.Scenes[playing].normalize(playing)
	cfg.Scenes[queue].normalize(queue)
	return cfg
}

func (e *styleEditor) applyPlayingTemplate(layoutIdx int) {
	if layoutIdx < classic || layoutIdx > typography {
		return
	}
	e.pushHistory()
	e.playing.Layout = layoutIdx
	// Reset layout overrides when switching template, while keeping window appearance.
	app := e.scenes[playing].Appearance
	e.scenes[playing] = sceneOverride{Appearance: app}
	e.selected = ""
	e.syncNumbers()
}

func (e *styleEditor) resetCurrentTarget() {
	if e.target == playing {
		e.playing = defaultPlayingStyle()
		e.scenes[playing] = sceneOverride{}
	} else {
		e.list, e.seconds = defaultStyle(), 8
		e.title.SetText("")
		e.scenes[queue] = sceneOverride{}
	}
	e.selected = ""
	e.previewSizes[e.target] = image.Point{}
	e.syncNumbers()
}

func (e *styleEditor) syncNumbers() {
	for i, size := range []int{e.playing.Font, e.playing.LyricFont, e.list.Font, e.list.FooterHeight, e.list.FooterFont} {
		want := strconv.Itoa(size)
		if e.numbers[i].Text() != want {
			e.numbers[i].SetText(want)
		}
	}
}

func (e *styleEditor) setLayerVisible(id string, visible bool) {
	sc := e.activeScene()
	sc.setHidden(id, !visible, e.templateDefaultVisible(id))
	if e.target == playing {
		switch id {
		case layerBadge:
			e.playing.User = visible
		case layerArtist:
			e.playing.Artist = visible
		case layerProgress:
			e.playing.Progress = visible
		case layerLyric:
			e.playing.Lyric = visible
		}
	} else if id == layerQueueFooter {
		e.list.Footer = visible
	}
}

func (e *styleEditor) resetSingleLayer(id string) {
	sc := e.activeScene()
	sc.resetLayer(id)
	if e.target == playing {
		def := defaultPlayingStyle()
		switch id {
		case layerTitle:
			e.playing.Font = def.Font
		case layerLyric:
			e.playing.Lyric = def.Lyric
			e.playing.LyricFont = def.LyricFont
		case layerBadge:
			e.playing.User = def.User
		case layerArtist:
			e.playing.Artist = def.Artist
		case layerProgress:
			e.playing.Progress = def.Progress
		}
	} else {
		def := defaultStyle()
		switch id {
		case layerQueueList:
			e.list.Font = def.Font
		case layerQueueFooter:
			e.list.Footer = def.Footer
			e.list.FooterHeight = def.FooterHeight
			e.list.FooterFont = def.FooterFont
		}
	}
	e.syncNumbers()
}

// Keep legacy booleans/sizes aligned with scene layer overrides so settings remain consistent.
func (e *styleEditor) syncLegacyFromScene() {
	if e.target == playing {
		sc := e.scenes[playing]
		for _, pair := range []struct {
			id   string
			dest *bool
		}{
			{layerBadge, &e.playing.User},
			{layerArtist, &e.playing.Artist},
			{layerProgress, &e.playing.Progress},
			{layerLyric, &e.playing.Lyric},
		} {
			if tf, ok := sc.Layers[pair.id]; ok && tf.Hidden != nil {
				*pair.dest = !*tf.Hidden
			}
		}
		if tf, ok := sc.Layers[layerTitle]; ok && tf.Font != nil {
			e.playing.Font = max(minFontSize, min(maxPlayingFont, *tf.Font))
		}
		if tf, ok := sc.Layers[layerLyric]; ok && tf.Font != nil {
			e.playing.LyricFont = max(minFontSize, min(maxLyricFont, *tf.Font))
		}
		e.syncNumbers()
		return
	}
	sc := e.scenes[queue]
	if tf, ok := sc.Layers[layerQueueFooter]; ok {
		if tf.Hidden != nil {
			e.list.Footer = !*tf.Hidden
		}
		if tf.Font != nil {
			e.list.FooterFont = max(minFontSize, min(maxFooterFont, *tf.Font))
		}
		if tf.hasGeometry() {
			e.list.FooterHeight = max(e.list.minFooterHeight(), min(maxFooterHeight, int(math.Round(float64(*tf.H)))))
		}
	}
	if tf, ok := sc.Layers[layerQueueList]; ok && tf.Font != nil {
		e.list.Font = max(minFontSize, min(maxListFont, *tf.Font))
	}
	e.syncNumbers()
}

func (e *styleEditor) syncSceneFromLegacy() {
	if e.target == playing {
		sc := &e.scenes[playing]
		def := defaultPlayingStyle()
		sc.setHidden(layerBadge, !e.playing.User, def.User)
		sc.setHidden(layerArtist, !e.playing.Artist, def.Artist)
		sc.setHidden(layerProgress, !e.playing.Progress, def.Progress)
		sc.setHidden(layerLyric, !e.playing.Lyric, def.Lyric)
	} else {
		sc := &e.scenes[queue]
		def := defaultStyle()
		sc.setHidden(layerQueueFooter, !e.list.Footer, def.Footer)
	}
}

func (v *view) choice(g C, b *widget.Clickable, x, y, w, h int, label string, selected bool) bool {
	bg, fg := v.paper, v.muted
	if selected {
		bg, fg = v.purple, v.panel
	}
	return v.button(g, b, x, y, w, h, 9, bg, fg, "", label, label, true)
}

func (v *view) editStyles(g C, f frame) {
	w, h := size(g)
	e := &v.editor

	// Keep the existing palette picker experience cleanly integrated beside live preview.
	if e.picker.open {
		panel := min(402, w/2-18)
		left, top, cw, ch := 42, 140, panel-36, h-162
		box(g, 24, top, panel, ch, 17, v.panel)
		v.palettePanel(g, f, left, top, cw, ch)
		f.settings = e.apply(f.settings)
		f.Custom[e.picker.slot] = e.picker.draft
		if e.target == playing {
			f.Playing.Theme = presetCount + e.picker.slot
		} else {
			f.List.Theme = presetCount + e.picker.slot
		}
		at(g, panel+40, top, w-panel-64, ch, func(g C) { v.preview(g, f) })
		return
	}

	// Global editor keyboard shortcuts (when no text input is focused).
	if e.focusedNumber == nil && e.geomFieldFocused == nil && !g.Focused(&e.title) {
		v.handleEditorKeys(g, f)
	}

	// Top toolbar row
	const barY, barH = 84, 36
	if v.button(g, &e.cancel, 16, barY, 36, barH, 9, v.panel, v.navy, "back", "", f.t("closeEditor"), true) {
		e.open = false
		return
	}
	for i, keyName := range []string{"playing", "queueWindow"} {
		k := surface(i + 1)
		if v.choice(g, &e.tabs[i], 60+98*i, barY, 92, barH, f.t(keyName), e.target == k) {
			if e.target != k {
				e.target = k
				e.selected = ""
				e.hovered = ""
				e.menu.open = false
				e.dark = resolveWindowDark(e.scenes[k].Appearance, f.dark)
				e.syncNumbers()
				e.focusedNumber = nil
				e.geomFieldFocused = nil
			}
		}
	}

	// Middle toolbar actions (compact, adapts to narrow width)
	midX := 264
	if w >= 860 {
		if v.button(g, &e.undoBtn, midX, barY+3, 46, 30, 8, v.panel, v.navy, "", f.t("undo"), f.t("undo"), e.history.canUndo()) {
			e.undo()
		}
		if v.button(g, &e.redoBtn, midX+50, barY+3, 46, 30, 8, v.panel, v.navy, "", f.t("redo"), f.t("redo"), e.history.canRedo()) {
			e.redo()
		}
		if v.choice(g, &e.gridBtn, midX+104, barY+3, 46, 30, f.t("grid"), e.showGrid) {
			e.showGrid = !e.showGrid
		}
		if v.choice(g, &e.snapBtn, midX+154, barY+3, 46, 30, f.t("snap"), e.snapEnabled) {
			e.snapEnabled = !e.snapEnabled
		}
		stateLabels := []string{"stateSample", "stateLive", "stateIdle", "stateFailure", "stateEmpty"}
		if v.button(g, &e.stateBtn, midX+208, barY+3, 72, 30, 8, v.pale, v.purple, "", f.t(stateLabels[e.previewState]), f.t("previewState"), true) {
			e.previewState = (e.previewState + 1) % len(stateLabels)
		}
	} else {
		if v.button(g, &e.undoBtn, midX, barY+3, 40, 30, 8, v.panel, v.navy, "", "↶", f.t("undo"), e.history.canUndo()) {
			e.undo()
		}
		if v.button(g, &e.redoBtn, midX+44, barY+3, 40, 30, 8, v.panel, v.navy, "", "↷", f.t("redo"), e.history.canRedo()) {
			e.redo()
		}
	}

	// Right-side primary buttons (save keeps editor open for iterative tweaking)
	if v.button(g, &e.reset, w-218, barY, 82, barH, 10, v.panel, v.muted, "", f.t("reset"), f.t("resetWindow"), true) {
		e.pushHistory()
		e.resetCurrentTarget()
	}
	save := v.button(g, &e.save, w-130, barY, 112, barH, 10, v.purple, v.panel, "", f.t("save"), f.t("save"), true)
	if save {
		if err := v.s.applyStyle(e.apply(f.settings)); err != nil {
			v.s.warn("saveError")
			return
		}
		v.s.warn("styleSaved")
		return
	}

	// Three-column studio workspace (collapses to 2 columns on narrow windows < 860dp).
	top := 130
	ch := h - top - 16
	if w >= 860 {
		leftW := 192
		rightW := 248
		canvasX := 16 + leftW + 12
		canvasW := w - canvasX - rightW - 28
		v.layersPanel(g, f, 16, top, leftW, ch)
		v.canvasArea(g, f, canvasX, top, canvasW, ch)
		v.inspectorPanel(g, f, w-rightW-16, top, rightW, ch)
	} else {
		sideW := 240
		for i, keyName := range []string{"layers", "inspector"} {
			if v.choice(g, &e.sideTabBtns[i], 16+i*122, top, 116, 28, f.t(keyName), e.sideTab == i) {
				e.sideTab = i
			}
		}
		if e.sideTab == 0 {
			v.layersPanel(g, f, 16, top+34, sideW, ch-34)
		} else {
			v.inspectorPanel(g, f, 16, top+34, sideW, ch-34)
		}
		canvasX := 16 + sideW + 12
		v.canvasArea(g, f, canvasX, top, w-canvasX-16, ch)
	}

	// Render floating right-click context menu on top of everything.
	v.renderContextMenu(g, f, w, h)

	// Hover tooltip for the icon-only back button.
	if e.cancel.Hovered() {
		tip := f.t("closeEditor")
		box(g, 16, barY+barH+6, 52, 26, 7, v.navy)
		v.center(g, 16, barY+barH+6, 52, 26, 12, v.panel, true, tip)
	}
}

func (v *view) handleEditorKeys(g C, f frame) {
	e := &v.editor
	event.Op(g.Ops, &e.keyTag)
	for {
		ev, ok := g.Event(
			key.Filter{Name: key.NameLeftArrow},
			key.Filter{Name: key.NameRightArrow},
			key.Filter{Name: key.NameUpArrow},
			key.Filter{Name: key.NameDownArrow},
			key.Filter{Name: key.NameEscape},
			key.Filter{Name: "Z", Required: key.ModShortcut},
			key.Filter{Name: "Y", Required: key.ModShortcut},
		)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		switch ke.Name {
		case key.NameEscape:
			if e.menu.open {
				e.menu.open = false
			} else {
				e.selected = ""
			}
			g.Execute(op.InvalidateCmd{})
		case "Z":
			if ke.Modifiers.Contain(key.ModShift) {
				e.redo()
			} else {
				e.undo()
			}
			g.Execute(op.InvalidateCmd{})
		case "Y":
			e.redo()
			g.Execute(op.InvalidateCmd{})
		case key.NameLeftArrow, key.NameRightArrow, key.NameUpArrow, key.NameDownArrow:
			if e.selected == "" || e.selected == layerBg {
				continue
			}
			sc := e.activeScene()
			if sc.isLocked(e.selected) {
				continue
			}
			step := float32(1)
			if ke.Modifiers.Contain(key.ModShift) {
				step = 10
			}
			dim := e.effectivePreviewSize(f)
			layers := e.resolvedLayers(f, dim.X, dim.Y)
			res, ok := layers[e.selected]
			if !ok {
				continue
			}
			nr := res.Rect
			switch ke.Name {
			case key.NameLeftArrow:
				nr.X -= step
			case key.NameRightArrow:
				nr.X += step
			case key.NameUpArrow:
				nr.Y -= step
			case key.NameDownArrow:
				nr.Y += step
			}
			e.pushHistory()
			sc.setRect(e.selected, nr, float32(dim.X), float32(dim.Y), res.Anchor)
			e.syncLegacyFromScene()
			g.Execute(op.InvalidateCmd{})
		}
	}
}

func (f *frame) previewData(k surface) string {
	if k == playing && f.Current.Number != 0 {
		return f.t("previewPlaying")
	}
	if k == queue && len(f.Queue) != 0 {
		return f.t("actual")
	}
	f.Notice = player.Notice{}
	artists := strings.Split(f.t("sampleArtists"), "|")
	users := strings.Split(f.t("sampleUsers"), "|")
	for i, title := range strings.Split(f.t("sampleTitles"), "|") {
		t := player.Track{Number: i + 1, Song: music.Song{Title: title, Artist: artists[i%len(artists)]}, User: users[i%len(users)]}
		if k == playing {
			f.Current, f.Ready, f.Paused = t, true, false
			f.Current.Duration, f.Elapsed, f.Lyric = 238, 86*time.Second, f.t("sampleLyric")
			break
		}
		f.Queue = append(f.Queue, t)
	}
	return f.t("sample")
}

func previewSize(source image.Point, w, h int) (int, int, float64) {
	scale := min(1, float64(w)/float64(source.X), float64(h)/float64(source.Y))
	return int(math.Ceil(float64(source.X) * scale)), int(math.Ceil(float64(source.Y) * scale)), scale
}

// Used while the inline color picker is open so the live preview stays visible.
func (v *view) preview(g C, f frame) {
	w, h := size(g)
	e := &v.editor
	k := e.target
	dim := e.effectivePreviewSize(f)
	box(g, 0, 0, w, h, 17, v.stage)
	v.text(g, 18, 12, 77, 30, 15, v.navy, true, f.t("preview"))
	v.text(g, 96, 12, w-236, 30, 13, v.muted, false, f.previewData(k))
	if e.scenes[k].Appearance == appearanceFollow {
		for i, mode := range []string{"light", "dark"} {
			if v.choice(g, &e.modes[i], w-136+62*i, 12, 56, 30, f.t(mode), e.dark == (i == 1)) {
				e.dark = i == 1
				if e.picker.open {
					e.picker.focus(e.dark, e.picker.role)
				}
			}
		}
	} else {
		modeKey := e.scenes[k].Appearance
		e.dark = modeKey == appearanceDark
		v.label(g, w-136, 12, 118, 30, 12, v.purple, true, layout.E, f.t(modeKey))
	}
	f.dark = resolveWindowDark(e.scenes[k].Appearance, e.dark)
	pw, ph, scale := previewSize(dim, w-32, h-122)
	at(g, (w-pw)/2, (h-ph)/2-6, pw, ph, func(g C) {
		defer op.Affine(f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(float32(scale), float32(scale)))).Push(g.Ops).Pop()
		g.Constraints = layout.Exact(image.Pt(px(g, dim.X), px(g, dim.Y)))
		if k == playing {
			v.drawPlaying(g, f, false)
		} else {
			v.drawList(g, f, nil)
		}
	})
	caption := strconv.Itoa(dim.X) + " × " + strconv.Itoa(dim.Y)
	if k == queue {
		caption += "   ·   " + f.t("rowsPerPage", queueEffectiveCapacity(f.List, f.Scenes[queue], dim.Y))
	}
	v.center(g, 8, h-59, w-16, 25, 14, v.navy, true, caption)
	v.center(g, 8, h-35, w-16, 23, 13, v.muted, false, f.t("previewSize"))
}

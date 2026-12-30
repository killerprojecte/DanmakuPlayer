package main

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strconv"
	"strings"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget"
)

type layerRowUI struct {
	pick       widget.Clickable
	eye        widget.Clickable
	lock       widget.Clickable
	rightTag   byte
	dragTag    byte
	dragging   bool
	dragID     pointer.ID
	dragStartY float32
}

type contextMenuItem struct {
	label    string
	action   string
	disabled bool
	divider  bool
}

type contextMenuState struct {
	open     bool
	layerID  string // empty => canvas blank menu
	x, y     float32
	items    []contextMenuItem
	buttons  []widget.Clickable
	closeTag byte
}

func (e *styleEditor) openContextMenu(layerID string, x, y, metric float32, fromLayerList bool) {
	m := &e.menu
	m.open = true
	m.layerID = layerID
	m.x = x / max(0.5, metric)
	m.y = y / max(0.5, metric)
	m.items = nil
	if layerID == "" {
		gridLabel := "showGrid"
		if e.showGrid {
			gridLabel = "hideGrid"
		}
		snapLabel := "enableSnap"
		if e.snapEnabled {
			snapLabel = "disableSnap"
		}
		m.items = []contextMenuItem{
			{label: gridLabel, action: "toggleGrid"},
			{label: snapLabel, action: "toggleSnap"},
			{divider: true},
			{label: "followGlobal", action: "appearance:" + appearanceFollow},
			{label: "light", action: "appearance:" + appearanceLight},
			{label: "dark", action: "appearance:" + appearanceDark},
			{divider: true},
			{label: "resetCanvas", action: "resetCanvas"},
		}
	} else {
		sc := e.activeScene()
		isBg := layerID == layerBg
		locked := sc.isLocked(layerID)
		vis := e.layerVisible(layerID)
		visLabel := "hideLayer"
		if !vis {
			visLabel = "showLayer"
		}
		lockLabel := "lockLayer"
		if locked {
			lockLabel = "unlockLayer"
		}
		m.items = append(m.items,
			contextMenuItem{label: "editProps", action: "focusProps"},
			contextMenuItem{label: visLabel, action: "toggleVis"},
		)
		if !isBg {
			m.items = append(m.items,
				contextMenuItem{label: lockLabel, action: "toggleLock"},
				contextMenuItem{divider: true},
				contextMenuItem{label: "alignCanvasCenterH", action: "align:centerH", disabled: locked},
				contextMenuItem{label: "alignCanvasCenterV", action: "align:centerV", disabled: locked},
				contextMenuItem{label: "alignCanvasLeft", action: "align:left", disabled: locked},
				contextMenuItem{label: "alignCanvasRight", action: "align:right", disabled: locked},
				contextMenuItem{label: "alignCanvasTop", action: "align:top", disabled: locked},
				contextMenuItem{label: "alignCanvasBottom", action: "align:bottom", disabled: locked},
				contextMenuItem{label: "alignCanvasFillW", action: "align:fillW", disabled: locked},
				contextMenuItem{divider: true},
				contextMenuItem{label: "bringFront", action: "order:front"},
				contextMenuItem{label: "moveUp", action: "order:up"},
				contextMenuItem{label: "moveDown", action: "order:down"},
				contextMenuItem{label: "sendBack", action: "order:back"},
				contextMenuItem{divider: true},
				contextMenuItem{label: "resetLayer", action: "resetLayer"},
			)
		}
		_ = fromLayerList
	}
	if len(m.buttons) < len(m.items) {
		m.buttons = make([]widget.Clickable, len(m.items))
	}
}

func (e *styleEditor) runMenuAction(f frame, action string) {
	id := e.menu.layerID
	e.menu.open = false
	dim := e.effectivePreviewSize(f)
	w, h := dim.X, dim.Y
	sc := e.activeScene()

	switch {
	case action == "toggleGrid":
		e.showGrid = !e.showGrid
	case action == "toggleSnap":
		e.snapEnabled = !e.snapEnabled
	case strings.HasPrefix(action, "appearance:"):
		e.pushHistory()
		mode := strings.TrimPrefix(action, "appearance:")
		sc.Appearance = mode
		if mode == appearanceLight {
			e.dark = false
		} else if mode == appearanceDark {
			e.dark = true
		}
	case action == "resetCanvas":
		e.pushHistory()
		e.resetCurrentTarget()
	case action == "focusProps":
		e.selected = id
		e.sideTab = 1 // Inspector tab in narrow mode
	case action == "toggleVis":
		if id != "" {
			e.pushHistory()
			e.setLayerVisible(id, !e.layerVisible(id))
		}
	case action == "toggleLock":
		if id != "" && id != layerBg {
			e.pushHistory()
			sc.setLocked(id, !sc.isLocked(id))
		}
	case strings.HasPrefix(action, "align:"):
		if id == "" || id == layerBg || sc.isLocked(id) {
			return
		}
		layers := e.resolvedLayers(f, w, h)
		res, ok := layers[id]
		if !ok {
			return
		}
		kind := strings.TrimPrefix(action, "align:")
		nr := alignRectToCanvas(res.Rect, float32(w), float32(h), kind)
		e.pushHistory()
		sc.setRect(id, nr, float32(w), float32(h), res.Anchor)
		e.syncLegacyFromScene()
	case strings.HasPrefix(action, "order:"):
		if id == "" || id == layerBg {
			return
		}
		e.pushHistory()
		switch strings.TrimPrefix(action, "order:") {
		case "front":
			sc.moveLayerExtreme(e.target, id, true)
		case "back":
			sc.moveLayerExtreme(e.target, id, false)
		case "up":
			sc.moveLayerStep(e.target, id, 1)
		case "down":
			sc.moveLayerStep(e.target, id, -1)
		}
	case action == "resetLayer":
		if id != "" {
			e.pushHistory()
			e.resetSingleLayer(id)
		}
	}
}

func (e *styleEditor) templateDefaultVisible(id string) bool {
	if e.target == playing {
		return playingTemplateVisible(id, e.playing.Layout, defaultPlayingStyle())
	}
	return queueTemplateVisible(id, defaultStyle())
}

func (e *styleEditor) layerVisible(id string) bool {
	sc := e.activeScene()
	if tf, ok := sc.Layers[id]; ok && tf.Hidden != nil {
		return !*tf.Hidden
	}
	if e.target == playing {
		return playingTemplateVisible(id, e.playing.Layout, e.playing)
	}
	return queueTemplateVisible(id, e.list)
}

func (v *view) layersPanel(g C, f frame, x, y, w, h int) {
	e := &v.editor
	box(g, x, y, w, h, 16, v.panel)
	v.text(g, x+14, y+10, w-28, 24, 14, v.navy, true, f.t("layers"))
	box(g, x+12, y+38, w-24, 1, 0, v.subtle)

	// Draw order is bottom -> top; show top -> bottom like a paint/design app.
	sc := e.activeScene()
	drawOrder := sc.resolvedOrder(e.target)
	rowH := 34
	listTop := y + 46
	maxListH := h - 98
	if maxListH < rowH {
		maxListH = rowH
	}
	for i := len(drawOrder) - 1; i >= 0; i-- {
		id := drawOrder[i]
		displayIdx := len(drawOrder) - 1 - i
		ry := listTop + displayIdx*(rowH+2)
		if ry+rowH > listTop+maxListH {
			break
		}
		if e.layerUI == nil {
			e.layerUI = map[string]*layerRowUI{}
		}
		ui := e.layerUI[id]
		if ui == nil {
			ui = &layerRowUI{}
			e.layerUI[id] = ui
		}
		selected := e.selected == id
		vis := e.layerVisible(id)
		locked := sc.isLocked(id)
		isBg := id == layerBg

		rowBg := v.panel
		if selected {
			rowBg = v.pale
		} else if !vis {
			rowBg = v.paper
		}
		box(g, x+8, ry, w-16, rowH, 8, rowBg)
		if selected {
			strokeRect(g, x+8, ry, w-16, rowH, 1, v.purple)
		}

		// Main row click + right-click + drag-to-reorder.
		rowW := w - 76
		if isBg {
			rowW = w - 48
		}
		at(g, x+8, ry, rowW, rowH, func(g C) {
			event.Op(g.Ops, &ui.dragTag)
			for {
				ev, ok := g.Event(pointer.Filter{
					Target: &ui.dragTag,
					Kinds:  pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel,
				})
				if !ok {
					break
				}
				pe := ev.(pointer.Event)
				switch pe.Kind {
				case pointer.Press:
					if pe.Source == pointer.Mouse && pe.Buttons == pointer.ButtonSecondary {
						e.selected = id
						scale := max(0.5, g.Metric.PxPerDp)
						e.openContextMenu(id, pe.Position.X/scale+float32(x+8), pe.Position.Y/scale+float32(ry), 1, true)
						g.Execute(op.InvalidateCmd{})
						continue
					}
					if pe.Source == pointer.Mouse && pe.Buttons != pointer.ButtonPrimary {
						continue
					}
					e.selected = id
					if !isBg {
						ui.dragging = true
						ui.dragID = pe.PointerID
						ui.dragStartY = pe.Position.Y
						g.Execute(pointer.GrabCmd{Tag: &ui.dragTag, ID: pe.PointerID})
					}
					g.Execute(op.InvalidateCmd{})
				case pointer.Drag:
					if !ui.dragging || pe.PointerID != ui.dragID || isBg {
						continue
					}
					step := px(g, rowH+2)
					if step > 0 {
						delta := pe.Position.Y - ui.dragStartY
						if delta > float32(step)*0.65 && i > 1 {
							e.pushHistory()
							sc.moveLayerStep(e.target, id, -1)
							ui.dragStartY = pe.Position.Y
							g.Execute(op.InvalidateCmd{})
						} else if delta < -float32(step)*0.65 && i < len(drawOrder)-1 {
							e.pushHistory()
							sc.moveLayerStep(e.target, id, 1)
							ui.dragStartY = pe.Position.Y
							g.Execute(op.InvalidateCmd{})
						}
					}
				case pointer.Release, pointer.Cancel:
					if ui.dragging && pe.PointerID == ui.dragID {
						ui.dragging = false
					}
				}
			}
			labelCol := v.navy
			if selected {
				labelCol = v.purple
			} else if !vis {
				labelCol = v.muted
			}
			// Small dot showing customized geometry.
			if tf, ok := sc.Layers[id]; ok && !tf.empty() {
				box(g, 8, (rowH-5)/2, 5, 5, 3, v.purple)
			}
			v.text(g, 18, 0, rowW-20, rowH, 12, labelCol, selected, f.t(layerLabelKey(id)))
		})

		// Eye toggle button.
		eyeBg, eyeFg := v.paper, v.muted
		if vis {
			eyeBg, eyeFg = v.pale, v.purple
		}
		if v.button(g, &ui.eye, x+w-36, ry+5, 24, 24, 6, eyeBg, eyeFg, "", "", f.t("visibility"), true) {
			e.pushHistory()
			e.setLayerVisible(id, !vis)
		}
		drawEyeGlyph(g, x+w-30, ry+11, 12, eyeFg, vis)

		// Lock toggle button (not on background).
		if !isBg {
			lockBg, lockFg := v.paper, v.muted
			if locked {
				lockBg, lockFg = v.navy, v.panel
			}
			if v.button(g, &ui.lock, x+w-64, ry+5, 24, 24, 6, lockBg, lockFg, "", "", f.t("lockLayer"), true) {
				e.pushHistory()
				sc.setLocked(id, !locked)
			}
			drawLockGlyph(g, x+w-57, ry+11, 10, lockFg, locked)
		}
	}

	// Bottom template quick bar inside layers panel.
	footY := y + h - 46
	box(g, x+12, footY-4, w-24, 1, 0, v.subtle)
	if e.target == playing {
		btnW := (w - 30) / 3
		for i, key := range []string{"classic", "vinyl", "typography"} {
			selected := e.playing.Layout == i
			if v.choice(g, &e.tplBtns[i], x+10+i*(btnW+5), footY+4, btnW, 30, shortTemplateLabel(f.t(key)), selected) {
				e.applyPlayingTemplate(i)
			}
		}
	} else {
		v.center(g, x+12, footY+4, w-24, 30, 12, v.muted, false, f.t("template")+": "+f.t("queueDefault"))
	}
}

func shortTemplateLabel(s string) string {
	r := []rune(s)
	if len(r) > 2 {
		return string(r[:2])
	}
	return s
}

func drawEyeGlyph(g C, x, y, n int, c ink, open bool) {
	box(g, x, y+n/4, n, max(2, n/2), n/4, c)
	if open {
		box(g, x+n/2-2, y+n/2-2, 4, 4, 2, white)
	} else {
		// Single horizontal slash bar keeps draw ops minimal.
		box(g, x+1, y+n/2-1, max(2, n-2), 2, 1, white)
	}
}

func drawLockGlyph(g C, x, y, n int, c ink, locked bool) {
	// Body
	box(g, x+1, y+n/2, n-2, n/2+1, 2, c)
	// Shackle
	if locked {
		box(g, x+2, y+1, n-4, n/2, (n-4)/2, c)
		box(g, x+4, y+3, max(2, n-8), max(2, n/2-2), 1, white)
	} else {
		box(g, x+2, y, 2, n/2, 1, c)
	}
}

func (v *view) inspectorPanel(g C, f frame, x, y, w, h int) {
	e := &v.editor
	box(g, x, y, w, h, 16, v.panel)
	if e.selected == "" {
		v.canvasGlobalInspector(g, f, x, y, w, h)
		return
	}
	v.layerInspector(g, f, x, y, w, h, e.selected)
}

func (v *view) canvasGlobalInspector(g C, f frame, x, y, w, h int) {
	e := &v.editor
	cw := w - 28
	lx := x + 14
	cy := y + 12

	v.text(g, lx, cy, cw, 22, 14, v.navy, true, f.t("inspector"))
	cy += 26
	box(g, lx, cy, cw, 1, 0, v.subtle)
	cy += 10

	// Template selection
	v.text(g, lx, cy, cw, 20, 12, v.muted, true, f.t("template"))
	cy += 24
	if e.target == playing {
		bw := (cw - 8) / 3
		for i, key := range []string{"classic", "vinyl", "typography"} {
			if v.choice(g, &e.layouts[i], lx+i*(bw+4), cy, bw, 30, f.t(key), e.playing.Layout == i) {
				e.applyPlayingTemplate(i)
			}
		}
		cy += 38
	} else {
		box(g, lx, cy, cw, 30, 8, v.pale)
		v.center(g, lx, cy, cw, 30, 12, v.purple, true, f.t("queueDefault"))
		cy += 38
	}

	// Independent window appearance: follow global | light | dark
	sc := e.activeScene()
	v.text(g, lx, cy, cw, 20, 12, v.muted, true, f.t("windowAppearance"))
	cy += 24
	bw := (cw - 8) / 3
	for i, opt := range []struct {
		mode  string
		label string
	}{
		{appearanceFollow, "followGlobal"},
		{appearanceLight, "light"},
		{appearanceDark, "dark"},
	} {
		selected := sc.Appearance == opt.mode
		if v.choice(g, &e.winAppear[i], lx+i*(bw+4), cy, bw, 29, f.t(opt.label), selected) {
			e.pushHistory()
			sc.Appearance = opt.mode
			if opt.mode == appearanceLight {
				e.dark = false
			} else if opt.mode == appearanceDark {
				e.dark = true
			}
		}
	}
	cy += 32
	if sc.Appearance == appearanceFollow {
		// Allow previewing light/dark palettes when following global.
		v.text(g, lx, cy, cw-98, 22, 11, v.muted, false, f.t("followGlobalHint"))
		for i, mode := range []string{"light", "dark"} {
			if v.choice(g, &e.modes[i], lx+cw-92+48*i, cy, 44, 22, f.t(mode), e.dark == (i == 1)) {
				e.dark = i == 1
				if e.picker.open {
					e.picker.focus(e.dark, e.picker.role)
				}
			}
		}
		cy += 28
	} else {
		cy += 6
	}

	box(g, lx, cy, cw, 1, 0, v.subtle)
	cy += 10

	// Palette selector (3 built-in + 3 custom slots + link button).
	v.text(g, lx, cy, 60, 24, 12, v.muted, true, f.t("paletteSection"))
	selected := e.theme()
	if *selected >= presetCount {
		if v.button(g, &e.customize, lx+cw-124, cy, 50, 24, 6, v.pale, v.purple, "", f.t("editPaletteShort"), f.t("editPalette"), true) {
			e.openPalette(*selected - presetCount)
		}
	}
	link := "copyToQueue"
	if e.target == queue {
		link = "copyToPlayer"
	}
	if e.list.Theme == e.playing.Theme {
		v.label(g, lx+cw-70, cy, 70, 24, 11, v.muted, false, layout.E, f.t("bothWindows"))
	} else if v.button(g, &e.share, lx+cw-70, cy, 70, 24, 6, v.pale, v.purple, "", f.t(link), f.t(link), true) {
		e.pushHistory()
		e.list.Theme, e.playing.Theme = *selected, *selected
	}
	cy += 30
	pf := f
	pf.Custom = e.custom
	pf.dark = e.previewDark(f)
	tn := (cw - 12) / 3
	for i := range e.themes {
		tx, ty := lx+(i%3)*(tn+6), cy+(i/3)*34
		slot := i - presetCount
		empty := slot >= 0 && e.custom[slot] == (customPalette{})
		if *selected == i {
			box(g, tx-2, ty-2, tn+4, 32, 9, v.purple)
			box(g, tx-1, ty-1, tn+2, 30, 8, v.panel)
		}
		bg, fg := v.paper, v.muted
		var name string
		if empty {
			name = "+" + strconv.Itoa(slot+1)
		} else {
			p := pf.palette(i)
			bg, fg = p.end, p.title
			if slot < 0 {
				name = f.t(p.name)
			} else {
				name = e.custom[slot].Name
				if name == "" {
					name = f.t("customSlot", slot+1)
				}
			}
		}
		if v.button(g, &e.themes[i], tx, ty, tn, 28, 7, bg, fg, "", name, name, true) {
			if empty {
				e.openPalette(slot)
			} else {
				e.pushHistory()
				*selected = i
			}
		}
	}
	cy += 76

	// Queue-specific global options.
	if e.target == queue {
		box(g, lx, cy, cw, 1, 0, v.subtle)
		cy += 10
		v.text(g, lx, cy, cw, 20, 12, v.muted, true, f.t("queueSection"))
		cy += 24
		v.text(g, lx, cy, 56, 30, 12, v.navy, false, f.t("listTitle"))
		v.field(g, &e.title, lx+58, cy, cw-58, 30, f.t("queue"))
		e.list.Title = strings.TrimSpace(e.title.Text())
		cy += 38
		v.adjustCompact(g, f, intervalControl, lx, cy, cw, "interval", &e.seconds, 3, 60)
		cy += 38
		v.text(g, lx, cy, 48, 28, 12, v.navy, false, f.t("show"))
		v.compactBool(g, &e.fields[0], lx+50, cy, (cw-56)/2, 28, f.t("showUser"), &e.list.User)
		v.compactBool(g, &e.fields[1], lx+50+(cw-56)/2+6, cy, (cw-56)/2, 28, f.t("showArtist"), &e.list.Artist)
		cy += 36
	} else {
		box(g, lx, cy, cw, 1, 0, v.subtle)
		cy += 12
		v.text(g, lx, cy, cw, 34, 11, v.muted, false, f.t("noSelectionHint"))
		cy += 40
	}

	// Quick footer note
	if cy+26 < y+h {
		v.text(g, lx, y+h-30, cw, 22, 11, v.muted, false, f.t("dragHint"))
	}
}

func (v *view) layerInspector(g C, f frame, x, y, w, h int, id string) {
	e := &v.editor
	cw := w - 28
	lx := x + 14
	cy := y + 12
	sc := e.activeScene()
	dim := e.effectivePreviewSize(f)
	layers := e.resolvedLayers(f, dim.X, dim.Y)
	res, ok := layers[id]
	if !ok {
		e.selected = ""
		return
	}
	isBg := id == layerBg
	locked := sc.isLocked(id)

	// Header: layer name + back to global
	v.text(g, lx, cy, cw-56, 26, 14, v.navy, true, f.t(layerLabelKey(id)))
	if v.button(g, &e.deselectBtn, lx+cw-52, cy, 52, 24, 6, v.paper, v.muted, "", f.t("back"), f.t("back"), true) {
		e.selected = ""
		return
	}
	cy += 30
	box(g, lx, cy, cw, 1, 0, v.subtle)
	cy += 10

	// Visibility & Lock row
	vis := e.layerVisible(id)
	visLabel := f.t("showLayer")
	if vis {
		visLabel = f.t("visibility")
	}
	bw := cw
	if !isBg {
		bw = (cw - 6) / 2
	}
	if v.choice(g, &e.propVisBtn, lx, cy, bw, 29, visLabel, vis) {
		e.pushHistory()
		e.setLayerVisible(id, !vis)
	}
	if !isBg {
		lockText := f.t("lockLayer")
		if locked {
			lockText = f.t("locked")
		}
		if v.choice(g, &e.propLockBtn, lx+bw+6, cy, bw, 29, lockText, locked) {
			e.pushHistory()
			sc.setLocked(id, !locked)
		}
	}
	cy += 38

	if !isBg {
		// Position & Size numeric fields
		v.text(g, lx, cy, cw, 18, 12, v.muted, true, f.t("positionSize"))
		cy += 22
		e.syncGeomFields(id, res.Rect)
		halfW := (cw - 8) / 2
		for i, item := range []struct {
			label string
			val   *float32
		}{
			{"X", &res.Rect.X},
			{"Y", &res.Rect.Y},
			{"W", &res.Rect.W},
			{"H", &res.Rect.H},
		} {
			col, row := i%2, i/2
			fx := lx + col*(halfW+8)
			fy := cy + row*34
			v.text(g, fx, fy, 16, 28, 12, v.muted, true, item.label)
			field := &e.geomFields[i]
			submit := v.field(g, field, fx+18, fy, halfW-18, 28, "")
			focused := g.Focused(field)
			if submit || (!focused && e.geomFieldFocused == field) {
				if n, err := strconv.Atoi(strings.TrimSpace(field.Text())); err == nil && !locked {
					minW, minH := layerMinSize(id)
					nr := res.Rect
					switch i {
					case 0:
						nr.X = float32(n)
					case 1:
						nr.Y = float32(n)
					case 2:
						nr.W = max(minW, float32(n))
					case 3:
						nr.H = max(minH, float32(n))
					}
					e.pushHistory()
					sc.setRect(id, nr, float32(dim.X), float32(dim.Y), res.Anchor)
					e.syncLegacyFromScene()
					res.Rect = nr
				}
				if e.geomFieldFocused == field {
					e.geomFieldFocused = nil
				}
				if submit {
					g.Execute(key.FocusCmd{})
				}
			} else if focused && e.geomFieldFocused != field {
				e.geomFieldFocused = field
				field.SetCaret(field.Len(), 0)
			}
		}
		cy += 74

		// Aspect lock toggle for cover/vinyl/icon
		if id == layerCover || id == layerVinyl || id == layerQueueIcon {
			lock := e.layerLockAspect(f, id, dim.X, dim.Y)
			if v.choice(g, &e.aspectBtn, lx, cy, cw, 26, f.t("lockAspect"), lock) {
				e.pushHistory()
				sc.setLockAspect(id, !lock)
			}
			cy += 34
		}

		// 9-grid Anchor selector + stretch toggles
		v.text(g, lx, cy, 56, 18, 12, v.muted, true, f.t("anchor"))
		curH, curV := res.Anchor&anchorHMask, res.Anchor&anchorVMask
		sx := curH == anchorStretchX
		sy := curV == anchorStretchY
		if v.choice(g, &e.stretchBtns[0], lx+cw-96, cy-3, 45, 22, "↔", sx) {
			e.pushHistory()
			nh := uint8(anchorLeft)
			if !sx {
				nh = anchorStretchX
			}
			sc.setAnchor(id, res.Rect, float32(dim.X), float32(dim.Y), nh|curV)
		}
		if v.choice(g, &e.stretchBtns[1], lx+cw-47, cy-3, 45, 22, "↕", sy) {
			e.pushHistory()
			nv := uint8(anchorTop)
			if !sy {
				nv = anchorStretchY
			}
			sc.setAnchor(id, res.Rect, float32(dim.X), float32(dim.Y), curH|nv)
		}
		cy += 24
		hOpts := []uint8{anchorLeft, anchorCenterX, anchorRight}
		vOpts := []uint8{anchorTop, anchorCenterY, anchorBottom}
		cell := 24
		gx := lx + (cw-cell*3-8)/2
		for r, vb := range vOpts {
			for c, hb := range hOpts {
				idx := r*3 + c
				active := curH == hb && curV == vb
				bx, by := gx+c*(cell+4), cy+r*(cell+4)
				bg, fg := v.paper, v.muted
				if active {
					bg, fg = v.purple, v.panel
				}
				if v.button(g, &e.anchorBtns[idx], bx, by, cell, cell, 6, bg, fg, "", "·", f.t("anchor"), true) {
					e.pushHistory()
					sc.setAnchor(id, res.Rect, float32(dim.X), float32(dim.Y), hb|vb)
				}
			}
		}
		cy += cell*3 + 16
	}

	// Font size control if supported
	if layerSupportsFont(id) {
		lo, hi := layerFontRange(id)
		val := res.Font
		ctrlIdx := -1
		labelKey := "fontSize"
		switch id {
		case layerTitle:
			ctrlIdx = playingFontControl
		case layerLyric:
			ctrlIdx = lyricFontControl
			labelKey = "lyricSize"
		case layerQueueList:
			ctrlIdx = listFontControl
		case layerQueueFooter:
			ctrlIdx = footerFontControl
			labelKey = "footerFont"
		default:
			ctrlIdx = customFontControl
		}
		if ctrlIdx >= 0 && ctrlIdx < len(e.sliders) {
			prev := val
			v.adjustCompact(g, f, ctrlIdx, lx, cy, cw, labelKey, &val, lo, hi)
			if val != prev {
				e.pushHistory()
				sc.setFont(id, val)
				e.syncLegacyFromScene()
			}
			cy += 38
		}
	}

	// Alignment selector if supported
	if layerSupportsAlign(id) {
		v.text(g, lx, cy, 42, 26, 12, v.muted, false, f.t("alignText"))
		bw := (cw - 52) / 3
		for i, key := range []string{"alignLeft", "alignCenter", "alignRight"} {
			if v.choice(g, &e.alignBtns[i], lx+44+i*(bw+4), cy, bw, 26, f.t(key), res.Align == uint8(i)) {
				e.pushHistory()
				sc.setAlign(id, uint8(i))
			}
		}
		cy += 34
	}

	// Layer-specific extra controls
	if id == layerQueueTitle {
		v.text(g, lx, cy, 52, 28, 12, v.navy, false, f.t("listTitle"))
		v.field(g, &e.title, lx+54, cy, cw-54, 28, f.t("queue"))
		e.list.Title = strings.TrimSpace(e.title.Text())
		cy += 36
	}
	if id == layerQueueList {
		box(g, lx, cy, cw, 1, 0, v.subtle)
		cy += 8
		v.text(g, lx, cy, cw, 18, 12, v.muted, true, f.t("queueSection"))
		cy += 22
		v.adjustCompact(g, f, intervalControl, lx, cy, cw, "interval", &e.seconds, 3, 60)
		cy += 36
		v.compactBool(g, &e.fields[0], lx, cy, (cw-6)/2, 26, f.t("showUser"), &e.list.User)
		v.compactBool(g, &e.fields[1], lx+(cw-6)/2+6, cy, (cw-6)/2, 26, f.t("showArtist"), &e.list.Artist)
		cy += 34
	}
	if id == layerQueueFooter && vis {
		prevH := e.list.FooterHeight
		v.adjustCompact(g, f, footerHeightControl, lx, cy, cw, "footerHeight", &e.list.FooterHeight, e.list.minFooterHeight(), maxFooterHeight)
		if e.list.FooterHeight != prevH {
			if tf, ok := sc.Layers[layerQueueFooter]; ok && tf.hasGeometry() {
				nh := float32(e.list.FooterHeight)
				tf.H = &nh
				sc.setLayer(layerQueueFooter, tf)
			}
		}
		cy += 36
	}

	// Reset single layer button pinned at bottom
	if !isBg {
		if v.button(g, &e.resetLayerBtn, lx, y+h-40, cw, 30, 8, v.paper, v.muted, "", f.t("resetLayer"), f.t("resetLayer"), true) {
			e.pushHistory()
			e.resetSingleLayer(id)
		}
	}
}

func (v *view) compactBool(g C, b *widget.Clickable, x, y, w, h int, label string, val *bool) {
	if v.choice(g, b, x, y, w, h, label, *val) {
		v.editor.pushHistory()
		*val = !*val
		v.editor.syncSceneFromLegacy()
	}
}

func (v *view) adjustCompact(g C, f frame, index, x, y, w int, label string, value *int, lo, hi int) {
	e := &v.editor
	slider := &e.sliders[index]
	fraction := float32(*value-lo) / float32(max(1, hi-lo))
	fraction, moved := slider.slider(g, x+62, y-2, max(40, w-110), f.t(label), v.th.Palette.ContrastBg, fraction, hi-lo)
	if moved {
		*value = lo + int(math.Round(float64(fraction)*float64(hi-lo)))
	}
	v.text(g, x, y, 60, 30, 12, v.navy, false, f.t(label))
	if index == intervalControl {
		v.label(g, x+w-46, y, 46, 30, 12, v.purple, true, layout.E, f.t("seconds", *value))
		return
	}
	if index >= len(e.numbers) {
		v.label(g, x+w-40, y, 40, 30, 12, v.purple, true, layout.E, strconv.Itoa(*value))
		return
	}
	field := &e.numbers[index]
	if moved && field.Text() != strconv.Itoa(*value) {
		field.SetText(strconv.Itoa(*value))
	}
	submit := v.field(g, field, x+w-44, y, 44, 28, "")
	focused := g.Focused(field)
	if focused && e.focusedNumber != field {
		e.focusedNumber = field
		field.SetCaret(field.Len(), 0)
		g.Execute(op.InvalidateCmd{})
	}
	raw := field.Text()
	if n, err := strconv.Atoi(raw); err == nil && (n >= lo || len(raw) == 2 || submit || !focused) {
		*value = max(lo, min(hi, n))
	}
	if submit || !focused {
		if e.focusedNumber == field {
			e.focusedNumber = nil
		}
		if submit {
			g.Execute(key.FocusCmd{})
		}
		if want := strconv.Itoa(*value); raw != want {
			field.SetText(want)
			g.Execute(op.InvalidateCmd{})
		}
	}
}

func (e *styleEditor) syncGeomFields(id string, r dpRect) {
	vals := [4]string{
		strconv.Itoa(int(math.Round(float64(r.X)))),
		strconv.Itoa(int(math.Round(float64(r.Y)))),
		strconv.Itoa(int(math.Round(float64(r.W)))),
		strconv.Itoa(int(math.Round(float64(r.H)))),
	}
	for i := range 4 {
		f := &e.geomFields[i]
		f.SingleLine, f.Submit = true, true
		f.Filter, f.MaxLen = "-0123456789", 5
		f.InputHint, f.Alignment = key.HintNumeric, text.Middle
		if e.geomFieldFocused != f && f.Text() != vals[i] {
			f.SetText(vals[i])
		}
	}
	_ = id
}

func (v *view) renderContextMenu(g C, f frame, winW, winH int) {
	e := &v.editor
	m := &e.menu
	if !m.open || len(m.items) == 0 {
		return
	}
	// Click-away transparent backdrop.
	at(g, 0, 0, winW, winH, func(g C) {
		event.Op(g.Ops, &m.closeTag)
		for {
			ev, ok := g.Event(pointer.Filter{Target: &m.closeTag, Kinds: pointer.Press})
			if !ok {
				break
			}
			_ = ev
			m.open = false
			g.Execute(op.InvalidateCmd{})
		}
	})

	menuW := 156
	itemH := 28
	divH := 9
	menuH := 10
	for _, it := range m.items {
		if it.divider {
			menuH += divH
		} else {
			menuH += itemH
		}
	}
	mx := int(math.Round(float64(m.x)))
	my := int(math.Round(float64(m.y)))
	if mx+menuW > winW-8 {
		mx = max(8, winW-menuW-8)
	}
	if my+menuH > winH-8 {
		my = max(8, winH-menuH-8)
	}

	// Shadow + body
	box(g, mx+2, my+4, menuW, menuH, 10, ink{R: 15, G: 18, B: 40, A: 48})
	box(g, mx, my, menuW, menuH, 10, v.panel)
	strokeRect(g, mx, my, menuW, menuH, 1, v.subtle)

	cy := my + 5
	for i, it := range m.items {
		if it.divider {
			box(g, mx+10, cy+divH/2, menuW-20, 1, 0, v.subtle)
			cy += divH
			continue
		}
		btn := &m.buttons[i]
		fg := v.navy
		if it.disabled {
			fg = v.muted
		}
		if v.button(g, btn, mx+5, cy, menuW-10, itemH, 6, v.panel, fg, "", "", f.t(it.label), !it.disabled) {
			e.runMenuAction(f, it.action)
			return
		}
		v.text(g, mx+14, cy, menuW-24, itemH, 12, fg, false, f.t(it.label))
		cy += itemH
	}
}

// Keep unused imports clean.
var _ = clip.Rect{}
var _ = paint.FillShape
var _ = slices.Equal[[]string]
var _ = fmt.Sprintf
var _ = image.Pt

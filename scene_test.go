package main

import (
	"encoding/json"
	"image"
	"reflect"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func pointerPress(x, y float32) pointer.Event {
	return pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(x, y)}
}

func pointerRelease(x, y float32) pointer.Event {
	return pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(x, y)}
}

func TestWindowAppearanceOverrides(t *testing.T) {
	cfg := settings{Appearance: "light"}
	cfg.Scenes[playing].Appearance = appearanceDark
	cfg.Scenes[queue].Appearance = appearanceFollow

	if cfg.surfaceDark(admin, true) {
		t.Fatal("admin should follow global light")
	}
	if !cfg.surfaceDark(playing, false) {
		t.Fatal("playing override dark should ignore global light")
	}
	if cfg.surfaceDark(queue, true) {
		t.Fatal("queue unset should follow global light")
	}

	cfg.Appearance = "system"
	cfg.Scenes[playing].Appearance = appearanceLight
	if cfg.surfaceDark(playing, true) {
		t.Fatal("playing override light should ignore system dark")
	}
	if !cfg.surfaceDark(queue, true) {
		t.Fatal("queue unset should follow system dark")
	}
}

func TestSceneOverrideRoundTripAndNormalize(t *testing.T) {
	var sc sceneOverride
	sc.Appearance = appearanceDark
	sc.setLocked(layerTitle, true)
	sc.setHidden(layerArtist, true, true)
	sc.setRect(layerLyric, dpRect{X: 0, Y: 120, W: 500, H: 30}, 520, 180, anchorStretchX|anchorBottom)
	sc.setFont(layerTitle, 999) // should clamp
	sc.setAlign(layerTitle, alignRight)
	sc.moveLayerStep(playing, layerTitle, 2)
	sc.normalize(playing)

	data, err := json.Marshal(sc)
	if err != nil {
		t.Fatal(err)
	}
	var got sceneOverride
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	got.normalize(playing)
	if !reflect.DeepEqual(sc, got) {
		t.Fatalf("scene round-trip mismatch:\nwant: %+v\ngot:  %+v", sc, got)
	}
	if got.Layers[layerTitle].Font == nil || *got.Layers[layerTitle].Font != maxPlayingFont {
		t.Fatalf("font not clamped: %+v", got.Layers[layerTitle].Font)
	}
	if got.resolvedOrder(playing)[0] != layerBg {
		t.Fatal("background must remain bottom layer")
	}
}

func TestAnchorProjection(t *testing.T) {
	r := dpRect{X: 20, Y: 100, W: 200, H: 30}
	tf := layerTF{
		X: ptrF32(r.X), Y: ptrF32(r.Y), W: ptrF32(r.W), H: ptrF32(r.H),
		RefW: 400, RefH: 150,
		Anchor: ptrU8(anchorStretchX | anchorBottom),
	}
	got := projectRect(tf, 500, 200, 40, 20)
	if got.X != 20 || got.W != 300 || got.Y != 150 || got.H != 30 {
		t.Fatalf("stretchX|bottom projection mismatch: %+v", got)
	}
	tf.Anchor = ptrU8(anchorRight | anchorCenterY)
	got = projectRect(tf, 500, 200, 40, 20)
	if got.X != 120 || got.Y != 125 {
		t.Fatalf("right|centerY projection mismatch: %+v", got)
	}
}

func TestPlayingTemplatesDefaultGeometry(t *testing.T) {
	s := defaultPlayingStyle()
	for _, layoutIdx := range []int{classic, vinyl, typography} {
		s.Layout = layoutIdx
		layers := defaultPlayingLayers(520, 180, s, true)
		switch layoutIdx {
		case classic:
			if !layers[layerCover].Visible || layers[layerVinyl].Visible {
				t.Fatal("classic template should show cover only")
			}
		case vinyl:
			if layers[layerCover].Visible || !layers[layerVinyl].Visible {
				t.Fatal("vinyl template should show vinyl only")
			}
		case typography:
			if layers[layerCover].Visible || layers[layerVinyl].Visible {
				t.Fatal("typography template should hide artwork")
			}
			if layers[layerTitle].Align != alignCenter {
				t.Fatal("typography template should center title")
			}
		}
	}
}

func TestEditorHistoryAndContextMenu(t *testing.T) {
	t.Setenv("AppData", t.TempDir())
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	cfg := langs.load()
	f := frame{settings: cfg, messages: langs.packs[cfg.Locale]}
	s := &studio{cfg: cfg}
	v := newView(s, f)
	e := &v.editor
	e.begin(f)

	var ops op.Ops
	var r input.Router
	render := func() {
		ops.Reset()
		g := C{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(900, 708)), Now: time.Now()}
		v.editStyles(g, f)
		r.Frame(&ops)
	}
	render()

	// Right-click menu on title layer -> align centerH -> undo -> redo
	e.selected = layerTitle
	e.openContextMenu(layerTitle, 300, 200, 1, false)
	if !e.menu.open {
		t.Fatal("context menu did not open")
	}
	e.runMenuAction(f, "toggleLock")
	if !e.scenes[playing].isLocked(layerTitle) {
		t.Fatal("lock action failed")
	}
	e.undo()
	if e.scenes[playing].isLocked(layerTitle) {
		t.Fatal("undo did not revert lock")
	}
	e.redo()
	if !e.scenes[playing].isLocked(layerTitle) {
		t.Fatal("redo did not reapply lock")
	}
}

func TestQueueEffectiveCapacityWithLayerFont(t *testing.T) {
	list := defaultStyle()
	var sc sceneOverride
	sc.setFont(layerQueueList, 10)
	baseCap := list.capacity(410)
	newCap := queueEffectiveCapacity(list, sc, 410)
	if newCap <= baseCap {
		t.Fatalf("smaller list font should increase capacity: base=%d, got=%d", baseCap, newCap)
	}
}

func TestCanvasDividerDragKeepsTrueThickness(t *testing.T) {
	t.Setenv("AppData", t.TempDir())
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	cfg := langs.load()
	f := frame{settings: cfg, messages: langs.packs[cfg.Locale]}
	v := newView(&studio{cfg: cfg}, f)
	e := &v.editor
	e.begin(f)
	e.target = queue

	var ops op.Ops
	var r input.Router
	render := func() {
		ops.Reset()
		g := C{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(900, 708)), Now: time.Now()}
		v.editStyles(g, f)
		r.Frame(&ops)
	}
	render()

	// Find divider hit box (expanded for picking) vs true geometry (1dp height).
	hit, ok := e.findHit(layerQueueDivider)
	if !ok {
		t.Fatal("divider hit box not recorded")
	}
	if hit.Rect.H < 10 {
		t.Fatalf("expected expanded divider hit height, got %v", hit.Rect.H)
	}
	realRect, ok := e.resolvedLayers(f, e.lastGeom.srcW, e.lastGeom.srcH)[layerQueueDivider]
	if !ok || realRect.Rect.H != 1 {
		t.Fatalf("expected true divider height 1dp, got %+v", realRect)
	}

	// Simulate dragging the divider down by 10dp on the canvas.
	sx, sy, sw, sh := e.lastGeom.toLocalRect(hit.Rect)
	px0 := float32(sx + sw/2)
	py0 := float32(sy + sh/2)
	r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, PointerID: 9, Buttons: pointer.ButtonPrimary, Position: f32.Pt(px0, py0)})
	render()
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, PointerID: 9, Buttons: pointer.ButtonPrimary, Position: f32.Pt(px0, py0+10)})
	render()
	r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, PointerID: 9, Position: f32.Pt(px0, py0+10)})
	render()

	tf, ok := e.scenes[queue].Layers[layerQueueDivider]
	if !ok || !tf.hasGeometry() {
		t.Fatal("divider drag did not record custom geometry")
	}
	if *tf.H != 1 {
		t.Fatalf("divider thickness mutated after drag: got %v, want 1", *tf.H)
	}
}

func TestHideAndRestoreLinkedLayers(t *testing.T) {
	t.Setenv("AppData", t.TempDir())
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	cfg := langs.load()
	f := frame{settings: cfg, messages: langs.packs[cfg.Locale]}
	v := newView(&studio{cfg: cfg}, f)
	e := &v.editor
	e.begin(f)

	// Queue footer: hide -> must be hidden -> restore -> must become visible again.
	e.target = queue
	e.setLayerVisible(layerQueueFooter, false)
	if e.layerVisible(layerQueueFooter) || e.list.Footer {
		t.Fatalf("footer did not hide: visible=%v legacy=%v", e.layerVisible(layerQueueFooter), e.list.Footer)
	}
	e.setLayerVisible(layerQueueFooter, true)
	if !e.layerVisible(layerQueueFooter) || !e.list.Footer {
		t.Fatalf("footer did not restore: visible=%v legacy=%v", e.layerVisible(layerQueueFooter), e.list.Footer)
	}
	// Verify rendered hit box reports visible=true after restore.
	layers := e.resolvedLayers(f, 370, 410)
	if !layers[layerQueueFooter].Visible {
		t.Fatal("resolved footer layer remained hidden after restore")
	}

	// Playing linked layers: badge, artist, progress, lyric.
	e.target = playing
	for _, id := range []string{layerBadge, layerArtist, layerProgress, layerLyric} {
		e.setLayerVisible(id, false)
		if e.layerVisible(id) {
			t.Fatalf("%s did not hide", id)
		}
		e.setLayerVisible(id, true)
		if !e.layerVisible(id) {
			t.Fatalf("%s did not restore", id)
		}
	}
	if !e.playing.User || !e.playing.Artist || !e.playing.Progress || !e.playing.Lyric {
		t.Fatalf("playing legacy visibility flags not restored: %+v", e.playing)
	}

	// Resetting a hidden layer restores visibility and legacy flag as well.
	e.target = queue
	e.setLayerVisible(layerQueueFooter, false)
	e.resetSingleLayer(layerQueueFooter)
	if !e.layerVisible(layerQueueFooter) || !e.list.Footer {
		t.Fatal("resetSingleLayer did not restore queue footer visibility")
	}
}

func TestCanvasResizeTracksWithoutJitter(t *testing.T) {
	t.Setenv("AppData", t.TempDir())
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	cfg := langs.load()
	f := frame{settings: cfg, messages: langs.packs[cfg.Locale]}
	v := newView(&studio{cfg: cfg}, f)
	e := &v.editor
	e.begin(f)
	e.target = playing

	const dpi = float32(1.5)
	var ops op.Ops
	var r input.Router
	render := func() {
		ops.Reset()
		g := C{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: dpi, PxPerSp: dpi}, Constraints: layout.Exact(image.Pt(int(1200*dpi), int(800*dpi))), Now: time.Now()}
		v.editStyles(g, f)
		r.Frame(&ops)
	}
	render()

	startW := e.lastGeom.srcW
	startH := e.lastGeom.srcH
	scale := e.lastGeom.scale
	// Grab the right edge (E handle) at mid-height.
	ex := float32(e.lastGeom.frameX+e.lastGeom.frameW) * dpi
	ey := float32(e.lastGeom.frameY+e.lastGeom.frameH/2) * dpi
	r.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, PointerID: 3, Buttons: pointer.ButtonPrimary, Position: f32.Pt(ex, ey)})
	render()
	// Drag right by 40 dp (with centered preview, width should grow by 80 dp => edge moves 1:1).
	deltaPx := float32(40*scale) * dpi
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, PointerID: 3, Buttons: pointer.ButtonPrimary, Position: f32.Pt(ex+deltaPx, ey)})
	render()
	r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, PointerID: 3, Buttons: pointer.ButtonPrimary, Position: f32.Pt(ex+deltaPx, ey)})
	render()
	got := e.previewSizes[playing]
	if got.X != startW+80 || got.Y != startH {
		t.Fatalf("canvas right-edge resize jittered: start=%dx%d got=%dx%d want=%dx%d", startW, startH, got.X, got.Y, startW+80, startH)
	}
	r.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, PointerID: 3, Position: f32.Pt(ex+deltaPx, ey)})
	render()
	if e.dragKind != dragNone || e.dragStartScale != 0 {
		t.Fatal("canvas drag state not cleared on release")
	}
}

func TestPreviewFailureBadgeVisible(t *testing.T) {
	t.Setenv("AppData", t.TempDir())
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	cfg := langs.load()
	f := frame{settings: cfg, messages: langs.packs[cfg.Locale]}
	var e styleEditor
	e.begin(f)
	e.previewState = previewStateFailure

	pf := f
	e.previewDataForState(&pf, playing)
	if !pf.previewFailure {
		t.Fatal("previewFailure flag not set for failure preview state")
	}
	b := pf.statusBadge(false, true)
	if !b.failure || b.text == "" {
		t.Fatalf("expected failure badge in preview mode, got %+v", b)
	}
	// Static normal preview must still keep failure hidden when previewFailure is false.
	pf.previewFailure = false
	if pf.statusBadge(false, true).failure {
		t.Fatal("regular static preview should not show failure badge")
	}
}

func TestSnapAxisSingleBestDeltaAndAspect(t *testing.T) {
	// Multiple targets within tolerance must pick ONLY the single closest delta, never accumulate.
	dx, pos, ok := snapAxis([]float32{10, 50, 90}, []float32{14, 51, 93}, 5)
	if !ok || dx != 1 || pos != 51 {
		t.Fatalf("expected single best snap dx=1 pos=51, got dx=%v pos=%v ok=%v", dx, pos, ok)
	}
	// Verify applyDragResize keeps square aspect ratio even when snapping hits a canvas edge.
	t.Setenv("AppData", t.TempDir())
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	cfg := langs.load()
	f := frame{settings: cfg, messages: langs.packs[cfg.Locale]}
	var e styleEditor
	e.begin(f)
	start := dpRect{X: 16, Y: 16, W: 100, H: 100}
	got, _ := e.applyDragResize(f, layerCover, 4, start, 40, 38, 24, 24, true, 520, 180, 1, false)
	if got.W != got.H {
		t.Fatalf("aspect ratio broken during snapped resize: W=%v H=%v", got.W, got.H)
	}
}

package main

import (
	"fmt"
	"image"
	"testing"
	"testing/synctest"
	"time"

	"danmakuplayer/internal/player"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func volumeStudio(t *testing.T, langs languages) *studio {
	t.Helper()
	t.Setenv("APPDATA", t.TempDir())
	s := &studio{cfg: langs.load(), langs: langs, player: &player.Player{}, connection: "offline"}
	s.player.Volume(float64(s.cfg.Volume))
	t.Cleanup(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.exiting = true
		if s.saveTimer != nil {
			s.saveTimer.Stop()
		}
	})
	return s
}
func TestVolumeDrag(t *testing.T) {
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	for _, scale := range []float32{1, 1.25, 1.5, 2} {
		for _, src := range []pointer.Source{pointer.Mouse, pointer.Touch} {
			t.Run(fmt.Sprintf("%v-%v", src, scale), func(t *testing.T) {
				s := volumeStudio(t, langs)
				v := newView(s, s.snapshot())
				var ops op.Ops
				var router input.Router
				const w = 852
				render := func() {
					ops.Reset()
					g := C{Ops: &ops, Source: router.Source(), Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}, Constraints: layout.Exact(image.Pt(int(w*scale), int(174*scale))), Now: time.Now()}
					v.console(g, s.snapshot())
					router.Frame(&ops)
				}
				send := func(kind pointer.Kind, x float32, id pointer.ID) {
					var buttons pointer.Buttons
					if kind != pointer.Release && src == pointer.Mouse {
						buttons = pointer.ButtonPrimary
					}
					router.Queue(pointer.Event{Source: src, Kind: kind, Buttons: buttons, Position: f32.Pt((w+x)*scale, 102*scale), PointerID: id})
					render()
				}
				render()
				send(pointer.Press, -112, 0)
				send(pointer.Move, -146, 0)
				if s.cfg.Volume < .22 || s.cfg.Volume > .31 {
					t.Fatal("slider not tracking", s.cfg.Volume)
				}
				before := s.cfg.Volume
				send(pointer.Move, -202, 0)
				send(pointer.Release, -202, 0)
				if s.cfg.Volume != before || s.player.Snapshot().Volume != float64(before) {
					t.Fatalf("drag over mute changed volume: %v to %v", before, s.cfg.Volume)
				}
				send(pointer.Press, -171, 0)
				send(pointer.Move, -123, 0)
				if src == pointer.Touch {
					send(pointer.Press, -202, 1)
					send(pointer.Release, -202, 1)
					if s.cfg.Volume == 0 {
						t.Fatal("second touch muted during drag")
					}
				}
				send(pointer.Release, -123, 0)
				old := s.cfg.Volume
				if old < .48 || old > .52 {
					t.Fatal("failed to drag back", old)
				}
				for _, want := range []float32{0, old} {
					send(pointer.Press, -202, 0)
					send(pointer.Release, -202, 0)
					if s.cfg.Volume != want || s.player.Snapshot().Volume != float64(want) {
						t.Fatal("mute toggle", s.cfg.Volume, want)
					}
				}
			})
		}
	}
}

func TestWideVolumeDrag(t *testing.T) {
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	for _, scale := range []float32{1, 1.25, 1.5, 2} {
		t.Run(fmt.Sprint(scale), func(t *testing.T) {
			s := volumeStudio(t, langs)
			v := newView(s, s.snapshot())
			var ops op.Ops
			var r input.Router
			const width = 3440
			render := func() {
				ops.Reset()
				g := C{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}, Constraints: layout.Exact(image.Pt(width, 1440)), Now: time.Now()}
				v.manage(g, s.snapshot())
				r.Frame(&ops)
			}
			render()
			send := func(kind pointer.Kind, x, y float32, buttons pointer.Buttons) {
				r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, PointerID: 1, Buttons: buttons, Position: f32.Pt(width+(x-24)*scale, (92+y)*scale)})
				render()
			}
			check := func(want float32) {
				t.Helper()
				if got := s.cfg.Volume; got < want-.02 || got > want+.02 || s.player.Snapshot().Volume != float64(got) {
					t.Fatalf("volume=%v want %v", got, want)
				}
			}
			send(pointer.Press, -123, 102, pointer.ButtonPrimary)
			check(.50)
			for i := 1; i <= 24; i++ {
				send(pointer.Move, -123+float32(i), 102, pointer.ButtonPrimary)
				check(.50 + float32(i)/96)
			}
			// Captured horizontal drags follow X even when Y leaves the track.
			// Move events need not repeat the button mask from the press.
			send(pointer.Move, -147, 140, 0)
			check(.25)
			send(pointer.Move, -99, 64, pointer.ButtonPrimary)
			check(.75)
			// A drag can leave the control or the entire window. Neither is a request for minimum volume.
			send(pointer.Move, -202, 102, pointer.ButtonPrimary)
			check(.75)
			send(pointer.Move, -123, 102, pointer.ButtonPrimary)
			check(.50)
			send(pointer.Move, -width/scale, -92, pointer.ButtonPrimary)
			check(.50)
			send(pointer.Release, -width/scale, -92, 0)
			check(.50)
			// A capture cancellation has no position or pointer ID in Gio.
			send(pointer.Press, -99, 102, pointer.ButtonPrimary)
			r.Queue(pointer.Event{Kind: pointer.Cancel})
			render()
			send(pointer.Move, -171, 102, 0)
			check(.75)
			send(pointer.Press, -147, 102, pointer.ButtonPrimary)
			send(pointer.Release, -147, 102, 0)
			check(.25)

			// Multiple events may arrive before a frame, including a final
			// release at a position for which there was no separate move.
			send(pointer.Press, -147, 102, pointer.ButtonPrimary)
			for _, x := range []float32{-135, -123, -111} {
				r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, PointerID: 1, Position: f32.Pt(width+(x-24)*scale, 194*scale)})
			}
			send(pointer.Release, -99, 102, 0)
			check(.75)
			send(pointer.Move, -147, 102, 0)
			check(.75)
		})
	}
}

func TestVolumeEntry(t *testing.T) {
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		s := volumeStudio(t, langs)
		v := newView(s, s.snapshot())
		var ops op.Ops
		var r input.Router
		render := func() {
			ops.Reset()
			v.manage(C{Ops: &ops, Source: r.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(image.Pt(900, 708)), Now: time.Now()}, s.snapshot())
			r.Frame(&ops)
		}
		click := func(x, y float32) {
			pos := f32.Pt(x, y)
			r.Queue(pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: pos}, pointer.Event{Kind: pointer.Release, Position: pos})
			render()
			render()
		}
		field := &v.volume.field
		edit := func(raw string) {
			t.Helper()
			before := s.cfg.Volume
			click(829, 194)
			if !v.volume.editing || field.SelectionLen() != field.Len() {
				t.Fatalf("not selected: %q", field.Text())
			}
			for _, ch := range raw {
				start, end := field.Selection()
				caret := min(start, end) + 1
				r.Queue(key.EditEvent{Range: key.Range{Start: min(start, end), End: max(start, end)}, Text: string(ch)}, key.SelectionEvent{Start: caret, End: caret})
				render()
				if s.cfg.Volume != before {
					t.Fatalf("partial input %s changed volume", field.Text())
				}
			}
		}
		enter := func() { r.Queue(key.Event{Name: key.NameReturn, State: key.Press}); render(); render() }
		check := func(want float32) {
			t.Helper()
			if got := s.snapshot(); got.settings.Volume != want || got.State.Volume != float64(want) || field.Text() != fmt.Sprintf("%.0f", want*100) || v.volume.editing {
				t.Fatalf("settings %v, audio %v, field %q editing=%t; want %v", got.settings.Volume, got.State.Volume, field.Text(), v.volume.editing, want)
			}
		}
		render()
		edit("100")
		enter()
		check(1)
		edit("37")
		click(400, 420)
		check(.37)
		edit("0")
		enter()
		check(0)
		click(674, 194)
		check(.37)
		edit("150")
		enter()
		check(1)
		edit("25")
		click(753, 194)
		check(.5)
		edit("42")
		enter()
		check(.42)
		time.Sleep(400 * time.Millisecond)
		synctest.Wait()
		if got := langs.load().Volume; got != .42 {
			t.Fatalf("reloaded volume %v", got)
		}
	})
}

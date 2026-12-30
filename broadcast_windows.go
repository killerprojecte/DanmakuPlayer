package main

import (
	"fmt"
	"image"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// Gio uses one process-wide class for all app.Windows. Give each read-only
// OBS target its own top-level class while keeping the same Gio layouts.
var (
	outputClass     = [3]string{playing: "DanmakuPlayer.Playing", queue: "DanmakuPlayer.Queue"}
	registerOutput  [3]sync.Once
	registrationErr [3]error
	activeOutputs   sync.Map // win.HWND -> *broadcastWindow
	outputProc      = windows.NewCallback(dispatchOutput)
	perMonitor      = user32.NewProc("SetThreadDpiAwarenessContext")
	setWindowRgn    = user32.NewProc("SetWindowRgn")
	setCaption      = user32.NewProc("SetWindowTextW")
	copyMessage     = windows.NewLazySystemDLL("kernel32.dll").NewProc("RtlMoveMemory")
)

const redrawOutput = win.WM_APP + 1

type broadcastSource interface {
	snapshot() frame
	rememberSize(surface, image.Point, bool)
	outputClosed(surface)
	warn(string)
}
type broadcastWindow struct {
	s      broadcastSource
	kind   surface
	ready  chan struct{}
	handle atomic.Uintptr
	// Everything below is owned by the window's message thread.
	pos     placement
	view    *view
	capture captureFrame
	ops     op.Ops
	router  input.Router
	hide    bool
	title   string
	err     error
}

func normalWindow(hwnd uintptr) bool {
	return !win.IsZoomed(win.HWND(hwnd)) && !win.IsIconic(win.HWND(hwnd))
}
func (b *broadcastWindow) invalidate() {
	if hwnd := b.handle.Load(); hwnd != 0 {
		win.PostMessage(win.HWND(hwnd), redrawOutput, 0, 0)
	}
}

func (b *broadcastWindow) run() {
	runtime.LockOSThread()
	// Windows owns thread-local queues and DPI state. Retire this thread on exit.
	err := b.serve()
	if b.pos.hwnd == 0 {
		// Creation failed before WM_DESTROY could take ownership of closing.
		b.s.outputClosed(b.kind)
	}
	b.capture.release()
	if err != nil {
		showError(err)
	}
}

func (b *broadcastWindow) serve() error {
	signaled := false
	defer func() {
		if !signaled {
			close(b.ready)
		}
	}()
	if perMonitor.Find() == nil {
		perMonitor.Call(^uintptr(3))
	} // PER_MONITOR_AWARE_V2
	k := b.kind
	class, _ := windows.UTF16PtrFromString(outputClass[k])
	instance := win.GetModuleHandle(nil)
	registerOutput[k].Do(func() {
		bigIcon, smallIcon := loadAppIcons()
		wc := win.WNDCLASSEX{
			LpfnWndProc:   outputProc,
			HInstance:     instance,
			LpszClassName: class,
			HCursor:       win.LoadCursor(0, win.MAKEINTRESOURCE(win.IDC_ARROW)),
			HIcon:         win.HICON(bigIcon),
			HIconSm:       win.HICON(smallIcon),
		}
		wc.CbSize = uint32(unsafe.Sizeof(wc))
		if win.RegisterClassEx(&wc) == 0 {
			registrationErr[k] = fmt.Errorf("RegisterClassEx: %s", outputClass[k])
		}
	})
	if err := registrationErr[k]; err != nil {
		return err
	}
	f := b.s.snapshot()
	b.view = newView(nil, f)
	b.title = f.outputTitle(k)
	title, _ := windows.UTF16PtrFromString(b.title)
	hwnd := win.CreateWindowEx(win.WS_EX_APPWINDOW, class, title, win.WS_OVERLAPPEDWINDOW, win.CW_USEDEFAULT, win.CW_USEDEFAULT, win.CW_USEDEFAULT, win.CW_USEDEFAULT, 0, 0, instance, nil)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowEx: %s", b.title)
	}
	b.pos.hwnd = uintptr(hwnd)
	setWindowIcon(uintptr(hwnd))
	activeOutputs.Store(hwnd, b)
	defer activeOutputs.Delete(hwnd)
	b.handle.Store(uintptr(hwnd))
	// Let Windows place the hidden window first; CW_USEDEFAULT is ignored for popups.
	const style = win.WS_POPUP | win.WS_THICKFRAME | win.WS_SYSMENU | win.WS_MINIMIZEBOX | win.WS_MAXIMIZEBOX
	win.SetWindowLongPtr(hwnd, win.GWL_STYLE, style)
	dim := outputPixels(hwnd, f.windowSize(k))
	win.SetWindowPos(hwnd, 0, 0, 0, dim.X, dim.Y, win.SWP_FRAMECHANGED|win.SWP_NOMOVE|win.SWP_NOACTIVATE|win.SWP_NOZORDER)
	b.setHidden(f.Offscreen)
	win.ShowWindow(hwnd, win.SW_SHOWNOACTIVATE)
	win.UpdateWindow(hwnd)
	close(b.ready)
	signaled = true
	b.invalidate()
	var msg win.MSG
	for {
		n := win.GetMessage(&msg, 0, 0, 0)
		if n < 0 {
			return fmt.Errorf("GetMessage: %s", b.title)
		}
		if n == 0 {
			return b.err
		}
		win.TranslateMessage(&msg)
		win.DispatchMessage(&msg)
	}
}

func (f frame) outputTitle(k surface) string {
	if k == playing {
		return f.t("playingTitle")
	}
	return f.t("queueTitle")
}

func outputPixels(hwnd win.HWND, dp image.Point) win.POINT {
	dpi := int(win.GetDpiForWindow(hwnd))
	return win.POINT{X: int32((dp.X*dpi + 48) / 96), Y: int32((dp.Y*dpi + 48) / 96)}
}

func dispatchOutput(hwnd win.HWND, msg uint32, wp, lp uintptr) uintptr {
	value, ok := activeOutputs.Load(hwnd)
	if !ok {
		return win.DefWindowProc(hwnd, msg, wp, lp)
	}
	b := value.(*broadcastWindow)
	switch msg {
	case win.WM_NCCALCSIZE, win.WM_NCPAINT:
		// The entire window is client area; retain native resizing via WM_NCHITTEST.
		return 0
	case win.WM_NCACTIVATE:
		return 1
	case win.WM_NCHITTEST:
		var r win.RECT
		if !win.GetWindowRect(hwnd, &r) || win.IsZoomed(hwnd) {
			return win.HTCAPTION
		}
		x := int(int16(lp)) - int(r.Left)
		y := int(int16(lp>>16)) - int(r.Top)
		return outputHit(x, y, int(r.Right-r.Left), int(r.Bottom-r.Top), int(win.GetDpiForWindow(hwnd)))
	case win.WM_GETMINMAXINFO:
		var info win.MINMAXINFO
		copyMessage.Call(uintptr(unsafe.Pointer(&info)), lp, unsafe.Sizeof(info))
		info.PtMinTrackSize = outputPixels(hwnd, minimumSize[b.kind])
		// With no non-client frame the maximized rectangle must fit the work area exactly.
		var monitor win.MONITORINFO
		monitor.CbSize = uint32(unsafe.Sizeof(monitor))
		if win.GetMonitorInfo(win.MonitorFromWindow(hwnd, win.MONITOR_DEFAULTTONEAREST), &monitor) {
			work := monitor.RcWork
			info.PtMaxPosition = win.POINT{X: work.Left - monitor.RcMonitor.Left, Y: work.Top - monitor.RcMonitor.Top}
			info.PtMaxSize = win.POINT{X: work.Right - work.Left, Y: work.Bottom - work.Top}
		}
		copyMessage.Call(lp, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	case win.WM_DPICHANGED:
		var r win.RECT
		copyMessage.Call(uintptr(unsafe.Pointer(&r)), lp, unsafe.Sizeof(r))
		win.SetWindowPos(hwnd, 0, r.Left, r.Top, r.Right-r.Left, r.Bottom-r.Top, win.SWP_NOZORDER|win.SWP_NOACTIVATE)
	case win.WM_SIZE:
		if !win.IsIconic(hwnd) {
			w, h := int(lp&65535), int(lp>>16&65535)
			dpi := int(win.GetDpiForWindow(hwnd))
			if w > 0 && h > 0 {
				if err := roundOutput(hwnd, w, h, dpi); err != nil {
					b.err = err
				}
			}
			b.s.rememberSize(b.kind, image.Pt((w*96+dpi/2)/dpi, (h*96+dpi/2)/dpi), normalWindow(uintptr(hwnd)))
			win.InvalidateRect(hwnd, nil, false)
		}
	case redrawOutput:
		f := b.s.snapshot()
		open, hidden := f.Windows[b.kind].Open, f.Offscreen
		if !open {
			win.DestroyWindow(hwnd)
			return 0
		}
		b.setHidden(hidden)
		if !win.IsIconic(hwnd) {
			win.InvalidateRect(hwnd, nil, false)
		}
	case win.WM_TIMER:
		if wp != 1 {
			return win.DefWindowProc(hwnd, msg, wp, lp)
		}
		win.KillTimer(hwnd, 1)
		win.InvalidateRect(hwnd, nil, false)
	case win.WM_PAINT:
		var ps win.PAINTSTRUCT
		win.BeginPaint(hwnd, &ps)
		if b.err == nil && !win.IsIconic(hwnd) {
			b.err = b.draw(hwnd)
		}
		win.EndPaint(hwnd, &ps)
		if b.err != nil {
			win.PostMessage(hwnd, win.WM_CLOSE, 0, 0)
		}
	case win.WM_DESTROY:
		// Record a direct close before the controller can flush on exit.
		b.handle.Store(0)
		b.s.outputClosed(b.kind)
		win.PostQuitMessage(0)
	default:
		return win.DefWindowProc(hwnd, msg, wp, lp)
	}
	return 0
}

func (b *broadcastWindow) setHidden(hidden bool) {
	if hidden == b.hide {
		return
	}
	b.hide = hidden
	if b.pos.out != hidden && !b.pos.captureOnly(hidden) {
		b.s.warn("moveFailed")
	}
}

func (b *broadcastWindow) draw(hwnd win.HWND) error {
	var r win.RECT
	if !win.GetClientRect(hwnd, &r) || r.Right <= 0 || r.Bottom <= 0 {
		return nil
	}
	sz := image.Pt(int(r.Right), int(r.Bottom))
	scale := float32(win.GetDpiForWindow(hwnd)) / 96
	f := b.s.snapshot()
	if title := f.outputTitle(b.kind); title != b.title {
		b.title = title
		text, _ := windows.UTF16PtrFromString(title)
		setCaption.Call(uintptr(hwnd), uintptr(unsafe.Pointer(text)))
	}
	dark := f.windowDark(b.kind)
	f.dark = dark
	b.view.applyTheme(dark)
	b.ops.Reset()
	g := layout.Context{Ops: &b.ops, Source: b.router.Source(), Now: time.Now(), Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale}, Constraints: layout.Exact(sz)}
	if b.kind == playing {
		b.view.onAir(g, f)
	} else {
		b.view.lineup(g, f)
	}
	if !f.Notice.Until.IsZero() {
		g.Execute(op.InvalidateCmd{At: f.Notice.Until})
	}
	b.router.Frame(g.Ops)
	if err := b.capture.present(uintptr(hwnd), sz, g.Ops); err != nil {
		return err
	}
	if next, ok := b.router.WakeupTime(); ok {
		win.SetTimer(hwnd, 1, uint32(max(1, time.Until(next).Milliseconds())), 0)
	} else {
		win.KillTimer(hwnd, 1)
	}
	return nil
}

package main

import "golang.org/x/sys/windows"

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	getStyle = user32.NewProc("GetWindowLongPtrW")
	setStyle = user32.NewProc("SetWindowLongPtrW")
	setAlpha = user32.NewProc("SetLayeredWindowAttributes")
)

type placement struct {
	hwnd     uintptr
	original uintptr
	out      bool
}

// Keep the window mapped: moving it entirely outside the desktop freezes
// capture on some drivers. Hide it only in the desktop compositor and let
// clicks pass through to the window underneath.
func (p *placement) captureOnly(enable bool) bool {
	const (
		exStyle     = ^uintptr(19) // GWL_EXSTYLE (-20)
		layered     = 0x80000
		transparent = 0x20
		noActivate  = 0x8000000
		alpha       = 2
	)
	style := p.original
	if enable {
		p.original, _, _ = getStyle.Call(p.hwnd, exStyle)
		style = p.original | layered | transparent | noActivate
	}
	if prev, _, err := setStyle.Call(p.hwnd, exStyle, style); prev == 0 && err != windows.ERROR_SUCCESS {
		return false
	}
	if enable {
		if ok, _, _ := setAlpha.Call(p.hwnd, 0, 0, alpha); ok == 0 {
			setStyle.Call(p.hwnd, exStyle, p.original)
			return false
		}
	}
	p.out = enable
	return true
}

func showError(err error) {
	msg, _ := windows.UTF16PtrFromString(err.Error())
	title, _ := windows.UTF16PtrFromString("DanmakuPlayer")
	windows.MessageBox(0, msg, title, windows.MB_ICONERROR)
}

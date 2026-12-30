package main

import "golang.org/x/sys/windows"

var (
	user32          = windows.NewLazySystemDLL("user32.dll")
	kernel32        = windows.NewLazySystemDLL("kernel32.dll")
	getStyle        = user32.NewProc("GetWindowLongPtrW")
	setStyle        = user32.NewProc("SetWindowLongPtrW")
	setAlpha        = user32.NewProc("SetLayeredWindowAttributes")
	loadImage       = user32.NewProc("LoadImageW")
	postMessage     = user32.NewProc("PostMessageW")
	getModuleHandle = kernel32.NewProc("GetModuleHandleW")
	getSystemMetric = user32.NewProc("GetSystemMetrics")
)

func loadAppIcons() (big, small uintptr) {
	const (
		imageIcon    = 1
		lrShared     = 0x8000
		smCXIcon     = 11
		smCYIcon     = 12
		smCXSmIcon   = 49
		smCYSmIcon   = 50
		appIconResID = 1
	)
	hInst, _, _ := getModuleHandle.Call(0)
	if hInst == 0 {
		return 0, 0
	}
	bigW, _, _ := getSystemMetric.Call(smCXIcon)
	bigH, _, _ := getSystemMetric.Call(smCYIcon)
	smW, _, _ := getSystemMetric.Call(smCXSmIcon)
	smH, _, _ := getSystemMetric.Call(smCYSmIcon)
	big, _, _ = loadImage.Call(hInst, appIconResID, imageIcon, bigW, bigH, lrShared)
	small, _, _ = loadImage.Call(hInst, appIconResID, imageIcon, smW, smH, lrShared)
	return big, small
}

func setWindowIcon(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	const (
		wmSetIcon = 0x0080
		iconSmall = 0
		iconBig   = 1
	)
	// Use PostMessageW (never SendMessageW) because Gio delivers Win32ViewEvent
	// off the window-procedure thread; synchronous SendMessage deadlocks startup.
	big, sm := loadAppIcons()
	if big != 0 {
		postMessage.Call(hwnd, wmSetIcon, iconBig, big)
	}
	if sm != 0 {
		postMessage.Call(hwnd, wmSetIcon, iconSmall, sm)
	}
}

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

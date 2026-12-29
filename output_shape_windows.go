package main

import (
	"fmt"
	"math"

	"github.com/lxn/win"
)

// Resize targets extend into the rounded corners. Use signed, window-relative
// coordinates so dragging works on monitors left of the primary display too.
func outputHit(x, y, w, h, dpi int) uintptr {
	edge := (7*dpi + 48) / 96
	corner := (outputRadius*dpi + 48) / 96
	switch {
	case x < corner && y < corner:
		return win.HTTOPLEFT
	case x >= w-corner && y < corner:
		return win.HTTOPRIGHT
	case x < corner && y >= h-corner:
		return win.HTBOTTOMLEFT
	case x >= w-corner && y >= h-corner:
		return win.HTBOTTOMRIGHT
	case x < edge:
		return win.HTLEFT
	case x >= w-edge:
		return win.HTRIGHT
	case y < edge:
		return win.HTTOP
	case y >= h-edge:
		return win.HTBOTTOM
	default:
		return win.HTCAPTION
	}
}

// Mirror the same pixel-center circle on all sides. Each nested rectangle
// grows vertically as it narrows, so one union adds both the top and bottom.
func roundOutput(hwnd win.HWND, w, h, dpi int) error {
	r := min((outputRadius*dpi+48)/96, w/2, h/2)
	region := win.CreateRectRgn(0, int32(r), int32(w), int32(h-r))
	if region == 0 {
		return fmt.Errorf("CreateRectRgn")
	}
	for y := r - 1; y >= 0; y-- {
		dy := float64(r-y) - 0.5
		inset := int32(r) - int32(math.Round(math.Sqrt(float64(r*r)-dy*dy)))
		part := win.CreateRectRgn(inset, int32(y), int32(w)-inset, int32(h-y))
		if part == 0 || win.CombineRgn(region, region, part, win.RGN_OR) == 0 {
			if part != 0 {
				win.DeleteObject(win.HGDIOBJ(part))
			}
			win.DeleteObject(win.HGDIOBJ(region))
			return fmt.Errorf("CombineRgn")
		}
		win.DeleteObject(win.HGDIOBJ(part))
	}
	// SetWindowRgn takes ownership on success.
	if ok, _, err := setWindowRgn.Call(uintptr(hwnd), uintptr(region), 1); ok == 0 {
		win.DeleteObject(win.HGDIOBJ(region))
		return fmt.Errorf("SetWindowRgn: %w", err)
	}
	return nil
}

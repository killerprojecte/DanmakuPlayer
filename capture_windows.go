package main

import (
	"errors"
	"image"
	"unsafe"

	"gioui.org/gpu/headless"
	"gioui.org/op"
	"golang.org/x/sys/windows"
)

// Keep an opaque client surface for both BitBlt and Windows Graphics Capture,
// independent of the alpha applied to the desktop window.
type captureFrame struct {
	win    *headless.Window
	pixels *image.RGBA
}

func (c *captureFrame) release() {
	if c.win != nil {
		c.win.Release()
		c.win = nil
	}
}

var (
	getDC     = user32.NewProc("GetDC")
	releaseDC = user32.NewProc("ReleaseDC")
	setDIBits = windows.NewLazySystemDLL("gdi32.dll").NewProc("SetDIBitsToDevice")
)

func (c *captureFrame) present(hwnd uintptr, size image.Point, ops *op.Ops) error {
	if c.win == nil || c.win.Size() != size {
		c.release()
		win, err := headless.NewWindow(size.X, size.Y)
		if err != nil {
			return err
		}
		c.win = win
		c.pixels = image.NewRGBA(image.Rectangle{Max: size})
	}
	if err := c.win.Frame(ops); err != nil {
		return err
	}
	if err := c.win.Screenshot(c.pixels); err != nil {
		return err
	}
	b := c.pixels.Pix
	for i := 0; i < len(b); i += 4 {
		b[i], b[i+2] = b[i+2], b[i]
	}
	dc, _, _ := getDC.Call(hwnd)
	if dc == 0 {
		return errors.New("GetDC")
	}
	defer releaseDC.Call(hwnd, dc)
	header := [10]int32{40, int32(size.X), -int32(size.Y), 32<<16 | 1}
	w, h := uintptr(size.X), uintptr(size.Y)
	if n, _, _ := setDIBits.Call(dc, 0, 0, w, h, 0, 0, 0, h, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&header)), 0); n == 0 {
		return errors.New("SetDIBitsToDevice")
	}
	return nil
}

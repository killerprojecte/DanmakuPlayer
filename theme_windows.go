package main

import (
	"context"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const personalization = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`

func windowsDark() bool {
	return readDarkMode(personalization)
}

func readDarkMode(path string) bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	val, _, err := key.GetIntegerValue("AppsUseLightTheme")
	return err == nil && val == 0
}
func (s *studio) watchAppearance() {
	watchDarkMode(s.ctx, personalization, func(dark bool) {
		s.mu.Lock()
		changed := s.systemDark != dark && s.cfg.Appearance == "system"
		s.systemDark = dark
		s.mu.Unlock()
		if changed {
			s.refresh()
		}
	})
}

func watchDarkMode(ctx context.Context, path string, update func(bool)) {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.NOTIFY)
	if err != nil {
		return
	}
	defer key.Close()
	handle, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		return
	}
	defer windows.CloseHandle(handle)
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { windows.SetEvent(handle); close(done) })
	defer func() {
		if !stop() {
			<-done
		}
	}()
	for ctx.Err() == nil {
		err = windows.RegNotifyChangeKeyValue(windows.Handle(key), false, windows.REG_NOTIFY_THREAD_AGNOSTIC|windows.REG_NOTIFY_CHANGE_LAST_SET, handle, true)
		if err != nil {
			return
		}
		update(readDarkMode(path))
		if _, err = windows.WaitForSingleObject(handle, windows.INFINITE); err != nil {
			return
		}
	}
}
func titleBar(hwnd uintptr, dark bool) {
	var flag int32
	if dark {
		flag = 1
	}
	const immersiveDarkMode = 20
	_ = windows.DwmSetWindowAttribute(windows.HWND(hwnd), immersiveDarkMode, unsafe.Pointer(&flag), 4)
}

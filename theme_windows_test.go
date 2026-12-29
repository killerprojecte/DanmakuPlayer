package main

import (
	"context"
	"crypto/rand"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func TestAppearanceChanges(t *testing.T) {
	t.Setenv("AppData", t.TempDir())
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	cfg := langs.load()
	if cfg.Appearance != "system" {
		t.Fatal("default theme:", cfg.Appearance)
	}
	path := `Software\DanmakuPlayerTest-` + rand.Text()
	key, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer registry.DeleteKey(registry.CURRENT_USER, path)
	defer key.Close()
	ctx, cancel := context.WithCancel(t.Context())
	changes := make(chan bool, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchDarkMode(ctx, path, func(dark bool) {
			select {
			case changes <- dark:
			case <-ctx.Done():
			}
		})
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("watcher did not shut down")
		}
	}()
	for i, want := range []bool{false, true, false} {
		if i > 0 {
			if err := key.SetDWordValue("AppsUseLightTheme", uint32(i-1)); err != nil {
				t.Fatal(err)
			}
		}
		select {
		case dark := <-changes:
			if cfg.darkMode(dark) != want || (settings{Appearance: "light"}).darkMode(dark) || !(settings{Appearance: "dark"}).darkMode(dark) {
				t.Fatalf("unexpected theme: %v, want %v", dark, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no theme notification")
		}
	}
}

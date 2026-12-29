package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"danmakuplayer/internal/player"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

// Execute the real child loop without the test runner writing to the event pipe.
func TestPlaybackChild(t *testing.T) {
	if os.Getenv(playbackMode) != "1" {
		t.Skip("child only")
	}
	langs, err := loadLanguages()
	if err != nil {
		os.Exit(4)
	}
	runPlayback(langs)
	os.Exit(0)
}

func playbackHWND(pid int) win.HWND {
	class, _ := windows.UTF16PtrFromString(outputClass[playing])
	find := user32.NewProc("FindWindowExW")
	var hwnd uintptr
	for {
		hwnd, _, _ = find.Call(0, hwnd, uintptr(unsafe.Pointer(class)), 0)
		if hwnd == 0 {
			return 0
		}
		var owner uint32
		win.GetWindowThreadProcessId(win.HWND(hwnd), &owner)
		if int(owner) == pid {
			return win.HWND(hwnd)
		}
	}
}

func TestPlaybackRecovery(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("APPDATA", dir)
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	ctx, shutdown := context.WithTimeout(t.Context(), 20*time.Second)
	defer shutdown()
	p := newPlayback()
	starts := make(chan *exec.Cmd, 8)
	p.launch = func(ctx context.Context) (*exec.Cmd, error) {
		cmd, err := playbackCommandForChild(ctx)
		if err != nil {
			return nil, err
		}
		cmd.Args = append(cmd.Args, "-test.run=^TestPlaybackChild$")
		starts <- cmd
		return cmd, nil
	}
	s := &studio{ctx: ctx, langs: langs, cfg: langs.load(), playback: p}
	s.cfg.Windows[playing].Open = true
	s.cfg.Offscreen = true
	s.player = player.New(ctx, nil, p.play, s.refresh)
	// Each silent MP3 frame is 24 ms. No account, network service or live player is used.
	frame := make([]byte, 384)
	copy(frame, []byte{0xff, 0xfb, 0x94, 0})
	data := bytes.Repeat(frame, 320)
	requests := make(chan int, 8)
	var n atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests <- int(n.Add(1)); w.Write(data) }))
	defer server.Close()
	go p.run(s)
	defer func() {
		shutdown()
		select {
		case <-p.done:
		case <-time.After(4 * time.Second):
			t.Error("shutdown timed out")
		}
		s.mu.Lock()
		s.exiting = true
		if s.saveTimer != nil {
			s.saveTimer.Stop()
		}
		s.mu.Unlock()
	}()
	var paused atomic.Bool
	updates := make(chan time.Duration, 256)
	result := make(chan error, 1)
	song, skip := context.WithCancel(ctx)
	defer skip()
	go func() {
		result <- p.play(song, server.URL+"/?private-test-value", func() (bool, float64) { return paused.Load(), 0 }, func(d time.Duration) { updates <- d })
	}()
	next := func() time.Duration {
		t.Helper()
		select {
		case d := <-updates:
			return d
		case err := <-result:
			t.Fatalf("song ended early: %v", err)
		case <-ctx.Done():
			t.Fatal("no progress")
		}
		return 0
	}
	if next() != 0 {
		t.Fatal("unexpected start")
	}
	first := <-starts
	// The HTTP request follows the child Ready event. Use the test process's PID only.
	if <-requests != 1 || playbackHWND(first.Process.Pid) == 0 {
		t.Fatal("no playback window")
	}
	d := next()
	for d < 350*time.Millisecond {
		d = next()
	}
	paused.Store(true)
	started := time.Now()
	if err := first.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-requests:
	case <-ctx.Done():
		t.Fatal("stream not reopened")
	}
	second := <-starts
	hwnd := playbackHWND(second.Process.Pid)
	if hwnd == 0 || second.Process.Pid == first.Process.Pid {
		t.Fatal("playback window not restored")
	}
	// A final progress update may have been in flight at exit. The new stream
	// must report the last checkpoint once and stay paused there.
	for {
		v := next()
		if v < d {
			t.Fatalf("rewound: %s -> %s", d, v)
		}
		if v == d {
			break
		}
		d = v
	}
	t.Logf("restored playback window and paused stream at %s after %s", d, time.Since(started))
	select {
	case v := <-updates:
		t.Fatalf("played while paused: %v", v)
	case <-time.After(200 * time.Millisecond):
	}
	paused.Store(false)
	if next() <= d {
		t.Fatal("failed to resume")
	}
	win.PostMessage(hwnd, win.WM_CLOSE, 0, 0)
	for s.snapshot().Windows[playing].Open {
		next()
	}
	next()
	skip()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("skip: %v", err)
	}
	if len(starts) != 0 || s.snapshot().warning != "" {
		t.Fatal("normal window close restarted the child or warned")
	}
	log, err := os.ReadFile(filepath.Join(dir, "DanmakuPlayer", "playback-exit.log"))
	if err != nil || !bytes.Contains(log, []byte("exit=")) || bytes.Contains(log, []byte("private-test-value")) {
		t.Fatal("missing or unsafe exit diagnostic")
	}
	ctx2, cancel := context.WithCancel(ctx)
	defer cancel()
	var firstProgress time.Duration = -1
	err = p.play(ctx2, server.URL, func() (bool, float64) { return false, 0 }, func(v time.Duration) { firstProgress = v; cancel() })
	if !errors.Is(err, context.Canceled) || firstProgress != 0 {
		t.Fatalf("next track: %v %v", firstProgress, err)
	}
	shutdown()
	<-p.done
	if len(starts) != 0 {
		t.Fatal("shutdown relaunched playback")
	}
}

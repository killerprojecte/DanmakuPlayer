package main

import (
	"strings"
	"testing"
	"time"

	"danmakuplayer/internal/player"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func TestBadgeVisibility(t *testing.T) {
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	f := frame{messages: langs.packs["zh-CN"]}
	f.Current.Number, f.Current.User = 1, "青柠"
	f.Current.Artist = "微风乐队"
	if _, _, artist := f.trackInfo(true); artist != f.Current.Artist {
		t.Fatalf("requester must not be part of song detail: %q", artist)
	}
	f.Notice.Key = "accepted"
	for _, key := range []string{"notFound", "unavailable", "searchError", "playError"} {
		f.Failure = player.Notice{Key: key, User: "私密用户名", Title: "歌曲名", Until: time.Now()}
		b := f.statusBadge(true, false)
		if !b.failure || !b.until.Equal(f.Failure.Until) || !strings.Contains(b.text, f.Failure.Title) || strings.Contains(b.text, "用户名") || strings.Contains(b.text, "badge_") {
			t.Fatal(key, b)
		}
		if key == "notFound" && !strings.HasPrefix(b.text, "未找到") {
			t.Errorf("failure should precede a long title: %q", b.text)
		}
		if f.statusBadge(true, true) != b || f.statusBadge(false, true).text != f.Current.User {
			t.Error("live failure must replace the user without changing the static preview")
		}
	}
	f.Current.Number = 0
	if !f.statusBadge(true, false).failure {
		t.Fatal("idle failure hidden")
	}
	f.Failure = player.Notice{}
	if f.statusBadge(true, true).text != "" {
		t.Fatal("idle window should not show requester")
	}
}

func TestBadgeFrameScheduling(t *testing.T) {
	langs, err := loadLanguages()
	if err != nil {
		t.Fatal(err)
	}
	f := frame{messages: langs.packs["zh-CN"]}
	f.Playing = defaultPlayingStyle()
	f.Playing.User, f.Playing.Lyric = false, false
	v := newView(nil, f)
	var ops op.Ops
	var router input.Router
	now := time.Unix(123, 0)
	check := func(live, moving bool) {
		t.Helper()
		ops.Reset()
		g := C{Ops: &ops, Source: router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(minimumSize[playing]), Now: now}
		v.drawPlaying(g, f, live)
		router.Frame(&ops)
		if next, scheduled := router.WakeupTime(); scheduled != moving || scheduled && (!next.After(now) || next.Sub(now) > time.Second/30) {
			t.Fatalf("live=%t moving=%t, wakeup (%v, %t)", live, moving, next, scheduled)
		}
	}
	check(true, false)
	f.Failure = player.Notice{Key: "notFound", Title: "歌曲名", Until: now.Add(4 * time.Second)}
	check(false, false)
	check(true, true)
	now = now.Add(badgeIn)
	check(true, false)
	now = f.Failure.Until
	f.Failure = player.Notice{}
	check(true, true)
	now = now.Add(badgeOut)
	check(true, false)
}

func TestBadgeMotion(t *testing.T) {
	var m badgeMotion
	now := time.Unix(123, 0)
	user := badgeContent{text: "青柠"}
	failure := badgeContent{text: "未找到：歌名", failure: true, until: now.Add(4 * time.Second)}
	if p := m.advance(now, user, true); p.moving || p.content != user {
		t.Fatal("initial render", p)
	}
	for _, next := range []badgeContent{failure, {text: failure.text, failure: true, until: failure.until.Add(4 * time.Second)}, user} {
		now = now.Add(4 * time.Second)
		old := m.to
		m.advance(now, next, true)
		if p := m.advance(now.Add(badgeOut/2), next, true); !p.moving || p.content != old || p.alpha != .5 || p.dy >= 0 {
			t.Fatal("exit", p)
		}
		if p := m.advance(now.Add(badgeOut+badgeIn/2), next, true); !p.moving || p.content != next || p.alpha != .5 || p.dy <= 0 {
			t.Fatal("entrance", p)
		}
		if p := m.advance(now.Add(badgeOut+badgeIn), next, true); p.moving || p.content != next || p.alpha != 1 {
			t.Fatal("rest", p)
		}
	}
	now = now.Add(time.Second)
	if p := m.advance(now, failure, false); p.content == user {
		t.Fatal("privacy switch retained outgoing name")
	}
	now = now.Add(4 * time.Second)
	m.advance(now, badgeContent{}, false)
	if p := m.advance(now.Add(badgeOut/2), badgeContent{}, false); p.content != failure || p.alpha != .5 {
		t.Fatal("missing exit without requester", p)
	}
	if p := m.advance(now.Add(badgeOut), badgeContent{}, false); p.moving || p.content.text != "" {
		t.Fatal("idle animation should stop", p)
	}
}

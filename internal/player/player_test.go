package player

import (
	"context"
	"errors"
	"testing"
	"time"

	"danmakuplayer/internal/music"
)

func TestLRC(t *testing.T) {
	lines := parseLRC("[offset:+50]\n[00:20.5][00:01.12]one\n[00:10.057]two\n[00:14.00]\n[ar:artist]")
	for ms, want := range map[int]string{1069: "", 1070: "one", 10006: "one", 10007: "two", 13950: "", 20450: "one"} {
		if got := lyricAt(lines, time.Duration(ms)*time.Millisecond).text; got != want {
			t.Errorf("%d: %q", ms, got)
		}
	}
}
func TestCommand(t *testing.T) {
	for input, want := range map[string]string{
		" 点歌 海风 ": "海风", "点歌海风": "海风", "点歌  ": "", "请点歌 海风": "",
		"点歌晴天": "晴天", "点歌 晴天": "晴天", "点歌　海风 林夏 ": "海风 林夏",
		"点歌 100%": "100%", "点歌Shape of You": "Shape of You",
	} {
		if got := Command(input, "点歌"); got != want {
			t.Errorf("%q: %q", input, got)
		}
	}
}

type songs struct{}

func (songs) ID() string { return "test" }
func (songs) Search(_ context.Context, q string) ([]music.Song, error) {
	return []music.Song{{Source: "test", Title: q}}, nil
}
func (songs) Stream(_ context.Context, s music.Song) (string, error) {
	if s.Title == "restricted" {
		return "", errors.New("unavailable")
	}
	return s.Title, nil
}
func (songs) Lyrics(context.Context, music.Song) (string, error) { return "[00:02.00]line", nil }

func TestQueueLifecycle(t *testing.T) {
	ctx := t.Context()
	changed := make(chan struct{}, 1)
	finish := make(chan struct{}, 1)
	play := func(ctx context.Context, url string, control func() (bool, float64), progress func(time.Duration)) error {
		progress(2 * time.Second)
		select {
		case <-ctx.Done():
			progress(time.Minute)
			return ctx.Err()
		case <-finish:
			return nil
		}
	}
	p := New(ctx, songs{}, play, func() {
		select {
		case changed <- struct{}{}:
		default:
		}
	}, songs{})
	wait := func(check func(State) bool) State {
		t.Helper()
		timeout := time.After(2 * time.Second)
		for {
			s := p.Snapshot()
			if check(s) {
				return s
			}
			select {
			case <-changed:
			case <-timeout:
				t.Fatalf("unexpected state: %+v", s)
			}
		}
	}
	for _, q := range []string{"first", "second", "third", "last", "restricted"} {
		p.Request(ctx, "listener", q)
	}
	s := wait(func(s State) bool { return s.Pending == 0 && s.Lyric == "line" && s.Ready })
	if s.Current.Title != "first" || len(s.Queue) != 3 || s.Queue[1].Title != "third" || s.Notice.Key != "unavailable" {
		t.Fatal(s)
	}
	p.Pause()
	if !p.Snapshot().Paused {
		t.Fatal("pause")
	}
	p.Edit(s.Queue[1].Number, -1)
	p.Edit(s.Queue[2].Number, 0)
	p.Next()
	s = wait(func(s State) bool { return s.Ready && s.Current.Title == "third" })
	if s.Paused || len(s.Queue) != 1 || s.Queue[0].Title != "second" || s.Elapsed != 2*time.Second {
		t.Fatal(s)
	}
	finish <- struct{}{}
	wait(func(s State) bool { return s.Current.Title == "second" && s.Ready })
	p.Next()
	if s := p.Snapshot(); s.Current.Number != 0 || s.Lyric != "" {
		t.Fatal(s)
	}
}

type accountSongs struct{ songs }

func (accountSongs) Logout() error { return nil }

func TestLogoutResolvesQueueAsGuest(t *testing.T) {
	src := accountSongs{}
	played := make(chan string, 1)
	p := New(t.Context(), src, func(ctx context.Context, url string, _ func() (bool, float64), _ func(time.Duration)) error {
		played <- url
		<-ctx.Done()
		return ctx.Err()
	}, func() {}, src)
	current, stop := context.WithCancel(t.Context())
	defer stop()
	p.mu.Lock()
	p.stop = stop
	p.state.Current = Track{Song: music.Song{Source: src.ID()}, Number: 1}
	for i, title := range []string{"next", "last"} {
		p.state.Queue = append(p.state.Queue, Track{Song: music.Song{Source: src.ID(), Title: title}, Number: i + 2, url: "previous", resolved: time.Now()})
	}
	p.mu.Unlock()
	if err := p.Logout(src); err != nil {
		t.Fatal(err)
	}
	select {
	case url := <-played:
		if current.Err() == nil || url != "next" {
			t.Fatal("logout did not stop and re-resolve playback")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queue did not resume")
	}
	state := p.Snapshot()
	if len(state.Queue) != 1 || state.Queue[0].url != "" || state.Queue[0].Title != "last" {
		t.Fatal("queued authorization not cleared")
	}
}

type rankedCatalog struct{ songs }

func (rankedCatalog) Search(context.Context, string) ([]music.Song, error) {
	return []music.Song{
		{Source: "test", Title: "晴天和猫"},
		{Source: "test", Title: "晴天", Artist: "其他歌手"},
		{Source: "test", Title: "晴天-周杰伦", Artist: "分享电台"},
		{Source: "test", Title: "晴天", Artist: "周杰伦"},
	}, nil
}
func (rankedCatalog) Stream(_ context.Context, s music.Song) (string, error) {
	if s.Artist == "周杰伦" {
		return "", errors.New("unavailable")
	}
	return s.Title, nil
}
func TestRequestedSingerIsNotReplaced(t *testing.T) {
	src := rankedCatalog{}
	p := New(t.Context(), src, nil, func() {}, src)
	for _, input := range []string{"点歌晴天 周杰伦", "点歌 晴天 周杰伦"} {
		_, failure := p.resolve(request{ctx: t.Context(), query: Command(input, "点歌")})
		if failure != "unavailable" {
			t.Fatalf("%s: wanted unavailable, got %q", input, failure)
		}
	}
}

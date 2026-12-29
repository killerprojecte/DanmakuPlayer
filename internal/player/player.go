package player

import (
	"context"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"danmakuplayer/internal/music"
)

type Track struct {
	music.Song
	Number      int
	User        string // empty for the host
	requesterID uint64 // B 站 UID；手动点歌或平台未提供时为 0。
	url         string
	resolved    time.Time
}

type Notice struct {
	Key, User, Title string
	Until            time.Time
}
type State struct {
	Current       Track
	Queue         []Track
	Notice        Notice
	Failure       Notice // broadcast slot, independent of the latest request status
	Pending       int
	Paused, Ready bool
	Volume        float64
	Elapsed       time.Duration
	Lyric         string
	LyricTiming   []LyricPoint
	Cover         image.Image
}

type PlayFunc func(context.Context, string, func() (bool, float64), func(time.Duration)) error

type request struct {
	ctx         context.Context
	user, query string
	uid         uint64
}

type Player struct {
	mu             sync.Mutex
	state          State
	failures       []Notice
	lines          []line
	sequence       int
	accountVersion uint64
	ctx            context.Context
	stop           context.CancelFunc
	catalog        music.Catalog
	sources        map[string]music.Source
	requests       chan request
	play           PlayFunc
	changed        func()
}

func New(ctx context.Context, catalog music.Catalog, play PlayFunc, changed func(), providers ...music.Source) *Player {
	p := &Player{ctx: ctx, catalog: catalog, sources: make(map[string]music.Source), requests: make(chan request, 20), play: play, changed: changed}
	for _, src := range providers {
		p.sources[src.ID()] = src
	}
	p.state.Volume = 0.65
	go p.listen()
	return p
}

func (p *Player) Snapshot() State {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.state
	s.Queue = slices.Clone(s.Queue)
	if time.Now().After(s.Notice.Until) {
		s.Notice = Notice{}
	}
	return s
}

func (p *Player) notify(key, user, title string) {
	n := Notice{key, user, title, time.Now().Add(5 * time.Second)}
	p.state.Notice = n
	switch key {
	case "notFound", "unavailable", "searchError", "playError":
		// A success or another failure must not overwrite a badge mid-display.
		if p.state.Failure.Key != "" {
			p.failures = append(p.failures, n)
		} else {
			p.showFailure(n)
		}
	}
}

const badgeDuration = 4 * time.Second

// Called under mu. Wake even if the player is idle or paused.
func (p *Player) showFailure(n Notice) {
	n.Until = time.Now().Add(badgeDuration)
	p.state.Failure = n
	time.AfterFunc(badgeDuration, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.ctx.Err() != nil {
			return
		}
		p.state.Failure = Notice{}
		if len(p.failures) != 0 {
			next := p.failures[0]
			p.failures[0] = Notice{}
			p.failures = p.failures[1:]
			p.showFailure(next)
		}
		p.changed()
	})
}

func Command(text, prefix string) string {
	text = strings.TrimSpace(text)
	if prefix == "" || !strings.HasPrefix(text, prefix) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(text, prefix))
}

func (p *Player) Request(ctx context.Context, user, query string) {
	p.RequestFrom(ctx, 0, user, query)
}

func (p *Player) RequestFrom(ctx context.Context, uid uint64, user, query string) {
	query = strings.TrimSpace(query)
	if query == "" || ctx.Err() != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case len([]rune(query)) > 90:
		p.notify("longQuery", user, query)
	case len(p.state.Queue)+p.state.Pending >= 100:
		p.notify("full", user, query)
	default:
		select {
		case p.requests <- request{ctx: ctx, user: user, query: query, uid: uid}:
			p.state.Pending++
		default:
			p.notify("busy", user, query)
		}
	}
	p.changed()
}

// Compare the actual playback neighbours, not request text: a different search
// can resolve to the same track, and two versions can share the same title.
func (s *State) repeatsLast(song music.Song) bool {
	last := s.Current
	if n := len(s.Queue); n > 0 {
		last = s.Queue[n-1]
	}
	if last.Number == 0 || last.Source != song.Source {
		return false
	}
	if last.ID != "" || song.ID != "" {
		return last.ID == song.ID
	}
	return last.Title == song.Title && last.Artist == song.Artist && last.Extra["displayTitle"] == song.Extra["displayTitle"]
}

// One resolver preserves arrival order even when search takes varying time.
func (p *Player) listen() {
	for {
		select {
		case <-p.ctx.Done():
			return
		case r := <-p.requests:
			p.mu.Lock()
			version := p.accountVersion
			p.mu.Unlock()
			t, failure := p.resolve(r)
			p.mu.Lock()
			p.state.Pending--
			if r.ctx.Err() == nil && p.ctx.Err() == nil && version == p.accountVersion {
				if failure != "" {
					p.notify(failure, r.user, r.query)
				} else if p.state.repeatsLast(t.Song) {
					p.notify("duplicateSong", r.user, t.Title)
				} else {
					p.sequence++
					t.Number = p.sequence
					p.state.Queue = append(p.state.Queue, t)
					p.notify("accepted", r.user, t.Title)
					if p.state.Current.Number == 0 {
						p.advance()
					}
				}
			}
			p.mu.Unlock()
			p.changed()
		}
	}
}

func (p *Player) resolve(r request) (Track, string) {
	ctx, cancel := context.WithTimeout(r.ctx, 22*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return Track{}, "searchError"
	}
	songs, err := p.catalog.Search(ctx, r.query)
	if err != nil {
		return Track{}, "searchError"
	}
	matches := music.PlaybackMatches(r.query, songs)
	if len(matches) == 0 {
		return Track{}, "notFound"
	}
	for _, song := range matches {
		if ctx.Err() != nil {
			break
		}
		source := p.sources[song.Source]
		if source == nil {
			continue
		}
		url, err := source.Stream(ctx, song)
		if err == nil && url != "" {
			return Track{Song: song, User: r.user, requesterID: r.uid, url: url, resolved: time.Now()}, ""
		}
	}
	return Track{}, "unavailable"
}

func (p *Player) Pause() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state.Current.Number != 0 {
		p.state.Paused = !p.state.Paused
		p.changed()
	}
}
func (p *Player) Volume(v float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state.Volume = max(0, min(v, 1))
}
func (p *Player) Next() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.advance()
	p.changed()
}

// Check ownership and advance under one lock, never by display name.
func (p *Player) SkipByRequester(ctx context.Context, uid uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil || uid == 0 || p.state.Current.requesterID != uid {
		return
	}
	p.advance()
	p.changed()
}

// Logout invalidates in-flight resolutions and any previously authorized URLs.
// Keep the queue order, but resolve each track again with guest permissions.
func (p *Player) Logout(source interface {
	ID() string
	Logout() error
}) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	err := source.Logout()
	p.invalidateStreams(source.ID())
	if p.state.Current.Source == source.ID() {
		p.advance()
	}
	p.state.Notice = Notice{}
	p.changed()
	return err
}

// AccountChanged drops queued URLs when a login is replaced or expires.
// An explicit logout also stops the current track (see Logout).
func (p *Player) AccountChanged(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.invalidateStreams(id)
	p.changed()
}

func (p *Player) invalidateStreams(id string) {
	p.accountVersion++
	for i := range p.state.Queue {
		t := &p.state.Queue[i]
		if t.Source == id {
			t.url = ""
			t.resolved = time.Time{}
		}
	}
}

// Use stable request numbers: a row may have moved while the user was clicking.
func (p *Player) Edit(number, delta int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	q := p.state.Queue
	for i, t := range q {
		if t.Number != number {
			continue
		}
		if delta == 0 {
			p.state.Queue = slices.Delete(q, i, i+1)
		} else if j := i + delta; j >= 0 && j < len(q) {
			q[i], q[j] = q[j], q[i]
		}
		p.changed()
		return
	}
}

// advance is called under mu. A cancelled track cannot update the next one.
func (p *Player) advance() {
	if p.stop != nil {
		p.stop()
		p.stop = nil
	}
	s := &p.state
	p.lines = nil
	s.Current, s.Elapsed, s.Ready, s.Paused, s.Lyric, s.Cover = Track{}, 0, false, false, "", nil
	s.LyricTiming = nil
	if len(s.Queue) == 0 || p.ctx.Err() != nil {
		return
	}
	s.Current = s.Queue[0]
	s.Queue = s.Queue[1:]
	ctx, cancel := context.WithCancel(p.ctx)
	p.stop = cancel
	go p.run(ctx, s.Current)
}

func (p *Player) run(ctx context.Context, t Track) {
	src := p.sources[t.Source]
	go func() {
		lrc, err := src.Lyrics(ctx, t.Song)
		if err != nil {
			return
		}
		lines := parseLRC(lrc)
		timeLyrics(lines, time.Duration(t.Duration)*time.Second)
		p.mu.Lock()
		defer p.mu.Unlock()
		if ctx.Err() == nil {
			p.lines = lines
			l := lyricAt(lines, p.state.Elapsed)
			p.state.Lyric, p.state.LyricTiming = l.text, l.points
			p.changed()
		}
	}()
	if t.Cover != "" {
		go p.cover(ctx, t.Cover)
	}
	controls := func() (bool, float64) { p.mu.Lock(); defer p.mu.Unlock(); return p.state.Paused, p.state.Volume }
	progress := func(d time.Duration) {
		p.mu.Lock()
		defer p.mu.Unlock()
		if ctx.Err() == nil {
			l := lyricAt(p.lines, d)
			redraw := !p.state.Ready || p.state.Elapsed/time.Second != d/time.Second || l.text != p.state.Lyric || l.at > p.state.Elapsed
			p.state.Elapsed = d
			p.state.Ready = true
			p.state.Lyric, p.state.LyricTiming = l.text, l.points
			if redraw {
				p.changed()
			}
		}
	}
	var err error
	if time.Since(t.resolved) > 5*time.Minute {
		t.url, err = src.Stream(ctx, t.Song)
	}
	if err == nil && ctx.Err() == nil {
		err = p.play(ctx, t.url, controls, progress)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		p.notify("playError", t.User, t.Title)
	}
	p.advance()
	p.changed()
}

func (p *Player) cover(ctx context.Context, url string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil || req.URL.Scheme != "https" {
		return
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return
	}
	img, _, err := image.Decode(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() == nil {
		p.state.Cover = img
		p.changed()
	}
}

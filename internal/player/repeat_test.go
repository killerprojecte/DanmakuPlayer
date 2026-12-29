package player

import (
	"context"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"danmakuplayer/internal/music"
)

type versionCatalog struct{ songs }

func (versionCatalog) Search(ctx context.Context, query string) ([]music.Song, error) {
	id := "original"
	if query == "海风 (Live)" {
		id = "live"
	}
	return []music.Song{{Source: "test", ID: id, Title: query}}, nil
}

func TestConsecutiveRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		finish := make(chan error)
		p := New(ctx, versionCatalog{}, func(ctx context.Context, _ string, _ func() (bool, float64), progress func(time.Duration)) error {
			progress(time.Second)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case err := <-finish:
				return err
			}
		}, func() {}, songs{})
		p.RequestFrom(ctx, 1, "first", "海风")
		for i := range 10 {
			go p.RequestFrom(ctx, uint64(i+2), "other", "海风")
		}
		synctest.Wait()
		if s := p.Snapshot(); s.Current.User != "first" || len(s.Queue) != 0 || s.Pending != 0 || s.Notice.Key != "duplicateSong" || s.Failure.Key != "" {
			t.Fatal(s)
		}
		for _, q := range []string{"海风 (Live)", "海风 (Live)", "海风"} {
			p.Request(ctx, "other", q)
		}
		synctest.Wait()
		if s := p.Snapshot(); len(s.Queue) != 2 || s.Queue[0].ID != "live" || s.Queue[1].ID != "original" || s.Queue[1].Number != 3 {
			t.Fatal(s)
		}
		finish <- nil
		synctest.Wait()
		if s := p.Snapshot(); s.Current.Number != 2 || s.Failure.Key != "" || len(s.Queue) != 1 {
			t.Fatal(s)
		}
		finish <- io.ErrUnexpectedEOF
		synctest.Wait()
		if s := p.Snapshot(); s.Current.Number != 3 || s.Failure.Key != "playError" || s.Failure.Title != "海风 (Live)" {
			t.Fatal(s)
		}
		finish <- nil
		synctest.Wait()
		p.Request(ctx, "again", "海风")
		synctest.Wait()
		if s := p.Snapshot(); s.Current.Number != 4 || s.Current.User != "again" {
			t.Fatal(s)
		}
	})
}

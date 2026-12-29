package player

import (
	"context"
	"danmakuplayer/internal/music"
	"testing"
	"testing/synctest"
	"time"
)

type missingCatalog struct{ songs }

func (missingCatalog) Search(ctx context.Context, q string) ([]music.Song, error) {
	if q == "missing" {
		return nil, nil
	}
	return songs{}.Search(ctx, q)
}
func TestFailureBadgesSurviveSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		p := New(ctx, missingCatalog{}, func(ctx context.Context, _ string, _ func() (bool, float64), _ func(time.Duration)) error {
			<-ctx.Done()
			return ctx.Err()
		}, func() {}, songs{})
		p.Request(ctx, "first", "missing")
		p.Request(ctx, "second", "missing")
		p.Request(ctx, "third", "found")
		synctest.Wait()
		first := p.Snapshot()
		if first.Failure.User != "first" || first.Failure.Key != "notFound" || first.Notice.Key != "accepted" {
			t.Fatal(first)
		}
		p.Pause()
		time.Sleep(badgeDuration)
		synctest.Wait()
		second := p.Snapshot()
		if second.Failure.User != "second" || !second.Failure.Until.After(first.Failure.Until) {
			t.Fatal(second)
		}
		time.Sleep(badgeDuration)
		synctest.Wait()
		if s := p.Snapshot(); s.Failure.Key != "" || s.Current.User != "third" || !s.Paused {
			t.Fatal(s)
		}
	})
}

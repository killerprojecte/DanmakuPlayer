package music

import (
	"context"
	"errors"
	"testing"
)

type stubSource struct {
	id      string
	songs   []Song
	err     error
	quality string
}

func (s *stubSource) ID() string { return s.id }
func (s *stubSource) Search(context.Context, string) ([]Song, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.songs, nil
}
func (s *stubSource) Stream(context.Context, Song) (string, error) { return "", nil }
func (s *stubSource) Lyrics(context.Context, Song) (string, error) { return "", nil }
func (s *stubSource) SetQuality(q string)                          { s.quality = q }

func TestRegistryMergedSearchPriorityAndFallback(t *testing.T) {
	qq := &stubSource{
		id: SourceIDQQ,
		songs: []Song{
			{Source: SourceIDQQ, ID: "q1", Title: "晴天", Artist: "周杰伦", Extra: map[string]string{"playable": "1"}},
		},
	}
	ne := &stubSource{
		id: SourceIDNetease,
		songs: []Song{
			{Source: SourceIDNetease, ID: "n1", Title: "晴天", Artist: "周杰伦", Extra: map[string]string{"playable": "1"}},
		},
	}
	reg := NewRegistry(qq, ne)
	reg.SetSourceQuality(SourceIDQQ, QualityStandard)
	if qq.quality != QualityStandard || ne.quality != QualityLossless {
		t.Fatalf("expected independent per-source quality, got qq=%q ne=%q", qq.quality, ne.quality)
	}
	reg.SetQuality(QualityStandard)
	if qq.quality != QualityStandard || ne.quality != QualityStandard {
		t.Fatalf("expected quality broadcast to all sources, got qq=%q ne=%q", qq.quality, ne.quality)
	}

	got, err := reg.Search(context.Background(), "晴天 周杰伦")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Source != SourceIDQQ || got[1].Source != SourceIDNetease {
		t.Fatalf("expected qq before netease by default, got %+v", got)
	}

	// Flip source priority order.
	reg.Configure([]string{SourceIDNetease, SourceIDQQ}, nil)
	got, err = reg.Search(context.Background(), "晴天 周杰伦")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Source != SourceIDNetease || got[1].Source != SourceIDQQ {
		t.Fatalf("expected netease before qq after reorder, got %+v", got)
	}

	// Partial failure still returns songs from the healthy source.
	ne.err = errors.New("boom")
	got, err = reg.Search(context.Background(), "晴天 周杰伦")
	if err != nil || len(got) != 1 || got[0].Source != SourceIDQQ {
		t.Fatalf("expected fallback to healthy qq source, got err=%v songs=%+v", err, got)
	}

	// Disabling all sources yields ErrNoEnabledSource.
	reg.Configure(nil, []string{SourceIDQQ, SourceIDNetease})
	if _, err := reg.Search(context.Background(), "晴天"); !errors.Is(err, ErrNoEnabledSource) {
		t.Fatalf("expected ErrNoEnabledSource, got %v", err)
	}
}

func TestRegistryPrefersGuestPlayableAcrossSources(t *testing.T) {
	qq := &stubSource{
		id: SourceIDQQ,
		songs: []Song{
			{Source: SourceIDQQ, ID: "q1", Title: "稻香", Artist: "周杰伦", Extra: map[string]string{}},
		},
	}
	ne := &stubSource{
		id: SourceIDNetease,
		songs: []Song{
			{Source: SourceIDNetease, ID: "n1", Title: "稻香", Artist: "周杰伦", Extra: map[string]string{"playable": "1"}},
		},
	}
	reg := NewRegistry(qq, ne)
	got, err := reg.Search(context.Background(), "稻香 周杰伦")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Source != SourceIDNetease {
		t.Fatalf("expected guest-playable netease song ranked first, got %+v", got)
	}
}

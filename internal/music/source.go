package music

import (
	"context"
	"errors"
	"image"
	"slices"
	"sync"
)

const (
	SourceIDQQ      = "qq"
	SourceIDNetease = "netease"
)

type Song struct {
	Source, ID, Title, Artist, Cover string
	Duration                         int // seconds
	Extra                            map[string]string
}

// Catalog can be a single provider or a merged search across sources.
// Results retain Source so the original provider handles playback and lyrics.
type Catalog interface {
	Search(context.Context, string) ([]Song, error)
}

type Source interface {
	Catalog
	ID() string
	Stream(context.Context, Song) (string, error)
	Lyrics(context.Context, Song) (string, error)
}

// QualitySetter is implemented by sources that support switching playback quality.
type QualitySetter interface {
	SetQuality(quality string)
}

// AccountSource is implemented by sources that support QR login and encrypted session storage.
type AccountSource interface {
	Source
	Login(ctx context.Context, update func(state string, code image.Image)) error
	LoggedIn() bool
	Restore(dir string) error
	Logout() error
}

// RefreshableSource is implemented by sources whose sessions require periodic renewal.
type RefreshableSource interface {
	Refresh(context.Context) error
	Maintain(ctx context.Context, changed func(error))
}

// ErrNoEnabledSource is returned when searching with all registered music sources disabled.
var ErrNoEnabledSource = errors.New("no enabled music source")

// Registry manages registered music sources, priority order, enablement, per-source quality and merged search.
type Registry struct {
	mu        sync.RWMutex
	sources   map[string]Source
	order     []string
	disabled  map[string]bool
	qualities map[string]string
}

func NewRegistry(sources ...Source) *Registry {
	r := &Registry{
		sources:   make(map[string]Source, len(sources)),
		disabled:  make(map[string]bool),
		qualities: make(map[string]string),
	}
	for _, src := range sources {
		r.Register(src)
	}
	return r
}

func normalizeQuality(quality string) string {
	if quality == QualityStandard {
		return QualityStandard
	}
	return QualityLossless
}

func (r *Registry) Register(src Source) {
	if src == nil {
		return
	}
	id := src.ID()
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.sources[id]; !exists {
		r.order = append(r.order, id)
	}
	r.sources[id] = src
	q := normalizeQuality(r.qualities[id])
	r.qualities[id] = q
	if qs, ok := src.(QualitySetter); ok {
		qs.SetQuality(q)
	}
}

func (r *Registry) Source(id string) (Source, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	src, ok := r.sources[id]
	return src, ok
}

// Configure updates source priority order and disabled set. Unknown IDs are ignored,
// and registered sources omitted from order remain appended in their previous order.
func (r *Registry) Configure(order []string, disabled []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := make([]string, 0, len(r.sources))
	seen := make(map[string]bool, len(r.sources))
	for _, id := range order {
		if _, ok := r.sources[id]; ok && !seen[id] {
			seen[id] = true
			next = append(next, id)
		}
	}
	for _, id := range r.order {
		if _, ok := r.sources[id]; ok && !seen[id] {
			seen[id] = true
			next = append(next, id)
		}
	}
	r.order = next
	clear(r.disabled)
	for _, id := range disabled {
		if _, ok := r.sources[id]; ok {
			r.disabled[id] = true
		}
	}
}

func (r *Registry) Order() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.order)
}

func (r *Registry) IsEnabled(id string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.sources[id]
	return ok && !r.disabled[id]
}

func (r *Registry) All() []Source {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Source, 0, len(r.order))
	for _, id := range r.order {
		if src := r.sources[id]; src != nil {
			out = append(out, src)
		}
	}
	return out
}

func (r *Registry) Enabled() []Source {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Source, 0, len(r.order))
	for _, id := range r.order {
		if !r.disabled[id] {
			if src := r.sources[id]; src != nil {
				out = append(out, src)
			}
		}
	}
	return out
}

func (r *Registry) SetQuality(quality string) {
	q := normalizeQuality(quality)
	r.mu.Lock()
	list := make([]QualitySetter, 0, len(r.sources))
	for id, src := range r.sources {
		r.qualities[id] = q
		if qs, ok := src.(QualitySetter); ok {
			list = append(list, qs)
		}
	}
	r.mu.Unlock()
	for _, qs := range list {
		qs.SetQuality(q)
	}
}

func (r *Registry) SetSourceQuality(id, quality string) {
	q := normalizeQuality(quality)
	r.mu.Lock()
	r.qualities[id] = q
	src := r.sources[id]
	r.mu.Unlock()
	if qs, ok := src.(QualitySetter); ok {
		qs.SetQuality(q)
	}
}

func (r *Registry) SourceQuality(id string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return normalizeQuality(r.qualities[id])
}

// Search queries all enabled sources concurrently, isolates individual source failures,
// and merges results ranked by relevance, source priority order and guest playability.
func (r *Registry) Search(ctx context.Context, query string) ([]Song, error) {
	enabled := r.Enabled()
	if len(enabled) == 0 {
		return nil, ErrNoEnabledSource
	}
	order := make([]string, len(enabled))
	guest := true
	for i, src := range enabled {
		order[i] = src.ID()
		if acc, ok := src.(AccountSource); ok && acc.LoggedIn() {
			guest = false
		}
	}
	if len(enabled) == 1 {
		songs, err := enabled[0].Search(ctx, query)
		if err != nil {
			return nil, err
		}
		return songs, nil
	}

	type result struct {
		idx   int
		songs []Song
		err   error
	}
	ch := make(chan result, len(enabled))
	var wg sync.WaitGroup
	for i, src := range enabled {
		wg.Add(1)
		go func(idx int, s Source) {
			defer wg.Done()
			songs, err := s.Search(ctx, query)
			ch <- result{idx: idx, songs: songs, err: err}
		}(i, src)
	}
	go func() {
		wg.Wait()
		close(ch)
	}()

	results := make([]result, len(enabled))
	var errs []error
	succeeded := 0
	for res := range ch {
		results[res.idx] = res
		if res.err != nil {
			errs = append(errs, res.err)
		} else {
			succeeded++
		}
	}
	if succeeded == 0 {
		return nil, errors.Join(errs...)
	}

	var merged []Song
	for _, res := range results {
		if res.err == nil && len(res.songs) > 0 {
			merged = append(merged, res.songs...)
		}
	}
	rankSongsWithOrder(query, merged, guest, order)
	return merged, nil
}

package music

import "context"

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

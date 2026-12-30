package main

import (
	"testing"

	"danmakuplayer/internal/music"
)

func TestEmbeddedSourceIcons(t *testing.T) {
	for _, id := range []string{music.SourceIDQQ, music.SourceIDNetease} {
		op, ok := sourceIconOp(id)
		if !ok {
			t.Fatalf("missing embedded icon for %s", id)
		}
		if sz := op.Size(); sz.X < 64 || sz.Y < 64 {
			t.Fatalf("unexpected icon size for %s: %v", id, sz)
		}
	}
}

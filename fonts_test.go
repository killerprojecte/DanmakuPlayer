package main

import (
	"testing"

	"gioui.org/font"
)

func TestWindowFontFallback(t *testing.T) {
	v := newView(nil, frame{})
	initial := v.th.Shaper
	if v.textTheme("正在播放 · Song 01…").Shaper != initial || v.fonts.hangul {
		t.Fatal("ordinary labels loaded extra fonts")
	}
	other := newView(nil, frame{})
	before := other.th.Shaper
	korean := v.textTheme("歌词 한글").Shaper
	if korean == initial || !v.fonts.hangul || v.fonts.system != other.fonts.system {
		t.Fatal("first Korean line should add only the embedded fonts")
	}
	if v.textTheme("다음 곡").Shaper != korean || other.th.Shaper != before {
		t.Fatal("repeated text or another window lost its shaper")
	}
	other.textTheme("العربية")
	if !other.fonts.system || other.fonts.hangul {
		t.Fatal("system fallback should not require the Hangul subset")
	}
	other.textTheme("한글 العربية")
	if !other.fonts.hangul || !other.fonts.system {
		t.Fatal("mixed text needs both fallbacks")
	}
}

func TestEmbeddedHangul(t *testing.T) {
	faces := hangulFonts()
	for i, weight := range []font.Weight{font.Normal, font.Bold} {
		if faces[i].Font.Weight != weight || faces[i].Font.Typeface != "Danmaku Hangul" {
			t.Fatalf("unexpected Hangul face: %+v", faces[i].Font)
		}
		face := faces[i].Face.Face()
		for r := '가'; r <= '힣'; r++ {
			gid, ok := face.NominalGlyph(r)
			if !ok || gid == 0 {
				t.Fatalf("%s missing %U", weight, r)
			}
			if outline, ok := face.GlyphDataOutline(gid); !ok || len(outline.Segments) == 0 {
				t.Fatalf("%s empty glyph for %U", weight, r)
			}
		}
		// Gio keeps spaces in the preceding font run, even at a script boundary.
		if _, ok := face.NominalGlyph(' '); !ok {
			t.Fatalf("%s missing word space", weight)
		}
		for _, r := range "中Aa1" {
			if _, ok := face.NominalGlyph(r); ok {
				t.Fatalf("Hangul subset unexpectedly contains %U", r)
			}
		}
	}
}

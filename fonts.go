package main

import (
	_ "embed"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"unicode"

	"gioui.org/font"
	"gioui.org/font/opentype"
	"gioui.org/text"
	"gioui.org/widget/material"
	mmap "github.com/edsrzf/mmap-go"
	gtfont "github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"golang.org/x/sys/windows"
)

// Hangul subsets of Noto Sans KR 2.004 (Google Fonts, SIL OFL 1.1).
// Both weights retain the license and match YaHei UI line and space metrics.
//
//go:embed fonts/DanmakuHangul-Regular.woff
var hangulRegular []byte

//go:embed fonts/DanmakuHangul-Bold.woff
var hangulBold []byte

const uiFamily = "Microsoft YaHei UI"

// Each window needs its own shaping state, but can use the same underlying
// glyph tables and outline cache for both UI weights.
type sharedFont struct{ data *gtfont.Font }

func (f sharedFont) Face() *gtfont.Face { return gtfont.NewFace(f.data) }

// Resolve the two Windows UI faces without retaining an index of every
// installed font. A missing file or face falls back to Gio's system resolver.
var uiFonts = sync.OnceValue(func() []font.FontFace {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_Fonts, 0)
	if err != nil {
		return nil
	}
	var faces []font.FontFace
	for _, spec := range []struct {
		name   string
		weight font.Weight
	}{
		{"msyh.ttc", font.Normal},
		{"msyhbd.ttc", font.Bold},
	} {
		if data := mapUIFont(filepath.Join(dir, spec.name), spec.weight); data != nil {
			style := font.Font{Typeface: "Danmaku UI", Weight: spec.weight}
			faces = append(faces, font.FontFace{Font: style, Face: sharedFont{data}})
		}
	}
	return faces
})

// Successful mappings live as long as the process-wide collection. Match
// metadata rather than assuming a fixed face index inside the TTC.
func mapUIFont(path string, weight font.Weight) *gtfont.Font {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	data, err := mmap.Map(file, mmap.RDONLY, 0)
	if err != nil {
		return nil
	}
	want := opentype.FontToDescription(font.Font{Typeface: uiFamily, Weight: weight})
	want.Aspect.SetDefaults()
	loaders, err := ot.NewLoaders(ot.NewSlicedResource(data))
	if err == nil {
		for _, loader := range loaders {
			desc, _ := gtfont.Describe(loader, nil)
			if desc == want {
				if ft, err := gtfont.NewFont(loader); err == nil {
					return ft
				}
			}
		}
	}
	_ = data.Unmap()
	return nil
}

// A window only needs the system font index for glyphs outside our own
// collection. Keep that cost independent of decompressing the Hangul fonts.
type fontFallback struct {
	hangul, system bool
}

func (v *view) setFonts(f fontFallback) {
	faces := uiFonts()
	if f.hangul {
		faces = slices.Concat(faces, hangulFonts())
	}
	options := []text.ShaperOption{text.WithCollection(faces)}
	if !f.system {
		options = append(options, text.NoSystemFonts())
	}
	v.th.Shaper = text.NewShaper(options...)
	v.fonts = f
}

// Choose fonts before shaping the entire string, including mixed lyrics.
// Grow the collection at most twice per window; keep the shaper otherwise.
func (v *view) textTheme(s string) *material.Theme {
	need := v.fonts
	if need.hangul && need.system {
		return v.th
	}
	faces := uiFonts()
	for _, r := range s {
		if r < 128 {
			continue
		}
		if unicode.Is(unicode.Hangul, r) {
			need.hangul = true
		} else if !need.system {
			for _, face := range faces {
				if _, ok := face.Face.(sharedFont).data.NominalGlyph(r); !ok {
					need.system = true
					break
				}
			}
		}
	}
	if need != v.fonts {
		v.setFonts(need)
	}
	return v.th
}

// Share immutable parsed fonts, not the mutable shapers used by each window.
var hangulFonts = sync.OnceValue(func() []font.FontFace {
	var faces []font.FontFace
	for _, data := range [][]byte{hangulRegular, hangulBold} {
		face, err := opentype.Parse(data)
		if err != nil {
			panic(err)
		}
		faces = append(faces, font.FontFace{Font: face.Font(), Face: face})
	}
	return faces
})

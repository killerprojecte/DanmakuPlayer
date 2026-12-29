package main

import (
	_ "embed"
	"sync"

	"gioui.org/font"
	"gioui.org/font/opentype"
)

// Hangul subsets of Noto Sans KR 2.004 (Google Fonts, SIL OFL 1.1).
// Both weights retain the license and match YaHei UI line and space metrics.
//
//go:embed fonts/DanmakuHangul-Regular.woff
var hangulRegular []byte

//go:embed fonts/DanmakuHangul-Bold.woff
var hangulBold []byte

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

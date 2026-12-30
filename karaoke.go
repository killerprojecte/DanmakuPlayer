package main

import (
	"image"
	"math"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
	"golang.org/x/image/math/fixed"
)

// Shape the whole line, not two substrings: mixed fonts, combining marks and
// ligatures must stay in the same place as the highlight crosses them.
func (v *view) karaoke(g C, lyrics string, sp int, sung float64, p palette, align layout.Direction) {
	viewport := g.Constraints.Max
	label := material.Label(v.textTheme(lyrics), unit.Sp(sp), lyrics)
	label.Font.Weight = font.Bold
	label.MaxLines = 1
	const lineWidth = 1 << 20
	shaper := label.Shaper
	shaper.LayoutString(text.Parameters{Font: label.Font, PxPerEm: fixed.I(g.Sp(label.TextSize)), MaxWidth: lineWidth, MaxLines: 1, Locale: g.Locale}, lyrics)
	var left, edge, width float64
	for glyph, ok := shaper.NextGlyph(); ok; glyph, ok = shaper.NextGlyph() {
		if glyph.Flags&text.FlagTowardOrigin != 0 {
			align.Layout(g, func(g C) D { label.Color = p.title; return label.Layout(g) })
			return
		}
		if glyph.Runes == 0 {
			continue
		}
		width = float64(glyph.X+glyph.Advance) / 64
		fraction := min(1, max(0, sung/float64(glyph.Runes)))
		edge += (width - left) * fraction
		sung -= float64(glyph.Runes)
		left = width
	}
	// Align short lines. Pan long lines inside the same lyric slot.
	w := float64(viewport.X)
	x := (w - width) / 2
	if width > w {
		x = max(w-width, min(0, w/2-edge))
	} else if align == layout.W {
		x = 0
	} else if align == layout.E {
		x = w - width
	}
	origin := int(math.Round(x))
	split := min(viewport.X, max(0, int(math.Round(x+edge))))
	g.Constraints.Min = image.Point{}
	g.Constraints.Max.X = lineWidth
	draw := func(start, end int, c ink) {
		if start >= end {
			return
		}
		defer clip.Rect(image.Rect(start, 0, end, viewport.Y)).Push(g.Ops).Pop()
		defer op.Offset(image.Pt(origin, 0)).Push(g.Ops).Pop()
		label.Color = c
		g.Constraints.Min.Y = viewport.Y
		layout.W.Layout(g, label.Layout)
	}
	draw(0, split, p.accent)
	draw(split, viewport.X, p.title)
}

package main

import (
	"image"
	"math"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

const badgeHeight = 24

type badgeContent struct {
	text    string
	failure bool
	until   time.Time // Distinguish consecutive requests for the same missing title.
}

func (f frame) statusBadge(live, showUser bool) badgeContent {
	if n := f.Failure; live && n.Key != "" {
		label := f.t("badge_" + n.Key)
		if n.Title != "" {
			label = f.t("badgeWithTitle", label, n.Title)
		}
		return badgeContent{text: label, failure: true, until: n.Until}
	}
	if showUser && f.Current.Number != 0 {
		return badgeContent{text: f.user(f.Current.User)}
	}
	return badgeContent{}
}

// Record the shaped label once; its actual width drives both padding and alignment.
func (v *view) badgeLabel(g C, s string, sp, width, height int, c ink) (op.CallOp, int) {
	l := material.Label(v.textTheme(s), unit.Sp(sp), s)
	l.Font.Weight, l.Color = font.Bold, c
	l.MaxLines, l.WrapPolicy = 1, text.WrapGraphemes
	g.Constraints = layout.Constraints{Max: image.Pt(px(g, max(0, width)), px(g, height))}
	g.Constraints.Min.Y = g.Constraints.Max.Y
	m := op.Record(g.Ops)
	d := layout.Center.Layout(g, l.Layout)
	return m.Stop(), int(math.Ceil(float64(d.Size.X) / float64(g.Metric.PxPerDp)))
}

type badgeGraphic struct {
	call          op.CallOp
	width, height int
}

func (b badgeGraphic) draw(g C, x, y int) {
	defer op.Offset(image.Pt(px(g, x), px(g, y))).Push(g.Ops).Pop()
	b.call.Add(g.Ops)
}

func (v *view) makeBadge(g C, b badgeContent, accent ink, limit int) badgeGraphic {
	return v.sizedBadge(g, b, accent, limit, 13)
}

func (v *view) sizedBadge(g C, b badgeContent, accent ink, limit, sp int) badgeGraphic {
	height := badgeHeight - 2*(13-sp)
	iconSize, pad := sp+3, sp/2+3
	inset := iconSize + pad
	if b.text == "" || limit <= inset+pad {
		return badgeGraphic{}
	}
	icon, bg, fg := "requester", accent, accent
	bg.A = 36
	if b.failure {
		icon, bg, fg = "failure", rgb(0xb72d49), white
	}
	label, width := v.badgeLabel(g, b.text, sp, limit-inset-pad, height, fg)
	width += inset + pad
	m := op.Record(g.Ops)
	box(g, 0, 0, width, height, height/2, bg)
	v.icon(g, pad-2, (height-iconSize)/2, iconSize, fg, icon)
	off := op.Offset(image.Pt(px(g, inset), 0)).Push(g.Ops)
	label.Add(g.Ops)
	off.Pop()
	return badgeGraphic{call: m.Stop(), width: width, height: height}
}

func (v *view) statusLine(g C, f frame, k surface, live bool, x, y, width int, status string, p palette) {
	const meter, gap = 32, 10
	showUser := k == admin || f.Playing.User
	content := f.statusBadge(live, showUser)
	pose := badgePose{content: content, alpha: 1}
	if live {
		pose = v.badge.advance(g.Now, content, showUser)
		if pose.moving {
			g.Execute(op.InvalidateCmd{At: g.Now.Add(time.Second / 60)})
		}
	}
	label, labelW := v.badgeLabel(g, status, 14, width-meter, 26, p.accent)
	base := meter + labelW
	limit := width - base - gap
	badge := v.makeBadge(g, pose.content, p.accent, limit)
	if k == playing && f.Playing.Layout == typography {
		// Center the entire row, interpolating its origin as badge widths change.
		span := func(b badgeGraphic) int {
			if b.width == 0 {
				return 0
			}
			return b.width + gap
		}
		reserved := span(badge)
		if pose.moving {
			other, mix := v.badge.to, pose.progress
			if pose.content == v.badge.to {
				other, mix = v.badge.from, 1-mix
			}
			delta := span(v.makeBadge(g, other, p.accent, limit)) - reserved
			reserved += int(math.Round(float64(delta) * float64(mix)))
		}
		x += min((width-base-reserved)/2, width-base-span(badge))
	}
	if live && k == playing {
		playingBars(g, x, y+1, f, p)
	} else {
		bars(g, x, y+1, p.accent)
	}
	off := op.Offset(image.Pt(px(g, x+meter), px(g, y))).Push(g.Ops)
	label.Add(g.Ops)
	off.Pop()
	if badge.width == 0 || pose.alpha == 0 {
		return
	}
	if pose.moving {
		defer paint.PushOpacity(g.Ops, pose.alpha).Pop()
	}
	badge.draw(g, x+base+gap, y+1+pose.dy)
}

package main

import (
	"fmt"
	"strconv"
	"strings"
)

type palette struct {
	name                                         string
	start, end, title, detail, accent, secondary ink
}

// Each window owns its material theme and resolves a palette for the same frame.
type colors struct {
	paper, panel, navy, muted, subtle, purple, pale, green, red, stage ink
	broadcast                                                          [3]palette
}

var lightColors = colors{
	paper: rgb(0xf3f4fa), panel: white, navy: navy, muted: rgb(0x656981), subtle: rgb(0xdfe0ee), purple: purple, pale: rgb(0xeeeaff), green: rgb(0x127956), red: rgb(0xc13b50), stage: rgb(0xe3e4f0),
	broadcast: [3]palette{
		{"midnight", rgb(0xfdfcff), rgb(0xece9ff), navy, rgb(0x5a5975), purple, rgb(0x5144af)},
		{"ocean", rgb(0xf1fffe), rgb(0xd5eff7), rgb(0x123f52), rgb(0x416274), rgb(0x02655b), rgb(0x166386)},
		{"rose", rgb(0xfff9f7), rgb(0xffe3eb), rgb(0x512139), rgb(0x815669), rgb(0xa2295d), rgb(0x983d46)},
	},
}
var darkColors = colors{
	paper: rgb(0x14151f), panel: rgb(0x222333), navy: rgb(0xf7f6ff), muted: rgb(0xb4b6ce), subtle: rgb(0x44465d), purple: rgb(0xbbaeff), pale: rgb(0x373259), green: mint, red: rgb(0xff94a2), stage: rgb(0x323449),
	broadcast: [3]palette{
		{"midnight", rgb(0x302b57), rgb(0x191a31), white, soft, mint, lavender},
		{"ocean", rgb(0x123f52), rgb(0x0b2435), white, rgb(0xb7dbe1), rgb(0x7ef5dc), rgb(0x8bdafa)},
		{"rose", rgb(0x512639), rgb(0x2a192a), white, rgb(0xf4cad7), rgb(0xffa9c9), rgb(0xffc1ad)},
	},
}

func (v *view) applyTheme(dark bool) {
	v.colors = &lightColors
	if dark {
		v.colors = &darkColors
	}
	v.th.Fg = v.navy
	v.th.Bg = v.panel
	v.th.ContrastBg = v.purple
	v.th.ContrastFg = v.panel
}
func (s settings) darkMode(systemDark bool) bool {
	return s.Appearance == "dark" || (s.Appearance != "light" && systemDark)
}

const presetCount = len(lightColors.broadcast)

type customPalette struct {
	Name        string
	Light, Dark [6]string
}

func hexColor(c ink) string { return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B) }

func parseColor(text string) (ink, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(text), "#")
	if len(s) != 6 {
		return ink{}, false
	}
	n, err := strconv.ParseUint(s, 16, 24)
	return rgb(uint32(n)), err == nil
}

func (p palette) values() [6]string {
	return [6]string{hexColor(p.start), hexColor(p.end), hexColor(p.title), hexColor(p.detail), hexColor(p.accent), hexColor(p.secondary)}
}

func (p *customPalette) values(dark bool) *[6]string {
	if dark {
		return &p.Dark
	}
	return &p.Light
}

func (f frame) palette(index int) palette {
	if index < presetCount {
		if f.dark {
			return darkColors.broadcast[index]
		}
		return lightColors.broadcast[index]
	}
	slot := &f.Custom[index-presetCount]
	var p palette
	values := slot.values(f.dark)
	for i, dest := range []*ink{&p.start, &p.end, &p.title, &p.detail, &p.accent, &p.secondary} {
		*dest, _ = parseColor(values[i])
	}
	return p
}

func (cfg *settings) normalizeStyles() {
	cfg.Playing.normalize()
	for i, p := range cfg.Custom {
		for _, set := range [2][6]string{p.Light, p.Dark} {
			for _, text := range set {
				if _, ok := parseColor(text); !ok {
					cfg.Custom[i] = customPalette{}
					break
				}
			}
		}
	}
	for _, theme := range []*int{&cfg.List.Theme, &cfg.Playing.Theme} {
		if *theme < 0 || *theme >= presetCount+len(cfg.Custom) || (*theme >= presetCount && cfg.Custom[*theme-presetCount] == (customPalette{})) {
			*theme = 0
		}
	}
}

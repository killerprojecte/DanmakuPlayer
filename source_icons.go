package main

import (
	"bytes"
	"embed"
	"image"
	_ "image/png"
	"sync"

	"danmakuplayer/internal/music"
	"gioui.org/op/paint"
)

//go:embed assets/icons/*.png
var sourceIconFS embed.FS

var (
	sourceIconsOnce sync.Once
	sourceIconsMap  map[string]paint.ImageOp
)

func sourceIconOp(id string) (paint.ImageOp, bool) {
	sourceIconsOnce.Do(func() {
		sourceIconsMap = make(map[string]paint.ImageOp, 2)
		for srcID, name := range map[string]string{
			music.SourceIDQQ:      "assets/icons/qq.png",
			music.SourceIDNetease: "assets/icons/netease.png",
		} {
			raw, err := sourceIconFS.ReadFile(name)
			if err != nil {
				continue
			}
			img, _, err := image.Decode(bytes.NewReader(raw))
			if err != nil {
				continue
			}
			op := paint.NewImageOp(img)
			op.Filter = paint.FilterLinear
			sourceIconsMap[srcID] = op
		}
	})
	op, ok := sourceIconsMap[id]
	return op, ok
}

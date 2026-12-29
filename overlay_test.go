package main

import (
	"testing"
	"time"
)

func TestPager(t *testing.T) {
	var p pager
	now := time.Now()
	for _, first := range []int{0, 3, 6, 3, 0} {
		from, to, pages := p.page(now, defaultStyle().capacity(276), 8, 4)
		if from != first || to != min(first+3, 8) || pages != 3 {
			t.Fatal(from, to, pages)
		}
		now = now.Add(4 * time.Second)
	}
	if from, to, pages := p.page(now, defaultStyle().capacity(600), 8, 4); from != 0 || to != 8 || pages != 1 {
		t.Fatal("resize", from, to, pages)
	}
}

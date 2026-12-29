package player

import (
	"testing"
	"time"
)

func TestKaraokeClock(t *testing.T) {
	lines := parseLRC("[offset:+50]\n[00:01.00][00:06.00]<00:01.20>봄<00:01.40>天<00:02.40>\n[00:03.00]夜空별빛\n[00:05.00]\n[00:08.00]最后")
	timeLyrics(lines, 9*time.Second)
	for _, tc := range []struct {
		ms   int
		want string
		sung float64
	}{
		{900, "", 0}, {950, "봄天", 0}, {1150, "봄天", 0}, {1250, "봄天", 0.5}, {1350, "봄天", 1}, {1850, "봄天", 1.5}, {2450, "봄天", 2},
		{2950, "夜空별빛", 0}, {3950, "夜空별빛", 2}, {4950, "", 0}, {6250, "봄天", 0.5}, {8475, "最后", 1},
	} {
		d := time.Duration(tc.ms) * time.Millisecond
		l := lyricAt(lines, d)
		state := State{LyricTiming: l.points, Elapsed: d}
		if l.text != tc.want || state.SungRunes() != tc.sung {
			t.Errorf("%d ms: %q %.3f", tc.ms, l.text, state.SungRunes())
		}
	}
}

func TestKaraokeFallback(t *testing.T) {
	lines := parseLRC("[00:00]星<00:02>光<00:01>\n[00:03]끝")
	timeLyrics(lines, 0)
	if lines[0].text != "星光" || len(lines[0].points) != 2 || len(lines[1].points) != 0 {
		t.Fatal(lines)
	}
}

func TestEnhancedQRCWordsAndPauses(t *testing.T) {
	lines := parseLRC("[00:02.000]<00:02.000>微<00:02.250>笑<00:02.500> 小<00:02.700>(旧)<00:03.000>\n[00:03.500]<00:03.500>你<00:04.000><00:04.500>好<00:05.000>")
	timeLyrics(lines, 6*time.Second)
	for _, tc := range []struct {
		ms   int
		want string
		sung float64
	}{
		{2125, "微笑 小(旧)", 0.5},
		{2600, "微笑 小(旧)", 3.0}, // merged zero-duration space + "小"
		{3750, "你好", 0.5},
		{4250, "你好", 1.0}, // holds during inter-word pause
		{4750, "你好", 1.5},
	} {
		d := time.Duration(tc.ms) * time.Millisecond
		l := lyricAt(lines, d)
		state := State{LyricTiming: l.points, Elapsed: d}
		if l.text != tc.want || state.SungRunes() != tc.sung {
			t.Errorf("%d ms: got %q %.3f, want %q %.3f", tc.ms, l.text, state.SungRunes(), tc.want, tc.sung)
		}
	}
}

package player

import (
	"cmp"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// LyricPoint marks the number of sung runes at a position on the audio clock.
// Only the active line's immutable points are sent to the playback window.
type LyricPoint struct {
	At    time.Duration
	Runes int
}

type line struct {
	at     time.Duration
	text   string
	points []LyricPoint
}

const clockPattern = `(\d{1,5}):(\d{1,2})(?:[.:](\d+))?`

var stamp = regexp.MustCompile(`\[` + clockPattern + `\]`)
var wordStamp = regexp.MustCompile(`<` + clockPattern + `>`)
var offset = regexp.MustCompile(`(?i)\[offset:([+-]?\d+)\]`)

func timestamp(m []string) time.Duration {
	mins, _ := strconv.Atoi(m[1])
	secs, _ := strconv.Atoi(m[2])
	ms, _ := strconv.Atoi((m[3] + "000")[:3])
	return time.Duration((mins*60+secs)*1000+ms) * time.Millisecond
}

// Enhanced LRC uses absolute <mm:ss.xx> boundaries. Keep the original spaces
// between words and express times relative to the first occurrence of the row.
func splitWords(raw string, base time.Duration) (string, []LyricPoint) {
	var text strings.Builder
	var points []LyricPoint
	pos, count := 0, 0
	for _, span := range wordStamp.FindAllStringIndex(raw, -1) {
		part := raw[pos:span[0]]
		text.WriteString(part)
		count += utf8.RuneCountInString(part)
		at := timestamp(wordStamp.FindStringSubmatch(raw[span[0]:span[1]])) - base
		points = append(points, LyricPoint{at, count})
		pos = span[1]
	}
	text.WriteString(raw[pos:])
	return text.String(), points
}

func parseLRC(raw string) []line {
	var result []line
	var adjust time.Duration
	if m := offset.FindStringSubmatch(raw); m != nil {
		ms, _ := strconv.ParseInt(m[1], 10, 32)
		adjust = time.Duration(ms) * time.Millisecond
	}
	for _, row := range strings.Split(raw, "\n") {
		tags := stamp.FindAllStringSubmatch(row, -1)
		if len(tags) == 0 {
			continue
		}
		text, words := splitWords(strings.TrimSpace(stamp.ReplaceAllString(row, "")), timestamp(tags[0]))
		for _, tag := range tags {
			at := timestamp(tag) - adjust
			l := line{at: at, text: text}
			for _, word := range words {
				word.At += at
				if word.At < at || len(l.points) > 0 && word.At <= l.points[len(l.points)-1].At {
					l.points = nil
					break
				}
				l.points = append(l.points, word)
			}
			result = append(result, l)
		}
	}
	slices.SortStableFunc(result, func(a, b line) int { return cmp.Compare(a.at, b.at) })
	return result
}

// Line-only LRC has no syllable timing. Interpolate to the next timestamp,
// capping long instrumental gaps rather than stretching one word across them.
func timeLyrics(lines []line, duration time.Duration) {
	for i := range lines {
		l := &lines[i]
		n := utf8.RuneCountInString(l.text)
		if n == 0 {
			l.points = nil
			continue
		}
		end := duration
		if i+1 < len(lines) {
			end = lines[i+1].at
		}
		if len(l.points) > 0 && end > l.at && l.points[len(l.points)-1].At > end {
			l.points = nil
		}
		if len(l.points) == 0 || l.points[0].Runes > 0 {
			l.points = append([]LyricPoint{{At: l.at}}, l.points...)
		}
		last := l.points[len(l.points)-1]
		if last.Runes < n && end > last.At {
			capDuration := max(1500*time.Millisecond, time.Duration(n-last.Runes)*700*time.Millisecond)
			l.points = append(l.points, LyricPoint{min(end, last.At+capDuration), n})
		}
		if len(l.points) < 2 {
			l.points = nil
		}
	}
}

func lyricAt(lines []line, elapsed time.Duration) line {
	i := sort.Search(len(lines), func(i int) bool { return lines[i].at > elapsed })
	if i == 0 {
		return line{}
	}
	return lines[i-1]
}

// SungRunes includes the fractional progress within the current syllable.
func (s State) SungRunes() float64 {
	points := s.LyricTiming
	i := sort.Search(len(points), func(i int) bool { return points[i].At > s.Elapsed })
	if i == 0 {
		return 0
	}
	prev := points[i-1]
	if i == len(points) {
		return float64(prev.Runes)
	}
	next := points[i]
	return float64(prev.Runes) + float64(next.Runes-prev.Runes)*float64(s.Elapsed-prev.At)/float64(next.At-prev.At)
}

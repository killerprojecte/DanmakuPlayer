package music

import (
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
)

var (
	qrcContentRe = regexp.MustCompile(`(?s)<Lyric_1[^>]*LyricContent="(.*?)"\s*/>`)
	qrcLineRe    = regexp.MustCompile(`^\[(\d+),(\d+)\](.*)$`)
	qrcWordRe    = regexp.MustCompile(`(.*?)\((\d+),(\d+)\)`)
	qrcTagRe     = regexp.MustCompile(`^\[(?i:offset|ti|ar|al|by):([^\]]*)\]$`)
)

type qrcWord struct {
	text  string
	start int
	end   int
}

// qrcToEnhancedLRC converts decrypted QRC XML or body text into enhanced LRC
// (<mm:ss.xxx>) with millisecond precision so player.parseLRC keeps syllable
// timing. Returns ok=false when no valid word-timed line is found.
func qrcToEnhancedLRC(raw string) (string, bool) {
	if m := qrcContentRe.FindStringSubmatch(raw); m != nil {
		raw = html.UnescapeString(m[1])
	}
	var out []string
	hasWordTiming := false
	for _, rawLine := range strings.Split(raw, "\n") {
		row := strings.TrimSpace(rawLine)
		if row == "" {
			continue
		}
		if qrcTagRe.MatchString(row) {
			out = append(out, row)
			continue
		}
		lm := qrcLineRe.FindStringSubmatch(row)
		if lm == nil {
			continue
		}
		lineStart, _ := strconv.Atoi(lm[1])
		body := lm[3]
		if converted, ok := convertQRCLine(lineStart, body); ok {
			hasWordTiming = true
			out = append(out, converted)
		} else if plain := stripQRCWords(body); plain != "" {
			out = append(out, "["+formatQRCClock(lineStart)+"]"+plain)
		}
	}
	if !hasWordTiming {
		return "", false
	}
	return strings.Join(out, "\n"), true
}

func convertQRCLine(lineStart int, body string) (string, bool) {
	matches := qrcWordRe.FindAllStringSubmatchIndex(body, -1)
	if len(matches) == 0 {
		return "", false
	}
	words := make([]qrcWord, 0, len(matches))
	lastEnd := 0
	for _, m := range matches {
		text := body[m[2]:m[3]]
		start, _ := strconv.Atoi(body[m[4]:m[5]])
		dur, _ := strconv.Atoi(body[m[6]:m[7]])
		if dur < 0 {
			dur = 0
		}
		words = append(words, qrcWord{text: text, start: start, end: start + dur})
		lastEnd = m[1]
	}
	if lastEnd < len(body) {
		if tail := body[lastEnd:]; strings.TrimSpace(tail) != "" {
			last := words[len(words)-1]
			words = append(words, qrcWord{text: tail, start: last.end, end: last.end})
		}
	}
	// Drop leading and trailing pure-whitespace words so rune offsets match
	// player.parseLRC after strings.TrimSpace.
	for len(words) > 0 && strings.TrimSpace(words[0].text) == "" {
		words = words[1:]
	}
	for len(words) > 0 && strings.TrimSpace(words[len(words)-1].text) == "" {
		words = words[:len(words)-1]
	}
	if len(words) == 0 {
		return "", false
	}
	// Trim edge spaces within the boundary words themselves.
	words[0].text = strings.TrimLeft(words[0].text, " \t\r")
	words[len(words)-1].text = strings.TrimRight(words[len(words)-1].text, " \t\r")

	if words[0].start < lineStart {
		lineStart = words[0].start
	}
	// Ensure word starts are non-decreasing; otherwise let the caller fall back.
	prevStart := lineStart
	for _, w := range words {
		if w.start < prevStart {
			return "", false
		}
		prevStart = w.start
	}

	var b strings.Builder
	b.WriteByte('[')
	b.WriteString(formatQRCClock(lineStart))
	b.WriteByte(']')

	lastAt := -1
	wrote := false
	for i, w := range words {
		if w.text == "" {
			continue
		}
		if w.start > lastAt {
			b.WriteByte('<')
			b.WriteString(formatQRCClock(w.start))
			b.WriteByte('>')
			lastAt = w.start
			wrote = true
		}
		b.WriteString(w.text)
		// Preserve inter-word pauses and the final syllable end time.
		isLast := i == len(words)-1
		if (isLast || words[i+1].start > w.end) && w.end > lastAt {
			b.WriteByte('<')
			b.WriteString(formatQRCClock(w.end))
			b.WriteByte('>')
			lastAt = w.end
		}
	}
	if !wrote {
		return "", false
	}
	return b.String(), true
}

func stripQRCWords(body string) string {
	return strings.TrimSpace(qrcWordRe.ReplaceAllString(body, "$1"))
}

func formatQRCClock(ms int) string {
	if ms < 0 {
		ms = 0
	}
	mins := ms / 60000
	secs := (ms % 60000) / 1000
	rem := ms % 1000
	return fmt.Sprintf("%02d:%02d.%03d", mins, secs, rem)
}

package music

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

func halfWidth(r rune) rune {
	if r >= '！' && r <= '～' {
		return r - ('！' - '!')
	}
	return r
}

func separator(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsPunct(r) && !strings.ContainsRune("%#&@", r)
}

// Normalize only for comparison: keep the original spelling for display and lookup.
func matchKey(s string) string {
	return strings.Map(func(r rune) rune {
		r = halfWidth(r)
		if separator(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

var annotation = regexp.MustCompile(`[(【\[（［]([^()【】\[\]（）［］]+)[)】\]）］]`)

// Only interpret a whole qualifier as a version. A named concert, a singer
// or an actual part of the song title must still match the words supplied.
func versionTag(tag string) string {
	switch tag {
	case "live", "live版", "现场", "现场版", "演唱会", "演唱会版":
		return "live"
	case "伴奏", "纯音乐", "翻唱", "remix", "dj":
		return tag
	case "伴奏版", "纯音乐版", "翻唱版", "remix版", "dj版":
		return strings.TrimSuffix(tag, "版")
	case "原版", "旧版", "新版", "钢琴版", "吉他版", "合唱版", "国语版", "粤语版":
		return tag
	}
	return ""
}

func splitVersion(s string) (string, string) {
	for _, m := range annotation.FindAllStringSubmatchIndex(s, -1) {
		if tag := versionTag(matchKey(s[m[2]:m[3]])); tag != "" {
			base := strings.TrimSpace(s[:m[0]] + " " + s[m[1]:])
			if matchKey(base) != "" {
				return base, tag
			}
		}
	}
	words := strings.Fields(s)
	if len(words) > 1 {
		if tag := versionTag(matchKey(words[len(words)-1])); tag != "" {
			return strings.Join(words[:len(words)-1], " "), tag
		}
	}
	return s, ""
}

func songVersion(s Song) string {
	detail := strings.TrimPrefix(matchKey(s.Extra["displayTitle"]), matchKey(s.Title))
	if detail == "" {
		_, tag := splitVersion(s.Title)
		return tag
	}
	if tag := versionTag(detail); tag != "" {
		return tag
	}
	for _, tag := range []string{"伴奏", "纯音乐", "翻唱", "remix", "dj"} {
		if strings.Contains(detail, tag) {
			return tag
		}
	}
	if strings.HasPrefix(detail, "live") || strings.Contains(detail, "现场") || strings.Contains(detail, "演唱会") {
		return "live"
	}
	if strings.HasSuffix(detail, "版") || strings.HasSuffix(detail, "version") {
		return detail
	}
	return ""
}

type matchLevel int

const (
	noMatch matchLevel = iota
	wrongSinger
	titleFragment
	exactTitle
	exactDetail
	groupMember
	singerAlias
	exactSinger
)

// Try literal titles as well as QQ's separated name, title and subtitle.
// In particular, a subtitle is not a license to discard arbitrary qualifiers.
func relevance(query string, s Song) matchLevel {
	title := matchKey(s.Title)
	if title == "" {
		return noMatch
	}
	key := matchKey(query)
	level := titleMatch(key, title, s.Artist)
	if display := matchKey(s.Extra["displayTitle"]); display != "" && display != title {
		level = max(level, detailMatch(key, display, s.Artist))
	}
	for _, sub := range strings.Split(s.Extra["subtitle"], "|") {
		if suffix := matchKey(sub); suffix != "" {
			level = max(level, detailMatch(key, title+suffix, s.Artist))
		}
		// QQ often includes the film name in e.g. 《后会无期》电影主题曲.
		if _, rest, ok := strings.Cut(sub, "《"); ok {
			if film, _, ok := strings.Cut(rest, "》"); ok && film != "" {
				level = max(level, detailMatch(key, title+matchKey(film), s.Artist))
			}
		}
	}
	base, version := splitVersion(query)
	if version == "" {
		// Keep prefix requests for plain titles, not for incomplete artist or
		// version matches such as “稻香（周深）” against a longer upload title.
		if level == noMatch && utf8.RuneCountInString(key) >= 2 && strings.HasPrefix(title, key) && strings.IndexFunc(query, separator) < 0 {
			return titleFragment
		}
		return level
	}
	actual := songVersion(s)
	if version != actual && !(version == "原版" && actual == "") {
		return noMatch
	}
	baseTitle, _ := splitVersion(s.Title)
	return max(level, detailMatch(matchKey(base), matchKey(baseTitle), s.Artist))
}

func detailMatch(key, title, singer string) matchLevel {
	if level := titleMatch(key, title, singer); level != exactTitle {
		return level
	}
	return exactDetail
}

// A title and a credited singer together beat a user upload whose title
// happens to contain both names. Don't split English titles at each space.
func titleMatch(key, title, credit string) matchLevel {
	if title == "" {
		return noMatch
	}
	if key == title {
		return exactTitle
	}
	var artist string
	switch {
	case strings.HasPrefix(key, title):
		artist = strings.TrimPrefix(key, title)
	case strings.HasSuffix(key, title):
		artist = strings.TrimSuffix(key, title)
	default:
		return noMatch
	}
	if matchKey(credit) == artist {
		return exactSinger
	}
	for _, name := range strings.Split(credit, "、") {
		singer := matchKey(name)
		if singer == artist {
			return groupMember
		}
		// Bilingual credits such as G.E.M.邓紫棋.
		if utf8.RuneCountInString(artist) >= 2 && (strings.HasPrefix(singer, artist) || strings.HasSuffix(singer, artist)) && bilingualCredit(singer, artist) {
			if strings.Contains(credit, "、") {
				return groupMember
			}
			return singerAlias
		}
	}
	return wrongSinger
}

func bilingualCredit(name, artist string) bool {
	rest := strings.TrimPrefix(name, artist)
	if rest == name {
		rest = strings.TrimSuffix(name, artist)
	}
	hasHan := func(s string) bool {
		return strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0
	}
	return hasHan(rest) != hasHan(artist)
}

func isGuestPlayable(s Song) bool {
	return s.Extra["playable"] == "1" || s.Extra["mp3"] != ""
}

func rankSongs(query string, songs []Song, guest bool) {
	rankSongsWithOrder(query, songs, guest, nil)
}

func rankSongsWithOrder(query string, songs []Song, guest bool, order []string) {
	rankIndex := make(map[string]int, len(order))
	for i, id := range order {
		rankIndex[id] = i
	}
	sourceRank := func(id string) int {
		if idx, ok := rankIndex[id]; ok {
			return idx
		}
		return len(order)
	}
	// With a named singer, prefer the requested recording over a free remix.
	// For title-only requests, guest playback can use another playable rendition.
	priority := func(s Song, level matchLevel) int {
		if level == noMatch || level == titleFragment {
			return 0
		}
		score := 0
		// Keep source order between studio releases, including an older
		// recording that the catalog lists ahead of other singers' renditions.
		switch songVersion(s) {
		case "", "原版", "旧版", "新版":
			score = 2
		}
		if guest && isGuestPlayable(s) {
			if level <= exactDetail {
				score += 3
			} else {
				score++
			}
		}
		return score
	}
	slices.SortStableFunc(songs, func(a, b Song) int {
		la, lb := relevance(query, a), relevance(query, b)
		if c := cmp.Compare(lb, la); c != 0 {
			return c
		}
		if c := cmp.Compare(priority(b, lb), priority(a, la)); c != 0 {
			return c
		}
		if len(order) > 0 {
			return cmp.Compare(sourceRank(a.Source), sourceRank(b.Source))
		}
		return 0
	})
}

// Search can return suggestions; automatic playback must stay on the selected
// title and must not silently switch singers when an artist was specified.
func PlaybackMatches(query string, songs []Song) []Song {
	var best matchLevel
	var title string
	var matches []Song
	for _, s := range songs {
		level := relevance(query, s)
		if level <= wrongSinger || level < best {
			continue
		}
		if level > best {
			best = level
			title = matchKey(s.Title)
			matches = matches[:0]
		}
		if matchKey(s.Title) == title && (level <= exactDetail || len(matches) == 0 || songVersion(matches[0]) == songVersion(s)) {
			matches = append(matches, s)
		}
	}
	return matches
}

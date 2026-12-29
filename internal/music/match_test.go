package music

import (
	"os"
	"strings"
	"testing"
)

func TestPlaybackMatches(t *testing.T) {
	song := func(title, artist string) Song {
		return Song{Title: title, Artist: artist, Extra: map[string]string{"mp3": "M500"}}
	}
	original := song("稻香", "周杰伦")
	original.Extra = map[string]string{"accountMP3": "M500"}
	live := song("稻香", "周杰伦、林俊杰")
	live.Extra["displayTitle"] = "稻香 (2020公益云演唱会)"
	cover := song("稻香", "其他歌手")
	for _, tc := range []struct {
		query string
		guest bool
		want  string
	}{
		{"稻香 - 周杰伦", true, "周杰伦"}, {"周杰伦 稻香", true, "周杰伦"}, {"稻香", true, "其他歌手"}, {"稻香", false, "周杰伦"}, {"稻香 Live", true, "周杰伦、林俊杰"}, {"稻香（现场版）", true, "周杰伦、林俊杰"}, {"稻香 周深", true, ""}, {"稻香 伴奏", true, ""}, {"没有这首歌", false, ""},
	} {
		candidates := []Song{song("稻香的故事", "主播"), song("稻香-周杰伦", "分享电台"), live, original, cover}
		rankSongs(tc.query, candidates, tc.guest)
		matches := PlaybackMatches(tc.query, candidates)
		if tc.want == "" {
			if len(matches) != 0 {
				t.Errorf("%s: unexpected %v", tc.query, matches)
			}
			continue
		}
		if len(matches) == 0 || matches[0].Artist != tc.want || candidates[0].Artist != tc.want {
			t.Errorf("%s: %v", tc.query, matches)
		}
		if tc.query != "稻香" && len(matches) != 1 {
			t.Errorf("%s: unexpected fallback %v", tc.query, matches)
		}
	}
	for query, s := range map[string]Song{"shape OF you Ed Sheeran": song("Shape of You", "Ed Sheeran"), "光年之外 邓紫棋": song("光年之外", "G.E.M.邓紫棋"), "《夜曲》": song("夜曲", "周杰伦"), "100%": song("100%", "甲")} {
		if len(PlaybackMatches(query, []Song{s})) != 1 {
			t.Error(query)
		}
	}
}

func TestAnnotatedPlaybackMatches(t *testing.T) {
	songs := []Song{
		{Title: "稻香", Artist: "其他歌手", Extra: map[string]string{"displayTitle": "稻香 (Live)"}},
		{Title: "稻香", Artist: "周杰伦"},
		{Title: "稻香", Artist: "周杰伦、林俊杰", Extra: map[string]string{"displayTitle": "稻香 (2020公益云演唱会)"}},
		{Title: "稻香", Artist: "周杰伦", Extra: map[string]string{"displayTitle": "稻香 (某某 Remix版)"}},
		{Title: "稻香旧版", Artist: "分享电台"},
		{Title: "平凡之路", Artist: "朴树", Extra: map[string]string{"subtitle": "《后会无期》电影主题曲|电影插曲"}},
		{Title: "平凡之路", Artist: "沈腾", Extra: map[string]string{"subtitle": "《飞驰人生》电影特别版"}},
		{Title: "爱，很简单", Artist: "陶喆"},
		{Title: "I (Just) Died", Artist: "甲"},
		{Title: "爱", Artist: "甲"},
	}
	for _, tc := range []struct{ query, artist, version string }{
		{"《稻香》（周杰伦）", "周杰伦", ""},
		{"稻香（Ｌｉｖｅ）- 周杰伦", "周杰伦、林俊杰", "live"},
		{"周杰伦 稻香【现场版】", "周杰伦、林俊杰", "live"},
		{"稻香（周杰伦）（Live）", "周杰伦、林俊杰", "live"},
		{"稻香（2020公益云演唱会）", "周杰伦、林俊杰", "live"},
		{"稻香（某某 Remix 版）周杰伦", "周杰伦", "remix"},
		{"稻香（周深）", "", ""},
		{"稻香（Live）周深", "", ""},
		{"稻香（2021公益云演唱会）", "", ""},
		{"稻香（旧版）", "", ""},
		{"稻香（钢琴版）", "", ""},
		{"平凡之路（《后会无期》电影主题曲）", "朴树", ""},
		{"平凡之路（后会无期）", "朴树", ""},
		{"平凡之路（后会无期）沈腾", "", ""},
		{"爱（很简单）", "陶喆", ""},
		{"Ｉ（Ｊｕｓｔ）Ｄｉｅｄ！", "甲", ""},
	} {
		rankSongs(tc.query, songs, true)
		matches := PlaybackMatches(tc.query, songs)
		if tc.artist == "" && len(matches) == 0 {
			continue
		}
		if len(matches) != 1 || matches[0].Artist != tc.artist || songVersion(matches[0]) != tc.version {
			t.Errorf("%s: %v", tc.query, matches)
		}
	}
}

func TestQQStudioEditionsKeepSuggestionRank(t *testing.T) {
	songs := []Song{
		{Title: "起风了", Artist: "甲", Extra: map[string]string{"displayTitle": "起风了 (旧版)"}},
		{Title: "起风了", Artist: "乙"},
	}
	rankSongs("起风了", songs, false)
	if songs[0].Artist != "甲" {
		t.Error("未指定版本时应保留 QQ 对录音室版本的排序")
	}
}

func TestQQSearchExamples(t *testing.T) {
	if os.Getenv("QQ_LIVE_TEST") != "1" {
		t.Skip("实时验证需访问 QQ 音乐")
	}
	q := NewQQ()
	for _, tc := range []struct{ query, title, singer, version string }{
		{"稻香 - 周杰伦", "稻香", "周杰伦", ""},
		{"周杰伦 晴天", "晴天", "周杰伦", ""},
		{"起风了 周深", "起风了", "周深", ""},
		{"光年之外 邓紫棋", "光年之外", "邓紫棋", ""},
		{"Shape of You Ed Sheeran", "Shape of You", "Ed Sheeran", ""},
		{"稻香 周杰伦 Live", "稻香", "周杰伦", "live"},
		{"起风了（周深）", "起风了", "周深", ""},
		{"稻香（Live）", "稻香", "周杰伦", "live"},
		{"泡沫（Live）邓紫棋", "泡沫", "邓紫棋", "live"},
		{"起风了（旧版）", "起风了", "买辣椒也用券", "旧版"},
		{"平凡之路（《后会无期》电影主题曲）", "平凡之路", "朴树", ""},
		{"爱（很简单）陶喆", "爱，很简单", "陶喆", ""},
	} {
		songs, err := q.Search(t.Context(), tc.query)
		if err != nil {
			t.Error(tc.query, err)
			continue
		}
		matches := PlaybackMatches(tc.query, songs)
		if len(matches) == 0 || !strings.EqualFold(matches[0].Title, tc.title) || !strings.Contains(matches[0].Artist, tc.singer) {
			t.Errorf("%s: %d candidates, %d matches", tc.query, len(songs), len(matches))
			continue
		}
		if songVersion(matches[0]) != tc.version {
			t.Error("unexpected version", tc.query)
		}
		t.Log(tc.query, "=>", matches[0].Title, matches[0].Artist, songVersion(matches[0]))
	}
}

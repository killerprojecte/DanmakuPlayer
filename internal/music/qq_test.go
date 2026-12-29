package music

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

type qqTransport func(*http.Request) (*http.Response, error)

func (f qqTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func qqResponse(content string) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(content))}, nil
}

func TestQQSearch(t *testing.T) {
	q := &qqSource{client: &http.Client{Transport: qqTransport(func(req *http.Request) (*http.Response, error) {
		switch req.Method {
		case http.MethodGet:
			if req.URL.Query().Get("key") != "歌名 & 歌手" {
				t.Fatal("搜索关键词不完整")
			}
			return qqResponse(`{"data":{"song":{"itemlist":[{"mid":"vip"},{"mid":"other"},{"mid":"free"}]}}}`)
		case http.MethodPost:
			return qqResponse(`{"req":{"data":{"tracks":[
				{"mid":"vip","name":"歌名","title":"歌名 (旧版)","pay":{"pay_play":1},"file":{"size_128mp3":7}},
				{"mid":"other","name":"其他歌曲","pay":{"pay_play":0},"file":{"size_128mp3":7}},
				{"mid":"free","name":"歌名","title":"歌名 (现场)","singer":[{"name":"甲"},{"name":"乙"}],"interval":123,
				 "album":{"mid":"album"},"pay":{"pay_play":0},"file":{"size_128mp3":8,"size_320mp3":20}}
			]}}}`)
		}
		return nil, errors.New("unexpected request")
	})}}
	songs, err := q.Search(t.Context(), " 歌名 & 歌手 ")
	if err != nil || len(songs) != 3 {
		t.Fatalf("Search: %v, %v", songs, err)
	}
	s := songs[0]
	if s.Source != q.ID() || s.ID != "free" || s.Artist != "甲、乙" || s.Duration != 123 || s.Cover == "" || s.Extra["mp3"] != "M500" {
		t.Fatalf("同名免费版信息有误: %+v", s)
	}
	if songs[1].ID != "vip" || songs[1].Extra["mp3"] != "" {
		t.Fatal("付费歌曲不应获取播放地址")
	}
}

func TestQQSearchRetriesUnrelatedSuggestionsAndKeepsRank(t *testing.T) {
	var terms []string
	q := &qqSource{client: &http.Client{Transport: qqTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet {
			key := req.URL.Query().Get("key")
			terms = append(terms, key)
			switch key {
			case "平凡之路（后会无期）":
				return qqResponse(`{"data":{"song":{"itemlist":[{"mid":"other"}]}}}`)
			case "平凡之路 后会无期":
				return qqResponse(`{"data":{"song":{"itemlist":[{"mid":"other"}]}}}`)
			case "平凡之路":
				return qqResponse(`{"data":{"song":{"itemlist":[{"mid":"first"},{"mid":"first"},{"mid":"second"}]}}}`)
			default:
				t.Fatal("非预期关键词", key)
			}
		}
		return qqResponse(`{"req":{"data":{"tracks":[
			{"mid":"second","name":"平凡之路","subtitle":"《后会无期》电影主题曲"},
			{"mid":"other","name":"平凡之路","subtitle":"《飞驰人生》电影特别版"},
			{"mid":"first","name":"平凡之路","subtitle":"《后会无期》电影主题曲"}
		]}}}`)
	})}}
	query := "平凡之路（后会无期）"
	songs, err := q.Search(t.Context(), query)
	if err != nil || len(songs) != 3 || strings.Join(terms, "|") != "平凡之路（后会无期）|平凡之路 后会无期|平凡之路" {
		t.Fatalf("Search: %v, %v, %v", terms, songs, err)
	}
	matches := PlaybackMatches(query, songs)
	if len(matches) != 2 || matches[0].ID != "first" || matches[1].ID != "second" {
		t.Fatalf("联想顺序或副标题不正确: %v", matches)
	}
}

func TestQQRejectInvalidStream(t *testing.T) {
	for _, path := range []string{"", "M500song.m4a", "M500song.mp3?test=1"} {
		t.Run(path, func(t *testing.T) {
			q := &qqSource{client: &http.Client{Transport: qqTransport(func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodPost {
					return qqResponse(fmt.Sprintf(`{"req":{"data":{"midurlinfo":[{"result":0,"purl":%q}]}}}`, path))
				}
				if !strings.HasSuffix(req.URL.Path, ".mp3") || req.Header.Get("Range") == "" {
					t.Fatal("只允许小范围验证 MP3")
				}
				return qqResponse("<html>不可播放</html>")
			})}}
			song := Song{Source: "qq", ID: "song", Extra: map[string]string{"mp3": "M500"}}
			if stream, err := q.Stream(t.Context(), song); err == nil || stream != "" {
				t.Fatal("无效音频被判定为可播放")
			}
		})
	}
}

func TestQQCancellation(t *testing.T) {
	q := NewQQ()
	song := Song{Source: "qq", ID: "song", Extra: map[string]string{"mp3": "M500"}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, searchErr := q.Search(ctx, "歌曲")
	_, lyricsErr := q.Lyrics(ctx, song)
	_, streamErr := q.Stream(ctx, song)
	for _, err := range []error{searchErr, lyricsErr, streamErr} {
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("取消请求后出错：%v", err)
		}
	}
}

// QQ_LIVE_TEST=1 go test -v ./internal/music -run TestQQLive -count=1
func TestQQLive(t *testing.T) {
	if os.Getenv("QQ_LIVE_TEST") != "1" {
		t.Skip("实时验证需访问 QQ 音乐")
	}
	q := NewQQ()
	for _, keyword := range []string{"小星星", "义勇军进行曲", "起风了"} {
		t.Run(keyword, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 22*time.Second)
			defer cancel()
			songs, err := q.Search(ctx, keyword)
			if err != nil || len(songs) == 0 {
				t.Fatalf("搜索失败: %v", err)
			}
			s := songs[0]
			t.Logf("%d 个候选，首选 %s - %s (%ds)", len(songs), s.Title, s.Artist, s.Duration)
			lyrics := make(chan error, 1)
			go func() {
				lrc, err := q.Lyrics(ctx, s)
				if err == nil && (strings.Count(lrc, "[00:") < 2 || !strings.Contains(lrc, "<00:")) {
					err = errors.New("无逐字 QRC 歌词")
				}
				lyrics <- err
			}()
			stream, err := q.Stream(ctx, s)
			if lyricErr := <-lyrics; lyricErr != nil {
				t.Errorf("歌词: %v", lyricErr)
			}
			u, parseErr := url.Parse(stream)
			if err != nil || parseErr != nil || !strings.HasSuffix(u.Path, ".mp3") {
				t.Fatalf("播放: %v", err)
			}
		})
	}
}

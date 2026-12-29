package music

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestQRCToEnhancedLRC(t *testing.T) {
	raw := `<?xml version="1.0" encoding="utf-8"?>
<QrcInfos>
<LyricInfo LyricCount="1">
<Lyric_1 LyricType="1" LyricContent="[ti:测试]&#10;[offset:+50]&#10;[0,2000]起(0,200)风(200,200) (400,200)((600,200)旧(800,200))(1000,200)&#10;[2000,2000]微(2000,250)笑(2250,250) (2500,0)小(2500,200)&amp;大(2700,300)&#10;[3500,1500]你(3500,500)好(4500,500)&#10;"/>
</LyricInfo>
</QrcInfos>`
	got, ok := qrcToEnhancedLRC(raw)
	if !ok {
		t.Fatal("expected valid enhanced LRC")
	}
	want := strings.Join([]string{
		"[ti:测试]",
		"[offset:+50]",
		"[00:00.000]<00:00.000>起<00:00.200>风<00:00.400> <00:00.600>(<00:00.800>旧<00:01.000>)<00:01.200>",
		"[00:02.000]<00:02.000>微<00:02.250>笑<00:02.500> 小<00:02.700>&大<00:03.000>",
		"[00:03.500]<00:03.500>你<00:04.000><00:04.500>好<00:05.000>",
	}, "\n")
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestQRCRejectsLineOnlyOrBackwards(t *testing.T) {
	for _, raw := range []string{
		"",
		`<Lyric_1 LyricType="1" LyricContent="[00:01.00]plain lrc"/>`,
		`<Lyric_1 LyricType="1" LyricContent="[1000,1000]你(1500,200)好(1200,200)"/>`,
	} {
		if got, ok := qrcToEnhancedLRC(raw); ok || got != "" {
			t.Fatalf("expected false for %q, got %q", raw, got)
		}
	}
}

func TestQRCTrimEdgeSpaces(t *testing.T) {
	raw := `[1000,2000] (1000,100) 你(1100,400)好 (1500,500) (2000,100)`
	got, ok := qrcToEnhancedLRC(raw)
	if !ok {
		t.Fatal("expected valid enhanced LRC")
	}
	want := "[00:01.000]<00:01.100>你<00:01.500>好<00:02.000>"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestLyricsFallbackWhenQRCUnavailable(t *testing.T) {
	var hits []string
	q := &qqSource{client: &http.Client{Transport: qqTransport(func(req *http.Request) (*http.Response, error) {
		hits = append(hits, req.URL.Path)
		if req.Method == http.MethodPost {
			return qqResponse(`{"code":0,"req":{"code":0,"data":{"qrc":0,"lyric":"DEADBEEF"}}}`)
		}
		return qqResponse(`{"code":0,"retcode":0,"lyric":"[00:01.00]回退歌词"}`)
	})}}
	song := Song{Source: "qq", ID: "mid", Extra: map[string]string{"songID": "12345"}}
	lrc, err := q.Lyrics(t.Context(), song)
	if err != nil || lrc != "[00:01.00]回退歌词" {
		t.Fatalf("unexpected fallback result: %q, %v", lrc, err)
	}
	if len(hits) != 2 {
		t.Fatalf("expected QRC attempt + LRC fallback, got hits: %v", hits)
	}
}

func TestLyricsFallbackStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	calls := 0
	q := &qqSource{client: &http.Client{Transport: qqTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		cancel()
		return nil, context.Canceled
	})}}
	song := Song{Source: "qq", ID: "mid", Extra: map[string]string{"songID": "12345"}}
	if _, err := q.Lyrics(ctx, song); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled error, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected no fallback request after cancel, got %d calls", calls)
	}
}

func TestStreamQualityPreferenceAndFallback(t *testing.T) {
	song := Song{
		Source: "qq",
		ID:     "song1",
		Extra:  map[string]string{"mp3": "M500", "formats": "F000,M800,M500"},
	}
	// Lossless preference should ask for F000, M800, M500 in order and fall back when F000 is empty or invalid.
	q := NewQQ().(*qqSource)
	var requested []string
	q.client.Transport = qqTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "ws.stream.qqmusic.qq.com" {
			if strings.HasSuffix(req.URL.Path, ".flac") {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("not-a-flac"))}, nil
			}
			frame := "\xff\xfb\x90\x00" + strings.Repeat("\x00", 413)
			return qqResponse(strings.Repeat(frame, 3))
		}
		var rpc struct {
			Req struct {
				Param struct {
					Filename []string
				}
			}
		}
		if err := json.NewDecoder(req.Body).Decode(&rpc); err != nil {
			t.Fatal(err)
		}
		requested = rpc.Req.Param.Filename
		return qqResponse(`{"req":{"data":{"midurlinfo":[
			{"result":0,"purl":"F000song1.flac"},
			{"result":0,"purl":"M800song1.mp3"},
			{"result":0,"purl":"M500song1.mp3"}
		]}}}`)
	})
	stream, err := q.Stream(t.Context(), song)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Join(requested, ",") != "F000song1song1.flac,M800song1song1.mp3,M500song1song1.mp3" {
		t.Fatalf("lossless order mismatch: %v", requested)
	}
	if !strings.HasSuffix(stream, "M800song1.mp3") {
		t.Fatalf("expected fallback to M800 after invalid FLAC, got %s", stream)
	}

	// Standard preference should request M500 first and pick M500.
	q.SetQuality(QualityStandard)
	stream, err = q.Stream(t.Context(), song)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Join(requested, ",") != "M500song1song1.mp3,M800song1song1.mp3,F000song1song1.flac" {
		t.Fatalf("standard order mismatch: %v", requested)
	}
	if !strings.HasSuffix(stream, "M500song1.mp3") {
		t.Fatalf("expected M500 under standard quality, got %s", stream)
	}
}

func TestStreamGuestIgnoresAccountFormats(t *testing.T) {
	song := Song{
		Source: "qq",
		ID:     "paid",
		Extra:  map[string]string{"accountFormats": "F000,M800,M500", "accountMP3": "M500"},
	}
	if got := streamCandidates(song, false, QualityLossless); len(got) != 0 {
		t.Fatalf("guest must not use account formats: %+v", got)
	}
	got := streamCandidates(song, true, QualityLossless)
	if len(got) != 3 || got[0].prefix != "F000" {
		t.Fatalf("logged-in account should prefer F000: %+v", got)
	}
}

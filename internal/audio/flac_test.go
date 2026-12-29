package audio

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mewkiz/flac"
	"github.com/mewkiz/flac/frame"
	"github.com/mewkiz/flac/meta"
)

func encodeTestFLAC(t *testing.T, rate uint32, bps uint8, channels [][]int32) []byte {
	t.Helper()
	nSamples := len(channels[0])
	info := &meta.StreamInfo{
		BlockSizeMin:  max(16, uint16(nSamples)),
		BlockSizeMax:  max(16, uint16(nSamples)),
		SampleRate:    rate,
		NChannels:     uint8(len(channels)),
		BitsPerSample: bps,
		NSamples:      uint64(nSamples),
	}
	var buf bytes.Buffer
	enc, err := flac.NewEncoder(&buf, info)
	if err != nil {
		t.Fatal(err)
	}
	subframes := make([]*frame.Subframe, len(channels))
	for ch, samples := range channels {
		subframes[ch] = &frame.Subframe{
			SubHeader: frame.SubHeader{Pred: frame.PredVerbatim},
			Samples:   samples,
			NSamples:  len(samples),
		}
	}
	chMode := frame.ChannelsLR
	if len(channels) == 1 {
		chMode = frame.ChannelsMono
	}
	f := &frame.Frame{
		Header: frame.Header{
			HasFixedBlockSize: true,
			BlockSize:         uint16(nSamples),
			SampleRate:        rate,
			Channels:          chMode,
			BitsPerSample:     bps,
		},
		Subframes: subframes,
	}
	if err := enc.WriteFrame(f); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFLACDecoderFormats(t *testing.T) {
	t.Run("24bit stereo", func(t *testing.T) {
		raw := encodeTestFLAC(t, 96000, 24, [][]int32{
			{0, 1000 << 8, -2000 << 8, 32767 << 8},
			{0, -1000 << 8, 2000 << 8, -32768 << 8},
		})
		dec, err := newFLACDecoder(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if dec.SampleRate() != 96000 {
			t.Fatalf("rate=%d", dec.SampleRate())
		}
		got, err := io.ReadAll(dec)
		if err != nil {
			t.Fatal(err)
		}
		want := []int16{0, 0, 1000, -1000, -2000, 2000, 32767, -32768}
		if len(got) != len(want)*2 {
			t.Fatalf("len=%d, want %d", len(got), len(want)*2)
		}
		for i, w := range want {
			if s := int16(binary.LittleEndian.Uint16(got[i*2:])); s != w {
				t.Fatalf("sample %d: got %d, want %d", i, s, w)
			}
		}
	})
	t.Run("16bit mono duplicates channels", func(t *testing.T) {
		raw := encodeTestFLAC(t, 44100, 16, [][]int32{{123, -456}})
		dec, err := newFLACDecoder(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(dec)
		if err != nil {
			t.Fatal(err)
		}
		want := []int16{123, 123, -456, -456}
		if len(got) != len(want)*2 {
			t.Fatalf("len=%d, want %d", len(got), len(want)*2)
		}
		for i, w := range want {
			if s := int16(binary.LittleEndian.Uint16(got[i*2:])); s != w {
				t.Fatalf("sample %d: got %d, want %d", i, s, w)
			}
		}
	})
}

func TestPlayFLACStream(t *testing.T) {
	left := make([]int32, 4800)
	right := make([]int32, 4800)
	raw := encodeTestFLAC(t, 48000, 16, [][]int32{left, right})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(raw)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var elapsed time.Duration
	if err := Play(ctx, server.URL, mute, func(d time.Duration) { elapsed = d }); err != nil {
		t.Fatal(err)
	}
	if elapsed < 80*time.Millisecond {
		t.Fatalf("unexpected short elapsed: %s", elapsed)
	}
}

func TestResumeAudio(t *testing.T) {
	samples := make([]int32, 44100)
	for name, data := range map[string][]byte{
		"flac": encodeTestFLAC(t, 44100, 16, [][]int32{samples, samples}),
		"mp3":  silence(48000, 42),
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(data) }))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			const offset = 750 * time.Millisecond
			var last time.Duration
			err := PlayFrom(ctx, server.URL, offset, mute, func(d time.Duration) {
				if last == 0 && d != offset || d < last {
					t.Fatalf("resume position %v -> %v", last, d)
				}
				last = d
			})
			if err != nil || last < time.Second-time.Millisecond || last > 1010*time.Millisecond {
				t.Fatalf("resume end %v: %v", last, err)
			}
		})
	}
}

func TestFLACTrailingMetadata(t *testing.T) {
	samples := make([]int32, 4410)
	raw := encodeTestFLAC(t, 44100, 16, [][]int32{samples, samples})
	tag := make([]byte, 128)
	copy(tag, "TAG")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(raw); w.Write(tag) }))
	defer server.Close()
	var end time.Duration
	if err := Play(t.Context(), server.URL, mute, func(d time.Duration) { end = d }); err != nil {
		t.Fatal(err)
	}
	if end < 99*time.Millisecond {
		t.Fatalf("尾帧未播放完：%s", end)
	}
}

func TestFLACSampleBoundary(t *testing.T) {
	samples := make([]int32, 128)
	raw := encodeTestFLAC(t, 48000, 16, [][]int32{samples, samples})
	for _, tc := range []struct {
		name  string
		total uint64
		tail  []byte
		want  error
	}{
		{"unknown length", 0, nil, nil},
		{"missing last frame", 256, nil, io.ErrUnexpectedEOF},
		{"bad frame before end", 256, []byte("TAG"), frame.ErrInvalidSync},
		{"unknown length bad frame", 0, []byte("TAG"), frame.ErrInvalidSync},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := newFLACDecoder(bytes.NewReader(append(raw, tc.tail...)))
			if err != nil {
				t.Fatal(err)
			}
			d.stream.Info.NSamples = tc.total
			n, err := io.Copy(io.Discard, d)
			if n != int64(len(samples)*frameBytes) || !errors.Is(err, tc.want) {
				t.Fatalf("PCM bytes=%d, err=%v, want %v", n, err, tc.want)
			}
		})
	}
}

func TestFLACTruncatedHTTPBody(t *testing.T) {
	left := make([]int32, 1024)
	right := make([]int32, 1024)
	raw := encodeTestFLAC(t, 48000, 16, [][]int32{left, right})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100000")
		_, _ = w.Write(raw)
	}))
	defer server.Close()
	err := Play(t.Context(), server.URL, mute, func(time.Duration) {})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncation returned %v", err)
	}
}

func TestDownsample96kHz(t *testing.T) {
	// 4 stereo frames: (0,0), (10,10), (20,20), (30,30) -> decimated to (0,0), (20,20)
	data := []byte{
		0, 0, 0, 0,
		10, 0, 10, 0,
		20, 0, 20, 0,
		30, 0, 30, 0,
	}
	r := &resampler{src: bufio.NewReader(bytes.NewReader(data)), rate: 96000}
	got, err := io.ReadAll(r)
	want := []byte{0, 0, 0, 0, 20, 0, 20, 0}
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %v, %v; want %v", got, err, want)
	}
}

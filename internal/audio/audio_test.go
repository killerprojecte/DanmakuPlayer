package audio

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// MPEG-1 Layer III, 128 kb/s stereo, no padding or bit reservoir. Zero side
// information and main data decode to exactly 1152 silent samples per channel.
func silence(rate, frames int) []byte {
	frame := make([]byte, 144*128000/rate)
	copy(frame, []byte{0xff, 0xfb, 0x90, 0x00})
	if rate == 48000 {
		frame[2] |= 0x04
	}
	return bytes.Repeat(frame, frames)
}

func mute() (bool, float64) { return false, 0 }

func TestPlayStream(t *testing.T) {
	for _, rate := range []int{44100, 48000} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			const frames = 10
			next := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				chunk := silence(rate, frames)
				w.Write(chunk)
				w.(http.Flusher).Flush()
				// No more bytes until the first chunk has actually played.
				select {
				case <-next:
					w.Write(chunk)
				case <-r.Context().Done():
				}
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var elapsed time.Duration = -1
			duration := frames * 1152 * time.Second / time.Duration(rate)
			var stalled, paused int
			var frozen time.Duration
			err := Play(ctx, server.URL, func() (bool, float64) {
				// Linear interpolation needs the next input sample before it can
				// emit the last sample of a chunk at a rate other than 48 kHz.
				if elapsed >= duration-time.Second/time.Duration(rate) && stalled < 4 {
					if elapsed > duration+time.Second/outputRate {
						t.Fatalf("clock ran past the available audio: %s", elapsed)
					}
					stalled++
					if stalled == 4 {
						close(next)
					}
					return false, 0
				}
				if elapsed > 0 && paused < 5 {
					paused++
					if paused == 2 {
						frozen = elapsed
					} else if paused > 2 && elapsed != frozen {
						t.Fatalf("clock advanced while paused: %s -> %s", frozen, elapsed)
					}
					return true, 0
				}
				return false, 0
			}, func(d time.Duration) {
				if elapsed < 0 && d != 0 || d < elapsed {
					t.Fatalf("invalid progress: %s -> %s", elapsed, d)
				}
				elapsed = d
			})
			if err != nil {
				t.Fatal(err)
			}
			if paused != 5 || stalled != 4 || elapsed < 2*duration || elapsed > 2*duration+time.Second/outputRate {
				t.Fatalf("paused=%d stalled=%d elapsed=%s, expected about %s", paused, stalled, elapsed, 2*duration)
			}
		})
	}
}

func TestCancelPendingRead(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(silence(44100, 3))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	err := Play(ctx, server.URL, mute, func(elapsed time.Duration) {
		if elapsed > 0 {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel pending read: %v", err)
	}
}

func TestTruncatedHTTPBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "8192")
		w.Write(silence(48000, 2))
	}))
	defer server.Close()
	err := Play(t.Context(), server.URL, mute, func(time.Duration) {})
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncation returned %v", err)
	}
}

func TestStereoInterpolation(t *testing.T) {
	data := []byte{0, 0, 0, 0, 100, 0, 156, 255} // (0, 0), (100, -100)
	r := &resampler{src: bufio.NewReader(bytes.NewReader(data)), rate: 24000}
	got, err := io.ReadAll(r)
	want := []byte{0, 0, 0, 0, 50, 0, 206, 255, 100, 0, 156, 255, 100, 0, 156, 255}
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %v, %v; want %v", got, err, want)
	}
}

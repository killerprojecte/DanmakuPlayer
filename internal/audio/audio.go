// Package audio streams MP3 and FLAC tracks to the system audio device.
package audio

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ebitengine/oto/v3"
	"github.com/hajimehoshi/go-mp3"
)

const (
	outputRate  = 48000
	frameBytes  = 4 // two signed 16-bit channels
	readTimeout = 15 * time.Second
)

// Oto allows only one context for the process, even across track changes.
type output struct {
	*oto.Context
	ready <-chan struct{}
}

var openDevice = sync.OnceValues(func() (output, error) {
	device, ready, err := oto.NewContext(&oto.NewContextOptions{
		SampleRate: outputRate, ChannelCount: 2, Format: oto.FormatSignedInt16LE,
	})
	return output{device, ready}, err
})

// Play blocks until the streamed track finishes or ctx is canceled. Callbacks
// run on the caller's goroutine. Volume is linear, from 0 (mute) to 1.
func Play(ctx context.Context, url string, controls func() (paused bool, volume float64), progress func(elapsed time.Duration)) error {
	return PlayFrom(ctx, url, 0, controls, progress)
}

// PlayFrom resumes at an output sample boundary. Compressed stream byte offsets
// are not proportional to time (especially for FLAC and variable bitrate MP3).
func PlayFrom(ctx context.Context, url string, offset time.Duration, controls func() (bool, float64), progress func(time.Duration)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("无效的音频地址")
	}
	// Bound connection setup and each blocking read, not the whole song or
	// the time the user spends paused with a full buffer.
	timer := time.AfterFunc(readTimeout, func() { cancel(context.DeadlineExceeded) })
	resp, err := http.DefaultClient.Do(req)
	timer.Stop()
	if err != nil {
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		return requestError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("音频请求失败：HTTP %d", resp.StatusCode)
	}
	source := bufio.NewReaderSize(timedReader{resp.Body, timer}, 32*1024)
	magic, _ := source.Peek(4)
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	var decoder pcmDecoder
	if string(magic) == "fLaC" {
		decoder, err = newFLACDecoder(source)
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		if err != nil {
			return fmt.Errorf("无法解码 FLAC：%w", err)
		}
	} else {
		decoder, err = mp3.NewDecoder(source)
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		if err != nil {
			return fmt.Errorf("无法解码 MP3：%w", err)
		}
	}
	device, err := openDevice()
	if err != nil {
		return fmt.Errorf("无法打开音频设备：%w", err)
	}
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-device.ready:
	}
	if err := device.Err(); err != nil {
		return fmt.Errorf("无法初始化音频设备：%w", err)
	}
	pcm := &countingReader{src: decoder}
	if rate := decoder.SampleRate(); rate != outputRate {
		pcm.src = &resampler{src: bufio.NewReaderSize(decoder, 8192), rate: rate}
	}
	if offset > 0 {
		// Round the duration reported by the previous player back to whole frames.
		frames := (int64(offset)*outputRate + int64(time.Second)/2) / int64(time.Second)
		if _, err := io.CopyN(io.Discard, pcm.src, frames*frameBytes); err != nil {
			if cause := context.Cause(ctx); cause != nil {
				return cause
			}
			return fmt.Errorf("无法恢复播放位置：%w", err)
		}
	}
	player := device.NewPlayer(pcm)
	defer func() {
		// StopReading waits for pending reads. Cancel HTTP first to unblock them.
		cancel(nil)
		player.PauseAndStopReading()
	}()

	progress(offset)
	paused := true
	var last time.Duration
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	for {
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		if err := device.Err(); err != nil {
			return fmt.Errorf("音频设备异常：%w", err)
		}
		finished := !paused && !player.IsPlaying()
		if err := player.Err(); err != nil {
			return fmt.Errorf("音频流异常：%w", err)
		}
		// Exclude decoded PCM still waiting in Oto's read-ahead buffer. Neither
		// a stalled connection nor time spent paused should advance the lyrics.
		played := pcm.total.Load() - int64(player.BufferedSize())
		elapsed := time.Duration(played/frameBytes) * time.Second / outputRate
		if elapsed > last {
			progress(offset + elapsed)
			last = elapsed
		}
		if finished {
			return nil
		}
		pause, volume := controls()
		player.SetVolume(volume)
		if pause != paused {
			if pause {
				player.Pause()
			} else {
				player.Play()
			}
			paused = pause
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-tick.C:
		}
	}
}

func requestError(err error) error {
	// Signed stream URLs should not appear in UI error messages.
	if e, ok := err.(*url.Error); ok {
		err = e.Err
	}
	return fmt.Errorf("音频请求失败：%w", err)
}

type timedReader struct {
	src   io.Reader
	timer *time.Timer
}

func (r timedReader) Read(p []byte) (int, error) {
	r.timer.Reset(readTimeout)
	n, err := r.src.Read(p)
	r.timer.Stop()
	if err == io.ErrUnexpectedEOF {
		// go-mp3 treats an unwrapped ErrUnexpectedEOF as a normal end of file.
		err = fmt.Errorf("音频下载中断：%w", err)
	}
	return n, err
}

type countingReader struct {
	src   io.Reader
	total atomic.Int64
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.src.Read(p)
	r.total.Add(int64(n))
	return n, err
}

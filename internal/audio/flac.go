package audio

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/mewkiz/flac"
)

type pcmDecoder interface {
	io.Reader
	SampleRate() int
}

// flacDecoder converts decoded FLAC frames to interleaved 16-bit signed LE
// stereo PCM so they can share the Oto output device and resampler with MP3.
type flacDecoder struct {
	stream *flac.Stream
	rate   int
	bps    int
	buf    []byte
	pos    int
}

func newFLACDecoder(r io.Reader) (*flacDecoder, error) {
	stream, err := flac.New(r)
	if err != nil {
		return nil, err
	}
	info := stream.Info
	if info == nil || info.SampleRate == 0 || info.NChannels == 0 || info.BitsPerSample < 4 || info.BitsPerSample > 32 {
		_ = stream.Close()
		return nil, fmt.Errorf("不支持的 FLAC 流信息")
	}
	return &flacDecoder{
		stream: stream,
		rate:   int(info.SampleRate),
		bps:    int(info.BitsPerSample),
	}, nil
}

func (d *flacDecoder) SampleRate() int { return d.rate }

func (d *flacDecoder) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	written := 0
	for written < len(p) {
		if d.pos < len(d.buf) {
			n := copy(p[written:], d.buf[d.pos:])
			d.pos += n
			written += n
			continue
		}
		if written > 0 {
			// Return already-decoded audio before blocking on the next network frame.
			return written, nil
		}
		f, err := d.stream.ParseNext()
		if err != nil {
			return written, err
		}
		if len(f.Subframes) == 0 {
			continue
		}
		left := f.Subframes[0].Samples
		right := left
		if len(f.Subframes) >= 2 {
			right = f.Subframes[1].Samples
		}
		samples := min(len(left), len(right))
		if samples == 0 {
			continue
		}
		bps := int(f.BitsPerSample)
		if bps == 0 {
			bps = d.bps
		}
		need := samples * frameBytes
		if cap(d.buf) < need {
			d.buf = make([]byte, need)
		} else {
			d.buf = d.buf[:need]
		}
		for i := 0; i < samples; i++ {
			off := i * frameBytes
			binary.LittleEndian.PutUint16(d.buf[off:], uint16(scaleSampleTo16(left[i], bps)))
			binary.LittleEndian.PutUint16(d.buf[off+2:], uint16(scaleSampleTo16(right[i], bps)))
		}
		d.pos = 0
	}
	return written, nil
}

func scaleSampleTo16(sample int32, bps int) int16 {
	var v int32
	switch {
	case bps > 16:
		v = sample >> (bps - 16)
	case bps < 16:
		v = sample << (16 - bps)
	default:
		v = sample
	}
	if v > 32767 {
		return 32767
	}
	if v < -32768 {
		return -32768
	}
	return int16(v)
}

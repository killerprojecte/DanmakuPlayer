package audio

import (
	"bufio"
	"encoding/binary"
	"io"
)

// resampler linearly interpolates stereo PCM at the device rate. Keeping the
// fractional input position across MP3 frames avoids cumulative timing drift.
type resampler struct {
	src   *bufio.Reader
	rate  int
	phase int // numerator, with outputRate as the denominator
}

func (r *resampler) Read(dst []byte) (int, error) {
	if len(dst) < frameBytes {
		return 0, io.ErrShortBuffer
	}
	n := 0
	for len(dst)-n >= frameBytes {
		// Give Oto the available samples before waiting for more network data.
		if n > 0 && r.src.Buffered() < 2*frameBytes {
			break
		}
		pair, err := r.src.Peek(2 * frameBytes)
		if err != nil {
			if err != io.EOF || len(pair) != frameBytes {
				return n, err
			}
			// Extend the last sample to the end of its frame.
			pair = append(pair, pair...)
		}
		for ch := 0; ch < frameBytes; ch += 2 {
			a := int(int16(binary.LittleEndian.Uint16(pair[ch:])))
			b := int(int16(binary.LittleEndian.Uint16(pair[frameBytes+ch:])))
			value := ((outputRate-r.phase)*a + r.phase*b) / outputRate
			binary.LittleEndian.PutUint16(dst[n+ch:], uint16(value))
		}
		n += frameBytes
		r.phase += r.rate
		for r.phase >= outputRate {
			if _, err := r.src.Discard(frameBytes); err != nil {
				if err == io.EOF {
					return n, nil
				}
				return n, err
			}
			r.phase -= outputRate
		}
	}
	return n, nil
}

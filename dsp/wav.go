package dsp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// Audio is sampled sound, one slice per channel, nominally in −1 to 1.
type Audio struct {
	Rate     int
	Channels [][]float64
}

// Frames is the length of the audio in samples per channel.
func (a *Audio) Frames() int {
	if len(a.Channels) == 0 {
		return 0
	}
	return len(a.Channels[0])
}

// Sample formats WriteWAV can produce.
type SampleFormat int

const (
	PCM16   SampleFormat = iota // 16-bit integer, what every player reads
	Float32                     // 32-bit float, keeps levels above full scale
)

// Limits on what ReadWAV accepts. Anything larger is refused before it
// is allocated.
const (
	MaxWAVChannels = 16
	MaxWAVRate     = 768000
	MaxWAVBytes    = 1 << 30
	// MaxWAVSamples caps the decoded samples, all channels together, at a
	// gigabyte of float64s. It matters for 8 and 16-bit files, which grow
	// eight and four times when decoded.
	MaxWAVSamples = 1 << 27
)

// unknownSize is the data length ffmpeg writes when its output is a pipe
// and it cannot go back to fill in the real one.
const unknownSize = math.MaxUint32

// ErrWAV wraps every reason a WAV file is refused.
var ErrWAV = errors.New("not a WAV file this reader understands")

func wavErr(f string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrWAV, fmt.Sprintf(f, a...))
}

const (
	fmtPCM        = 1
	fmtFloat      = 3
	fmtExtensible = 0xFFFE
)

// WriteWAV writes a as a RIFF WAVE file. PCM16 clips samples outside
// −1 to 1; Float32 stores them as they are.
func WriteWAV(w io.Writer, a *Audio, f SampleFormat) error {
	ch := len(a.Channels)
	if ch == 0 || ch > MaxWAVChannels {
		return fmt.Errorf("dsp: %d channels", ch)
	}
	if a.Rate < 1 || a.Rate > MaxWAVRate {
		return fmt.Errorf("dsp: sample rate %d", a.Rate)
	}
	n := a.Frames()
	for _, c := range a.Channels {
		if len(c) != n {
			return errors.New("dsp: channels differ in length")
		}
	}
	var tag, bitsPer int
	switch f {
	case PCM16:
		tag, bitsPer = fmtPCM, 16
	case Float32:
		tag, bitsPer = fmtFloat, 32
	default:
		return fmt.Errorf("dsp: unknown sample format %d", f)
	}
	blockAlign := ch * bitsPer / 8
	dataLen := n * blockAlign
	if dataLen > MaxWAVBytes {
		return fmt.Errorf("dsp: %d bytes of audio is over the %d limit", dataLen, MaxWAVBytes)
	}
	var b bytes.Buffer
	le := binary.LittleEndian
	put32 := func(v uint32) { b.Write(le.AppendUint32(nil, v)) }
	put16 := func(v uint16) { b.Write(le.AppendUint16(nil, v)) }

	fmtLen := 16
	extra := 0
	if f == Float32 {
		fmtLen = 18   // cbSize field, required for non-PCM formats
		extra = 8 + 4 // fact chunk
	}
	b.WriteString("RIFF")
	put32(uint32(4 + 8 + fmtLen + extra + 8 + dataLen))
	b.WriteString("WAVEfmt ")
	put32(uint32(fmtLen))
	put16(uint16(tag))
	put16(uint16(ch))
	put32(uint32(a.Rate))
	put32(uint32(a.Rate * blockAlign))
	put16(uint16(blockAlign))
	put16(uint16(bitsPer))
	if f == Float32 {
		put16(0)
		b.WriteString("fact")
		put32(4)
		put32(uint32(n))
	}
	b.WriteString("data")
	put32(uint32(dataLen))
	if _, err := w.Write(b.Bytes()); err != nil {
		return err
	}
	buf := make([]byte, 0, min(dataLen, 1<<16))
	for i := range n {
		for _, c := range a.Channels {
			v := c[i]
			if f == PCM16 {
				buf = le.AppendUint16(buf, uint16(int16(quantize16(v))))
			} else {
				buf = le.AppendUint32(buf, math.Float32bits(float32(v)))
			}
		}
		if len(buf) >= 1<<16-64 {
			if _, err := w.Write(buf); err != nil {
				return err
			}
			buf = buf[:0]
		}
	}
	_, err := w.Write(buf)
	return err
}

func quantize16(v float64) int {
	if math.IsNaN(v) {
		return 0
	}
	return int(math.Round(max(-1, min(1, v)) * 32767))
}

// ReadWAV reads 8, 16, 24 or 32-bit integer or 32 or 64-bit float WAV
// data, including the WAVE_FORMAT_EXTENSIBLE header. Integer samples are
// scaled so full scale is ±1. A file streamed through a pipe, whose header
// leaves the length unknown, is read to its end.
func ReadWAV(r io.Reader) (*Audio, error) {
	lr := &io.LimitedReader{R: r, N: MaxWAVBytes + 1<<20}
	le := binary.LittleEndian
	var hdr [12]byte
	if _, err := io.ReadFull(lr, hdr[:]); err != nil {
		return nil, wavErr("too short for a RIFF header")
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WAVE" {
		return nil, wavErr("missing RIFF/WAVE header")
	}
	var (
		haveFmt       bool
		tag, ch, bits int
		rate          int
		blockAlign    int
	)
	for {
		var chunk [8]byte
		if _, err := io.ReadFull(lr, chunk[:]); err != nil {
			return nil, wavErr("no data chunk")
		}
		id, size := string(chunk[0:4]), int64(le.Uint32(chunk[4:8]))
		switch id {
		case "fmt ":
			if size < 16 || size > 64 {
				return nil, wavErr("fmt chunk of %d bytes", size)
			}
			body := make([]byte, size)
			if _, err := io.ReadFull(lr, body); err != nil {
				return nil, wavErr("truncated fmt chunk")
			}
			tag = int(le.Uint16(body[0:2]))
			ch = int(le.Uint16(body[2:4]))
			rate = int(le.Uint32(body[4:8]))
			blockAlign = int(le.Uint16(body[12:14]))
			bits = int(le.Uint16(body[14:16]))
			if tag == fmtExtensible {
				if size < 40 {
					return nil, wavErr("extensible fmt chunk of %d bytes", size)
				}
				// The first two bytes of the sub-format GUID carry the
				// real format tag.
				tag = int(le.Uint16(body[24:26]))
			}
			haveFmt = true
		case "data":
			if !haveFmt {
				return nil, wavErr("data before fmt")
			}
			if err := checkFormat(tag, ch, rate, bits, blockAlign); err != nil {
				return nil, err
			}
			if size == unknownSize {
				size = MaxWAVBytes + 1 // one more than allowed, to notice too much
			} else if size > MaxWAVBytes {
				return nil, wavErr("%d bytes of audio is over the limit", size)
			}
			// Read what is there rather than allocating what the header
			// claims, so a lying header cannot reserve a gigabyte.
			data, err := io.ReadAll(io.LimitReader(lr, size))
			if err != nil {
				return nil, wavErr("reading data: %v", err)
			}
			if len(data) > MaxWAVBytes {
				return nil, wavErr("more than %d bytes of audio", MaxWAVBytes)
			}
			// A file cut short keeps the whole frames it has.
			data = data[:len(data)-len(data)%blockAlign]
			if n := len(data) / (bits / 8); n > MaxWAVSamples {
				return nil, wavErr("%d samples is over the %d limit", n, MaxWAVSamples)
			}
			return decode(data, tag, ch, rate, bits)
		default:
			if size > MaxWAVBytes {
				return nil, wavErr("%q chunk of %d bytes", id, size)
			}
			if _, err := io.CopyN(io.Discard, lr, size+size%2); err != nil {
				return nil, wavErr("truncated %q chunk", id)
			}
			continue
		}
		if size%2 == 1 {
			// Chunks are padded to an even length.
			if _, err := io.CopyN(io.Discard, lr, 1); err != nil {
				return nil, wavErr("truncated padding")
			}
		}
	}
}

func checkFormat(tag, ch, rate, bits, blockAlign int) error {
	if ch < 1 || ch > MaxWAVChannels {
		return wavErr("%d channels", ch)
	}
	if rate < 1 || rate > MaxWAVRate {
		return wavErr("sample rate %d", rate)
	}
	switch {
	case tag == fmtPCM && (bits == 8 || bits == 16 || bits == 24 || bits == 32):
	case tag == fmtFloat && (bits == 32 || bits == 64):
	default:
		return wavErr("format %d with %d bits per sample", tag, bits)
	}
	if blockAlign != ch*bits/8 {
		return wavErr("block align %d does not match %d channels of %d bits", blockAlign, ch, bits)
	}
	return nil
}

func decode(data []byte, tag, ch, rate, bits int) (*Audio, error) {
	le := binary.LittleEndian
	width := bits / 8
	frames := len(data) / (width * ch)
	a := &Audio{Rate: rate, Channels: make([][]float64, ch)}
	for c := range a.Channels {
		a.Channels[c] = make([]float64, frames)
	}
	for i := range frames {
		for c := range ch {
			p := data[(i*ch+c)*width:]
			var v float64
			switch {
			case tag == fmtFloat && bits == 32:
				v = float64(math.Float32frombits(le.Uint32(p)))
				if math.IsNaN(v) || math.IsInf(v, 0) {
					return nil, wavErr("sample %d of channel %d is %v", i, c+1, v)
				}
			case tag == fmtFloat:
				v = math.Float64frombits(le.Uint64(p))
				if math.IsNaN(v) || math.IsInf(v, 0) {
					return nil, wavErr("sample %d of channel %d is %v", i, c+1, v)
				}
			case bits == 8:
				v = (float64(p[0]) - 128) / 128 // 8-bit WAV is unsigned
			case bits == 16:
				v = float64(int16(le.Uint16(p))) / 32768
			case bits == 24:
				s := int32(uint32(p[0])|uint32(p[1])<<8|uint32(p[2])<<16) << 8 >> 8
				v = float64(s) / (1 << 23)
			default:
				v = float64(int32(le.Uint32(p))) / (1 << 31)
			}
			a.Channels[c][i] = v
		}
	}
	return a, nil
}

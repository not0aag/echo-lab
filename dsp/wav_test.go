package dsp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"testing"
)

func TestWAVRoundTrip(t *testing.T) {
	a := &Audio{Rate: 48000, Channels: [][]float64{
		{0, 0.5, -0.5, 1, -1, 0.25},
		{0.1, -0.1, 0.9, -0.9, 0, 0.3},
	}}
	for _, f := range []SampleFormat{PCM16, Float32} {
		var b bytes.Buffer
		if err := WriteWAV(&b, a, f); err != nil {
			t.Fatal(err)
		}
		got, err := ReadWAV(&b)
		if err != nil {
			t.Fatal(err)
		}
		if got.Rate != 48000 || len(got.Channels) != 2 || got.Frames() != 6 {
			t.Fatalf("format %d: rate %d, %d channels, %d frames", f, got.Rate, len(got.Channels), got.Frames())
		}
		tol := 1e-7
		if f == PCM16 {
			// Written as v·32767, read back as n/32768: up to one step plus
			// the scale difference.
			tol = 2.0 / 32767
		}
		for c := range a.Channels {
			for i, want := range a.Channels[c] {
				if math.Abs(got.Channels[c][i]-want) > tol {
					t.Errorf("format %d ch %d sample %d: %v, want %v", f, c, i, got.Channels[c][i], want)
				}
			}
		}
	}
}

func TestPCM16Clips(t *testing.T) {
	var b bytes.Buffer
	if err := WriteWAV(&b, &Audio{Rate: 8000, Channels: [][]float64{{2, -3, math.NaN()}}}, PCM16); err != nil {
		t.Fatal(err)
	}
	got, _ := ReadWAV(&b)
	want := []float64{32767.0 / 32768, -32767.0 / 32768, 0}
	for i := range want {
		if got.Channels[0][i] != want[i] {
			t.Errorf("sample %d: %v, want %v", i, got.Channels[0][i], want[i])
		}
	}
}

// wavBytes builds a file by hand so the reader can be tested on formats
// the writer does not produce.
func wavBytes(tag, ch, rate, bits int, data []byte, extensible bool) []byte {
	le := binary.LittleEndian
	var fmtBody []byte
	fmtBody = le.AppendUint16(fmtBody, uint16(tag))
	if extensible {
		fmtBody = le.AppendUint16(fmtBody[:0], 0xFFFE)
	}
	fmtBody = le.AppendUint16(fmtBody, uint16(ch))
	fmtBody = le.AppendUint32(fmtBody, uint32(rate))
	fmtBody = le.AppendUint32(fmtBody, uint32(rate*ch*bits/8))
	fmtBody = le.AppendUint16(fmtBody, uint16(ch*bits/8))
	fmtBody = le.AppendUint16(fmtBody, uint16(bits))
	if extensible {
		fmtBody = le.AppendUint16(fmtBody, 22)
		fmtBody = le.AppendUint16(fmtBody, uint16(bits))
		fmtBody = le.AppendUint32(fmtBody, 0)
		guid := make([]byte, 16)
		le.PutUint16(guid, uint16(tag))
		fmtBody = append(fmtBody, guid...)
	}
	var b []byte
	b = append(b, "RIFF"...)
	b = le.AppendUint32(b, uint32(4+8+len(fmtBody)+8+3+8+len(data)))
	b = append(b, "WAVE"...)
	b = append(b, "fmt "...)
	b = le.AppendUint32(b, uint32(len(fmtBody)))
	b = append(b, fmtBody...)
	// An odd-sized chunk the reader must skip, padding included.
	b = append(b, "LIST"...)
	b = le.AppendUint32(b, 3)
	b = append(b, 'a', 'b', 'c', 0)
	b = append(b, "data"...)
	b = le.AppendUint32(b, uint32(len(data)))
	return append(b, data...)
}

func TestReadWAVFormats(t *testing.T) {
	le := binary.LittleEndian
	cases := []struct {
		name       string
		tag, bits  int
		data       []byte
		want       []float64
		extensible bool
	}{
		{"8-bit", 1, 8, []byte{128, 255, 0}, []float64{0, 127.0 / 128, -1}, false},
		{"24-bit", 1, 24, []byte{0, 0, 0x40, 0, 0, 0xC0}, []float64{0.5, -0.5}, false},
		{"32-bit int", 1, 32, le.AppendUint32(nil, 1<<30), []float64{0.5}, false},
		{"64-bit float", 3, 64, le.AppendUint64(nil, math.Float64bits(-0.25)), []float64{-0.25}, false},
		{"extensible 24-bit", 1, 24, []byte{0, 0, 0x40}, []float64{0.5}, true},
	}
	for _, c := range cases {
		a, err := ReadWAV(bytes.NewReader(wavBytes(c.tag, 1, 44100, c.bits, c.data, c.extensible)))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		for i, w := range c.want {
			if math.Abs(a.Channels[0][i]-w) > 1e-12 {
				t.Errorf("%s sample %d: %v, want %v", c.name, i, a.Channels[0][i], w)
			}
		}
	}
}

func TestReadWAVRefuses(t *testing.T) {
	good := wavBytes(1, 1, 8000, 16, []byte{0, 0}, false)
	cases := map[string][]byte{
		"empty":       nil,
		"not riff":    append([]byte("RIFX"), good[4:]...),
		"no data":     good[:len(good)-10],
		"12-bit":      wavBytes(1, 1, 8000, 12, []byte{0, 0}, false),
		"0 channels":  wavBytes(1, 0, 8000, 16, nil, false),
		"20 channels": wavBytes(1, 20, 8000, 16, nil, false),
		"zero rate":   wavBytes(1, 1, 0, 16, nil, false),
		"mu-law":      wavBytes(7, 1, 8000, 8, nil, false),
		"float16":     wavBytes(3, 1, 8000, 16, nil, false),
		"huge data":   append(good[:len(good)-6], 'd', 'a', 't', 'a', 0xff, 0xff),
		"NaN float32": wavBytes(3, 1, 8000, 32, binary.LittleEndian.AppendUint32(nil, math.Float32bits(float32(math.NaN()))), false),
		"Inf float64": wavBytes(3, 1, 8000, 64, binary.LittleEndian.AppendUint64(nil, math.Float64bits(math.Inf(-1))), false),
	}
	for name, b := range cases {
		if _, err := ReadWAV(bytes.NewReader(b)); !errors.Is(err, ErrWAV) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestReadWAVKeepsWholeFramesOfATruncatedFile(t *testing.T) {
	b := wavBytes(1, 2, 8000, 16, []byte{1, 0, 2, 0, 3, 0, 4, 0}, false)
	a, err := ReadWAV(bytes.NewReader(b[:len(b)-3]))
	if err != nil {
		t.Fatal(err)
	}
	if a.Frames() != 1 {
		t.Fatalf("%d frames, want the 1 complete one", a.Frames())
	}
}

// ffmpeg -f wav - cannot seek back to fill in the length, so it leaves the
// data size at 0xFFFFFFFF.
func TestReadWAVFromAPipe(t *testing.T) {
	b := wavBytes(1, 2, 8000, 16, []byte{1, 0, 2, 0, 3, 0, 4, 0}, false)
	size := b[len(b)-12 : len(b)-8]
	binary.LittleEndian.PutUint32(size, math.MaxUint32)
	a, err := ReadWAV(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if a.Frames() != 2 || a.Channels[1][1] != 4.0/32768 {
		t.Fatalf("%d frames ending in %v, want 2 ending in %v", a.Frames(), a.Channels[1], 4.0/32768)
	}

	// Any other length over the limit is still refused from the header alone.
	binary.LittleEndian.PutUint32(size, MaxWAVBytes+1)
	if _, err := ReadWAV(bytes.NewReader(b)); !errors.Is(err, ErrWAV) {
		t.Errorf("oversized data chunk: got %v", err)
	}
}

func FuzzReadWAV(f *testing.F) {
	f.Add(wavBytes(1, 2, 44100, 16, []byte{1, 2, 3, 4}, false))
	f.Add(wavBytes(3, 1, 48000, 32, []byte{0, 0, 128, 63}, true))
	f.Fuzz(func(t *testing.T, b []byte) {
		a, err := ReadWAV(bytes.NewReader(b))
		if err != nil {
			return
		}
		for _, c := range a.Channels {
			if len(c) != a.Frames() {
				t.Fatal("channels differ in length")
			}
		}
	})
}

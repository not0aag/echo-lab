package main

import (
	"context"
	"encoding/csv"
	"fmt"
	"image/gif"
	"io"
	"math"
	"os"
	"strconv"
	"time"

	"github.com/not0aag/echo-lab/internal/wavegif"
	"github.com/not0aag/echo-lab/wave"
)

func cmdWaves(ctx context.Context, args []string, out io.Writer) error {
	f := newFlags("waves", out, true, false)
	f.StringVar(&f.source, "source", "", "source ID (default: the scene's first)")
	f.StringVar(&f.listener, "listener", "", "listener ID (default: the scene's first)")
	z := f.Float64("z", -1, "height of the slice in metres; a negative value means the listener's height")
	cell := f.Float64("cell", 0.1, "cell size in metres")
	freq := f.Float64("freq", 0, "peak frequency of the pulse in Hz (default: the most the cell size carries cleanly)")
	dur := f.Float64("duration", 0, "seconds to simulate (default: long enough for paths of 120 m)")
	order := f.Int("order", 8, "most reflections the ray engine looks for")
	rays := f.Int("rays", 400000, "rays traced by the guided search; 0 for the exhaustive search")
	margin := f.Float64("margin", 5, "open space kept round the scene, in metres")
	workers := f.Int("workers", 0, "goroutines to use (default: one per CPU)")
	csvPath := f.String("csv", "", "write the two signals at the listener to this CSV file")
	gifPath := f.String("gif", "", "write an animation of the pressure field to this GIF file")
	if err := f.parse(args); err != nil {
		return err
	}
	s, _, err := load(f.scenePath, out)
	if err != nil {
		return err
	}
	src, err := pick(s.Sources, f.source, "source")
	if err != nil {
		return err
	}
	rcv, err := pick(s.Listeners, f.listener, "listener")
	if err != nil {
		return err
	}
	if *z < 0 {
		*z = rcv.Position.Z
	}
	if *freq == 0 {
		*freq = wave.MaxFrequency(*cell, 10) / 3
	}
	if *dur == 0 {
		*dur = 120 / wave.SpeedOfSound
	}
	st := wave.Study{DX: *cell, Freq: *freq, Duration: *dur, MaxOrder: *order, Rays: *rays, Margin: *margin, Workers: *workers}
	var rec *wavegif.Recorder
	if *gifPath != "" {
		rec = wavegif.Record(&st, 60, 640)
	}
	start := time.Now()
	r, err := st.Run(ctx, s,
		[2]float64{src.Position.X, src.Position.Y},
		[2]float64{rcv.Position.X, rcv.Position.Y}, *z)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "slice at %.2f m: %d×%d cells of %g m, %d steps of %.3g ms, pulse at %.0f Hz\n",
		*z, r.NX, r.NY, r.DX, r.Steps, r.Dt*1e3, *freq)
	fmt.Fprintf(out, "ray engine: %d reflection paths, %d bent round edges\n", len(r.Reflections), len(r.Diffracted))
	ew, ed := 0.0, 0.0
	for n := range r.Wave {
		d := r.Wave[n] - r.Rays[n]
		ew += r.Wave[n] * r.Wave[n]
		ed += d * d
	}
	if ew > 0 {
		fmt.Fprintf(out, "energy at %s the reflection paths miss: %.1f dB (%.0f%%)\n", rcv.ID, 10*math.Log10(ed/ew), 100*ed/ew)
	}
	fmt.Fprintf(out, "took %v\n", time.Since(start).Round(time.Millisecond))
	if *csvPath != "" {
		if err := writeTraces(*csvPath, r); err != nil {
			return err
		}
	}
	if *gifPath != "" {
		if err := writeWaveGIF(*gifPath, r, rec); err != nil {
			return err
		}
	}
	return nil
}

func writeTraces(path string, r *wave.Result) (err error) {
	fh, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := fh.Close(); err == nil {
			err = cerr
		}
	}()
	w := csv.NewWriter(fh)
	_ = w.Write([]string{"time_s", "wave", "rays"})
	ff := func(v float64) string { return strconv.FormatFloat(v, 'g', 7, 64) }
	for n := range r.Wave {
		_ = w.Write([]string{ff(float64(n+1) * r.Dt), ff(r.Wave[n]), ff(r.Rays[n])})
	}
	w.Flush()
	return w.Error()
}

func writeWaveGIF(path string, r *wave.Result, rec *wavegif.Recorder) (err error) {
	scale := wavegif.Scale(r)
	if scale == 0 || rec.Frames() == 0 {
		return fmt.Errorf("no sound reached the listener, so there is nothing to scale the pictures by")
	}
	fh, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := fh.Close(); err == nil {
			err = cerr
		}
	}()
	return gif.EncodeAll(fh, rec.GIF(r, scale, 6))
}

package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"html"
	"image"
	"image/png"
	"math"
	"os"
	"strings"
)

// svg is a minimal writer for the figures. Every figure has an opaque
// background so it reads the same on GitHub's light and dark themes.
type svg struct {
	b    strings.Builder
	w, h float64
}

const font = `Inter, "Helvetica Neue", Arial, sans-serif`

// Colours, from one palette across every figure.
const (
	surface   = "#ffffff"
	ink       = "#191919"
	inkSoft   = "#666666"
	gridLine  = "#e6e6e6"
	building  = "#3d3f45"
	darkBG    = "#101216"
	darkInk   = "#efefef"
	darkSoft  = "#9c9c9c"
	shadowFil = "#f1f1f1"
)

// Categorical slots, in the validated order.
var series = []string{"#257de0", "#f47230", "#00b894", "#f2a600", "#ee7fac", "#008a17", "#6a4ce2", "#ec4647"}

func newSVG(w, h float64, bg string) *svg {
	s := &svg{w: w, h: h}
	fmt.Fprintf(&s.b, `<svg xmlns="http://www.w3.org/2000/svg" width="%g" height="%g" viewBox="0 0 %g %g" font-family='%s'>`+"\n", w, h, w, h, font)
	s.rect(0, 0, w, h, bg, "")
	return s
}

func (s *svg) rect(x, y, w, h float64, fill, extra string) {
	fmt.Fprintf(&s.b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s" %s/>`+"\n", x, y, w, h, fill, extra)
}

func (s *svg) line(x1, y1, x2, y2 float64, stroke string, width float64, extra string) {
	fmt.Fprintf(&s.b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="%g" %s/>`+"\n", x1, y1, x2, y2, stroke, width, extra)
}

func (s *svg) text(x, y float64, size float64, fill, anchor, weight, t string) {
	fmt.Fprintf(&s.b, `<text x="%.1f" y="%.1f" font-size="%g" fill="%s" text-anchor="%s" font-weight="%s">%s</text>`+"\n", x, y, size, fill, anchor, weight, html.EscapeString(t))
}

func (s *svg) polyline(pts [][2]float64, stroke string, width float64, extra string) {
	var p strings.Builder
	for _, q := range pts {
		fmt.Fprintf(&p, "%.1f,%.1f ", q[0], q[1])
	}
	fmt.Fprintf(&s.b, `<polyline points="%s" fill="none" stroke="%s" stroke-width="%g" stroke-linejoin="round" stroke-linecap="round" %s/>`+"\n", strings.TrimSpace(p.String()), stroke, width, extra)
}

func (s *svg) polygon(pts [][2]float64, fill, extra string) {
	var p strings.Builder
	for _, q := range pts {
		fmt.Fprintf(&p, "%.1f,%.1f ", q[0], q[1])
	}
	fmt.Fprintf(&s.b, `<polygon points="%s" fill="%s" %s/>`+"\n", strings.TrimSpace(p.String()), fill, extra)
}

func (s *svg) circle(x, y, r float64, fill, extra string) {
	fmt.Fprintf(&s.b, `<circle cx="%.1f" cy="%.1f" r="%g" fill="%s" %s/>`+"\n", x, y, r, fill, extra)
}

// raster embeds img stretched over the given box.
func (s *svg) raster(img image.Image, x, y, w, h float64) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	fmt.Fprintf(&s.b, `<image x="%.1f" y="%.1f" width="%.1f" height="%.1f" preserveAspectRatio="none" href="data:image/png;base64,%s"/>`+"\n",
		x, y, w, h, base64.StdEncoding.EncodeToString(buf.Bytes()))
}

func (s *svg) raw(f string, a ...any) { fmt.Fprintf(&s.b, f+"\n", a...) }

func (s *svg) save(path string) {
	s.b.WriteString("</svg>\n")
	if err := os.WriteFile(path, []byte(s.b.String()), 0o644); err != nil {
		panic(err)
	}
	fmt.Printf("wrote %s (%d KB)\n", path, len(s.b.String())/1024)
}

// rgb parses #rrggbb.
func rgb(hex string) [3]float64 {
	var r, g, b int
	fmt.Sscanf(hex, "#%02x%02x%02x", &r, &g, &b)
	return [3]float64{float64(r), float64(g), float64(b)}
}

// ramp interpolates between colour stops at t in [0, 1].
func ramp(stops []string, t float64) [3]uint8 {
	t = max(0, min(1, t))
	f := t * float64(len(stops)-1)
	i := min(int(math.Floor(f)), len(stops)-2)
	u := f - float64(i)
	a, b := rgb(stops[i]), rgb(stops[i+1])
	var out [3]uint8
	for k := range 3 {
		out[k] = uint8(math.Round(a[k] + (b[k]-a[k])*u))
	}
	return out
}

// Sequential blue, light to dark, and a blue/grey/red diverging scale.
var (
	seqBlue   = []string{"#eef5fe", "#cce3fd", "#9dc8f7", "#6aabf1", "#338ced", "#2370cd", "#1757ac", "#0e3d7e"}
	seqDark   = []string{"#14171c", "#0e3d7e", "#1b64be", "#338ced", "#84b9f3", "#e6f1fd"}
	diverging = []string{"#0e3d7e", "#2370cd", "#84b9f3", "#efefef", "#f2a0a0", "#ec4647", "#9e1c1d"}
)

func hexOf(c [3]uint8) string { return fmt.Sprintf("#%02x%02x%02x", c[0], c[1], c[2]) }

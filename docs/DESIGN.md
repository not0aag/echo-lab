# How echo-lab works

This is the long version of the README's "How it works", with the equations. Everything here is
what the code does today (milestone 1). Where the model is a simplification, it says so.

## Units and frames

Metres, seconds, Hz. A scene is a local right-handed frame with Z up; a scene may carry a
geographic origin, but the engine never sees latitude or longitude. Tolerances live in
`geom/tolerance.go`: 1e-9 m for "is this zero", 1e-7 m for "is this point on that surface", and
1e-5 m for how far a visibility segment is trimmed at each end so it does not report the surface
it starts on.

## From scene to model

A scene is what a person edits: buildings as a footprint and a height, free-standing walls as a
3D polygon, ground as a horizontal polygon. `scene.Compile` turns it into planar *surfaces*, each
a plane plus the triangles that tile it:

- A building of n footprint corners becomes n walls and a roof. The footprint is cleaned first
  (repeated points, closing point and collinear corners removed), checked for self-crossing, and
  wound counter-clockwise so every wall normal points out of the building. The roof is
  ear-clipped.
- A wall polygon must be planar to 1 mm. Its plane comes from Newell's method, which is stable
  for non-convex polygons.
- Every problem is a `Diagnostic` with the object's ID, so a bad building in a city import is
  reported and skipped rather than ending the run.

Building faces and the ground are *one-sided*: they reflect only on the side their normal points
to, because behind them is the inside of a building or the earth. Free-standing walls are
two-sided. Without this, the exhaustive search found "reflections" off the underside of a roof
that slipped past the visibility test at a roof edge.

## Ray queries: the BVH

`internal/bvh` is a bounding volume hierarchy over the triangles, built top down. At each node
the triangle centroids are dropped into 16 bins along each axis and every bin boundary is priced
with the surface area heuristic,

    cost(split) = C_t + (A_L / A) · N_L · C_i + (A_R / A) · N_R · C_i

where A is a box's surface area and N a triangle count; the cheapest boundary wins, or the node
becomes a leaf if no split beats testing its triangles directly. Nodes are 32 bytes (two float32
corners rounded outward, a child or first-triangle index, a count), stored depth first so the
left child is always the next node. Queries walk a fixed 64-entry stack and visit the nearer
child first, so a closest-hit query allocates nothing (there is a test for that).

The ray-triangle test is Möller-Trumbore, two-sided. Every comparison is written so that a NaN
fails it: the fuzzer found that a zero-length direction produced a NaN distance that the
obvious `if det < eps` form let through.

## Air

Air absorbs high frequencies far more than low ones. The attenuation in dB per metre is the
ISO 9613-1:1993 formula. With T the temperature in kelvin, p the pressure relative to 101.325 kPa,
T0 = 293.15 K and h the molar concentration of water vapour,

    α(f) = 8.686 f² [ 1.84e-11 / p · (T/T0)^½
                     + (T/T0)^(-5/2) ( 0.01275 e^(-2239.1/T) / (f_rO + f²/f_rO)
                                     + 0.1068  e^(-3352/T)   / (f_rN + f²/f_rN) ) ]

    f_rO = p (24 + 4.04e4 h (0.02 + h) / (0.391 + h))
    f_rN = p (T/T0)^(-½) (9 + 280 h e^(-4.170 ((T/T0)^(-⅓) - 1)))

and h follows from relative humidity through the saturation pressure
p_sat / p_r = 10^(-6.8346 (273.16/T)^1.261 + 4.6151). The test compares the code with the 16
legible 10 °C values in the standard's own Table 1 (from its public preview); all are within
1.3 %. One web copy of this formula has −1/3 where the standard has −1/2 in the f_rN prefactor;
the code follows the standard.

Each octave band uses the value at its nominal centre. That overstates the loss at the bottom of
a band and understates it at the top; over street-scale distances it matters only in the 8 kHz
band.

The speed of sound is c = 343.2 √(T / 293.15) m/s.

## Paths

The model is geometrical acoustics: sound travels in straight lines and reflects off flat
surfaces like light off a mirror. Each path carries energy per octave band and no phase.

**Direct path.** Unblocked if the BVH finds nothing on the segment from source to listener. Its
energy, relative to the same source 1 m away in free air, is

    G_b = 10^(-α_b L / 10) / max(L, L_min)²

L_min (0.1 m) stops the level going to infinity when the listener sits on the source.

**Reflections: image sources.** To reflect off a plane, mirror the source in it; the reflected
path is then a straight line from that *image source* to the listener, and its length is the
distance between them. For a sequence of surfaces s_1 … s_n, mirror n times:

    I_0 = S,   I_k = I_{k-1} − 2 (N_k · I_{k-1} − d_k) N_k

A sequence is a real path only if, walking back from the listener, each reflection point lands
on its surface:

1. P_{n+1} = R. For k = n … 1, P_k is where the segment from P_{k+1} to I_k crosses plane k.
   It must cross strictly (the two ends on opposite sides) and P_k must be inside one of the
   surface's triangles.
2. Every segment S → P_1 → … → P_n → R must be unblocked.
3. Each image must sit on a reflecting side of its surface.

The energy is the direct-path formula with L = |I_n − R|, multiplied by (1 − a_b) for every
surface hit, where a_b is the material's absorption in band b.

**Finding sequences.** Two strategies, both checked exactly with the steps above:

- *Exhaustive* tries every sequence up to the maximum order, never the same surface twice in a
  row. It prunes with a bound that holds for any listener: a path through image I_k reflects next
  at some point P of surface k+1, and its remaining unfolded length is at least |I_k − P|, so a
  surface whose bounding box is more than the length limit from I_k can be skipped with every
  sequence after it. It is complete and is what the guided search is tested against, but it
  grows as (number of surfaces)^order.
- *Guided* traces 20 000 rays, spread evenly over the sphere with a Fibonacci lattice, bouncing
  them specularly and recording the surface sequence each one follows. Every prefix is a
  candidate. A ray that reaches some point after bouncing off walls A then B proves the beam of
  sequence (A, B) is not empty; whether it contains a given listener is then decided exactly.
  The guided search can only miss paths, never invent them. On the example street it found all
  7 350 of the exhaustive search's paths over a 2 m listener grid (the figures program prints
  this), but a small, distant surface can be missed by every ray.

Candidates depend only on the source, so a grid of listeners shares one set.

Both strategies satisfy reciprocity (swapping source and listener gives the same paths, reversed,
with the same lengths and gains), which is tested on a street at order 3.

## Impulse responses

An impulse response is what the listener hears when the source makes a single click. Each path
arrives at time t = L / c with pressure amplitude √G_b in band b.

To turn eight band amplitudes into a waveform, `ir` uses a bank of linear-phase filters. Let
LP_e(t) be a Blackman-windowed ideal lowpass with cutoff e,

    LP_e(t) = (2e / f_s) sinc(2e t / f_s) w(t)

evaluated at t samples from its centre. With band edges e_0 < … < e_6 at the octave boundaries
and e_7 = f_s / 2, band b's filter is LP_{e_b} − LP_{e_{b-1}} (with LP_{e_-1} = 0). These
telescope: the eight bands sum to LP_{f_s/2}, a band-limited impulse, so a path with the same gain
in every band produces exactly one clean click. A path with amplitudes a_b becomes

    Σ_b a_b (LP_{e_b} − LP_{e_{b-1}}) = Σ_b (a_b − a_{b+1}) LP_{e_b}

which costs one lowpass per band edge. Because LP is evaluated as a continuous function, the
click is placed at the path's exact fractional arrival time, not the nearest sample. Filters are
about 4 400 taps at 48 kHz, which gives a transition about 60 Hz wide: enough to keep the 63 and
125 Hz bands apart, at the cost of 46 ms of ringing either side of each arrival.

## Convolution

Rendering a dry recording through a scene is a convolution with the impulse response. `dsp` has
four implementations, all tested against each other:

- Direct, the textbook double loop; the reference.
- FFT, one transform the size of the whole result.
- Overlap-add, fixed-size blocks, each convolved by FFT and the tails added.
- Uniformly partitioned overlap-save, for streaming. The filter is cut into block-sized pieces
  held as spectra; each input block is transformed once and multiplied with every piece through
  a delay line of past input spectra. Latency is one block whatever the filter length, and the
  steady state allocates nothing.

The FFT is an iterative radix-2 transform with precomputed twiddles and bit reversal. It is
tested against a direct DFT.

## Grids

`sim.Run` computes every cell of a listener grid for one source. Rows are handed to a pool of
goroutines over an unbuffered channel; the feeder stops on context cancellation and the workers
drain. Each cell is written by exactly one worker into its own slot, so the result does not
depend on the number of workers (tested with 1 and 8, and under the race detector).

## What is not modelled yet

- Diffraction. A listener with no line of sight and no reflection gets nothing. Real sound bends
  round building corners and over barriers; that is milestone 2 (uniform theory of diffraction
  or the Biot-Tolstoy-Medwin edge model).
- Scattering. Every reflection is perfectly specular. Real facades scatter part of the energy.
- Phase and interference. Paths add as energies. Near the ground at low frequencies, the real
  direct and ground-reflected waves interfere, and that is not captured.
- Ground impedance. The ground is a rigid-ish surface with octave-band absorption, not a porous
  layer with an impedance. Grass and soil are not offered as materials for that reason.
- Wind and temperature gradients, which bend sound over long distances.
- Source directivity. Every source radiates equally in all directions.

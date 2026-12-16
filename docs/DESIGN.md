# How echo-lab works

This is the long version of the README's "How it works", with the equations. Everything here is
what the code does today (milestone 2). Where the model is a simplification, it says so.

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
  6 668 of the exhaustive search's reflected paths over a 2 m listener grid (the figures program
  prints this), but a small, distant surface can be missed by every ray.

Candidates depend only on the source, so a grid of listeners shares one set.

Both strategies satisfy reciprocity (swapping source and listener gives the same paths, reversed,
with the same lengths and gains), which is tested on a street at order 3.

## Bending round edges

A listener behind a building still hears the street. Some of the sound bends over the roof or
round a corner, more of it at low pitch than at high. echo-lab models this with the screening
formula from ISO 9613-2, applied to the shortest route over one or two edges.

**Which edges.** `scene.Compile` lists them. A building gives every roof edge and every
*convex* vertical corner (a concave corner faces into the building's own notch, and a path
round it would pass through the walls on either side). A free-standing wall gives every polygon
edge except one lying along its lowest point, which is where it meets the ground. Edges carry
readable labels: `roof 2-3`, `corner 4`, `top 3-4`, `end 2-3`.

**When.** Only when the direct line is blocked. The candidate edges are the edges of the objects
that block it: the solver walks the blocked segment hit by hit and collects their owners. That
keeps a city grid from trying every edge in the scene for every listener.

**The route.** Sound over an edge takes the shortest path that touches it. At that point the
path makes the same angle with the edge on the way in and on the way out (Keller's law, the
edge version of the law of reflection).

- One edge: unfold the two legs into a plane, and the touching point is where the straight line
  between the unfolded ends crosses the edge. Closed form, in `edgePoint`.
- Two edges: the length is a smooth function of the two positions along the edges. Two sweeps
  of the one-edge solution give a starting point, then Newton's method with the exact 2×2
  Hessian runs until a step moves the points by less than 1e-11 m, for at most 50 steps. The
  length is convex in the two positions, so there is one minimum. This replaced alternating
  the one-edge solution, which needed up to 200 sweeps and made a 1 m grid of the example street
  more than twice as slow.

A route is rejected if a touching point lies within 1 µm of an edge's end (it would really be
going round the corner, which is a different edge), if any leg is blocked, if the leg between
two edges passes through the inside of a building (tested at its midpoint), or if both edges
belong to the same thin wall, which would let sound run along the wall's face from one end to
the other.

**The level.** With z the extra distance the route travels compared with the straight line, the
screening in band b is

    D_z = 10 lg(3 + (C2/λ_b) C3 z),   C2 = 20

capped at 20 dB for one edge and 25 dB for two. For two edges separated by e,
C3 = (1 + (5λ/e)²) / (1/3 + (5λ/e)²), which tends to 3 as the edges move apart. The path's
energy is the direct-path formula over the *straight-line* distance, times 10^(−D_z/10); its delay
comes from the route's real length. The tests compare D_z with the Kurze-Anderson formula it
descends from: with C2 = 40 they agree within 1 dB for Fresnel numbers from 0.1 to 20.

**Near the shadow edge.** On the lit side, close to the boundary, ISO 9613-2 uses the same
formula with z negative: the direct line clears the edge by less than a Fresnel zone, and the
low bands are still partly screened. The term drops out once the bracket reaches 1, which for
the lowest band (63 Hz) is a clearance of about 0.55 m, so only edges within that reach are
checked. At the boundary both sides give 10 lg 3 = 4.8 dB. Without this, the level would jump
by 4.8 dB where the line of sight is cut; a test raises a listener through the boundary and
checks the step is under 0.01 dB.

**Checks.** Keller's law holds at the touching point in 1 000 random one-edge cases. A path over
a long thin wall matches its analytic length and level. Round a box-shaped building there are
exactly three paths (over the roof, round each side), each of known length. Swapping source and
listener gives the same diffracted paths. And [`validation/barrier.py`](../validation/barrier.py)
finds the touching point by golden-section search and prices it with its own copy of the
formula: for five listeners behind and just above a 4 m wall, the Go and numpy answers agree to
1e-14 m and 1e-13 dB. CI runs it on every push to main and every pull request.

**What it is not.** The ISO formula is an engineering fit for energy, not a wave solution, and
it assumes the ground effect is folded into C2. It is the standard used for outdoor noise
prediction, which is what this tool is for, but near a single edge in open air a wave method
(the uniform theory of diffraction, or Biot-Tolstoy-Medwin) would be more exact. It also leaves
out the standard's meteorological factor K_met, which weakens the screening of long routes to
allow for sound curving down over the edge with the wind behind it. echo-lab models still air,
so K_met is 1.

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

## What it refuses

A tool that reads files and requests should fail with a message, not run out of memory or write
nonsense. Most of these limits were added after a review of the code went looking for inputs
that could do either.

Every coordinate in a scene, including a building's base and top and a ground's height, is
within ±100 km. A footprint has at most 4096 points, because the self-crossing check and the
roof triangulation grow with the square of the corners. Every source and listener needs an id,
and no two sources, or two listeners, may share one. A wall up to 1 mm off flat is accepted and
its corners are moved onto the best-fit plane, so every triangle of it lies on the plane its
reflections use.

The guided search takes at most ten million rays. Either search stops with an error past 2^24
(about 16.8 million) reflection sequences; the largest search in the tests, order 8 exhaustive in
the wave comparison, needs 7 million. Both check their context, so Ctrl-C, or a client closing
its request, stops them. A grid is counted in floating point before anything is allocated, so
one too large to index fails validation instead of panicking in `make`. A wave study runs at
most 2^20 steps, and the free-field run that prices its paths records at most 2^27 samples, both
checked before the wave simulation starts.

A WAV file with a NaN or infinite float sample is refused, since one would turn the whole
rendered file into NaN, and a file decodes to at most 2^27 samples. A band no energy reaches has
a level of minus infinity, which JSON cannot hold, so levels are reported as at least -300 dB
(`band.FloorDB`). Output files are written to a temporary file beside the target and renamed
into place, so an interrupted run leaves the last good file, not half a new one.

## Where the time goes

A CPU profile of `BenchmarkRun` (the 121 by 121 street grid) puts about three quarters of the
time in the diffraction search. A listener in shadow tries every edge of every object that blocks
the line, and every ordered pair of them, and each pair runs a short Newton solve and up to three
visibility rays. A third of the 486,000 pair solves on that grid fail, nearly all of them on two
edges that share a corner, where the shortest route is the corner itself: Newton heads for a
point where the path has no gradient and gives up after 6 to 14 steps, against 3 or 4 for a pair
that converges. Pairs that share a corner can still have a real answer away from it (about 30,000
did on that grid), so they are not skipped.

Four changes came out of the profile, each kept only because the outputs stayed bit for bit the
same (a test hashes every path on both example scenes) and the benchmarks moved:

- edge lengths and unit directions are worked out once in `NewSolver`, not for every pair at every
  listener;
- the spreading loss of a diffracted path depends only on the straight-line distance, so it is
  computed once per listener rather than once per path, which removes half the `math.Pow` calls;
- the inside-the-building test for a two-edge route, a handful of comparisons, runs before the
  visibility rays instead of after them;
- the BVH's box test reads the node's float32 bounds directly instead of first copying them into a
  `geom.AABB`.

Measured on the 4-core VM with base and new test binaries run alternately, eight runs each:
`BenchmarkRun` 23 % faster on one worker and 12 % on four, `BenchmarkDiffraction` 16 to 24 %,
`BenchmarkPaths` 12 to 15 %, and a full `echo-lab grid -step 0.5` of the canyon from 1.76 s to 1.39 s
with byte-identical output.

Profile-guided optimisation was tried with a profile merged from the grid, path, wave, convolution
and impulse benchmarks. The differences were inside the run-to-run noise (between 5 % better and
6 % worse, none significant), so there is no `default.pgo`. Removing the bounds checks from the
wave solver's inner loops made no measurable difference either; that loop is limited by memory,
not by instructions.

The same pass found that `BenchmarkStep` was misleading. It injected one pulse and ran on, so a
setting that ran faster did more steps, reached the stage where float32 fills with subnormal
numbers sooner, and looked slower: float32 with four workers came out behind one worker. It now
restarts from a field of ordinary numbers every 64 steps, and float32 scales from 3.9 ms a step
on one worker to 1.5 ms on four.

## Experiments

An experiment file (`echo-experiment`, version 1) holds a scene, the settings to run it with
(source, listeners, solver limits, air, an optional grid) and a list of named variants. Each
variant is a list of edits applied in order to a copy of the scene: `remove` and `restore` an
object, `add` one, change its `material`, change a building's `height`, or `move` a source or
listener. A removed object stays in the scene with `disabled` set, so restoring it later in the
same list gets back exactly what was there. Each edit names exactly the fields it uses; a stray
field is an error rather than something silently ignored. Every variant is applied and checked
when the file is loaded, so a typo in an ID fails before anything runs.

The decoder reads at most 1 MiB more than the largest scene file, rejects unknown fields and
trailing data, and is fuzzed.

### Matching paths across variants

Surface numbers cannot identify a path, because removing one object renumbers every surface
compiled after it. Paths are matched by route instead: the object ID and a label for each
surface or edge, in order, such as `office wall 3-4 → terrace-3 wall 1-2` or `round barrier top
3-4`. Labels come from the object's own outline (`wall i-j` between vertices i and j, `roof`,
`top` for the ground, `face` for a free-standing wall; edges are `roof i-j`, `corner i`, `top
i-j`, `end i-j`). Two paths with the same route are the same path; it counts as changed if its
level, averaged over the bands, moves by more than 0.05 dB or its length by more than 1 mm. A
test removes the object compiled first and checks that the comparison reports nothing.

On a grid, a cell is quieter or louder if its overall level moves by more than 0.5 dB, and
gained or lost if it has paths in only one of the two variants.

### Reproducing a result

`experiment run` stores per listener the number of paths of each kind, the band and overall
levels and the first arrival, and per grid the counts and the median level, together with the
SHA-256 of each variant's scene and the module version, commit, dirty flag and Go version of the
build. `experiment check` recomputes all of it and reports every value that differs. Levels may
differ by up to 1e-6 dB, which leaves room for fused multiply-add and maths library differences
between CPUs; counts and hashes must match exactly. CI checks the example on Linux, macOS and
Windows.

Nothing in the file refers to the machine it was made on: no paths, no user names, no audio.
The A/B audio from `compare` is written to files you name and never stored in the experiment.

## The local server

`echo-lab serve` is a standard library `net/http` server meant for a browser on the same machine.

| Method and path | What it does |
|---|---|
| `GET /api/version` | The build: module version, commit, Go version |
| `POST /api/scenes` | Store a scene (JSON body); returns its ID and a summary |
| `GET /api/scenes`, `GET /api/scenes/{id}` | Summaries of stored scenes |
| `GET /api/scenes/{id}/scene` | The stored scene file |
| `POST /api/scenes/{id}/paths` | Paths to a listener ID or any position |
| `POST /api/scenes/{id}/impulse` | The impulse response as a WAV file |
| `POST /api/scenes/{id}/render` | A dry WAV in the body, played through the scene |
| `POST /api/jobs` | Start a grid, experiment or compare job |
| `GET /api/jobs`, `GET /api/jobs/{id}` | Job statuses |
| `GET /api/jobs/{id}/events` | Server-sent events until the job ends |
| `DELETE /api/jobs/{id}` | Cancel a job |
| `GET /api/jobs/{id}/result` | The level map, experiment file or comparison |
| `GET /api/jobs/{id}/map.png` | A grid job's level map as a picture |
| `POST /api/scenes/{id}/listen` | A synthetic clap at the source, heard at a listener, as a WAV file |
| `GET /api/examples`, `GET /api/examples/{name}` | The example scenes built into the binary |
| `GET /` and the page's files | The browser page, when the binary was built with it |

Request bodies use the same names as experiment files (`source`, `solver`, `air`, `grid`), and
anything left out keeps the engine default. Unknown fields, and fields that do not apply to the
kind of job asked for, are errors. Every error is `{"error": {"code": ..., "message": ...}}` with
a stable code and a sentence for people.

### The map picture and the clap

`map.png` draws a finished grid north up, one pixel per cell, on the same sequential blue scale
as the figures, with `theme=dark` for the dark page and `lo` and `hi` in dB to fix the ends of the
scale (by default -65 to -15 dB, the range the colour bar shows). Cells that no path reaches are
transparent, so the page shows its own hatching through them. The scale lives in
`internal/colour`, and a Go test reads the page's TypeScript to check that its copy of the stops
and the range is the same.

`listen` convolves a synthetic hand clap with the impulse response at the listener and scales it
to a peak of 0.5. Spreading alone puts a listener 60 m away 36 dB below the level at 1 m, which
would be too quiet to play, so the gain is reported in an `Echo-Gain-dB` header. With `"dry":
true` it returns the clap alone, scaled the same way; the difference between the two gains is
how much quieter the street makes it, and the page says so next to the play button.

### The page

The page is TypeScript in `web/src`, bundled by esbuild into `web/dist`, which is committed and
embedded with `go:embed`. A Go build therefore needs no Node, and CI checks that the committed
bundle matches its source. Files are served from an `fs.FS` with a fixed table of content types,
because the platform's MIME table differs: on the Windows CI runners `.js` came out as
`application/javascript`. Anything not in the table is a JSON 404.

The page's responses carry their own content security policy: scripts, styles, fonts and
fetches from the same origin only, images also from `blob:` and `data:` URLs and audio from
`blob:` URLs, no frames, no forms,
no base URL. There is no inline script, style attribute or event handler, which a Go test checks
on the built HTML. API responses keep `default-src 'none'`.

Dragging the listener sends at most one paths request at a time. A move made while one is in
flight sets a flag, and the newest position is sent when the reply arrives, so a fast drag costs
one request per round trip rather than one per pointer event. The level map runs as a job keyed
`map`, so asking again replaces the old job instead of queuing behind it. An event stream that
drops before the job ends is reopened up to five times. Every event is the whole status with its
sequence number, so the page skips anything it has already seen and loses nothing.

### Who may talk to it

`serve` refuses to listen anywhere but a loopback address. That is not enough on its own: a
web page on another site can make the browser send requests to 127.0.0.1, and a page whose own
domain resolves to 127.0.0.1 (DNS rebinding) even counts as same-origin to the browser. So every
request must name `localhost` or a loopback IP in its Host header, which a rebinding page cannot
fake, and `http.CrossOriginProtection` refuses state-changing requests marked as coming from
another site. JSON endpoints also insist on `Content-Type: application/json`, which a plain form
cannot send. No response carries CORS headers, so other sites cannot read results either.
Responses are `no-store` and carry a `default-src 'none'` content security policy.

### Limits

| What | Limit |
|---|---|
| Scene body | 16 MiB |
| Experiment job body | 17 MiB |
| Other JSON bodies | 64 KiB |
| Audio to render | 32 MiB and 60 s |
| Reflections per path | 4 (the engine allows 8) |
| Guided search rays | 200 000 |
| Grid cells, per variant | 250 000 |
| Variants per experiment job | 16 |
| Stored scenes | 16, least recently used dropped first |
| Jobs computing at once | 1 by default (`-jobs`) |
| Jobs waiting | 8; more get 429 with `Retry-After` |
| Jobs remembered | 32, oldest finished dropped first |

Quick requests share two slots, so a burst of them waits instead of piling onto the CPU, and a
client that gives up while waiting costs nothing. Header, read, write and idle timeouts are set on
the `http.Server`; event streams lift the write timeout and set a short deadline per event
instead.

### Jobs

A job is a function of a context and a progress callback. A fixed pool of workers takes jobs
from a queue in order; a `sync.Cond` wakes them, because a cancelled job has to leave the queue
at once and a channel cannot drop an item from its middle. Each job has a context with a cause,
so its status can say why it stopped: `cancelled`, `replaced by job ...` or
`the server is shutting down`. A panic inside a job fails that job with the panic's message and
leaves the worker running.

Status changes go through one method that bumps a sequence number and closes a channel, then
replaces it. An event stream waits on that channel, the client going away, server shutdown or a
15 s keep-alive tick, and sends the whole status each time. Updates that arrive while a stream is
writing collapse into one event, so a slow client never builds a backlog. The last event is named
after the final state so that `EventSource` clients know to close rather than reconnect.

A job's `key` names what it is for, such as the level map for the current scene. Submitting a
job with a key cancels every unfinished job with the same key first, so as a listener is dragged
only the newest request runs, and an old one can never finish after a newer one and overwrite it
in the client. The server checks there is room in the queue before cancelling anything,
counting the place a replaced queued job gives back, so a refused job never also stops the one it
was meant to replace. A finished job drops the closure that held its inputs and keeps only its
result.

Shutdown cancels every job, wakes every stream through a shared channel, waits for running jobs
to return and then lets `http.Server.Shutdown` finish. A grid notices cancellation between rows.

## Importing OpenStreetMap

Package `osm` reads an Overpass API response made with `out geom;`, which inlines every node's
position into the ways and relations, so no separate node lookup is needed.

### What counts as a building

Closed ways tagged `building` or `building:part`, and multipolygon relations with either tag.
A relation's outer boundary is often split over several ways; they are joined end to end, in
either direction, until each ring closes. Rings that never close are counted and dropped.
Inner rings, courtyards, are counted and filled in, because a scene building is one outline.

OpenStreetMap's Simple 3D Buildings scheme draws a complex building twice: an outline for 2D
maps and a set of parts for 3D. When the centre of any part falls inside an outline, the
outline is left out, otherwise the tower would be a solid block as tall as its tallest part.

### Heights

| Tag | Use |
|---|---|
| `height`, `min_height` | Metres to the top and to the bottom; `12`, `12 m`, `40'`, `40 ft` and `12'6"` are read |
| `building:levels` | Storeys above the ground, 3 m each, when there is no height |
| `building:min_level` | Storeys skipped below a part, for bridges and overhangs |
| neither | The `-height` default, and counted so the user knows how many |

A height below the base is ignored rather than turning the building inside out. Roofs are
flat at the top height. Materials come from `building:facade:material` or `building:material`
where they name brick, concrete or stone, glass, wood or marble; anything else gets the default.

### Coordinates

Positions are projected onto the plane that touches the WGS84 ellipsoid at the origin: each
point goes to Earth-centred coordinates, then onto the local east and north directions, and
height above the ellipsoid is dropped. Over a kilometre the plane departs from the surface by
d²/2R, under 8 cm, and distances on it differ from distances on the ground by about a part in a
hundred million, far below how well buildings are mapped. A test checks a kilometre along the
meridian against the meridian arc series in Snyder (1987) to a millimetre. Corners further than
10 km from the origin are rejected, since no street study needs them and the flat plane would
start to bend distances. The scene records the origin and `"crs": "enu"`.

Coordinates are rounded to centimetres, and corners closer than 5 cm to the previous one are
merged. Each building is then compiled on its own; one the scene compiler refuses, usually
because its outline crosses itself, is counted and dropped so that one mapping slip does not
stop a district loading.

### Licence

OpenStreetMap data is under the Open Database License 1.0. Producing a scene from it makes a
derived database, which has to stay under the ODbL if shared, and anything shown from it needs
"© OpenStreetMap contributors". The importer puts that notice in the scene's provenance, the
command prints it, and the `toronto` workflow adds an attribution file to its download. Nothing
downloaded is committed.

## The wave solver

Package `wave` solves the 2D acoustic wave equation, so that the ray engine has something to be
measured against that does not share its assumptions.

### Scheme

Pressure p sits at cell centres, the x velocity on vertical faces and the y velocity on
horizontal faces, and the two are updated half a step apart (Yee, 1966). Storing velocity as
u = ρc·v makes both updates the same shape:

```
u_x(i+½, j) -= S · (p(i+1, j) - p(i, j))
u_y(i, j+½) -= S · (p(i, j+1) - p(i, j))
p(i, j)     -= S · (u_x(i+½, j) - u_x(i-½, j) + u_y(i, j+½) - u_y(i, j-½))
```

with S = c·Δt/Δx the Courant number. The scheme is second order in space and time and stable
for S ≤ 1/√2; the default is 0.6. With ten cells per wavelength, waves along the grid axes
travel about 1 % slow and waves along the diagonals about 0.2 % slow. `MaxFrequency(dx, 10)` is the guide, and `echo-lab waves` plays a pulse peaking at a
third of that, so almost all of its spectrum is resolved.

A rigid cell holds the velocity on all four of its faces at zero. Buildings mark every cell
whose centre is inside the footprint. A wall is a line in plan, so it marks every cell its
slice passes through, sampled every quarter cell. Open cells exchange sound only through a
shared face, so solid cells that touch at a corner are enough, and a wall at any angle seals (`TestThinWallSeals` floods one
side and checks the other stays dry).

The source is soft: its value is added to the pressure of one cell each step, which leaves the
cell free to pass waves through.

### The absorbing layer

The grid is surrounded by a perfectly matched layer (Berenger, 1994). Pressure is split into
p = p_x + p_y everywhere, each part driven only by the velocity difference along its own axis,
and inside the layer each part and its velocity are damped by σ(d) that rises as the square of
depth d:

```
σ(d) = σ_max · (d/m)²,    σ_max = 3·S·ln(1/R) / (2m)   (per step)
```

for a layer m cells thick designed to reflect R at normal incidence. `Study` uses m = 20 and
R = 1e-6. The damping is averaged over the step, which puts (1 - σ/2)/(1 + σ/2) on the old value and
keeps the update stable however large σ gets. Splitting
everywhere rather than only in the layer costs one extra array and lets one loop serve every
cell. `TestLayerAbsorbs` compares a grid with the layer against one big enough that its edges do
not matter: the layer sends back 101 dB less than the pulse.

### Checking it

- A pulse in open air and the same pulse off a rigid wall are compared with the exact 2D
  solution, a convolution of the Ricker pulse with the 2D Green's function, integrated
  numerically. The error falls by 4.03 and 3.97 times when the cells halve.
- With no layer the discrete energy, p² plus the product of the velocities half a step either
  side, is constant to 1e-10 over 3000 steps at the stability limit.
- Swapping source and listener round an obstacle gives the same recording to rounding.
- One to four workers give bit-identical fields. Rows are split between goroutines, and each
  half-step finishes before the next starts.

### Comparing with the rays

`Study` takes a horizontal slice at height z. Every building and wall the slice cuts becomes a
column far taller than any path is long, and the slice is moved to the middle of it, so the ray
engine's paths stay level and it sees the same 2D world the grid does. Materials are ignored;
both sides are rigid.

The ray engine gives paths, not waveforms. Each path is turned into one by playing the same pulse
through the same grid in open space and reading it off at the path's unfolded length: a free-field
run in a strip a few hundred cells long, recorded along its axis, then interpolated in radius
(`FreeField`). Using the grid's own response rather than the exact one means the comparison is
not biased by the grid's dispersion, apart from its dependence on direction. The strip is closed
by the layer and kept wide, because the layer reflects most at grazing angles. A test finds it
within 1e-5 of the peak of an open grid's recording.

In a room with square corners, image sources are exact. There the difference between the
two falls from -27.7 to -40.3 dB below the wave solution as the cells go from 5 to 2.5 cm, as a
second order scheme should. In the canyon the difference levels off near -7 dB (-6.8 at 10 cm,
-7.3 at 5 cm with an 80 Hz pulse), so it is not grid error. The exhaustive search to five
reflections finds the same 14 paths as the guided one, so it is not a missed path either. In a
street of the same width with no gaps or ends in reach, it is -22 dB. What is left is
scattering off the outside corners, which the engine only models when the straight line is
blocked.

### 32-bit floats

The fields can be float32 or float64. float32 halves the memory traffic and in `BenchmarkStep`
is about 15 % faster per step on one core, but ahead of an expanding wavefront the scheme leaves a numerical
precursor that decays to tiny values, and in float32 these become subnormal numbers, which x86
processors handle far more slowly. A benchmark of a pulse spreading over a 512 by 512 grid
measured float32 at 3 to 4 times the cost per cell of float64, and the canyon run took more than six times as long. `Study` uses float64.

## What is not modelled yet

- Sound that reflects and then bends, or bends round more than two edges. Diffraction is only
  tried on the way straight from source to listener, so the edges of the reflected beams in the
  level map are still sharp, and a few cells that would need three edges hear nothing.
- Scattering. Every reflection is perfectly specular. Real facades scatter part of the energy.
- Scattering off outside corners when the straight line is clear. The wave solver puts it at
  about a fifth of the energy at the cafe in the example canyon at 80 Hz, less at higher
  frequencies.
- Phase and interference. Paths add as energies. Near the ground at low frequencies, the real
  direct and ground-reflected waves interfere, and that is not captured.
- Ground impedance. The ground is a rigid-ish surface with octave-band absorption, not a porous
  layer with an impedance. Grass and soil are not offered as materials for that reason.
- Wind and temperature gradients, which bend sound over long distances.
- Source directivity. Every source radiates equally in all directions.

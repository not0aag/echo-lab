<p align="center">
  <img src="docs/images/banner.svg" alt="echo-lab: sound paths drawn through an invented street, coloured by how many times each one bounced" width="100%">
</p>

<p align="center">
  <a href="https://github.com/not0aag/echo-lab/actions/workflows/ci.yml"><img src="https://github.com/not0aag/echo-lab/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go&logoColor=white" alt="Go 1.26 or newer"></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/dependencies-none-2ea44f" alt="No dependencies outside the Go standard library"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/licence-MIT-blue" alt="MIT licence"></a>
</p>

<p align="center">
  <img src="docs/images/stats.svg" alt="63 of 63 room echoes match an independent numpy model; ray queries 50 times faster than testing every triangle; streaming convolution at 70 times real time; 14,641 listener positions mapped in 19 ms on 4 cores" width="100%">
</p>

echo-lab works out how sound gets from one place to another in a street: the direct line, every
bounce off a wall, a window or the pavement, and how much of it the air eats on the way. From
those paths it builds the impulse response you would record at the listener, plays any dry
recording through it, and maps how loud a source is everywhere in the street at once.

It is written in Go with nothing but the standard library. The geometry, the ray tracing
structure, the FFT, the convolution, the WAV reader and writer and the filter bank are all here,
and all of them are tested against something independent.

<p align="center">
  <img src="docs/images/paths.svg" alt="Plan view of the invented street canyon. Fifteen paths join a busker and a cafe: one direct line, three with one reflection, five with two and six with three, bouncing between the terraces, the office tower and the wooden barrier." width="100%">
</p>

The picture above is the busker and the cafe in [`examples/canyon.echo.json`](examples/canyon.echo.json),
a street I made up: three brick terraces, a glass office tower, a concrete car park and a wooden
barrier. Every line is a path the solver proved is real, not a ray that happened to land nearby. This one follows up to three bounces.

## Highlights

- Reflections come from image sources: mirror the source in a wall and the reflected path is a
  straight line. Each candidate is checked to land on its surface and to be unblocked, so a
  path either exists or it does not. No ray noise.
- For an 8 by 6 by 3 m room, all 63 echoes up to the third bounce agree with a separate numpy
  implementation in [`validation/crosscheck.py`](validation/crosscheck.py) to 1e-14 m in length
  and 1e-14 dB in level. CI runs it on every push.
- Air absorption follows ISO 9613-1 and is tested against 16 values from the standard's own
  table at 10 °C. All are within 1.3 %.
- The BVH uses a surface area heuristic build, 32-byte nodes and a fixed stack, and a query
  allocates nothing. A closest hit among 10,000 triangles takes 3.3 µs, against 165 µs for
  testing them all.
- The impulse response is built from eight octave filters that add back up to a single clean
  click. They are evaluated as continuous functions, so an echo due at 117.13 ms lands at
  117.13 ms rather than the nearest sample.
- A uniformly partitioned convolver renders a half second reverb in 256-sample blocks at about
  70 times real time, with zero allocations per block.
- A 121 by 121 listener grid fans out over goroutines and gives the same answer with 1 worker or
  8, under the race detector.

## What it makes

<table>
  <tr>
    <td width="50%"><img src="docs/images/heatmap.svg" alt="Level map of the street seen from above. The street between the buildings is loudest near the busker; outside it, sound only reaches narrow beams that escape through gaps or bounce off facades, and the area behind the wooden barrier is quieter."></td>
    <td width="50%"><img src="docs/images/what-if.svg" alt="Difference map with the office tower switched off. The street gets quieter because the glass no longer reflects sound back, a large area south of where the tower stood becomes reachable, and some beams that only existed by bouncing off the tower disappear."></td>
  </tr>
  <tr>
    <td><b>Level map.</b> How loud the busker is at head height, every half metre. The street
    itself is loud; outside it, sound only gets out in beams through the gaps and off the
    facades. Grey means no path at all. Made with <code>echo-lab grid</code>.</td>
    <td><b>What if the tower was not there?</b> The same map with the office switched off,
    minus the original. Of the cells that hear the busker either way, 8,935 get quieter and 5,860
    louder. 13,341 are only reached once the tower is gone, and 2,938 lose their only path.</td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/images/echogram.svg" alt="The impulse response at the cafe. Spikes for the direct sound and the first reflections at 117 to 122 ms, then later reflections at 142, 157, 173, 191, 220, 230 and 241 ms, mostly smaller as they arrive later."></td>
    <td width="50%"><img src="docs/images/bands.svg" alt="Frequency response of the eight octave filters from 63 Hz to 8 kHz. Each is a smooth hump, and their sum is a flat line at 0 dB."></td>
  </tr>
  <tr>
    <td><b>Impulse response at the cafe.</b> What a microphone at the cafe would record if the
    busker clapped once. The direct sound, then every reflection in the order it arrives.</td>
    <td><b>The filter bank.</b> Eight octave filters, each a difference of two lowpasses, so their
    sum telescopes back to a flat line. That is what lets each material soak up some pitches
    more than others without colouring a path that hits nothing.</td>
  </tr>
  <tr>
    <td colspan="2"><img src="docs/images/bvh.svg" alt="Benchmark chart. Time per closest-hit ray query against number of triangles, on log axes. Testing every triangle grows in a straight line; the BVH stays nearly flat, from 0.5 to 5 microseconds between 100 and 100,000 triangles."></td>
  </tr>
  <tr>
    <td colspan="2"><b>Why the BVH matters.</b> Checking whether a path is blocked means asking
    "does this segment hit anything?" thousands of times. Testing every triangle grows with the
    scene; the BVH barely moves between 100 and 100,000 triangles.</td>
  </tr>
</table>

Every picture on this page is drawn by `go run ./internal/figures` from the example scenes and
the benchmark results in [`docs/benchmarks.txt`](docs/benchmarks.txt). CI redraws them and fails
if any of them changes.

## How it works

A scene is JSON: buildings as a footprint and a height, walls as a polygon, ground as a flat
outline, each with a material. `scene.Compile` turns that into flat surfaces made of triangles,
with walls facing out of each building. A broken building gets a warning with its name and is
skipped, instead of ending the run.

The triangles go into a bounding volume hierarchy, so asking whether a segment is blocked costs a
few microseconds instead of a pass over the whole city.

To find paths, 20,000 rays leave the source evenly in every direction and bounce off whatever
they hit. Each sequence of surfaces a ray visits becomes a candidate, and for each listener every
candidate is checked exactly with image sources. There is also an exhaustive search that tries
every sequence. It is slower but complete, and the tests use it to show that the ray-guided
search found every path in the examples.

Each path then gets a delay from its length and a level per octave band from distance, the
materials it bounced off and the air. The filter bank turns those eight levels into a short
waveform at the exact arrival time, and the waveforms add up to the impulse response.
Convolving a dry recording with it gives what you would hear standing at the listener.

The equations, the pruning argument for the exhaustive search and the filter design are in
[`docs/DESIGN.md`](docs/DESIGN.md).

## Quick start

You need Go 1.26 or newer.

```sh
git clone https://github.com/not0aag/echo-lab
cd echo-lab
go build ./cmd/echo-lab
./echo-lab paths examples/canyon.echo.json -listener cafe
```

```
9 paths from busker to cafe

  order  delay ms  length m  125 Hz dB  1 kHz dB  4 kHz dB                 via
      0    117.13     40.20      -32.1     -32.3     -33.3              direct
      1    117.40     40.29      -32.2     -32.4     -33.4              street
      1    121.69     41.76      -32.5     -32.7     -33.8           terrace-3
      2    121.94     41.85      -32.5     -32.8     -33.9  street → terrace-3
      1    142.27     48.83      -34.3     -34.1     -35.4              office
      2    142.48     48.90      -34.3     -34.2     -35.5     office → street
      2    156.80     53.82      -35.1     -35.1     -36.5  office → terrace-3
      2    173.27     59.47      -36.0     -36.0     -37.6  terrace-2 → office
      2    219.68     75.39      -38.9     -38.4     -40.2    office → barrier
```

Levels are relative to the same source 1 m away in open air. Add `-order 3` for the 15 paths in
the picture at the top. Then hear it:

```sh
./echo-lab signal -kind clap -out clap.wav
./echo-lab render examples/canyon.echo.json -listener balcony -in clap.wav -out balcony.wav
./echo-lab impulse examples/canyon.echo.json -listener cafe -out cafe-ir.wav
./echo-lab grid examples/canyon.echo.json -step 1 -out level.json
```

`render` takes any WAV you have (8, 16, 24 or 32-bit PCM, or float) and mixes it to mono.
`echo-lab help` lists every command, and `echo-lab COMMAND -h` its flags. The higher the
`-order`, the more bounces are followed; the default is 2.

## Engineering notes

There are 67 tests, 3 fuzz targets and 10 benchmarks. The physics tests compare against closed
forms where one exists: the inverse square law in free field, a ground reflection against its
analytic image, two parallel walls up to the fifth bounce, and reciprocity when source and
listener swap places. Every reported path is checked to obey the law of reflection and to be as
long as it claims.

The scene decoder, the ray-triangle test and the WAV reader are fuzzed. The ray-triangle fuzzer
found that a zero-length ray gave a NaN distance that slipped past a `det < eps` check, so every
comparison in that test is now written so that NaN fails it. The WAV reader no longer trusts the
data size a file claims for itself.

The most useful bug was in the ray-guided search, which at first missed paths that bounce off a
roof and then a facade. The exhaustive search was finding "reflections" off the underside of
roofs, which cannot exist. Building faces and the ground are now one-sided, and since then the
guided search has matched the exhaustive one on every example.

CI runs on Linux, macOS and Windows with Go 1.26 and 1.27: gofmt, vet, tests, the race detector,
staticcheck, govulncheck, `go mod tidy` and `go mod verify`, 30 seconds of each fuzzer, the numpy
cross-check, and a check that the README figures still match the code. Actions are pinned to
commit hashes and the workflow can only read the repository.

The benchmarks in [`docs/benchmarks.txt`](docs/benchmarks.txt) were run on a 4-core Intel Xeon
cloud VM with `go test -bench . -benchmem`. Every number on this page comes from that file.

## Limitations

- Sound does not bend round corners or over the barrier yet, so a listener with no line of sight
  and no reflection hears nothing. Diffraction is the next milestone.
- Paths add up as energy per octave band with no phase, so there is no interference, and every
  reflection is a perfect mirror with no scattering.
- Sources radiate equally in all directions, the ground is a hard surface with absorption rather
  than porous soil, and there is no wind or temperature gradient.
- Both example scenes are made up. Importing real buildings is planned.
- The ray-guided search found every path in the examples, but a small surface far away can slip
  between its rays. `-search exhaustive` is complete and slower.

## Repository map

| Path | What is in it |
|---|---|
| `geom/` | Vectors, rays, boxes, triangles, planes and the tolerances they share |
| `internal/bvh/` | The bounding volume hierarchy and a brute-force version to test it against |
| `scene/` | The JSON scene format, materials, and compiling objects into surfaces |
| `band/` | The eight octave bands and per-band arithmetic |
| `acoustics/` | Air absorption, speed of sound and the path solver |
| `ir/` | Turning paths into an impulse response |
| `dsp/` | FFT, four kinds of convolution, WAV files, test signals |
| `sim/` | Listener grids computed in parallel |
| `cmd/echo-lab/` | The command line tool |
| `internal/figures/` | Draws every image on this page |
| `validation/` | The numpy cross-check and its test room |
| `examples/` | Two invented scenes |

## Licence

MIT. See [LICENSE](LICENSE).

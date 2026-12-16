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
  <img src="docs/images/stats.svg" alt="63 of 63 room echoes match an independent numpy model; ray queries 49 times faster than testing every triangle; streaming convolution at 62 times real time; 14,641 listener positions mapped in 96 ms on 4 cores" width="100%">
</p>

echo-lab works out how sound gets from one place to another in a street: the direct line, every
bounce off a wall, a window or the pavement, the part that bends over a wall or round a corner,
and how much of it the air eats on the way. From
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
  and 1e-14 dB in level. CI runs it on every push to main and every pull request.
- Air absorption follows ISO 9613-1 and is tested against 16 values from the standard's own
  table at 10 °C. All are within 1.3 %.
- Sound bends over walls and roofs and round building corners, over one edge or two, using the
  screening formula from ISO 9613-2. The route over each edge is the shortest one, found in
  closed form for one edge and by Newton's method for two. A separate numpy model of a 4 m wall
  agrees with it to 1e-13 dB.
- The level is continuous where the line of sight is cut: just inside the lit side, low notes are
  already partly screened, as the standard says, so moving through the shadow edge changes the
  level by less than 0.01 dB.
- The BVH uses a surface area heuristic build, 32-byte nodes and a fixed stack, and a query
  allocates nothing. A closest hit among 10,000 triangles takes 3.2 µs, against 158 µs for
  testing them all.
- The impulse response is built from eight octave filters that add back up to a single clean
  click. They are evaluated as continuous functions, so an echo due at 117.13 ms lands at
  117.13 ms rather than the nearest sample.
- A uniformly partitioned convolver renders a half second reverb in 256-sample blocks at about
  60 times real time, with zero allocations per block.
- A listener grid fans out over goroutines and gives the same answer with 1 worker or 8, under
  the race detector.
- A 2D wave solver measures the ray engine. In a square room the two agree to 40 dB below the
  signal; in the example street the echo paths explain about 80 % of what the cafe hears, and the
  solver shows where the rest comes from.
- An experiment file holds a scene, the settings and a list of changes to try, along with the
  results and the exact build that produced them. `echo-lab experiment check` reruns it and fails
  if any level moved by more than a millionth of a decibel. CI does that on all three systems.

## What it makes

<table>
  <tr>
    <td width="50%"><img src="docs/images/heatmap.svg" alt="Level map of the street seen from above. The street between the buildings is loudest near the busker. Outside it, brighter beams escape through gaps or off facades over a fainter wash of sound that has bent over roofs and round corners. Behind the barrier it is quieter, and two hatched patches behind the garage hear nothing."></td>
    <td width="50%"><img src="docs/images/what-if.svg" alt="Difference map with the office tower switched off. The street gets quieter because the glass no longer reflects sound back, and the large area south of where the tower stood gets much louder because sound no longer has to bend over a 42 m roof to get there."></td>
  </tr>
  <tr>
    <td><b>Level map.</b> How loud the busker is at head height, every half metre. The street
    itself is loud. Outside it, beams get out through the gaps and off the facades, and a fainter
    level bends over the roofs. Hatching means no path within two edges. Made with
    <code>echo-lab grid</code>.</td>
    <td><b>What if the tower was not there?</b> The same map with the office switched off,
    minus the original. Of the cells that hear the busker either way, 11,790 get quieter and 32,904
    louder. 2,440 behind the garage are only reached once the tower is gone, and none lose
    their only path.</td>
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
    <td colspan="2"><img src="docs/images/shadow.svg" alt="Two vertical slices through a 4 m wall with a source 10 m in front of it, at 125 Hz and 4000 Hz. A dashed line marks the line of sight over the top. Behind the wall, the 125 Hz slice stays fairly bright right down to the ground, while the 4000 Hz slice fades to pale blue: high notes are screened much more."></td>
  </tr>
  <tr>
    <td colspan="2"><b>The shadow behind a wall.</b> A slice through the 4 m wall that the numpy
    cross-check uses. Above the dashed line you can see the source; below it, all the sound has
    come over the top. At 125 Hz the wavelength is close to 3 m and the shadow is shallow. At
    4 kHz it is under 9 cm and the shadow is deep.</td>
  </tr>
  <tr>
    <td colspan="2"><img src="docs/images/bvh.svg" alt="Benchmark chart. Time per closest-hit ray query against number of triangles, on log axes. Testing every triangle grows in a straight line; the BVH stays nearly flat, from 0.5 to 6 microseconds between 100 and 100,000 triangles."></td>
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

When a building or a wall blocks the straight line, the solver looks at the edges of whatever is
in the way: roof edges, outside corners, the top and ends of a wall. For each edge, and each
pair of edges, it finds the shortest route that goes over them and checks every leg is clear.
How much quieter that route is depends on how far out of its way the sound has to go compared
with its wavelength, which is why a wall hides a bus engine far less than it hides a whistle.

Each path then gets a delay from its length and a level per octave band from distance, the
materials it bounced off and the air. The filter bank turns those eight levels into a short
waveform at the exact arrival time, and the waveforms add up to the impulse response.
Convolving a dry recording with it gives what you would hear standing at the listener.

The equations, the pruning argument for the exhaustive search and the filter design are in
[`docs/DESIGN.md`](docs/DESIGN.md).

## Rays against waves

Everything above treats sound as rays. That is how outdoor noise maps are made, but it is an
approximation, and the honest way to find out how good it is is to solve the wave equation
itself and compare. `echo-lab waves` does that in a horizontal slice through the scene: every
building and wall the slice cuts becomes a solid column, a short pulse plays at the source, and a
finite-difference solver steps the pressure field forward on a grid of 10 cm cells. The same
slice goes to the ray engine, and each of its paths is played through the same grid in open air,
so the two answers at the listener can be subtracted.

<p align="center">
  <img src="docs/images/waves.svg" alt="Left: the pressure field in the street 198 ms after a pulse, red and blue wavefronts criss-crossing between the buildings and leaking out through the gaps. Right: the signal at the cafe from the wave solver and from the sum of the 14 ray paths, nearly on top of each other for the first 100 ms, and their difference below, small at first and larger later." width="100%">
</p>

In a closed room with square corners, image sources are the exact answer, and the two agree to
40 dB below the signal on a 2.5 cm grid, getting 12 dB closer each time the cells halve. In the
canyon at 80 Hz the 14 echo paths explain about 80 % of the energy at the cafe. The early part
matches; the misses come later. They are sound scattered off the building corners and the
ends of the gaps, which the ray engine only looks at when the direct line is blocked. With the
same pulse in a street whose two rows of buildings run on with no gaps, the paths explain
99 %. A test runs both streets, with a 40 Hz pulse on a coarser grid, on every push to main and
every pull request.

<p align="center">
  <img src="docs/images/waves.gif" alt="Animation of the pressure field in the street canyon: a ring leaves the busker, splits on the facades, and a lattice of reflections fills the street while sound leaks out through the gaps between the terraces and round the ends of the buildings." width="80%">
</p>

```sh
./echo-lab waves examples/canyon.echo.json -freq 80 -gif waves.gif -csv cafe.csv
```

The solver is checked against the exact solution of a pulse in open air and off a rigid wall,
where the error drops by a factor of four each time the cells halve, as it should for a second
order scheme. With no absorbing edge it conserves its own energy to 1e-10 over 3000 steps, and
the absorbing layer round the grid sends back less than -100 dB. A 10 cm grid of the canyon,
1841 by 1341 cells and 2000 steps, takes about 15 seconds on 4 cores.

## Real buildings

`echo-lab import-osm` makes a scene from OpenStreetMap. Give it the JSON the
[Overpass API](https://wiki.openstreetmap.org/wiki/Overpass_API) returns for the buildings in an
area, and say where the source and listener stand:

```sh
./echo-lab import-osm overpass.json -out king-street.echo.json \
    -box 43.6440,-79.3930,43.6480,-79.3870 \
    -source busker=LAT,LON -listener patio=LAT,LON
```

Heights come from each building's `height` tag where a mapper measured one, otherwise from its
number of storeys at 3 m each, otherwise a default you choose, and the importer says how many
of each it used. Towers drawn as several `building:part` shapes are imported as their parts with
the outline left out, so a podium and the tower on it get their own heights. Courtyards are filled in, and a point that lands inside a building is
refused rather than left to hear nothing.

No map data is kept in this repository. The `toronto` workflow, run by hand from the Actions tab,
downloads a box of a few blocks and imports it. Given a source and a listener, it also runs
`paths`, `grid` and `waves` on the scene. It hands everything back as a download that expires
after a week. On its default box, a few blocks of the Entertainment District round John Street,
a run in December 2026 imported 170 buildings, 100 of them parts of larger ones. 17 had a
measured height, 132 a storey count and 21 got the default; the tallest reached 210 m.
OpenStreetMap data is
© OpenStreetMap contributors under the [Open Database License](https://www.openstreetmap.org/copyright).
A scene made from it is a derived database under the same licence, so the importer writes that
notice into the scene file and the workflow adds it to everything it hands back.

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
the picture at the top. Behind the barrier there is no line of sight, so most of what arrives has
bent round it:

```sh
./echo-lab paths examples/canyon.echo.json -listener behind-barrier
```

```
6 paths from busker to behind-barrier

  order  delay ms  length m  125 Hz dB  1 kHz dB  4 kHz dB                    via
      0    190.01     65.21      -42.3     -47.1     -53.7  round barrier top 3-4
      0    192.94     66.22      -46.8     -55.0     -58.2  round barrier end 2-3
      0    194.52     66.76      -48.1     -56.6     -58.2  round barrier end 4-1
      2    217.93     74.79      -38.0     -38.1     -40.0     terrace-2 → office
      2    227.09     77.94      -38.4     -38.5     -40.5     office → terrace-3
      2    282.29     96.88      -39.9     -40.4     -43.1     terrace-3 → garage
```

The path over the top is 11 dB quieter at 4 kHz than at 125 Hz. `-diffraction 0` turns bending off,
`-diffraction 1` allows one edge. Then hear it:

```sh
./echo-lab signal -kind clap -out clap.wav
./echo-lab render examples/canyon.echo.json -listener balcony -in clap.wav -out balcony.wav
./echo-lab impulse examples/canyon.echo.json -listener cafe -out cafe-ir.wav
./echo-lab grid examples/canyon.echo.json -step 1 -out level.json
```

`render` takes any WAV you have (8, 16, 24 or 32-bit PCM, or float) and mixes it to mono.
`echo-lab help` lists every command, and `echo-lab COMMAND -h` its flags. The higher the
`-order`, the more bounces are followed; the default is 2.

## In the browser

```sh
./echo-lab serve -open
```

That starts the engine on your own machine and opens a page that draws the scene from above.
Drag the listener and the paths are recomputed as it moves, each one coloured by how many times
it bounced. Hover a row in the path table to pick that path out on the plan. Compute a level map
at the step you choose and it is laid under the buildings, with progress shown while the grid
runs and a Cancel button. Clap plays a hand clap at the source as it would sound at the listener,
echoes and all. Far away it would be too quiet to hear, so it is turned up, and the page says by
how much compared with the clap heard from 1 m.

<p align="center">
  <img src="docs/images/plan-view.svg" alt="The page's plan view of the invented street: dark building footprints labelled with their heights, a level map in blues underneath, and the paths from the busker to the cafe drawn in teal and orange, with the reflection points marked on the facades." width="100%">
</p>

That picture is drawn by the page's own plan code from a real level map and the cafe's paths,
so it is what the page shows rather than a mock-up. CI redraws it and fails if it changed. The
page opens either example scene or any `.echo.json` file you pick, which is read in the browser
and sent only to the local server. It works in light and dark mode.

The page is TypeScript, bundled with esbuild and embedded into the binary with `go:embed`, so
the one executable is the whole app. There is no inline script or style, and it is served under
a content security policy that only lets it talk to the server it came from. Go does all of the
computing; the browser draws, and plays the clap with Web Audio.

I also built the engine for WebAssembly to see whether the page could run without a server.
It gives the same paths to 1e-9 and the same levels to 0.01 dB, but runs 2 to 4.4 times slower
per core and on one core only, so a level map that takes 0.3 s natively takes about 3 s.
The page stays on the local server. The measurements are in [`docs/wasm.md`](docs/wasm.md).

## Compare two versions of a street

Would a glass screen in front of the cafe keep the busker out? An experiment file answers that
without touching the scene. [`examples/cafe-screen.experiment.json`](examples/cafe-screen.experiment.json)
holds the canyon scene and three variants: as built, a 2.5 m glass screen, and the same screen
4 m tall. Each variant is a short list of changes (add, remove, restore, move, change a material
or a height), applied to a copy of the scene.

```sh
./echo-lab compare examples/cafe-screen.experiment.json
```

```
A  as built: no changes to the scene
B  glass screen: add wall cafe-screen (glass, 2.5 m tall)
both: source busker, up to 2 reflections and 2 edges, guided search, 20 °C, 50 % humidity

cafe: -24.8 dB in A, -33.1 dB in B, 8.2 dB quieter
  only in A  direct                                40.20 m  -32.7 dB
  only in A  street top                            40.29 m  -32.8 dB
  only in A  terrace-3 wall 1-2                    41.76 m  -33.1 dB
  only in A  street top → terrace-3 wall 1-2       41.85 m  -33.3 dB
  only in A  office wall 3-4                       48.83 m  -34.7 dB
  only in A  office wall 3-4 → street top          48.90 m  -34.8 dB
  only in A  terrace-2 wall 1-2 → office wall 3-4  59.47 m  -36.6 dB
  only in B  round cafe-screen top 3-4             40.35 m  -41.1 dB
  only in B  round cafe-screen end 2-3             42.09 m  -47.3 dB
  only in B  round cafe-screen end 4-1             44.19 m  -49.5 dB
  unchanged  2 more paths
...
grid of 20691 cells: 4361 quieter and 346 louder by more than 0.5 dB, 15206 about the same, 0 reached only in B, 157 only in A
```

The screen takes 8.2 dB off at the cafe: the direct line and six reflections are gone, three
weaker paths now come over the top or round its ends, and two reflections off the office tower
miss the screen altogether. Paths are matched by the surfaces they touch, so a
change to one object does not make every other path look new. The 157 cells lost far behind the
garage were reached by a single path that bent round two corners. With the screen in the way it
would need a third edge, which the model does not do yet.

The taller screen is barely worth it:

```sh
./echo-lab compare examples/cafe-screen.experiment.json -a "glass screen" -b "taller screen"
```

```
cafe: -33.1 dB in A, -33.5 dB in B, 0.4 dB quieter
  changed    round cafe-screen top 3-4  41.02 m  -41.1 → -44.9 dB
  unchanged  4 more paths
```

Raising it to 4 m takes almost 4 dB off the path over the top, but the cafe now hears mostly
the two reflections off the office tower, about 36 and 39 dB down, which no screen at the cafe
can stop. Add `-listen cafe -in clap.wav -out cafe` to write
`cafe-a.wav` and `cafe-b.wav` at the same gain and hear the difference, or `-json` for the whole
comparison.

To start your own, `echo-lab experiment new SCENE -out my.experiment.json` writes a file with one
variant, which you edit. `experiment run` simulates every variant and saves the results into the
file, and `experiment check` reruns it and reports anything that moved. The saved file records
the Go version and the commit of the build, never a local path or any audio.

## Local API

`echo-lab serve` runs the engine behind an HTTP API on your own machine. The page above uses
it, and so can anything else. It listens on 127.0.0.1 only, keeps everything in memory and sends
nothing anywhere.

```sh
./echo-lab serve
curl -s -X POST -H 'Content-Type: application/json' \
  --data-binary @examples/canyon.echo.json http://127.0.0.1:8321/api/scenes
```

That returns the scene's ID, a hash of its contents, so sending the same scene twice gives the
same ID. Quick questions are answered straight away: `POST /api/scenes/ID/paths` with
`{"listener": "cafe"}` or `{"position": [10, 6, 1.5]}` returns the paths, and `/impulse` returns
the impulse response as a WAV file. `/listen` returns the clap the page plays. Anything bigger
runs as a job:

```sh
curl -s -X POST -H 'Content-Type: application/json' \
  -d '{"kind": "grid", "scene": "ID", "grid": {"step": 0.5}, "key": "map"}' \
  http://127.0.0.1:8321/api/jobs
curl -N http://127.0.0.1:8321/api/jobs/JOB/events
```

```
id: 4
event: progress
data: {"id":"1c5f9432711105bb","kind":"grid","key":"map","state":"running","stage":"grid","done":2,"total":241,...}
...
id: 244
event: done
data: {"id":"1c5f9432711105bb","kind":"grid","key":"map","state":"done","stage":"grid","done":241,"total":241,...}
```

That grid is 82,181 listener positions and took 1.2 s on the 4-core machine the benchmarks below
came from. Progress arrives as server-sent events, `DELETE` cancels, and `/result` returns the
level map. Experiments and comparisons run the same way and return the experiment file with its
results, or the comparison. A grid job also has `/map.png`, the level map as a picture with
transparent cells where nothing arrives. A job sent with the same `key` as an unfinished one replaces it, so
a front end that resubmits while you drag a listener never leaves old work holding the CPU.

The server refuses requests addressed to any host name but localhost, so a web page cannot reach
it by pointing its own domain at 127.0.0.1. It refuses writes from other sites, caps every
request body, every grid and every queue, and returns errors as JSON with a code and a message.
Ctrl-C cancels running jobs, ends the event streams and shuts down cleanly. The endpoints and
limits are in [`docs/DESIGN.md`](docs/DESIGN.md#the-local-server).

## Engineering notes

There are 147 Go tests, 5 fuzz targets and 13 benchmarks, and 28 tests for the page. The physics tests compare against closed
forms where one exists: the inverse square law in free field, a ground reflection against its
analytic image, two parallel walls up to the fifth bounce, and reciprocity when source and
listener swap places. Every reported path is checked to obey the law of reflection and to be as
long as it claims.

The scene and experiment decoders, the OpenStreetMap importer, the ray-triangle test and the WAV
reader are fuzzed. Within seconds the importer's fuzzer produced a building with a corner
thousands of kilometres away and one whose outline crossed itself; both are now counted
and left out instead of failing the whole import. The
ray-triangle fuzzer found that a zero-length ray gave a NaN distance that slipped past a `det <
eps` check, so every comparison in that test is now written so that NaN fails it. The WAV reader
no longer trusts the data size a file claims for itself.

The most useful bug was in the ray-guided search, which at first missed paths that bounce off a
roof and then a facade. The exhaustive search was finding "reflections" off the underside of
roofs, which cannot exist. Building faces and the ground are now one-sided, and since then the
guided search has matched the exhaustive one on every example.

Diffraction had two of its own. The first level map had hard steps where the line of sight to
the busker was cut, because the direct path switched off and the path over the edge switched on
4.8 dB quieter. ISO 9613-2 already covers the lit side of that boundary, and using it removed the
step. The second was paths that went "round" a building by cutting through it between two of
its edges. Those are now rejected, and a test checks that a box-shaped building has exactly
three ways round it: over the top and past each side.

The server tests drive it over real HTTP. One sends 2,000 grid jobs under one key, as a front end
would while a listener is dragged, and checks that nothing is left queued or running once the
newest finishes and that no goroutines are left behind. Others cancel a job mid-grid, shut the
server down with an event stream open, fill the queue, and make a job panic to check that only
that job fails.

The page's tests start the real server and run the built page in jsdom against it: open a
scene, drag the listener, hover a path, compute a map, switch scenes, play the clap. Others drive
the API from TypeScript, including replacing and cancelling jobs, and check the event stream
parser on input split at every point, the plan drawing, and that the WebAssembly build agrees
with the server. Writing them turned up two bugs in the server. An empty scene had infinite bounds, which
JSON cannot hold, so the upload answered with an empty body. And a job set its state to done a
moment before it stored its result, so a quick client could get an empty result; CI hit that
once, and a test now reproduces it on the old code.

CI runs vet, the tests, a build and a rerun of the saved cafe experiment on Linux, macOS and
Windows with Go 1.26 and 1.27, gofmt everywhere but Windows, and the race detector on Linux. One
Linux job on Go 1.27 runs staticcheck, govulncheck, `go mod tidy` and `go mod verify`, and 30
seconds of each fuzzer; another runs both numpy cross-checks and checks that the README figures
still match the code. The page is type-checked, rebuilt and compared with the committed copy,
and its tests run against a freshly built server. Release builds for Linux on x86-64, macOS on
Apple silicon and Windows on x86-64, the three platforms the tests run on, are made with
GoReleaser and each is started on its own system in CI. Actions are pinned to commit hashes and the workflow can only read the
repository.

The wave solver works in 64-bit floats, though 32 would halve its memory. Ahead of an expanding
wavefront the scheme leaves a numerical precursor that decays to tiny values, and in 32 bits
those become subnormal numbers, which the CPU handles slowly. A benchmark that follows a pulse
spreading across a 512 by 512 grid measured 32-bit steps at between three and four times the
cost of 64-bit ones, and a full canyon run took more than six times as long.

The benchmarks in [`docs/benchmarks.txt`](docs/benchmarks.txt) were run on a 4-core Intel Xeon
cloud VM with `go test -bench . -benchmem`. The speeds in the highlights and the stats card come
from that file.

## Limitations

- Sound bends only on the straight way from source to listener, over at most two edges. A path
  that reflects and then bends is not found, which is why the reflected beams in the level map
  still have sharp sides.
- The bending model is the ISO 9613-2 engineering formula, the one used for outdoor noise
  maps. It is not a wave solution and does not do phase.
- Paths add up as energy per octave band with no phase, so there is no interference, and every
  reflection is a perfect mirror with no scattering.
- Sources radiate equally in all directions, the ground is a hard surface with absorption rather
  than porous soil, and there is no wind or temperature gradient.
- The page needs `echo-lab serve` running. The WebAssembly build works but is too slow on one
  core to replace it, see [`docs/wasm.md`](docs/wasm.md).
- Both example scenes are made up. Real streets come from OpenStreetMap, where heights are only
  as good as the mapping: buildings with no height or storey count get a default, and roofs
  are flat.
- The wave solver is two-dimensional: buildings are infinitely tall rigid columns, so it says
  nothing about roofs, the ground or what materials absorb. It is there to measure the ray
  engine, not to replace it.
- The ray-guided search found every path in the examples, but a small surface far away can slip
  between its rays. `-search exhaustive` is complete and slower.

## Repository map

| Path | What is in it |
|---|---|
| `geom/` | Vectors, rays, boxes, triangles, planes and the tolerances they share |
| `internal/bvh/` | The bounding volume hierarchy and a brute-force version to test it against |
| `scene/` | The JSON scene format, materials, and compiling objects into surfaces |
| `band/` | The eight octave bands and per-band arithmetic |
| `acoustics/` | Air absorption, speed of sound, the path solver and diffraction |
| `ir/` | Turning paths into an impulse response |
| `dsp/` | FFT, four kinds of convolution, WAV files, test signals |
| `sim/` | Listener grids computed in parallel |
| `osm/` | Turning OpenStreetMap buildings into a scene |
| `wave/` | The 2D wave solver, its absorbing layer, and the comparison with the ray engine |
| `internal/wavegif/` | Recording the wave field and turning it into an animation |
| `experiment/` | Experiment files, scene changes, comparisons and the reproduction check |
| `internal/server/` | The local HTTP API, its job queue and event streams |
| `web/` | The browser page in TypeScript, its tests, and the built copy that is embedded |
| `cmd/echo-wasm/` | The engine built for WebAssembly, for the measurements in `docs/wasm.md` |
| `internal/colour/` | The colour scales shared by the figures, the map picture and the page |
| `internal/report/` | The JSON shapes shared by the command line and the API |
| `cmd/echo-lab/` | The command line tool |
| `internal/figures/` | Draws every image on this page |
| `validation/` | The two numpy cross-checks and their test scenes |
| `examples/` | Two invented scenes and the cafe screen experiment, embedded for the page |

## Licence

MIT. See [LICENSE](LICENSE).

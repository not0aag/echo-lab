# The engine in WebAssembly

The question: could the page run the engine itself, compiled to WebAssembly, instead of asking
`echo-lab serve`? It would make a page that works with no install, and dragging the listener
would not need a round trip.

The answer, for now, is no. The wasm build works and gives the same answers as the native one,
but on this engine it is two to four and a half times slower per core and has only one core. A path query
takes longer in wasm than it takes to ask the local server and get the answer back over HTTP. So
the page keeps using the server, and the wasm build stays as a tested experiment in
`cmd/echo-wasm`.

## What was built

`cmd/echo-wasm` is the engine compiled with `GOOS=js GOARCH=wasm`. It puts three functions on
`globalThis.echo`, each taking and returning JSON text:

| Function | Does |
|---|---|
| `echo.open(scene, solver)` | decode and compile a scene once, and build the solver |
| `echo.paths(source, [x, y, z])` | the paths to a point, in the same JSON as `POST /api/scenes/ID/paths` |
| `echo.grid(source, grid)` | a level map, in the same JSON as a grid job's result |

Errors come back as `{"error": "..."}`. A grid is capped at 250,000 cells, the server's default
limit, since there is no way to cancel it once started.

`web/test/wasm.test.ts` loads the module in Node the way a page would (Go's `wasm_exec.js`, then
`WebAssembly.instantiate`) and checks it against a running native server: the same paths to every
listener in both example scenes, with lengths and band levels equal to within one part in 10⁹,
and the same level map to within 0.01 dB. The tiny differences come from maths routines that
have assembly versions on amd64 and pure Go versions on wasm.

## Measurements

Go 1.27.5, Node v22.23.5 (V8, the same engine as Chrome), on the 4-core Xeon VM used for the
other benchmarks. The module was built with `-trimpath -ldflags="-s -w"`.

### Size and start-up

From `cd web && node scripts/wasm-bench.ts`, medians of repeated runs, canyon example:

| | |
|---|---:|
| module size | 4.90 MiB |
| gzip -9 | 1.36 MiB |
| brotli 11 | 0.99 MiB |
| compile the module | 7.89 ms |
| instantiate and start Go | 15.3 ms |
| open the canyon scene | 3.04 ms |
| paths to the café, in wasm | 54.5 ms |
| paths to the café, over HTTP from the native server | 14.0 ms |
| 171 × 121 grid, wasm (one core) | 3082 ms |
| 171 × 121 grid, native server (4 cores, as a job) | 319 ms |

Start-up is not the problem: about a megabyte over the wire and a few tens of milliseconds
before the first call.

A path query is the problem. Most of its time is the guided search that finds candidate paths
(20,000 rays), which is about 10 ms natively and 45 ms in wasm. Asking the server, including the
HTTP round trip, JSON on both sides and a fresh solver, is still about four times faster.

### The engine itself, per core

The same Go benchmarks, run natively with `-cpu 1` and under wasm, six runs each, medians:

| Benchmark | native | wasm | slower by |
|---|---:|---:|---:|
| Paths, guided, order 1 | 3.92 µs | 12.2 µs | 3.1× |
| Paths, guided, order 2 | 9.62 µs | 32.5 µs | 3.4× |
| Paths, guided, order 3 | 15.2 µs | 54.2 µs | 3.6× |
| Candidates, order 2, 20,000 rays | 10.2 ms | 44.5 ms | 4.4× |
| Candidates, order 3, 20,000 rays | 13.4 ms | 58.0 ms | 4.3× |
| Diffraction, 1 edge | 2.60 µs | 9.89 µs | 3.8× |
| Diffraction, 2 edges | 33.6 µs | 74.0 µs | 2.2× |
| Grid run, 1 worker | 288 ms | 769 ms | 2.7× |
| Impulse response synthesis | 5.91 ms | 14.4 ms | 2.4× |
| FFT, n = 1024 | 10.8 µs | 29.7 µs | 2.8× |
| FFT, n = 65536 | 1.28 ms | 2.86 ms | 2.2× |
| Convolution, one FFT | 11.0 ms | 22.8 ms | 2.1× |
| Convolution, overlap-add | 10.8 ms | 22.8 ms | 2.1× |

The geometric mean is 2.9×. The ray tracing loses most, about 4×. The FFT and convolution, which
are long runs of plain arithmetic, lose about 2×.

To run them under wasm, put `$(go env GOROOT)/lib/wasm` on `PATH` so `go test` finds
`go_js_wasm_exec`, and run with a small environment: the runner hands the whole environment to
the program, and `wasm_exec.js` refuses one over its size limit.

```sh
env -i HOME="$HOME" PATH="$(go env GOROOT)/lib/wasm:$PATH" GOOS=js GOARCH=wasm \
  go test ./acoustics -run '^$' -bench 'Paths/guided' -count 6
```

## What would change the answer

A public demo with no install would change it. Then wasm is the only way, and a 50 ms query is
fine for clicking, if not for dragging. The module is ready for that.

Go's wasm port runs on one thread. A grid could be split over Web Workers, each with its own
instance, at the cost of loading the module once per worker.

Dragging would get cheaper with a smaller candidate search: reusing the last position's
candidates while the listener moves a short way would cut most of the per-query cost, natively
too.

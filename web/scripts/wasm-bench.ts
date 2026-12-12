// Measures the WebAssembly build against the native server on the canyon
// example, for docs/wasm.md:
//
//	cd web && node scripts/wasm-bench.ts
//
// It prints a Markdown table. Times are medians of repeated runs on this
// machine; the per-core comparison of the engine itself comes from running
// the Go benchmarks under both targets (see docs/wasm.md).

import { readFileSync } from "node:fs";
import { cpus } from "node:os";
import { brotliCompressSync, constants, gzipSync } from "node:zlib";
import { Client } from "../src/api.ts";
import type { Field } from "../src/types.ts";
import { startServer } from "../test/serve.ts";
import { buildWasm, call, loadEcho } from "./wasm.ts";

const median = (xs: number[]) => {
  const s = [...xs].sort((a, b) => a - b);
  return s[Math.floor(s.length / 2)]!;
};

async function time(n: number, f: () => unknown | Promise<unknown>): Promise<number> {
  const out: number[] = [];
  for (let i = 0; i < n; i++) {
    const t = performance.now();
    await f();
    out.push(performance.now() - t);
  }
  return median(out);
}

const wasmPath = buildWasm();
const bin = readFileSync(wasmPath);
const loaded = await loadEcho(wasmPath);
const { echo } = loaded;
const server = await startServer();
try {
  const c = new Client(server.base);
  const scene = await c.example("canyon");
  const text = JSON.stringify(scene);
  const info = await c.upload(scene);
  const cafe = JSON.stringify(scene.listeners!.find((l) => l.id === "cafe")!.position);

  const openMS = await time(20, () => call(echo.open(text)));
  const wasmPaths = await time(200, () => call(echo.paths("busker", cafe)));
  const httpPaths = await time(200, () => c.paths(info.id, "busker", { listener: "cafe" }));

  const job = await c.grid(info.id, { step: 1 });
  await c.watch(job.id, () => {});
  const f = await c.result<Field>(job.id);
  const g = JSON.stringify({ min: f.min, max: [f.min[0] + (f.nx - 1), f.min[1] + (f.ny - 1)], step: 1, height_m: f.height });
  const wasmGrid = await time(3, () => call(echo.grid("busker", g)));
  const nativeGrid = await time(3, async () => {
    const j = await c.grid(info.id, { step: 1 });
    await c.watch(j.id, () => {});
  });

  const kb = (n: number) => `${(n / 1024 / 1024).toFixed(2)} MiB`;
  const ms = (n: number) => (n >= 100 ? n.toFixed(0) : n >= 10 ? n.toFixed(1) : n.toFixed(2)) + " ms";
  const rows: [string, string][] = [
    ["module size", kb(bin.length)],
    ["gzip -9", kb(gzipSync(bin, { level: 9 }).length)],
    ["brotli 11", kb(brotliCompressSync(bin, { params: { [constants.BROTLI_PARAM_QUALITY]: 11 } }).length)],
    ["compile the module", ms(loaded.compileMS)],
    ["instantiate and start Go", ms(loaded.startMS)],
    ["open the canyon scene", ms(openMS)],
    ["paths to the café, in wasm", ms(wasmPaths)],
    ["paths to the café, over HTTP from the native server", ms(httpPaths)],
    [`${f.nx} × ${f.ny} grid, wasm (one core)`, ms(wasmGrid)],
    [`${f.nx} × ${f.ny} grid, native server (${cpus().length} cores, as a job)`, ms(nativeGrid)],
  ];
  console.log(`Node ${process.version}, ${cpus()[0]?.model ?? "unknown CPU"}\n`);
  console.log("| | |\n|---|---:|");
  for (const [k, v] of rows) console.log(`| ${k} | ${v} |`);
} finally {
  server.stop();
}

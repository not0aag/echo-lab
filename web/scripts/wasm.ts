// Loads cmd/echo-wasm in Node the way a page would: Go's wasm_exec.js,
// then WebAssembly.instantiate. Shared by the wasm test and benchmark.

import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

/** The functions cmd/echo-wasm puts on globalThis.echo. Each takes and returns JSON text. */
export interface Echo {
  open(scene: string, solver?: string): string;
  paths(source: string, position: string): string;
  grid(source: string, grid: string): string;
}

export interface Loaded {
  echo: Echo;
  bytes: number;
  /** Milliseconds to compile the module. */
  compileMS: number;
  /** Milliseconds from instantiating to the functions being ready. */
  startMS: number;
}

const root = new URL("../..", import.meta.url);

function goEnv(name: string): string {
  return execFileSync("go", ["env", name], { cwd: root, encoding: "utf8" }).trim();
}

/** Builds cmd/echo-wasm into a temporary directory, unless ECHO_WASM names one. */
export function buildWasm(): string {
  if (process.env.ECHO_WASM) return process.env.ECHO_WASM;
  const out = join(mkdtempSync(join(tmpdir(), "echo-wasm-")), "echo.wasm");
  execFileSync("go", ["build", "-trimpath", "-ldflags=-s -w", "-o", out, "./cmd/echo-wasm"], {
    cwd: root,
    env: { ...process.env, GOOS: "js", GOARCH: "wasm" },
    stdio: "inherit",
  });
  return out;
}

export async function loadEcho(wasmPath: string): Promise<Loaded> {
  const g = globalThis as unknown as { Go?: new () => { importObject: WebAssembly.Imports; run(i: WebAssembly.Instance): Promise<void> }; echo?: Echo };
  if (!g.Go) {
    const execJS = readFileSync(join(goEnv("GOROOT"), "lib", "wasm", "wasm_exec.js"), "utf8");
    (0, eval)(execJS);
  }
  const bytes = readFileSync(wasmPath);
  let t = performance.now();
  const mod = await WebAssembly.compile(bytes);
  const compileMS = performance.now() - t;
  t = performance.now();
  const go = new g.Go!();
  const inst = await WebAssembly.instantiate(mod, go.importObject);
  void go.run(inst);
  // main sets globalThis.echo before it blocks, and run returns control
  // to the event loop at that point.
  while (!g.echo) await new Promise((r) => setTimeout(r, 0));
  const startMS = performance.now() - t;
  return { echo: g.echo, bytes: bytes.length, compileMS, startMS };
}

/** Calls an echo function and throws its error, if it returned one. */
export function call<T>(text: string): T {
  const v = JSON.parse(text) as T & { error?: string };
  if (typeof v === "object" && v !== null && "error" in v && typeof v.error === "string") throw new Error(v.error);
  return v;
}

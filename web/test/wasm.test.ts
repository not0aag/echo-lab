// The WebAssembly build must agree with the native engine. The server is
// the reference; small differences in the last bits are allowed, since the
// two builds use different maths routines for some functions.

import assert from "node:assert/strict";
import { after, before, test } from "node:test";
import { Client } from "../src/api.ts";
import type { Field, PathList, SceneInfo } from "../src/types.ts";
import { buildWasm, call, loadEcho } from "../scripts/wasm.ts";
import type { Echo } from "../scripts/wasm.ts";
import { startServer } from "./serve.ts";

let client: Client;
let echo: Echo;
let stop = () => {};

before(async () => {
  const s = await startServer();
  stop = s.stop;
  client = new Client(s.base);
  echo = (await loadEcho(buildWasm())).echo;
});

after(() => stop());

const close = (a: number, b: number, what: string) =>
  assert.ok(Math.abs(a - b) <= 1e-9 * Math.max(1, Math.abs(a), Math.abs(b)), `${what}: ${a} against ${b}`);

function samePaths(got: PathList, want: PathList, where: string) {
  assert.equal(got.paths.length, want.paths.length, `${where}: number of paths`);
  got.paths.forEach((p, i) => {
    const q = want.paths[i]!;
    assert.deepEqual([p.order, p.via, p.edges], [q.order, q.via, q.edges], `${where}: path ${i}`);
    close(p.length_m, q.length_m, `${where}: path ${i} length`);
    p.level_db.forEach((l, k) => close(l, q.level_db[k]!, `${where}: path ${i} band ${k}`));
  });
}

for (const name of ["canyon", "courtyard"]) {
  test(`${name}: the same paths to every listener`, async () => {
    const scene = await client.example(name);
    const info = await client.upload(scene);
    const summary = call<SceneInfo>(echo.open(JSON.stringify(scene)));
    assert.equal(summary.surfaces, info.surfaces);
    assert.equal(summary.edges, info.edges);
    const source = info.sources[0]!.id;
    for (const l of info.listeners) {
      const want = await client.paths(info.id, source, { listener: l.id });
      samePaths(call<PathList>(echo.paths(source, JSON.stringify(l.position))), want, `${name}/${l.id}`);
    }
  });
}

test("the same level map", async () => {
  const scene = await client.example("canyon");
  const info = await client.upload(scene);
  call(echo.open(JSON.stringify(scene)));
  const job = await client.grid(info.id, { step: 4 });
  await client.watch(job.id, () => {});
  const want = await client.result<Field>(job.id);
  const g = { min: want.min, max: [want.min[0] + (want.nx - 1) * 4, want.min[1] + (want.ny - 1) * 4], step: 4, height_m: want.height };
  const got = call<Field>(echo.grid("busker", JSON.stringify(g)));
  assert.deepEqual([got.nx, got.ny], [want.nx, want.ny]);
  assert.deepEqual(got.direct, want.direct);
  got.level_db.forEach((l, i) => {
    const w = want.level_db[i] ?? null;
    if (l === null || w === null) assert.equal(l, w, `cell ${i}`);
    else assert.ok(Math.abs(l - w) <= 0.01, `cell ${i}: ${l} against ${w}`);
  });
});

test("errors come back as messages", () => {
  assert.throws(() => call(echo.open("{")), /unexpected EOF|JSON/);
  assert.throws(() => call(echo.open('{"format":"echo-scene","version":1,"objects":[]}', '{"max_order":9}')), /order/);
  call(echo.open(JSON.stringify({ format: "echo-scene", version: 1, objects: [], sources: [{ id: "s", position: [0, 0, 1] }] })));
  assert.throws(() => call(echo.paths("nobody", "[1,2,3]")), /no source "nobody"/);
  assert.throws(() => call(echo.paths("s", "[1,2")), /position/);
  assert.throws(() => call(echo.grid("s", '{"min":[0,0],"max":[1000,1000],"step":0.5,"height_m":1.5}')), /limit/);
  assert.throws(() => call((echo.paths as unknown as (a: number) => string)(42)), /must be a string/);
});

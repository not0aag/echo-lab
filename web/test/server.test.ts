// End-to-end tests: start `echo-lab serve` on a free port and drive it
// through the same client the page uses.

import assert from "node:assert/strict";
import { after, before, test } from "node:test";
import { APIError, Client } from "../src/api.ts";
import { LEVEL_HI, LEVEL_LO, totalLevel } from "../src/plan.ts";
import type { JobStatus } from "../src/types.ts";
import { startServer } from "./serve.ts";

let base = "";
let client: Client;
let stop = () => {};

before(async () => {
  const s = await startServer();
  base = s.base;
  stop = s.stop;
  client = new Client(base);
});

after(() => stop());

test("the page and its policy", async () => {
  const resp = await fetch(base + "/");
  assert.equal(resp.status, 200);
  assert.match(await resp.text(), /<title>echo-lab<\/title>/);
  const csp = resp.headers.get("content-security-policy") ?? "";
  assert.match(csp, /script-src 'self'/);
  assert.doesNotMatch(csp, /unsafe/);
  for (const f of ["/app.js", "/style.css", "/icon.svg"]) assert.equal((await fetch(base + f)).status, 200, f);
});

test("scene, paths and a clap", async () => {
  const v = await client.version();
  assert.match(v.go, /^go1\./);
  const examples = await client.examples();
  assert.ok(examples.some((e) => e.name === "canyon"));
  const scene = await client.example("canyon");
  const info = await client.upload(scene);
  assert.equal(info.sources[0]?.id, "busker");
  assert.equal((await client.upload(JSON.stringify(scene))).id, info.id, "the same scene gets the same id");
  const canonical = await client.sceneFile(info.id);
  assert.equal(canonical.objects.length, scene.objects.length);

  const named = await client.paths(info.id, "busker", { listener: "cafe" });
  const there = await client.paths(info.id, "busker", { position: [10, 6, 1.5] });
  assert.ok(named.paths.length > 3);
  assert.deepEqual(there, named, "a position and the listener at that position hear the same");
  const direct = named.paths.find((p) => p.via.length === 0 && p.edges.length === 0);
  assert.ok(direct && Math.abs(direct.length_m - Math.hypot(40, 4, 0.3)) < 1e-6);
  const fewer = await client.paths(info.id, "busker", { listener: "cafe" }, { max_order: 0, max_diffraction: 0 });
  assert.equal(fewer.paths.length, 1);
  assert.ok(totalLevel(named.paths) > totalLevel(fewer.paths));

  const dry = await client.listen(info.id, "busker", null);
  const wet = await client.listen(info.id, "busker", { listener: "cafe" });
  assert.equal(new TextDecoder().decode(wet.wav.slice(0, 4)), "RIFF");
  assert.ok(wet.wav.byteLength > dry.wav.byteLength, "the street adds a tail");
  assert.ok(wet.gainDB > dry.gainDB + 20, `turned up ${wet.gainDB} dB against ${dry.gainDB}`);

  await assert.rejects(client.paths(info.id, "busker", { listener: "nobody" }), (e: unknown) => e instanceof APIError && e.status === 400 && e.code === "bad_listener");
  await assert.rejects(client.paths("feedfeed", "busker", { listener: "cafe" }), (e: unknown) => e instanceof APIError && e.status === 404);
  await assert.rejects(client.upload("{\"format\":\"echo-scene\""), (e: unknown) => e instanceof APIError && e.code === "bad_scene");
});

test("a level map with live progress", async () => {
  const info = await client.upload(await client.example("canyon"));
  const job = await client.grid(info.id, { step: 2, height_m: 1.5, key: "map" });
  const seen: JobStatus[] = [];
  const last = await client.watch(job.id, (s) => seen.push(s));
  assert.equal(last.state, "done");
  for (let i = 1; i < seen.length; i++) assert.ok(seen[i]!.seq > seen[i - 1]!.seq, "statuses arrive in order, once each");
  assert.ok(seen.some((s) => s.state === "running" && s.stage === "grid" && s.total > 0), "progress was reported");

  const field = await client.result(job.id);
  assert.equal(field.level_db.length, field.nx * field.ny);
  const png = new Uint8Array(await (await fetch(client.mapURL(job.id, "dark", LEVEL_LO, LEVEL_HI))).arrayBuffer());
  assert.deepEqual([...png.slice(1, 4)], [0x50, 0x4e, 0x47], "PNG signature");
  const view = new DataView(png.buffer);
  assert.equal(view.getUint32(16), field.nx);
  assert.equal(view.getUint32(20), field.ny);
});

test("a newer map replaces an older one with the same key, and cancel stops a job", async () => {
  const info = await client.upload(await client.example("canyon"));
  const first = await client.grid(info.id, { step: 0.35, key: "drag" });
  const second = await client.grid(info.id, { step: 0.35, key: "drag" });
  const old = await client.watch(first.id, () => {});
  assert.equal(old.state, "cancelled");
  assert.match(old.error ?? "", /replaced by job/);
  // A running job stops at its next check, so the answer to the cancel may
  // still say running; the stream says how it ended.
  await client.cancel(second.id);
  const final = await client.watch(second.id, () => {});
  assert.ok(["cancelled", "done"].includes(final.state));
  if (final.state === "cancelled") {
    await assert.rejects(client.result(second.id), (e: unknown) => e instanceof APIError && e.status === 409 && e.code === "cancelled");
  }
});

test("other sites cannot write to it", async () => {
  const resp = await fetch(base + "/api/scenes", {
    method: "POST",
    headers: { "Content-Type": "application/json", Origin: "https://example.com", "Sec-Fetch-Site": "cross-site" },
    body: "{}",
  });
  assert.equal(resp.status, 403);
  assert.equal(((await resp.json()) as { error: { code: string } }).error.code, "cross_origin");
});

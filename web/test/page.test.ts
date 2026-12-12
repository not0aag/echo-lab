// Runs the built page (dist/) in jsdom against a real server and uses it
// the way a person would: pick a scene, drag the listener, compute a map,
// clap. jsdom has no layout, audio or resize events, so those few browser
// pieces are stood in for; everything else is the shipped code.

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { after, before, test } from "node:test";
import { JSDOM } from "jsdom";
import { startServer } from "./serve.ts";

let stop = () => {};
let dom: JSDOM;
let doc: Document;
const decoded: ArrayBuffer[] = [];

const dist = new URL("../dist/", import.meta.url);

async function until<T>(what: string, f: () => T | undefined | null | false, ms = 20000): Promise<T> {
  const end = Date.now() + ms;
  for (;;) {
    const v = f();
    if (v) return v;
    if (Date.now() > end) throw new Error(`timed out waiting for ${what}`);
    await new Promise((r) => setTimeout(r, 25));
  }
}

before(async () => {
  const s = await startServer();
  stop = s.stop;
  const html = readFileSync(new URL("index.html", dist), "utf8").replace(/<script[^>]*><\/script>/, "");
  dom = new JSDOM(html, { url: s.base + "/", runScripts: "outside-only", pretendToBeVisual: true });
  const w = dom.window as unknown as Record<string, unknown> & typeof globalThis;
  // Relative addresses resolve against the page, as in a browser.
  w.fetch = ((u: string, init?: RequestInit) => fetch(new URL(u, s.base + "/"), init)) as typeof fetch;
  w.TextDecoder = TextDecoder;
  w.matchMedia = (() => ({ matches: false, addEventListener() {} })) as unknown as typeof matchMedia;
  w.ResizeObserver = class {
    cb: ResizeObserverCallback;
    constructor(cb: ResizeObserverCallback) {
      this.cb = cb;
    }
    observe() {
      this.cb([{ contentRect: { width: 900, height: 600 } } as ResizeObserverEntry], this as unknown as ResizeObserver);
    }
    disconnect() {}
    unobserve() {}
  } as unknown as typeof ResizeObserver;
  w.AudioContext = class {
    destination = {};
    async resume() {}
    async decodeAudioData(b: ArrayBuffer) {
      decoded.push(b);
      return {};
    }
    createBufferSource() {
      return { connect() {}, start() {}, buffer: null };
    }
  } as unknown as typeof AudioContext;
  (dom.window.Element.prototype as unknown as { setPointerCapture(): void }).setPointerCapture = () => {};
  dom.window.eval(readFileSync(new URL("app.js", dist), "utf8"));
  doc = dom.window.document;
});

after(() => {
  dom?.window.close();
  stop();
});

const rows = () => doc.querySelectorAll("#paths tbody tr").length;
const text = (id: string) => doc.getElementById(id)?.textContent ?? "";

function pointer(type: string, x: number, y: number, target: Element) {
  const ev = new dom.window.MouseEvent(type, { bubbles: true, clientX: x, clientY: y });
  target.dispatchEvent(ev);
}

test("it opens the first example with its listener's paths", async () => {
  await until("paths", () => rows() > 3);
  assert.equal((doc.getElementById("scene") as HTMLSelectElement).value, "canyon");
  assert.equal((doc.getElementById("source") as HTMLSelectElement).value, "busker");
  assert.equal((doc.getElementById("listener") as HTMLSelectElement).value, "cafe");
  assert.match(text("overall"), /^−\d+\.\d dB$/);
  assert.match(text("count"), /^\d+ paths$/);
  assert.ok(doc.querySelector("#plan svg .listener.active"), "the café is marked");
  assert.equal(doc.querySelectorAll("#plan svg .path").length, rows());
  assert.match(text("engine"), /^engine .*go1\./);
  assert.ok(doc.getElementById("error")!.hidden, text("error"));
});

test("dragging the listener asks for new paths", async () => {
  // The page captures the pointer on #plan, so moves arrive there even as
  // the plan is redrawn under them.
  const plan = doc.getElementById("plan")!;
  const before = text("overall");
  const cafe = doc.querySelector("#plan svg .listener.active circle")!;
  const [cx, cy] = [Number(cafe.getAttribute("cx")), Number(cafe.getAttribute("cy"))];
  pointer("pointerdown", cx, cy, cafe);
  for (let i = 1; i <= 20; i++) pointer("pointermove", cx + i * 6, cy + 20, plan);
  pointer("pointerup", cx + 120, cy + 20, plan);
  await until("the listener to move", () => text("where").startsWith("At x"));
  assert.equal((doc.getElementById("listener") as HTMLSelectElement).value, "");
  assert.ok(doc.querySelector("#plan svg .listener.probe"));
  await until("new paths", () => text("overall") !== before && rows() > 0);
  assert.ok(doc.getElementById("hint")!.hidden, "the hint goes once the user has dragged");
});

test("hovering a row brings its path forward", async () => {
  const row = doc.querySelector("#paths tbody tr:last-child") as HTMLElement;
  row.dispatchEvent(new dom.window.MouseEvent("pointerover", { bubbles: true }));
  assert.ok(doc.querySelector(`#plan svg .path.hl[data-path="${row.dataset.path}"]`));
  assert.ok(doc.querySelector("#plan svg .paths.dim"));
});

test("a level map with progress, drawn under the buildings", async () => {
  (doc.getElementById("step") as HTMLSelectElement).value = "4";
  (doc.getElementById("map") as HTMLButtonElement).click();
  await until("the map", () => doc.querySelector("#plan svg image.map"));
  const img = doc.querySelector("#plan svg image.map")!;
  assert.match(img.getAttribute("href")!, /^\/api\/jobs\/[0-9a-f]+\/map\.png\?theme=light&lo=-65&hi=-15$/);
  const order = [...doc.querySelectorAll("#plan svg > *")].map((e) => e.getAttribute("class"));
  assert.ok(order.indexOf("map") < order.indexOf("building"), "buildings sit on top of the map");
  assert.match(text("map-status"), /^\d+ × \d+ cells at 1\.5 m; sound reaches \d+ of them\.$/);
  assert.ok(!doc.getElementById("colourbar")!.hidden);
  assert.ok((doc.getElementById("progress") as HTMLElement).hidden);
  assert.ok((doc.getElementById("cancel") as HTMLElement).hidden);
});

test("changing the solver marks the map out of date", async () => {
  const order = doc.getElementById("order") as HTMLInputElement;
  order.value = "1";
  order.dispatchEvent(new dom.window.Event("change"));
  assert.match(text("map-status"), /earlier settings/);
});

test("clapping plays a clip and says how much it was turned up", async () => {
  (doc.getElementById("clap") as HTMLButtonElement).click();
  await until("the clip", () => /^Played \d+ dB louder/.test(text("gain")));
  assert.equal(decoded.length, 1);
  assert.equal(new TextDecoder().decode(decoded[0]!.slice(0, 4)), "RIFF");
  (doc.getElementById("dry") as HTMLButtonElement).click();
  await until("the dry clip", () => decoded.length === 2 && text("gain").startsWith("The clap as recorded"));
});

test("switching scenes starts over", async () => {
  const scene = doc.getElementById("scene") as HTMLSelectElement;
  scene.value = "courtyard";
  scene.dispatchEvent(new dom.window.Event("change"));
  await until("the courtyard", () => /courtyard/i.test(text("scene-info")));
  assert.ok(doc.getElementById("colourbar")!.hidden, "the old map is gone");
  assert.equal(doc.querySelector("#plan svg image.map"), null);
  await until("paths", () => rows() > 0);
});

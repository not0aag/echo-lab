import assert from "node:assert/strict";
import { test } from "node:test";
import { describe, drawPlan, extent, fit, meanLevel, pathOpacity, resolveVars, scaleBarLength, totalLevel } from "../src/plan.ts";
import type { Path, SceneFile } from "../src/types.ts";

const scene: SceneFile = {
  format: "echo-scene",
  version: 1,
  name: "test <&>",
  objects: [
    { id: "ground", kind: "ground", material: "grass", footprint: [[-50, -20], [50, -20], [50, 20], [-50, 20]] },
    { id: "block \"A\"", kind: "building", material: "brick", footprint: [[0, 0], [10, 0], [10, 10], [0, 10]], height: 12 },
    { id: "fence", kind: "wall", material: "wood", polygon: [[20, -5, 0], [20, 5, 0], [20, 5, 2], [20, -5, 2]] },
    { id: "gone", kind: "building", material: "brick", footprint: [[-10, -10], [-5, -10], [-5, -5]], height: 5, disabled: true },
  ],
  sources: [{ id: "s", position: [-30, 0, 1] }],
  listeners: [{ id: "<l>", position: [30, 0, 1.5] }],
};

const path = (level: number[], extra: Partial<Path> = {}): Path => ({
  order: 0, delay_ms: 10, length_m: 3.4, level_db: level, via: [], edges: [], points: [[-30, 0, 1], [30, 0, 1.5]], ...extra,
});

test("fit keeps north up and the plan inside the frame", () => {
  const v = fit(scene, 800, 400);
  const [lo, hi] = extent(scene);
  const [x0, y0] = v.toScreen(lo[0], lo[1]);
  const [x1, y1] = v.toScreen(hi[0], hi[1]);
  assert.ok(x0 < x1 && y1 < y0, "east is right and north is up");
  for (const c of [x0, x1]) assert.ok(c >= 0 && c <= 800);
  for (const c of [y0, y1]) assert.ok(c >= 0 && c <= 400);
  const [wx, wy] = v.toWorld(...v.toScreen(12.5, -7));
  assert.ok(Math.abs(wx - 12.5) < 1e-9 && Math.abs(wy + 7) < 1e-9);
});

test("levels add as energy", () => {
  assert.equal(meanLevel(path([-20, -20, -20])), -20);
  assert.ok(Math.abs(totalLevel([path([-20]), path([-20])]) - (-20 + 10 * Math.log10(2))) < 1e-9);
  assert.equal(totalLevel([]), -Infinity);
  assert.equal(pathOpacity(-20, -20), 1);
  assert.equal(pathOpacity(-80, -20), 0.15);
});

test("describe names what a path touches", () => {
  assert.equal(describe(path([-20])), "direct");
  assert.equal(describe(path([-20], { via: ["office", "terrace-2"] })), "off office, then terrace-2");
  assert.equal(describe(path([-20], { via: ["office"], edges: ["garage corner 4"] })), "off office; round garage corner 4");
});

test("drawPlan escapes names and draws every layer", () => {
  const svg = drawPlan({
    scene, width: 600, height: 300,
    source: scene.sources![0],
    listener: { id: "<l>", position: [30, 0, 1.5] },
    paths: { bands_hz: [500], paths: [path([-20]), path([-30], { order: 1, via: ["fence"], edges: ["top"], points: [[-30, 0, 1], [20, 3, 1.2], [30, 0, 1.5]] })] },
    highlight: 1,
    map: { href: "/api/jobs/x/map.png?theme=light&lo=-65&hi=-15", field: { min: [-50, -20], step: 2, nx: 51, ny: 21 } },
  });
  assert.ok(!svg.includes("<l>") && svg.includes("&#60;l&#62;"), "names are escaped");
  assert.ok(svg.includes('data-object="block &#34;A&#34;"'));
  assert.ok(svg.includes("&#38;lo=-65"), "the map URL is escaped");
  for (const cls of ['class="ground"', 'class="building"', 'class="building off"', 'class="wall"', 'class="map"', 'class="path bent hl"', 'class="listener active"', 'class="source active"', 'class="paths dim"']) {
    assert.ok(svg.includes(cls), `no ${cls}`);
  }
  // The highlighted path is drawn last so it is on top.
  assert.ok(svg.lastIndexOf('data-path="1"') > svg.lastIndexOf('data-path="0"'));
  assert.ok(!svg.includes("<style>"), "the page supplies the styles");
  assert.ok(!svg.includes("NaN") && !svg.includes("undefined"));
});

test("a dragged listener is a probe", () => {
  const svg = drawPlan({ scene, width: 400, height: 300, listener: { position: [0, -15, 1.5] } });
  assert.ok(svg.includes('class="listener probe"') && !svg.includes("listener active"));
});

test("standalone pictures carry their styles with the variables filled in", () => {
  const svg = drawPlan({ scene, width: 400, height: 300, standalone: true });
  assert.ok(svg.includes("<style>") && !svg.includes("var(--"));
  assert.equal(resolveVars(".a{--x:#fff;--y: 1px}.b{fill:var(--x);w:var(--y);z:var(--none)}"), ".a{--x:#fff;--y: 1px}.b{fill:#fff;w:1px;z:var(--none)}");
});

test("scale bars are round lengths", () => {
  assert.deepEqual([3, 40, 170, 900, 1200].map(scaleBarLength), [0.5, 5, 20, 100, 200]);
});

// The plan view: the scene seen from above, with the sound paths to one
// listener and, once computed, the level map. drawPlan is a pure function
// from data to SVG markup, so the page and the tests (and the picture in
// the README) all draw the same thing.

import type { Field, Path, PathList, Point, SceneFile, SceneObject, Vec2, Vec3 } from "./types.ts";

/** Categorical colours by number of reflections, the same as the docs' figures. */
export const ORDER_COLOURS = ["#257de0", "#f47230", "#00b894", "#f2a600", "#ee7fac"];

/** The level scale's ends in dB, shared with the map request and the legend. */
export const LEVEL_LO = -65;
export const LEVEL_HI = -15;

/**
 * The level map's colour stops, low to high. The server draws the map
 * itself; these are for the legend, and a Go test checks they match the
 * server's.
 */
export const SEQ_BLUE = ["#eef5fe", "#cce3fd", "#9dc8f7", "#6aabf1", "#338ced", "#2370cd", "#1757ac", "#0e3d7e"];
export const SEQ_DARK = ["#14171c", "#0e3d7e", "#1b64be", "#338ced", "#84b9f3", "#e6f1fd"];

export interface MapLayer {
  href: string;
  field: Pick<Field, "min" | "step" | "nx" | "ny">;
}

export interface PlanInput {
  scene: SceneFile;
  width: number;
  height: number;
  source?: Point;
  /** The listener the paths go to: a named one or a dragged position. */
  listener?: { id?: string; position: Vec3 };
  paths?: PathList;
  /** Index into paths.paths of the path to bring forward. */
  highlight?: number;
  map?: MapLayer;
  /** Adds the stylesheet to the SVG, for use outside the page. */
  standalone?: boolean;
}

/** The world-to-screen mapping for a scene drawn at a given size. */
export interface View {
  scale: number; // pixels per metre
  ox: number;
  oy: number;
  toScreen(x: number, y: number): Vec2;
  toWorld(sx: number, sy: number): Vec2;
}

const PAD = 28;

/** Fits the plan extent of the scene into width × height, north up. */
export function fit(scene: SceneFile, width: number, height: number): View {
  const [lo, hi] = extent(scene);
  const w = Math.max(hi[0] - lo[0], 1);
  const h = Math.max(hi[1] - lo[1], 1);
  const scale = Math.min((width - 2 * PAD) / w, (height - 2 * PAD) / h);
  // Centre the plan in whatever room is left over.
  const ox = (width - w * scale) / 2 - lo[0] * scale;
  const oy = (height - h * scale) / 2 + hi[1] * scale;
  return {
    scale,
    ox,
    oy,
    toScreen: (x, y) => [ox + x * scale, oy - y * scale],
    toWorld: (sx, sy) => [(sx - ox) / scale, (oy - sy) / scale],
  };
}

/** The plan bounding box of every object, source and listener. */
export function extent(scene: SceneFile): [Vec2, Vec2] {
  const lo: Vec2 = [Infinity, Infinity];
  const hi: Vec2 = [-Infinity, -Infinity];
  const add = (x: number, y: number) => {
    lo[0] = Math.min(lo[0], x);
    lo[1] = Math.min(lo[1], y);
    hi[0] = Math.max(hi[0], x);
    hi[1] = Math.max(hi[1], y);
  };
  for (const o of scene.objects) {
    for (const p of o.footprint ?? []) add(p[0], p[1]);
    for (const p of o.polygon ?? []) add(p[0], p[1]);
  }
  for (const p of [...(scene.sources ?? []), ...(scene.listeners ?? [])]) add(p.position[0], p.position[1]);
  if (!Number.isFinite(lo[0])) return [[0, 0], [1, 1]];
  return [lo, hi];
}

/** The band-averaged level of a path, in dB, the way the engine reports it. */
export function meanLevel(p: Path): number {
  if (p.level_db.length === 0) return -Infinity;
  let e = 0;
  for (const l of p.level_db) e += Math.pow(10, l / 10);
  return 10 * Math.log10(e / p.level_db.length);
}

/** The combined band-averaged level of a set of paths, in dB. */
export function totalLevel(paths: Path[]): number {
  let e = 0;
  for (const p of paths) e += Math.pow(10, meanLevel(p) / 10);
  return e > 0 ? 10 * Math.log10(e) : -Infinity;
}

/** A short description of a path for a list: direct, or what it touches. */
export function describe(p: Path): string {
  if (p.via.length === 0 && p.edges.length === 0) return "direct";
  const parts: string[] = [];
  if (p.via.length > 0) parts.push("off " + p.via.join(", then "));
  if (p.edges.length > 0) parts.push("round " + p.edges.join(", then "));
  return parts.join("; ");
}

const esc = (s: string) => s.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
const n = (v: number) => (Math.round(v * 10) / 10).toString();

function polygonPoints(view: View, pts: Vec2[]): string {
  return pts.map(([x, y]) => view.toScreen(x, y).map(n).join(",")).join(" ");
}

/** The two points of a wall's plan outline that are furthest apart. */
function wallLine(poly: Vec3[]): [Vec2, Vec2] | undefined {
  let best: [Vec2, Vec2] | undefined;
  let d = -1;
  for (const a of poly) {
    for (const b of poly) {
      const dd = (a[0] - b[0]) ** 2 + (a[1] - b[1]) ** 2;
      if (dd > d) {
        d = dd;
        best = [[a[0], a[1]], [b[0], b[1]]];
      }
    }
  }
  return best;
}

function centroid(pts: Vec2[]): Vec2 {
  let x = 0;
  let y = 0;
  for (const p of pts) {
    x += p[0];
    y += p[1];
  }
  return [x / pts.length, y / pts.length];
}

/** A round length for a scale bar about a fifth of the width. */
export function scaleBarLength(metres: number): number {
  const target = metres / 5;
  const pow = Math.pow(10, Math.floor(Math.log10(target)));
  for (const m of [5, 2, 1]) if (m * pow <= target) return m * pow;
  return pow;
}

function object(view: View, o: SceneObject, out: string[]) {
  const off = o.disabled ? " off" : "";
  const id = esc(o.id);
  switch (o.kind) {
    case "ground":
      if (o.footprint && o.footprint.length >= 3) {
        out.push(`<polygon class="ground${off}" points="${polygonPoints(view, o.footprint)}"/>`);
      }
      break;
    case "building": {
      if (!o.footprint || o.footprint.length < 3) break;
      out.push(`<polygon class="building${off}" data-object="${id}" points="${polygonPoints(view, o.footprint)}"><title>${id}: ${esc(o.material)}, ${n(o.height ?? 0)} m tall${o.disabled ? " (removed)" : ""}</title></polygon>`);
      const [cx, cy] = view.toScreen(...centroid(o.footprint));
      out.push(`<text class="height" x="${n(cx)}" y="${n(cy + 4)}" text-anchor="middle">${n(o.height ?? 0)} m</text>`);
      break;
    }
    case "wall": {
      const line = o.polygon && wallLine(o.polygon);
      if (!line) break;
      const [a, b] = line.map(([x, y]) => view.toScreen(x, y)) as [Vec2, Vec2];
      const top = Math.max(...(o.polygon ?? []).map((p) => p[2]));
      out.push(`<line class="wall${off}" data-object="${id}" x1="${n(a[0])}" y1="${n(a[1])}" x2="${n(b[0])}" y2="${n(b[1])}"><title>${id}: ${esc(o.material)} wall, ${n(top)} m tall${o.disabled ? " (removed)" : ""}</title></line>`);
      break;
    }
  }
}

/** Opacity for a path, so quiet paths fade instead of cluttering the plan. */
export function pathOpacity(level: number, loudest: number): number {
  return Math.min(1, Math.max(0.15, 1 + (level - loudest) / 30));
}

function paths(view: View, list: PathList, highlight: number | undefined, out: string[]) {
  const levels = list.paths.map(meanLevel);
  const loudest = Math.max(...levels);
  // Quietest first, so the loud paths end up on top.
  const order = list.paths.map((_, i) => i).sort((a, b) => (levels[a] ?? 0) - (levels[b] ?? 0));
  if (highlight !== undefined && highlight >= 0 && highlight < list.paths.length) {
    order.splice(order.indexOf(highlight), 1);
    order.push(highlight);
  }
  out.push(`<g class="paths${highlight !== undefined ? " dim" : ""}">`);
  for (const i of order) {
    const p = list.paths[i]!;
    const colour = ORDER_COLOURS[Math.min(p.order, ORDER_COLOURS.length - 1)]!;
    const pts = p.points.map(([x, y]) => view.toScreen(x, y).map(n).join(",")).join(" ");
    const cls = ["path", p.edges.length > 0 ? "bent" : "", i === highlight ? "hl" : ""].filter(Boolean).join(" ");
    const op = i === highlight ? 1 : pathOpacity(levels[i]!, loudest);
    out.push(`<polyline class="${cls}" data-path="${i}" points="${pts}" stroke="${colour}" stroke-opacity="${Math.round(op * 100) / 100}"/>`);
    for (const q of p.points.slice(1, -1)) {
      const [x, y] = view.toScreen(q[0], q[1]);
      out.push(`<circle class="bounce" cx="${n(x)}" cy="${n(y)}" r="3" fill="${colour}" fill-opacity="${Math.round(op * 100) / 100}"/>`);
    }
  }
  out.push(`</g>`);
}

function marker(view: View, cls: string, p: Vec3, label: string, attrs: string, out: string[]) {
  const [x, y] = view.toScreen(p[0], p[1]);
  out.push(`<g class="${cls}" ${attrs}><circle cx="${n(x)}" cy="${n(y)}" r="7"/>`);
  if (label) {
    // The halo is a copy of the label drawn underneath with a thick
    // stroke, which keeps it readable over paths and the map.
    const t = `x="${n(x + 11)}" y="${n(y - 9)}">${esc(label)}</text>`;
    out.push(`<text class="halo" ${t}<text ${t}`);
  }
  out.push(`</g>`);
}

/** Draws the plan as an SVG document. */
export function drawPlan(input: PlanInput): string {
  const { scene, width, height } = input;
  const view = fit(scene, width, height);
  const out: string[] = [];
  out.push(`<svg xmlns="http://www.w3.org/2000/svg" class="plan" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}">`);
  if (input.standalone) out.push(`<style>${resolveVars(PLAN_CSS)}</style>`);
  out.push(`<defs><pattern id="nopath" width="7" height="7" patternUnits="userSpaceOnUse" patternTransform="rotate(45)"><rect class="nopath-bg" width="7" height="7"/><line class="nopath-line" x1="0" y1="0" x2="0" y2="7"/></pattern></defs>`);
  out.push(`<rect class="bg" width="${width}" height="${height}"/>`);
  for (const o of scene.objects) if (o.kind === "ground") object(view, o, out);

  if (input.map) {
    const { min, step, nx, ny } = input.map.field;
    const [x0, y0] = view.toScreen(min[0] - step / 2, min[1] + (ny - 0.5) * step);
    const w = nx * step * view.scale;
    const h = ny * step * view.scale;
    out.push(`<rect class="nopath" x="${n(x0)}" y="${n(y0)}" width="${n(w)}" height="${n(h)}" fill="url(#nopath)"/>`);
    out.push(`<image class="map" href="${esc(input.map.href)}" x="${n(x0)}" y="${n(y0)}" width="${n(w)}" height="${n(h)}" preserveAspectRatio="none"/>`);
  }

  for (const o of scene.objects) if (o.kind !== "ground") object(view, o, out);
  if (input.paths && input.paths.paths.length > 0) paths(view, input.paths, input.highlight, out);

  for (const l of scene.listeners ?? []) {
    const active = input.listener?.id === l.id;
    marker(view, `listener${active ? " active" : ""}`, l.position, l.id, `data-listener="${esc(l.id)}"`, out);
  }
  if (input.listener && input.listener.id === undefined) {
    marker(view, "listener probe", input.listener.position, "", `data-probe=""`, out);
  }
  for (const s of scene.sources ?? []) {
    const active = input.source?.id === s.id;
    marker(view, `source${active ? " active" : ""}`, s.position, s.id, `data-source="${esc(s.id)}"`, out);
  }

  // Scale bar, bottom left.
  const [lo, hi] = extent(scene);
  const bar = scaleBarLength(Math.max(hi[0] - lo[0], 1));
  const px = bar * view.scale;
  const bx = 14;
  const by = height - 14;
  out.push(`<g class="scalebar"><line x1="${bx}" y1="${by}" x2="${n(bx + px)}" y2="${by}"/><line x1="${bx}" y1="${by - 4}" x2="${bx}" y2="${by}"/><line x1="${n(bx + px)}" y1="${by - 4}" x2="${n(bx + px)}" y2="${by}"/><text x="${n(bx + px + 6)}" y="${by + 4}">${bar} m</text></g>`);
  out.push(`<text class="north" x="${width - 14}" y="22" text-anchor="end">N ↑</text>`);
  out.push(`</svg>`);
  return out.join("");
}

/**
 * The plan's styles. The page's stylesheet includes them (the page's
 * content security policy forbids inline styles), and drawPlan embeds them
 * when it draws a standalone picture. Colours come from custom properties
 * so the page can switch them for dark mode.
 */
export const PLAN_CSS = `
.plan{--plan-bg:#ffffff;--plan-ink:#191919;--plan-soft:#666666;--plan-ground:#f6f7f9;--plan-building:#3d3f45;--plan-building-edge:#2a2c31;--plan-wall:#8a5a2b;--plan-nopath:#ffffff;--plan-hatch:#d4d7dc;--plan-source:#191919;--plan-listener:#ffffff;
font-family:Inter,"Helvetica Neue",Arial,sans-serif;font-size:12px;user-select:none;touch-action:none}
.plan .bg{fill:var(--plan-bg)}
.plan .ground{fill:var(--plan-ground)}
.plan .nopath-bg{fill:var(--plan-nopath)}
.plan .nopath-line{stroke:var(--plan-hatch);stroke-width:1.5}
.plan .building{fill:var(--plan-building);stroke:var(--plan-building-edge);stroke-width:1}
.plan .building.off,.plan .wall.off{fill:none;stroke:var(--plan-soft);stroke-dasharray:4 3;stroke-width:1.5}
.plan .wall{stroke:var(--plan-wall);stroke-width:4;stroke-linecap:round}
.plan .height{fill:#ffffff;fill-opacity:.8;font-size:11px;pointer-events:none}
.plan .path{fill:none;stroke-width:2;stroke-linejoin:round;stroke-linecap:round}
.plan .path.bent{stroke-dasharray:6 4}
.plan .path.hl{stroke-width:4}
.plan .paths.dim .path:not(.hl){stroke-opacity:.12}
.plan .paths.dim .bounce{fill-opacity:.12}
.plan .bounce{stroke:var(--plan-bg);stroke-width:1}
.plan .source circle{fill:var(--plan-source);stroke:var(--plan-bg);stroke-width:2.5}
.plan .listener circle{fill:var(--plan-listener);stroke:var(--plan-soft);stroke-width:2;cursor:pointer}
.plan .listener.active circle,.plan .listener.probe circle{stroke:var(--plan-ink);stroke-width:3.5;cursor:grab}
.plan .source circle{cursor:pointer}
.plan .source text,.plan .listener text{fill:var(--plan-ink);font-weight:600}
.plan text.halo{fill:none;stroke:var(--plan-bg);stroke-width:4px;stroke-linejoin:round}
.plan .scalebar line{stroke:var(--plan-ink);stroke-width:1.5}
.plan .scalebar text,.plan .north{fill:var(--plan-soft)}
`;

/**
 * Replaces var(--name) with the value set in the stylesheet's first rule,
 * for renderers that do not support custom properties.
 */
export function resolveVars(css: string): string {
  const values = new Map<string, string>();
  const first = /\{([^}]*)\}/.exec(css)?.[1] ?? "";
  for (const m of first.matchAll(/(--[\w-]+)\s*:\s*([^;]+)/g)) values.set(m[1]!, m[2]!.trim());
  return css.replace(/var\((--[\w-]+)\)/g, (all, name: string) => values.get(name) ?? all);
}

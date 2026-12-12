// The page: picks a scene, draws it, and asks the local server for paths,
// clips and level maps as the user moves the listener. All the acoustics
// happen in Go; this file only asks and draws.

import { APIError, Client, aborted } from "./api.ts";
import type { Clip } from "./api.ts";
import { LEVEL_HI, LEVEL_LO, ORDER_COLOURS, SEQ_BLUE, SEQ_DARK, describe, drawPlan, fit, meanLevel, totalLevel } from "./plan.ts";
import type { MapLayer } from "./plan.ts";
import type { Field, PathList, SceneFile, SceneInfo, SolverSettings, Vec3 } from "./types.ts";

const client = new Client();

function el<T extends HTMLElement>(id: string): T {
  const e = document.getElementById(id);
  if (!e) throw new Error(`the page has no #${id}`);
  return e as T;
}

const ui = {
  scene: el<HTMLSelectElement>("scene"),
  file: el<HTMLInputElement>("file"),
  source: el<HTMLSelectElement>("source"),
  engine: el("engine"),
  plan: el("plan"),
  hint: el("hint"),
  error: el("error"),
  listener: el<HTMLSelectElement>("listener"),
  height: el<HTMLInputElement>("height"),
  where: el("where"),
  overall: el("overall"),
  count: el("count"),
  clap: el<HTMLButtonElement>("clap"),
  dry: el<HTMLButtonElement>("dry"),
  gain: el("gain"),
  legend: el("path-legend"),
  paths: el<HTMLTableElement>("paths"),
  step: el<HTMLSelectElement>("step"),
  map: el<HTMLButtonElement>("map"),
  cancel: el<HTMLButtonElement>("cancel"),
  progress: el<HTMLProgressElement>("progress"),
  mapStatus: el("map-status"),
  colourbar: el("colourbar"),
  lo: el("lo"),
  hi: el("hi"),
  order: el<HTMLInputElement>("order"),
  bends: el<HTMLInputElement>("bends"),
  sceneInfo: el("scene-info"),
  warnings: el("warnings"),
};

interface MapState extends MapLayer {
  jobID: string;
  // What the map was computed for, so a change can mark it out of date.
  basis: string;
}

const state: {
  sceneID?: string;
  scene?: SceneFile;
  info?: SceneInfo;
  source?: string;
  listener?: { id?: string; position: Vec3 };
  paths?: PathList;
  highlight?: number;
  map?: MapState;
  jobID?: string;
  dryGain?: number;
} = {};

const dark = matchMedia("(prefers-color-scheme: dark)");
const theme = () => (dark.matches ? "dark" : "light");

// ---- Errors ----

function showError(err: unknown) {
  if (aborted(err)) return;
  ui.error.textContent = err instanceof Error ? err.message : String(err);
  ui.error.hidden = false;
}

function clearError() {
  ui.error.hidden = true;
}

// ---- Settings ----

function clampInput(input: HTMLInputElement, lo: number, hi: number, fallback: number): number {
  const v = Number(input.value);
  if (!Number.isFinite(v)) return fallback;
  return Math.min(hi, Math.max(lo, v));
}

function solver(): SolverSettings {
  return {
    max_order: Math.round(clampInput(ui.order, 0, 4, 2)),
    max_diffraction: Math.round(clampInput(ui.bends, 0, 2, 2)),
  };
}

function height(): number {
  return clampInput(ui.height, 0.1, 100, 1.5);
}

function mapBasis(): string {
  return JSON.stringify([state.sceneID, state.source, solver(), height(), ui.step.value]);
}

// ---- Drawing ----

let size = { w: 0, h: 0 };

function draw() {
  if (!state.scene) return;
  const source = state.scene.sources?.find((s) => s.id === state.source);
  ui.plan.innerHTML = drawPlan({
    scene: state.scene,
    width: size.w,
    height: size.h,
    source,
    listener: state.listener,
    paths: state.paths,
    highlight: state.highlight,
    map: state.map,
  });
}

const fmt = (v: number, digits = 1) => (v < 0 ? "−" : "") + Math.abs(v).toFixed(digits);

function describeListener() {
  const l = state.listener;
  if (!l) {
    ui.where.textContent = "";
    return;
  }
  const [x, y, z] = l.position;
  ui.where.textContent = `${l.id ? l.id + " at " : "At "}x ${fmt(x)} m, y ${fmt(y)} m, ${fmt(z)} m up`;
}

function showPaths() {
  const tbody = ui.paths.tBodies[0]!;
  tbody.replaceChildren();
  const list = state.paths?.paths ?? [];
  if (list.length === 0) {
    ui.overall.textContent = state.paths ? "silent" : "–";
    ui.count.textContent = state.paths ? "no path reaches here" : "";
  } else {
    ui.overall.textContent = fmt(totalLevel(list)) + " dB";
    ui.count.textContent = `${list.length} path${list.length === 1 ? "" : "s"}`;
  }
  const byArrival = list.map((_, i) => i).sort((a, b) => list[a]!.delay_ms - list[b]!.delay_ms);
  for (const i of byArrival) {
    const p = list[i]!;
    const tr = document.createElement("tr");
    tr.dataset.path = String(i);
    if (i === state.highlight) tr.className = "hl";
    const sw = document.createElement("span");
    sw.className = "swatch" + (p.edges.length > 0 ? " bent" : "");
    const colour = ORDER_COLOURS[Math.min(p.order, ORDER_COLOURS.length - 1)]!;
    sw.style.background = colour;
    sw.style.borderColor = colour;
    const cells = [sw, describe(p), `${p.delay_ms.toFixed(1)} ms`, `${fmt(meanLevel(p))} dB`];
    cells.forEach((c, k) => {
      const td = document.createElement("td");
      if (k >= 2) td.className = "num";
      td.append(c);
      tr.append(td);
    });
    tbody.append(tr);
  }
}

function showLegend() {
  ui.legend.replaceChildren();
  const items: [string, string, boolean][] = [
    ["direct", ORDER_COLOURS[0]!, false],
    ["1 reflection", ORDER_COLOURS[1]!, false],
    ["2 reflections", ORDER_COLOURS[2]!, false],
    ["3 or more", ORDER_COLOURS[3]!, false],
    ["bends round an edge", "currentColor", true],
  ];
  for (const [label, colour, bent] of items) {
    const span = document.createElement("span");
    const sw = document.createElement("i");
    sw.className = "swatch" + (bent ? " bent" : "");
    sw.style.background = colour;
    sw.style.borderColor = colour;
    span.append(sw, label);
    ui.legend.append(span);
  }
}

function showColourbar() {
  const stops = theme() === "dark" ? SEQ_DARK : SEQ_BLUE;
  (ui.colourbar.querySelector(".bar") as HTMLElement).style.background = `linear-gradient(to right, ${stops.join(", ")})`;
  ui.lo.textContent = fmt(LEVEL_LO, 0);
  ui.hi.textContent = fmt(LEVEL_HI, 0);
}

// ---- Paths, throttled to one request at a time ----

let pathsReq: AbortController | undefined;
let pathsQueued = false;

function refreshPaths() {
  if (pathsReq) {
    // One is in flight; ask again when it lands, with wherever the
    // listener is by then.
    pathsQueued = true;
    return;
  }
  const { sceneID, source, listener } = state;
  if (!sceneID || !source || !listener) return;
  pathsReq = new AbortController();
  const at = listener.id ? { listener: listener.id } : { position: listener.position };
  client
    .paths(sceneID, source, at, solver(), pathsReq.signal)
    .then((p) => {
      state.paths = p;
      state.highlight = undefined;
      clearError();
      showPaths();
      draw();
    })
    .catch(showError)
    .finally(() => {
      pathsReq = undefined;
      if (pathsQueued) {
        pathsQueued = false;
        refreshPaths();
      }
    });
}

function setListener(l: { id?: string; position: Vec3 }) {
  state.listener = l;
  ui.listener.value = l.id ?? "";
  ui.height.value = String(Math.round(l.position[2] * 10) / 10);
  describeListener();
  draw();
  refreshPaths();
}

// ---- Listening ----

let audio: AudioContext | undefined;

async function play(clip: Clip) {
  audio ??= new AudioContext();
  await audio.resume();
  const buf = await audio.decodeAudioData(clip.wav.slice(0));
  const src = audio.createBufferSource();
  src.buffer = buf;
  src.connect(audio.destination);
  src.start();
}

async function clap(dry: boolean) {
  const { sceneID, source, listener } = state;
  if (!sceneID || !source || !listener) return;
  ui.clap.disabled = ui.dry.disabled = true;
  try {
    if (state.dryGain === undefined || dry) {
      const d = await client.listen(sceneID, source, null);
      state.dryGain = d.gainDB;
      if (dry) {
        await play(d);
        ui.gain.textContent = "The clap as recorded, before the street.";
        return;
      }
    }
    const at = listener.id ? { listener: listener.id } : { position: listener.position };
    const clip = await client.listen(sceneID, source, at, solver());
    await play(clip);
    const louder = clip.gainDB - state.dryGain;
    ui.gain.textContent = `Played ${louder.toFixed(0)} dB louder than the dry clap, so you can hear it; here it is really that much quieter.`;
    clearError();
  } catch (err) {
    if (err instanceof APIError && err.code === "silent") ui.gain.textContent = "Nothing reaches here to hear.";
    else showError(err);
  } finally {
    ui.clap.disabled = ui.dry.disabled = false;
  }
}

// ---- Level map ----

function mapControls(running: boolean) {
  ui.map.disabled = running;
  ui.cancel.hidden = !running;
  ui.progress.hidden = !running;
}

async function computeMap() {
  const { sceneID, source } = state;
  if (!sceneID || !source) return;
  const basis = mapBasis();
  let mine: string | undefined;
  mapControls(true);
  ui.mapStatus.textContent = "Starting…";
  ui.progress.removeAttribute("value");
  try {
    const job = await client.grid(sceneID, {
      source,
      step: Number(ui.step.value),
      height_m: height(),
      key: "map",
      solver: solver(),
    });
    state.jobID = mine = job.id;
    const last = await client.watch(job.id, (st) => {
      if (st.state === "queued") ui.mapStatus.textContent = "Waiting for another job to finish…";
      if (st.state === "running" && st.total > 0) {
        ui.progress.max = st.total;
        ui.progress.value = st.done;
        ui.mapStatus.textContent = `Row ${st.done} of ${st.total}`;
      }
    });
    if (state.jobID !== job.id) return; // replaced by a newer map
    if (last.state !== "done") {
      ui.mapStatus.textContent = last.state === "cancelled" ? "Cancelled." : `Failed: ${last.error ?? "unknown error"}`;
      return;
    }
    const field = await client.result<Field>(job.id);
    const reached = field.level_db.filter((v) => v !== null).length;
    state.map = { jobID: job.id, basis, field, href: client.mapURL(job.id, theme(), LEVEL_LO, LEVEL_HI) };
    ui.mapStatus.textContent = `${field.nx} × ${field.ny} cells at ${field.height} m; sound reaches ${reached} of them.`;
    ui.colourbar.hidden = false;
    showColourbar();
    draw();
  } catch (err) {
    showError(err);
    ui.mapStatus.textContent = "";
  } finally {
    // A newer map may have started while this one was finishing.
    if (state.jobID === undefined || state.jobID === mine) mapControls(false);
  }
}

function markMapStale() {
  if (state.map && state.map.basis !== mapBasis()) {
    ui.mapStatus.textContent = "The map is for earlier settings; compute it again to update it.";
  }
}

function dropMap() {
  if (state.jobID) client.cancel(state.jobID).catch(() => {});
  state.jobID = undefined;
  state.map = undefined;
  ui.colourbar.hidden = true;
  ui.mapStatus.textContent = "";
  mapControls(false);
}

// ---- Scenes ----

function fillSelect(sel: HTMLSelectElement, items: { value: string; label: string }[], value?: string) {
  sel.replaceChildren(
    ...items.map(({ value, label }) => {
      const o = document.createElement("option");
      o.value = value;
      o.textContent = label;
      return o;
    }),
  );
  if (value !== undefined) sel.value = value;
}

async function openScene(scene: SceneFile | string) {
  const info = await client.upload(scene);
  const file = await client.sceneFile(info.id);
  dropMap();
  state.sceneID = info.id;
  state.scene = file;
  state.info = info;
  state.paths = undefined;
  state.source = info.sources[0]?.id;
  fillSelect(ui.source, info.sources.map((s) => ({ value: s.id, label: s.id })), state.source);
  fillSelect(ui.listener, [{ value: "", label: "Moved by hand" }, ...info.listeners.map((l) => ({ value: l.id, label: l.id }))]);
  ui.sceneInfo.textContent = `${info.name || "Untitled"}: ${info.objects} objects, ${info.surfaces} surfaces, ${info.edges} edges.`;
  ui.warnings.replaceChildren(
    ...info.warnings.map((w) => {
      const li = document.createElement("li");
      li.textContent = w;
      return li;
    }),
  );
  const first = info.listeners[0];
  const lo: Vec3 = info.min ?? [0, 0, 0];
  const hi: Vec3 = info.max ?? [0, 0, 0];
  setListener(first ? { id: first.id, position: first.position } : { position: [(lo[0] + hi[0]) / 2, (lo[1] + hi[1]) / 2, 1.5] });
  clearError();
}

// ---- Pointer ----

let dragging = false;
let moved = false;
let downAt: [number, number] = [0, 0];

function worldAt(ev: PointerEvent): Vec3 | undefined {
  if (!state.scene) return undefined;
  const r = ui.plan.getBoundingClientRect();
  const [x, y] = fit(state.scene, size.w, size.h).toWorld(ev.clientX - r.left, ev.clientY - r.top);
  return [x, y, height()];
}

ui.plan.addEventListener("pointerdown", (ev) => {
  const t = ev.target as Element;
  const src = t.closest("[data-source]");
  if (src) {
    ui.source.value = src.getAttribute("data-source") ?? "";
    ui.source.dispatchEvent(new Event("change"));
    return;
  }
  dragging = true;
  moved = false;
  downAt = [ev.clientX, ev.clientY];
  ui.plan.setPointerCapture(ev.pointerId);
  const named = t.closest("[data-listener]")?.getAttribute("data-listener");
  const l = named ? state.scene?.listeners?.find((p) => p.id === named) : undefined;
  if (l) {
    setListener({ id: l.id, position: l.position });
    return;
  }
  const p = worldAt(ev);
  if (p) setListener({ position: p });
});

ui.plan.addEventListener("pointermove", (ev) => {
  if (!dragging) {
    const p = (ev.target as Element).closest("[data-path]");
    const i = p ? Number(p.getAttribute("data-path")) : undefined;
    if (i !== state.highlight) {
      state.highlight = i;
      draw();
      showPaths();
    }
    return;
  }
  if (!moved && Math.hypot(ev.clientX - downAt[0], ev.clientY - downAt[1]) < 3) return;
  moved = true;
  const p = worldAt(ev);
  if (p) {
    state.listener = { position: p };
    ui.listener.value = "";
    describeListener();
    draw();
    refreshPaths();
  }
});

const endDrag = () => {
  dragging = false;
  ui.hint.hidden = true;
};
ui.plan.addEventListener("pointerup", endDrag);
ui.plan.addEventListener("pointercancel", endDrag);
ui.plan.addEventListener("pointerleave", () => {
  if (!dragging && state.highlight !== undefined) {
    state.highlight = undefined;
    draw();
    showPaths();
  }
});

ui.paths.addEventListener("pointerover", (ev) => {
  const tr = (ev.target as Element).closest("tr[data-path]") as HTMLElement | null;
  state.highlight = tr ? Number(tr.dataset.path) : undefined;
  draw();
  for (const row of ui.paths.tBodies[0]!.rows) row.classList.toggle("hl", row === tr);
});
ui.paths.addEventListener("pointerleave", () => {
  state.highlight = undefined;
  draw();
  for (const row of ui.paths.tBodies[0]!.rows) row.classList.remove("hl");
});

// ---- Controls ----

ui.scene.addEventListener("change", () => {
  client
    .example(ui.scene.value)
    .then(openScene)
    .catch(showError);
});

ui.file.addEventListener("change", async () => {
  const f = ui.file.files?.[0];
  ui.file.value = "";
  if (!f) return;
  try {
    await openScene(await f.text());
    const o = document.createElement("option");
    o.value = "";
    o.textContent = f.name;
    ui.scene.append(o);
    ui.scene.value = "";
  } catch (err) {
    showError(err);
  }
});

ui.source.addEventListener("change", () => {
  state.source = ui.source.value;
  dropMap();
  draw();
  refreshPaths();
});

ui.listener.addEventListener("change", () => {
  const l = state.scene?.listeners?.find((p) => p.id === ui.listener.value);
  if (l) setListener({ id: l.id, position: l.position });
  else if (state.listener) setListener({ position: state.listener.position });
});

ui.height.addEventListener("change", () => {
  if (!state.listener) return;
  const [x, y] = state.listener.position;
  setListener({ position: [x, y, height()] });
  markMapStale();
});

for (const input of [ui.order, ui.bends]) {
  input.addEventListener("change", () => {
    refreshPaths();
    markMapStale();
  });
}
ui.step.addEventListener("change", markMapStale);

ui.clap.addEventListener("click", () => void clap(false));
ui.dry.addEventListener("click", () => void clap(true));
ui.map.addEventListener("click", () => void computeMap());
ui.cancel.addEventListener("click", () => {
  if (state.jobID) client.cancel(state.jobID).catch(showError);
});

dark.addEventListener("change", () => {
  if (state.map) state.map.href = client.mapURL(state.map.jobID, theme(), LEVEL_LO, LEVEL_HI);
  if (!ui.colourbar.hidden) showColourbar();
  draw();
});

new ResizeObserver(([entry]) => {
  if (!entry) return;
  size = { w: Math.floor(entry.contentRect.width), h: Math.floor(entry.contentRect.height) };
  draw();
}).observe(ui.plan);

// ---- Start ----

async function start() {
  showLegend();
  client
    .version()
    .then((v) => {
      ui.engine.textContent = `engine ${v.version}${v.revision ? " (" + v.revision.slice(0, 7) + ")" : ""}, ${v.go}`;
    })
    .catch(() => {});
  const examples = await client.examples();
  fillSelect(ui.scene, examples.map((e) => ({ value: e.name, label: e.title || e.name })));
  if (examples[0]) await openScene(await client.example(examples[0].name));
}

start().catch(showError);

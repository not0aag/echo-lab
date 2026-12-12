// The JSON shapes the local server speaks. They mirror the Go structs in
// internal/report and internal/server; the end-to-end tests check them
// against a running server.

export type Vec3 = [number, number, number];
export type Vec2 = [number, number];

export interface Point {
  id: string;
  position: Vec3;
}

export interface SceneObject {
  id: string;
  kind: "building" | "wall" | "ground";
  material: string;
  footprint?: Vec2[];
  base?: number;
  height?: number;
  polygon?: Vec3[];
  disabled?: boolean;
}

/** An echo-scene file. */
export interface SceneFile {
  format: "echo-scene";
  version: number;
  name?: string;
  objects: SceneObject[];
  sources?: Point[];
  listeners?: Point[];
}

/** What the server says about an uploaded scene. */
export interface SceneInfo {
  id: string;
  name: string;
  objects: number;
  surfaces: number;
  edges: number;
  triangles: number;
  /** The geometry's bounds; null for a scene with no geometry. */
  min: Vec3 | null;
  max: Vec3 | null;
  sources: Point[];
  listeners: Point[];
  materials: { name: string; area_m2: number }[];
  warnings: string[];
}

export interface Path {
  order: number;
  delay_ms: number;
  length_m: number;
  level_db: number[];
  via: string[];
  edges: string[];
  points: Vec3[];
}

export interface PathList {
  bands_hz: number[];
  paths: Path[];
}

export interface Field {
  source: string;
  min: Vec2;
  step: number;
  height: number;
  nx: number;
  ny: number;
  level_db: (number | null)[];
  direct: boolean[];
}

export type JobState = "queued" | "running" | "done" | "failed" | "cancelled";

export interface JobStatus {
  id: string;
  kind: string;
  key?: string;
  state: JobState;
  stage?: string;
  done: number;
  total: number;
  error?: string;
  created: string;
  started?: string;
  finished?: string;
  seq: number;
}

export interface Example {
  name: string;
  title: string;
}

export interface Engine {
  version: string;
  revision?: string;
  modified?: boolean;
  go: string;
}

/** Where to listen: a named listener or any position. */
export type At = { listener: string } | { position: Vec3 };

export interface SolverSettings {
  max_order?: number;
  max_diffraction?: number;
}

export function isFinal(s: JobState): boolean {
  return s === "done" || s === "failed" || s === "cancelled";
}

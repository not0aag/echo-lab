// A small client for echo-lab's local API. It works the same in a browser
// and in Node, so the tests drive a real server through the code the page
// uses.

import { readEvents } from "./sse.ts";
import type { At, Engine, Example, Field, JobStatus, PathList, SceneFile, SceneInfo, SolverSettings } from "./types.ts";
import { isFinal } from "./types.ts";

/** An error the API answered with. */
export class APIError extends Error {
  readonly status: number;
  readonly code: string;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = "APIError";
    this.status = status;
    this.code = code;
  }
}

/** True when err came from an aborted request. */
export function aborted(err: unknown): boolean {
  return err instanceof Error && err.name === "AbortError";
}

export interface GridRequest {
  source?: string;
  step: number;
  height_m?: number;
  margin_m?: number;
  key?: string;
  solver?: SolverSettings;
}

export interface Clip {
  wav: ArrayBuffer;
  /** How far the server turned the clip up to play it, in dB. */
  gainDB: number;
}

export class Client {
  private readonly base: string;

  /** base is where the server is, such as "http://127.0.0.1:8321"; "" means this page's origin. */
  constructor(base = "") {
    this.base = base.replace(/\/$/, "");
  }

  private async call(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<Response> {
    const init: RequestInit = { method, signal };
    if (body !== undefined) {
      init.headers = { "Content-Type": "application/json" };
      init.body = typeof body === "string" ? body : JSON.stringify(body);
    }
    const resp = await fetch(this.base + path, init);
    if (!resp.ok) {
      let code = "http_" + resp.status;
      let message = resp.statusText;
      try {
        const e = (await resp.json()) as { error?: { code?: string; message?: string } };
        code = e.error?.code ?? code;
        message = e.error?.message ?? message;
      } catch {
        // Not one of the API's own errors; keep the status line.
      }
      throw new APIError(resp.status, code, message);
    }
    return resp;
  }

  private async json<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
    return (await (await this.call(method, path, body, signal)).json()) as T;
  }

  version(): Promise<Engine> {
    return this.json("GET", "/api/version");
  }

  examples(): Promise<Example[]> {
    return this.json("GET", "/api/examples");
  }

  example(name: string): Promise<SceneFile> {
    return this.json("GET", "/api/examples/" + encodeURIComponent(name));
  }

  /** Uploads a scene, given as parsed JSON or as the file's text. */
  upload(scene: SceneFile | string): Promise<SceneInfo> {
    return this.json("POST", "/api/scenes", scene);
  }

  /** The scene as the server holds it, in canonical form. */
  sceneFile(id: string): Promise<SceneFile> {
    return this.json("GET", `/api/scenes/${id}/scene`);
  }

  paths(scene: string, source: string, at: At, solver: SolverSettings = {}, signal?: AbortSignal): Promise<PathList> {
    return this.json("POST", `/api/scenes/${scene}/paths`, { source, ...at, solver }, signal);
  }

  /** A hand clap at the source as heard at the listener, or the dry clap. */
  async listen(scene: string, source: string, at: At | null, solver: SolverSettings = {}, signal?: AbortSignal): Promise<Clip> {
    const body = at ? { source, ...at, solver } : { dry: true };
    const resp = await this.call("POST", `/api/scenes/${scene}/listen`, body, signal);
    return { wav: await resp.arrayBuffer(), gainDB: Number(resp.headers.get("Echo-Gain-dB") ?? "0") };
  }

  /** Starts a grid job. A key replaces any unfinished job with that key. */
  grid(scene: string, g: GridRequest): Promise<JobStatus> {
    const { source, key, solver, ...grid } = g;
    return this.json("POST", "/api/jobs", { kind: "grid", scene, source, key, solver, grid });
  }

  job(id: string): Promise<JobStatus> {
    return this.json("GET", `/api/jobs/${id}`);
  }

  cancel(id: string): Promise<JobStatus> {
    return this.json("DELETE", `/api/jobs/${id}`);
  }

  result<T = Field>(id: string): Promise<T> {
    return this.json("GET", `/api/jobs/${id}/result`);
  }

  /** The address of a finished grid job's level map. */
  mapURL(id: string, theme: "light" | "dark", lo: number, hi: number): string {
    return `${this.base}/api/jobs/${id}/map.png?theme=${theme}&lo=${lo}&hi=${hi}`;
  }

  /**
   * Follows a job until it finishes, calling onStatus with every status,
   * and returns the last one. If the stream drops before the job is done it
   * reconnects; each event carries the whole status, so nothing is lost.
   */
  async watch(id: string, onStatus: (s: JobStatus) => void, signal?: AbortSignal): Promise<JobStatus> {
    let last: JobStatus | undefined;
    for (let tries = 0; ; tries++) {
      const resp = await this.call("GET", `/api/jobs/${id}/events`, undefined, signal);
      if (!resp.body) throw new Error("the event stream has no body");
      await readEvents(resp.body, (ev) => {
        const st = JSON.parse(ev.data) as JobStatus;
        if (last && st.seq <= last.seq) return;
        last = st;
        onStatus(st);
        return !isFinal(st.state);
      });
      if (last && isFinal(last.state)) return last;
      signal?.throwIfAborted();
      if (tries >= 5) throw new Error(`lost the progress stream for job ${id}`);
      await new Promise((r) => setTimeout(r, 500 * (tries + 1)));
    }
  }
}

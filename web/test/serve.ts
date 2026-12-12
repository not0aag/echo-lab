// Starts `echo-lab serve` for a test file. Set ECHO_LAB to a built binary
// to skip building one.

import { execFileSync, spawn } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

export interface Running {
  base: string;
  stop(): void;
}

export async function startServer(): Promise<Running> {
  let bin = process.env.ECHO_LAB ?? "";
  let dir = "";
  if (!bin) {
    dir = mkdtempSync(join(tmpdir(), "echo-lab-"));
    bin = join(dir, process.platform === "win32" ? "echo-lab.exe" : "echo-lab");
    execFileSync("go", ["build", "-o", bin, "./cmd/echo-lab"], { cwd: new URL("../..", import.meta.url), stdio: "inherit" });
  }
  const child = spawn(bin, ["serve", "-addr", "127.0.0.1:0", "-quiet"], { stdio: ["ignore", "pipe", "inherit"] });
  const stop = () => {
    child.kill("SIGTERM");
    if (dir) rmSync(dir, { recursive: true, force: true });
  };
  try {
    const base = await new Promise<string>((resolve, reject) => {
      let out = "";
      child.stdout.setEncoding("utf8");
      child.stdout.on("data", (s: string) => {
        out += s;
        const m = /listening on (http:\/\/127\.0\.0\.1:\d+)\//.exec(out);
        if (m) resolve(m[1]!);
      });
      child.on("exit", (code) => reject(new Error(`echo-lab serve exited with ${code}: ${out}`)));
    });
    return { base, stop };
  } catch (err) {
    stop();
    throw err;
  }
}

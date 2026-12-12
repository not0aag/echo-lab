// Builds the page into dist/, which the Go binary embeds:
//
//	npm ci && npm run build
//
// The output is committed, so building echo-lab needs only Go. CI rebuilds
// it and fails if the committed copy is out of date.

import { build } from "esbuild";
import { copyFileSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { PLAN_CSS } from "./src/plan.ts";

const here = new URL(".", import.meta.url).pathname;
const dist = here + "dist/";
rmSync(dist, { recursive: true, force: true });
mkdirSync(dist);

await build({
  entryPoints: [here + "src/main.ts"],
  outfile: dist + "app.js",
  bundle: true,
  format: "esm",
  target: "es2022",
  minify: true,
  legalComments: "none",
  logLevel: "warning",
});
writeFileSync(dist + "style.css", readFileSync(here + "src/page.css", "utf8") + PLAN_CSS.trim() + "\n");
copyFileSync(here + "index.html", dist + "index.html");
copyFileSync(here + "src/icon.svg", dist + "icon.svg");

// Draws docs/images/plan-view.svg, the README's picture of the page's plan
// view, with the page's own drawing code and a real server's answers:
//
//	cd web && node scripts/readme-image.ts
//
// It is the plan as the page draws it, not a screenshot of the page.

import { writeFileSync } from "node:fs";
import { Client } from "../src/api.ts";
import { LEVEL_HI, LEVEL_LO, drawPlan } from "../src/plan.ts";
import { startServer } from "../test/serve.ts";

const server = await startServer();
try {
  const c = new Client(server.base);
  const scene = await c.example("canyon");
  const info = await c.upload(scene);
  const cafe = scene.listeners!.find((l) => l.id === "cafe")!;
  const paths = await c.paths(info.id, "busker", { listener: "cafe" });
  const job = await c.grid(info.id, { source: "busker", step: 1 });
  const last = await c.watch(job.id, () => {});
  if (last.state !== "done") throw new Error(`the grid job ended ${last.state}: ${last.error}`);
  const field = await c.result(job.id);
  const png = Buffer.from(await (await fetch(c.mapURL(job.id, "light", LEVEL_LO, LEVEL_HI))).arrayBuffer());
  const svg = drawPlan({
    scene,
    width: 960,
    height: 600,
    source: scene.sources![0],
    listener: { id: cafe.id, position: cafe.position },
    paths,
    map: { href: "data:image/png;base64," + png.toString("base64"), field },
    standalone: true,
  });
  const out = new URL("../../docs/images/plan-view.svg", import.meta.url);
  writeFileSync(out, svg + "\n");
  console.log(`wrote ${out.pathname} (${Math.round(svg.length / 1024)} KB)`);
} finally {
  server.stop();
}

"""Independent check of echo-lab's diffraction over a long thin wall.

For a straight wall top, the path over it is the shortest route from the
source to some point on the top edge and on to the listener. This script
finds that point by golden-section search (the Go side unfolds the
geometry and solves for it in closed form), computes the extra length z,
and prices the path with its own copy of the ISO 9613-2 screening formula
and the ISO 9613-1 air absorption:

    level = -20 lg d - alpha d - 10 lg(3 + 20 z / lambda)   (capped at 20 dB)

A listener that can see over the wall gets the direct path, and the same
formula with z negative: within a Fresnel zone of the edge the long
wavelengths are still partly screened, and the term is dropped once the
bracket falls to 1 or below.

Usage: python3 barrier.py ID=PATHS.json ...
with one file per listener in validation/barrier.echo.json, each the
output of
  echo-lab paths -json -listener ID validation/barrier.echo.json
"""

import json
import sys
from pathlib import Path

import numpy as np

from crosscheck import BANDS, iso9613_db_per_m

TOP_EDGE = "barrier top 3-4"


def over_the_top(src, rcv, x, top):
    """Shortest path src -> (x, y, top) -> rcv, by golden-section search on y."""

    def length(y):
        p = np.array([x, y, top])
        return np.linalg.norm(p - src) + np.linalg.norm(rcv - p)

    lo, hi = -300.0, 300.0
    g = (np.sqrt(5) - 1) / 2
    a, b = hi - g * (hi - lo), lo + g * (hi - lo)
    for _ in range(200):
        if length(a) < length(b):
            hi = b
        else:
            lo = a
        a, b = hi - g * (hi - lo), lo + g * (hi - lo)
    y = (lo + hi) / 2
    return length(y), np.array([x, y, top])


def lit(src, rcv):
    """Whether the straight line from src to rcv clears the top of the wall."""
    t = (10.0 - src[0]) / (rcv[0] - src[0])
    return src[2] + t * (rcv[2] - src[2]) > 4.0


def expected(src, rcv):
    c = 343.2  # at 20 degrees C
    d = np.linalg.norm(rcv - src)
    length, point = over_the_top(src, rcv, 10.0, 4.0)
    z = length - d
    if lit(src, rcv):
        z, length, point = -z, d, None
    arg = 3 + 20 * z / (c / BANDS)
    dz = np.where(arg > 1, np.minimum(10 * np.log10(np.maximum(arg, 1)), 20.0), 0.0)
    level = -20 * np.log10(d) - iso9613_db_per_m(BANDS) * d - dz
    return length, point, level


def main():
    here = Path(__file__).parent
    scene = json.loads((here / "barrier.echo.json").read_text())
    src = np.array(scene["sources"][0]["position"], dtype=float)
    listeners = {p["id"]: np.array(p["position"], dtype=float) for p in scene["listeners"]}
    worst_len = worst_db = worst_pt = 0.0
    seen = set()
    for arg in sys.argv[1:]:
        lid, path = arg.split("=", 1)
        seen.add(lid)
        paths = json.loads(Path(path).read_text())["paths"]
        length, point, level = expected(src, listeners[lid])
        if point is None:  # in sight: the direct path, screened near the edge
            want, what = [], "direct paths"
        else:
            want, what = [TOP_EDGE], "paths over the top edge"
        found = [p for p in paths if p["edges"] == want and not p["via"]]
        if len(found) != 1:
            sys.exit(f"FAIL: {lid}: {len(found)} {what}")
        got = found[0]
        worst_len = max(worst_len, abs(got["length_m"] - length))
        if point is not None:
            worst_pt = max(worst_pt, float(np.linalg.norm(np.array(got["points"][1]) - point)))
        worst_db = max(worst_db, float(np.max(np.abs(np.array(got["level_db"]) - level))))
    if seen != set(listeners):
        sys.exit(f"FAIL: checked {sorted(seen)}, scene has {sorted(listeners)}")
    print(f"ok: {len(seen)} listeners behind the barrier; worst length error {worst_len:.2e} m, "
          f"edge point {worst_pt:.2e} m, level {worst_db:.2e} dB")
    if worst_len > 1e-6 or worst_pt > 1e-4 or worst_db > 1e-4:
        sys.exit("FAIL: errors above tolerance (1e-6 m, 1e-4 m, 1e-4 dB)")


if __name__ == "__main__":
    main()

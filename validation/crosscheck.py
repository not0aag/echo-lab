"""Independent check of echo-lab's image sources and air absorption.

For a rectangular room the image sources form a lattice: along each axis
the source at x has images at 2mL + x and 2mL - x, and which walls each
image reflects off follows from m alone. This script builds that lattice
with numpy, prices each path with its own implementation of the
ISO 9613-1 air absorption formula, and compares the result with what the
Go solver reports for the same room (validation/shoebox.echo.json).

It shares no code with the engine: the Go side mirrors points in planes
and walks reflection points back from the listener; this side never
places a reflection point at all.

Usage: python3 crosscheck.py PATHS.json
where PATHS.json is the output of
  echo-lab paths -json -search exhaustive -order 3 validation/shoebox.echo.json
"""

import itertools
import json
import sys
from pathlib import Path

import numpy as np

ORDER = 3
BANDS = np.array([63, 125, 250, 500, 1000, 2000, 4000, 8000], dtype=float)


def iso9613_db_per_m(f, temp_c=20.0, rh=50.0, pa=101.325):
    """ISO 9613-1:1993 equations (3) to (5) and annex B, in dB/m."""
    pr, t0, t01 = 101.325, 293.15, 273.16
    t = temp_c + 273.15
    psat_ratio = 10 ** (-6.8346 * (t01 / t) ** 1.261 + 4.6151)
    h = rh * psat_ratio * (pr / pa)
    fro = (pa / pr) * (24 + 4.04e4 * h * (0.02 + h) / (0.391 + h))
    frn = (pa / pr) * (t / t0) ** -0.5 * (9 + 280 * h * np.exp(-4.170 * ((t / t0) ** (-1 / 3) - 1)))
    return 8.686 * f**2 * (
        1.84e-11 * (pr / pa) * (t / t0) ** 0.5
        + (t / t0) ** -2.5 * (0.01275 * np.exp(-2239.1 / t) / (fro + f**2 / fro) + 0.1068 * np.exp(-3352.0 / t) / (frn + f**2 / frn))
    )


def axis_images(x, length):
    """Images along one axis: (position, reflections off the low wall, off the high wall)."""
    out = []
    for m in range(-ORDER, ORDER + 1):
        out.append((2 * m * length + x, abs(m), abs(m)))
        if m >= 1:
            out.append((2 * m * length - x, m - 1, m))
        else:
            out.append((2 * m * length - x, 1 - m, -m))
    return out


def expected(scene):
    walls = {o["id"]: o["material"] for o in scene["objects"]}
    refl = {k: 1 - np.array(v["absorption"]) for k, v in scene["materials"].items()}
    size = np.array([8.0, 6.0, 3.0])
    src = np.array(scene["sources"][0]["position"])
    rcv = np.array(scene["listeners"][0]["position"])
    air = iso9613_db_per_m(BANDS)
    axes = [axis_images(src[i], size[i]) for i in range(3)]
    names = [("x0", "x1"), ("y0", "y1"), ("z0", "z1")]
    paths = []
    for combo in itertools.product(*axes):
        counts = {}
        for (pos, lo, hi), (nlo, nhi) in zip(combo, names):
            counts[nlo], counts[nhi] = lo, hi
        order = sum(counts.values())
        if order > ORDER:
            continue
        image = np.array([c[0] for c in combo])
        length = np.linalg.norm(image - rcv)
        gain = np.ones(8) / length**2 * 10 ** (-air * length / 10)
        for wall, n in counts.items():
            gain = gain * refl[walls[wall]] ** n
        paths.append((order, length, 10 * np.log10(gain), counts))
    return sorted(paths, key=lambda p: (p[1], p[0]))


def main():
    here = Path(__file__).parent
    scene = json.loads((here / "shoebox.echo.json").read_text())
    got = json.loads(Path(sys.argv[1]).read_text())["paths"]
    got.sort(key=lambda p: (p["length_m"], p["order"]))
    want = expected(scene)
    if len(got) != len(want):
        sys.exit(f"FAIL: echo-lab found {len(got)} paths, the lattice has {len(want)}")
    worst_len, worst_db = 0.0, 0.0
    for g, (order, length, level, counts) in zip(got, want):
        if g["order"] != order:
            sys.exit(f"FAIL: order {g['order']} vs {order} at {length:.6f} m")
        worst_len = max(worst_len, abs(g["length_m"] - length))
        worst_db = max(worst_db, float(np.max(np.abs(np.array(g["level_db"]) - level))))
        # The walls each path reflects off must match too.
        seen = {}
        for w in g["via"]:
            seen[w] = seen.get(w, 0) + 1
        if any(seen.get(w, 0) != n for w, n in counts.items()):
            sys.exit(f"FAIL: walls {g['via']} vs {counts} at {length:.6f} m")
    print(f"ok: {len(got)} paths up to order {ORDER}; worst length error {worst_len:.2e} m, worst level error {worst_db:.2e} dB")
    if worst_len > 1e-9 or worst_db > 1e-6:
        sys.exit("FAIL: errors above tolerance (1e-9 m, 1e-6 dB)")


if __name__ == "__main__":
    main()

#!/usr/bin/env python3
"""Time parser commands on the same file lists, with interleaved runs and a warm page cache.

Usage: bench.py CORPUS_DIR OUT.json NAME=BINARY [NAME=BINARY ...] [--runs small=30,full=7]

Each case gets one discarded warm-up run per binary, which also fills the page cache. The order
of the binaries alternates between rounds. CPU time and peak RSS come from wait4().
"""
import json, os, statistics, sys, time

RUNS = {"small": 40, "median": 40, "large": 20, "full": 7}


def once(binary, root, listing):
    null = os.open(os.devnull, os.O_WRONLY)
    start = time.perf_counter()
    pid = os.posix_spawn(binary, [binary, "summary", root, listing], os.environ,
                         file_actions=[(os.POSIX_SPAWN_DUP2, null, 1)])
    _, status, ru = os.wait4(pid, 0)
    wall = time.perf_counter() - start
    os.close(null)
    if status != 0:
        sys.exit(f"{binary} failed on {listing}: status {status}")
    rss = ru.ru_maxrss if sys.platform == "darwin" else ru.ru_maxrss * 1024
    return {"wall_ms": wall * 1e3, "cpu_ms": (ru.ru_utime + ru.ru_stime) * 1e3, "rss_mb": rss / 1e6}


def stats(samples, key):
    v = sorted(s[key] for s in samples)
    q = statistics.quantiles(v, n=4)
    return {"median": statistics.median(v), "min": v[0], "max": v[-1], "iqr": q[2] - q[0]}


args = sys.argv[1:]
if "--runs" in args:
    i = args.index("--runs")
    for pair in args[i + 1].split(","):
        k, n = pair.split("=")
        RUNS[k] = int(n)
    del args[i:i + 2]
corpus, out, *pairs = args
bins = [p.split("=", 1) for p in pairs]
root = os.path.join(corpus, "projects")
info = json.load(open(os.path.join(corpus, "cases.json")))
result = {}
for case, runs in RUNS.items():
    if runs == 0:
        continue
    listing = os.path.join(corpus, case + ".list")
    samples = {name: [] for name, _ in bins}
    for name, path in bins:
        once(path, root, listing)
    for r in range(runs):
        for name, path in (bins if r % 2 == 0 else bins[::-1]):
            samples[name].append(once(path, root, listing))
    for name, _ in bins:
        s = {k: stats(samples[name], k) for k in ("wall_ms", "cpu_ms", "rss_mb")}
        s["mb_per_s"] = info[case]["bytes"] / 1e6 / (s["wall_ms"]["median"] / 1e3)
        result.setdefault(case, {**info[case], "runs": runs})[name] = s
        w = s["wall_ms"]
        print(f"{case:7} {name:12} n={runs:<3} wall {w['median']:9.2f} ms (IQR {w['iqr']:.2f}, {w['min']:.2f}-{w['max']:.2f})"
              f"  cpu {s['cpu_ms']['median']:9.2f} ms  rss {s['rss_mb']['median']:7.1f} MB  {s['mb_per_s']:7.0f} MB/s")
json.dump(result, open(out, "w"), indent=2)

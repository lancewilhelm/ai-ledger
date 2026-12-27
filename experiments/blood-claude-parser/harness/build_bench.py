#!/usr/bin/env python3
"""Time clean builds and one-line rebuilds of both versions, on copies outside the repo.

Usage: build_bench.py WORK_DIR SLIM_GO_DIR OUT.json   (needs `go` and `blood` on PATH)

"clean" starts with the toolchain's own library ready but no project output: Go gets a cache
that holds only the compiled standard library, and Blood an empty store and cache. "rebuild"
changes one string in the parser file, a new one each time.
"""
import json, os, shutil, statistics, subprocess, sys, time

here = os.path.dirname(os.path.abspath(__file__))
repo = os.path.abspath(os.path.join(here, "../../.."))
work, slim, out = map(os.path.abspath, sys.argv[1:4])
shutil.rmtree(work, ignore_errors=True)
os.makedirs(work)
RUNS = 5
GO = ["go", "build", "-trimpath", "-ldflags=-s -w", "-o", os.path.join(work, "bin")]


def timed(cmd, cwd, env):
    start = time.perf_counter()
    subprocess.run(cmd, cwd=cwd, env={**os.environ, **env}, check=True, stdout=subprocess.DEVNULL)
    return time.perf_counter() - start


std = os.path.join(work, "gostd")
print("go std library:", round(timed(["go", "build", "-trimpath", "std"], slim, {"GOCACHE": std}), 1), "s")

full = os.path.join(work, "full")
shutil.copytree(os.path.join(repo, "internal"), os.path.join(full, "internal"))
shutil.copytree(os.path.join(here, "../go"), os.path.join(full, "cmd"))
for f in ("go.mod", "go.sum"):
    shutil.copy(os.path.join(repo, f), full)
slim_copy = shutil.copytree(slim, os.path.join(work, "slim"))
blood = shutil.copytree(os.path.join(here, "../blood"), os.path.join(work, "blood"),
                        ignore=shutil.ignore_patterns(".blood", "*_tests.blood"))


def go_case(cwd, pkg):
    cache = os.path.join(work, "gocache")

    def reset():
        shutil.rmtree(cache, ignore_errors=True)
        subprocess.run(["cp", "-cR", std, cache], check=True)
    return GO + [pkg], cwd, {"GOCACHE": cache}, reset, "internal/parser/claude.go", '"Claude " +'


def blood_case():
    db, cache = os.path.join(work, "db"), os.path.join(work, "bcache")

    def reset():
        for d in (db, cache):
            shutil.rmtree(d, ignore_errors=True)
    cmd = ["blood", "--db", db, "build", "-o", os.path.join(work, "bin")]
    return cmd, blood, {"BLOOD_CACHE_DIR": cache}, reset, "parser.blood", '"Claude ${'


result = {}
for name, (cmd, cwd, env, reset, edit, needle) in {
    "go (production package)": go_case(full, "./cmd"),
    "go (Claude parser only)": go_case(slim_copy, "."),
    "blood": blood_case(),
}.items():
    clean, rebuild = [], []
    for _ in range(RUNS):
        reset()
        clean.append(timed(cmd, cwd, env))
    path = os.path.join(cwd, edit)
    source = open(path).read()
    assert source.count(needle) == 1
    for i in range(RUNS):
        open(path, "w").write(source.replace(needle, needle.replace("Claude", f"Claude{i}")))
        rebuild.append(timed(cmd, cwd, env))
    size = os.path.getsize(os.path.join(work, "bin"))
    result[name] = {"clean_s": clean, "rebuild_s": rebuild, "bytes": size}
    print(f"{name:26} clean {statistics.median(clean):6.2f} s ({min(clean):.2f}-{max(clean):.2f})"
          f"  rebuild {statistics.median(rebuild):5.2f} s ({min(rebuild):.2f}-{max(rebuild):.2f})  {size / 1e6:.2f} MB")
json.dump(result, open(out, "w"), indent=2)

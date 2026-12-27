#!/usr/bin/env python3
"""Clone ~/.claude/projects (read-only source) and write the file lists the harness uses.

Usage: snapshot.py OUTSIDE_REPO_DIR
"""
import json, os, subprocess, sys

dest = os.path.abspath(sys.argv[1])
root = os.path.join(dest, "projects")
if not os.path.exists(root):
    os.makedirs(dest, exist_ok=True)
    # -c makes an APFS clone, so the copy is quick and takes no extra space at first.
    subprocess.run(["cp", "-cRp", os.path.expanduser("~/.claude/projects"), root], check=True)

files = []
for d, _, names in os.walk(root):
    for n in names:
        if n.endswith(".jsonl"):
            p = os.path.join(d, n)
            files.append((os.path.getsize(p), os.path.relpath(p, root)))
files.sort()
cases = {
    "small": [files[len(files) // 4]],
    "median": [files[len(files) // 2]],
    "large": [files[-1]],
    "full": sorted(files, key=lambda f: f[1]),
}
info = {}
for name, chosen in cases.items():
    with open(os.path.join(dest, name + ".list"), "w") as f:
        f.writelines(rel + "\n" for _, rel in chosen)
    info[name] = {"files": len(chosen), "bytes": sum(s for s, _ in chosen)}
with open(os.path.join(dest, "cases.json"), "w") as f:
    json.dump(info, f, indent=2)
print(json.dumps(info, indent=2))

#!/usr/bin/env python3
"""Write a copy of the Go command that contains only the Claude parser and what it uses.

The production package also links SQLite and ten other parsers, which makes its size and build
time a poor match for the port. Usage: slim_go.py NEW_DIR
"""
import os, re, shutil, sys

here = os.path.dirname(os.path.abspath(__file__))
repo = os.path.abspath(os.path.join(here, "../../.."))
dest = os.path.abspath(sys.argv[1])


def read(p):
    return open(os.path.join(repo, p)).read()


def write(p, text):
    p = os.path.join(dest, p)
    os.makedirs(os.path.dirname(p), exist_ok=True)
    open(p, "w").write(text)


def block(text, start):
    i = text.index(start)
    return text[i:text.index("\n}\n", i) + 3]


for d in ("internal/pricing", "internal/protocol"):
    shutil.copytree(os.path.join(repo, d), os.path.join(dest, d), ignore=shutil.ignore_patterns("*_test.go"))
shutil.copy(os.path.join(here, "../go/main.go"), os.path.join(dest, "main.go"))
shutil.copy(os.path.join(repo, "go.sum"), dest)
write("go.mod", re.search(r"module.*?\ngo [\d.]+\n", read("go.mod"), re.S).group(0) +
      "\nrequire " + re.search(r"github.com/klauspost/compress \S+", read("go.mod")).group(0) + "\n")
write("internal/store/store.go", 'package store\n\nimport "github.com/lancewilhelm/ai-ledger/internal/protocol"\n\n' +
      block(read("internal/store/store.go"), "type ParsedFileBundle struct"))
write("internal/parser/claude.go", read("internal/parser/claude.go"))

p = read("internal/parser/parser.go")
switch = block(p, "func (r *Registry) Parse(")
p = p.replace(switch, "func (r *Registry) Parse(ctx context.Context, in FileInput) (*store.ParsedFileBundle, error) {\n"
              "\treturn r.parseClaude(ctx, in)\n}\n")
for start in ("func isSQLiteFile(", "func prepareSQLitePath("):
    p = p.replace(block(p, start), "")
p = p.replace('\t"fmt"\n', "").replace('\t"github.com/lancewilhelm/ai-ledger/internal/protocol"\n', "")
write("internal/parser/parser.go", p)
l = read("internal/parser/limits.go")
write("internal/parser/limits.go", 'package parser\n\nimport "time"\n\nconst (\n\tminValidWaitMs = 200\n\tmaxValidWaitMs = 30 * 60 * 1000\n)\n\n' +
      block(l, "func parseAnyTimePtr(") + "\n" + block("".join(read("internal/parser/" + f) for f in sorted(os.listdir(os.path.join(repo, "internal/parser")))), "func clampWaitMs("))

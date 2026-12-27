# Porting the Claude Code parser to Blood

An experiment from 2026-12-26: is [Blood](https://github.com/anomalyco/blood) worth using here?
The Go parser is still the production path. Nothing in the server, collector, Docker image or
releases uses this directory.

## Recommendation: wait

The port works. It gives the same output as the Go parser on all 514 real transcripts, and it is
2 to 6 times faster. It is not worth adopting yet:

- **The speed solves no current problem.** Go parses the whole 2.3 GB history in 6.2 seconds.
- **The language still changes quickly.** The repository has six release tags, all from the last five
  days, and v0.0.24 alone ships 135 migration rules. There is no backward compatibility before 1.0.
- **This parser is a favorable case.** It is mostly JSON scanning, which is where Blood's standard
  library is strongest. The rest of ai-ledger is SQLite, HTTP and an embedded web UI, which this
  experiment did not test.

Look again when Blood promises some compatibility between releases. A small offline tool would be
a sensible first real use. Porting the Codex parser now would mostly repeat this result.

## Before and after

Go is the production parser behind a small command (`go/`). Blood is the port (`blood/`).
Times are medians, with the interquartile range in parentheses.

| Metric | Go | Blood | Difference |
|---|---:|---:|---:|
| Small session, 0.63 MB: wall time | 3.76 ms (0.31) | 1.80 ms (0.14) | 2.1x faster |
| Median session, 1.95 MB: wall time | 8.85 ms (0.46) | 3.69 ms (0.13) | 2.4x faster |
| Largest session, 94 MB: wall time | 226 ms (3.6) | 38.2 ms (0.7) | 5.9x faster |
| Full snapshot, 514 files, 2,326 MB: wall time | 6.18 s (0.14) | 1.48 s (0.02) | 4.2x faster |
| Full snapshot: throughput | 376 MB/s | 1,569 MB/s | 4.2x |
| Full snapshot: CPU time | 7.53 s | 1.48 s | 5.1x less |
| Full snapshot: peak memory | 46.1 MB | 37.4 MB | 19% less |
| Largest session: peak memory | 40.8 MB | 19.8 MB | 51% less |
| Largest session as `.zst`: wall time | 243 ms (11) | 71.6 ms (3.2) | 3.4x faster |
| Largest session as `.zst`: peak memory | 53.0 MB | 201 MB | **3.8x more** |
| Binary size | 3.33 MB [1] | 0.60 MB | 5.5x smaller |
| Clean build | 0.35 s [1] | 1.16 s | **3.3x slower** |
| Rebuild after a one-line change | 0.16 s [1] | 0.63 s | **3.9x slower** |
| Lines of code: parser and helpers | 781 [2] | 852 | 9% more |
| Lines of code: command and output | 207 | 214 | about equal |

[1] A Go build with only the Claude parser and what it uses (`harness/slim_go.py`). The production
parser package also links SQLite and the other parsers: 7.84 MB, 2.74 s clean, 0.26 s rebuild.

[2] Non-blank, non-comment lines of `claude.go`, plus the shared helpers that it uses. Pricing is
excluded, because the port does not have it.

### Where the two versions do different work

- **Cost estimates:** only Go computes them. Removing them from Go made no measurable difference
  (6.15 s with them and 6.25 s without, four runs each).
- **`.zst` files:** Go decompresses as a stream. Blood 0.0.24 only offers whole-buffer
  decompression, which explains the memory figure.
- **Line copies:** Go copies every line before it parses it. Blood parses inside its read buffer.
- **Threads:** both parse on one thread, but Go's garbage collector also uses other cores. That is
  why Go's CPU time is higher than its wall time.

### Is it the language or the library?

Mostly the JSON library, as far as I can tell. Both versions make the same nested decoding passes.
Go needs 1.0 to 1.1 s just to validate the snapshot's JSON, and 2.4 s to decode the outer rows with
`encoding/json`. Garbage collection is a small part: turning it off saved about 10% in a single run.

There is cheaper speed in Go, if it is ever wanted. Decoding the outer rows with `encoding/json/v2`
took 1.45 s instead of 2.36 s in an isolated test. I did not check whether that keeps the same
behavior. Avoiding the line copies in `scanJSONL` saved about 6% in two quick runs and kept the output identical.

## Correctness

**Real transcripts:** byte-identical output for all 514 files, in both modes. No mismatches.

| Snapshot totals (the same in both) | |
|---|---:|
| Sessions | 514 |
| Messages | 34,625 |
| Tool calls | 37,486 |
| API calls, after `requestId` deduplication | 32,090 |
| Limit events | 27 |

The `records` mode compares every field of every record: IDs, timestamps, tokens by type and model,
wait times and limit windows. Long texts are compared by length and SHA-256. Estimated costs are the
only field left out.

**Synthetic fixtures:** 17 files, also byte-identical. They cover streamed rows, tool results, limit
events, subagents, timestamps, titles, `.zst`, and the odd rules of Go's `encoding/json`.

**Known differences**, neither of which occurs in the snapshot:

- **Invalid UTF-8:** Go replaces the bad bytes. Blood's JSON parser rejects the row, so it is lost.
- **Nesting deeper than 128 levels:** Blood rejects the row. Go allows 10,000. The snapshot's
  deepest row has 19.

## What porting was like

**Good**

- The first build that linked passed every fixture, and then the full snapshot.
- `std.json.Pull`, SHA-256, zstd and file reading were all in the standard library.
- Most compiler messages named the exact place and suggested a fix. `check` takes about 0.2 s.
- The guide and the agent skill were accurate enough to write 1,000 lines from.
- The tests also pass with the address sanitizer on.

**Problems**

- **Slices from the JSON parser can't be kept.** The ownership checker ties what `Pull.read_raw`
  returns to the parser, although it points into the input. Re-slicing the input was still refused
  in four functions, with "the compiler can't rule out" a stale view. The port keeps byte offsets
  instead. Four of the five failed checks were about ownership.
- **Decoding is long.** `json.blood` has 375 lines for what Go does mostly with struct tags. I did
  not use `@derive(std.Json)`, because the port has to copy Go's rules for key case, nulls and raw values.
- **Small gaps:** `trim` is ASCII only, the RFC 3339 parser is stricter than Go's, and zstd has no
  streaming decoder.
- **An easy mistake:** `if try f() is .Ok(x)` groups as `try (f() is .Ok(x))`. The error only says
  that `x` is unknown.

I found no compiler crash or wrong result.

**Not a Blood problem, but it affects this Mac:** `clang` can't link anything here by default. Xcode's
linker is older than the macOS 27.2 SDK in the Command Line Tools. Setting `SDKROOT` to the 26.5 SDK
works. Updating Xcode should fix it.

## How it was measured

- **Machine:** Apple M4 Pro, 14 cores, 48 GB, macOS 27.2.1 (26B131). It was in normal use, with a
  load average of 2 to 5.
- **Versions:** Go 1.27.4. Blood 0.0.24 (store vintage `#e480e909`), macOS arm64 release archive.
- **Builds:** `go build -trimpath -ldflags="-s -w"`, and `blood build`, which optimizes by default.
- **Runs:** 40 for small and median, 20 for large, 7 for full. Each binary had one discarded warm-up
  run, and the order alternated.
- **Cache:** the files were already in the page cache. Cold disk reads were not measured, and they
  would narrow the gap.
- **Small sessions:** process startup is part of the time, which is why the ratio is lower.
- **Go before and after:** the Go numbers recorded before the port existed were 4.42 ms, 10.6 ms,
  224 ms and 6.24 s. The table uses the later run, where both versions alternated.
- **Clean builds:** Go had its standard library compiled already, as Blood's archive does. Five runs each.
- **Snapshot:** an APFS clone of `~/.claude/projects`, kept outside the repository. Small and median
  are the files at the 25th and 50th percentile by size.

## Reproduce

Run from this directory. `$W` must be outside the repository, because the snapshot and the
output derived from it are private.

```sh
W=/some/private/dir; mkdir -p $W/bin

# Blood 0.0.24 in its own folder. Read tools/install/install.sh first. It does not edit shell files.
curl -fsSLo $W/install.sh https://raw.githubusercontent.com/anomalyco/blood/v0.0.24/tools/install/install.sh
sh $W/install.sh --version 0.0.24 --root $W/blood
export PATH=$W/blood/bin:$PATH
export SDKROOT=/Library/Developer/CommandLineTools/SDKs/MacOSX26.5.sdk  # only if clang can't link

go build -trimpath -ldflags="-s -w" -o $W/bin/go ./go
(cd blood && blood --db $W/db check && blood --db $W/db test && blood --db $W/db build -o $W/bin/blood)

# Parity on the fixtures, then on a new snapshot
harness/parity.sh $W/bin/go $W/bin/blood fixtures/projects fixtures/fixtures.list $W/fixtures-out
python3 harness/snapshot.py $W/corpus
harness/parity.sh $W/bin/go $W/bin/blood $W/corpus/projects $W/corpus/full.list $W/full-out

# Speed, CPU and memory (about 90 seconds), then builds
python3 harness/bench.py $W/corpus $W/bench.json go=$W/bin/go blood=$W/bin/blood
python3 harness/slim_go.py $W/slim && python3 harness/build_bench.py $W/build $W/slim $W/build.json
```

A new snapshot gives different totals, because the logs keep growing. The Go output for the fixtures
is saved in `fixtures/expected-*.tsv`.

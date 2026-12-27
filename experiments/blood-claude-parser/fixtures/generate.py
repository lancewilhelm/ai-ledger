#!/usr/bin/env python3
"""Write the synthetic transcripts. Nothing here comes from real logs.

Needs the `zstd` command for the compressed fixture. Regenerate the expected output with
the Go command (see REPORT.md), never by hand.
"""
import json, os, subprocess

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.join(HERE, "projects")
A = "-Users-demo-projects-alpha"


def write(rel, lines, end=b"\n"):
    path = os.path.join(ROOT, rel)
    os.makedirs(os.path.dirname(path), exist_ok=True)
    raw = b"\n".join(l if isinstance(l, bytes) else
                     (l if isinstance(l, str) else json.dumps(l, ensure_ascii=False, separators=(",", ":"))).encode()
                     for l in lines)
    with open(path, "wb") as f:
        f.write(raw + (end if lines else b""))
    return path


def t(sec, ms=0):
    return f"2026-03-01T10:{sec // 60:02}:{sec % 60:02}.{ms:03}Z"


def usage(i=3, o=10, read=0, c5=0, c1=0, total=None, **kw):
    u = {"input_tokens": i, "cache_creation_input_tokens": c5 + c1 if total is None else total,
         "cache_read_input_tokens": read, "output_tokens": o, "service_tier": "standard"}
    if c5 or c1:
        u["cache_creation"] = {"ephemeral_5m_input_tokens": c5, "ephemeral_1h_input_tokens": c1}
    u.update(kw)
    return u


def base(ts, **kw):
    return {"parentUuid": "p-1", "isSidechain": False, "sessionId": "sess-a", "cwd": "/Users/demo/projects/alpha",
            "version": "2.1.0", "gitBranch": "main", "entrypoint": "cli", "timestamp": ts, **kw}


def user(ts, content, **kw):
    return base(ts, type="user", uuid="u-" + ts, message={"role": "user", "content": content}, **kw)


def asst(ts, req, content, u=None, model="claude-opus-5-5", stop=None, mid="msg_1", **kw):
    m = {"id": mid, "type": "message", "role": "assistant", "model": model, "stop_reason": stop, "content": content}
    if u is not None:
        m["usage"] = u
    r = base(ts, type="assistant", uuid="a-" + ts, message=m, **kw)
    if req:
        r["requestId"] = req
    return r


def use(i, name="Bash", inp=None):
    return {"type": "tool_use", "id": i, "name": name, "input": {"command": "ls"} if inp is None else inp}


def result(i, content, **kw):
    return {"type": "tool_result", "tool_use_id": i, "content": content, **kw}


# A normal session: one request streamed over three rows, tools, titles and a reported cost.
session = [
    user(t(0), "  Fix the <b>parser</b> & tests\nsecond line"),
    {"type": "api-request", "requestId": "req-1", "timestamp": t(1)},
    asst(t(4), "req-1", [{"type": "thinking", "thinking": "hm <ok>", "signature": "x"}], usage(3, 5, 100, 20, 30), thinkingDurationMs=1200, effort="high"),
    asst(t(5), "req-1", [{"type": "text", "text": "Working on it \u2028 now"}], usage(3, 5, 100, 20, 30)),
    asst(t(6), "req-1", [use("tool-1"), use("tool-1"), use("tool-2", "Read", {"path": "a&b<c>.go"})], usage(3, 90, 100, 20, 30, output_tokens_details={"thinking_tokens": 40}), stop="tool_use"),
    user(t(8), [result("tool-1", "plain output"), result("tool-2", [{"type": "text", "text": "a"}, {"type": "image"}, {"type": "text", "text": "b"}], is_error=True)]),
    user(t(9), [result("missing", "ignored"), {"type": "text", "text": "one"}, {"type": "text", "text": ""}, {"type": "text", "text": "two"}]),
    asst(t(12), "req-2", [{"type": "text", "text": "Done"}], usage(1, 7, total=55, server_tool_use={"web_search_requests": 2, "web_fetch_requests": 1}), model="claude-haiku-5-5", mid="msg_2", stop="end_turn"),
    asst(t(13), "req-2", [], usage(1, 6, total=99), model="claude-haiku-5-5", mid="msg_2"),
    {"type": "cost-state", "totalCostUSD": 0.1234567890123},
    {"type": "custom-title", "customTitle": "Parser work", "sessionId": "sess-a"},
]
path = write(f"{A}/session.jsonl", session)
subprocess.run(["zstd", "-q", "-f", path, "-o", os.path.join(ROOT, A, "compressed.jsonl.zst")], check=True)

write(f"{A}/sess-a/subagents/agent-1.jsonl", [
    user(t(0), "Explore", **{}) | {"isSidechain": True},
    asst(t(2), "req-9", [{"type": "text", "text": "Found"}], usage(2, 4)) | {"isSidechain": True},
])
write(f"{A}/empty.jsonl", [])
write(f"{A}/metadata-only.jsonl", [{"type": "custom-title", "customTitle": "x"}, {"type": "summary", "timestamp": t(0)}])
write(f"{A}/no-session-id.jsonl", [
    {"type": "user", "timestamp": t(0), "message": {"content": "/clear \t"}},
    {"type": "user", "timestamp": t(1), "message": {"content": " \u00a0\u3000 "}},
    {"type": "assistant", "timestamp": t(2), "message": {"content": "string content", "usage": usage()}},
    {"type": "assistant", "timestamp": t(3), "message": {"id": "msg_x", "content": [], "usage": None}},
])

# Limit events: structured, by window, warnings, text fallbacks and one that is not a limit.
info = lambda **kw: {"rate_limit_info": kw}
write(f"{A}/limits.jsonl", [
    asst(t(0), "r0", [{"type": "text", "text": "hi"}], usage()),
    asst(t(1), "r1", [{"type": "text", "text": "limit"}], model="<synthetic>", isApiErrorMessage=True, apiErrorParams=info(rateLimitType=" Five_Hour ", resetsAt=1772400000, status="rejected")),
    asst(t(2), "r2", [{"type": "text", "text": "limit"}], model="", isApiErrorMessage=True, apiErrorParams=info(window="seven_day", resetsAt="2026-03-08T00:00:00+02:00", status="allowed_warning")),
    asst(t(3), "r3", [{"type": "text", "text": "x"}], isApiErrorMessage=True, apiErrorParams=info(resetsAt=1772400000123)),
    asst(t(4), "r4", [{"type": "text", "text": "x"}], isApiErrorMessage=True, apiErrorParams=info(resetsAt=1772400000123456789)),
    asst(t(5), "r5", [{"type": "text", "text": "x"}], isApiErrorMessage=True, apiErrorParams=info(resetsAt=-4.5)),
    asst(t(6), "r6", [{"type": "text", "text": "You've HIT YOUR session limit"}], isApiErrorMessage=True, apiErrorParams={}),
    asst(t(7), "r7", [{"type": "text", "text": "You've hit your weekly limit"}], isApiErrorMessage=True, apiErrorParams={"rate_limit_info": None}),
    asst(t(8), "r8", "Claude AI usage limit reached| 1772409999 later", isApiErrorMessage=True),
    asst(t(9), "r9", "Claude AI usage limit reached|soon, monthly", isApiErrorMessage=True, apiErrorParams={"rate_limit_info": {"status": 5}}),
    asst(t(10), "r10", [{"type": "text", "text": "Overloaded"}], isApiErrorMessage=True),
    asst("bad time", "r11", [{"type": "text", "text": "hit your limit"}], isApiErrorMessage=True),
])

# Decoding rules of encoding/json that the port has to copy.
write(f"{A}/json-rules.jsonl", [
    b"", b"   \t ", b"not json", b"[1,2]", b"null", b'"text"', b"{", b'{"type":"user"} trailing',
    '{"TYPE":"user","SessionID":"folded","timestamp":"%s","message":{"Content":"case folded keys"},"UUID":"x"}' % t(0),
    '{"type":"assistant","type":"user","timestamp":"%s","message":{"content":"last key wins"}}' % t(1),
    '{"\\u0074ype":"user","timestamp":"%s","message":{"content":"escaped key \\u00e9 \\ud83d\\ude00 \\ud800 end \\/ \\b\\f\\u0000"}}' % t(2),
    '{"type":"user","timestamp":5,"message":{"content":"wrong type drops the row"}}',
    '{"type":"user","timestamp":null,"uuid":null,"message":{"content":"null keeps the zero value"}}',
    '{"type":"user","timestamp":"%s"}' % t(3),
    '{"type":"user","timestamp":"%s","message":null}' % t(4),
    '{"type":"user","timestamp":"%s","message":"text"}' % t(5),
    '{"type":"user","timestamp":"%s","message":{"content":[{"type":"text","text":"ok"},{"type":"text","text":7}]}}' % t(6),
    '{"type":"user","timestamp":"%s","message":{"content":[null,{"type":"text","text":"after null"}]}}' % t(7),
    '{"type":"user","timestamp":"%s","message":{"content":{"type":"text"}}}' % t(8),
    '  { "type" : "assistant" , "timestamp" : "%s" , "requestId" : "s1", "message" : { "model" : "m" , "content" : [ { "type" : "text" , "text" : "sp aced <&>" } , 5 , "s" , null, { "type" : "tool_use" , "id" : "" , "name" : "N" }, { "type" : "tool_use" , "id" : "z" , "input" : null } ] } }  \r' % t(9),
    '{"type":"user","timestamp":"%s","message":{"content":[{"type":"tool_result","tool_use_id":"z","content":{"a": 1}},{"type":"tool_result","tool_use_id":"z","content":[{"text":"q"},{"text":1}],"is_error":null}]}}' % t(10),
    '{"type":"assistant","timestamp":"%s","message":null}' % t(11),
    '{"type":"assistant","timestamp":"%s","requestId":"n1","message":{"usage":{"input_tokens":1.0}}}' % t(12),
    '{"type":"assistant","timestamp":"%s","requestId":"n2","message":{"usage":{"input_tokens":1e2}}}' % t(13),
    '{"type":"assistant","timestamp":"%s","requestId":"n3","message":{"usage":{"input_tokens":9223372036854775808}}}' % t(14),
    '{"type":"assistant","timestamp":"%s","requestId":"n4","message":{"usage":{"input_tokens":-7,"output_tokens":-0,"service_tier":"a<\\"\\\\\\n\\u0001\\u007f\\u2029é","cache_creation":null}}}' % t(15),
    '{"type":"assistant","requestId":"n5","message":{"model":"later","usage":{"output_tokens":3,"output_tokens":4}}}',
    '{"type":"cost-state","totalCostUSD":12}', '{"type":"cost-state","totalCostUSD":null}', '{"type":"cost-state","totalCostUSD":"1"}',
    '{"type":"user","timestamp":"%s","message":{"content":"no final newline","content":null}}' % t(16),
    '{"type":"user","timestamp":"%s","message":{"content":"no final newline"}}' % t(17),
], end=b"")

# Every timestamp format that parseFlexibleTime accepts, and some that it refuses.
stamps = ["2026-03-01T10:00:00Z", " 2026-03-01T10:00:00.5Z ", "2026-03-01T10:00:00.123456789123Z", "2026-03-01T10:00:00,25Z",
          "2026-03-01T10:00:00+05:30", "2026-03-01T00:00:00.000-08:00", "2026-03-01 10:00:00", "2026-03-01 10:00:00.75",
          "2024-02-29T23:59:59Z", "2026-02-29T00:00:00Z", "2026-13-01T00:00:00Z", "2026-03-01T24:00:00Z", "2026-03-01T10:00:60Z",
          "2026-03-01T10:00:00", "2026-03-01t10:00:00z", "2026-03-01T9:00:00Z", "2026-03-01", "0001-01-01T00:00:00Z",
          "1969-12-31T23:59:59.999Z", "2026-03-01T10:00:00.Z", "2026-03-01T10:00:00+0530", "2026-03-01 10:00:00Z"]
write(f"{A}/times.jsonl", [user(s, f"stamp {i}") for i, s in enumerate(stamps)])
write(f"{A}/waits.jsonl", [
    user(t(0), "wait"), asst(t(0, 199), "w1", [], usage()), asst(t(0, 399), "w2", [], usage(), thinkingDurationMs=-5),
    asst("2026-03-01T10:30:00.399Z", "w3", [], usage(), thinkingDurationMs=1800000),
    asst("2026-03-01T11:00:00.400Z", "w4", [], usage(), thinkingDurationMs=1800001),
    {"type": "api-request", "requestId": "w5", "timestamp": "2026-03-01T11:00:09Z"},
    asst("2026-03-01T11:00:10Z", "w5", [], usage(o=5)), asst("2026-03-01T11:00:09.1Z", "w5", [], usage(o=5)),
    asst("2026-03-01T11:00:05Z", "w6", [], usage()), asst(t(1), None, [], usage(), mid=""), asst(t(2), None, [], usage(), mid=""),
])

# Project names and titles.
title = lambda text, cwd: [user(t(0), text) | {"cwd": cwd}]
write("-names-one/a.jsonl", title("x" * 98 + "é tail that is cut inside a character", "/Users/demo/.t3/worktrees/beta/branch-1"))
write("-names-two/b.jsonl", title("intro <user_request>\n  inner\rrest</user_request> out", "/Users/demo/.t3/scratch/foo"))
write("-names-three/c.jsonl", title("ctx\nUser message:\n  hello  \n", "C:\\code\\gamma\\"))
write("-names-four/d.jsonl", title("t", "/"))
write("-names-five/e.jsonl", title("t", "  "))
write("top-level.jsonl", title("t", ""))
write("subagents/f.jsonl", title("t", "") + title("t", "/x//"))

files = sorted(os.path.relpath(os.path.join(d, n), ROOT) for d, _, ns in os.walk(ROOT) for n in ns)
with open(os.path.join(HERE, "fixtures.list"), "w") as f:
    f.writelines(p + "\n" for p in files)
